<?php

namespace App\Services;

use App\Jobs\PipelineJob;
use App\Models\PipelineTask;
use App\Models\Review;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Throwable;

class TaskQueue
{
    public function enqueueUnique(string $operation, int $subject, bool $automatic = false): ?PipelineTask
    {
        return Cache::lock("queue:{$operation}:{$subject}", 15)->get(function () use ($operation, $subject, $automatic) {
            if (PipelineTask::where('operation', $operation)->where('subject_id', $subject)->whereIn('status', ['pending', 'processing'])->exists()) {
                return null;
            }

            return $this->enqueue($operation, $subject, $automatic);
        }) ?: null;
    }

    public function enqueue(string $operation, int $subject, bool $automatic = false): PipelineTask
    {
        $task = PipelineTask::create(['operation' => $operation, 'subject_id' => $subject]);
        DB::afterCommit(function () use ($task, $automatic): void {
            try {
                Bus::dispatch((new PipelineJob($task->id, $automatic))->onQueue($task->operation === 'size' ? 'size-labeling' : 'default'));
            } catch (Throwable $exception) {
                $task->update(['status' => 'failed', 'error_message' => 'Could not dispatch the job.']);
                if ($task->operation === 'review') {
                    Review::whereKey($task->subject_id)->where('status', 'pending')->update(['status' => 'failed', 'error_message' => 'Could not dispatch the review.', 'completed_at' => now()]);
                }
                report($exception);
            }
        });

        return $task;
    }

    public function cancel(PipelineTask $task): bool
    {
        return DB::transaction(function () use ($task) {
            $current = PipelineTask::lockForUpdate()->findOrFail($task->id);
            if ($current->status !== 'pending' && ! ($current->status === 'processing' && $current->operation === 'review')) {
                return false;
            }
            if ($current->operation === 'review') {
                $changed = Review::whereKey($current->subject_id)->whereIn('status', ['pending', 'processing'])->update(['status' => 'cancelled', 'error_message' => 'Cancelled by staff.', 'completed_at' => now()]);
                if (! $changed) {
                    return false;
                }
            }
            $current->update(['status' => 'cancelled']);

            return true;
        });
    }
}
