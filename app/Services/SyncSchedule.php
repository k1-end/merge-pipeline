<?php

namespace App\Services;

use App\Models\Project;

class SyncSchedule
{
    public function __construct(private TaskQueue $queue) {}

    public function enqueue(bool $stale = false): int
    {
        $count = 0;
        $query = Project::where('is_active', true)->whereHas('source', fn ($q) => $q->where('is_active', true)->where('sync_enabled', true));
        if ($stale) {
            $query->where(fn ($q) => $q->whereNull('last_synced_at')->orWhere('last_synced_at', '<', now()->subHours(6)));
        }
        $query->eachById(function (Project $project) use (&$count) {
            if ($this->queue->enqueueUnique('sync', $project->id) !== null) {
                $count++;
            }
        });

        return $count;
    }
}
