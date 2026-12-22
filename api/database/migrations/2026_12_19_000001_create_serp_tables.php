<?php

declare(strict_types=1);

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public function up(): void
    {
        Schema::create('api_keys', function (Blueprint $t) {
            $t->id();
            $t->foreignId('user_id')->constrained()->cascadeOnDelete();
            $t->string('name');
            $t->string('prefix', 16);              // shown in the dashboard, e.g. sk_live_ab12
            $t->string('key_hash', 64)->unique();  // sha256 of the full key
            $t->timestamp('last_used_at')->nullable();
            $t->timestamp('revoked_at')->nullable();
            $t->timestamps();
        });

        Schema::create('search_requests', function (Blueprint $t) {
            $t->uuid('id')->primary();
            $t->foreignId('user_id')->constrained()->cascadeOnDelete();
            $t->foreignId('api_key_id')->nullable()->constrained()->nullOnDelete();
            $t->string('source', 16)->default('api');  // api | playground
            $t->string('query', 512);
            $t->string('country', 2);
            $t->string('language', 8);
            $t->unsignedSmallInteger('page')->default(1);
            $t->string('status', 16)->index();         // pending | success | empty | failed | timeout
            $t->string('error_code', 32)->nullable();
            $t->unsignedInteger('latency_ms')->nullable();
            $t->unsignedSmallInteger('attempts_count')->default(0);
            $t->string('final_session_id', 32)->nullable();
            $t->string('fetch_mode', 16)->nullable();
            $t->boolean('cache_hit')->default(false);
            $t->string('worker_id', 64)->nullable();
            $t->timestamp('finished_at')->nullable();
            $t->timestamps();
            $t->index(['user_id', 'created_at']);
            $t->index('created_at');
        });

        Schema::create('search_attempts', function (Blueprint $t) {
            $t->id();
            $t->uuid('request_id');
            $t->foreign('request_id')->references('id')->on('search_requests')->cascadeOnDelete();
            $t->unsignedSmallInteger('n');
            $t->string('session_id', 32)->nullable();
            $t->string('exit_ip', 45)->nullable();
            $t->string('mode', 16);
            $t->string('outcome', 32);
            $t->unsignedSmallInteger('http_status')->nullable();
            $t->unsignedInteger('latency_ms');
            $t->unsignedInteger('bytes')->default(0);
            $t->string('detail', 255)->nullable();
            $t->index(['request_id', 'n']);
        });

        Schema::create('search_results', function (Blueprint $t) {
            $t->uuid('request_id')->primary();
            $t->foreign('request_id')->references('id')->on('search_requests')->cascadeOnDelete();
            $t->json('parsed');
            $t->string('parser_version', 32)->nullable();
            $t->unsignedSmallInteger('organic_count')->default(0);
            $t->boolean('has_raw_html')->default(false);
            $t->timestamps();
        });
    }

    public function down(): void
    {
        Schema::dropIfExists('search_results');
        Schema::dropIfExists('search_attempts');
        Schema::dropIfExists('search_requests');
        Schema::dropIfExists('api_keys');
    }
};
