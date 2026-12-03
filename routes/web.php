<?php

use App\Http\Controllers\OperationsController;
use App\Http\Controllers\SessionController;
use App\Http\Controllers\SettingsController;
use App\Http\Controllers\WebhookController;
use App\Http\Middleware\HandleInertiaRequests;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Route;

Route::redirect('/', '/dashboard', 302);
Route::get('health', function () {
    try {
        DB::select('select 1');

        return response()->json(['status' => 'ok', 'database' => true]);
    } catch (Throwable) {
        return response()->json(['status' => 'degraded', 'database' => false], 503);
    }
})->withoutMiddleware('web');
Route::post('webhooks/{type}/{source}', [WebhookController::class, 'receive'])->whereIn('type', ['github', 'gitlab'])->whereNumber('source')->withoutMiddleware('web');

Route::middleware(HandleInertiaRequests::class)->group(function () {
    Route::get('admin/login', [SessionController::class, 'create'])->name('login');
    Route::post('admin/login', [SessionController::class, 'store'])->middleware('throttle:30,1');
    Route::post('admin/logout', [SessionController::class, 'destroy'])->middleware('auth')->name('logout');
});
Route::redirect('admin', '/dashboard')->middleware(['auth', 'staff']);

Route::prefix('dashboard')->middleware([HandleInertiaRequests::class, 'auth', 'staff'])->group(function () {
    Route::controller(OperationsController::class)->group(function () {
        Route::get('/', 'dashboard')->name('dashboard');
        Route::get('queue-status', 'queueStatus')->withoutMiddleware(HandleInertiaRequests::class)->name('queue');
        Route::post('queue-status/jobs/{task}/cancel', 'cancel')->withoutMiddleware(HandleInertiaRequests::class)->whereUuid('task')->name('queue.cancel');
        Route::post('sync', 'sync')->name('sync');
        Route::get('sync-logs', 'syncLogs')->name('sync.logs');
        Route::get('merge-requests', 'mergeRequests')->name('mrs');
        Route::post('merge-requests/review-filtered', 'reviewFiltered')->name('mrs.review-filtered');
        Route::get('merge-requests/{mr}', 'mergeRequest')->whereNumber('mr')->name('mrs.show');
        Route::post('merge-requests/{mr}/review', 'requestReview')->whereNumber('mr')->name('mrs.review');
        Route::post('merge-requests/{mr}/comments', 'publish')->whereNumber('mr')->name('mrs.comments');
        Route::post('merge-requests/{mr}/state', 'state')->whereNumber('mr')->name('mrs.state');
        Route::get('reviews', 'reviews')->name('reviews');
        Route::get('reviews/{review}', 'review')->whereNumber('review')->name('reviews.show');
        Route::get('reviews/{review}/execution-log', 'executionLog')->withoutMiddleware(HandleInertiaRequests::class)->whereNumber('review')->name('reviews.log');
        Route::post('reviews/{review}/comments', 'publishReview')->whereNumber('review')->name('reviews.comments');
        Route::post('reviews/{review}/findings/{comment}/resolution', 'resolveFinding')->whereNumber(['review', 'comment'])->name('reviews.findings.resolution');
    });
    Route::controller(SettingsController::class)->group(function () {
        Route::get('sources', 'sources')->name('sources');
        Route::get('sources/add', 'sourceForm')->name('sources.add');
        Route::post('sources/add', 'saveSource');
        Route::get('sources/{source}/edit', 'sourceForm')->whereNumber('source')->name('sources.edit');
        Route::post('sources/{source}/edit', 'saveSource')->whereNumber('source');
        Route::post('sources/{source}/import', 'importSource')->whereNumber('source')->name('sources.import');
        Route::post('sources/{source}/test', 'testSource')->whereNumber('source')->name('sources.test');
        Route::get('providers', 'providers')->name('providers');
        Route::get('providers/add', 'providerForm')->name('providers.add');
        Route::post('providers/add', 'saveProvider');
        Route::get('providers/{provider}/edit', 'providerForm')->whereNumber('provider')->name('providers.edit');
        Route::post('providers/{provider}/edit', 'saveProvider')->whereNumber('provider');
        Route::post('providers/{provider}/test', 'testOpenCodeProvider')->whereNumber('provider')->middleware('throttle:5,1')->name('providers.test');
        Route::get('projects', 'projects')->name('projects');
        Route::get('projects/add', 'projectForm')->name('projects.add');
        Route::post('projects/add', 'saveProject');
        Route::get('projects/{project}/edit', 'projectForm')->whereNumber('project')->name('projects.edit');
        Route::post('projects/{project}/edit', 'saveProject')->whereNumber('project');
        Route::post('projects/{project}/clone-cache', 'clone')->whereNumber('project')->name('projects.clone');
        Route::post('projects/{project}/sync', 'syncProject')->whereNumber('project')->name('projects.sync');
        Route::get('size-labels', 'sizeLabels')->name('sizes');
        Route::post('size-labels', 'saveSizeLabels');
        Route::post('size-labels/relabel', 'relabel')->name('sizes.relabel');
    });
});
