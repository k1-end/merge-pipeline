<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Model;

class RemoteDiscussion extends Model
{
    protected $guarded = ['id'];

    protected $dateFormat = 'Y-m-d H:i:s.u';

    protected function casts(): array
    {
        return ['details' => 'array', 'last_seen_at' => 'datetime', 'deleted_at' => 'datetime'];
    }
}
