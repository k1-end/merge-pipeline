@extends('layout')
@section('title', $provider->exists ? 'Edit AI provider' : 'Add AI provider')
@section('content')
<h1>@yield('title')</h1>
<form method="post" class="panel fields narrow" autocomplete="off">@csrf
    <label>Name <input name="name" required maxlength="100" value="{{ old('name', $provider->name) }}"></label>
    <label>Provider type <select name="provider_type">@foreach($types as $type)<option @selected(old('provider_type', $provider->provider_type) === $type)>{{ $type }}</option>@endforeach</select></label>
    <label>Model <input name="model_name" required value="{{ old('model_name', $provider->model_name) }}"></label>
    <label>API base URL <input name="api_base_url" type="url" list="opencode-endpoints" value="{{ old('api_base_url', $provider->api_base_url) }}"></label>
    <datalist id="opencode-endpoints">@foreach($openCodeEndpoints as $endpoint)<option value="{{ $endpoint }}"></option>@endforeach</datalist>
    <label>API key <input name="api_key" type="password" autocomplete="new-password" placeholder="{{ $provider->exists ? 'Leave blank to keep for the same endpoint' : '' }}"></label>
    <fieldset class="fields">
        <legend>OpenCode settings</legend>
        <p>Applies only when the provider type is <code>opencode</code>. Use <code>provider/model</code> in the Model field.</p>
        <label>Connection <select name="opencode_transport">
            @foreach(['' => 'Use existing worker configuration', 'responses' => 'Configure here: OpenAI Responses API', 'chat' => 'Configure here: OpenAI Chat Completions API'] as $value => $label)
                <option value="{{ $value }}" @selected(old('opencode_transport', $provider->opencode_transport) == $value)>{{ $label }}</option>
            @endforeach
        </select></label>
        <small>For a connection configured here, enter an approved HTTPS base URL and API key above. For a connection configured on disk, leave them blank.</small>
        <label>Reasoning effort <select name="opencode_reasoning_effort">
            <option value="">Provider default</option>
            @foreach($reasoningEfforts as $effort)<option value="{{ $effort }}" @selected(old('opencode_reasoning_effort', $provider->opencode_reasoning_effort) === $effort)>{{ $effort }}</option>@endforeach
        </select></label>
        <label>Gateway headers (secret, JSON object) <textarea name="opencode_headers" rows="2" autocomplete="off" spellcheck="false" placeholder='{"x-gateway-header":"value"}'></textarea></label>
        <small>Leave headers blank to keep them for this endpoint. Saved secret values are never shown.</small>
        <label class="check"><input type="checkbox" name="opencode_clear_headers" value="1"> Clear saved gateway headers</label>
    </fieldset>
    <div class="filters">
    @foreach(['max_tokens_per_request' => ['Max output tokens','1'], 'temperature' => ['Temperature','0.01'], 'input_cost_per_million' => ['Input USD per million tokens','0.0001'], 'output_cost_per_million' => ['Output USD per million tokens','0.0001']] as $field => [$label,$step])
        <label>{{ $label }} <input type="number" min="0" step="{{ $step }}" name="{{ $field }}" required value="{{ old($field, $provider->{$field}) }}"></label>
    @endforeach
    </div>
    <label>System prompt <textarea name="system_prompt" rows="3">{{ old('system_prompt', $provider->system_prompt) }}</textarea></label>
    <label>Review prompt template <textarea name="review_prompt_template" rows="4">{{ old('review_prompt_template', $provider->review_prompt_template) }}</textarea></label>
    <small>Template placeholders: <code>{title}</code>, <code>{description}</code>, <code>{changes}</code>.</small>
    @include('checkbox', ['field' => 'is_active', 'label' => 'Active', 'checked' => $provider->is_active])
    @include('checkbox', ['field' => 'is_default', 'label' => 'Default provider', 'checked' => $provider->is_default])
    <div><button type="submit">Save provider</button> <a href="{{ route('providers') }}">Cancel</a></div>
</form>
@if($provider->exists && $provider->provider_type === 'opencode')
    <section class="panel narrow">
        <h2>Connection test</h2>
        <p>Save changes before testing. The worker makes a small model request without sending repository code.</p>
        @if($connectionTest)
            <p>Last test: <strong>{{ ucfirst($connectionTest->status) }}</strong> ({{ $connectionTest->created_at->diffForHumans() }})@if($connectionTest->error_message) — {{ $connectionTest->error_message }}@endif</p>
        @endif
        @if($provider->is_active)
            <form method="post" action="{{ route('providers.test', $provider) }}">@csrf<button type="submit" class="secondary">Test connection</button></form>
        @endif
    </section>
@endif
@endsection
