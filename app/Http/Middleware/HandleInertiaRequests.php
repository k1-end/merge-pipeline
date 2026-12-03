<?php

namespace App\Http\Middleware;

use Illuminate\Http\Request;
use Inertia\Inertia;
use Inertia\Middleware;

class HandleInertiaRequests extends Middleware
{
    public function share(Request $request): array
    {
        Inertia::encryptHistory();

        return [
            ...parent::share($request),
            'flash' => fn () => $request->session()->only(['status', 'error']),
            'routeName' => fn () => $request->route()?->getName(),
            'csrfToken' => fn () => $request->session()->token(),
            'navigation' => fn () => $request->user()?->is_staff ? [
                'Operations' => $this->links(['dashboard' => 'Overview', 'mrs' => 'Merge requests', 'reviews' => 'Reviews', 'sync.logs' => 'Sync logs']),
                'Configuration' => $this->links(['projects' => 'Projects', 'sources' => 'Git sources', 'providers' => 'AI providers', 'sizes' => 'Size labels']),
            ] : null,
            'logoutUrl' => fn () => route('logout', absolute: false),
        ];
    }

    private function links(array $labels): array
    {
        return collect($labels)->mapWithKeys(fn (string $label, string $name) => [
            $name => ['label' => $label, 'url' => route($name, absolute: false)],
        ])->all();
    }
}
