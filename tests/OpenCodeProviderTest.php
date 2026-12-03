<?php

namespace Tests;

use App\Models\AiProvider;
use App\Models\PipelineTask;
use App\Models\User;
use App\Services\AiReviewRunner;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\File;
use Inertia\Testing\AssertableInertia as Assert;

class OpenCodeProviderTest extends TestCase
{
    use RefreshDatabase;

    public function test_staff_can_manage_the_worker_settings_without_displaying_secrets(): void
    {
        $this->signIn();
        $this->post(route('providers.add'), $this->form())->assertRedirect(route('providers'));
        $provider = AiProvider::sole();
        $this->assertSame('responses', $provider->opencode_transport);
        $this->assertSame('fixture-key', $provider->api_key);
        $this->assertSame(['x-openai-actor-authorization' => 'fixture-header'], $provider->opencode_headers);
        $this->assertStringNotContainsString('fixture-header', $provider->getRawOriginal('opencode_headers'));
        $this->assertArrayNotHasKey('opencode_headers', $provider->toArray());
        $this->get(route('providers.edit', $provider))->assertOk()->assertInertia(fn (Assert $page) => $page
            ->where('connection.testUrl', route('providers.test', $provider, absolute: false))
            ->missing('values.api_key')->missing('values.opencode_headers'))
            ->assertDontSee('fixture-key')->assertDontSee('fixture-header');

        $this->post(route('providers.edit', $provider), $this->form(['api_key' => '', 'opencode_headers' => '', 'opencode_reasoning_effort' => 'medium']))
            ->assertRedirect(route('providers'));
        $this->assertSame('fixture-key', $provider->fresh()->api_key);
        $this->assertSame('medium', $provider->fresh()->opencode_reasoning_effort);
        $this->assertSame(['x-openai-actor-authorization' => 'fixture-header'], $provider->fresh()->opencode_headers);

        $this->post(route('providers.edit', $provider), $this->form(['api_key' => '', 'opencode_headers' => '', 'opencode_clear_headers' => '1']))
            ->assertRedirect(route('providers'));
        $this->assertNull($provider->fresh()->opencode_headers);
    }

    public function test_unapproved_endpoints_and_config_expressions_are_rejected_without_flashing_secrets(): void
    {
        $this->signIn();
        $this->post(route('providers.add'), $this->form(['api_base_url' => 'https://unapproved.test/v1']))
            ->assertSessionHasErrors('api_base_url')->assertSessionMissing('_old_input.api_key')->assertSessionMissing('_old_input.opencode_headers');
        $this->post(route('providers.add'), $this->form(['opencode_headers' => '{"x-example":"{file:/path}"}']))
            ->assertSessionHasErrors('opencode_headers');
        $this->post(route('providers.add'), $this->form(['opencode_transport' => 'some-package']))
            ->assertSessionHasErrors('opencode_transport');
        $this->assertDatabaseCount('ai_providers', 0);
    }

    public function test_switching_to_another_gateway_does_not_forward_old_credentials(): void
    {
        $this->signIn();
        $this->post(route('providers.add'), $this->form())->assertRedirect(route('providers'));
        $provider = AiProvider::sole();
        $change = ['api_base_url' => 'https://another.test/v1', 'opencode_headers' => '', 'api_key' => ''];
        $this->post(route('providers.edit', $provider), $this->form($change))->assertSessionHasErrors('api_key');
        $this->post(route('providers.edit', $provider), $this->form(array_replace($change, ['api_key' => 'new-key'])))
            ->assertRedirect(route('providers'));
        $this->assertSame('new-key', $provider->fresh()->api_key);
        $this->assertNull($provider->fresh()->opencode_headers);
    }

    public function test_connection_check_requires_staff_and_runs_the_configured_model_without_a_diff(): void
    {
        $this->signIn();
        $this->post(route('providers.add'), $this->form())->assertRedirect(route('providers'));
        $provider = AiProvider::sole();
        $url = route('providers.test', $provider);
        $this->actingAs(User::create(['name' => 'Member', 'email' => 'member@example.test', 'password' => 'fixture-password']));
        $this->post($url)->assertForbidden();

        $binary = tempnam(sys_get_temp_dir(), 'pipeline-test-opencode-');
        try {
            $this->signIn();
            File::put($binary, '#!/usr/bin/env php'."\n".<<<'PHP'
                <?php
                $path = getenv('OPENCODE_CONFIG');
                $config = json_decode(file_get_contents($path), true);
                $provider = $config['providers']['gateway'];
                if ((fileperms($path) & 0777) !== 0600 || ! in_array('--model=gateway/sol', $argv, true)
                    || ! in_array('merge-pipeline-connection-test', $argv, true)
                    || $config['agents']['merge-pipeline-connection-test']['permissions'] !== [['action' => '*', 'resource' => '*', 'effect' => 'deny']]
                    || str_contains(implode(' ', $argv), '--file=') || getenv('APP_KEY') !== false
                    || $provider['settings']['apiKey'] !== 'fixture-key'
                    || $provider['headers']['x-openai-actor-authorization'] !== 'fixture-header'
                    || $provider['package'] !== '@opencode/ai/providers/openai-compatible/responses'
                    || $provider['models']['sol']['settings']['reasoningEffort'] !== 'high') {
                    exit(1);
                }
                echo json_encode(['type' => 'text', 'part' => ['type' => 'text', 'text' => 'Connection ready.']])."\n";
                PHP);
            chmod($binary, 0700);
            config(['pipeline.opencode.binary' => $binary]);

            app(AiReviewRunner::class)->testOpenCodeConnection($provider);
            $this->post($url)->assertRedirect(route('providers.edit', $provider));
            $this->assertDatabaseHas('pipeline_tasks', ['operation' => 'opencode-test', 'subject_id' => $provider->id, 'status' => 'completed']);
            $this->get(route('providers.edit', $provider))->assertInertia(fn (Assert $page) => $page->where('connection.lastTest.status', 'Completed'));
        } finally {
            File::delete($binary);
        }
    }

    public function test_connection_failure_does_not_store_upstream_diagnostics(): void
    {
        $this->signIn();
        $this->post(route('providers.add'), $this->form())->assertRedirect(route('providers'));
        $provider = AiProvider::sole();
        $binary = tempnam(sys_get_temp_dir(), 'pipeline-test-opencode-');
        try {
            File::put($binary, '#!/usr/bin/env php'."\n".<<<'PHP'
                <?php
                echo json_encode(['type' => 'error', 'error' => ['status' => 401, 'message' => 'fixture-key']])."\n";
                exit(1);
                PHP);
            chmod($binary, 0700);
            config(['pipeline.opencode.binary' => $binary]);
            $this->post(route('providers.test', $provider))->assertRedirect(route('providers.edit', $provider));
            $task = PipelineTask::sole();
            $this->assertSame('failed', $task->status);
            $this->assertSame('OpenCode authentication failed. Check the API key and gateway headers.', $task->error_message);
            $this->get(route('providers.edit', $provider))->assertDontSee('fixture-key');
        } finally {
            File::delete($binary);
        }
    }

    public function test_connection_test_rejects_a_run_with_no_model_text(): void
    {
        $this->signIn();
        $this->post(route('providers.add'), $this->form(['opencode_transport' => null]))->assertRedirect(route('providers'));
        $provider = AiProvider::sole();
        $binary = tempnam(sys_get_temp_dir(), 'pipeline-test-opencode-');
        try {
            File::put($binary, '#!/usr/bin/env php'."\n".<<<'PHP'
                <?php
                $config = json_decode(file_get_contents(getenv('OPENCODE_CONFIG')), true);
                if (! isset($config['agents']['merge-pipeline-connection-test']) || isset($config['providers'])) {
                    exit(1);
                }
                echo json_encode(['type' => 'step_finish'])."\n";
                PHP);
            chmod($binary, 0700);
            config(['pipeline.opencode.binary' => $binary]);
            $this->post(route('providers.test', $provider))->assertRedirect(route('providers.edit', $provider));
            $this->assertDatabaseHas('pipeline_tasks', ['status' => 'failed', 'error_message' => 'OpenCode completed without returning model text.']);
        } finally {
            File::delete($binary);
        }
    }

    private function signIn(): void
    {
        config(['pipeline.opencode.allowed_endpoints' => ['https://gateway.test/v1', 'https://another.test/v1']]);
        $staff = User::firstOrNew(['email' => 'staff@example.test'], ['name' => 'Staff', 'password' => 'fixture-password']);
        $staff->is_staff = true;
        $staff->save();
        $this->actingAs($staff);
    }

    private function form(array $changes = []): array
    {
        return array_replace([
            'name' => 'Gateway', 'provider_type' => 'opencode', 'model_name' => 'gateway/sol',
            'api_base_url' => 'https://gateway.test/v1', 'api_key' => 'fixture-key', 'opencode_transport' => 'responses',
            'opencode_headers' => '{"x-openai-actor-authorization":"fixture-header"}', 'opencode_reasoning_effort' => 'high',
            'max_tokens_per_request' => 8000, 'temperature' => 0.1, 'input_cost_per_million' => 0, 'output_cost_per_million' => 0,
            'is_active' => '1', 'is_default' => '0',
        ], $changes);
    }
}
