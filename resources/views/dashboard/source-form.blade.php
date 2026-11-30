@extends('layout')
@section('title', $source->exists ? 'Edit Git source' : 'Add Git source')
@section('content')
<h1>@yield('title')</h1>
<form method="post" class="panel fields narrow" autocomplete="off">@csrf
    <label>Name <input name="name" required maxlength="100" value="{{ old('name', $source->name) }}"></label>
    <label>Host type <select name="source_type">@foreach(['github' => 'GitHub', 'gitlab' => 'GitLab'] as $value => $label)<option value="{{ $value }}" @selected(old('source_type', $source->source_type) === $value)>{{ $label }}</option>@endforeach</select></label>
    <label>API base URL <input name="base_url" type="url" required value="{{ old('base_url', $source->base_url) }}" placeholder="https://gitlab.com/api/v4"></label>
    <label>Access token <input name="access_token" type="password" autocomplete="new-password" placeholder="{{ $source->exists ? 'Leave blank to keep' : '' }}"></label>
    <label>Webhook secret <input name="webhook_secret" type="password" autocomplete="new-password" placeholder="{{ $source->exists ? 'Leave blank to keep' : '' }}"></label>
    @include('checkbox', ['field' => 'is_active', 'label' => 'Active', 'checked' => $source->is_active])
    @include('checkbox', ['field' => 'sync_enabled', 'label' => 'Enable scheduled sync', 'checked' => $source->sync_enabled])
    @if($source->exists)<p>Webhook: <code>{{ url('webhooks/'.$source->source_type.'/'.$source->id.'/') }}/</code></p>@endif
    <div><button type="submit">Save Git source</button> <a href="{{ route('sources') }}">Cancel</a></div>
</form>
@endsection
