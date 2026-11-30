<?php

namespace App\Services;

use App\Models\Project;
use App\Services\Remote\GitRemote;
use App\Services\Remote\RemoteFailure;
use DomainException;
use Illuminate\Support\Facades\File;
use Illuminate\Support\Str;
use Symfony\Component\Process\Exception\ExceptionInterface;
use Symfony\Component\Process\Process;

class RepositoryCache
{
    public function exists(Project $project): bool
    {
        try {
            $repo = $this->path($project);

            return is_dir($repo)
                && $this->git(['--git-dir='.$repo, 'rev-parse', '--is-bare-repository']) === 'true'
                && $this->git(['--git-dir='.$repo, 'remote', 'get-url', 'origin']) === $this->url($project);
        } catch (DomainException) {
            return false;
        }
    }

    public function clone(Project $project): void
    {
        $this->locked($project, function () use ($project) {
            if ($this->exists($project)) {
                return;
            }
            $repo = $this->path($project);
            $tmp = $repo.'.tmp-'.Str::uuid();
            try {
                $url = $this->url($project);
                $this->git(['clone', '--bare', '--', $url, $tmp], $this->auth($project, $url));
                if (is_dir($repo) && ! File::deleteDirectory($repo)) {
                    throw new DomainException('Could not replace the old repository cache.');
                }
                if (! rename($tmp, $repo)) {
                    throw new DomainException('Could not install the repository cache.');
                }
            } finally {
                if (is_dir($tmp)) {
                    File::deleteDirectory($tmp);
                }
            }
        });
    }

    /** Pass a trusted scratch directory, the immutable checkout, and the computed merge base. */
    public function withWorkspace(Project $project, array $revision, callable $use): mixed
    {
        $base = $revision['start_sha'] ?? $revision['base_sha'];
        $head = $revision['head_sha'];
        foreach ([$base, $head, $revision['base_sha']] as $sha) {
            if (! preg_match('/\A(?:[a-f0-9]{40}|[a-f0-9]{64})\z/', $sha)) {
                throw new DomainException('Review snapshot requires full commit SHAs.');
            }
        }
        $dir = sys_get_temp_dir().'/merge-pipeline-'.Str::uuid();
        $checkout = $dir.'/checkout';
        $scratch = $dir.'/agent';
        $prefix = 'refs/merge-pipeline/'.Str::uuid();
        $git = ['--git-dir='.$this->path($project)];
        File::ensureDirectoryExists($scratch, 0700);
        $pins = [];
        try {
            $mergeBase = $this->locked($project, function () use ($project, $revision, $git, $base, $head, $prefix, $checkout, &$pins) {
                if (! $this->exists($project)) {
                    throw new DomainException('Clone the project cache before running an OpenCode review.');
                }
                foreach (['base' => $base, 'head' => $head] as $name => $sha) {
                    $ref = $prefix.'/'.$name;
                    $pins[] = $ref;
                    try {
                        $this->git([...$git, 'cat-file', '-e', $sha.'^{commit}']);
                    } catch (DomainException) {
                        $this->git([...$git, 'fetch', '--no-tags', 'origin', '+'.$sha.':'.$ref], $this->auth($project, $this->url($project)));
                    }
                    $this->git([...$git, 'update-ref', $ref, $sha]);
                }
                $mergeBase = $this->git([...$git, 'merge-base', $base, $head]);
                if (isset($revision['start_sha']) && $mergeBase !== $revision['base_sha']) {
                    throw new DomainException('Git merge base differs from the recorded GitLab revision.');
                }
                $this->git([...$git, 'worktree', 'add', '--detach', $checkout, $head]);

                return $mergeBase;
            });

            return $use($scratch, $checkout, $mergeBase);
        } finally {
            try {
                $this->locked($project, function () use ($git, $checkout, $pins) {
                    if (is_dir($checkout)) {
                        $this->git([...$git, 'worktree', 'remove', '--force', $checkout]);
                    }
                    foreach ($pins as $ref) {
                        $this->git([...$git, 'update-ref', '-d', $ref]);
                    }
                });
            } catch (DomainException $exception) {
                report($exception);
            } finally {
                File::deleteDirectory($dir);
            }
        }
    }

    public function diff(string $checkout, string $base, string $head): string
    {
        return $this->git(['-C', $checkout, 'diff', '--no-ext-diff', '--no-textconv', '--find-renames', '--unified=3', $base.'...'.$head, '--'], trimOutput: false);
    }

    private function path(Project $project): string
    {
        return rtrim(config('pipeline.repository_cache'), '/').'/project-'.$project->id.'.git';
    }

    private function url(Project $project): string
    {
        try {
            $url = GitRemote::httpUrl($project->clone_url ?? '');
            $api = parse_url($project->source->base_url);
            $clone = parse_url($url);
            $host = strtolower($api['host'] ?? '');
            $same = strcasecmp($clone['host'], $host) === 0 && ($clone['port'] ?? null) === ($api['port'] ?? null) && $clone['scheme'] === ($api['scheme'] ?? '');
            $github = $project->source->source_type === 'github' && $host === 'api.github.com' && strtolower($clone['host']) === 'github.com' && $clone['scheme'] === 'https' && ! isset($clone['port']);
            if (! $same && ! $github) {
                throw new DomainException('Clone URL must match the configured Git host.');
            }

            return $url;
        } catch (RemoteFailure) {
            throw new DomainException('Project requires a valid, credential-free HTTP(S) clone URL.');
        }
    }

    private function locked(Project $project, callable $callback): mixed
    {
        File::ensureDirectoryExists(config('pipeline.repository_cache'), 0700);
        $lock = fopen($this->path($project).'.lock', 'c');
        if ($lock === false) {
            throw new DomainException('Could not open the repository cache lock.');
        }
        try {
            if (! flock($lock, LOCK_EX)) {
                throw new DomainException('Could not lock repository cache.');
            }

            return $callback();
        } finally {
            fclose($lock);
        }
    }

    private function auth(Project $project, string $url): array
    {
        $token = $project->source->access_token;
        if (! $token) {
            throw new DomainException('Git source has no access token.');
        }
        $username = $project->source->source_type === 'github' ? 'x-access-token' : 'oauth2';

        return ['GIT_CONFIG_COUNT' => '1', 'GIT_CONFIG_KEY_0' => 'http.'.$url.'.extraHeader', 'GIT_CONFIG_VALUE_0' => 'Authorization: Basic '.base64_encode($username.':'.$token)];
    }

    private function git(array $arguments, array $env = [], bool $trimOutput = true): string
    {
        $process = new Process(['git', '-c', 'core.hooksPath=/dev/null', '-c', 'credential.helper=', '-c', 'http.followRedirects=false', '-c', 'protocol.allow=never', '-c', 'protocol.http.allow=always', '-c', 'protocol.https.allow=always', ...$arguments], env: $env + ['GIT_TERMINAL_PROMPT' => '0', 'GIT_CONFIG_COUNT' => '0', 'GIT_CONFIG_GLOBAL' => '/dev/null', 'GIT_CONFIG_NOSYSTEM' => '1'], timeout: config('pipeline.git_timeout'));
        try {
            $output = $process->mustRun()->getOutput();

            return $trimOutput ? trim($output) : $output;
        } catch (ExceptionInterface) {
            throw new DomainException('Git repository cache operation failed.');
        }
    }
}
