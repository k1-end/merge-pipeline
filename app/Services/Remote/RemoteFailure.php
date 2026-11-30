<?php

namespace App\Services\Remote;

use RuntimeException;

class RemoteFailure extends RuntimeException
{
    public function __construct(string $message, public readonly bool $retryable = false)
    {
        parent::__construct($message);
    }
}
