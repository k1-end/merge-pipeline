<?php

namespace Tests;

use App\Jobs\PipelineJob;
use App\Models\GitSource;
use App\Models\User;
use App\Models\WebhookEvent;
use App\Services\DiffLocation;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Queue;
use Inertia\Testing\AssertableInertia as Assert;

class PipelineTest extends TestCase
{
    use RefreshDatabase;

    public function test_inertia_login_preserves_an_intended_raw_url(): void
    {
        $staff = User::create(['name' => 'Staff', 'email' => 'staff@example.test', 'password' => 'not-a-real-password']);
        $staff->forceFill(['is_staff' => true])->save();
        $log = route('reviews.log', 1);

        $this->get($log)->assertRedirect('/admin/login');
        $this->post('/admin/login', ['email' => $staff->email, 'password' => 'not-a-real-password'], ['X-Inertia' => 'true'])
            ->assertStatus(409)->assertHeader('X-Inertia-Location', $log);
    }

    public function test_admin_pages_use_inertia(): void
    {
        $this->get('/admin/login')->assertInertia(fn (Assert $page) => $page->component('Login', false));
        $staff = User::create(['name' => 'Staff', 'email' => 'staff@example.test', 'password' => 'not-a-real-password']);
        $staff->forceFill(['is_staff' => true])->save();
        $this->actingAs($staff);

        foreach ([
            'merge-requests' => 'MergeRequests', 'reviews' => 'Reviews', 'sync-logs' => 'SyncLogs',
            'projects' => 'Projects', 'projects/add' => 'ProjectForm', 'sources' => 'ConfigurationList',
            'sources/add' => 'SourceForm', 'providers' => 'ConfigurationList', 'providers/add' => 'ProviderForm',
            'size-labels' => 'SizeLabels',
        ] as $path => $component) {
            $this->get('/dashboard/'.$path)->assertInertia(fn (Assert $page) => $page->component($component, false));
        }
    }

    public function test_dashboard_requires_staff_and_health_is_public(): void
    {
        $this->get('/health/')->assertOk();
        $this->get('/dashboard/')->assertRedirect('/admin/login');
        $user = User::create(['name' => 'User', 'email' => 'user@example.test', 'password' => 'not-a-real-password']);
        $this->actingAs($user)->get('/dashboard/')->assertForbidden();
        $user->forceFill(['is_staff' => true])->save();
        $this->get('/dashboard/')->assertOk()->assertSee('Merge Pipeline');
        $manifest = public_path('build/manifest.json');
        $this->get('/dashboard', [
            'X-Inertia' => 'true',
            'X-Inertia-Version' => is_file($manifest) ? hash_file('xxh128', $manifest) : '',
        ])
            ->assertOk()
            ->assertHeader('X-Inertia', 'true')
            ->assertJsonPath('component', 'Dashboard')
            ->assertJsonPath('props.metrics.active', 0)
            ->assertJsonPath('props.actions.queue', '/dashboard/queue-status');
    }

    public function test_horizon_dashboard_and_api_require_staff_even_in_local_environment(): void
    {
        $this->app->instance('env', 'local');
        $this->get('/horizon')->assertRedirect('/admin/login');
        $this->getJson('/horizon/api/stats')->assertUnauthorized();

        $user = User::create(['name' => 'User', 'email' => 'user@example.test', 'password' => 'not-a-real-password']);
        $this->actingAs($user)->get('/horizon')->assertForbidden();
        $this->getJson('/horizon/api/stats')->assertForbidden();

        $user->forceFill(['is_staff' => true])->save();
        $this->get('/horizon')->assertOk()->assertSee('<title>Horizon', false);
    }

    public function test_webhook_verifies_raw_bytes_and_deduplicates_delivery(): void
    {
        Queue::fake();
        $source = GitSource::create(['name' => 'GitHub', 'source_type' => 'github', 'base_url' => 'https://api.github.com', 'webhook_secret' => 'example-secret']);
        $this->assertNotSame('example-secret', $source->getRawOriginal('webhook_secret'));
        $url = '/webhooks/github/'.$source->id.'/';
        $payload = '{"action":"opened", "repository":{"id":9}}';
        $this->call('POST', $url, content: $payload)->assertUnauthorized();
        $server = ['HTTP_X_HUB_SIGNATURE_256' => 'sha256='.hash_hmac('sha256', $payload, 'example-secret'), 'HTTP_X_GITHUB_DELIVERY' => 'delivery-1', 'HTTP_X_GITHUB_EVENT' => 'pull_request'];
        $this->call('POST', $url, server: $server, content: $payload)->assertAccepted();
        $this->call('POST', $url, server: $server, content: $payload)->assertAccepted();
        $this->assertDatabaseCount('webhook_events', 1);
        $this->assertArrayNotHasKey('x-hub-signature-256', WebhookEvent::firstOrFail()->headers);
        Queue::assertPushed(PipelineJob::class, 1);
    }

    public function test_diff_anchor_handles_deletions_and_refuses_partial_hunks(): void
    {
        $change = ['file_path' => 'new.php', 'old_path' => 'old.php', 'diff' => "@@ -5,2 +5,1 @@\n-deleted\n context"];
        $position = DiffLocation::resolve([$change], 'old.php', 5, 'old');
        $this->assertSame(5, $position['old_line']);
        $this->assertNull($position['new_line']);
        $this->assertFalse($position['fallback']);
        $change['diff'] = "@@ -5,2 +5,1 @@\n-deleted";
        $this->assertNull(DiffLocation::resolve([$change], 'old.php', 5, 'old'));
    }

    public function test_webhook_rejects_bad_metadata_and_large_bodies(): void
    {
        Queue::fake();
        $source = GitSource::create(['name' => 'GitLab', 'source_type' => 'gitlab', 'base_url' => 'https://gitlab.example.test', 'webhook_secret' => 'fixture']);
        $url = '/webhooks/gitlab/'.$source->id.'/';
        $this->call('POST', $url, server: ['HTTP_X_GITLAB_TOKEN' => 'fixture'], content: 'not JSON')->assertBadRequest();
        $this->call('POST', $url, server: ['HTTP_X_GITLAB_TOKEN' => 'fixture', 'HTTP_X_GITLAB_EVENT_UUID' => 'bad delivery'], content: '{}')->assertBadRequest();
        $this->call('POST', $url, server: ['HTTP_X_GITLAB_TOKEN' => 'fixture'], content: str_repeat('x', 2 * 1024 * 1024 + 1))->assertStatus(413);
        Queue::assertNothingPushed();
    }

    public function test_staff_login_is_rate_limited_and_never_flashes_passwords(): void
    {
        for ($attempt = 0; $attempt < 6; $attempt++) {
            $response = $this->post('/admin/login', ['email' => 'unknown@example.test', 'password' => 'wrong-password']);
            $response->assertSessionHasErrors(['email' => $attempt < 5 ? 'The credentials could not be verified.' : 'Too many login attempts. Try again in a minute.']);
            $response->assertSessionMissing('_old_input.password');
        }
        $this->assertGuest();
    }
}
