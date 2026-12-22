<?php

declare(strict_types=1);

namespace App\Services;

use App\Data\SearchOutcome;
use App\Data\SearchParams;
use App\Http\Presenters\SearchPresenter;
use App\Models\ApiKey;
use App\Models\SearchRequest;
use App\Models\User;
use App\Support\ApiError;
use Carbon\CarbonInterface;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Redis;

/**
 * One search end to end: cache -> log the request -> enqueue -> wait -> record -> respond.
 * Used by the public API (API key) and by the dashboard playground (logged-in user).
 */
readonly class SearchService
{
    private const array SUCCESS_STATUSES = ['success', 'empty'];

    /** Extra seconds to wait for the worker past the client's timeout. */
    private const int AWAIT_GRACE_SEC = 2;

    public function __construct(private SearchDispatcher $dispatcher) {}

    public function run(User $user, ?ApiKey $apiKey, SearchParams $params, string $source = 'api'): SearchOutcome
    {
        $startedAt = microtime(true);
        $attributes = [
            'user_id' => $user->id,
            'api_key_id' => $apiKey?->id,
            'source' => $source,
            'query' => $params->query,
            'country' => $params->country,
            'language' => $params->language,
            'page' => $params->page,
        ];

        if ($params->usesCache() && ($cached = $this->readCache($params)) !== null) {
            return $this->answerFromCache($attributes, $cached, $startedAt);
        }

        $searchRequest = SearchRequest::create($attributes + ['status' => 'pending']);
        $this->dispatcher->dispatch($this->jobFor($searchRequest, $params));
        $result = $this->dispatcher->await($searchRequest->id, $params->timeoutSec + self::AWAIT_GRACE_SEC);
        $latencyMs = self::millisecondsSince($startedAt);

        if ($result === null) {
            $searchRequest->update([
                'status' => 'timeout',
                'error_code' => 'timeout',
                'latency_ms' => $latencyMs,
                'finished_at' => now(),
            ]);

            return new SearchOutcome($searchRequest, 504, SearchPresenter::error($searchRequest, 'timeout'));
        }

        $this->recordResult($searchRequest, $result, $latencyMs);

        if (in_array($result['status'], self::SUCCESS_STATUSES, true)) {
            if ($params->usesCache()) {
                $this->writeCache($params, $result);
            }

            return new SearchOutcome(
                $searchRequest,
                200,
                SearchPresenter::results($searchRequest->fresh(), $result['parsed']),
            );
        }

        $errorCode = $result['error_code'] ?? 'upstream_blocked';

        return new SearchOutcome(
            $searchRequest,
            ApiError::statusFor($errorCode),
            SearchPresenter::error($searchRequest, $errorCode),
        );
    }

    /** The job the worker reads from serp:jobs (contract: docs/worker/README.md). */
    private function jobFor(SearchRequest $searchRequest, SearchParams $params): array
    {
        $job = [
            'id' => $searchRequest->id,
            'q' => $params->query,
            'gl' => $params->country,
            'hl' => $params->language,
            'page' => $params->page,
            'deadline_at' => self::isoTime(now()->addSeconds($params->timeoutSec)),
            'enqueued_at' => self::isoTime(now()),
        ];
        if ($params->testMode) {
            $job['test'] = true; // the worker fetches directly, without a proxy session
        }

        return $job;
    }

    private function readCache(SearchParams $params): ?array
    {
        $cached = Redis::get($params->cacheKey());

        return $cached ? json_decode($cached, true) : null;
    }

    private function writeCache(SearchParams $params, array $result): void
    {
        Redis::setex($params->cacheKey(), config('serp.cache_ttl'), json_encode([
            'status' => $result['status'],
            'parsed' => $result['parsed'],
            'parser_version' => $result['parser_version'] ?? null,
        ]));
    }

    private function answerFromCache(array $attributes, array $cached, float $startedAt): SearchOutcome
    {
        $searchRequest = SearchRequest::create($attributes + [
            'status' => $cached['status'],
            'cache_hit' => true,
            'attempts_count' => 0,
            'latency_ms' => self::millisecondsSince($startedAt),
            'finished_at' => now(),
        ]);
        $searchRequest->result()->create([
            'parsed' => $cached['parsed'],
            'parser_version' => $cached['parser_version'] ?? null,
            'organic_count' => count($cached['parsed']['organic_results'] ?? []),
        ]);

        return new SearchOutcome(
            $searchRequest,
            200,
            SearchPresenter::results($searchRequest, $cached['parsed'], ['cached' => true]),
        );
    }

    /** Saves the worker's result: request status, every attempt and the parsed page. */
    private function recordResult(SearchRequest $searchRequest, array $result, int $latencyMs): void
    {
        DB::transaction(function () use ($searchRequest, $result, $latencyMs): void {
            $searchRequest->update([
                'status' => match ($result['status']) {
                    'success', 'empty' => $result['status'],
                    'expired' => 'timeout',
                    default => 'failed',
                },
                'error_code' => $result['error_code'] ?? null,
                'latency_ms' => $latencyMs,
                'attempts_count' => count($result['attempts'] ?? []),
                'final_session_id' => $result['final_session_id'] ?? null,
                'fetch_mode' => $result['fetch_mode'] ?? null,
                'worker_id' => $result['worker_id'] ?? null,
                'finished_at' => now(),
            ]);

            foreach ($result['attempts'] ?? [] as $attempt) {
                $searchRequest->attempts()->create([
                    'n' => $attempt['n'],
                    'session_id' => $attempt['session_id'] ?? null,
                    'exit_ip' => $attempt['exit_ip'] ?? null,
                    'mode' => $attempt['mode'],
                    'outcome' => $attempt['outcome'],
                    'http_status' => $attempt['http_status'] ?? null,
                    'latency_ms' => $attempt['latency_ms'] ?? 0,
                    'bytes' => $attempt['bytes'] ?? 0,
                    'detail' => isset($attempt['detail']) ? mb_substr($attempt['detail'], 0, 255) : null,
                ]);
            }

            if (! empty($result['parsed']) || ! empty($result['has_raw_html'])) {
                $searchRequest->result()->create([
                    'parsed' => $result['parsed'] ?: (object) [],
                    'parser_version' => $result['parser_version'] ?? null,
                    'organic_count' => count($result['parsed']['organic_results'] ?? []),
                    'has_raw_html' => (bool) ($result['has_raw_html'] ?? false),
                ]);
            }
        });
    }

    private static function millisecondsSince(float $startedAt): int
    {
        return (int) round((microtime(true) - $startedAt) * 1000);
    }

    private static function isoTime(CarbonInterface $time): string
    {
        return $time->copy()->utc()->format('Y-m-d\TH:i:s.v\Z');
    }
}
