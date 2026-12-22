<?php

declare(strict_types=1);

namespace App\Providers;

use App\Support\ApiError;
use Illuminate\Cache\RateLimiting\Limit;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\ServiceProvider;

class AppServiceProvider extends ServiceProvider
{
    public function boot(): void
    {
        // Per API key rate limit for the public search API.
        RateLimiter::for('api-key', function (Request $request): Limit {
            $apiKey = $request->attributes->get('api_key');

            return Limit::perMinute((int) config('serp.rate_limit_per_minute'))
                ->by((string) ($apiKey?->id ?? $request->ip()))
                ->response(fn (Request $request, array $headers) => ApiError::response(
                    429,
                    'rate_limited',
                    'Too many requests for this API key.',
                    null,
                    $headers,
                ));
        });
    }
}
