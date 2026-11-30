<?php

namespace App\Services;

use App\Models\AiProvider;
use App\Models\MergeRequest;
use App\Models\PipelineTask;
use App\Models\Review;
use App\Services\Remote\GitRemote;
use App\Services\Remote\RemoteFailure;
use DomainException;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Throwable;

class Reviews
{
    public function __construct(private TaskQueue $tasks, private RepositoryCache $repositories, private AiReviewRunner $runner) {}

    public function queue(MergeRequest $mr, bool $automatic = false): ?PipelineTask
    {
        return DB::transaction(function () use ($mr, $automatic) {
            $mr = MergeRequest::lockForUpdate()->findOrFail($mr->id)->load('project.source', 'project.aiProvider');
            $project = $mr->project;
            if ($automatic && ! $this->eligible($mr)) {
                return null;
            }
            $provider = $project->aiProvider ?? AiProvider::where('is_active', true)->where('is_default', true)->orderBy('id')->first();
            if (! $provider?->is_active || ! $project->is_active || ! $project->source->is_active) {
                throw new DomainException('The project, Git source, and selected AI provider must be active.');
            }
            if (! $project->clone_url) {
                throw new DomainException('The project has no clone URL.');
            }
            if ($provider->provider_type === 'opencode' && ! $this->repositories->exists($project)) {
                throw new DomainException('Clone the project cache before running an OpenCode review.');
            }
            $active = $mr->reviews()->whereIn('status', ['pending', 'processing']);
            if ($automatic) {
                $active->where('head_sha', $mr->source_sha)->where('target_branch', $mr->target_branch);
            }
            if ($active->exists()) {
                throw new DomainException('A review is already queued or running for this request.');
            }
            $review = $mr->reviews()->create(['provider_id' => $provider->id, 'automatic' => $automatic, 'source_branch' => $mr->source_branch, 'target_branch' => $mr->target_branch, 'head_sha' => $mr->source_sha]);

            return $this->tasks->enqueue('review', $review->id);
        });
    }

    public function run(Review $review): void
    {
        $review->load('provider', 'mergeRequest.project.source');
        $mr = $review->mergeRequest;
        $active = $this->active($review, ['pending', 'processing']);
        if (! $review->provider->is_active || ! $mr->project->is_active || ! $mr->project->source->is_active
            || ($review->automatic && (! $this->eligible($mr) || $mr->source_sha !== $review->head_sha || $mr->target_branch !== $review->target_branch))) {
            $active->update(['status' => 'cancelled', 'error_message' => 'Review is no longer eligible.', 'completed_at' => now()]);

            return;
        }
        if (! $active->update(['status' => 'processing', 'error_message' => null, 'completed_at' => null])) {
            return;
        }
        $start = hrtime(true);
        $cancelled = fn () => ! $this->active($review, ['processing'])->exists();
        $log = $this->logger($review);
        $log('system', 'Starting review with '.$review->provider->name."\n");
        try {
            $snapshot = GitRemote::for($mr->project->source)->snapshot($mr->project, $mr->external_iid);
            $revision = $snapshot['revision'];
            if ($review->automatic && $review->head_sha !== '' && $review->head_sha !== $revision['head_sha']) {
                $this->active($review, ['processing'])->update(['status' => 'cancelled', 'error_message' => 'The remote revision changed before the review started.', 'completed_at' => now()]);

                return;
            }
            if (! $this->active($review, ['processing'])->update(['head_sha' => $revision['head_sha'], 'base_sha' => $revision['start_sha'] ?? $revision['base_sha'], 'diff_snapshot' => json_encode($snapshot, JSON_THROW_ON_ERROR)])) {
                return;
            }
            $result = $this->runner->run($review->provider, $mr, $snapshot, $log, $cancelled);
            $log('provider', json_encode($result['raw'], JSON_PRETTY_PRINT | JSON_INVALID_UTF8_SUBSTITUTE | JSON_THROW_ON_ERROR));
            [$summary, $findings] = $this->parse($result['content']);
            $cost = ($result['input'] * (float) $review->provider->input_cost_per_million + $result['output'] * (float) $review->provider->output_cost_per_million) / 1_000_000;
            DB::transaction(function () use ($review, $mr, $summary, $findings, $result, $cost, $start) {
                $completed = $this->active($review, ['processing'])->update([
                    'status' => 'completed', 'summary' => $summary, 'raw_response' => json_encode($result['raw'], JSON_THROW_ON_ERROR),
                    'input_tokens' => max(0, $result['input']), 'output_tokens' => max(0, $result['output']), 'cost_usd' => max(0, $cost),
                    'duration_ms' => (int) ((hrtime(true) - $start) / 1_000_000), 'merge_base_sha' => $result['merge_base_sha'] ?? '', 'completed_at' => now(),
                ]);
                if ($completed) {
                    $review->comments()->createMany($findings);
                    if ($findings && $mr->project()->where('auto_post_comments_enabled', true)->exists()) {
                        DB::afterCommit(function () use ($review) {
                            try {
                                $this->tasks->enqueue('comments', $review->id, automatic: true);
                            } catch (Throwable $exception) {
                                report($exception);
                            }
                        });
                    }
                }
            });
        } catch (Throwable $exception) {
            $message = self::safeError($exception);
            $log('system', $message."\n");
            $this->active($review, ['processing'])->update(['error_message' => $message, 'duration_ms' => (int) ((hrtime(true) - $start) / 1_000_000)]);
            if (! $cancelled()) {
                throw $exception;
            }
        }
    }

    public function publish(Review $review, bool $automatic): void
    {
        Cache::lock('review-comments:'.$review->id, 1100)->block(5, function () use ($review, $automatic) {
            $review->refresh()->load('mergeRequest.project.source');
            $mr = $review->mergeRequest;
            if ($review->status !== 'completed' || ! $mr->project->is_active || ! $mr->project->source->is_active || ($automatic && ! $mr->project->auto_post_comments_enabled)) {
                return;
            }
            $remote = GitRemote::for($mr->project->source);
            $snapshot = null;
            $retry = false;
            foreach ($review->comments()->whereNull('external_comment_id')->lazyById() as $comment) {
                $marker = '<!-- merge-pipeline: review-comment:'.$comment->id.' -->';
                try {
                    $id = $remote->findComment($mr->project, $mr->external_iid, $marker);
                    if ($id !== null) {
                        $comment->update(['external_comment_id' => $id, 'publication_status' => 'posted', 'publication_error' => null]);

                        continue;
                    }
                    $snapshot ??= $remote->snapshot($mr->project, $mr->external_iid);
                    if (self::sorted($snapshot) !== self::sorted($review->diff_snapshot ?? [])) {
                        $comment->update(['publication_status' => 'blocked', 'publication_error' => 'The reviewed diff is stale or unavailable. Run a fresh review.']);

                        continue;
                    }
                    $position = DiffLocation::resolve($snapshot['changes'], $comment->file_path, $comment->line_number, $comment->line_side);
                    if ($position === null) {
                        $comment->update(['publication_status' => 'blocked', 'publication_error' => 'No commentable lines in the reviewed diff.']);

                        continue;
                    }
                    $comment->update(['anchor' => $position]);
                    $body = $position['fallback'] ? '**File-level finding for `'.str_replace('`', '', $comment->file_path ?: 'the repository')."`; no usable specific line was provided.**\n\n".$comment->content : $comment->content;
                    $id = $remote->postComment($mr->project, $mr->external_iid, $position, $snapshot['revision'], $body."\n\n".$marker);
                    $comment->update(['external_comment_id' => $id, 'publication_status' => 'posted', 'publication_error' => null]);
                } catch (RemoteFailure $exception) {
                    $comment->update(['publication_status' => $exception->retryable ? 'failed' : 'blocked', 'publication_error' => $exception->getMessage()]);
                    $retry = $retry || $exception->retryable;
                }
            }
            if ($retry) {
                throw new RemoteFailure('Some comments could not be published.', true);
            }
        });
    }

    public static function safeError(Throwable $exception): string
    {
        return ($exception instanceof DomainException || $exception instanceof RemoteFailure) ? $exception->getMessage() : 'The pipeline operation failed; see worker logs.';
    }

    private function active(Review $review, array $states): Builder
    {
        return Review::whereKey($review->id)->whereIn('status', $states);
    }

    private function eligible(MergeRequest $mr): bool
    {
        return $mr->project->auto_review_enabled && in_array($mr->state, MergeRequest::ACTIVE_STATES, true) && ($mr->state !== 'draft' || $mr->project->review_on_draft);
    }

    private function logger(Review $review): callable
    {
        $sequence = (int) DB::table('review_execution_log_chunks')->where('review_id', $review->id)->max('sequence');

        return function (string $stream, string $text) use ($review, &$sequence): void {
            foreach (str_split($text, 65536) as $chunk) {
                DB::table('review_execution_log_chunks')->insert(['review_id' => $review->id, 'sequence' => ++$sequence, 'stream' => $stream, 'encoded_content' => base64_encode($chunk)]);
            }
        };
    }

    private function parse(string $content): array
    {
        $content = trim($content);
        if (preg_match('/\A```(?:json)?\s*(.*?)\s*```\z/is', $content, $match)) {
            $content = $match[1];
        }
        $data = json_decode($content, true);
        if (! is_string($data['summary'] ?? null) || ! is_array($data['findings'] ?? null) || ! array_is_list($data['findings'])) {
            throw new DomainException('AI provider returned an invalid review response.');
        }
        $findings = [];
        foreach ($data['findings'] as $item) {
            if (! is_string($item['message'] ?? null) || trim($item['message']) === '') {
                continue;
            }
            $line = filter_var($item['line'] ?? null, FILTER_VALIDATE_INT, ['options' => ['min_range' => 1, 'max_range' => 2147483647]]);
            $findings[] = ['file_path' => mb_substr(is_string($item['file'] ?? null) ? $item['file'] : '', 0, 1000), 'line_number' => $line ?: null,
                'line_side' => ($item['side'] ?? '') === 'old' ? 'old' : 'new', 'comment_type' => in_array($item['type'] ?? '', ['issue', 'suggestion', 'praise', 'question'], true) ? $item['type'] : 'issue',
                'severity' => is_string($item['severity'] ?? null) ? mb_substr($item['severity'], 0, 20) : '', 'content' => mb_strcut($item['message'], 0, 60000),
            ];
        }

        return [mb_strcut($data['summary'], 0, 60000), $findings];
    }

    private static function sorted(array $value): array
    {
        if (! array_is_list($value)) {
            ksort($value);
        }

        return array_map(fn ($item) => is_array($item) ? self::sorted($item) : $item, $value);
    }
}
