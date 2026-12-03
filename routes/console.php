<?php

use App\Models\Project;
use App\Models\User;
use App\Models\WebhookEvent;
use App\Services\SizeLabels;
use App\Services\SyncSchedule;
use App\Services\SyncService;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Schedule;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;

Artisan::command('pipeline:staff {email} {name}', function () {
    $password = $this->secret('Password (at least 12 characters)');
    $validation = Validator::make(['email' => Str::lower($this->argument('email')), 'name' => $this->argument('name'), 'password' => $password], [
        'email' => 'required|email|max:255|unique:users', 'name' => 'required|string|max:255', 'password' => 'required|string|min:12|max:72',
    ]);
    if ($validation->fails() || strlen($password ?? '') > 72) {
        $this->error($validation->errors()->first() ?: 'Password may not exceed 72 bytes.');

        return 1;
    }
    $user = new User($validation->validated());
    $user->is_staff = true;
    $user->save();
    $this->info('Staff user created.');
});

Artisan::command('pipeline:sync {--stale}', function (SyncSchedule $sync) {
    $this->info('Queued '.$sync->enqueue((bool) $this->option('stale')).' project sync jobs.');
});

Artisan::command('pipeline:reconcile {project?} {--dry-run}', function (SyncService $sync) {
    $projects = Project::with('source')->where('is_active', true)->whereHas('source', fn ($q) => $q->where('is_active', true));
    if ($this->argument('project')) {
        $projects->whereKey($this->argument('project'));
    }
    foreach ($projects->lazyById() as $project) {
        $this->line($project->full_name.': '.json_encode($sync->reconcile($project, (bool) $this->option('dry-run'))));
    }
});

Artisan::command('pipeline:size-backfill', function (SizeLabels $sizes) {
    $this->info('Queued '.$sizes->backfill().' size-label jobs.');
});

Artisan::command('pipeline:prune-webhooks', function () {
    $this->info('Deleted '.WebhookEvent::where('processed_at', '<', now()->subDays(30))->delete().' old webhook events.');
});

Schedule::command('pipeline:sync')->everyFifteenMinutes()->withoutOverlapping(10)->onOneServer();
Schedule::command('pipeline:sync --stale')->everySixHours()->withoutOverlapping(10)->onOneServer();
Schedule::command('pipeline:size-backfill')->everyFifteenMinutes()->withoutOverlapping(10)->onOneServer();
Schedule::command('pipeline:prune-webhooks')->dailyAt('03:00')->withoutOverlapping(10)->onOneServer();
Schedule::command('horizon:snapshot')->everyFiveMinutes()->onOneServer();
