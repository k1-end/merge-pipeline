@extends('layout')
@section('content')
<div class="heading">
    <div><h1>Operations dashboard</h1><time id="server-clock" data-time-zone="{{ \App\Support\ServerTime::zone() }}">{{ \App\Support\ServerTime::format(now()) }}</time></div>
    <form method="post" action="{{ route('sync') }}">@csrf<button type="submit">Sync merge requests</button></form>
</div>
<div class="metrics">
    @foreach(['Active projects' => $active, 'Open merge requests' => $open, 'Pending reviews' => $pending, 'Unresolved findings' => $unresolved] as $label => $count)
    <section class="panel"><strong>{{ $count }}</strong><span>{{ $label }}</span></section>
    @endforeach
</div>
<section class="panel" id="queue-panel" data-url="{{ route('queue') }}" data-cancel="{{ route('queue.cancel', ':id') }}">
    <h2>Live queue</h2><p id="queue-summary" role="status"></p>
    <div class="table-wrap"><table><thead><tr><th>Operation</th><th>Record</th><th>Status</th><th>Action</th></tr></thead>
    <tbody id="queue-jobs">
        @forelse($tasks as $task)
        <tr><td>{{ $task->operation }}</td><td>#{{ $task->subject_id }}</td><td>{{ $task->status }}</td><td>
            @if($task->operation === 'review') <form method="post" action="{{ route('queue.cancel', $task) }}">@csrf<button type="submit" class="secondary">Cancel review</button></form> @endif
        </td></tr>
        @empty <tr><td colspan="4">No pending or running jobs.</td></tr> @endforelse
    </tbody></table></div>
</section>
<section class="panel"><h2>Recently opened merge requests</h2>
    <ul>@forelse($recent as $mr)<li><a href="{{ route('mrs.show', $mr) }}">{{ $mr->project->full_name }} #{{ $mr->external_iid }} — {{ $mr->title }}</a> <span class="badge">{{ $mr->state }}</span> <small>{{ \App\Support\ServerTime::format($mr->opened_at) }}</small></li>@empty<li>No merge requests yet.</li>@endforelse</ul>
</section>
<section class="panel"><h2>Recent reviews</h2>
    <ul>@forelse($reviews as $review)<li><a href="{{ route('reviews.show', $review) }}">{{ $review->mergeRequest->title }}</a> <span class="badge">{{ $review->status }}</span> · {{ $review->provider->name }} <small>{{ \App\Support\ServerTime::format($review->created_at) }}</small></li>@empty<li>No reviews yet.</li>@endforelse</ul>
</section>
@endsection
