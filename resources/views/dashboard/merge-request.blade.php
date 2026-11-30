@extends('layout')
@section('title', $mr->title)
@section('content')
<a href="{{ route('mrs') }}">← Merge requests</a>
<h1>#{{ $mr->external_iid }} {{ $mr->title }}</h1>
<section class="panel">
    <p>{{ $mr->project->full_name }} · {{ $mr->author_username }} · <span class="badge">{{ $mr->state }}</span> {{ $mr->sizeResult?->label }}</p>
    <p><code>{{ $mr->source_branch }}</code> → <code>{{ $mr->target_branch }}</code> · {{ \App\Support\ServerTime::format($mr->external_updated_at) }}</p>
    <p class="multiline">{{ $mr->description }}</p>
    <div class="actions">
        @if($mr->web_url)<a href="{{ $mr->web_url }}" rel="noreferrer">Open on Git host</a>@endif
        <form method="post" action="{{ route('mrs.review', $mr) }}">@csrf<button type="submit">Run review</button></form>
        <form method="post" action="{{ route('mrs.comments', $mr) }}">@csrf<button type="submit" class="secondary">Post latest findings</button></form>
        @if($mr->state !== 'merged')
        <form method="post" action="{{ route('mrs.state', $mr) }}" class="actions" data-confirm="Apply this change on the Git host?">
            @csrf
            @if($mr->state === 'closed') <button type="submit" name="action" value="reopen" class="secondary">Reopen</button>
            @else <button type="submit" name="action" value="close" class="secondary">Close</button><button type="submit" name="action" value="merge" class="secondary">Merge</button> @endif
        </form>
        @endif
    </div>
</section>
<section class="panel"><h2>Reviews</h2><ul>
    @forelse($mr->reviews as $review)<li><a href="{{ route('reviews.show', $review) }}">Review #{{ $review->id }}</a> · {{ $review->provider->name }} · <span class="badge">{{ $review->status }}</span> · {{ \App\Support\ServerTime::format($review->created_at) }}</li>@empty<li>No reviews yet.</li>@endforelse
</ul></section>
<section class="panel"><h2>Changed files</h2>
    @forelse($mr->changes as $change)<details><summary><span class="badge">{{ $change->change_type }}</span> <code>{{ $change->file_path }}</code> @if($change->change_type === 'renamed') (from {{ $change->old_path }}) @endif</summary><pre>{{ $change->diff ?: 'No text diff available.' }}</pre></details>@empty<p>No changes have been synchronized.</p>@endforelse
</section>
<section class="panel"><h2>Remote discussion</h2>
    @if($mr->discussion_error)<p>{{ $mr->discussion_error }}</p>@endif
    @forelse($mr->discussions as $row)
        @php($note = $row->details)
        <article><p><strong>{{ $note['author_username'] }}</strong> · {{ ($note['state'] ?? '') ?: ($note['file_path'] ? 'inline comment' : 'comment') }} @if($note['file_path']) <code>{{ $note['file_path'] }}:{{ $note['line'] }}</code> @endif
        @if(!empty($note['is_resolvable'])) · {{ $note['is_resolved'] ? 'Resolved' : 'Unresolved' }} @endif
        @if($row->local_review_comment_id) · AI finding @endif @if($note['web_url']) · <a href="{{ $note['web_url'] }}" rel="noreferrer">On Git host</a> @endif</p>
        <p class="multiline">{{ $note['body'] }}</p></article>
    @empty<p>No remote discussion items.</p>@endforelse
</section>
@endsection
