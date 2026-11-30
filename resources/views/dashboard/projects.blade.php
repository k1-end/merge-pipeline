@extends('layout')
@section('title', 'Projects')
@section('content')
<div class="heading"><h1>Projects</h1><a class="button" href="{{ route('projects.add') }}">Add project</a></div><section class="panel table-wrap"><table>
<thead><tr><th>Project</th><th>Source</th><th>Provider</th><th>Cache</th><th>Last sync</th><th>Actions</th></tr></thead>
<tbody>@forelse($items as $project)<tr>
    <td>{{ $project->full_name }}<small>{{ $project->is_active ? 'Active' : 'Inactive' }} · Auto-review {{ $project->auto_review_enabled ? 'on' : 'off' }}</small></td><td>{{ $project->source->name }}</td><td>{{ $project->aiProvider?->name ?? 'Default' }}</td>
    <td><span class="badge">{{ $project->cache_status }}</span><small>{{ $project->cache_error }}</small></td><td>{{ \App\Support\ServerTime::format($project->last_synced_at) }}</td>
    <td><div class="actions"><a href="{{ route('projects.edit', $project) }}">Edit</a>
        @if($project->is_active && $project->source->is_active)
        <form method="post" action="{{ route('projects.sync', $project) }}">@csrf<button type="submit" class="secondary">Sync</button></form>
        @if($project->clone_url)<form method="post" action="{{ route('projects.clone', $project) }}">@csrf<button type="submit" class="secondary">Clone cache</button></form>@endif
        @endif
    </div></td>
</tr>@empty<tr><td colspan="6">Discover repositories from a <a href="{{ route('sources') }}">Git source</a>.</td></tr>@endforelse</tbody>
</table>@include('pagination', ['pages' => $items])</section>
@endsection
