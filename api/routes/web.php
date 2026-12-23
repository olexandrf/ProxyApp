<?php

declare(strict_types=1);

use Illuminate\Support\Facades\Route;

// The API has no web pages: the dashboard is the Next.js app on port 3000.
Route::get('/', fn () => response()->json([
    'service' => 'serp-api',
    'search' => '/api/search?q={query}&country={us|gb|de|fr}',
    'auth' => 'X-API-Key header',
    'health' => '/up',
    'dashboard' => 'http://localhost:3000',
]));
