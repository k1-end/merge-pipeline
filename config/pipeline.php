<?php

return [
    'display_timezone' => env('TIME_ZONE'),
    'repository_cache' => env('REPOSITORY_CACHE_ROOT', storage_path('repositories')),
    'review_budget_usd' => (float) env('REVIEW_BUDGET_USD', 10),
    'http_timeout' => (int) env('AI_PROVIDER_TIMEOUT_SECONDS', 120),
    'git_timeout' => (int) env('GIT_OPERATION_TIMEOUT_SECONDS', 120),
    'opencode' => [
        'binary' => env('OPENCODE_BINARY', 'opencode'),
        'allowed_endpoints' => explode(',', (string) env('OPENCODE_ALLOWED_ENDPOINTS', 'https://api.openai.com/v1')),
        'agent' => env('OPENCODE_AGENT', 'review'),
        'config_dir' => env('OPENCODE_CONFIG_DIR', base_path('.opencode')),
        'timeout' => (int) env('OPENCODE_TIMEOUT_SECONDS', 600),
    ],
];
