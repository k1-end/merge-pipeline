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
    public function dashboard(Request $request)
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
            'flash' => $request->session()->only(['status', 'error']),
            'actions' => [
                'sync' => route('sync', absolute: false),
                'queue' => route('queue', absolute: false),
                'cancel' => route('queue.cancel', ['task' => '__task__'], absolute: false),
                'logout' => route('logout', absolute: false),
            ],
            'navigation' => collect([
                'Operations' => ['dashboard' => 'Overview', 'mrs' => 'Merge requests', 'reviews' => 'Reviews', 'sync.logs' => 'Sync logs'],
                'Configuration' => ['projects' => 'Projects', 'sources' => 'Git sources', 'providers' => 'AI providers', 'sizes' => 'Size labels'],
            ])->map(fn (array $links) => collect($links)->mapWithKeys(fn (string $label, string $name) => [
                $name => ['label' => $label, 'url' => route($name, absolute: false)],
            ])),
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
        return view('dashboard.sync-logs', ['logs' => SyncLog::latest('id')->paginate(30)]);
    }

    public function mergeRequests(Request $request)
    {
        $filters = $this->filters($request);
        $filters += ['status' => 'opened'];

        return view('dashboard.merge-requests', ['items' => $this->filtered($filters)->with('project', 'latestReview', 'sizeResult')->latest('external_updated_at')->latest('id')->paginate(30)->withQueryString(), 'projects' => Project::orderBy('full_name')->get(), 'filters' => $filters]);
    }

    public function mergeRequest(MergeRequest $mr)
    {
        $mr->load(['project', 'sizeResult', 'changes', 'reviews' => fn ($q) => $q->with('provider')->latest('id'), 'discussions' => fn ($q) => $q->whereNull('deleted_at')->orderBy('id')]);

        return view('dashboard.merge-request', compact('mr'));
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
        return view('dashboard.reviews', ['items' => Review::with('mergeRequest', 'provider')->latest('id')->paginate(30)]);
    }

    public function review(Review $review)
    {
        $review->load('comments', 'provider', 'mergeRequest');

        return view('dashboard.review', compact('review'));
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
