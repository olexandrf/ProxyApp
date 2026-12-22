<?php

declare(strict_types=1);

namespace App\Http\Controllers\Dashboard;

use App\Http\Controllers\Controller;
use App\Models\SearchRequest;
use App\Services\SearchDispatcher;
use App\Services\WorkerRegistry;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Collection;

/** Overview numbers for the dashboard home page and the worker list. */
class StatsController extends Controller
{
    private const array SUCCESS_STATUSES = ['success', 'empty'];

    /** The chart shows at most this many one-minute buckets. */
    private const int CHART_MINUTES = 30;

    public function __construct(
        private readonly SearchDispatcher $dispatcher,
        private readonly WorkerRegistry   $workers,
    ) {}

    public function overview(Request $request): JsonResponse
    {
        $windowMinutes = max(1, min(1440, (int) $request->input('window', 15)));
        $searches = SearchRequest::where('user_id', $request->user()->id)
            ->where('created_at', '>=', now()->subMinutes($windowMinutes))
            ->get(['status', 'latency_ms', 'attempts_count', 'cache_hit', 'fetch_mode', 'created_at']);

        $finished = $searches->where('status', '!=', 'pending');
        $succeeded = $finished->whereIn('status', self::SUCCESS_STATUSES);
        $live = $finished->where('cache_hit', false);
        $latencies = $live->pluck('latency_ms')->filter()->sort()->values();

        return response()->json([
            'window_minutes' => $windowMinutes,
            'total' => $searches->count(),
            'pending' => $searches->where('status', 'pending')->count(),
            'by_status' => $finished->countBy('status'),
            'success_rate' => self::share($succeeded->count(), $finished->count()),
            'p50_ms' => self::percentile($latencies, 0.5),
            'p95_ms' => self::percentile($latencies, 0.95),
            'avg_attempts' => $live->isEmpty() ? null : round($live->avg('attempts_count'), 2),
            'cache_rate' => self::share($finished->where('cache_hit', true)->count(), $finished->count()),
            'queue_depth' => $this->dispatcher->queueDepth(),
            'workers_online' => count($this->workers->online()),
            'series' => self::perMinute($finished, min($windowMinutes, self::CHART_MINUTES)),
        ]);
    }

    public function workers(): JsonResponse
    {
        return response()->json([
            'queue_depth' => $this->dispatcher->queueDepth(),
            'workers' => $this->workers->online(),
        ]);
    }

    private static function share(int $part, int $total): ?float
    {
        return $total > 0 ? round($part / $total, 4) : null;
    }

    /** @param  Collection<int, int>  $sortedValues */
    private static function percentile(Collection $sortedValues, float $quantile): ?int
    {
        if ($sortedValues->isEmpty()) {
            return null;
        }
        $index = (int) min($sortedValues->count() - 1, floor($quantile * $sortedValues->count()));

        return $sortedValues[$index];
    }

    /** Successful and failed searches per minute, oldest first. */
    private static function perMinute(Collection $finished, int $minutes): array
    {
        $series = [];
        for ($minutesAgo = $minutes - 1; $minutesAgo >= 0; $minutesAgo--) {
            $from = now()->subMinutes($minutesAgo + 1);
            $to = now()->subMinutes($minutesAgo);
            $bucket = $finished->filter(fn (SearchRequest $search) => $search->created_at >= $from && $search->created_at < $to);
            $series[] = [
                'ts' => $to->toIso8601String(),
                'ok' => $bucket->whereIn('status', self::SUCCESS_STATUSES)->count(),
                'failed' => $bucket->whereNotIn('status', self::SUCCESS_STATUSES)->count(),
            ];
        }

        return $series;
    }
}
