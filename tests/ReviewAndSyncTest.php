<?php

namespace Tests;

use App\Jobs\PipelineJob;
use App\Models\AiProvider;
use App\Models\GitSource;
use App\Models\MergeRequest;
use App\Models\PipelineTask;
use App\Models\Project;
use App\Models\Review;
use App\Models\SizeLabelPolicy;
use App\Models\User;
use App\Services\AiReviewRunner;
use App\Services\Remote\GitRemote;
use App\Services\Remote\RemoteFailure;
use App\Services\Reviews;
use App\Services\SizeLabels;
use App\Services\SyncService;
use App\Services\TaskQueue;
use Carbon\CarbonImmutable;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia as Assert;

class ReviewAndSyncTest extends TestCase
{
    use RefreshDatabase;

    private const GITHUB = 'https://api.github.com/repos/team/example';

    private const GITLAB = 'https://gitlab.example.test/api/v4/projects/71/merge_requests';

    public function test_github_sync_imports_changes_discussion_and_closes_without_duplicate_reviews(): void
    {
        Queue::fake();
        $project = $this->project();
        $project->update(['auto_review_enabled' => true]);
        $this->provider();
        $closed = false;
        Http::fake(function (Request $request) use (&$closed) {
            $path = strtok($request->url(), '?');
            $query = parse_url($request->url(), PHP_URL_QUERY) ?? '';
            $item = $this->githubRequest($closed);

            return Http::response(match ($path) {
                self::GITHUB.'/pulls' => $closed && str_contains($query, 'state=open') ? [] : [$item],
                self::GITHUB.'/pulls/12' => $item,
                self::GITHUB.'/pulls/12/files' => [$this->githubFile()],
                self::GITHUB.'/issues/12/comments' => $closed ? [] : [['id' => 19, 'body' => 'Remote note', 'user' => ['login' => 'alice']]],
                self::GITHUB.'/pulls/12/comments', self::GITHUB.'/pulls/12/reviews' => [],
                default => throw new \LogicException('Unexpected URL: '.$request->url()),
            });
        });
        $sync = app(SyncService::class);
        $this->assertSame(1, $sync->project($project)['new_mrs']);
        $mr = $project->mergeRequests()->firstOrFail();
        $this->assertSame('example.php', $mr->changes()->firstOrFail()->file_path);
        $this->assertSame('Remote note', $mr->discussions()->firstOrFail()->details['body']);
        $this->assertSame(1, $mr->reviews()->count());
        $this->assertSame(1, $sync->project($project)['updated_mrs']);
        $this->assertSame(1, $mr->reviews()->count());
        $closed = true;
        $sync->project($project);
        $this->assertSame('closed', $mr->refresh()->state);
        // Closed requests with a previously complete discussion are not polled again.
        $this->assertDatabaseHas('sync_logs', ['status' => 'completed']);
        Queue::assertPushedOn('size-labeling', PipelineJob::class);
    }

    public function test_gitlab_signed_note_refreshes_discussion_and_tombstones_removed_rows(): void
    {
        Queue::fake();
        $project = $this->project('gitlab');
        $project->source->update(['webhook_secret' => 'gitlab-test-token']);
        $note = ['id' => 5, 'body' => 'Thread note', 'author' => ['username' => 'alice'], 'resolvable' => true, 'resolved' => true];
        Http::fake([
            self::GITLAB.'/12' => Http::response($this->gitlabRequest()),
            self::GITLAB.'/12/changes' => Http::response($this->gitlabDiff()),
            self::GITLAB.'/12/discussions*' => Http::sequence()->push([['id' => 'thread', 'notes' => [$note]]])->push([]),
        ]);
        $url = '/webhooks/gitlab/'.$project->source_id.'/';
        $payload = ['project' => ['id' => 71], 'merge_request' => ['iid' => 12], 'object_attributes' => ['action' => 'create']];
        foreach (['first', 'second'] as $delivery) {
            $response = $this->postJson($url, $payload, ['X-Gitlab-Token' => 'gitlab-test-token', 'X-Gitlab-Event' => 'Note Hook', 'X-Gitlab-Event-UUID' => $delivery])->assertAccepted();
            $task = PipelineTask::where('operation', 'webhook')->where('subject_id', $response->json('event_id'))->firstOrFail();
            $this->runTask($task);
        }
        $local = $project->mergeRequests()->firstOrFail();
        $this->assertTrue($local->discussions()->firstOrFail()->details['is_resolved']);
        $this->assertNotNull($local->discussions()->firstOrFail()->deleted_at);
        $this->assertDatabaseCount('webhook_events', 2);
    }

    public function test_incremental_cursor_does_not_skip_a_request_created_mid_sync(): void
    {
        Queue::fake();
        $project = $this->project('gitlab');
        $this->travelTo(now()->startOfHour(), function () use ($project) {
            $started = now();
            $created = $started->copy()->addMinute();
            $reads = 0;
            Http::fake(function (Request $request) use ($created, &$reads) {
                $path = strtok($request->url(), '?');
                if ($path === self::GITLAB) {
                    $reads++;
                    if ($reads === 1) {
                        $this->travel(2)->minutes();
                    }
                    if ($reads <= 2) {
                        return Http::response([]);
                    }
                    parse_str(parse_url($request->url(), PHP_URL_QUERY) ?? '', $query);
                    if ($reads === 3) {
                        $this->assertTrue(CarbonImmutable::parse($query['updated_after'])->lt($created));
                    }

                    return Http::response([[...$this->gitlabRequest(), 'created_at' => $created->toIso8601String(), 'updated_at' => $created->toIso8601String()]]);
                }

                return Http::response(match ($path) {
                    self::GITLAB.'/12/changes' => $this->gitlabDiff(),
                    self::GITLAB.'/12/discussions' => [],
                    default => throw new \LogicException('Unexpected URL: '.$request->url()),
                });
            });
            $sync = app(SyncService::class);
            $this->assertSame(0, $sync->project($project)['new_mrs']);
            $this->assertTrue($project->refresh()->last_synced_at->eq($started));
            $this->assertSame(1, $sync->project($project)['new_mrs']);
        });
    }

    public function test_manual_review_records_a_snapshot_cost_and_logs_then_publishes_once(): void
    {
        Queue::fake();
        $mr = $this->mergeRequest();
        $provider = $this->provider();
        $mr->project->update(['auto_post_comments_enabled' => true]);
        Http::fake(function (Request $request) {
            $path = strtok($request->url(), '?');
            if ($path === self::GITHUB.'/pulls/12/comments' && $request->method() === 'POST') {
                return Http::response(['id' => 101]);
            }

            return Http::response(match ($path) {
                self::GITHUB.'/pulls/12' => $this->githubRequest(),
                self::GITHUB.'/pulls/12/files' => [$this->githubFile()],
                self::GITHUB.'/issues/12/comments', self::GITHUB.'/pulls/12/comments', self::GITHUB.'/pulls/12/reviews' => [],
                'https://api.openai.com/v1/chat/completions' => [
                    'choices' => [['message' => ['content' => '{"summary":"One issue","findings":[{"file":"example.php","line":1,"message":"Handle the edge case","severity":"high"}]}']]],
                    'usage' => ['prompt_tokens' => 100, 'completion_tokens' => 10],
                ],
                default => throw new \LogicException('Unexpected request: '.$path),
            });
        });
        $reviews = app(Reviews::class);
        $task = $reviews->queue($mr);
        try {
            $reviews->queue($mr);
            $this->fail('An active manual review should not be queued twice.');
        } catch (\DomainException $exception) {
            $this->assertStringContainsString('already', $exception->getMessage());
        }
        $this->runTask($task);
        $review = Review::findOrFail($task->subject_id);
        $this->assertSame('completed', $review->status);
        $this->assertSame($provider->id, $review->provider_id);
        $this->assertSame(str_repeat('a', 40), $review->diff_snapshot['revision']['head_sha']);
        $this->assertEqualsWithDelta(0.00022, (float) $review->cost_usd, 0.0000001);
        $this->assertDatabaseCount('review_execution_log_chunks', 2);
        $this->assertDatabaseHas('pipeline_tasks', ['operation' => 'comments', 'subject_id' => $review->id]);
        $reviews->publish($review, true);
        $reviews->publish($review, true);
        $this->assertSame('101', $review->comments()->firstOrFail()->external_comment_id);
        $posts = Http::recorded(fn (Request $r) => $r->method() === 'POST' && str_contains($r->url(), '/pulls/12/comments'));
        $this->assertCount(1, $posts);
        $this->assertSame('RIGHT', $posts->first()[0]['side']);
        $this->assertSame(1, $posts->first()[0]['line']);
        $this->assertStringContainsString('review-comment:', $posts->first()[0]['body']);

        $staff = User::create(['name' => 'Staff', 'email' => 'staff@example.test', 'password' => 'long-enough-for-test']);
        $staff->forceFill(['is_staff' => true])->save();
        $response = $this->actingAs($staff)->get('/dashboard/reviews/'.$review->id.'/execution-log/')->assertOk();
        $this->assertStringContainsString('Starting review', $response->streamedContent());
        $this->get('/dashboard/reviews/'.$review->id.'/')->assertInertia(fn (Assert $page) => $page
            ->component('Review', false)->where('findings.0.content', 'Handle the edge case'));
        $this->get('/dashboard/merge-requests/'.$mr->id.'/')->assertInertia(fn (Assert $page) => $page
            ->component('MergeRequest', false)->where('mr.id', $mr->id));
    }

    public function test_stale_snapshot_blocks_publication_but_existing_marker_is_recovered(): void
    {
        $mr = $this->mergeRequest('gitlab');
        $provider = $this->provider();
        $reviews = app(Reviews::class);
        $review = $mr->reviews()->create(['provider_id' => $provider->id, 'source_branch' => 'feat', 'target_branch' => 'main', 'status' => 'completed', 'diff_snapshot' => ['revision' => ['head_sha' => 'old']]]);
        $values = ['file_path' => 'example.php', 'comment_type' => 'issue', 'severity' => 'high', 'content' => 'Check this'];
        $existing = $review->comments()->create($values);
        $stale = $review->comments()->create($values);
        Http::fake([
            self::GITLAB.'/12/discussions*' => Http::response([['notes' => [['id' => 86, 'body' => '<!-- merge-pipeline: review-comment:'.$existing->id.' -->']]]]),
            self::GITLAB.'/12/changes*' => Http::response($this->gitlabDiff()),
        ]);
        $reviews->publish($review, false);
        $this->assertSame('86', $existing->refresh()->external_comment_id);
        $this->assertSame('blocked', $stale->refresh()->publication_status);
        Http::assertNotSent(fn (Request $r) => $r->method() === 'POST');
    }

    public function test_github_ref_race_does_not_return_a_review_snapshot(): void
    {
        $project = $this->project();
        $changed = $this->githubRequest();
        $changed['head']['sha'] = str_repeat('c', 40);
        Http::fake([self::GITHUB.'/pulls/12' => Http::sequence()->push($this->githubRequest())->push($changed), self::GITHUB.'/pulls/12/files*' => Http::response([$this->githubFile()])]);
        $this->expectException(RemoteFailure::class);
        GitRemote::for($project->source)->snapshot($project, '12');
    }

    public function test_cancelled_review_never_calls_a_provider(): void
    {
        Queue::fake();
        Http::preventStrayRequests();
        $mr = $this->mergeRequest();
        $this->provider();
        $task = app(Reviews::class)->queue($mr);
        $this->assertTrue(app(TaskQueue::class)->cancel($task));
        $this->runTask($task);
        $this->assertDatabaseHas('reviews', ['id' => $task->subject_id, 'status' => 'cancelled']);
        Http::assertNothingSent();
    }

    public function test_size_labels_only_replace_managed_labels_and_use_policy_revision(): void
    {
        $mr = $this->mergeRequest('gitlab');
        $path = self::GITLAB.'/12';
        Http::fake(function (Request $request) use ($path) {
            if ($request->method() === 'PUT') {
                return Http::response([]);
            }
            if (str_starts_with($request->url(), $path.'/changes?')) {
                return Http::response($this->gitlabDiff());
            }

            return Http::response([...$this->gitlabRequest(), 'labels' => ['size/L', 'needs-review']]);
        });
        app(SizeLabels::class)->apply($mr);
        app(SizeLabels::class)->apply($mr);
        $this->assertDatabaseHas('merge_request_size_results', ['label' => 'size/XS', 'changed_lines' => 2, 'policy_revision' => SizeLabelPolicy::current()->revision]);
        $sent = Http::recorded(fn (Request $r) => $r->method() === 'PUT');
        $this->assertCount(1, $sent);
        $this->assertSame(['add_labels' => 'size/XS', 'remove_labels' => 'size/L'], $sent->first()[0]->data());
    }

    public function test_staff_can_configure_integrations_and_secrets_never_render(): void
    {
        $staff = User::create(['name' => 'Staff', 'email' => 'staff@example.test', 'password' => 'long-enough-for-test']);
        $staff->forceFill(['is_staff' => true])->save();
        $this->post('/admin/login', ['email' => $staff->email, 'password' => 'long-enough-for-test'])->assertRedirect('/dashboard');
        $values = ['name' => 'GitHub', 'source_type' => 'github', 'base_url' => 'https://api.github.com', 'access_token' => 'fake-test-token', 'is_active' => 1, 'sync_enabled' => 1];
        $this->get('/dashboard/sources/add')->assertOk();
        $this->post('/dashboard/sources/add', $values)->assertRedirect('/dashboard/sources');
        $source = GitSource::firstOrFail();
        $this->get('/dashboard/sources/'.$source->id.'/edit')->assertOk()->assertDontSee('fake-test-token');
        $this->post('/dashboard/sources/'.$source->id.'/edit', [...$values, 'access_token' => '', 'name' => 'Edited'])->assertRedirect('/dashboard/sources');
        $this->assertSame('fake-test-token', $source->refresh()->access_token);
        $this->assertSame('Edited', $source->name);
        $this->post('/admin/logout')->assertRedirect('/admin/login');
        $this->get('/dashboard/projects')->assertRedirect('/admin/login');
    }

    public function test_staff_can_discover_projects_edit_provider_and_change_size_thresholds(): void
    {
        Queue::fake();
        $this->staff();
        $git = GitSource::create(['name' => 'Team GitLab', 'source_type' => 'gitlab', 'base_url' => 'https://gitlab.example.test/api/v4', 'access_token' => 'test-token']);
        Http::fake([
            'https://gitlab.example.test/api/v4/user' => Http::response(['id' => 1]),
            'https://gitlab.example.test/api/v4/projects?*' => Http::response([['id' => 94, 'name' => 'example', 'path_with_namespace' => 'team/example', 'web_url' => 'https://gitlab.example.test/team/example', 'http_url_to_repo' => 'https://gitlab.example.test/team/example.git']]),
        ]);
        $this->get('/dashboard/sources')->assertOk()->assertSee('Team GitLab');
        $this->post('/dashboard/sources/'.$git->id.'/test')->assertSessionHas('status');
        $this->post('/dashboard/sources/'.$git->id.'/import')->assertSessionHas('status');
        $this->runTask(PipelineTask::where('operation', 'source')->firstOrFail());
        $project = $git->projects()->firstOrFail();
        $this->assertSame('94', $project->external_id);
        $this->assertDatabaseHas('pipeline_tasks', ['operation' => 'sync', 'subject_id' => $project->id]);
        $this->get('/dashboard/projects')->assertInertia(fn (Assert $page) => $page->where('items.data.0.full_name', 'team/example'));
        $this->post('/dashboard/projects/'.$project->id.'/sync')->assertSessionHas('status');
        $this->post('/dashboard/sync')->assertSessionHas('status');
        $this->assertDatabaseCount('pipeline_tasks', 2);
        $this->get('/dashboard/projects/add')->assertOk();
        $this->get('/dashboard/projects/'.$project->id.'/edit')->assertInertia(fn (Assert $page) => $page
            ->component('ProjectForm', false)->where('editing', true)->has('values.auto_review_enabled'));
        $this->post('/dashboard/projects/'.$project->id.'/edit', ['clone_url' => $project->clone_url, 'is_active' => 1, 'auto_review_enabled' => 1, 'review_on_draft' => 1, 'auto_post_comments_enabled' => 0])->assertRedirect('/dashboard/projects');
        $this->assertTrue($project->refresh()->review_on_draft);
        $form = ['name' => 'Anthropic', 'provider_type' => 'anthropic', 'model_name' => 'test-model', 'api_key' => 'provider-secret', 'temperature' => 0.1, 'max_tokens_per_request' => 1000,
            'input_cost_per_million' => 1, 'output_cost_per_million' => 2, 'is_active' => 1, 'is_default' => 1];
        $old = $this->provider();
        $this->get('/dashboard/providers/add')->assertOk();
        $this->post('/dashboard/providers/add', $form)->assertRedirect('/dashboard/providers');
        $this->assertFalse($old->refresh()->is_default);
        $new = AiProvider::where('name', 'Anthropic')->firstOrFail();
        $this->get('/dashboard/providers/'.$new->id.'/edit')->assertOk()->assertDontSee('provider-secret');
        $this->post('/dashboard/providers/'.$new->id.'/edit', [...$form, 'api_base_url' => 'https://anthropic.example.test/v1', 'api_key' => ''])->assertRedirect('/dashboard/providers');
        $this->assertNull($new->refresh()->api_key);
        $this->get('/dashboard/size-labels')->assertOk();
        $this->post('/dashboard/size-labels', ['enabled' => 1, 'xs_max' => 30, 's_max' => 20, 'm_max' => 80, 'l_max' => 120])->assertSessionHasErrors('s_max');
        $this->post('/dashboard/size-labels', ['enabled' => 1, 'xs_max' => 10, 's_max' => 20, 'm_max' => 80, 'l_max' => 120])->assertRedirect('/dashboard/size-labels');
        $this->assertSame(2, (int) SizeLabelPolicy::current()->revision);
        $this->post('/dashboard/size-labels/relabel')->assertRedirect('/dashboard/size-labels');
        $this->get('/dashboard/sync-logs')->assertOk();
    }

    public function test_filtered_reviews_queue_controls_and_local_resolution(): void
    {
        Queue::fake();
        $this->staff();
        $mr = $this->mergeRequest();
        $provider = $this->provider();
        $prefix = '/dashboard/merge-requests';
        $this->get($prefix.'?status=&project='.$mr->project_id.'&author=ali&name=Example&review_status=none')->assertOk()->assertSee('Example MR');
        $this->post($prefix.'/review-filtered', ['author' => 'alice'])->assertSessionHas('status');
        $this->post($prefix.'/'.$mr->id.'/review')->assertSessionHas('error');
        $this->getJson('/dashboard/queue-status')->assertOk()->assertJsonPath('counts.pending', 1)->assertHeader('Cache-Control', 'no-store, private');
        $task = PipelineTask::where('operation', 'review')->firstOrFail();
        $this->postJson('/dashboard/queue-status/jobs/'.$task->id.'/cancel')->assertOk()->assertJson(['ok' => true]);
        $this->postJson('/dashboard/queue-status/jobs/'.$task->id.'/cancel')->assertConflict();
        $this->get($prefix.'?review_status=cancelled')->assertOk()->assertSee('Example MR');
        $this->post($prefix.'/'.$mr->id.'/comments')->assertSessionHas('error');
        $review = $mr->reviews()->create(['provider_id' => $provider->id, 'status' => 'completed', 'source_branch' => 'feat', 'target_branch' => 'main']);
        $finding = $review->comments()->create(['file_path' => 'example.php', 'comment_type' => 'issue', 'severity' => 'high', 'content' => 'Fixture']);
        $this->post('/dashboard/reviews/'.$review->id.'/findings/'.$finding->id.'/resolution', ['resolved' => 1])->assertSessionHas('status');
        $this->assertNotNull($finding->refresh()->resolved_at);
        $this->post($prefix.'/'.$mr->id.'/comments')->assertSessionHas('status');
        $this->get('/dashboard/reviews')->assertOk()->assertSee('Example MR');
    }

    public function test_github_size_labels_and_remote_state_changes(): void
    {
        Queue::fake();
        $this->staff();
        $mr = $this->mergeRequest();
        $mr->update(['external_updated_at' => now()->subSecond()]);
        Http::fake(function (Request $request) {
            $path = strtok($request->url(), '?');

            return match ([$request->method(), $path]) {
                ['GET', self::GITHUB.'/issues/12/labels'] => Http::response([['name' => 'size/L'], ['name' => 'needs-review']]),
                ['GET', self::GITHUB.'/labels/size%2FXS'] => Http::response([], 404),
                ['POST', self::GITHUB.'/labels'], ['POST', self::GITHUB.'/issues/12/labels'] => Http::response([], 201),
                ['DELETE', self::GITHUB.'/issues/12/labels/size%2FL'] => Http::response(null, 204),
                ['PATCH', self::GITHUB.'/pulls/12'] => Http::response([]),
                ['GET', self::GITHUB.'/pulls/12'] => Http::response([...$this->githubRequest(true)]),
                ['GET', self::GITHUB.'/pulls/12/files'] => Http::response([$this->githubFile()]),
                default => throw new \LogicException($request->method().' '.$request->url()),
            };
        });
        $remote = GitRemote::for($mr->project->source);
        $remote->replaceSizeLabel($mr->project, '12', 'size/XS');
        Http::assertNotSent(fn (Request $request) => $request->method() === 'DELETE' && str_contains($request->url(), 'needs-review'));
        $this->post('/dashboard/merge-requests/'.$mr->id.'/state', ['action' => 'close'])->assertSessionHas('status');
        $this->assertSame('closed', $mr->refresh()->state);
    }

    public function test_anthropic_provider_budget_and_headers(): void
    {
        $mr = $this->mergeRequest();
        $provider = AiProvider::create(['name' => 'Anthropic', 'provider_type' => 'anthropic', 'model_name' => 'fixture', 'api_key' => 'fixture-key']);
        Http::fake(['https://api.anthropic.com/v1/messages' => Http::response(['content' => [['text' => 'Review text']], 'usage' => ['input_tokens' => 42, 'output_tokens' => 11]])]);
        $runner = app(AiReviewRunner::class);
        $result = $runner->run($provider, $mr, ['changes' => []], fn () => null, fn () => false);
        $this->assertSame('Review text', $result['content']);
        $this->assertSame(11, $result['output']);
        Http::assertSent(fn (Request $request) => $request->hasHeader('x-api-key', 'fixture-key') && ! $request->hasHeader('Authorization'));
        $provider->output_cost_per_million = 20000;
        $this->expectExceptionMessage('estimated cost limit');
        $runner->run($provider, $mr, ['changes' => []], fn () => null, fn () => false);
    }

    public function test_gitlab_inline_comments_include_all_three_revision_shas(): void
    {
        $mr = $this->mergeRequest('gitlab');
        $remote = GitRemote::for($mr->project->source);
        Http::fake([self::GITLAB.'/12/discussions' => Http::response(['notes' => [['id' => 12]]])]);
        $refs = $this->gitlabDiff()['diff_refs'];
        $id = $remote->postComment($mr->project, '12', ['side' => 'old', 'old_path' => 'old.php', 'new_path' => 'new.php', 'new_line' => null, 'old_line' => 6], $refs, 'Fixture comment');
        $this->assertSame('12', $id);
        $this->assertSame(['old_path' => 'old.php', 'new_path' => 'new.php', 'old_line' => 6, ...$refs, 'position_type' => 'text'], Http::recorded()->first()[0]['position']);
    }

    public function test_automatic_review_rechecks_eligibility_before_calling_the_provider(): void
    {
        Queue::fake();
        Http::preventStrayRequests();
        $mr = $this->mergeRequest();
        $this->provider();
        $reviewer = app(Reviews::class);
        $this->assertNull($reviewer->queue($mr, automatic: true));
        $mr->project->update(['auto_review_enabled' => true]);
        $mr->update(['state' => 'draft']);
        $this->assertNull($reviewer->queue($mr, automatic: true));
        $mr->project->update(['review_on_draft' => true]);
        $task = $reviewer->queue($mr, automatic: true);
        $mr->update(['source_sha' => str_repeat('c', 40)]);
        $this->runTask($task);
        $this->assertSame('cancelled', $task->refresh()->status);
        $this->assertDatabaseHas('reviews', ['status' => 'cancelled', 'id' => $task->subject_id]);
        Http::assertNothingSent();
    }

    public function test_review_dispatch_failure_does_not_leave_a_permanent_reservation(): void
    {
        $mr = $this->mergeRequest();
        $this->provider();
        Bus::shouldReceive('dispatch')->once()->andThrow(new \RuntimeException('Broker is down'));
        $task = app(Reviews::class)->queue($mr);
        $this->assertSame('failed', $task->refresh()->status);
        $this->assertDatabaseHas('reviews', ['id' => $task->subject_id, 'status' => 'failed', 'error_message' => 'Could not dispatch the review.']);
    }

    public function test_failed_provider_review_can_be_retried_or_finalized_without_findings(): void
    {
        Queue::fake();
        $mr = $this->mergeRequest();
        $this->provider();
        Http::fake([
            self::GITHUB.'/pulls/12' => Http::response($this->githubRequest()),
            self::GITHUB.'/pulls/12/files*' => Http::response([$this->githubFile()]),
            'https://api.openai.com/v1/chat/completions' => Http::response(['error' => 'provider unavailable'], 503),
        ]);
        $task = app(Reviews::class)->queue($mr);
        try {
            $this->runTask($task);
            $this->fail('Temporary provider errors should be passed to the queue for retry.');
        } catch (\RuntimeException $error) {
            $this->assertSame('pending', $task->refresh()->status);
            $this->assertDatabaseHas('reviews', ['id' => $task->subject_id, 'status' => 'pending']);
            (new PipelineJob($task->id))->failed($error);
        }
        $this->assertDatabaseHas('reviews', ['id' => $task->subject_id, 'status' => 'failed']);
        $this->assertDatabaseCount('review_comments', 0);
        $this->assertDatabaseHas('pipeline_tasks', ['id' => $task->id, 'status' => 'failed']);
    }

    private function project(string $kind = 'github'): Project
    {
        $source = GitSource::create(['name' => $kind, 'source_type' => $kind, 'base_url' => $kind === 'github' ? 'https://api.github.com' : 'https://gitlab.example.test/api/v4', 'access_token' => 'fake-git-token']);

        return $source->projects()->create(['external_id' => '71', 'name' => 'example', 'full_name' => 'team/example', 'web_url' => 'https://github.com/team/example', 'clone_url' => 'https://github.com/team/example.git']);
    }

    private function mergeRequest(string $kind = 'github'): MergeRequest
    {
        return $this->project($kind)->mergeRequests()->create(['external_id' => '71', 'external_iid' => '12', 'title' => 'Example MR', 'state' => 'opened', 'source_branch' => 'feat', 'target_branch' => 'main', 'source_sha' => str_repeat('a', 40), 'author_username' => 'alice', 'web_url' => 'https://github.com/team/example/pull/12', 'opened_at' => now()->subDay(), 'external_updated_at' => now()]);
    }

    private function provider(): AiProvider
    {
        return AiProvider::create(['name' => 'Test provider', 'provider_type' => 'openai', 'model_name' => 'fake-model', 'is_default' => true, 'input_cost_per_million' => 2, 'output_cost_per_million' => 2]);
    }

    private function githubRequest(bool $closed = false): array
    {
        return ['id' => 71, 'number' => 12, 'title' => 'Example MR', 'user' => ['login' => 'alice'], 'html_url' => 'https://github.com/team/example/pull/12',
            'head' => ['ref' => 'feat', 'sha' => str_repeat('a', 40)], 'base' => ['ref' => 'main', 'sha' => str_repeat('b', 40)], 'changed_files' => 1,
            'state' => $closed ? 'closed' : 'open', 'closed_at' => $closed ? now()->toIso8601String() : null, 'created_at' => now()->subDay()->toIso8601String(), 'updated_at' => now()->toIso8601String()];
    }

    private function githubFile(): array
    {
        return ['filename' => 'example.php', 'status' => 'modified', 'patch' => "@@ -1 +1 @@\n-before\n+after", 'additions' => 1, 'deletions' => 1];
    }

    private function gitlabRequest(): array
    {
        return ['id' => 71, 'iid' => 12, 'title' => 'Example MR', 'state' => 'opened', 'source_branch' => 'feat', 'target_branch' => 'main', 'sha' => str_repeat('a', 40), 'web_url' => 'https://gitlab.example.test/team/example/-/merge_requests/12', 'created_at' => now()->subDay()->toIso8601String(), 'updated_at' => now()->toIso8601String()];
    }

    private function gitlabDiff(): array
    {
        return ['diff_refs' => ['head_sha' => str_repeat('a', 40), 'base_sha' => str_repeat('b', 40), 'start_sha' => str_repeat('b', 40)], 'changes' => [['old_path' => 'example.php', 'new_path' => 'example.php', 'diff' => "@@ -1 +1 @@\n-before\n+after"]]];
    }

    private function runTask(PipelineTask $task): void
    {
        app()->call([new PipelineJob($task->id), 'handle']);
    }

    private function staff(): void
    {
        $staff = User::create(['name' => 'Staff', 'email' => 'staff@example.test', 'password' => 'long-enough-for-test']);
        $staff->forceFill(['is_staff' => true])->save();
        $this->actingAs($staff);
    }
}
