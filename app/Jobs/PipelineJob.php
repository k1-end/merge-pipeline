<?php

namespace App\Jobs;

use App\Models\AiProvider;
use App\Models\GitSource;
use App\Models\MergeRequest;
use App\Models\PipelineTask;
use App\Models\Project;
use App\Models\Review;
use App\Models\WebhookEvent;
use App\Services\AiReviewRunner;
use App\Services\Remote\RemoteFailure;
use App\Services\RepositoryCache;
use App\Services\Reviews;
use App\Services\SizeLabels;
use App\Services\SyncService;
use DomainException;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;
use Illuminate\Queue\Middleware\WithoutOverlapping;
use Illuminate\Support\Facades\DB;
use Throwable;

class PipelineJob implements ShouldQueue
{
    use Queueable;

    public int $tries = 3;

    public int $timeout = 900;

    public int $backoff = 30;

    public function __construct(public readonly string $taskId, public readonly bool $automatic = false) {}

    public function middleware(): array
    {
        return [(new WithoutOverlapping($this->taskId))->releaseAfter(30)->expireAfter(935)];
    }

    public function handle(SyncService $sync, Reviews $reviews, SizeLabels $sizes, RepositoryCache $cache): void
    {
        $task = PipelineTask::find($this->taskId);
        if (! $task || ! PipelineTask::whereKey($task->id)->whereIn('status', ['pending', 'processing'])->update(['status' => 'processing', 'error_message' => null])) {
            return;
        }
        try {
            match ($task->operation) {
                'source' => $sync->source(GitSource::findOrFail($task->subject_id)),
                'sync' => $sync->project(Project::findOrFail($task->subject_id)),
                'webhook' => $sync->webhook(WebhookEvent::findOrFail($task->subject_id)),
                'size' => $sizes->apply(MergeRequest::findOrFail($task->subject_id), $this->automatic),
                'review' => $reviews->run(Review::findOrFail($task->subject_id)),
                'opencode-test' => app(AiReviewRunner::class)->testOpenCodeConnection(AiProvider::findOrFail($task->subject_id)),
                'comments' => $reviews->publish(Review::findOrFail($task->subject_id), $this->automatic),
                'clone' => $this->clone(Project::findOrFail($task->subject_id), $cache),
                default => throw new DomainException('Unknown pipeline operation.'),
            };
            $status = $task->operation === 'review' && Review::whereKey($task->subject_id)->value('status') === 'cancelled' ? 'cancelled' : 'completed';
            PipelineTask::whereKey($task->id)->where('status', 'processing')->update(['status' => $status]);
        } catch (Throwable $error) {
            if ($error instanceof DomainException || ($error instanceof RemoteFailure && ! $error->retryable)) {
                $this->fail($error);

                return;
            }
            if ($this->attempts() < $this->tries) {
                DB::transaction(function () use ($task, $error) {
                    $retry = PipelineTask::whereKey($task->id)->where('status', 'processing')->update(['status' => 'pending', 'error_message' => Reviews::safeError($error)]);
                    if ($retry && $task->operation === 'review') {
                        Review::whereKey($task->subject_id)->where('status', 'processing')->update(['status' => 'pending']);
                    }
                });
            }
            throw $error;
        }
    }

    public function failed(?Throwable $error): void
    {
        DB::transaction(function () use ($error) {
            $task = PipelineTask::lockForUpdate()->find($this->taskId);
            if (! $task || ! in_array($task->status, ['pending', 'processing'], true)) {
                return;
            }
            $message = $error ? Reviews::safeError($error) : 'Pipeline operation failed.';
            $task->update(['status' => 'failed', 'error_message' => $message]);
            if ($task->operation === 'review') {
                Review::whereKey($task->subject_id)->whereIn('status', ['pending', 'processing'])->update(['status' => 'failed', 'error_message' => $message, 'completed_at' => now()]);
            }
            if ($task->operation === 'clone') {
                Project::whereKey($task->subject_id)->update(['cache_status' => 'error', 'cache_error' => $message, 'cache_updated_at' => now()]);
            }
        });
    }

    private function clone(Project $project, RepositoryCache $cache): void
    {
        $project->update(['cache_status' => 'cloning', 'cache_error' => null]);
        $cache->clone($project);
        $project->update(['cache_status' => 'ready', 'cache_updated_at' => now()]);
    }
}
