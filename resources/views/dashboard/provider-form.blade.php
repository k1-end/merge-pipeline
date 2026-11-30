@extends('layout')
@section('title', $provider->exists ? 'Edit AI provider' : 'Add AI provider')
@section('content')
<h1>@yield('title')</h1>
<form method="post" class="panel fields narrow" autocomplete="off">@csrf
    <label>Name <input name="name" required maxlength="100" value="{{ old('name', $provider->name) }}"></label>
    <label>Provider type <select name="provider_type">@foreach($types as $type)<option @selected(old('provider_type', $provider->provider_type) === $type)>{{ $type }}</option>@endforeach</select></label>
    <label>Model <input name="model_name" required value="{{ old('model_name', $provider->model_name) }}"></label>
    <label>API base URL <input name="api_base_url" type="url" value="{{ old('api_base_url', $provider->api_base_url) }}"></label>
    <label>API key <input name="api_key" type="password" autocomplete="new-password" placeholder="{{ $provider->exists ? 'Leave blank to keep for the same endpoint' : '' }}"></label>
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
@endsection
