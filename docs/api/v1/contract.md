# Go dashboard API v1

This is the API contract for the Go backend and the S7 dashboard. S2 ships staff access and River UI; S3a ships managed Git sources and projects, connection checks, and discovery. S3b adds signed webhooks, staff-only merge request detail with changes and discussions, and sync controls and logs. S4 adds review requests, results and logs, dashboard reads, and review job controls. [Workflow fixtures](fixtures.json) are shared examples for backend HTTP and frontend browser tests. URLs in the parity matrix refer to the current Laravel routes, not the older Django design.

A fixture's `response.shape` points to an existing response object in the same file. For a successful edit, that object has the updated resource's values. Angle-bracketed credential values are placeholders, not usable secrets.

## HTTP conventions

- Use same-origin `/api/v1` requests (`credentials: 'same-origin'`). Unless marked public, routes require an unexpired staff session. Normal API URLs are registered as shown, without a trailing slash. Unmatched API, webhook, and asset requests must not serve a SPA.
- Responses are JSON except `204` and River UI's own pages/assets/API. Errors use `{ "code": "...", "message": "...", "fields": { "field_name": "..." } }`; `fields` is optional. Common statuses: `400` malformed input; `401` invalid credentials or absent/expired session; `403` non-staff or invalid CSRF; `404` missing; `409` state conflict (including `upstream_writes_fenced`); `413` oversized body; `415` wrong media type; `422` field validation; `429` throttled; `503` dependency unavailable. A `429` includes `Retry-After`.
- On the login page, `GET /api/v1/auth/csrf` issues an HttpOnly pre-login cookie and returns the token to send in `X-CSRF-Token` on `POST /api/v1/session`. Login rotates the session and returns the session's own CSRF token. `GET /api/v1/session` restores the staff identity and CSRF token on page reload; the session credential itself never appears in JSON. Use the CSRF token in `X-CSRF-Token` for every authenticated write, including logout. Do not store credentials, cookies, or CSRF tokens in local storage, URLs, or logs. Webhook ingress is independent of browser auth.
- Use JSON bodies (`Content-Type: application/json`) for data writes. Writes that take no arguments can omit the body. `201` creates a resource; successful `PATCH` returns the current resource (`200`). A `202` body contains `job_id` and may also contain a new resource ID (e.g. `review_id`). Bulk operations return the coordinator job ID; that job owns bounded fan-out. Use `GET /api/v1/jobs/{job_id}` for follow-up.
- IDs in the HTTP API are decimal **strings** (including River job IDs and upstream identifiers). Use RFC 3339 UTC timestamps, integer durations in milliseconds, and numeric USD amounts. The UI formats times locally. List endpoints use `page` (1 based) and `per_page` (default 30, max 100), and return `{ "items": [], "page": { "number": 1, "size": 30, "total": 0 } }`. Retain filters in the URL. The execution log is cursor-paginated by `after_sequence` instead.
- Write-only credentials are omitted from every read, error, and job response. On updates, omitting a write-only credential preserves it only while its binding is unchanged. A destination change cannot inherit saved credentials. Source responses may indicate whether credentials are present, never return the values. No queue job exposes provider response bodies or raw diffs.

Git sources require HTTPS API base URLs. Pass an empty string to clear an individual credential. Changing a source's provider or API base clears omitted credentials and invalidates queued discovery jobs. A source with projects cannot be rebound (`409 source_has_projects`); create a new source for a new destination. Project source and external ID are immutable. Project discovery refreshes upstream metadata and preserves local settings; `sync_enabled` controls automatic sync and does not prevent manual discovery. Connection check failures return `502 git_connection_failed` with a sanitized message. Set `ai_provider_id` to a decimal string to bind a provider or to `null` to use the active default.

OpenAI, Anthropic, Ollama, vLLM, and custom HTTP providers support asynchronous connection tests. Ollama, vLLM, and custom require an explicit HTTPS base URL. API keys are write-only; changing provider type or base URL clears an omitted key. Tests send a fixed acknowledgement prompt and report the latest result for the current configuration only.

## Route parity matrix

Each fixture key below is in [fixtures.json](fixtures.json). The test owner is the implementation step/package; S7 also owns browser coverage for all user-facing workflows. Paths in the Go column are relative to `/api/v1` unless shown as absolute browser, health, or webhook paths.

| Laravel route/workflow | Go replacement | Fixture | Test owner |
| --- | --- | --- | --- |
| `GET /`, `GET /admin`, `GET /dashboard` | Keep browser URLs; `/` and staff `/admin` lead to `/dashboard`; `GET /dashboard` API supplies dashboard metrics and recent activity | `dashboard` | S4 reviews/operations + S7 routing |
| `GET /health` | Public `GET /health/live` and `GET /health/ready` | `health` | S1 platform integration |
| `GET /admin/login` | Keep browser URL; bootstrap with `GET /auth/csrf`; React retains the intended same-origin dashboard/queue path and defaults to `/dashboard` | `login_csrf` | S2 staff integration + S7 routing |
| `POST /admin/login` | `POST /session`; `GET /session` restores identity on reload | `login`, `session`, `errors` | S2 staff integration |
| `POST /admin/logout` | `DELETE /session`; return to `/admin/login` | `logout` | S2 staff integration + S7 routing |
| `POST /webhooks/{type}/{source}` | `POST /webhooks/github/{source_id}/` and `/webhooks/gitlab/{source_id}/`; accept the slashless forms without redirecting POST | `github_webhook`, `gitlab_webhook` | S3b.1 webhook integration |
| `GET /horizon` and its metrics API | Staff-only `/admin/queues/` and its embedded read API; direct mutations deliberately unsupported | `queue_ui`, `errors` | S2 queue UI integration |
| `GET /dashboard/queue-status` | `GET /jobs`, `GET /jobs/{job_id}` for domain-linked app jobs; link to River UI for queue admin | `jobs`, `job` | S4 jobs integration |
| `POST /dashboard/queue-status/jobs/{task}/cancel` | `POST /jobs/{job_id}/cancel`; only cancellable review jobs. Safe rerun is `POST /reviews/{id}/rerun`, which reserves a fresh job through the review lifecycle | `cancel_job`, `rerun_review` | S4 review lifecycle integration |
| `POST /dashboard/sync` | `POST /sync` | `sync_all` | S3 sync integration |
| `GET /dashboard/sync-logs` | Keep browser URL; `GET /sync-logs` | `sync_logs` | S3 sync integration |
| `GET /dashboard/merge-requests` | Keep browser URL; `GET /merge-requests` | `merge_requests` | S4 request filters integration |
| `POST /dashboard/merge-requests/review-filtered` | `POST /merge-requests/review-filtered`; same filters as listing | `review_filtered` | S4 review lifecycle integration |
| `GET /dashboard/merge-requests/{mr}` | Keep browser URL; `GET /merge-requests/{id}` (includes current changes and non-deleted discussions) | `merge_request` | S3 sync + S4 review integration |
| `POST /dashboard/merge-requests/{mr}/review` | `POST /merge-requests/{id}/review` | `review_request` | S4 review lifecycle integration |
| `POST /dashboard/merge-requests/{mr}/comments` | `POST /merge-requests/{id}/comments`, latest completed review only | `publish_latest` | S6 publication integration |
| `POST /dashboard/merge-requests/{mr}/state` | `POST /merge-requests/{id}/state`, `action` is `close`, `reopen`, or `merge` | `remote_state` | S6 remote mutation integration |
| `GET /dashboard/reviews`, `GET /dashboard/reviews/{review}` | Keep browser URLs; `GET /reviews`, `GET /reviews/{id}` | `reviews`, `review` | S4 review API integration |
| `GET /dashboard/reviews/{review}/execution-log` | Keep link to a dashboard log view; `GET /reviews/{id}/execution-log` supplies ordered, redacted chunks since `after_sequence` | `execution_log` | S4 log integration + S7 polling |
| `POST /dashboard/reviews/{review}/comments` | `POST /reviews/{id}/comments` | `publish_review` | S6 publication integration |
| `POST /dashboard/reviews/{review}/findings/{comment}/resolution` | `PATCH /reviews/{id}/findings/{finding_id}/resolution`, local only | `resolve_finding` | S6 publication integration |
| `GET /dashboard/sources`, `GET /dashboard/sources/add`, `GET /dashboard/sources/{source}/edit` | Keep browser URLs; `GET /sources`, new form defaults in SPA, `GET /sources/{id}` for edit | `sources`, `source` | S3a catalog integration + S7 forms |
| `POST /dashboard/sources/add`, `POST /dashboard/sources/{source}/edit` | `POST /sources`, `PATCH /sources/{id}` | `create_source`, `edit_source` | S3a catalog integration |
| `POST /dashboard/sources/{source}/import`, `POST /dashboard/sources/{source}/test` | `POST /sources/{id}/discover`, `POST /sources/{id}/test` | `discover_source`, `test_source` | S3a Git provider and discovery integration |
| `GET /dashboard/providers`, `GET /dashboard/providers/add`, `GET /dashboard/providers/{provider}/edit` | Keep browser URLs; `GET /providers`, `GET /providers/options`, `GET /providers/{id}` | `providers`, `provider_options`, `provider` | S4 provider settings + S5 managed options |
| `POST /dashboard/providers/add`, `POST /dashboard/providers/{provider}/edit` | `POST /providers`, `PATCH /providers/{id}` | `create_provider`, `edit_provider` | S4 provider settings + S5 credential rebinding |
| `POST /dashboard/providers/{provider}/test` | `POST /providers/{id}/test`, job tests the configured model without repo data | `test_provider` | S5 provider integration |
| `GET /dashboard/projects`, `GET /dashboard/projects/add`, `GET /dashboard/projects/{project}/edit` | Keep browser URLs; `GET /projects`, `GET /projects/{id}`; form lookups use `GET /sources`, `GET /providers?active=true` | `projects`, `project` | S3a catalog + S4 provider binding |
| `POST /dashboard/projects/add`, `POST /dashboard/projects/{project}/edit` | `POST /projects`, `PATCH /projects/{id}` | `create_project`, `edit_project` | S3a catalog + S4/S6 automation settings |
| `POST /dashboard/projects/{project}/clone-cache`, `POST /dashboard/projects/{project}/sync` | `POST /projects/{id}/clone-cache`, `POST /projects/{id}/sync` | `clone_cache`, `sync_project` | S5 cache / S3 sync integration |
| `GET /dashboard/size-labels`, `POST /dashboard/size-labels` | Keep browser URL; `GET /size-labels`, `PATCH /size-labels`; persist policy revision and durable relabel intent together | `size_labels`, `edit_size_labels` | S6 sizing integration |
| `POST /dashboard/size-labels/relabel` | `POST /size-labels/relabel` | `relabel` | S6 sizing integration |

Merge request filters: `project`, `author`, `name`, `status` (`opened`, `draft`, `closed`, `merged`; default `opened`), `review_status` (`none`, `pending`, `processing`, `completed`, `failed`, `cancelled`). `review-filtered` takes these same fields in a JSON object. Git project automation flags `auto_review_enabled` and `auto_post_comments_enabled` default to false. An open write fence never overrides per-project publication settings. Missing or stale publication anchors are recorded on the finding without a general comment.

## Operator parity matrix

| Laravel operation | Go equivalent | Fixture | Test owner |
| --- | --- | --- | --- |
| `php artisan migrate` | `merge-pipeline migrate` (Goose + River, fresh PostgreSQL only) | `migrate` | S1 platform integration |
| `php artisan pipeline:staff EMAIL NAME` | `merge-pipeline staff create EMAIL NAME`; no echo; explicit `--password-stdin` for automation | `create_staff` | S2 staff CLI/storage |
| `php artisan pipeline:sync [--stale]` | `merge-pipeline sync [--stale]`; regular and six-hour stale sweeps via persisted River checkpoints | `sync_command` | S3 sync integration |
| `php artisan pipeline:reconcile [PROJECT] [--dry-run]` | `merge-pipeline reconcile [PROJECT_ID] [--dry-run]`; dry run makes no mutations | `reconcile` | S3 reconciler integration |
| `php artisan pipeline:prune-webhooks` | `merge-pipeline prune-webhooks`; daily processed delivery retention | `prune_webhooks` | S3 webhook integration |
| `php artisan pipeline:size-backfill` | `merge-pipeline size-backfill [--force]`; 15-minute catch-up uses persisted checkpoint | `size_backfill` | S6 sizing integration |
| `php artisan schedule:work` | Replaced by River OSS periodic jobs in `merge-pipeline worker`; no separately started scheduler | `scheduler` | S3/S6 periodic integration |
| `php artisan horizon`, `horizon:snapshot` | `merge-pipeline worker` + read-only River UI; no Redis snapshots. `merge-pipeline queue-probe` confirms both queues, `queue pause/resume QUEUE` is an operator-only replacement for direct queue writes | `queue_probe`, `queue_controls` | S1 worker + S8 queue ops |
| New cutover replay and upstream write fence | `merge-pipeline replay --from UTC --through UTC` (bounded, all states), `merge-pipeline write-fence status/open/close` | `replay`, `write_fence` | S3 replay + S6 fence + S8 handoff |
