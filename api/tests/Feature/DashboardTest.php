<?php

declare(strict_types=1);

namespace Tests\Feature;

use App\Models\SearchRequest;
use App\Models\User;
use App\Services\ApiKeyService;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Redis;
use Laravel\Sanctum\Sanctum;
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
        Redis::shouldReceive('llen')->andReturn(3);
        Redis::shouldReceive('keys')->andReturn(['serp:workers:w1']);
        Redis::shouldReceive('hgetall')->andReturn(['id' => 'w1', 'busy' => '0']);

        $this->getJson('/api/dashboard/stats?window=5')
            ->assertOk()
            ->assertJsonPath('window_minutes', 5)
            ->assertJsonPath('queue_depth', 3)
            ->assertJsonPath('workers_online', 1)
            ->assertJsonCount(5, 'series');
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

    public function test_search_history_pages_with_a_cursor(): void
    {
        // Five searches, three of them in the same second: the id has to break the tie.
        $base = Carbon::parse('2026-12-23 12:00:00');
        foreach ([0, 0, 0, 1, 2] as $i => $second) {
            $this->search("q{$i}", $base->copy()->addSeconds($second));
        }
        $this->search('someone else', $base, User::factory()->create());

        $newestFirst = SearchRequest::where('user_id', $this->user->id)
            ->orderByDesc('created_at')->orderByDesc('id')->pluck('id')->all();

        $seen = [];
        $cursor = null;
        $pages = 0;
        do {
            $page = $this->getJson('/api/dashboard/requests?limit=2'.($cursor ? "&cursor={$cursor}" : ''))
                ->assertOk()->json();
            $seen = [...$seen, ...array_column($page['data'], 'id')];
            $cursor = $page['next_cursor'];
            $pages++;
            if ($pages === 1) {
                // A search that arrives between pages goes to the front and shifts nothing.
                $this->search('new', $base->copy()->addMinute());
            }
        } while ($cursor !== null);

        $this->assertSame(3, $pages);
        $this->assertSame($newestFirst, $seen);

        $this->getJson('/api/dashboard/requests?limit=2&status=failed')
            ->assertOk()->assertJsonCount(1, 'data')->assertJsonPath('data.0.query', 'q4')
            ->assertJsonPath('next_cursor', null);
    }

    public function test_proxy_sessions_pass_the_cursor_through(): void
    {
        Http::fake(['*/v1/sessions*' => Http::response(['items' => [], 'total' => 0, 'next_cursor' => null], 200)]);

        $this->getJson('/api/dashboard/proxy/sessions?limit=50&cursor=abc&state=idle')->assertOk();
        Http::assertSent(fn ($request) => str_contains($request->url(), 'cursor=abc')
            && str_contains($request->url(), 'state=idle') && str_contains($request->url(), 'limit=50'));
    }

    private function search(string $query, Carbon $at, ?User $user = null): SearchRequest
    {
        $searchRequest = SearchRequest::create([
            'user_id' => ($user ?? $this->user)->id, 'query' => $query, 'country' => 'us', 'language' => 'en',
            'status' => $query === 'q4' ? 'failed' : 'success',
        ]);
        $searchRequest->forceFill(['created_at' => $at, 'updated_at' => $at])->saveQuietly();

        return $searchRequest;
    }
}
