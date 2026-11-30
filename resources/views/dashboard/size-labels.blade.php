@extends('layout')
@section('title', 'Size labels')
@section('content')
<div class="heading"><h1>Size labels</h1><form method="post" action="{{ route('sizes.relabel') }}">@csrf<button class="secondary" type="submit">Relabel open requests</button></form></div>
<form method="post" class="panel fields narrow">@csrf
    <p>Labels use added plus deleted lines. Revision {{ $policy->revision }} · {{ $counts['completed'] ?? 0 }} complete · {{ $counts['failed'] ?? 0 }} failed</p>
    @include('checkbox', ['field' => 'enabled', 'label' => 'Enable size labels', 'checked' => $policy->enabled])
    @foreach(['xs_max' => 'XS max', 's_max' => 'S max', 'm_max' => 'M max', 'l_max' => 'L max'] as $field => $label)
    <label>{{ $label }} <input type="number" name="{{ $field }}" min="0" required value="{{ old($field, $policy->{$field}) }}"></label>
    @endforeach
    <div><button type="submit">Save size policy</button></div>
</form>
@endsection
