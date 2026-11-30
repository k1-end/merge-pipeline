<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Model;

class SyncLog extends Model
{
    protected $guarded = ['id'];

    protected function casts(): array
    {
        return ['counts' => 'array', 'completed_at' => 'datetime'];
    }
}
