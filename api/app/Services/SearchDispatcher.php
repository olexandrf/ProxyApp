<?php

declare(strict_types=1);

namespace App\Services;

use Illuminate\Support\Facades\Redis;
use Predis\Response\ServerException;

/**
 * Laravel <-> worker transport: XADD the job to the stream serp:jobs:stream, then BLPOP
 * serp:result:{id} until the deadline. A stream keeps the job until a worker confirms it, so a
 * crashed worker does not lose it. A list (not pub/sub) keeps the result even if the worker answers
 * before we start waiting.
 */
readonly class SearchDispatcher
{
    public const string JOBS_KEY = 'serp:jobs:stream';

    /** The consumer group of the workers; they create it. */
    public const string JOBS_GROUP = 'workers';

    public const string RESULT_KEY = 'serp:result:%s';

    public function dispatch(array $job): void
    {
        Redis::xadd(self::JOBS_KEY, [
            'job' => json_encode($job, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES),
        ]);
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

    /** Jobs no worker has taken yet. Finished ones are deleted, so the rest of the stream is running. */
    public function queueDepth(): int
    {
        $jobs = (int) Redis::xlen(self::JOBS_KEY);
        if ($jobs === 0) {
            return 0;
        }

        try {
            $running = (int) (Redis::xpending(self::JOBS_KEY, self::JOBS_GROUP)[0] ?? 0);
        } catch (ServerException) {
            $running = 0; // NOGROUP: no worker has started yet
        }

        return max(0, $jobs - $running);
    }
}
