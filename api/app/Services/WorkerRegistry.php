<?php

declare(strict_types=1);

namespace App\Services;

use Illuminate\Support\Facades\Redis;

/**
 * Workers that sent a heartbeat recently: each keeps serp:workers:{id} alive for 15 s.
 */
class WorkerRegistry
{
    private const string HEARTBEAT_KEYS = 'serp:workers:*';

    /** @return list<array<string, string>> */
    public function online(): array
    {
        $workers = [];
        foreach (Redis::keys(self::HEARTBEAT_KEYS) as $key) {
            if ($heartbeat = Redis::hgetall($key)) {
                $workers[] = $heartbeat;
            }
        }
        usort($workers, fn (array $a, array $b) => strcmp($a['id'] ?? '', $b['id'] ?? ''));

        return $workers;
    }
}
