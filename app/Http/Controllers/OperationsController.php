<?php

namespace App\Http\Controllers;

use App\Models\MergeRequest;
use App\Models\PipelineTask;
use App\Models\Project;
use App\Models\Review;
use App\Models\ReviewComment;
use App\Models\SyncLog;
use App\Services\QueueStatus;
use App\Services\Reviews;
use App\Services\SyncSchedule;
use App\Services\SyncService;
use App\Services\TaskQueue;
use App\Support\ServerTime;
use DomainException;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\DB;
use Illuminate\Validation\Rule;
use Inertia\Inertia;

class OperationsController
{
    public function dashboard()
    {
        return Inertia::render('Dashboard', [
            'metrics' => [
                'active' => Project::where('is_active', true)->count(),
                'open' => MergeRequest::where('state', 'opened')->count(),
                'pending' => Review::where('status', 'pending')->count(),
                'unresolved' => ReviewComment::whereNull('resolved_at')->count(),
            ],
            'recent' => MergeRequest::with('project')->latest('opened_at')->limit(8)->get()->map(fn (MergeRequest $mr) => [
                'id' => $mr->id,
                'url' => route('mrs.show', $mr, absolute: false),
                'title' => "{$mr->project->full_name} #{$mr->external_iid} — {$mr->title}",
                'status' => $mr->state,
                'time' => ServerTime::format($mr->opened_at),
            ]),
            'reviews' => Review::with('mergeRequest', 'provider')->latest()->limit(6)->get()->map(fn (Review $review) => [
                'id' => $review->id,
                'url' => route('reviews.show', $review, absolute: false),
                'title' => $review->mergeRequest->title,
                'status' => $review->status,
                'provider' => $review->provider->name,
                'time' => ServerTime::format($review->created_at),
            ]),
            'tasks' => $this->jobs()->map->only(['id', 'operation', 'subject_id', 'status']),
            'clock' => ['zone' => ServerTime::zone(), 'text' => ServerTime::format(now())],
            'actions' => [
                'sync' => route('sync', absolute: false),
                'queue' => route('queue', absolute: false),
                'cancel' => route('queue.cancel', ['task' => '__task__'], absolute: false),
            ],
        ]);
    }

    public function queueStatus(QueueStatus $status)
    {
        return response()->json(['jobs' => $this->jobs(), 'broker' => $status->broker(), 'counts' => PipelineTask::whereIn('status', ['pending', 'processing'])->selectRaw('status, count(*) as total')->groupBy('status')->pluck('total', 'status')])->header('Cache-Control', 'no-store');
    }

    public function cancel(Request $request, PipelineTask $task, TaskQueue $queue)
    {
        $ok = $task->operation === 'review' && $queue->cancel($task);
        $message = $ok ? 'Review cancelled.' : 'This job is no longer cancellable.';

        return $request->expectsJson() ? response()->json(['ok' => $ok, 'message' => $message], $ok ? 200 : 409) : back()->with($ok ? 'status' : 'error', $message);
    }

    public function sync(SyncSchedule $sync)
    {
        return back()->with('status', $sync->enqueue().' project sync jobs queued.');
    }

    public function syncLogs()
    {
        return Inertia::render('SyncLogs', ['items' => SyncLog::latest('id')->paginate(30)->through(fn (SyncLog $log) => [
            ...$log->only(['id', 'project_id', 'operation', 'status']),
            'new' => $log->counts['new_mrs'] ?? 0,
            'updated' => $log->counts['updated_mrs'] ?? 0,
            'errors' => implode(' · ', $log->counts['errors'] ?? []),
            'started' => ServerTime::format($log->created_at),
        ])]);
    }

    public function mergeRequests(Request $request)
    {
        $filters = $this->filters($request);
        $filters += ['status' => 'opened'];

        $items = $this->filtered($filters)->with('project', 'latestReview', 'sizeResult')->latest('external_updated_at')->latest('id')->paginate(30)->withQueryString();

        return Inertia::render('MergeRequests', [
            'items' => $items->through(fn (MergeRequest $mr) => [
                ...$mr->only(['id', 'external_iid', 'title', 'author_username', 'state']),
                'url' => route('mrs.show', $mr, absolute: false),
                'project' => $mr->project->full_name,
                'size' => $mr->sizeResult?->label,
                'latestReview' => $mr->latestReview ? $this->reviewLink($mr->latestReview) : null,
                'updated' => ServerTime::format($mr->external_updated_at),
            ]),
            'projects' => Project::orderBy('full_name')->get(['id', 'full_name']),
            'filters' => $filters,
            'listUrl' => route('mrs', absolute: false),
            'reviewFilteredUrl' => route('mrs.review-filtered', absolute: false),
        ]);
    }

    public function mergeRequest(MergeRequest $mr)
    {
        $mr->load(['project', 'sizeResult', 'changes', 'reviews' => fn ($q) => $q->with('provider')->latest('id'), 'discussions' => fn ($q) => $q->whereNull('deleted_at')->orderBy('id')]);

        return Inertia::render('MergeRequest', [
            'mr' => [
                ...$mr->only(['id', 'external_iid', 'title', 'author_username', 'state', 'source_branch', 'target_branch', 'description', 'web_url', 'discussion_error']),
                'project' => $mr->project->full_name,
                'size' => $mr->sizeResult?->label,
                'updated' => ServerTime::format($mr->external_updated_at),
            ],
            'reviews' => $mr->reviews->map(fn (Review $review) => $this->reviewLink($review) + [
                'provider' => $review->provider->name,
                'created' => ServerTime::format($review->created_at),
            ]),
            'changes' => $mr->changes->map->only(['id', 'change_type', 'file_path', 'old_path', 'diff']),
            'discussion' => $mr->discussions->map(fn ($row) => [
                ...collect($row->details)->only(['author_username', 'state', 'file_path', 'line', 'is_resolvable', 'is_resolved', 'web_url', 'body'])->all(),
                'id' => $row->id,
                'linkedFinding' => $row->local_review_comment_id !== null,
            ]),
            'actions' => [
                'back' => route('mrs', absolute: false),
                'review' => route('mrs.review', $mr, absolute: false),
                'publish' => route('mrs.comments', $mr, absolute: false),
                'state' => route('mrs.state', $mr, absolute: false),
            ],
        ]);
    }

    public function requestReview(MergeRequest $mr, Reviews $reviews)
    {
        try {
            $task = $reviews->queue($mr);

            return $task?->refresh()->status === 'failed' ? back()->with('error', 'Could not dispatch the review.') : back()->with('status', 'Review queued.');
        } catch (DomainException $error) {
            return back()->with('error', $error->getMessage());
        }
    }

    public function reviewFiltered(Request $request, Reviews $reviews)
    {
        $queued = $skipped = 0;
        $filters = $this->filters($request);
        $filters += ['status' => 'opened'];
        $this->filtered($filters)->eachById(function (MergeRequest $mr) use ($reviews, &$queued, &$skipped) {
            try {
                if ($reviews->queue($mr)?->refresh()->status === 'failed') {
                    $skipped++;
                } else {
                    $queued++;
                }
            } catch (DomainException) {
                $skipped++;
            }
        });

        return back()->with('status', "{$queued} reviews queued; {$skipped} unavailable or already queued.");
    }

    public function publish(MergeRequest $mr, TaskQueue $queue)
    {
        $review = $mr->reviews()->where('status', 'completed')->latest('id')->first();
        if (! $review) {
            return back()->with('error', 'There is no completed review to publish.');
        }

        return $this->publishReview($review, $queue);
    }

    public function publishReview(Review $review, TaskQueue $queue)
    {
        abort_unless($review->status === 'completed', 409);
        $task = $queue->enqueue('comments', $review->id);

        return $task->refresh()->status === 'failed' ? back()->with('error', 'Could not dispatch comment publication.') : back()->with('status', 'Comment publication queued.');
    }

    public function state(Request $request, MergeRequest $mr, SyncService $sync)
    {
        $input = $request->validate(['action' => ['required', Rule::in(['close', 'reopen', 'merge'])]]);
        abort_unless($mr->project->is_active && $mr->project->source->is_active, 409);
        try {
            $sync->changeState($mr, $input['action']);
        } catch (\Throwable $error) {
            report($error);

            return back()->with('error', Reviews::safeError($error));
        }

        return back()->with('status', 'Remote state updated.');
    }

    public function reviews()
    {
        return Inertia::render('Reviews', ['items' => Review::with('mergeRequest', 'provider')->latest('id')->paginate(30)->through(fn (Review $review) => $this->reviewLink($review) + [
            'title' => $review->mergeRequest->title,
            'provider' => $review->provider->name,
            'cost' => $review->cost_usd,
            'created' => ServerTime::format($review->created_at),
        ])]);
    }

    public function review(Review $review)
    {
        $review->load('comments', 'provider', 'mergeRequest');

        return Inertia::render('Review', [
            'review' => [
                ...$review->only(['id', 'status', 'input_tokens', 'output_tokens', 'cost_usd', 'duration_ms', 'head_sha', 'base_sha']),
                'provider' => $review->provider->name,
                'model' => $review->provider->model_name,
                'created' => ServerTime::format($review->created_at),
                'completed' => ServerTime::format($review->completed_at),
                'message' => $review->summary ?: $review->error_message,
            ],
            'mergeRequest' => ['title' => $review->mergeRequest->title, 'url' => route('mrs.show', $review->mergeRequest, absolute: false)],
            'findings' => $review->comments->map(fn (ReviewComment $comment) => [
                ...$comment->only(['id', 'file_path', 'line_number', 'comment_type', 'severity', 'publication_status', 'publication_error', 'content']),
                'anchor' => $comment->anchor ? [
                    'path' => $comment->anchor['new_path'],
                    'line' => $comment->anchor[$comment->anchor['side'].'_line'] ?? null,
                    'fallback' => $comment->anchor['fallback'] ?? false,
                ] : null,
                'resolved' => $comment->resolved_at !== null,
                'resolutionUrl' => route('reviews.findings.resolution', [$review, $comment], absolute: false),
            ]),
            'logUrl' => route('reviews.log', $review, absolute: false),
            'publishUrl' => route('reviews.comments', $review, absolute: false),
        ]);
    }

    private function reviewLink(Review $review): array
    {
        return [...$review->only(['id', 'status']), 'url' => route('reviews.show', $review, absolute: false)];
    }

    public function resolveFinding(Request $request, Review $review, ReviewComment $comment)
    {
        abort_unless((int) $comment->review_id === (int) $review->id, 404);
        $input = $request->validate(['resolved' => 'required|boolean']);
        $comment->update(['resolved_at' => $input['resolved'] ? now() : null, 'resolved_by' => $input['resolved'] ? $request->user()->id : null]);

        return back()->with('status', 'Finding updated.');
    }

    public function executionLog(Review $review)
    {
        return response()->stream(function () use ($review) {
            $last = null;
            foreach (DB::table('review_execution_log_chunks')->where('review_id', $review->id)->orderBy('sequence')->lazy(100) as $chunk) {
                if ($last !== $chunk->stream) {
                    echo "\n[{$chunk->stream}]\n";
                    $last = $chunk->stream;
                }
                echo base64_decode($chunk->encoded_content);
            }
        }, headers: ['Content-Type' => 'text/plain; charset=UTF-8', 'Cache-Control' => 'no-store', 'X-Content-Type-Options' => 'nosniff']);
    }

    private function filters(Request $request): array
    {
        return $request->validate(['project' => 'nullable|integer|min:1', 'author' => 'nullable|string|max:255', 'name' => 'nullable|string|max:255',
            'status' => 'nullable|in:opened,draft,closed,merged', 'review_status' => 'nullable|in:none,pending,processing,completed,failed,cancelled']);
    }

    private function filtered(array $filters): Builder
    {
        $query = MergeRequest::query();
        foreach (['project' => 'project_id', 'status' => 'state'] as $name => $field) {
            if (! empty($filters[$name])) {
                $query->where($field, $filters[$name]);
            }
        }
        foreach (['author' => 'author_username', 'name' => 'title'] as $name => $field) {
            if (! empty($filters[$name])) {
                $query->whereLike($field, '%'.$filters[$name].'%');
            }
        }
        if (($filters['review_status'] ?? '') === 'none') {
            $query->doesntHave('latestReview');
        } elseif (! empty($filters['review_status'])) {
            $query->whereHas('latestReview', fn ($q) => $q->where('status', $filters['review_status']));
        }

        return $query;
    }

    private function jobs()
    {
        return PipelineTask::whereIn('status', ['pending', 'processing'])->orderByDesc('created_at')->limit(30)->get();
    }
}
