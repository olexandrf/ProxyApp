<?php

declare(strict_types=1);

namespace App\Http\Requests;

use App\Data\SearchParams;
use Closure;

/**
 * Dashboard playground search. On top of the public parameters it accepts `test`:
 * the worker then opens Google directly, without leasing a ProxyScrape session.
 * Allowed only with SEARCH_TEST_MODE=true (local development).
 */
class PlaygroundSearchRequest extends SearchParamsRequest
{
    public function rules(): array
    {
        return parent::rules() + [
            'test' => ['sometimes', 'boolean', function (string $attribute, mixed $value, Closure $fail): void {
                if (filter_var($value, FILTER_VALIDATE_BOOLEAN) && ! config('serp.test_mode')) {
                    $fail('Test mode is off. Set SEARCH_TEST_MODE=true for the api service to use it.');
                }
            }],
        ];
    }

    public function toSearchParams(): SearchParams
    {
        $params = parent::toSearchParams();

        return new SearchParams(
            query: $params->query,
            country: $params->country,
            language: $params->language,
            page: $params->page,
            timeoutSec: $params->timeoutSec,
            skipCache: $params->skipCache,
            testMode: $this->boolean('test'),
        );
    }
}
