<?php

declare(strict_types=1);

return [
    'countries' => array_filter(explode(',', env('SERP_COUNTRIES', 'us,gb,de,fr'))),
    'default_timeout' => (int) env('SEARCH_DEFAULT_TIMEOUT', 30), // seconds a client waits
    'max_timeout' => (int) env('SEARCH_MAX_TIMEOUT', 60),
    'cache_ttl' => (int) env('SEARCH_CACHE_TTL', 600),
    'rate_limit_per_minute' => (int) env('API_KEY_RATE_LIMIT', 60),
    'retry_after' => (int) env('SEARCH_RETRY_AFTER', 10), // Retry-After on 503
    'proxy_service_url' => env('PROXY_SERVICE_URL', 'http://proxy:8090'),
    // Playground "test" searches: the worker opens Google directly, no proxy session.
    // For local development only: the request goes out from this machine's IP.
    'test_mode' => (bool) env('SEARCH_TEST_MODE', false),
    'demo' => [
        'email' => env('DEMO_EMAIL', 'demo@example.com'),
        'password' => env('DEMO_PASSWORD', 'password'),
        'api_key' => env('DEMO_API_KEY', 'sk_test_demo_key_change_me_000000000000'),
    ],
];
