-- name: LockAIProviderSettings :exec
SELECT pg_advisory_xact_lock(41001);

-- name: GetAIProvider :one
SELECT * FROM ai_providers WHERE id = $1;

-- name: GetDefaultAIProvider :one
SELECT * FROM ai_providers WHERE is_default AND is_active;

-- name: ListAIProviders :many
SELECT id, name, provider_type, model_name, is_active, is_default
FROM ai_providers WHERE NOT sqlc.arg(active_only)::boolean OR is_active
ORDER BY name, id LIMIT $1 OFFSET $2;

-- name: CountAIProviders :one
SELECT count(*) FROM ai_providers WHERE NOT sqlc.arg(active_only)::boolean OR is_active;

-- name: ReleaseDefaultAIProvider :exec
UPDATE ai_providers SET is_default = false WHERE is_default AND id != $1;

-- name: CreateAIProvider :one
INSERT INTO ai_providers (name, provider_type, api_base_url, model_name, max_tokens_per_request, temperature,
    input_cost_per_million, output_cost_per_million, system_prompt, review_prompt_template, is_active, is_default,
    opencode_transport, opencode_reasoning_effort)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) RETURNING *;

-- name: SetAIProviderKey :exec
UPDATE ai_providers SET api_key = $2, opencode_headers = $3 WHERE id = $1;

-- name: EditAIProvider :one
UPDATE ai_providers SET name=$2, provider_type=$3, api_base_url=$4, model_name=$5, max_tokens_per_request=$6,
    temperature=$7, input_cost_per_million=$8, output_cost_per_million=$9, system_prompt=$10, review_prompt_template=$11,
    is_active=$12, is_default=$13, api_key=$14, opencode_transport=$15, opencode_reasoning_effort=$16,
    opencode_headers=$17, config_version=config_version+1
WHERE id=$1 RETURNING *;
