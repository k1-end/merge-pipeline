<?php

namespace App\Providers;

use App\Services\QueueStatus;
use Illuminate\Http\Request;
use Illuminate\Queue\Events\JobExceptionOccurred;
use Illuminate\Queue\Events\JobProcessed;
use Illuminate\Queue\Events\JobProcessing;
use Illuminate\Queue\Events\Looping;
use Illuminate\Support\Facades\Event;
use Illuminate\Support\Facades\URL;
use Illuminate\Support\ServiceProvider;
use Laravel\Horizon\Horizon;

class PipelineServiceProvider extends ServiceProvider
{
    public function boot(QueueStatus $status): void
    {
        Horizon::auth(static fn (Request $request): bool => (bool) $request->user()?->is_staff);

        if ($this->app->environment('production') && str_starts_with(config('app.url', ''), 'https://')) {
            URL::useOrigin(config('app.url'));
            URL::forceHttps();
        }
        Event::listen(Looping::class, fn (Looping $event) => $status->heartbeat($event->connectionName, false));
        Event::listen(JobProcessing::class, fn (JobProcessing $event) => $status->heartbeat($event->connectionName, true));
        Event::listen(JobProcessed::class, fn (JobProcessed $event) => $status->heartbeat($event->connectionName, false));
        Event::listen(JobExceptionOccurred::class, fn (JobExceptionOccurred $event) => $status->heartbeat($event->connectionName, false));
    }
}
