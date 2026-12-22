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

class PlaygroundTestModeTest extends TestCase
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
                    'id' => $id, 'status' => 'success', 'fetch_mode' => 'direct', 'attempts' => [],
                    'parsed' => ['organic_results' => [['position' => 1, 'title' => 'T']]],
                ];
            }
        });
    }

    public function test_is_refused_when_test_mode_is_off(): void
    {
        config(['serp.test_mode' => false]);

        $this->postJson('/api/dashboard/playground', ['q' => 'coffee', 'test' => true])
            ->assertStatus(422)
            ->assertJsonPath('error.code', 'validation_failed');
        $this->assertCount(0, $this->dispatchedJobs);
    }

    public function test_marks_the_job_and_bypasses_the_cache(): void
    {
        config(['serp.test_mode' => true]);
        Redis::shouldReceive('get')->never();
        Redis::shouldReceive('setex')->never();

        $this->postJson('/api/dashboard/playground', ['q' => 'coffee', 'test' => true])
            ->assertOk()
            ->assertJsonPath('http_status', 200)
            ->assertJsonPath('response.search_metadata.fetch_mode', 'direct');
        $this->assertTrue($this->dispatchedJobs[0]['test']);
    }

    public function test_regular_playground_jobs_carry_no_test_flag(): void
    {
        Redis::shouldReceive('get')->andReturn(null);
        Redis::shouldReceive('setex')->andReturn(true);

        $this->postJson('/api/dashboard/playground', ['q' => 'coffee'])->assertOk();
        $this->assertArrayNotHasKey('test', $this->dispatchedJobs[0]);
    }
}
