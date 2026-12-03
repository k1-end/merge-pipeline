<?php

namespace App\Http\Controllers;

use App\Models\AiProvider;
use App\Models\GitSource;
use App\Models\MergeRequestSizeResult;
use App\Models\PipelineTask;
use App\Models\Project;
use App\Models\SizeLabelPolicy;
use App\Services\OpenCodeSettings;
use App\Services\Remote\GitRemote;
use App\Services\Remote\RemoteFailure;
use App\Services\SizeLabels;
use App\Services\TaskQueue;
use App\Support\ServerTime;
use DomainException;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;

class SettingsController
{
    public function sources()
    {
        return Inertia::render('ConfigurationList', [
            'kind' => 'sources',
            'addUrl' => route('sources.add', absolute: false),
            'items' => GitSource::orderBy('name')->paginate(30)->through(fn (GitSource $source) => [
                ...$source->only(['id', 'name', 'is_active']),
                'type' => $source->source_type,
                'configuration' => $source->base_url,
                'editUrl' => route('sources.edit', $source, absolute: false),
                'testUrl' => route('sources.test', $source, absolute: false),
                'importUrl' => $source->is_active ? route('sources.import', $source, absolute: false) : null,
            ]),
        ]);
    }

    public function sourceForm(?GitSource $source = null)
    {
        $source ??= new GitSource;

        return Inertia::render('SourceForm', [
            'values' => $source->only(['name', 'source_type', 'base_url', 'is_active', 'sync_enabled']),
            'editing' => $source->exists,
            'action' => $source->exists ? route('sources.edit', $source, absolute: false) : route('sources.add', absolute: false),
            'backUrl' => route('sources', absolute: false),
            'webhookUrl' => $source->exists ? url('webhooks/'.$source->source_type.'/'.$source->id).'/' : null,
        ]);
    }

    public function saveSource(Request $request, ?GitSource $source = null)
    {
        $source ??= new GitSource;
        $input = $request->validate(['name' => ['required', 'string', 'max:100', Rule::unique('git_sources')->ignore($source->id)], 'source_type' => 'required|in:github,gitlab',
            'base_url' => 'required|string|max:500', 'access_token' => 'nullable|string|max:4096', 'webhook_secret' => 'nullable|string|max:255', 'is_active' => 'required|boolean', 'sync_enabled' => 'required|boolean']);
        $input['base_url'] = $this->url($input['base_url'], 'base_url');
        foreach (['access_token', 'webhook_secret'] as $secret) {
            if (($input[$secret] ?? null) === null || $input[$secret] === '') {
                unset($input[$secret]);
            }
        }
        if ($source->exists && ($source->base_url !== $input['base_url'] || $source->source_type !== $input['source_type']) && ! isset($input['access_token'])) {
            throw ValidationException::withMessages(['access_token' => 'Enter a token explicitly when changing the Git host.']);
        }
        $source->fill($input)->save();

        return to_route('sources')->with('status', 'Git source saved.');
    }

    public function importSource(GitSource $source, TaskQueue $queue)
    {
        abort_unless($source->is_active, 409);
        $task = $queue->enqueue('source', $source->id);

        return $task->refresh()->status === 'failed' ? back()->with('error', 'Could not dispatch project discovery.') : back()->with('status', 'Project discovery queued.');
    }

    public function testSource(GitSource $source)
    {
        try {
            GitRemote::for($source)->testConnection();
        } catch (RemoteFailure $error) {
            return back()->with('error', $error->getMessage());
        }

        return back()->with('status', 'Git source connection verified.');
    }

    public function providers()
    {
        return Inertia::render('ConfigurationList', [
            'kind' => 'providers',
            'addUrl' => route('providers.add', absolute: false),
            'items' => AiProvider::orderBy('name')->paginate(30)->through(fn (AiProvider $provider) => [
                ...$provider->only(['id', 'name', 'is_active', 'is_default']),
                'type' => $provider->provider_type,
                'configuration' => $provider->model_name,
                'editUrl' => route('providers.edit', $provider, absolute: false),
            ]),
        ]);
    }

    public function providerForm(?AiProvider $provider = null)
    {
        $provider ??= new AiProvider;
        $test = $provider->exists && $provider->provider_type === 'opencode'
            ? PipelineTask::where('operation', 'opencode-test')->where('subject_id', $provider->id)->latest()->latest('id')->first()
            : null;

        return Inertia::render('ProviderForm', [
            'values' => $provider->only([
                'name', 'provider_type', 'model_name', 'api_base_url', 'opencode_transport', 'opencode_reasoning_effort',
                'max_tokens_per_request', 'temperature', 'input_cost_per_million', 'output_cost_per_million',
                'is_active', 'is_default', 'system_prompt', 'review_prompt_template',
            ]),
            'editing' => $provider->exists,
            'action' => $provider->exists ? route('providers.edit', $provider, absolute: false) : route('providers.add', absolute: false),
            'backUrl' => route('providers', absolute: false),
            'types' => AiProvider::TYPES,
            'openCodeEndpoints' => OpenCodeSettings::allowedEndpoints(),
            'reasoningEfforts' => OpenCodeSettings::EFFORTS,
            'connection' => $provider->exists && $provider->provider_type === 'opencode' ? [
                'testUrl' => $provider->is_active ? route('providers.test', $provider, absolute: false) : null,
                'lastTest' => $test ? [
                    'status' => ucfirst($test->status),
                    'time' => $test->created_at->diffForHumans(),
                    'error' => $test->error_message,
                ] : null,
            ] : null,
        ]);
    }

    public function saveProvider(Request $request, ?AiProvider $provider = null)
    {
        $provider ??= new AiProvider;
        $input = $request->validate(['name' => ['required', 'string', 'max:100', Rule::unique('ai_providers')->ignore($provider->id)],
            'provider_type' => ['required', Rule::in(AiProvider::TYPES)], 'model_name' => 'required|string|max:255', 'api_base_url' => 'nullable|string|max:500',
            'api_key' => 'nullable|string|max:4096', 'temperature' => 'required|numeric|between:0,2', 'max_tokens_per_request' => 'required|integer|min:1|max:1000000',
            'opencode_transport' => ['nullable', Rule::in(array_keys(OpenCodeSettings::PACKAGES))],
            'opencode_reasoning_effort' => ['nullable', Rule::in(OpenCodeSettings::EFFORTS)],
            'opencode_headers' => 'nullable|string|max:12000', 'opencode_clear_headers' => 'sometimes|boolean',
            'input_cost_per_million' => 'required|numeric|between:0,999999', 'output_cost_per_million' => 'required|numeric|between:0,999999',
            'is_active' => 'required|boolean', 'is_default' => 'required|boolean', 'system_prompt' => 'nullable|string|max:12000', 'review_prompt_template' => 'nullable|string|max:12000']);
        $input['api_base_url'] = empty($input['api_base_url']) ? null : $this->url($input['api_base_url'], 'api_base_url');
        if (in_array($input['provider_type'], ['ollama', 'vllm', 'custom'], true) && ! $input['api_base_url']) {
            throw ValidationException::withMessages(['api_base_url' => 'Configure the endpoint for this provider.']);
        }
        if ($input['provider_type'] === 'opencode' && ! preg_match(OpenCodeSettings::MODEL_PATTERN, $input['model_name'])) {
            throw ValidationException::withMessages(['model_name' => 'Use OpenCode’s provider/model format.']);
        }
        DB::transaction(function () use ($provider, $input) {
            $provider = $provider->exists ? AiProvider::lockForUpdate()->findOrFail($provider->id) : $provider;
            $input = $this->providerCredentials($provider, $input);
            if ($input['is_default']) {
                AiProvider::where('is_default', true)->update(['is_default' => false]);
            }
            $provider->fill($input)->save();
        });

        return to_route('providers')->with('status', 'AI provider saved.');
    }

    private function providerCredentials(AiProvider $provider, array $input): array
    {
        $transport = $input['provider_type'] === 'opencode' ? ($input['opencode_transport'] ?? null) : null;
        $managed = $transport !== null;
        $sameDestination = $provider->exists && $provider->provider_type === $input['provider_type']
            && $provider->api_base_url === $input['api_base_url'] && $provider->hasManagedOpenCode() === $managed;
        if ($managed) {
            if (! OpenCodeSettings::isAllowedEndpoint($input['api_base_url'])) {
                throw ValidationException::withMessages(['api_base_url' => 'Choose a deployment-approved HTTPS endpoint for OpenCode.']);
            }
            if (! OpenCodeSettings::isManagedModel($input['model_name'])) {
                throw ValidationException::withMessages(['model_name' => 'Enter a provider/model ID without a variant. Set reasoning effort below.']);
            }
            $key = $input['api_key'] ?? ($sameDestination ? $provider->api_key : null);
            if (! is_string($key) || $key === '' || ! OpenCodeSettings::isLiteral($key)) {
                throw ValidationException::withMessages(['api_key' => 'Enter a literal, single-line API key. Re-enter it when switching endpoints.']);
            }
        }
        if (($input['api_key'] ?? null) === null) {
            $input['api_key'] = null;
            if ($sameDestination) {
                unset($input['api_key']);
            }
        }

        $headers = $input['opencode_headers'] ?? null;
        if (! $managed || ($input['opencode_clear_headers'] ?? false)) {
            $input['opencode_headers'] = null;
        } elseif ($headers !== null) {
            try {
                $input['opencode_headers'] = OpenCodeSettings::parseHeaders($headers) ?: null;
            } catch (DomainException $error) {
                throw ValidationException::withMessages(['opencode_headers' => $error->getMessage()]);
            }
        } elseif ($sameDestination) {
            unset($input['opencode_headers']);
        } else {
            $input['opencode_headers'] = null;
        }

        unset($input['opencode_clear_headers']);
        $input['opencode_transport'] = $transport;
        $input['opencode_reasoning_effort'] = $managed ? ($input['opencode_reasoning_effort'] ?? null) : null;

        return $input;
    }

    public function testOpenCodeProvider(AiProvider $provider, TaskQueue $queue)
    {
        abort_unless($provider->provider_type === 'opencode' && $provider->is_active, 409);
        $task = $queue->enqueueUnique('opencode-test', $provider->id);
        $redirect = to_route('providers.edit', $provider);

        return $task?->refresh()->status === 'failed'
            ? $redirect->with('error', $task->error_message)
            : $redirect->with('status', $task ? 'Connection test requested. Refresh this page to check the result.' : 'A connection test is already in progress.');
    }

    public function projects()
    {
        return Inertia::render('Projects', [
            'addUrl' => route('projects.add', absolute: false),
            'sourcesUrl' => route('sources', absolute: false),
            'items' => Project::with('source', 'aiProvider')->orderBy('full_name')->paginate(30)->through(fn (Project $project) => [
                ...$project->only(['id', 'full_name', 'is_active', 'auto_review_enabled', 'cache_status', 'cache_error']),
                'source' => $project->source->name,
                'provider' => $project->aiProvider?->name ?? 'Default',
                'synced' => ServerTime::format($project->last_synced_at),
                'editUrl' => route('projects.edit', $project, absolute: false),
                'syncUrl' => $project->is_active && $project->source->is_active ? route('projects.sync', $project, absolute: false) : null,
                'cloneUrl' => $project->is_active && $project->source->is_active && $project->clone_url ? route('projects.clone', $project, absolute: false) : null,
            ]),
        ]);
    }

    public function projectForm(?Project $project = null)
    {
        $project ??= new Project(['default_branch' => 'main']);

        return Inertia::render('ProjectForm', [
            'values' => $project->only(['clone_url', 'ai_provider_id', 'is_active', 'auto_review_enabled', 'review_on_draft', 'auto_post_comments_enabled', 'default_branch']),
            'title' => $project->exists ? 'Edit '.$project->full_name : 'Add project',
            'editing' => $project->exists,
            'action' => $project->exists ? route('projects.edit', $project, absolute: false) : route('projects.add', absolute: false),
            'backUrl' => route('projects', absolute: false),
            'providers' => AiProvider::where('is_active', true)->orderBy('name')->get(['id', 'name']),
            'sources' => $project->exists ? [] : GitSource::orderBy('name')->get(['id', 'name']),
        ]);
    }

    public function saveProject(Request $request, ?Project $project = null)
    {
        $project ??= new Project;
        $fields = ['clone_url' => 'nullable|string|max:750',
            'ai_provider_id' => ['nullable', 'integer', Rule::exists('ai_providers', 'id')->where('is_active', true)],
            'is_active' => 'required|boolean', 'auto_review_enabled' => 'required|boolean', 'review_on_draft' => 'required|boolean', 'auto_post_comments_enabled' => 'required|boolean'];
        if (! $project->exists) {
            $sourceId = filter_var($request->input('source_id'), FILTER_VALIDATE_INT) ?: 0;
            $fields += ['source_id' => 'required|integer|exists:git_sources,id', 'external_id' => ['required', 'digits_between:1,100', Rule::unique('projects')->where('source_id', $sourceId)],
                'name' => 'required|string|max:255', 'full_name' => 'required|string|max:500', 'web_url' => 'required|string|max:750', 'default_branch' => 'required|string|max:255'];
        }
        $input = $request->validate($fields);
        if (isset($input['web_url'])) {
            $input['web_url'] = $this->url($input['web_url'], 'web_url');
        }
        $input['clone_url'] = empty($input['clone_url']) ? null : $this->url($input['clone_url'], 'clone_url');
        if (! empty($input['clone_url'])) {
            Validator::make($input, ['clone_url' => [Rule::unique('projects')->ignore($project->id)]])->validate();
        }
        if ($project->clone_url !== $input['clone_url']) {
            $input['cache_status'] = 'missing';
            $input['cache_error'] = null;
        }
        $project->fill($input)->save();

        return to_route('projects')->with('status', 'Project settings saved.');
    }

    public function syncProject(Project $project, TaskQueue $queue)
    {
        abort_unless($project->is_active && $project->source->is_active, 409);
        $task = $queue->enqueueUnique('sync', $project->id);

        return $task?->refresh()->status === 'failed' ? back()->with('error', 'Could not dispatch project sync.') : back()->with('status', 'Project sync queued.');
    }

    public function clone(Project $project, TaskQueue $queue)
    {
        abort_unless($project->is_active && $project->source->is_active, 409);
        if (! $project->clone_url) {
            return back()->with('error', 'Set the project’s clone URL first.');
        }
        $task = $queue->enqueue('clone', $project->id);

        return $task->refresh()->status === 'failed' ? back()->with('error', 'Could not dispatch cache cloning.') : back()->with('status', 'Repository clone queued.');
    }

    public function sizeLabels()
    {
        return Inertia::render('SizeLabels', [
            'policy' => SizeLabelPolicy::current()->only(['revision', 'enabled', 'xs_max', 's_max', 'm_max', 'l_max']),
            'counts' => MergeRequestSizeResult::selectRaw('status, count(*) as total')->groupBy('status')->pluck('total', 'status'),
            'action' => route('sizes', absolute: false),
            'relabelUrl' => route('sizes.relabel', absolute: false),
        ]);
    }

    public function saveSizeLabels(Request $request, SizeLabels $sizes)
    {
        $input = $request->validate(['enabled' => 'required|boolean', 'xs_max' => 'required|integer|min:0|max:4294967295', 's_max' => 'required|integer|gt:xs_max|max:4294967295',
            'm_max' => 'required|integer|gt:s_max|max:4294967295', 'l_max' => 'required|integer|gt:m_max|max:4294967295']);
        SizeLabelPolicy::current();
        $changed = DB::transaction(function () use ($input) {
            $policy = SizeLabelPolicy::lockForUpdate()->findOrFail(1);
            $policy->fill($input);
            if (! $policy->isDirty()) {
                return false;
            }
            $policy->revision++;
            $policy->save();

            return true;
        });
        if ($changed) {
            $sizes->backfill();
        }

        return to_route('sizes')->with('status', 'Size-label policy saved.');
    }

    public function relabel(SizeLabels $sizes)
    {
        return to_route('sizes')->with('status', $sizes->backfill(force: true).' size-label jobs queued.');
    }

    private function url(string $url, string $field): string
    {
        try {
            return GitRemote::httpUrl($url);
        } catch (RemoteFailure $exception) {
            throw ValidationException::withMessages([$field => $exception->getMessage()]);
        }
    }
}
