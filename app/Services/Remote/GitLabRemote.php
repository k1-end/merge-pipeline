<?php

namespace App\Services\Remote;

use App\Models\Project;
use DateTimeInterface;

class GitLabRemote extends GitRemote
{
    public function projects(): iterable
    {
        foreach ($this->pages('projects', ['membership' => 'true']) as $item) {
            yield ['external_id' => (string) $item['id'], 'name' => $item['name'], 'full_name' => $item['path_with_namespace'], 'web_url' => $this->safeLink($item['web_url']), 'clone_url' => $item['http_url_to_repo'] ?? null, 'default_branch' => $item['default_branch'] ?? 'main'];
        }
    }

    public function mergeRequests(Project $project, ?DateTimeInterface $since): iterable
    {
        $fields = ['state' => $since ? 'all' : 'opened', 'order_by' => 'updated_at', 'sort' => 'desc'];
        if ($since) {
            $fields['updated_after'] = $since->format('Y-m-d\TH:i:s.uP');
        }
        foreach ($this->pages($this->path($project), $fields) as $item) {
            yield $this->normalize($item);
        }
    }

    public function mergeRequest(Project $project, string $iid): array
    {
        return $this->normalize($this->request('GET', $this->path($project, $iid)));
    }

    public function changes(Project $project, string $iid): array
    {
        return $this->normalizeChanges($this->request('GET', $this->path($project, $iid).'/changes'));
    }

    public function snapshot(Project $project, string $iid): array
    {
        $data = $this->rawDiff($project, $iid);
        $refs = $data['diff_refs'] ?? [];
        $revision = ['base_sha' => $refs['base_sha'] ?? '', 'start_sha' => $refs['start_sha'] ?? '', 'head_sha' => $refs['head_sha'] ?? ''];
        if (in_array('', $revision, true)) {
            throw new RemoteFailure('GitLab review revision is unavailable.', true);
        }

        return ['revision' => $revision, 'changes' => $this->normalizeChanges($data)];
    }

    public function size(Project $project, string $iid): array
    {
        $adds = $deletes = 0;
        foreach ($this->normalizeChanges($this->rawDiff($project, $iid)) as $item) {
            $inHunk = false;
            foreach (explode("\n", $item['diff']) as $line) {
                $inHunk = str_starts_with($line, '@@ ') || ($inHunk && isset($line[0]) && str_contains(' +-\\', $line[0]));
                $adds += (int) ($inHunk && str_starts_with($line, '+'));
                $deletes += (int) ($inHunk && str_starts_with($line, '-'));
            }
        }

        return [$adds, $deletes];
    }

    public function discussions(Project $project, string $iid): iterable
    {
        foreach ($this->pages($this->path($project, $iid).'/discussions') as $thread) {
            foreach ($thread['notes'] ?? [] as $item) {
                if ($item['system'] ?? false) {
                    continue;
                }
                $position = $item['position'] ?? [];
                yield [
                    'provider_kind' => 'gitlab_note', 'external_id' => (string) $item['id'], 'thread_id' => $thread['id'] ?? '',
                    'author_username' => $item['author']['username'] ?? $item['author']['name'] ?? 'unknown', 'author_external_id' => (string) ($item['author']['id'] ?? ''),
                    'body' => $item['body'] ?? '', 'web_url' => $this->safeLink($item['url'] ?? ''), 'created_at' => $item['created_at'] ?? null,
                    'updated_at' => $item['updated_at'] ?? null, 'file_path' => $position['new_path'] ?? $position['old_path'] ?? '',
                    'line' => $position['new_line'] ?? $position['old_line'] ?? null, 'side' => isset($position['new_line']) ? 'new' : (isset($position['old_line']) ? 'old' : ''),
                    'commit_sha' => $position['head_sha'] ?? '', 'is_resolvable' => (bool) ($item['resolvable'] ?? false), 'is_resolved' => (bool) ($item['resolved'] ?? false),
                ];
            }
        }
    }

    public function webhook(array $payload, string $event): array
    {
        $attributes = $payload['object_attributes'] ?? [];
        $discussion = $event === 'Note Hook';

        return ['project' => (string) ($payload['project']['id'] ?? ''), 'iid' => (string) ($discussion ? ($payload['merge_request']['iid'] ?? '') : ($attributes['iid'] ?? '')), 'action' => $attributes['action'] ?? $payload['event_type'] ?? '', 'discussion' => $discussion];
    }

    public function postComment(Project $project, string $iid, array $position, array $revision, string $body): string
    {
        $anchor = array_intersect_key($position, array_flip(['old_path', 'new_path', 'old_line', 'new_line']));
        $anchor = array_filter($anchor, fn ($value) => $value !== null);
        $data = $this->request('POST', $this->path($project, $iid).'/discussions', ['body' => $body, 'position' => [...$anchor, ...$revision, 'position_type' => 'text']]);

        return (string) ($data['notes'][0]['id'] ?? throw new RemoteFailure('GitLab did not return a note ID.', true));
    }

    public function updateState(Project $project, string $iid, string $action): void
    {
        $path = $this->path($project, $iid);
        if ($action === 'merge') {
            $this->request('PUT', $path.'/merge');
        } else {
            $this->request('PUT', $path, ['state_event' => $action]);
        }
    }

    public function replaceSizeLabel(Project $project, string $iid, string $label): void
    {
        $path = $this->path($project, $iid);
        $names = array_map(fn ($name) => is_array($name) ? ($name['title'] ?? '') : $name, $this->request('GET', $path)['labels'] ?? []);
        $remove = array_filter($names, fn (string $name) => str_starts_with($name, 'size/') && $name !== $label);
        if ($remove || ! in_array($label, $names, true)) {
            $this->request('PUT', $path, array_filter(['add_labels' => $label, 'remove_labels' => implode(',', $remove)]));
        }
    }

    private function normalize(array $item): array
    {
        return $this->mergeRequestData($item, (string) $item['iid'], $item['description'] ?? '', ! empty($item['merged_at']) ? 'merged' : $item['state'], $item['author'] ?? [], 'username', $item['source_branch'], $item['sha'] ?? '', $item['target_branch'], $item['web_url']);
    }

    private function rawDiff(Project $project, string $iid): array
    {
        $data = $this->request('GET', $this->path($project, $iid).'/changes', ['access_raw_diffs' => 'true']);
        if (($data['overflow'] ?? false) || ! isset($data['changes']) || ! array_is_list($data['changes'])) {
            throw new RemoteFailure('GitLab returned an incomplete merge request diff.');
        }

        return $data;
    }

    private function normalizeChanges(array $data): array
    {
        return array_map(fn (array $item) => ['file_path' => $item['new_path'], 'old_path' => ($item['old_path'] ?? '') ?: $item['new_path'], 'change_type' => match (true) {
            (bool) ($item['deleted_file'] ?? false) => 'deleted', (bool) ($item['renamed_file'] ?? false) => 'renamed', (bool) ($item['new_file'] ?? false) => 'added', default => 'modified',
        }, 'diff' => $item['diff'] ?? ''], $data['changes'] ?? []);
    }

    private function path(Project $project, ?string $iid = null): string
    {
        return 'projects/'.rawurlencode($project->external_id).'/merge_requests'.($iid === null ? '' : '/'.rawurlencode($iid));
    }
}
