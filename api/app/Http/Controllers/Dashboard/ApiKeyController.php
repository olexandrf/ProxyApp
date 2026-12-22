<?php

declare(strict_types=1);

namespace App\Http\Controllers\Dashboard;

use App\Http\Controllers\Controller;
use App\Models\ApiKey;
use App\Services\ApiKeyService;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;

class ApiKeyController extends Controller
{
    public function index(Request $request): JsonResponse
    {
        $keys = $request->user()->apiKeys()->latest()->get()
            ->map(fn (ApiKey $key) => $key->only('id', 'name', 'prefix', 'last_used_at', 'revoked_at', 'created_at'));

        return response()->json($keys);
    }

    /** The plain key is in this response only; the database keeps its hash. */
    public function store(Request $request, ApiKeyService $apiKeys): JsonResponse
    {
        $data = $request->validate(['name' => 'required|string|max:64']);
        [$key, $plainKey] = $apiKeys->create($request->user(), $data['name']);

        return response()->json($key->only('id', 'name', 'prefix', 'created_at') + ['key' => $plainKey], 201);
    }

    public function revoke(Request $request, int $id): JsonResponse
    {
        $request->user()->apiKeys()->findOrFail($id)->update(['revoked_at' => now()]);

        return response()->json(['ok' => true]);
    }
}
