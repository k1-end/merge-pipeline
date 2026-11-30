<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public function up(): void
    {
        Schema::table('ai_providers', function (Blueprint $table) {
            $table->string('opencode_transport', 16)->nullable();
            $table->string('opencode_reasoning_effort', 16)->nullable();
            $table->text('opencode_headers')->nullable();
        });
    }

    public function down(): void
    {
        Schema::table('ai_providers', fn (Blueprint $table) => $table->dropColumn([
            'opencode_transport', 'opencode_reasoning_effort', 'opencode_headers',
        ]));
    }
};
