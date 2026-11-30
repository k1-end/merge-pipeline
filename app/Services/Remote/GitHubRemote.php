<?php

namespace App\Services\Remote;

use App\Models\Project;
use Carbon\CarbonImmutable;
use DateTimeInterface;

class GitHubRemote extends GitRemote
{
    public function projects(): iterable
    {
        foreach ($this->pages('user/repos', ['sort' => 'updated']) as $item) {
            yield ['external_id' => (string) $item['id'], 'name' => $item['name'], 'full_name' => $item['full_name'], 'web_url' => $this->safeLink($item['html_url']), 'clone_url' => $item['clone_url'] ?? null, 'default_branch' => $item['default_branch'] ?? 'main'];
        }
    }

    public function mergeRequests(Project $project, ?DateTimeInterface $since): iterable
    {
        foreach ($this->pages($this->repo($project).'/pulls', ['state' => $since ? 'all' : 'open', 'sort' => 'updated', 'direction' => 'desc']) as $item) {
            if ($since && CarbonImmutable::parse($item['updated_at'])->lt($since)) {
                return;
            }
            yield $this->normalize($item);
        }
    }

    public function mergeRequest(Project $project, string $iid): array
    {
        return $this->normalize($this->request('GET', $this->pull($project, $iid)));
    }

    public function changes(Project $project, string $iid): array
    {
        $changes = [];
        foreach ($this->pages($this->pull($project, $iid).'/files') as $item) {
            $changes[] = ['file_path' => $item['filename'], 'old_path' => $item['previous_filename'] ?? $item['filename'], 'change_type' => match ($item['status'] ?? '') {
                'added' => 'added', 'removed' => 'deleted', 'renamed' => 'renamed', default => 'modified',
            }, 'diff' => $item['patch'] ?? ''];
        }

        return $changes;
    }

    public function snapshot(Project $project, string $iid): array
    {
        $path = $this->pull($project, $iid);
        $refs = fn (array $item) => ['head_sha' => $item['head']['sha'] ?? '', 'base_sha' => $item['base']['sha'] ?? ''];
        $before = $this->request('GET', $path);
        $revision = $refs($before);
        $changes = $this->changes($project, $iid);
        $after = $this->request('GET', $path);
        if (! $revision['head_sha'] || ! $revision['base_sha'] || $revision !== $refs($after)
            || (isset($before['changed_files']) && count($changes) !== (int) $before['changed_files'])) {
            throw new RemoteFailure('GitHub returned an incomplete or changing review diff.', true);
        }

        return ['revision' => $revision, 'changes' => $changes];
    }

    public function size(Project $project, string $iid): array
    {
        $pr = $this->request('GET', $this->pull($project, $iid));
        if (isset($pr['additions'], $pr['deletions'])) {
            return [(int) $pr['additions'], (int) $pr['deletions']];
        }
        $adds = $deletes = $count = 0;
        foreach ($this->pages($this->pull($project, $iid).'/files') as $file) {
            $adds += (int) ($file['additions'] ?? 0);
            $deletes += (int) ($file['deletions'] ?? 0);
            $count++;
        }
        if (isset($pr['changed_files']) && $count !== (int) $pr['changed_files']) {
            throw new RemoteFailure('GitHub returned an incomplete change list.');
        }

        return [$adds, $deletes];
    }

    public function discussions(Project $project, string $iid): iterable
    {
        $paths = ['github_issue_comment' => $this->issue($project, $iid).'/comments', 'github_review_comment' => $this->pull($project, $iid).'/comments', 'github_review' => $this->pull($project, $iid).'/reviews'];
        foreach ($paths as $kind => $path) {
            foreach ($this->pages($path) as $item) {
                yield [
                    'provider_kind' => $kind, 'external_id' => (string) $item['id'], 'author_username' => $item['user']['login'] ?? 'unknown',
                    'author_external_id' => (string) ($item['user']['id'] ?? ''), 'body' => $item['body'] ?? '',
                    'web_url' => $this->safeLink($item['html_url'] ?? ''), 'created_at' => $item['created_at'] ?? $item['submitted_at'] ?? null,
                    'updated_at' => $item['updated_at'] ?? $item['submitted_at'] ?? null, 'state' => strtolower($item['state'] ?? ''),
                    'file_path' => $item['path'] ?? '', 'line' => $item['line'] ?? $item['original_line'] ?? null,
                    'start_line' => $item['start_line'] ?? $item['original_start_line'] ?? null, 'side' => strtolower($item['side'] ?? $item['original_side'] ?? ''),
                    'thread_id' => $item['in_reply_to_id'] ?? null, 'review_id' => $item['pull_request_review_id'] ?? null, 'commit_sha' => $item['commit_id'] ?? '',
                ];
            }
        }
    }

    public function webhook(array $payload, string $event): array
    {
        $discussion = in_array($event, ['issue_comment', 'pull_request_review', 'pull_request_review_comment'], true);
        $pr = $event === 'issue_comment' ? (isset($payload['issue']['pull_request']) ? $payload['issue'] : []) : ($payload['pull_request'] ?? []);

        return ['project' => (string) ($payload['repository']['id'] ?? ''), 'iid' => (string) ($pr['number'] ?? ''), 'action' => $payload['action'] ?? '', 'discussion' => $discussion];
    }

    public function postComment(Project $project, string $iid, array $position, array $revision, string $body): string
    {
        $new = $position['side'] === 'new';
        $result = $this->request('POST', $this->pull($project, $iid).'/comments', ['body' => $body, 'path' => $position['new_path'], 'line' => $position[$new ? 'new_line' : 'old_line'], 'side' => $new ? 'RIGHT' : 'LEFT', 'commit_id' => $revision['head_sha']]);

        return (string) ($result['id'] ?? throw new RemoteFailure('GitHub did not return a comment ID.', true));
    }

    public function updateState(Project $project, string $iid, string $action): void
    {
        if ($action === 'merge') {
            $result = $this->request('PUT', $this->pull($project, $iid).'/merge');
            if (! ($result['merged'] ?? false)) {
                throw new RemoteFailure('GitHub did not merge the pull request.');
            }
        } else {
            $this->request('PATCH', $this->pull($project, $iid), ['state' => $action === 'close' ? 'closed' : 'open']);
        }
    }

    public function replaceSizeLabel(Project $project, string $iid, string $label): void
    {
        $path = $this->issue($project, $iid).'/labels';
        $names = array_column(iterator_to_array($this->pages($path), false), 'name');
        if (! in_array($label, $names, true)) {
            try {
                $this->request('GET', $this->repo($project).'/labels/'.rawurlencode($label));
            } catch (RemoteFailure $exception) {
                if ($exception->getMessage() !== 'Git host returned HTTP 404.') {
                    throw $exception;
                }
                try {
                    $this->request('POST', $this->repo($project).'/labels', ['name' => $label, 'color' => '428BCA', 'description' => 'Merge request size']);
                } catch (RemoteFailure $createError) {
                    // Another worker may have created the label between GET and POST.
                    if ($createError->getMessage() !== 'Git host returned HTTP 422.') {
                        throw $createError;
                    }
                    $this->request('GET', $this->repo($project).'/labels/'.rawurlencode($label));
                }
            }
            $this->request('POST', $path, ['labels' => [$label]]);
        }
        foreach ($names as $old) {
            if (str_starts_with($old, 'size/') && $old !== $label) {
                $this->request('DELETE', $path.'/'.rawurlencode($old));
            }
        }
    }

    private function normalize(array $item): array
    {
        return $this->mergeRequestData($item, (string) $item['number'], $item['body'] ?? '', ! empty($item['merged_at']) ? 'merged' : (($item['state'] ?? '') === 'closed' || ! empty($item['closed_at']) ? 'closed' : 'opened'), $item['user'] ?? [], 'login', $item['head']['ref'], $item['head']['sha'] ?? '', $item['base']['ref'], $item['html_url']);
    }

    private function repo(Project $project): string
    {
        $parts = explode('/', $project->full_name);
        if (count($parts) !== 2 || array_filter($parts, fn ($part) => ! preg_match('/\A[A-Za-z0-9_.-]+\z/', $part) || in_array($part, ['.', '..'], true))) {
            throw new RemoteFailure('GitHub repository must use the owner/repository format.');
        }

        return 'repos/'.implode('/', $parts);
    }

    private function pull(Project $project, string $iid): string
    {
        return $this->repo($project).'/pulls/'.rawurlencode($iid);
    }

    private function issue(Project $project, string $iid): string
    {
        return $this->repo($project).'/issues/'.rawurlencode($iid);
    }
}
