<?php

declare(strict_types=1);

use App\Http\Controllers\Api\SearchController;
use App\Http\Controllers\Dashboard\ApiKeyController;
use App\Http\Controllers\Dashboard\AuthController;
use App\Http\Controllers\Dashboard\PlaygroundController;
use App\Http\Controllers\Dashboard\ProxyController;
use App\Http\Controllers\Dashboard\SearchHistoryController;
use App\Http\Controllers\Dashboard\StatsController;
use Illuminate\Support\Facades\Route;

// Public SERP API, authenticated with an API key.
Route::middleware(['api.key', 'throttle:api-key'])->group(function () {
    Route::get('/search', [SearchController::class, 'search']);
    Route::get('/searches/{id}', [SearchController::class, 'show']);
});

// Dashboard backend (Next.js), Sanctum bearer token.
Route::post('/auth/login', [AuthController::class, 'login'])->middleware('throttle:10,1');

Route::middleware('auth:sanctum')->prefix('dashboard')->group(function () {
    Route::post('/logout', [AuthController::class, 'logout']);
    Route::get('/me', [AuthController::class, 'me']);

    Route::get('/keys', [ApiKeyController::class, 'index']);
    Route::post('/keys', [ApiKeyController::class, 'store']);
    Route::delete('/keys/{id}', [ApiKeyController::class, 'revoke']);

    Route::get('/requests', [SearchHistoryController::class, 'index']);
    Route::get('/requests/{id}', [SearchHistoryController::class, 'show']);
    Route::get('/requests/{id}/raw', [SearchHistoryController::class, 'rawHtml']);

    Route::get('/stats', [StatsController::class, 'overview']);
    Route::get('/workers', [StatsController::class, 'workers']);

    Route::get('/proxy/sessions', [ProxyController::class, 'sessions']);
    Route::get('/proxy/health', [ProxyController::class, 'health']);
    Route::get('/proxy/stats', [ProxyController::class, 'stats']);

    Route::post('/playground', [PlaygroundController::class, 'search']);
});
