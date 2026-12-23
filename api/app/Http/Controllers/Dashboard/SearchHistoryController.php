<?php

declare(strict_types=1);

namespace App\Http\Controllers\Dashboard;

use App\Http\Controllers\Controller;
use App\Models\SearchRequest;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Http\Response;
use Illuminate\Support\Facades\Redis;

/** The user's past searches with their attempts and parsed results. */
class SearchHistoryController extends Controller
{
    private const array LIST_COLUMNS = [
        'id', 'source', 'query', 'country', 'language', 'page', 'status', 'error_code', 'latency_ms',
        'attempts_count', 'final_session_id', 'fetch_mode', 'cache_hit', 'worker_id', 'created_at', 'finished_at',
    ];

    /**
     * Newest first, a page at a time. Cursor pagination: the cursor holds created_at and id of
     * the last row, so searches that arrive while the user pages do not shift the pages, and
     * the query stays an index range scan on (user_id, created_at) however deep the page is.
     * created_at has one-second precision, so id breaks ties.
     */
    public function index(Request $request): JsonResponse
    {
        $limit = max(1, min(100, (int) $request->input('limit', 20)));
        $query = SearchRequest::query()
            ->where('user_id', $request->user()->id)
            ->orderByDesc('created_at')
            ->orderByDesc('id');
        if ($status = $request->input('status')) {
            $query->where('status', $status);
        }

        // { data, per_page, next_cursor, prev_cursor, next_page_url, prev_page_url, path }
        return response()->json($query->cursorPaginate($limit, self::LIST_COLUMNS));
    }

    public function show(Request $request, string $id): JsonResponse
    {
        $searchRequest = SearchRequest::with(['attempts', 'result'])
            ->where('user_id', $request->user()->id)
            ->findOrFail($id);

        return response()->json($searchRequest);
    }

    /** The HTML of a page the parser failed on; the worker keeps it in Redis for 24 hours. */
    public function rawHtml(Request $request, string $id): Response
    {
        SearchRequest::where('user_id', $request->user()->id)->findOrFail($id);
        $html = Redis::get("serp:raw:{$id}");
        abort_if(! $html, 404, 'Raw HTML is kept only for failed parses, for 24 hours.');

        return response($html, 200, ['Content-Type' => 'text/plain; charset=UTF-8']);
    }
}
