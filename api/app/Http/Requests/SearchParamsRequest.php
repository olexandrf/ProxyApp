<?php

declare(strict_types=1);

namespace App\Http\Requests;

use App\Data\SearchParams;
use App\Support\ApiError;
use Illuminate\Contracts\Validation\Validator;
use Illuminate\Foundation\Http\FormRequest;
use Illuminate\Http\Exceptions\HttpResponseException;
use Illuminate\Validation\Rule;

/** Parameters of GET /api/search and of the dashboard playground: q, country, hl, page, timeout, no_cache. */
class SearchParamsRequest extends FormRequest
{
    public function authorize(): bool
    {
        return true;
    }

    public function rules(): array
    {
        return [
            'q' => ['required', 'string', 'min:1', 'max:256'],
            'country' => ['sometimes', 'string', Rule::in(config('serp.countries'))],
            'hl' => ['sometimes', 'string', 'regex:/^[a-z]{2}(-[A-Za-z]{2})?$/'],
            'page' => ['sometimes', 'integer', 'min:1', 'max:10'],
            'timeout' => ['sometimes', 'integer', 'min:5', 'max:'.config('serp.max_timeout')],
            'no_cache' => ['sometimes', 'boolean'],
        ];
    }

    public function toSearchParams(): SearchParams
    {
        return new SearchParams(
            query: trim((string) $this->input('q')),
            country: strtolower((string) $this->input('country', 'us')),
            language: (string) $this->input('hl', 'en'),
            page: (int) $this->input('page', 1),
            timeoutSec: (int) $this->input('timeout', config('serp.default_timeout')),
            skipCache: $this->boolean('no_cache'),
        );
    }

    protected function failedValidation(Validator $validator): never
    {
        throw new HttpResponseException(ApiError::validation($validator));
    }
}
