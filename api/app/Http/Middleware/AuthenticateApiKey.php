<?php

declare(strict_types=1);

namespace App\Http\Middleware;

use App\Services\ApiKeyService;
use App\Support\ApiError;
use Closure;
use Illuminate\Http\Request;
use Symfony\Component\HttpFoundation\Response;

/** Public API auth: X-API-Key header or Authorization: Bearer <key>. */
class AuthenticateApiKey
{
    public function __construct(private ApiKeyService $keys) {}

    public function handle(Request $request, Closure $next): Response
    {
        $plain = $request->header('X-API-Key') ?: $request->bearerToken();
        if (! $plain) {
            return ApiError::response(401, 'unauthenticated', 'Pass the API key in X-API-Key or Authorization: Bearer.');
        }
        $key = $this->keys->find($plain);
        if (! $key) {
            return ApiError::response(401, 'invalid_api_key', 'The API key is not valid.');
        }
        if ($key->revoked_at) {
            return ApiError::response(403, 'api_key_revoked', 'The API key was revoked.');
        }
        if (! $key->last_used_at || $key->last_used_at->lt(now()->subMinute())) {
            $key->forceFill(['last_used_at' => now()])->saveQuietly();
        }
        $request->attributes->set('api_key', $key);
        $request->setUserResolver(fn () => $key->user);

        return $next($request);
    }
}
