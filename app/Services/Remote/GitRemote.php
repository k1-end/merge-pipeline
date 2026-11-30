<?php

namespace App\Services\Remote;

use App\Models\GitSource;
use App\Models\Project;
use Carbon\CarbonImmutable;
use DateTimeInterface;
use Generator;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Support\Facades\Http;

abstract class GitRemote
{
    public function __construct(protected readonly GitSource $source) {}

    public static function for(GitSource $source): self
    {
        return match ($source->source_type) {
            'github' => new GitHubRemote($source),
            'gitlab' => new GitLabRemote($source),
            default => throw new RemoteFailure('Unsupported Git host.'),
        };
    }

    public function testConnection(): void
    {
        $this->request('GET', 'user');
    }

    abstract public function projects(): iterable;

    abstract public function mergeRequests(Project $project, ?DateTimeInterface $since): iterable;

    abstract public function mergeRequest(Project $project, string $iid): array;

    abstract public function changes(Project $project, string $iid): array;

    abstract public function snapshot(Project $project, string $iid): array;

    abstract public function size(Project $project, string $iid): array;

    abstract public function discussions(Project $project, string $iid): iterable;

    abstract public function webhook(array $payload, string $event): array;

    abstract public function postComment(Project $project, string $iid, array $position, array $revision, string $body): string;

    abstract public function updateState(Project $project, string $iid, string $action): void;

    abstract public function replaceSizeLabel(Project $project, string $iid, string $label): void;

    public function findComment(Project $project, string $iid, string $marker): ?string
    {
        foreach ($this->discussions($project, $iid) as $comment) {
            if ($comment['provider_kind'] !== 'github_review' && str_contains($comment['body'], $marker)) {
                return $comment['external_id'];
            }
        }

        return null;
    }

    protected function request(string $method, string $path, array $fields = []): array
    {
        if (! $this->source->access_token) {
            throw new RemoteFailure('Git source has no access token.');
        }
        $base = self::httpUrl($this->source->base_url);
        try {
            $response = Http::baseUrl($base)->acceptJson()->withToken($this->source->access_token)
                ->withoutRedirecting()->connectTimeout(5)->timeout(15)
                ->send($method, $path, $method === 'GET' ? ['query' => $fields] : ($fields ? ['json' => $fields] : []));
        } catch (ConnectionException) {
            throw new RemoteFailure('Git host connection failed.', true);
        }
        if (! $response->successful()) {
            $status = $response->status();
            throw new RemoteFailure("Git host returned HTTP {$status}.", $status === 408 || $status === 429 || $status >= 500);
        }
        if ($response->noContent()) {
            return [];
        }
        $data = $response->json();
        if (! is_array($data)) {
            throw new RemoteFailure('Git host returned invalid JSON.');
        }

        return $data;
    }

    public static function httpUrl(string $url): string
    {
        $parts = parse_url($url);
        if (filter_var($url, FILTER_VALIDATE_URL) === false || ! in_array($parts['scheme'] ?? '', ['http', 'https'], true)
            || empty($parts['host']) || isset($parts['user']) || isset($parts['pass']) || isset($parts['fragment']) || isset($parts['query'])) {
            throw new RemoteFailure('Use an HTTP(S) URL without embedded credentials, query, or fragment.');
        }

        return rtrim($url, '/');
    }

    protected function pages(string $path, array $fields = []): Generator
    {
        for ($page = 1; $page <= 1000; $page++) {
            $batch = $this->request('GET', $path, [...$fields, 'per_page' => 100, 'page' => $page]);
            if (! array_is_list($batch)) {
                throw new RemoteFailure('Git host returned an invalid paginated response.');
            }
            yield from $batch;
            if (count($batch) < 100) {
                return;
            }
        }
        throw new RemoteFailure('Git host pagination safety limit reached.');
    }

    protected function mergeRequestData(array $item, string $iid, string $description, string $state, array $author, string $usernameKey, string $sourceBranch, string $sha, string $targetBranch, string $url): array
    {
        return [
            'external_id' => (string) $item['id'], 'external_iid' => $iid, 'title' => $item['title'],
            'description' => $description, 'state' => (($item['draft'] ?? false) && $state === 'opened') ? 'draft' : $state,
            'author_username' => $author[$usernameKey] ?? 'unknown', 'author_external_id' => (string) ($author['id'] ?? ''),
            'source_branch' => $sourceBranch, 'source_sha' => $sha, 'target_branch' => $targetBranch,
            'web_url' => $this->safeLink($url), 'opened_at' => CarbonImmutable::parse($item['created_at'])->utc(),
            'external_updated_at' => CarbonImmutable::parse($item['updated_at'])->utc(),
            'merged_at' => empty($item['merged_at']) ? null : CarbonImmutable::parse($item['merged_at'])->utc(),
            'closed_at' => empty($item['closed_at']) ? null : CarbonImmutable::parse($item['closed_at'])->utc(),
        ];
    }

    protected function safeLink(string $url): string
    {
        return preg_match('~\Ahttps?://~i', $url) ? $url : '';
    }
}
