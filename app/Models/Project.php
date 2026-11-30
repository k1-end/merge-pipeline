<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Database\Eloquent\Relations\HasMany;

class Project extends Model
{
    protected $guarded = ['id'];

    protected $attributes = ['is_active' => true, 'cache_status' => 'missing'];

    protected function casts(): array
    {
        return ['is_active' => 'boolean', 'auto_review_enabled' => 'boolean', 'auto_post_comments_enabled' => 'boolean', 'review_on_draft' => 'boolean', 'last_synced_at' => 'datetime', 'cache_updated_at' => 'datetime'];
    }

    public function source(): BelongsTo
    {
        return $this->belongsTo(GitSource::class);
    }

    public function aiProvider(): BelongsTo
    {
        return $this->belongsTo(AiProvider::class);
    }

    public function mergeRequests(): HasMany
    {
        return $this->hasMany(MergeRequest::class);
    }
}
