@extends('layout')
@section('title', 'Sync logs')
@section('content')
<h1>Sync logs</h1><section class="panel table-wrap"><table>
<thead><tr><th>Project</th><th>Operation</th><th>Status</th><th>New / Updated</th><th>Errors</th><th>Started</th></tr></thead>
<tbody>@forelse($logs as $log)<tr><td>#{{ $log->project_id }}</td><td>{{ $log->operation }}</td><td><span class="badge">{{ $log->status }}</span></td><td>{{ $log->counts['new_mrs'] ?? 0 }} / {{ $log->counts['updated_mrs'] ?? 0 }}</td><td>{{ implode(' · ', $log->counts['errors'] ?? []) }}</td><td>{{ \App\Support\ServerTime::format($log->created_at) }}</td></tr>@empty<tr><td colspan="6">No sync logs yet.</td></tr>@endforelse</tbody>
</table>@include('pagination', ['pages' => $logs])</section>
@endsection
