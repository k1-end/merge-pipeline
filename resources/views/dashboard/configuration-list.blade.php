@extends('layout')
@section('title', $kind === 'sources' ? 'Git sources' : 'AI providers')
@section('content')
<div class="heading"><h1>@yield('title')</h1><a class="button" href="{{ route($kind.'.add') }}">{{ $kind === 'sources' ? 'Add Git source' : 'Add AI provider' }}</a></div>
<section class="panel table-wrap"><table><thead><tr><th>Name</th><th>Type</th><th>Configuration</th><th>Actions</th></tr></thead>
<tbody>@forelse($items as $item)<tr><td>{{ $item->name }}</td><td>{{ $item->source_type ?? $item->provider_type }}</td>
    <td><span class="badge">{{ $item->is_active ? 'Active' : 'Inactive' }}</span> {{ $item->base_url ?? $item->model_name }} {{ $item->is_default ? '· Default' : '' }}</td>
    <td><div class="actions"><a href="{{ route($kind.'.edit', $item) }}">Edit</a>
    @if($kind === 'sources')
        <form method="post" action="{{ route('sources.test', $item) }}">@csrf<button class="secondary" type="submit">Test connection</button></form>
        @if($item->is_active)<form method="post" action="{{ route('sources.import', $item) }}">@csrf<button type="submit">Discover projects</button></form>@endif
    @endif</div></td>
</tr>@empty<tr><td colspan="4">Nothing configured yet.</td></tr>@endforelse</tbody></table>
@include('pagination', ['pages' => $items])</section>
@endsection
