<?php

namespace Tests;

use App\Models\AiProvider;
use App\Models\GitSource;
use App\Services\AiReviewRunner;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\File;
use PHPUnit\Framework\Attributes\DataProvider;
use Symfony\Component\Process\Process;

class WorktreeReviewTest extends TestCase
{
    use RefreshDatabase;

    #[DataProvider('providerModes')]
    public function test_opencode_receives_one_pinned_diff_without_loading_the_reviewed_checkout(bool $managed): void
    {
        $temp = sys_get_temp_dir().'/pipeline-worktree-tests-'.bin2hex(random_bytes(8));
        File::ensureDirectoryExists($temp);
        try {
            $git = GitSource::create(['name' => 'GitHub', 'source_type' => 'github', 'base_url' => 'https://api.github.com', 'access_token' => 'fixture']);
            $project = $git->projects()->create(['external_id' => '71', 'name' => 'example', 'full_name' => 'team/example', 'web_url' => 'https://github.com/team/example', 'clone_url' => 'https://github.com/team/example.git']);
            $bare = $temp.'/project-'.$project->id.'.git';
            $this->runGit($temp, 'init', '--bare', $bare);
            $this->runGit($temp, 'init', '-b', 'main', 'source');
            $source = $temp.'/source';
            file_put_contents($source.'/example.php', "original\n");
            $this->runGit($source, 'add', '.');
            $this->runGit($source, 'commit', '-m', 'Base revision');
            $base = $this->runGit($source, 'rev-parse', 'HEAD');
            file_put_contents($source.'/example.php', "pinned content\n");
            file_put_contents($source.'/opencode.json', '{"untrusted":"must not be loaded"}');
            $this->runGit($source, 'add', '.');
            $this->runGit($source, 'commit', '-m', 'Reviewed revision');
            $head = $this->runGit($source, 'rev-parse', 'HEAD');
            file_put_contents($source.'/example.php', "later branch tip\n");
            $this->runGit($source, 'commit', '-am', 'Not reviewed');
            $this->runGit($source, 'push', $bare, 'main');
            $this->runGit($bare, 'remote', 'add', 'origin', 'https://github.com/team/example.git');
            $script = $temp.'/fake-opencode.php';
            file_put_contents($script, '#!/usr/bin/env php'."\n".<<<'PHP'
                <?php
                foreach ($argv as $arg) {
                    if (str_starts_with($arg, '--file=')) {
                        $diff = file_get_contents(substr($arg, 7));
                    }
                }
                if (file_exists('opencode.json') || ! str_contains(getcwd(), '/agent') || getenv('DB_PASSWORD') !== false
                    || ! str_contains($diff ?? '', '+pinned content') || str_contains($diff ?? '', 'later branch tip')) {
                    exit(8);
                }
                $safeConfig = getenv('OPENCODE_CONFIG');
                if ($safeConfig !== false) {
                    $provider = json_decode(file_get_contents($safeConfig), true)['providers']['local'];
                    if ($provider['settings']['apiKey'] !== 'example-secret' || dirname($safeConfig) !== getcwd()
                        || ! str_starts_with(getenv('XDG_CONFIG_HOME'), getcwd().'/')) {
                        exit(9);
                    }
                    echo json_encode(['type' => 'reasoning', 'text' => 'example-secret'])."\n";
                }
                echo json_encode(['type' => 'reasoning', 'text' => 'not review output'])."\n";
                echo json_encode(['type' => 'text', 'part' => ['type' => 'text', 'text' => '{"summary":"Pinned","findings":[]}']])."\n";
                echo json_encode(['type' => 'step_finish', 'part' => ['tokens' => ['input' => 9, 'output' => 3]]])."\n";
                PHP);
            chmod($script, 0700);
            config(['pipeline.repository_cache' => $temp, 'pipeline.opencode.binary' => $script]);
            $provider = new AiProvider(['name' => 'Fixture', 'provider_type' => 'opencode', 'model_name' => 'local/fake']);
            if ($managed) {
                config(['pipeline.opencode.allowed_endpoints' => ['https://example.test/v1']]);
                $provider->fill(['opencode_transport' => 'chat', 'api_base_url' => 'https://example.test/v1', 'api_key' => 'example-secret']);
            }
            $mr = $project->mergeRequests()->make(['title' => 'Fixture', 'source_branch' => 'main', 'target_branch' => 'main']);
            $log = '';
            $result = app(AiReviewRunner::class)->run($provider, $mr, ['revision' => ['base_sha' => $base, 'head_sha' => $head], 'changes' => []], function (string $stream, string $data) use (&$log) {
                $log .= $data;
            }, fn () => false);
            $this->assertSame('{"summary":"Pinned","findings":[]}', $result['content']);
            $this->assertSame($base, $result['merge_base_sha']);
            $this->assertSame(9, $result['input']);
            if ($managed) {
                $this->assertSame('', $log);
            } else {
                $this->assertStringContainsString('not review output', $log);
            }
            $this->assertStringNotContainsString('checkout', $this->runGit($bare, 'worktree', 'list', '--porcelain'));
            $this->assertSame('', $this->runGit($bare, 'for-each-ref', 'refs/merge-pipeline'));
        } finally {
            File::deleteDirectory($temp);
        }
    }

    public static function providerModes(): array
    {
        return ['worker configuration' => [false], 'panel configuration' => [true]];
    }

    private function runGit(string $dir, string ...$arguments): string
    {
        return trim((new Process(['git', '-c', 'user.name=Laravel test', '-c', 'user.email=test@example.test', ...$arguments], $dir))->mustRun()->getOutput());
    }
}
