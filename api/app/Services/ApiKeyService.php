<?php

declare(strict_types=1);

namespace App\Services;

use App\Models\ApiKey;
use App\Models\User;
use Illuminate\Support\Str;

/**
 * API keys: "sk_live_" + 40 random chars, shown once. The database keeps a sha256 hash
 * (high-entropy keys do not need bcrypt, and lookups stay O(1)) and a short prefix.
 */
class ApiKeyService
{
    /** @return array{0: ApiKey, 1: string} the model and the plain key */
    public function create(User $user, string $name, ?string $plain = null): array
    {
        $plain ??= 'sk_live_'.Str::random(40);
        $key = ApiKey::firstOrCreate(
            ['key_hash' => ApiKey::hash($plain)],
            ['user_id' => $user->id, 'name' => $name, 'prefix' => substr($plain, 0, 12)],
        );

        return [$key, $plain];
    }

    public function find(string $plain): ?ApiKey
    {
        return ApiKey::with('user')->where('key_hash', ApiKey::hash($plain))->first();
    }
}
