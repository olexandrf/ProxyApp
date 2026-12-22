<?php

declare(strict_types=1);

namespace App\Data;

/**
 * A validated search: what to ask Google and how long the client waits.
 */
final readonly class SearchParams
{
    public function __construct(
        public string $query,
        public string $country,
        public string $language,
        public int $page,
        public int $timeoutSec,
        public bool $skipCache = false,
    ) {}

    public function usesCache(): bool
    {
        return ! $this->skipCache;
    }

    public function cacheKey(): string
    {
        $normalizedQuery = mb_strtolower(trim($this->query));

        return 'serp:cache:'.sha1("{$normalizedQuery}|{$this->country}|{$this->language}|{$this->page}");
    }
}
