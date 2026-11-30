<!doctype html>
<html lang="en">
<head>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
    <meta name="csrf-token" content="{{ csrf_token() }}">
    <title>@yield('title', 'Dashboard') · Merge Pipeline</title>
    <link rel="stylesheet" href="{{ asset('pipeline.css') }}">
    <script src="{{ asset('pipeline.js') }}" defer></script>
</head>
<body>
<header>
    <a class="brand" href="{{ route('dashboard') }}">Merge Pipeline</a>
    @auth
    <nav aria-label="Dashboard">
        <a href="{{ route('mrs') }}">Merge requests</a><a href="{{ route('reviews') }}">Reviews</a><a href="{{ route('projects') }}">Projects</a>
        <a href="{{ route('sources') }}">Git sources</a><a href="{{ route('providers') }}">AI providers</a><a href="{{ route('sizes') }}">Size labels</a><a href="{{ route('sync.logs') }}">Sync logs</a>
        <form method="post" action="{{ route('logout') }}">@csrf<button type="submit" class="secondary">Sign out</button></form>
    </nav>
    @endauth
</header>
<main>
    @if(session('status')) <p class="notice" role="status">{{ session('status') }}</p> @endif
    @if(session('error')) <p class="notice error" role="alert">{{ session('error') }}</p> @endif
    @if($errors->any()) <ul class="notice error" role="alert">@foreach($errors->all() as $error)<li>{{ $error }}</li>@endforeach</ul> @endif
    @yield('content')
</main>
</body>
</html>
