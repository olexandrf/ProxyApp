<?php

declare(strict_types=1);

namespace Tests;

use Illuminate\Foundation\Application;
use Illuminate\Foundation\Testing\TestCase as BaseTestCase;
use RuntimeException;

abstract class TestCase extends BaseTestCase
{
    /** Runs before RefreshDatabase, which drops every table of the configured database. */
    public function createApplication(): Application
    {
        $app = parent::createApplication();

        $connection = $app['config']->get('database.default');
        $database = $app['config']->get("database.connections.{$connection}.database");
        if ($connection !== 'sqlite' || $database !== ':memory:') {
            throw new RuntimeException(
                "Tests must use in-memory SQLite, but the app is configured for {$connection} ({$database}). "
                .'Check phpunit.xml, and run `php artisan config:clear` if the config is cached.',
            );
        }

        return $app;
    }
}
