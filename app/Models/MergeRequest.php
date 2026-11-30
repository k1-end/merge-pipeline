<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Database\Eloquent\Relations\HasMany;
use Illuminate\Database\Eloquent\Relations\HasOne;

class MergeRequest extends Model
{
    public const ACTIVE_STATES = ['opened', 'draft'];

    protected $guarded = ['id'];

    protected $dateFormat = 'Y-m-d H:i:s.u';

    protected $attributes = ['source_sha' => ''];

    protected function casts(): array
    {
        return ['opened_at' => 'datetime', 'external_updated_at' => 'datetime', 'last_synced_at' => 'datetime', 'merged_at' => 'datetime', 'closed_at' => 'datetime', 'discussion_synced_at' => 'datetime'];
    }

    public function project(): BelongsTo
    {
        return $this->belongsTo(Project::class);
    }

    public function reviews(): HasMany
    {
        return $this->hasMany(Review::class);
    }

    public function latestReview(): HasOne
    {
        return $this->hasOne(Review::class)->latestOfMany();
    }

    public function changes(): HasMany
    {
        return $this->hasMany(MrChange::class);
    }

    public function discussions(): HasMany
    {
        return $this->hasMany(RemoteDiscussion::class);
    }

    public function sizeResult(): HasOne
    {
        return $this->hasOne(MergeRequestSizeResult::class);
    }
}
