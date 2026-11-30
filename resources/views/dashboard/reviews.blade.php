@extends('layout')
@section('title', 'Reviews')
@section('content')
<h1>Reviews</h1><section class="panel table-wrap"><table>
<thead><tr><th>Review</th><th>Provider</th><th>Status</th><th>Estimated cost</th><th>Created</th></tr></thead>
<tbody>@forelse($items as $review)<tr><td><a href="{{ route('reviews.show', $review) }}">#{{ $review->id }} {{ $review->mergeRequest->title }}</a></td><td>{{ $review->provider->name }}</td><td><span class="badge">{{ $review->status }}</span></td><td>${{ $review->cost_usd }}</td><td>{{ \App\Support\ServerTime::format($review->created_at) }}</td></tr>@empty<tr><td colspan="5">No reviews yet.</td></tr>@endforelse</tbody>
</table>@include('pagination', ['pages' => $items])</section>
@endsection
