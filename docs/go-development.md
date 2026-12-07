# Go port development

The Go stack includes the React staff dashboard, Git source and project management, merge request sync, reviews, and fenced upstream writes. It runs against fresh PostgreSQL alongside Laravel while the [Go port plan](../plans/go-port.md) release and cutover gates are verified. Use separate volumes, database credentials, and disposable webhook targets.

For development webhook tests, configure the source's webhook secret and an active project in the Go stack. A `202` response means the delivery and its River job are committed; use the returned `job_id` in the queue UI to check import status. GitLab returns revision SHAs alongside the diff. GitHub's pull-request file endpoint is live, so the importer checks the revision and file count before and after reading it and rejects detectable changes or truncation. GitHub's endpoint does not provide an immutable snapshot token.

The worker checks for due 15-minute polls, six-hour stale sweeps, and daily pruning on startup and at UTC minute boundaries. Scheduled sync respects source `sync_enabled`. Manual sync and webhook intake still work for an active source with scheduling disabled. A failed project scan leaves its prior cursor in place. Polling uses a one-minute overlap so it can recover a request that moved to an already visited page during the previous scan.

```sh
merge-pipeline sync [--stale]
merge-pipeline reconcile [PROJECT_ID] [--dry-run]
merge-pipeline replay --from 2026-05-01T09:00:00Z --through 2026-05-01T10:00:00Z
merge-pipeline prune-webhooks
merge-pipeline size-backfill [--force]
```

`sync` queues work; `reconcile` and `replay` run synchronously. Replay accepts windows of up to 30 days, scans all request states, and can be rerun if any project fails. Replay refreshes known open discussions even when the provider's request timestamp did not change. Use provider redelivery for discussion-only events on already closed requests that do not appear in the window.

For a manual review, configure an active OpenAI, Anthropic, Ollama, vLLM, or custom HTTP provider and bind it to the project or make it the default. `POST /api/v1/providers/{id}/test` queues a model connection test without repository data. `POST /api/v1/merge-requests/{id}/review` queues a review of the already imported revision. The review detail and execution log APIs show the result. For a private HTTPS AI endpoint, configure `MERGE_PIPELINE_AI_PRIVATE_ENDPOINTS` using the same `origin=CIDR` syntax as Git; the two approvals are independent. The estimated per-request cost limit is `MERGE_PIPELINE_REVIEW_BUDGET_USD` (default 10).

`POST /api/v1/projects/{id}/clone-cache` clones or refreshes the project's bare Git cache. Clone URLs must match the project path and configured Git host; public GitHub maps `api.github.com` to `github.com`. Git uses verified HTTPS with redirects disabled. The Compose worker keeps a private repository-cache volume. For a standalone worker, set `MERGE_PIPELINE_REPOSITORY_CACHE` to its private cache directory if the default `/home/merge-pipeline/repository-cache` is unavailable.

OpenCode reviews require a ready cache. For panel-managed OpenCode, select `chat` or `responses`, enter a `provider/model` name, and choose a base from the comma-separated `MERGE_PIPELINE_OPENCODE_ENDPOINTS` list. For deployment-managed OpenCode, leave the transport blank and provide `MERGE_PIPELINE_OPENCODE_PROFILES` on both processes. This file is a JSON object keyed by `provider/model`; each profile defines `api_base_url`, `transport`, and optional `api_key_env`, `headers_env` (header names mapped to environment variable names), and `reasoning_effort`. Supply those environment variables to the worker only. With Compose, mount the profiles file read-only and pass its in-container path through an override file. Private destinations still need independent AI endpoint approval. The CLI sees a private scratch directory and a one-request local gateway; the Go worker alone handles upstream credentials. Connection tests attach only a fixed acknowledgement prompt.

`merge-pipeline write-fence status|open|close` reports or changes the database-backed upstream write fence. Fresh storage starts closed. Closing waits for guarded writes that already started; a later reopening does not reauthorize previously queued writes. `POST /api/v1/merge-requests/{id}/state` queues a close, reopen, or merge; the worker verifies the remote identity, pins the head for merge, and refreshes the local request afterward.

## Start the isolated stack

```sh
cp .env.go.example .env.go
# Set a fresh MERGE_PIPELINE_GO_DB_PASSWORD and MERGE_PIPELINE_ENCRYPTION_KEY
# in .env.go before proceeding. Generate the encryption key with openssl rand -base64 32.
docker compose --env-file .env.go -f compose.go.yaml up -d --build
curl -fsS http://127.0.0.1:8080/health/live
curl -fsS http://127.0.0.1:8080/health/ready
docker compose --env-file .env.go -f compose.go.yaml exec worker merge-pipeline queue-probe
```

The project name is `merge-pipeline-go`. PostgreSQL is not published to the host, and the web port is bound to loopback. Change `MERGE_PIPELINE_GO_PORT` if necessary. Compose runs `migrate` to completion before starting the web and worker services. Rerunning it is safe. The worker image contains Git and OpenCode, with no developer-home mount. If needed, set `MERGE_PIPELINE_GO_DEBIAN_MIRROR` to an approved HTTPS mirror serving both `/debian` and `/debian-security`.

The probe command prints two River job IDs (in `default`, then `size-labeling`), only after both inserts commit. To inspect completion in the disposable stack:

```sh
docker compose --env-file .env.go -f compose.go.yaml exec db \
  psql -U merge_pipeline_go -d merge_pipeline_go \
  -c "SELECT id, queue, state, attempt FROM river_job WHERE kind = 'queue_probe' ORDER BY id DESC LIMIT 2"
```

For a host binary, set `MERGE_PIPELINE_DATABASE_URL` or pgx's `PGHOST` and related `PG*` variables, then run `go run ./cmd/merge-pipeline migrate`, `web`, or `worker`. Set `MERGE_PIPELINE_ENCRYPTION_KEY` for `web` and `worker`. The host binary defaults to `127.0.0.1:8080`; override with `MERGE_PIPELINE_HTTP_ADDR`. Readiness returns `503` when PostgreSQL cannot serve the app and River schema check. Liveness does not depend on PostgreSQL.

## Staff access

```sh
docker compose --env-file .env.go -f compose.go.yaml exec web \
  merge-pipeline staff create staff@example.com 'Pipeline Staff'
```

The command accepts a password without echoing it. For automation, pass `--password-stdin` before the email and pipe one password from your secret manager; never put the password in arguments. Passwords must contain at least 12 characters and at most 72 UTF-8 bytes. Staff records are new and do not reuse Laravel credentials.

Open `/dashboard` and sign in. Staff sessions expire after 12 hours and are revoked on logout or rotation. The binary defaults to Secure, HttpOnly `__Host-` cookies; the loopback development stack opts out of Secure so plain HTTP can work. Set `MERGE_PIPELINE_GO_SECURE_COOKIES=true` when using the stack behind a TLS ingress, or retain the binary's secure default outside Compose. The full River UI at `/admin/queues/` requires a current staff session; its mutation methods are disabled.

Sign-in is limited to five attempts per email and peer IP per minute, and 30 per peer IP across all emails. The development stack does not trust forwarded IP headers. Traffic through an unconfigured reverse proxy shares that proxy's rate limit.

## Git sources

Web and worker share the same deployment encryption key. Keep it with the deployment secrets: an existing database requires its original key to decrypt source credentials.

Enter the Git API base URL, such as `https://api.github.com` or `https://gitlab.example.com/api/v4`. Install the Git server's issuing CA in the web and worker trust stores when using an internal CA. To allow a self-managed server on a private network, set `MERGE_PIPELINE_GIT_PRIVATE_ENDPOINTS` to the exact HTTPS origin and the approved CIDR, such as `https://gitlab.example.com=10.42.0.12/32`. Separate multiple approvals with commas; include a non-default port in the origin. An origin configured this way can only connect to its approved addresses. This applies to Git API connections. TLS certificate validation still applies, and Git API clients do not use proxy environment variables or follow redirects.

Staff can test a source and queue project discovery from the dashboard. Inspect a queued operation from its link to the Jobs page or in River UI.

## Versions and checks

- Go 1.26.4, PostgreSQL 18, Gin 1.12.0, pgx 5.13.0, Goose 3.27.0, River 0.51.2, and embedded River UI 0.23.0.
- Regenerate checked-in queries from the repo root with `sqlc generate` using sqlc 1.30.0. App migrations are embedded in the binary; River applies its own migrations separately. Fresh migrations create a persistent installation namespace and leave upstream writes disabled.
- The worker runs one job per queue concurrently. Jobs default to three attempts and a 15-minute timeout, with River rescue after 20 minutes. The worker stops claiming jobs on shutdown, escalates to cancellation after 15 minutes, and has 15 seconds more to stop. Compose allows 16 minutes. OpenCode has a 10-minute deadline; the HTTP provider client times out after two minutes.

Run against a disposable PostgreSQL server. `GO_TEST_DATABASE_URL` must identify a role with `CREATEDB` privileges; tests create and drop their own databases and do not use the referenced database as app storage.

If Composer dependencies are installed in `vendor/`, run Go commands with `GOFLAGS=-mod=readonly` so Go uses its module cache instead of the PHP vendor directory.

```sh
go vet ./...
go test -race ./...
GO_TEST_DATABASE_URL='postgres://postgres:integration-only@127.0.0.1:5432/merge_pipeline_go_test?sslmode=disable' \
  go test -race -tags=integration ./...
MERGE_PIPELINE_GO_DB_PASSWORD=compose-config-only MERGE_PIPELINE_ENCRYPTION_KEY="$(openssl rand -base64 32)" \
  docker compose -f compose.go.yaml config --quiet
```

To serve the built dashboard with a host binary, run `npm ci` and `npm run build` in `web/`, then set `MERGE_PIPELINE_WEB_DIST` to the absolute `web/dist` path before starting the binary. For Vite development, point `GO_WEB_URL` at the local Go web process with secure cookies disabled on loopback and run `npm run dev` in `web/`.

For the browser smoke, run `npx playwright install chromium` once from `web/`, then `npm run test:e2e` from that directory with `GO_TEST_DATABASE_URL` set. The test starts the Go web and worker, provisions a temporary PostgreSQL database, and cancels a real River review job using a local HTTPS model fixture.
