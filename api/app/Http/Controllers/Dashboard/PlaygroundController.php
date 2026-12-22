<?php

declare(strict_types=1);

namespace App\Http\Controllers\Dashboard;

use App\Http\Controllers\Controller;
use App\Http\Requests\PlaygroundSearchRequest;
use App\Services\SearchService;
use Illuminate\Http\JsonResponse;

/**
 * Runs a search from the dashboard as the logged-in user, without an API key.
 */
class PlaygroundController extends Controller
{
    public function search(PlaygroundSearchRequest $request, SearchService $searchService): JsonResponse
    {
        $outcome = $searchService->run($request->user(), null, $request->toSearchParams(), 'playground');

        return response()->json([
            'http_status' => $outcome->httpStatus,
            'request_id' => $outcome->searchRequest->id,
            'response' => $outcome->body,
        ]);
    }
}
