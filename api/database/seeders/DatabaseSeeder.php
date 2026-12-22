<?php

declare(strict_types=1);

namespace Database\Seeders;

use App\Models\User;
use App\Services\ApiKeyService;
use Illuminate\Database\Seeder;

/** Demo user and a known API key, so a fresh clone works with one command. Idempotent. */
class DatabaseSeeder extends Seeder
{
    public function run(ApiKeyService $keys): void
    {
        $demo = config('serp.demo');
        $user = User::firstOrCreate(
            ['email' => $demo['email']],
            ['name' => 'Demo', 'password' => $demo['password']],
        );
        $keys->create($user, 'demo key', $demo['api_key']);
    }
}
