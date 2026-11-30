@extends('layout')
@section('title', 'Sign in')
@section('content')
<section class="panel narrow">
    <h1>Staff sign in</h1>
    <form class="fields" method="post" action="{{ route('login') }}">
        @csrf
        <label>Email <input type="email" name="email" required autocomplete="username" value="{{ old('email') }}"></label>
        <label>Password <input type="password" name="password" required autocomplete="current-password"></label>
        <div><button type="submit">Sign in</button></div>
    </form>
</section>
@endsection
