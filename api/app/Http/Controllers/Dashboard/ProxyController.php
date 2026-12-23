<?php

declare(strict_types=1);

namespace App\Http\Controllers\Dashboard;

use App\Http\Controllers\Controller;
use App\Services\ProxyServiceClient;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;

/**
 * Passes the Go proxy-service's read-only views through to the dashboard.
 */
class ProxyController extends Controller
{
    public function __construct(private readonly ProxyServiceClient $proxyService) {}

    public function sessions(Request $request): JsonResponse
    {
        return $this->proxyService->get('/v1/sessions', $request->only('state', 'country', 'limit', 'cursor'));
    }

    public function health(): JsonResponse
    {
        return $this->proxyService->get('/v1/endpoint/health');
    }

    public function stats(): JsonResponse
    {
        return $this->proxyService->get('/v1/stats');
    }
}
