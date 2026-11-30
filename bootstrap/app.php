<?php

use App\Http\Middleware\RequireStaff;
use Illuminate\Foundation\Application;
use Illuminate\Foundation\Configuration\Exceptions;
use Illuminate\Foundation\Configuration\Middleware;

return Application::configure(basePath: dirname(__DIR__))
    ->withRouting(web: __DIR__.'/../routes/web.php', commands: __DIR__.'/../routes/console.php')
    ->withMiddleware(function (Middleware $middleware): void {
        $middleware->validateCsrfTokens(except: ['webhooks/gitlab/*', 'webhooks/github/*']);
        $middleware->alias(['staff' => RequireStaff::class]);
    })
    ->withExceptions(fn (Exceptions $exceptions) => $exceptions->dontFlash(['access_token', 'webhook_secret', 'api_key', 'opencode_headers']))
    ->create();
