@extends('layout')
@section('title', 'Review #'.$review->id)
@section('content')
<a href="{{ route('mrs.show', $review->mergeRequest) }}">← {{ $review->mergeRequest->title }}</a>
<h1>Review #{{ $review->id }}</h1>
<section class="panel">
    <p><span class="badge">{{ $review->status }}</span> · {{ $review->provider->name }} · {{ $review->provider->model_name }}</p>
    <p>{{ $review->input_tokens }} input tokens · {{ $review->output_tokens }} output tokens · ${{ $review->cost_usd }} estimated · {{ $review->duration_ms }} ms</p>
    <p>Created {{ \App\Support\ServerTime::format($review->created_at) }} · Completed {{ \App\Support\ServerTime::format($review->completed_at) }}</p>
    @if($review->head_sha)<p>Revision <code>{{ $review->head_sha }}</code> · Base <code>{{ $review->base_sha }}</code></p>@endif
    <p class="multiline">{{ $review->summary ?: $review->error_message }}</p>
    <div class="actions"><a href="{{ route('reviews.log', $review) }}">Execution log</a>
    @if($review->status === 'completed')<form method="post" action="{{ route('reviews.comments', $review) }}">@csrf<button type="submit">Post findings</button></form>@endif</div>
</section>
<section class="panel"><h2>Findings</h2>
    @forelse($review->comments as $comment)<article><h3>{{ $comment->file_path ?: 'Repository-level finding' }}{{ $comment->line_number ? ':'.$comment->line_number : '' }}</h3>
        <p>{{ $comment->comment_type }} {{ $comment->severity }} · <span class="badge">{{ $comment->publication_status }}</span> {{ $comment->publication_error }}</p>
        <p class="multiline">{{ $comment->content }}</p>
        @if($comment->anchor)<p>Anchor: <code>{{ $comment->anchor['new_path'] }}:{{ $comment->anchor[$comment->anchor['side'].'_line'] }}</code> {{ $comment->anchor['fallback'] ? '(fallback)' : '' }}</p>@endif
        <form method="post" action="{{ route('reviews.findings.resolution', [$review, $comment]) }}">@csrf<button type="submit" class="secondary" name="resolved" value="{{ $comment->resolved_at ? 0 : 1 }}">{{ $comment->resolved_at ? 'Reopen finding' : 'Mark resolved locally' }}</button></form>
    </article>@empty<p>No findings recorded.</p>@endforelse
</section>
@endsection
