<?php

declare(strict_types=1);

namespace App\Services;

use Illuminate\Support\Facades\Redis;

/**
 * Laravel <-> worker transport: RPUSH the job to serp:jobs, then BLPOP serp:result:{id}
 * until the deadline. A list (not pub/sub) keeps the result even if the worker answers
 * before we start waiting.
 */
readonly class SearchDispatcher
{
    public const string JOBS_KEY = 'serp:jobs';

    public const string RESULT_KEY = 'serp:result:%s';

    public function dispatch(array $job): void
    {
        Redis::rpush(self::JOBS_KEY, json_encode($job, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES));
    }

    /** @return array|null the worker's result, or null on timeout */
    public function await(string $id, int $timeoutSec): ?array
    {
        $popped = Redis::blpop([sprintf(self::RESULT_KEY, $id)], max(1, $timeoutSec));
        if (! $popped) {
            return null;
        }
        $payload = is_array($popped) ? end($popped) : $popped;

        return json_decode($payload, true);
    }

    public function queueDepth(): int
    {
        return (int) Redis::llen(self::JOBS_KEY);
    }
}
