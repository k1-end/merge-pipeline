<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;

class WebhookEvent extends Model
{
    protected $guarded = ['id'];

    protected function casts(): array
    {
        return ['payload' => 'array', 'headers' => 'array', 'processed_at' => 'datetime'];
    }

    public function source(): BelongsTo
    {
        return $this->belongsTo(GitSource::class);
    }
}
