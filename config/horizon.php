<?php

$worker = [
    'connection' => 'redis',
    'balance' => 'simple',
    'maxProcesses' => 1,
    'maxTime' => 3600,
    'tries' => 1,
    'timeout' => 900,
];

return [
    'prefix' => env('HORIZON_PREFIX', env('REDIS_PREFIX', 'merge_pipeline_laravel:').'horizon:'),
    'middleware' => ['web', 'auth'],
    'waits' => ['redis:default' => 60, 'redis:size-labeling' => 60],
    'defaults' => [],
    'environments' => [
        '*' => [
            'pipeline' => [...$worker, 'queue' => ['default']],
            'size-labeling' => [...$worker, 'queue' => ['size-labeling']],
        ],
    ],
];
