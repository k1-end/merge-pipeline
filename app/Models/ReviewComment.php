<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;

class ReviewComment extends Model
{
    protected $guarded = ['id'];

    protected function casts(): array
    {
        return ['anchor' => 'array'];
    }

    public function review(): BelongsTo
    {
        return $this->belongsTo(Review::class);
    }
}
