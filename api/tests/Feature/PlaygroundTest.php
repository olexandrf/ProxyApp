<?php

declare(strict_types=1);

namespace Tests\Feature;

use App\Models\User;
use App\Services\SearchDispatcher;
use ArrayObject;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Redis;
use Laravel\Sanctum\Sanctum;
use Tests\TestCase;

class PlaygroundTest extends TestCase
{
    use RefreshDatabase;

    /** Jobs the fake dispatcher received. */
    private ArrayObject $dispatchedJobs;

    protected function setUp(): void
    {
        parent::setUp();
        Sanctum::actingAs(User::factory()->create());

        $this->dispatchedJobs = new ArrayObject;
        $this->app->instance(SearchDispatcher::class, new readonly class($this->dispatchedJobs) extends SearchDispatcher
        {
            public function __construct(private ArrayObject $jobs) {}

            public function dispatch(array $job): void
            {
                $this->jobs[] = $job;
            }

            public function await(string $id, int $timeoutSec): ?array
            {
                return [
                    'id' => $id, 'status' => 'success', 'fetch_mode' => 'browser', 'attempts' => [],
                    'parsed' => ['organic_results' => [['position' => 1, 'title' => 'T']]],
                ];
            }
        });
    }

    public function test_search_is_queued_for_the_worker(): void
    {
        Redis::shouldReceive('get')->once()->andReturn(null);
        Redis::shouldReceive('setex')->once()->andReturn(true);

        $this->postJson('/api/dashboard/playground', ['q' => 'coffee'])
            ->assertOk()
            ->assertJsonPath('http_status', 200)
            ->assertJsonPath('response.search_metadata.fetch_mode', 'browser');
        $this->assertCount(1, $this->dispatchedJobs);
        $this->assertSame('coffee', $this->dispatchedJobs[0]['q']);
    }

    /** The no-proxy test mode is gone: an old client that still sends `test` gets a normal search. */
    public function test_a_test_parameter_never_reaches_the_worker(): void
    {
        Redis::shouldReceive('get')->andReturn(null);
        Redis::shouldReceive('setex')->andReturn(true);

        $this->postJson('/api/dashboard/playground', ['q' => 'coffee', 'test' => true])->assertOk();
        $this->assertArrayNotHasKey('test', $this->dispatchedJobs[0]);
    }
}
