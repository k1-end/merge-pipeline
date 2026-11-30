@extends('layout')
@section('title', $project->exists ? 'Edit project' : 'Add project')
@section('content')
<h1>{{ $project->exists ? 'Edit '.$project->full_name : 'Add project' }}</h1>
<form method="post" class="panel fields narrow">@csrf
    @unless($project->exists)
    <label>Git source <select name="source_id" required><option value="">Choose a source</option>@foreach($sources as $source)<option value="{{ $source->id }}" @selected(old('source_id') == $source->id)>{{ $source->name }}</option>@endforeach</select></label>
    <label>Remote project ID <input name="external_id" required inputmode="numeric" value="{{ old('external_id') }}"></label>
    <label>Name <input name="name" required value="{{ old('name') }}"></label>
    <label>Full name (namespace/repository) <input name="full_name" required value="{{ old('full_name') }}"></label>
    <label>Web URL <input name="web_url" type="url" required value="{{ old('web_url') }}"></label>
    <label>Default branch <input name="default_branch" required value="{{ old('default_branch', 'main') }}"></label>
    @endunless
    <label>Clone URL <input name="clone_url" type="url" value="{{ old('clone_url', $project->clone_url) }}"></label>
    <label>AI provider <select name="ai_provider_id"><option value="">Active default provider</option>@foreach($providers as $provider)<option value="{{ $provider->id }}" @selected(old('ai_provider_id', $project->ai_provider_id) == $provider->id)>{{ $provider->name }}</option>@endforeach</select></label>
    @foreach(['is_active' => 'Active', 'auto_review_enabled' => 'Automatically review new revisions', 'review_on_draft' => 'Automatically review drafts', 'auto_post_comments_enabled' => 'Automatically post findings'] as $field => $label)
    @include('checkbox', ['field' => $field, 'label' => $label, 'checked' => $project->{$field}])
    @endforeach
    <div><button type="submit">Save project</button> <a href="{{ route('projects') }}">Cancel</a></div>
</form>
@endsection
