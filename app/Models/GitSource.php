<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\HasMany;

class GitSource extends Model
{
    protected $fillable = ['name', 'source_type', 'base_url', 'webhook_secret', 'access_token', 'is_active', 'sync_enabled'];

    protected $hidden = ['webhook_secret', 'access_token'];

    protected $attributes = ['is_active' => true, 'sync_enabled' => true];

    protected function casts(): array
    {
        return ['webhook_secret' => 'encrypted', 'access_token' => 'encrypted', 'is_active' => 'boolean', 'sync_enabled' => 'boolean'];
    }

    public function projects(): HasMany
    {
        return $this->hasMany(Project::class, 'source_id');
    }
}
