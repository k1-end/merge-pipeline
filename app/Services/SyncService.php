<?php

namespace App\Services;

use App\Models\GitSource;
use App\Models\MergeRequest;
use App\Models\Project;
use App\Models\ReviewComment;
use App\Models\SyncLog;
use App\Models\WebhookEvent;
use App\Services\Remote\GitRemote;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Throwable;

class SyncService
{
    public function __construct(private TaskQueue $queue, private Reviews $reviews) {}

    public function source(GitSource $source): void
    {
        if (! $source->is_active) {
            return;
        }
        foreach (GitRemote::for($source)->projects() as $item) {
            if (empty($item['clone_url'])) {
                unset($item['clone_url']);
            }
            $project = $source->projects()->updateOrCreate(['external_id' => $item['external_id']], $item);
            if ($project->is_active) {
                $this->queue->enqueueUnique('sync', $project->id);
            }
        }
    }

    public function project(Project $project): array
    {
        return Cache::lock('sync-project:'.$project->id, 1100)->block(5, function () use ($project) {
            $project->refresh()->load('source');
            $counts = ['new_mrs' => 0, 'updated_mrs' => 0, 'errors' => []];
            if (! $project->is_active || ! $project->source->is_active) {
                return $counts;
            }
            $start = now()->startOfSecond();
            $log = SyncLog::create(['source_id' => $project->source_id, 'project_id' => $project->id, 'operation' => 'incremental']);
            $remote = GitRemote::for($project->source);
            try {
                // Remote update timestamps may have only second precision; allow overlap.
                foreach ($remote->mergeRequests($project, $project->last_synced_at?->copy()->subSecond()) as $item) {
                    [, $created] = $this->saveRequest($project, $remote, $item);
                    $counts[$created ? 'new_mrs' : 'updated_mrs']++;
                }
                $reconciled = $this->reconcile($project, remote: $remote);
                if ($reconciled['failed']) {
                    $counts['errors'][] = $reconciled['failed'].' active requests could not be reconciled.';
                }
                $project->mergeRequests()->where(fn ($q) => $q->whereIn('state', MergeRequest::ACTIVE_STATES)->orWhereNull('discussion_synced_at'))
                    ->eachById(function (MergeRequest $mr) use ($project, $remote, &$counts) {
                        try {
                            $this->discussion($mr->setRelation('project', $project), $remote);
                        } catch (Throwable) {
                            $counts['errors'][] = 'Could not refresh discussion for #'.$mr->external_iid;
                        }
                    });
                $project->update(['last_synced_at' => $start]);
                $log->status = $counts['errors'] ? 'partial' : 'completed';
            } catch (Throwable $exception) {
                $log->status = 'failed';
                $counts['errors'][] = 'Project synchronization failed.';
                throw $exception;
            } finally {
                $log->update(['counts' => $counts, 'completed_at' => now()]);
            }

            return $counts;
        });
    }

    public function reconcile(Project $project, bool $dryRun = false, ?GitRemote $remote = null): array
    {
        if ($remote === null) {
            return Cache::lock('sync-project:'.$project->id, 1100)->block(5, fn () => $this->reconcile($project, $dryRun, GitRemote::for($project->source)));
        }
        $open = [];
        foreach ($remote->mergeRequests($project, null) as $item) {
            $open[$item['external_iid']] = true;
        }
        $counts = ['checked' => 0, 'updated' => 0, 'unchanged' => 0, 'failed' => 0];
        foreach ($project->mergeRequests()->whereIn('state', MergeRequest::ACTIVE_STATES)->lazyById() as $mr) {
            $counts['checked']++;
            try {
                if (isset($open[$mr->external_iid])) {
                    $counts['unchanged']++;

                    continue;
                }
                $item = $remote->mergeRequest($project, $mr->external_iid);
                if (in_array($item['state'], MergeRequest::ACTIVE_STATES, true)) {
                    $counts['unchanged']++;

                    continue;
                }
                if (! $dryRun) {
                    $this->saveRequest($project, $remote, $item);
                }
                $counts['updated']++;
            } catch (Throwable) {
                $counts['failed']++;
            }
        }

        return $counts;
    }

    public function webhook(WebhookEvent $event): void
    {
        if ($event->processed_at || ! $event->source->is_active) {
            return;
        }
        $remote = GitRemote::for($event->source);
        $payload = $remote->webhook($event->payload, $event->event_type);
        $project = $event->source->projects()->where('external_id', $payload['project'])->first();
        try {
            if ($project?->is_active && ctype_digit($payload['iid'])) {
                Cache::lock('sync-project:'.$project->id, 1100)->block(5, function () use ($project, $remote, $payload) {
                    $mr = $project->mergeRequests()->where('external_iid', $payload['iid'])->first();
                    if (! $payload['discussion'] || ! $mr) {
                        [$mr] = $this->saveRequest($project, $remote, $remote->mergeRequest($project, $payload['iid']));
                    }
                    $this->discussion($mr->setRelation('project', $project), $remote);
                });
                SyncLog::create(['source_id' => $event->source_id, 'project_id' => $project->id, 'operation' => 'webhook', 'status' => 'completed', 'completed_at' => now()]);
            }
            $event->update(['event_action' => mb_substr((string) $payload['action'], 0, 100), 'processed_at' => now(), 'error_message' => null]);
        } catch (Throwable $exception) {
            $event->update(['error_message' => 'Webhook processing failed.']);
            throw $exception;
        }
    }

    public function changeState(MergeRequest $mr, string $action): void
    {
        $project = $mr->project;
        Cache::lock('sync-project:'.$project->id, 1100)->block(5, function () use ($project, $mr, $action) {
            $remote = GitRemote::for($project->source);
            $remote->updateState($project, $mr->external_iid, $action);
            $this->saveRequest($project, $remote, $remote->mergeRequest($project, $mr->external_iid));
        });
    }

    /** @return array{MergeRequest, bool} */
    private function saveRequest(Project $project, GitRemote $remote, array $data): array
    {
        return DB::transaction(function () use ($project, $remote, $data) {
            $mr = $project->mergeRequests()->where('external_iid', $data['external_iid'])->lockForUpdate()->first();
            if ($mr && $mr->external_updated_at->gt($data['external_updated_at'])) {
                return [$mr, false];
            }
            $created = ! $mr;
            $mr ??= $project->mergeRequests()->make();
            $mr->fill($data);
            $newRevision = $created || $mr->isDirty(['source_sha', 'target_branch']);
            $refresh = $newRevision || $mr->isDirty(['source_branch', 'title', 'description']);
            $mr->last_synced_at = now();
            $mr->save();
            if ($refresh) {
                $changes = $remote->changes($project, $mr->external_iid);
                $mr->changes()->delete();
                $mr->changes()->createMany($changes);
            }
            if ($newRevision && in_array($mr->state, MergeRequest::ACTIVE_STATES, true)) {
                DB::afterCommit(function () use ($mr) {
                    try {
                        $this->reviews->queue($mr, automatic: true);
                    } catch (\DomainException) {
                        // Unconfigured or already queued; synchronization still succeeded.
                    } catch (Throwable $error) {
                        report($error);
                    }
                    try {
                        $this->queue->enqueueUnique('size', $mr->id);
                    } catch (Throwable $error) {
                        report($error);
                    }
                });
            }

            return [$mr, $created];
        });
    }

    private function discussion(MergeRequest $mr, GitRemote $remote): void
    {
        $seen = now();
        try {
            $items = iterator_to_array($remote->discussions($mr->project, $mr->external_iid), false);
            DB::transaction(function () use ($items, $mr, $seen) {
                foreach ($items as $item) {
                    $local = $this->linkedComment($mr, $item);
                    $mr->discussions()->updateOrCreate(['provider_kind' => $item['provider_kind'], 'external_id' => $item['external_id']], ['details' => $item, 'local_review_comment_id' => $local, 'last_seen_at' => $seen, 'deleted_at' => null]);
                }
                $mr->discussions()->whereNull('deleted_at')->where('last_seen_at', '<', $seen->format('Y-m-d H:i:s.u'))->update(['deleted_at' => $seen]);
                $mr->update(['discussion_synced_at' => $seen, 'discussion_error' => null]);
            });
        } catch (Throwable $exception) {
            $mr->update(['discussion_error' => 'Could not refresh remote discussion.']);
            throw $exception;
        }
    }

    private function linkedComment(MergeRequest $mr, array $item): ?int
    {
        if ($item['provider_kind'] === 'github_review') {
            return null;
        }
        $local = ReviewComment::whereHas('review', fn ($q) => $q->where('merge_request_id', $mr->id));
        if (preg_match('/<!-- merge-pipeline: review-comment:(\d+) -->/', $item['body'], $marker)) {
            return $local->whereKey((int) $marker[1])->value('id');
        }
        if (in_array($item['provider_kind'], ['gitlab_note', 'github_issue_comment'], true)) {
            return $local->where('external_comment_id', $item['external_id'])->value('id');
        }

        return null;
    }
}
