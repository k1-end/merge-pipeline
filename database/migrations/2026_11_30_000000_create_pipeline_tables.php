<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public function up(): void
    {
        Schema::create('users', function (Blueprint $t): void {
            $t->id();
            $t->string('name');
            $t->string('email')->unique();
            $t->string('password');
            $t->boolean('is_staff')->default(false);
            $t->rememberToken();
            $t->timestamps();
        });
        Schema::create('git_sources', function (Blueprint $t): void {
            $t->id();
            $t->string('name')->unique();
            $t->string('source_type', 20);
            $t->string('base_url', 500);
            $t->text('webhook_secret')->nullable();
            $t->text('access_token')->nullable();
            $t->boolean('is_active')->default(true);
            $t->boolean('sync_enabled')->default(true);
            $t->timestamps();
        });
        Schema::create('ai_providers', function (Blueprint $t): void {
            $t->id();
            $t->string('name')->unique();
            $t->string('provider_type', 20);
            $t->string('model_name');
            $t->string('api_base_url', 500)->nullable();
            $t->text('api_key')->nullable();
            $t->unsignedInteger('max_tokens_per_request')->default(8000);
            $t->decimal('temperature', 4, 2)->default(0.1);
            $t->decimal('input_cost_per_million', 10, 4)->default(0);
            $t->decimal('output_cost_per_million', 10, 4)->default(0);
            $t->boolean('is_active')->default(true);
            $t->boolean('is_default')->default(false);
            $t->text('system_prompt')->nullable();
            $t->text('review_prompt_template')->nullable();
            $t->timestamps();
        });
        Schema::create('projects', function (Blueprint $t): void {
            $t->id();
            $t->foreignId('source_id')->constrained('git_sources')->cascadeOnDelete();
            $t->foreignId('ai_provider_id')->nullable()->constrained()->nullOnDelete();
            $t->string('external_id', 100);
            $t->unique(['source_id', 'external_id']);
            $t->string('name');
            $t->string('full_name', 500);
            $t->string('web_url', 750);
            $t->string('clone_url', 750)->nullable()->unique();
            $t->string('default_branch')->default('main');
            $t->boolean('is_active')->default(true);
            $t->boolean('auto_review_enabled')->default(false);
            $t->boolean('auto_post_comments_enabled')->default(false);
            $t->boolean('review_on_draft')->default(false);
            $t->string('cache_status', 20)->default('missing');
            $t->text('cache_error')->nullable();
            $t->timestamp('cache_updated_at')->nullable();
            $t->timestamp('last_synced_at', 6)->nullable()->index();
            $t->timestamps();
        });
        Schema::create('merge_requests', function (Blueprint $t): void {
            $t->id();
            $t->foreignId('project_id')->constrained()->cascadeOnDelete();
            $t->string('external_id', 100);
            $t->string('external_iid', 100);
            $t->unique(['project_id', 'external_iid']);
            $t->string('title', 500);
            $t->longText('description')->nullable();
            $t->string('state', 20);
            $t->index(['project_id', 'state']);
            $t->string('author_username')->index();
            $t->string('author_external_id', 100)->default('');
            $t->string('source_branch');
            $t->string('source_sha', 64)->default('');
            $t->string('target_branch');
            $t->string('web_url', 750);
            $t->timestamp('opened_at', 6);
            $t->timestamp('external_updated_at', 6)->index();
            $t->timestamp('merged_at', 6)->nullable();
            $t->timestamp('closed_at', 6)->nullable();
            $t->timestamp('last_synced_at', 6)->nullable();
            $t->timestamp('discussion_synced_at', 6)->nullable();
            $t->text('discussion_error')->nullable();
            $t->timestamps(6);
        });
        Schema::create('mr_changes', function (Blueprint $t): void {
            $t->id();
            $t->foreignId('merge_request_id')->constrained()->cascadeOnDelete();
            $t->string('file_path', 1000);
            $t->string('old_path', 1000);
            $t->string('change_type', 20);
            $t->longText('diff');
            $t->timestamps();
        });
        Schema::create('reviews', function (Blueprint $t): void {
            $t->id();
            $t->foreignId('merge_request_id')->constrained()->cascadeOnDelete();
            $t->foreignId('provider_id')->constrained('ai_providers')->restrictOnDelete();
            $t->string('status', 20)->default('pending')->index();
            $t->boolean('automatic')->default(false);
            $t->text('summary')->nullable();
            $t->json('diff_snapshot')->nullable();
            $t->json('raw_response')->nullable();
            $t->string('source_branch');
            $t->string('target_branch');
            $t->string('head_sha', 64)->default('');
            $t->string('base_sha', 64)->default('');
            $t->string('merge_base_sha', 64)->default('');
            $t->unsignedInteger('input_tokens')->default(0);
            $t->unsignedInteger('output_tokens')->default(0);
            $t->decimal('cost_usd', 12, 6)->default(0);
            $t->unsignedInteger('duration_ms')->default(0);
            $t->text('error_message')->nullable();
            $t->timestamp('completed_at')->nullable();
            $t->timestamps();
        });
        Schema::create('review_comments', function (Blueprint $t): void {
            $t->id();
            $t->foreignId('review_id')->constrained()->cascadeOnDelete();
            $t->string('file_path', 1000);
            $t->unsignedInteger('line_number')->nullable();
            $t->string('line_side', 3)->default('new');
            $t->string('comment_type', 20);
            $t->string('severity', 20);
            $t->text('content');
            $t->json('anchor')->nullable();
            $t->string('external_comment_id', 100)->nullable()->index();
            $t->string('publication_status', 20)->default('pending');
            $t->text('publication_error')->nullable();
            $t->timestamp('resolved_at')->nullable();
            $t->foreignId('resolved_by')->nullable()->constrained('users')->nullOnDelete();
            $t->timestamps();
        });
        Schema::create('review_execution_log_chunks', function (Blueprint $t): void {
            $t->id();
            $t->foreignId('review_id')->constrained()->cascadeOnDelete();
            $t->unsignedBigInteger('sequence');
            $t->unique(['review_id', 'sequence'], 'review_log_sequence_unique');
            $t->string('stream', 20);
            $t->mediumText('encoded_content');
        });
        Schema::create('remote_discussions', function (Blueprint $t): void {
            $t->id();
            $t->foreignId('merge_request_id')->constrained()->cascadeOnDelete();
            $t->foreignId('local_review_comment_id')->nullable()->constrained('review_comments')->nullOnDelete();
            $t->string('provider_kind', 40);
            $t->string('external_id', 100);
            $t->unique(['merge_request_id', 'provider_kind', 'external_id'], 'remote_discussion_identity');
            $t->json('details');
            $t->timestamp('last_seen_at', 6);
            $t->timestamp('deleted_at', 6)->nullable();
            $t->timestamps(6);
        });
        Schema::create('sync_logs', function (Blueprint $t): void {
            $t->id();
            $t->foreignId('source_id')->constrained('git_sources')->cascadeOnDelete();
            $t->foreignId('project_id')->nullable()->constrained()->cascadeOnDelete();
            $t->string('operation', 20);
            $t->string('status', 20)->default('running');
            $t->json('counts')->nullable();
            $t->timestamp('completed_at')->nullable();
            $t->timestamps();
        });
        Schema::create('webhook_events', function (Blueprint $t): void {
            $t->id();
            $t->foreignId('source_id')->constrained('git_sources')->cascadeOnDelete();
            $t->string('delivery_id')->nullable();
            $t->unique(['source_id', 'delivery_id']);
            $t->string('event_type', 100);
            $t->string('event_action', 100)->nullable();
            $t->json('payload');
            $t->json('headers');
            $t->timestamp('processed_at')->nullable()->index();
            $t->text('error_message')->nullable();
            $t->timestamps();
        });
        Schema::create('size_label_policy', function (Blueprint $t): void {
            $t->id();
            $t->boolean('enabled')->default(true);
            $t->unsignedInteger('xs_max')->default(10);
            $t->unsignedInteger('s_max')->default(50);
            $t->unsignedInteger('m_max')->default(250);
            $t->unsignedInteger('l_max')->default(1000);
            $t->unsignedInteger('revision')->default(1);
            $t->timestamps();
        });
        Schema::create('merge_request_size_results', function (Blueprint $t): void {
            $t->id();
            $t->foreignId('merge_request_id')->unique()->constrained()->cascadeOnDelete();
            $t->string('source_sha', 64)->default('');
            $t->unsignedInteger('policy_revision')->default(0);
            $t->unsignedInteger('additions')->default(0);
            $t->unsignedInteger('deletions')->default(0);
            $t->unsignedInteger('changed_lines')->default(0);
            $t->string('label', 32)->nullable();
            $t->string('status', 20)->default('pending');
            $t->text('error_message')->nullable();
            $t->timestamp('labeled_at')->nullable();
            $t->timestamps();
        });
        Schema::create('pipeline_tasks', function (Blueprint $t): void {
            $t->uuid('id')->primary();
            $t->string('operation', 24);
            $t->unsignedBigInteger('subject_id');
            $t->string('status', 20)->default('pending');
            $t->text('error_message')->nullable();
            $t->index(['status', 'operation']);
            $t->index(['operation', 'subject_id']);
            $t->timestamps();
        });
        Schema::create('failed_jobs', function (Blueprint $t): void {
            $t->id();
            $t->string('uuid')->unique();
            $t->text('connection');
            $t->text('queue');
            $t->longText('payload');
            $t->longText('exception');
            $t->timestamp('failed_at')->useCurrent();
        });
    }

    public function down(): void
    {
        foreach (['failed_jobs', 'pipeline_tasks', 'merge_request_size_results', 'size_label_policy', 'webhook_events', 'sync_logs', 'remote_discussions', 'review_execution_log_chunks', 'review_comments', 'reviews', 'mr_changes', 'merge_requests', 'projects', 'ai_providers', 'git_sources', 'users'] as $table) {
            Schema::dropIfExists($table);
        }
    }
};
