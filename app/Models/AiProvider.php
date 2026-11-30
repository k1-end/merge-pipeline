<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Model;

class AiProvider extends Model
{
    public const TYPES = ['anthropic', 'openai', 'opencode', 'ollama', 'vllm', 'custom'];

    protected $fillable = ['name', 'provider_type', 'api_base_url', 'model_name', 'api_key', 'max_tokens_per_request', 'temperature', 'input_cost_per_million', 'output_cost_per_million', 'is_active', 'is_default', 'system_prompt', 'review_prompt_template', 'opencode_transport', 'opencode_reasoning_effort', 'opencode_headers'];

    protected $hidden = ['api_key', 'opencode_headers'];

    protected $attributes = ['max_tokens_per_request' => 8000, 'temperature' => 0.1, 'input_cost_per_million' => 0, 'output_cost_per_million' => 0, 'is_active' => true, 'is_default' => false];

    protected function casts(): array
    {
        return ['api_key' => 'encrypted', 'opencode_headers' => 'encrypted:array', 'is_active' => 'boolean', 'is_default' => 'boolean', 'temperature' => 'float'];
    }

    public function hasManagedOpenCode(): bool
    {
        return $this->provider_type === 'opencode' && $this->opencode_transport !== null;
    }
}
