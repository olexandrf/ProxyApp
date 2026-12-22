<?php

declare(strict_types=1);

namespace Tests\Feature;

use App\Models\SearchRequest;
use App\Models\User;
use App\Services\ApiKeyService;
use App\Services\SearchDispatcher;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Redis;
use Tests\TestCase;

class SearchApiTest extends TestCase
{
    use RefreshDatabase;

    private string $key;

    protected function setUp(): void
    {
        parent::setUp();
        $user = User::factory()->create();
        [, $this->key] = app(ApiKeyService::class)->create($user, 'test');
        Redis::shouldReceive('get')->andReturn(null)->byDefault();
        Redis::shouldReceive('setex')->andReturn(true)->byDefault();
    }

    private function fakeWorker(?array $result): void
    {
        $this->app->instance(SearchDispatcher::class, new readonly class($result) extends SearchDispatcher
        {
            public function __construct(private ?array $result) {}

            public function dispatch(array $job): void {}

            public function await(string $id, int $timeoutSec): ?array
            {
                return $this->result === null ? null : ['id' => $id] + $this->result;
            }
        });
    }

    public function test_requires_api_key(): void
    {
        $this->getJson('/api/search?q=x')->assertStatus(401)->assertJsonPath('error.code', 'unauthenticated');
        $this->getJson('/api/search?q=x', ['X-API-Key' => 'nope'])->assertStatus(401);
    }

    public function test_validation(): void
    {
        $this->getJson('/api/search?country=zz', ['X-API-Key' => $this->key])
            ->assertStatus(422)->assertJsonPath('error.code', 'validation_failed');
    }

    public function test_success_is_returned_and_logged(): void
    {
        $this->fakeWorker([
            'status' => 'success', 'fetch_mode' => 'browser', 'final_session_id' => 's_abc', 'worker_id' => 'w1',
            'attempts' => [
                ['n' => 1, 'session_id' => 's_x', 'exit_ip' => '1.2.3.4', 'mode' => 'browser', 'outcome' => 'captcha', 'http_status' => 429, 'latency_ms' => 300],
                ['n' => 2, 'session_id' => 's_abc', 'exit_ip' => '1.2.3.5', 'mode' => 'browser', 'outcome' => 'ok', 'http_status' => 200, 'latency_ms' => 500],
            ],
            'parsed' => ['organic_results' => [['position' => 1, 'title' => 'T', 'link' => 'https://a.example', 'snippet' => 's']],
                'ads' => [], 'related_questions' => [], 'related_searches' => []],
            'parser_version' => 't',
        ]);

        $this->getJson('/api/search?q=coffee&country=us', ['Authorization' => 'Bearer '.$this->key])
            ->assertOk()
            ->assertJsonPath('search_metadata.status', 'success')
            ->assertJsonPath('search_metadata.attempts', 2)
            ->assertJsonPath('search_metadata.session_id', 's_abc')
            ->assertJsonPath('organic_results.0.title', 'T');

        $req = SearchRequest::with('attempts')->first();
        $this->assertSame('success', $req->status);
        $this->assertCount(2, $req->attempts);
    }

    public function test_blocked_maps_to_502(): void
    {
        $this->fakeWorker(['status' => 'failed', 'error_code' => 'upstream_blocked', 'attempts' => []]);
        $this->getJson('/api/search?q=x', ['X-API-Key' => $this->key])
            ->assertStatus(502)->assertJsonPath('error.code', 'upstream_blocked');
    }

    public function test_proxy_unavailable_maps_to_503_with_retry_after(): void
    {
        $this->fakeWorker(['status' => 'failed', 'error_code' => 'proxy_unavailable', 'attempts' => []]);
        $this->getJson('/api/search?q=p', ['X-API-Key' => $this->key])
            ->assertStatus(503)->assertHeader('Retry-After', '10')
            ->assertJsonPath('error.code', 'proxy_unavailable');
    }

    public function test_timeout_maps_to_504(): void
    {
        $this->fakeWorker(null);
        $this->getJson('/api/search?q=y&timeout=5', ['X-API-Key' => $this->key])
            ->assertStatus(504)->assertJsonPath('error.code', 'timeout');
    }
}
