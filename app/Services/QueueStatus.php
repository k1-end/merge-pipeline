<?php

namespace App\Services;

use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Redis;
use Throwable;

class QueueStatus
{
    private const HEARTBEATS = 'pipeline:worker-heartbeats';

    public function heartbeat(string $connection, bool $busy): void
    {
        if ($connection !== 'redis') {
            return;
        }
        try {
            $redis = Redis::connection(config('queue.connections.redis.connection'));
            $now = time();
            $redis->zadd(self::HEARTBEATS, $now + ($busy ? 925 : 30), gethostname().':'.getmypid());
            $redis->zremrangebyscore(self::HEARTBEATS, '-inf', $now);
        } catch (Throwable) {
            // Monitoring must not prevent a worker from processing jobs.
        }
    }

    public function broker(): array
    {
        $unavailable = ['available' => false, 'workers' => null, 'queues' => []];
        if (config('queue.default') !== 'redis') {
            return $unavailable;
        }
        try {
            return Cache::remember('pipeline:broker-status', 4, function () {
                $queue = Queue::connection('redis');
                $redis = Redis::connection(config('queue.connections.redis.connection'));

                return ['available' => true, 'workers' => (int) $redis->zcount(self::HEARTBEATS, time() + 1, '+inf'), 'queues' => [
                    'default' => ['waiting' => $queue->pendingSize('default'), 'delayed' => $queue->delayedSize('default'), 'reserved' => $queue->reservedSize('default')],
                    'size-labeling' => ['waiting' => $queue->pendingSize('size-labeling'), 'delayed' => $queue->delayedSize('size-labeling'), 'reserved' => $queue->reservedSize('size-labeling')],
                ]];
            });
        } catch (Throwable) {
            return $unavailable;
        }
    }
}
