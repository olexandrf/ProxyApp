<?php

declare(strict_types=1);

namespace App\Services;

use Illuminate\Http\Client\ConnectionException;
use Illuminate\Http\JsonResponse;
use Illuminate\Support\Facades\Http;

/** Reads from the Go proxy-service and hands its answer back as is, status included. */
readonly class ProxyServiceClient
{
    private const int TIMEOUT_SEC = 3;

    public function get(string $path, array $query = []): JsonResponse
    {
        return $this->send('get', $path, $query);
    }

    private function send(string $method, string $path, array $data): JsonResponse
    {
        $url = rtrim((string) config('serp.proxy_service_url'), '/').$path;
        try {
            $response = Http::timeout(self::TIMEOUT_SEC)->asJson()->{$method}($url, $data);
        } catch (ConnectionException) {
            return response()->json(
                ['error' => 'proxy_service_unreachable', 'message' => 'proxy-service is not reachable'],
                503,
            );
        }

        return response()->json($response->json(), $response->status());
    }
}
