<?php

namespace App\Http\Controllers;

use App\Models\GitSource;
use App\Models\PipelineTask;
use App\Models\WebhookEvent;
use App\Services\TaskQueue;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\DB;

class WebhookController
{
    public function receive(Request $request, string $type, int $source, TaskQueue $tasks): JsonResponse
    {
        $body = $request->getContent();
        if (strlen($body) > 2 * 1024 * 1024) {
            return response()->json(['error' => 'Payload too large'], 413);
        }
        $git = GitSource::where('source_type', $type)->where('is_active', true)->findOrFail($source);
        $github = $type === 'github';
        $signature = $request->header($github ? 'X-Hub-Signature-256' : 'X-Gitlab-Token') ?? '';
        $secret = $git->webhook_secret;
        if (! $secret || ! $signature || ! hash_equals($github ? 'sha256='.hash_hmac('sha256', $body, $secret) : $secret, $signature)) {
            return response()->json(['error' => 'Invalid signature'], 401);
        }
        $data = json_decode($body, true, flags: JSON_BIGINT_AS_STRING);
        if (! is_array($data) || ! str_starts_with(ltrim($body), '{')) {
            return response()->json(['error' => 'Invalid JSON'], 400);
        }
        $delivery = $request->header($github ? 'X-GitHub-Delivery' : 'X-Gitlab-Event-UUID');
        $eventType = $request->header($github ? 'X-GitHub-Event' : 'X-Gitlab-Event', 'unknown');
        if (($delivery !== null && ! preg_match('/\A[\x21-\x7e]{1,255}\z/', $delivery)) || ! preg_match('/\A[\x20-\x7e]{1,100}\z/', $eventType)) {
            return response()->json(['error' => 'Invalid delivery metadata'], 400);
        }
        [$event, $task] = DB::transaction(function () use ($request, $git, $delivery, $eventType, $data, $tasks) {
            // Serialize delivery reservation with retries after a broker outage.
            GitSource::whereKey($git->id)->lockForUpdate()->firstOrFail();
            $values = ['source_id' => $git->id, 'delivery_id' => $delivery, 'event_type' => $eventType, 'payload' => $data,
                'headers' => array_intersect_key($request->headers->all(), array_flip(['content-type', 'x-github-event', 'x-github-delivery', 'x-gitlab-event', 'x-gitlab-event-uuid']))];
            $event = $delivery === null ? WebhookEvent::create($values) : WebhookEvent::firstOrCreate(['source_id' => $git->id, 'delivery_id' => $delivery], $values);
            $outstanding = PipelineTask::where('operation', 'webhook')->where('subject_id', $event->id)->whereIn('status', ['pending', 'processing'])->exists();

            return [$event, ! $outstanding && ! $event->processed_at ? $tasks->enqueue('webhook', $event->id) : null];
        });
        if ($task?->refresh()->status === 'failed') {
            return response()->json(['error' => 'Webhook could not be queued'], 503);
        }

        return response()->json(['status' => 'accepted', 'event_id' => $event->id], 202);
    }
}
