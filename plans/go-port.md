# Merge Pipeline: final Go port plan

**Final scope:** The owner chose a fresh Go installation and immediate removal of Laravel from the repository. Default Compose now runs Go and initializes PostgreSQL; no legacy data is imported. This replaces the Laravel handoff, seven-day coexistence, and retirement sequence below. The earlier milestone gates and rehearsal results are historical; hosted CI and real upstream checks were not recorded as passed. See the [current deployment guide](../docs/go-release.md) for a fresh deployment.

**Goal:** Replace the Laravel deployment with a Go application while preserving the staff dashboard and review workflows. Start with a fresh database; do not import users, credentials, history, jobs, sessions, or repository caches.

## Decisions

| Area | Decision |
| --- | --- |
| Backend | Go with Gin. One `merge-pipeline` binary with `web`, `worker`, `migrate`, and operator subcommands. Web and worker run as separate services. |
| Storage | PostgreSQL 18, `pgx/v5`, `sqlc`, and Goose for app migrations. Use River's migrator for River tables. Pin compatible versions in S1 (starting pair: [River `v0.51.2`](https://github.com/riverqueue/river/releases/tag/v0.51.2) and [River UI `v0.23.0`](https://github.com/riverqueue/riverui/releases/tag/v0.23.0), both requiring Go 1.26+). |
| Jobs | River and [embedded River UI](https://riverqueue.com/docs/river-ui#embedding-into-another-go-app). Keep separate `default` and `size-labeling` queues with one worker slot each by default. Open-source River [periodic jobs](https://riverqueue.com/docs/periodic-jobs) replace the Laravel scheduler. No River Pro, Horizon, or Redis. |
| Dashboard | Keep React, Vite, Bootstrap, and reusable UI components. **Remove Inertia.** Use React Router and `fetch` against a same-origin Gin JSON API. Serve the built SPA from the web image; no Node process in production. |
| Access | Staff-only local login with PostgreSQL-backed opaque sessions. Mount River UI read-only behind the same staff gate. Use secure cookies in production and CSRF protection for browser writes, including app-owned job controls. Webhooks use provider verification, not browser sessions. |
| Deploy | Develop beside Laravel with a separate Compose project, database, volumes, and test webhooks. Replace the production Compose stack only after parity. Keep Git and OpenCode in the worker image; do not mount a developer home. |

**Reference implementation:** The former Laravel routes, jobs, and tests are available in Git at `a6def73`. The existing `PLAN.md` records the older Django design and is not the feature baseline for this port. The commands in the gates below describe the historical implementation milestones.

## Contracts and invariants

- Keep dashboard/login URLs where practical. Use `/api/v1/` for JSON reads and mutations, with a documented error body (`code`, `message`, optional `fields`), pagination, and `202` plus a job ID for accepted async work. Serve SPA fallback only for known browser-route prefixes; never return HTML for unmatched API, webhook, or asset requests.
- Retain `/webhooks/github/{source_id}/` and `/webhooks/gitlab/{source_id}/` without redirecting POSTs. Bound the request body at 2 MiB, authenticate before decoding, verify GitHub HMAC on the raw bytes and compare GitLab tokens in constant time. Commit the delivery record and enqueue in one PostgreSQL transaction. Deduplicate deliveries with provider IDs; deliveries without an ID still need idempotent processing.
- Use `InsertTx` whenever a request or worker creates state that requires downstream work. Specifically, ingress owns delivery → ingest, sync owns imported revision → review/size intent, and review completion owns findings → publication intent. Commit a typed job or durable intent in the same transaction as the triggering state; never rely on an after-commit enqueue. Put IDs and small typed arguments in River, never secrets, diffs, or full provider responses. River owns queue state; application tables own review outcomes, execution logs, and publication state. Link domain records to job IDs for cancellation and diagnostics without making historical data depend on retained River rows.
- Workers must tolerate retries and crashes. Protect review reservation and other invariants with PostgreSQL constraints or locks, not just River uniqueness. Commit final review state, findings, and any publication enqueue together; use River `JobCompleteTx` to close the gap between committing results and acknowledging the job. Propagate cancellation to HTTP and subprocesses, prevent late completion from overwriting cancelled reviews, and define how exhausted jobs and orphaned processing states are finalized and repaired. Make `default` and `size-labeling` progress independently.
- Encrypt source tokens, webhook secrets, AI keys, and managed OpenCode headers with authenticated encryption using a deployment-supplied key. Keep secrets out of API responses and redact them from logs/errors. Validate destinations before every credentialed AI HTTP, Git API, clone, or fetch operation, including explicitly approved private endpoints. Managed OpenCode uses an exact HTTPS allowlist. Bind Git credentials to the configured source origin, with only documented provider mappings such as `api.github.com` to `github.com`. Do not forward secrets across redirects; destination changes require explicit credential rebinding. Never disable TLS verification.
- Automatic review and automatic inline publication are separate settings, off on fresh projects. Review pinned revisions, not moving branches. Publish only against a matching snapshot, recover prior posts by marker, and record blocked/unanchorable findings without posting a general comment. New markers include a persistent installation namespace plus finding ID so fresh database IDs cannot match old Laravel comments.
- Add a persistent, operator-controlled upstream write fence, closed by default on a fresh deployment. Check it in the shared Git mutation path immediately before every comment, size-label, or MR state change. While fenced, continue imports and polling, suppress automatic write jobs rather than quietly deferring them until activation, and reject manual write actions with an explicit error. The fence is not a substitute for stopping and verifying the outgoing workers at cutover.

## Execution order

`S1 → S2 → S3a → S3b.1 → S3b.2 → S4a → S4b → (S5a → S5b → S5c, alongside S6) → S7 completion → S8`. S7 can start from S2's API fixtures in parallel with S3–S6; merge it only after the full backend API is available. Use separate changesets against `main`. Steps S3b–S6 and S8 merit the most careful review. Keep Laravel runnable through S7: before cutover, rollback is dropping or reverting a Go changeset and recreating its disposable environment as needed, not reversing Laravel migrations.

### S1 — Runnable Go foundation

Build the Go module and command entry points, Gin liveness/readiness handlers, app and River migrations, and an isolated `compose.go.yaml`. Add a PostgreSQL CI lane alongside Laravel CI. Prove that a real worker can claim a transactionally enqueued job on each queue and that rolling back the transaction leaves no job. Explicitly configure timeouts: up to 15 minutes per review job, 10 minutes for OpenCode, and 2 minutes by default for HTTP providers. Set River rescue thresholds above the longest job timeout and Compose stop grace above the worker's graceful shutdown deadline. Preserve the three-attempt default for retryable errors; record permanent failures without retrying.

- **Owns:** `cmd/merge-pipeline/`, Go module files, infrastructure packages, `compose.go.yaml`, Go CI, and initial migration tooling.
- **Gate:** `go vet ./...`, `go test -race ./...`, `go test -race -tags=integration ./...` against disposable PostgreSQL, and `docker compose -f compose.go.yaml config --quiet`. Migrations run from empty and safely rerun; a web readiness check fails when PostgreSQL is unavailable.

### S2 — Staff access and API contract

Port staff creation and sign-in/out from [`SessionController.php`](../app/Http/Controllers/SessionController.php) and [`routes/console.php`](../routes/console.php). Implement password hashing, sign-in throttling, session rotation/expiry, staff authorization, and CSRF protection. Embed River UI at `/admin/queues/` with staff authorization on the full subtree and reject write methods so direct queue mutations cannot bypass domain state. Keep cancellation and safe reruns in the app. Own a parity matrix covering each current route and operator action, mapping it to a Go endpoint, CLI command, page, or explicit replacement; attach JSON fixtures and a test owner to each workflow. Freeze this contract before frontend work starts. Use per-feature route registration so subsequent backend work need not edit the same route file.

- **Owns:** auth/session storage, protected router and error middleware, API contract docs and fixtures.
- **Gate:** HTTP tests reject anonymous and non-staff access to the API and River UI; reject direct River UI mutation even for staff; and reject app writes with invalid or absent CSRF credentials. Test an authorized app write with a valid CSRF token. Valid login rotates the session, logout revokes it, and no cookie or password is logged.

### S3a — Git source and project setup

Port source and project setup, discovery, and connection checks using [`GitRemote.php`](../app/Services/Remote/GitRemote.php) as the reference. Provide bounded GitHub/GitLab read transport with credential binding and explicit private endpoint approval. S4 still owns the project-provider binding; S6 owns acting on the automated publication setting.

- **Owns:** Encrypted credential storage, shared Git read transport, source/project packages and schema, and discovery worker.
- **Gate:** Fake-provider fixtures for GitHub and self-managed GitLab cover authenticated connection checks, bounded/paginated discovery, and destination rejection. Real PostgreSQL/River tests cover protected source/project setup, write-only credentials, credential rebinding, and idempotent discovery without resetting local settings.

### S3b.1 — Webhook ingress and pinned merge request import

Use [`WebhookController.php`](../app/Http/Controllers/WebhookController.php) and [`SyncService.php`](../app/Services/SyncService.php) as references. Implement authenticated webhook ingress and a worker that imports a merge request and its pinned diff through S3a's Git transport. Persist only normalized delivery metadata. Expose merge request detail, including changes. Attach any enabled revision intents in the same transaction as import; keep production review and size producers unregistered until S4/S6. The Go webhooks remain development-only until cutover.

- **Owns:** Webhook authentication, delivery records and ingest worker, Git MR detail and diff adapters, revision/changes schema, MR detail route, and revision intent hook.
- **Gate:** Fake GitHub and self-managed GitLab plus real PostgreSQL/River prove that valid deliveries reach import, concurrent duplicate deliveries create one job, a failed commit returns no acknowledgement, and no-ID replay is idempotent. Moving or incomplete diffs do not produce false snapshots. A fake downstream worker proves rollback/retry cannot lose or duplicate revision intents.

### S3b.2 — Discussion refresh, polling and operator sync

Extend S3b.1's import path with discussion webhook handling, discussion refresh and deletion tracking, sync logs, cursor-safe polling, closed-MR reconciliation, and a bounded all-state replay command for cutover. Attach sync jobs for discovered active projects in the discovery transaction. Preserve global and per-project sync, `sync_enabled`, the 15-minute poll, six-hour stale sweep, dry-run reconciliation, and 30-day processed webhook retention. River OSS schedules reset on leader change: use UTC schedules and idempotent catch-up on startup or leader change, using persisted cursors or last-run checkpoints for poll, stale sweep, size backfill (S6), and pruning.

- **Owns:** Git MR listing/discussion adapters, discussion and sync log storage and APIs, periodic jobs, and sync/replay/reconciliation operator commands.
- **Gate:** Fake providers and real PostgreSQL/River prove no records are missed when an MR changes mid-poll, polling repairs a missed webhook, discussion refresh tracks deletions, and reconciliation does not mutate in dry-run mode. Poll/replay share the atomic import/intent boundary, and all-state replay finds a request opened and closed inside the specified window without importing older closed history.

### S4a — First end-to-end review

Using [`Reviews.php`](../app/Services/Reviews.php), [`AiReviewRunner.php`](../app/Services/AiReviewRunner.php), and [`ReviewAndSyncTest.php`](../tests/ReviewAndSyncTest.php), ship the first working slice: webhook → imported MR → staff-triggered review through a fake OpenAI-compatible HTTP provider → findings and execution log. Capture immutable diff and revision data; record tokens, cost, duration, and safe errors. Add provider settings and the project-provider binding. Keep publication disabled; define its transaction boundary for S6.

- **Owns:** review state and HTTP API, provider interface and initial HTTP transport, log retrieval, and typed review job/queue lifecycle.
- **Gate:** A test drives Gin, PostgreSQL, and a real River worker through the slice. Duplicate requests cannot reserve two active reviews. Verify pinned inputs, transient retry, permanent failure, exhausted attempts, log ordering, and redaction.

### S4b — Review automation, filters and recovery controls

Add merge request filters, batch review, automatic eligibility by revision (including draft opt-in), job status/cancellation, safe reruns, and recovery of orphaned reviews. Wire review rows into the request detail and dashboard reads.

- **Owns:** Job controls and dashboard/review listing APIs, automatic revision producer, and review recovery.
- **Gate:** Cancelled or stale automatic jobs do not call providers; inactive and ineligible draft requests are skipped. Exercise staff cancellation with CSRF and assert both the River job and domain review settle consistently. Verify crash recovery, filter parity and batch reservation.

### S5a — HTTP provider parity

Port the configured HTTP provider types (OpenAI, Anthropic, Ollama, vLLM, custom) and connection tests from the former `AiReviewRunner.php`. Preserve provider selection, budget checks, token accounting and safe logs.

- **Owns:** HTTP provider adapters and provider test status behind the S4 interface.
- **Gate:** HTTP fakes cover provider options, budgeting, timeouts, and endpoint changes; no old key or diff reaches an unapproved destination. Connection tests send no repository data.

### S5b — Repository cache

Port cache clone, refresh and pinned diff generation from the former `RepositoryCache.php` for S5c.

- **Owns:** cache lifecycle, clone-cache job and API, and pinned Git diff generation.
- **Gate:** Temporary Git repositories verify clone-origin checks, pinned inputs, cache permissions, cancellation, and no leaks to logs or API payloads.

### S5c — OpenCode providers

Port both OpenCode modes from the former `AiReviewRunner.php` and `OpenCodeSettings.php`. Use the deployment's read-only review agent with a pinned diff in an isolated scratch directory, never load repository configuration, and send no repository data during a connection test. Pass secrets separately from command arguments and terminate child processes on cancel/timeout.

- **Owns:** OpenCode settings, isolated runner, and safe log streaming.
- **Gate:** A fake OpenCode binary verifies pinned inputs, isolated config, cancellation, and no leaks to logs or API payloads. Run one real OpenCode smoke on a disposable repo before cutover.

### S6 — Inline publication, remote state, and size labels

Land S6 in order: S6a owns the persistent fence and remote state workflow; S6b adds publication and local finding resolution through S6a's fence; S6c adds policy revisions, label replacement, and scheduled backfill through the same fence. Each lands separately after its share of the gate below passes. S7 depends on all three.

Port manual/automatic inline publication and local finding resolution from [`docs/inline-review-comments.md`](../docs/inline-review-comments.md). Include the MR-level action that publishes the latest completed review, the link between imported discussions and findings, and atomic publication enqueue from S4's completion transaction. Use the pinned GitHub commit and line side or GitLab's base/start/head position; fall back to a valid line for file-level findings but never post on stale or unanchorable diffs. Serialize publication for a review and look up markers before retrying partial success. Preserve remote MR state actions and size labels, including adjustable XS–XL thresholds, policy revisions, relabel, 15-minute backfill, and replacement of only `size/*` labels. Route every remote mutation through the write fence.

- **Owns:** publication/anchoring and sizing packages, remote mutation adapters, and related job/API handlers.
- **Gate:** Fake remotes cover left/right anchors, renames and incomplete hunks, file-level fallback versus blocked publication, a moved revision, stale size-policy revisions, and preservation of unrelated labels. Test a crash before publication enqueue would normally be acknowledged and a retry after a remote post succeeded but local persistence failed. Local resolution makes no remote request; a blocked publish is visible with a reason. Size jobs still run while a long review is active. With the fence closed, none of publishing, sizing, or MR state changes reaches the remote API.

### S7 — React dashboard without Inertia

Port the former `resources/js/` into `web/` while leaving the Laravel assets alone during S7. Replace `createInertiaApp`, Inertia links/forms/page props, and `Head` with React Router, normal forms or buttons, JSON loading states and errors, and page titles. Keep same-origin cookie sessions, CSRF, intended navigation on login, URL-based filters, pagination, local display time zone, and execution-log polling. Cover dashboard, sources, projects, providers, size policies, merge requests, reviews, jobs, and sync logs. Link River UI rather than rebuilding its queue admin; keep review-specific status and controls in the app.

- **Owns:** `web/` React/Vite frontend, static-serving integration, browser tests.
- **Gate:** From `web/`, run `npm ci`, `npm run build`, and `npm run test:e2e` (Playwright against the Go stack). Check direct navigation/refresh, login and validation errors, setting up an integration without exposing secrets, firing and cancelling a review, reading logs, and reaching River UI as staff. No `@inertiajs/*`, Laravel Vite plugin, or Blade dependency remains in the Go frontend.

### S8 — Original release, cutover, and cleanup sequence

Land S8 in order after S7. **S8a** owns the Go release candidate: packaging, CI, operator commands, backup and restore, monitoring, and disposable Compose and handoff rehearsals. It exits after the local release checks below pass; record each rehearsal result. **S8b** owns production approval: real signed GitHub and GitLab deliveries, a review and publication on a disposable upstream diff, disposable-repository OpenCode smoke, and promotion of Go Compose to the default after parity and release approval. **S8c** owns the live handoff, rollback window, and retirement. It depends on S8b and exits only after the live handoff is verified and the seven-day rollback window has ended. Keep the previous Laravel runtime and CI available through that window. The following gates apply across these changesets.

Build lean web and worker images, promote the Go Compose deployment to the default, and rewrite startup, staff provisioning, secret setup, backup/restore, and monitoring docs. Keep TLS at the deployment ingress, bind Gin to loopback or an internal network, configure only known trusted proxies, and keep PostgreSQL off the public network. Document manual sync, reconciliation, relabel, and queue pause/resume commands. Verify PostgreSQL restore with the encryption key, volume permissions, graceful worker shutdown, queue alerts, and CI with real PostgreSQL plus browser tests. Rehearse a signed webhook through a disposable upstream project on both providers, then review and publish once on a test diff. Retire the PHP/MySQL/Redis runtime and CI only after the Go release passes; retain historical references in Git.

- **Cutover:** Deploy fresh Go storage with the write fence closed. Provision staff, recreate sources/providers/projects, rebuild caches, and run initial sync with automatic review/publishing off. Record a UTC handoff watermark before stopping Laravel's webhook intake. Freeze Laravel write actions and schedules, drain approved pending work or record it as abandoned, and verify no Laravel writer remains. Repoint GitHub/GitLab webhooks to new source IDs, update secrets, and smoke-test acceptance. From the watermark through confirmed Go intake, replay a bounded, paginated all-state MR window with timestamp overlap (or verify upstream redelivery for the whole gap); refresh affected discussions. Do not open the fence until the replay is complete. Enable project automation and queue an intentional size backfill after validation.
- **Rollback:** Keep the previous Laravel image/revision, database and queue volumes, and webhook configuration available for a seven-day rollback window. Close the Go write fence, freeze mutations, intake, and schedules, and drain approved work or record abandoned jobs. Verify all Go writers have stopped before restoring Laravel routing, webhook targets/secrets, and schedules. Replay the handoff by the same watermark rule and inspect pending legacy jobs before restarting them. New Go records are not mirrored; preserve the Go database for inspection. Comments already posted upstream are not undone by switching stacks.
- **Gate:** Fresh Compose startup, backup/restore drill, and parity matrix pass. The packaged worker completes a fake review taking over a minute and recovers scheduled work after restart without duplicate fan-out. Rehearse cutover and rollback with pending jobs, a request opened and closed entirely in the handoff gap, and a discussion update. No required PHP, Node runtime, MySQL, Redis, Horizon, or Inertia remains in the production Go stack.

#### Release verification record

- **S7:** The React dashboard ran through the Go HTTP server, PostgreSQL, and River in Chromium. The browser run covered intended URLs, sign-in, secret-safe setup, project/provider binding, size policy validation, review cancellation and execution logs, and staff River UI access.
- **S8a local:** Fresh Compose migration, direct dashboard loading, readiness, both queue probes, and cache ownership (`10001:10001`, mode `0700`) passed. The due-job query detected a paused queue and cleared after resume. A custom-format dump restored into an empty database with its namespace intact; staff signed in again and the worker decrypted the restored model credential to complete a 63-second HTTPS review during SIGTERM shutdown. The persisted pause survived restart, and the pending filtered review ran exactly once after resuming. The route and operator parity checks ran locally against the Go fixture/race and browser suites and the unchanged Laravel suite (34 tests with disposable MySQL and Redis).
- **Handoff rehearsal:** Local Go fixtures replayed a request opened and closed inside the UTC gap and ingested a signed discussion redelivery on the closed request with the write fence closed. An isolated Laravel rollback fixture reprocessed signed close and discussion deliveries, deduplicated them, and left an unrelated pending legacy job untouched. These rehearsals used fake upstream endpoints.
- **S8b OpenCode smoke:** The packaged OpenCode v2.4.5 binary completed a review of two pinned commits from a disposable bare Git cache. The fixture model received the Git diff over verified HTTPS through the Go gateway.
- **Fresh default Compose:** With Laravel removed from the repository, the default Compose file built and started Go against new PostgreSQL and repository-cache volumes. Both health checks, dashboard serving, staff creation, the initially closed write fence, and both queue probes passed. The Chromium staff workflow also passed.
- **Environment checks outstanding:** GitHub-hosted CI, real provider webhooks and upstream review/publication, and deployment alert delivery were not verified locally. The fresh-install decision superseded the original live handoff and rollback sequence.

**Change control:** If a step needs splitting, update its ownership, dependencies, and exit gate in this file before starting the follow-up. Do not waive a parity or cutover gate by moving it to undocumented follow-up work.
