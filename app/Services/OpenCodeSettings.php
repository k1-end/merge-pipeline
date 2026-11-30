<?php

namespace App\Services;

use App\Models\AiProvider;
use DomainException;
use JsonException;
use stdClass;

class OpenCodeSettings
{
    public const PACKAGES = [
        'responses' => '@opencode/ai/providers/openai-compatible/responses',
        'chat' => '@opencode/ai/providers/openai-compatible',
    ];

    public const EFFORTS = ['none', 'minimal', 'low', 'medium', 'high', 'xhigh'];

    public const CONNECTION_TEST_AGENT = 'merge-pipeline-connection-test';

    public const MODEL_PATTERN = '~\A[\w.-]+/[\w./:-]+(?:\#[\w.-]+)?\z~';

    public static function allowedEndpoints(): array
    {
        return array_values(array_unique(array_filter(array_map(static fn ($url) => rtrim(trim($url), '/'), config('pipeline.opencode.allowed_endpoints')))));
    }

    public static function isAllowedEndpoint(?string $url): bool
    {
        if ($url === null || ! filter_var($url, FILTER_VALIDATE_URL) || ! self::isLiteral($url)) {
            return false;
        }
        $parts = parse_url($url);

        return ($parts['scheme'] ?? null) === 'https' && isset($parts['host'])
            && ! array_intersect(['user', 'pass', 'query', 'fragment'], array_keys($parts))
            && in_array($url, self::allowedEndpoints(), true);
    }

    public static function isLiteral(string $value): bool
    {
        return ! preg_match('/[[:cntrl:]]|\{(?:env|file):/i', $value);
    }

    public static function isManagedModel(string $selector): bool
    {
        return preg_match(self::MODEL_PATTERN, $selector) && ! str_contains($selector, '#')
            && ! array_intersect(explode('/', strtolower($selector), 2), ['__proto__', 'constructor', 'prototype']);
    }

    public static function parseHeaders(string $json): array
    {
        try {
            $headers = json_decode($json, false, 5, JSON_THROW_ON_ERROR);
        } catch (JsonException) {
            throw new DomainException('Enter gateway headers as a JSON object of strings.');
        }
        if (! $headers instanceof stdClass || count((array) $headers) > 10) {
            throw new DomainException('Enter up to ten gateway headers as a JSON object.');
        }
        $result = [];
        foreach ((array) $headers as $name => $value) {
            $name = strtolower((string) $name);
            if (! preg_match('/\Ax-[a-z0-9-]{1,62}\z/', $name) || preg_match('/\Ax-(?:forwarded|original|rewrite|http-method)(?:-|\z)/', $name)
                || isset($result[$name]) || ! is_string($value) || $value === '' || strlen($value) > 4096 || ! self::isLiteral($value)) {
                throw new DomainException('Gateway headers must be unique X- headers with literal, single-line string values.');
            }
            $result[$name] = $value;
        }

        return $result;
    }

    private function providerConfig(AiProvider $provider): array
    {
        // Validate again in the worker: the operator can revoke an endpoint after a provider is saved.
        if (! self::isAllowedEndpoint($provider->api_base_url) || ! isset(self::PACKAGES[$provider->opencode_transport])
            || ! self::isManagedModel($provider->model_name)) {
            throw new DomainException('The saved OpenCode model or endpoint is no longer permitted.');
        }
        [$id, $model] = explode('/', $provider->model_name, 2);
        $key = $provider->api_key;
        if (! is_string($key) || $key === '' || ! self::isLiteral($key)) {
            throw new DomainException('Enter an API key for the panel-managed OpenCode provider.');
        }
        $headers = self::parseHeaders(json_encode((object) $provider->opencode_headers, JSON_THROW_ON_ERROR));
        $modelSettings = [];
        if (in_array($provider->opencode_reasoning_effort, self::EFFORTS, true)) {
            $modelSettings['settings'] = ['reasoningEffort' => $provider->opencode_reasoning_effort];
        }

        return [$id => [
            'package' => self::PACKAGES[$provider->opencode_transport],
            'settings' => ['baseURL' => $provider->api_base_url, 'apiKey' => $key],
            'headers' => (object) $headers,
            'models' => (object) [$model => (object) $modelSettings],
        ]];
    }

    public function write(AiProvider $provider, string $scratch, bool $connectionTest): string
    {
        $config = [];
        if ($provider->hasManagedOpenCode()) {
            $config['providers'] = (object) $this->providerConfig($provider);
        }
        if ($connectionTest) {
            $config['agents'] = [self::CONNECTION_TEST_AGENT => [
                'mode' => 'primary',
                'system' => 'This is a provider connectivity check. Reply with a short acknowledgement. Do not use tools.',
                'permissions' => [['action' => '*', 'resource' => '*', 'effect' => 'deny']],
            ]];
        }
        $path = $scratch.'/worker-opencode.json';
        $file = fopen($path, 'xb');
        if (! $file) {
            throw new DomainException('Could not prepare the OpenCode worker configuration.');
        }
        try {
            $json = json_encode($config, JSON_THROW_ON_ERROR);
            if (! chmod($path, 0600) || fwrite($file, $json) !== strlen($json)) {
                throw new DomainException('Could not write the private OpenCode worker configuration.');
            }
        } finally {
            fclose($file);
        }

        return $path;
    }
}
