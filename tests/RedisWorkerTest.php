<?php

namespace Tests;

use App\Models\GitSource;
use App\Models\PipelineTask;
use App\Services\QueueStatus;
use App\Services\TaskQueue;
use Illuminate\Foundation\Testing\DatabaseMigrations;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Str;

class RedisWorkerTest extends TestCase
{
    use DatabaseMigrations;

    public function test_actual_redis_worker_consumes_a_durable_task(): void
    {
        if (! getenv('RUN_REDIS_TESTS')) {
            $this->markTestSkipped('Set RUN_REDIS_TESTS=1 to test with Redis.');
        }
        config(['queue.default' => 'redis', 'cache.default' => 'redis', 'queue.connections.redis.queue' => '{pipeline-test-'.Str::uuid().'}']);
        // Reserve a unique queue name without mutating any other deployment's queues.
        $queue = config('queue.connections.redis.queue');
        config(['queue.connections.redis.connection' => 'pipeline_test', 'database.redis.pipeline_test' => config('database.redis.default'), 'database.redis.options.prefix' => $queue.':']);
        $source = GitSource::create(['name' => 'Disabled fixture', 'source_type' => 'gitlab', 'is_active' => false, 'base_url' => 'https://example.test/api/v4']);
        Http::preventStrayRequests();
        $task = app(TaskQueue::class)->enqueue('source', $source->id);
        $this->assertSame('pending', $task->refresh()->status);
        $this->assertSame(0, Artisan::call('queue:work', ['connection' => 'redis', '--queue' => 'default', '--once' => true, '--quiet' => true]));
        $this->assertSame('completed', PipelineTask::findOrFail($task->id)->status);
        $broker = app(QueueStatus::class)->broker();
        $this->assertTrue($broker['available']);
        $this->assertGreaterThanOrEqual(1, $broker['workers']);
        $this->assertSame(0, $broker['queues']['default']['waiting']);
        Http::assertNothingSent();
    }
}
