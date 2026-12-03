<?php

namespace Tests;

abstract class TestCase extends \Illuminate\Foundation\Testing\TestCase
{
    protected function setUp(): void
    {
        parent::setUp();
        $this->withoutVite();
    }

    public function createApplication()
    {
        $app = parent::createApplication();
        $connection = $app['db']->connection();
        $driver = $connection->getDriverName();
        $database = $connection->getDatabaseName();
        if (($driver !== 'sqlite' || $database !== ':memory:') && ($driver !== 'mysql' || ! preg_match('/_(test|testing)\z/', (string) $database))) {
            throw new \RuntimeException('Use in-memory SQLite or a dedicated MySQL database ending in _test or _testing.');
        }

        return $app;
    }
}
