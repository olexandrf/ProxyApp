<?php

declare(strict_types=1);

namespace App\Http\Presenters;

use App\Models\SearchRequest;
use App\Support\ApiError;

/** SerpApi-like response bodies for a search. */
final class SearchPresenter
{
    public static function results(SearchRequest $searchRequest, array $parsed, array $extraMetadata = []): array
    {
        return [
            'search_metadata' => [
                'id' => $searchRequest->id,
                'status' => $searchRequest->status,
                'total_time_ms' => $searchRequest->latency_ms,
                'cached' => (bool) $searchRequest->cache_hit,
                'attempts' => $searchRequest->attempts_count,
                'session_id' => $searchRequest->final_session_id,
                'fetch_mode' => $searchRequest->fetch_mode,
                'created_at' => $searchRequest->created_at?->toIso8601String(),
            ] + $extraMetadata,
            'search_parameters' => [
                'q' => $searchRequest->query,
                'country' => $searchRequest->country,
                'hl' => $searchRequest->language,
                'page' => $searchRequest->page,
            ],
            'organic_results' => $parsed['organic_results'] ?? [],
            'ads' => $parsed['ads'] ?? [],
            'related_questions' => $parsed['related_questions'] ?? [],
            'related_searches' => $parsed['related_searches'] ?? [],
        ];
    }

    public static function error(SearchRequest $searchRequest, string $errorCode): array
    {
        return ApiError::body($errorCode, ApiError::messageFor($errorCode), $searchRequest->id);
    }
}
