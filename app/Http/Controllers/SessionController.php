<?php

namespace App\Http\Controllers;

use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Symfony\Component\HttpFoundation\Response;

class SessionController
{
    public function create(Request $request)
    {
        return Inertia::render('Login', ['action' => route('login', absolute: false), 'email' => $request->old('email', '')]);
    }

    public function store(Request $request): Response
    {
        $input = $request->validate(['email' => 'required|email|max:255', 'password' => 'required|string|max:255']);
        $key = 'staff-login:'.Str::lower($input['email']).'|'.$request->ip();
        if (RateLimiter::tooManyAttempts($key, 5)) {
            throw ValidationException::withMessages(['email' => 'Too many login attempts. Try again in a minute.']);
        }
        if (! Auth::attempt(['email' => Str::lower($input['email']), 'password' => $input['password'], 'is_staff' => true])) {
            RateLimiter::hit($key, 60);
            throw ValidationException::withMessages(['email' => 'The credentials could not be verified.']);
        }
        RateLimiter::clear($key);
        $request->session()->regenerate();

        $dashboard = route('dashboard');
        $redirect = redirect()->intended($dashboard);

        // Intended destinations can include raw responses such as execution logs.
        return $redirect->getTargetUrl() === $dashboard ? $redirect : Inertia::location($redirect);
    }

    public function destroy(Request $request): RedirectResponse
    {
        Auth::logout();
        $request->session()->invalidate();
        $request->session()->regenerateToken();
        Inertia::clearHistory();

        return to_route('login');
    }
}
