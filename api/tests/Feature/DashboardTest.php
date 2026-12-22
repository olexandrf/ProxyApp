<?php

declare(strict_types=1);

namespace Tests\Feature;

use App\Models\User;
use App\Services\ApiKeyService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Redis;
use Laravel\Sanctum\Sanctum;
use Predis\Response\ServerException;
use Tests\TestCase;

class DashboardTest extends TestCase
{
    use RefreshDatabase;

    private User $user;

    protected function setUp(): void
    {
        parent::setUp();
        $this->user = User::factory()->create();
        Sanctum::actingAs($this->user);
    }

    public function test_stats_overview(): void
    {
        Redis::shouldReceive('xlen')->andReturn(5);
        Redis::shouldReceive('xpending')->andReturn([2, '1-0', '2-0', [['w1', '2']]]);
        Redis::shouldReceive('keys')->andReturn(['serp:workers:w1']);
        Redis::shouldReceive('hgetall')->andReturn(['id' => 'w1', 'busy' => '0']);

        $this->getJson('/api/dashboard/stats?window=5')
            ->assertOk()
            ->assertJsonPath('window_minutes', 5)
            ->assertJsonPath('queue_depth', 3)
            ->assertJsonPath('workers_online', 1)
            ->assertJsonCount(5, 'series');
    }

    public function test_queue_depth_before_the_first_worker_starts(): void
    {
        Redis::shouldReceive('xlen')->andReturn(4);
        Redis::shouldReceive('xpending')->andThrow(new ServerException('NOGROUP No such consumer group'));
        Redis::shouldReceive('keys')->andReturn([]);

        $this->getJson('/api/dashboard/workers')->assertOk()->assertJsonPath('queue_depth', 4);
    }

    public function test_api_key_create_list_revoke(): void
    {
        $plainKey = $this->postJson('/api/dashboard/keys', ['name' => 'ci'])->assertCreated()->json('key');
        $this->assertStringStartsWith('sk_live_', $plainKey);

        $id = $this->getJson('/api/dashboard/keys')->assertOk()->json('0.id');
        $this->deleteJson("/api/dashboard/keys/{$id}")->assertOk();
        $this->assertNotNull(app(ApiKeyService::class)->find($plainKey)->revoked_at);
    }

    public function test_proxy_views_are_passed_through(): void
    {
        Http::fake(['*/v1/stats' => Http::response(['leases' => 7], 200)]);

        $this->getJson('/api/dashboard/proxy/stats')->assertOk()->assertJsonPath('leases', 7);
    }
}
