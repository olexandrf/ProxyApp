<?php

declare(strict_types=1);

namespace App\Data;

use App\Models\SearchRequest;

/**
 * What a finished search returns to the caller: the logged request and the HTTP answer.
 */
final readonly class SearchOutcome
{
    public function __construct(
        public SearchRequest $searchRequest,
        public int $httpStatus,
        public array $body,
    ) {}
}
