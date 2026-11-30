<?php

namespace App\Services;

use App\Models\MergeRequest;
use App\Models\SizeLabelPolicy;
use App\Services\Remote\GitRemote;
use Illuminate\Support\Facades\Cache;
use Throwable;

class SizeLabels
{
    public function __construct(private TaskQueue $tasks) {}

    public function backfill(bool $force = false): int
    {
        $policy = SizeLabelPolicy::current();
        if (! $policy->enabled) {
            return 0;
        }
        $count = 0;
        $query = MergeRequest::whereIn('state', MergeRequest::ACTIVE_STATES)->whereHas('project', fn ($q) => $q->where('is_active', true)->whereHas('source', fn ($s) => $s->where('is_active', true)));
        if (! $force) {
            $query->whereDoesntHave('sizeResult', fn ($q) => $q->where('policy_revision', $policy->revision)->where('status', 'completed')->whereColumn('merge_request_size_results.source_sha', 'merge_requests.source_sha'));
        }
        $query->eachById(function (MergeRequest $mr) use (&$count, $force) {
            if ($this->tasks->enqueueUnique('size', $mr->id, $force) !== null) {
                $count++;
            }
        });

        return $count;
    }

    public function apply(MergeRequest $mr, bool $force = false): void
    {
        Cache::lock('sync-project:'.$mr->project_id, 1100)->block(5, function () use ($mr, $force) {
            $policy = SizeLabelPolicy::current();
            $mr->refresh()->load('project.source', 'sizeResult');
            if (! $policy->enabled || ! $mr->project->is_active || ! $mr->project->source->is_active || ! in_array($mr->state, MergeRequest::ACTIVE_STATES, true)) {
                return;
            }
            $previous = $mr->sizeResult;
            if (! $force && $previous?->status === 'completed' && $previous->source_sha === $mr->source_sha && (int) $previous->policy_revision === (int) $policy->revision) {
                return;
            }
            $result = $mr->sizeResult()->updateOrCreate([], ['status' => 'processing', 'source_sha' => $mr->source_sha, 'policy_revision' => $policy->revision, 'error_message' => null]);
            try {
                $remote = GitRemote::for($mr->project->source);
                [$adds, $deletes] = $remote->size($mr->project, $mr->external_iid);
                $current = $remote->mergeRequest($mr->project, $mr->external_iid);
                if ($current['source_sha'] !== $mr->source_sha || ! in_array($current['state'], MergeRequest::ACTIVE_STATES, true)) {
                    $result->update(['status' => 'pending', 'error_message' => 'Waiting for synchronization of the current revision.']);

                    return;
                }
                $currentPolicy = SizeLabelPolicy::current();
                if (! $currentPolicy->enabled || $currentPolicy->revision !== $policy->revision) {
                    $result->update(['status' => 'pending']);

                    return;
                }
                $label = $policy->classify($adds + $deletes);
                $remote->replaceSizeLabel($mr->project, $mr->external_iid, $label);
                $result->update(['status' => 'completed', 'label' => $label, 'additions' => $adds, 'deletions' => $deletes, 'changed_lines' => $adds + $deletes, 'labeled_at' => now()]);
            } catch (Throwable $error) {
                $result->update(['status' => 'failed', 'error_message' => Reviews::safeError($error)]);
                throw $error;
            }
        });
    }
}
