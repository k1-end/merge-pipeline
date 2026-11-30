@extends('layout')
@section('title', 'Merge requests')
@section('content')
<div class="heading"><h1>Merge requests</h1><form method="post" action="{{ route('mrs.review-filtered') }}">@csrf
    @foreach($filters as $field => $value)<input type="hidden" name="{{ $field }}" value="{{ $value }}">@endforeach
    <button type="submit" class="secondary">Review all matching requests</button>
</form></div>
<form method="get" action="{{ route('mrs') }}" class="panel filters">
    <label>Project <select name="project"><option value="">All projects</option>@foreach($projects as $project)<option value="{{ $project->id }}" @selected(($filters['project'] ?? '') == $project->id)>{{ $project->full_name }}</option>@endforeach</select></label>
    <label>Author <input name="author" value="{{ $filters['author'] ?? '' }}"></label>
    <label>Title <input name="name" value="{{ $filters['name'] ?? '' }}"></label>
    <label>State <select name="status"><option value="">All states</option>@foreach(['opened','draft','closed','merged'] as $state)<option @selected($filters['status'] === $state)>{{ $state }}</option>@endforeach</select></label>
    <label>Latest review <select name="review_status"><option value="">Any</option>@foreach(['none','pending','processing','completed','failed','cancelled'] as $status)<option @selected(($filters['review_status'] ?? '') === $status)>{{ $status }}</option>@endforeach</select></label>
    <button type="submit">Filter</button>
</form>
<section class="panel table-wrap"><table>
<thead><tr><th>Request</th><th>Author</th><th>State</th><th>Size</th><th>Latest review</th><th>Updated</th></tr></thead>
<tbody>@forelse($items as $mr)<tr>
    <td><a href="{{ route('mrs.show', $mr) }}">#{{ $mr->external_iid }} {{ $mr->title }}</a><small>{{ $mr->project->full_name }}</small></td>
    <td>{{ $mr->author_username }}</td><td><span class="badge">{{ $mr->state }}</span></td><td>{{ $mr->sizeResult?->label ?? '—' }}</td>
    <td>@if($mr->latestReview)<a href="{{ route('reviews.show', $mr->latestReview) }}">{{ $mr->latestReview->status }}</a>@else — @endif</td>
    <td>{{ \App\Support\ServerTime::format($mr->external_updated_at) }}</td>
</tr>@empty<tr><td colspan="6">No matching merge requests.</td></tr>@endforelse</tbody>
</table>@include('pagination', ['pages' => $items])</section>
@endsection
