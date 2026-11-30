<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Concerns\HasUuids;
use Illuminate\Database\Eloquent\Model;

class PipelineTask extends Model
{
    use HasUuids;

    protected $guarded = [];

    protected $attributes = ['status' => 'pending'];
}
