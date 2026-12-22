<?php

declare(strict_types=1);

namespace App\Support;

use Illuminate\Contracts\Validation\Validator;
use Illuminate\Http\JsonResponse;

/** One error envelope for the public API: {"error": {"code", "message", "request_id"}}. */
final class ApiError
{
    public static function body(string $code, string $message, ?string $requestId = null): array
    {
        return ['error' => ['code' => $code, 'message' => $message, 'request_id' => $requestId]];
    }

    public static function response(
        int $status,
        string $code,
        string $message,
        ?string $requestId = null,
        array $headers = [],
    ): JsonResponse {
        return response()->json(self::body($code, $message, $requestId), $status, $headers);
    }

    public static function validation(Validator $validator): JsonResponse
    {
        $body = self::body('validation_failed', $validator->errors()->first());
        $body['error']['fields'] = $validator->errors()->toArray();

        return response()->json($body, 422);
    }

    /** HTTP status for a worker error code. */
    public static function statusFor(?string $errorCode): int
    {
        return match ($errorCode) {
            'proxy_unavailable', 'queue_full' => 503,
            'timeout' => 504,
            default => 502, // upstream_blocked, parse_error, internal_error
        };
    }

    public static function messageFor(?string $errorCode): string
    {
        return match ($errorCode) {
            'upstream_blocked' => 'Google blocked every attempt; retry later.',
            'parse_error' => 'Google answered, but the page could not be parsed.',
            'proxy_unavailable' => 'The proxy is unavailable right now; retry later.',
            'timeout' => 'The search did not finish within the timeout.',
            default => 'The search failed.',
        };
    }
}
