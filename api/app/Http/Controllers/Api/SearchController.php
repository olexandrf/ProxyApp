<?php

declare(strict_types=1);

namespace App\Http\Controllers\Api;

use App\Http\Controllers\Controller;
use App\Http\Presenters\SearchPresenter;
use App\Http\Requests\SearchParamsRequest;
use App\Models\SearchRequest;
use App\Services\SearchService;
use App\Support\ApiError;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;

class SearchController extends Controller
{
    public function __construct(private readonly SearchService $searchService) {}

    /** GET /api/search?q=...&country=us&hl=en&page=1&no_cache=0&timeout=120 */
    public function search(SearchParamsRequest $request): JsonResponse
    {
        $outcome = $this->searchService->run(
            $request->user(),
            $request->attributes->get('api_key'),
            $request->toSearchParams(),
        );
        $headers = $outcome->httpStatus === 503
            ? ['Retry-After' => (string) config('serp.retry_after', 10)]
            : [];

        return response()->json($outcome->body, $outcome->httpStatus, $headers);
    }

    /** GET /api/searches/{id}: a past search of the key's owner. */
    public function show(Request $request, string $id): JsonResponse
    {
        $searchRequest = SearchRequest::with('result')->where('user_id', $request->user()->id)->find($id);
        if (! $searchRequest) {
            return ApiError::response(404, 'not_found', 'No such search.');
        }

        return match ($searchRequest->status) {
            'success', 'empty' => response()->json(
                SearchPresenter::results($searchRequest, $searchRequest->result?->parsed ?? []),
            ),
            'pending' => response()->json(
                ['search_metadata' => ['id' => $searchRequest->id, 'status' => 'pending']],
                202,
            ),
            default => self::failedSearch($searchRequest),
        };
    }

    private static function failedSearch(SearchRequest $searchRequest): JsonResponse
    {
        $errorCode = $searchRequest->error_code ?? 'upstream_blocked';

        return ApiError::response(
            ApiError::statusFor($errorCode),
            $errorCode,
            ApiError::messageFor($errorCode),
            $searchRequest->id,
        );
    }
}
