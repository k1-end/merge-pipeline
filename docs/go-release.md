# Deployment and operations

## Deploy a fresh installation

1. Follow the [quickstart](../README.md#start-fresh-with-docker-compose) with new credentials and empty PostgreSQL storage. Restrict `.env` to the operator and keep an independent copy of the encryption key in the deployment secret store. Web and worker need the same key.
2. Set `MERGE_PIPELINE_GO_SECURE_COOKIES=true` behind TLS. Terminate TLS at the deployment ingress and forward to the Go web port bound to loopback. If the ingress and application run on another private network, limit access to the ingress. `MERGE_PIPELINE_TRUSTED_PROXIES` accepts comma-separated IP addresses or CIDRs; specify only the immediate known proxy network and configure the proxy to overwrite untrusted forwarded headers. The default trusts no proxy. Keep PostgreSQL unpublished. For an external PostgreSQL host, use pgx settings with verified TLS (`sslmode=verify-full` and a trusted CA).
3. Run `docker compose up -d --build`. `migrate` applies the app and River schemas before web or worker starts. Check `/health/live` and `/health/ready`, then provision staff with `docker compose exec web merge-pipeline staff create EMAIL NAME`. See [development and integrations](go-development.md) for private Git and AI HTTPS approvals, OpenCode, and cache configuration.
4. Confirm `docker compose exec web merge-pipeline write-fence status` reports that writes are disabled. Create sources, providers, and projects, then sync and build repository caches where needed. Configure webhook URLs with the new source IDs and secrets. Verify signed delivery and import from disposable upstream projects, then verify review and publication against a test diff in an isolated installation. Open the deployment fence and enable project automation only when those upstream writes are wanted.

## Operation and monitoring

Run the following through `exec worker` on the Go Compose deployment (the CLI uses the same PostgreSQL configuration):

```sh
merge-pipeline queue status default
merge-pipeline queue pause default
merge-pipeline queue resume default
merge-pipeline queue-probe
merge-pipeline sync [--stale]
merge-pipeline reconcile [PROJECT_ID] [--dry-run]
merge-pipeline size-backfill [--force]
merge-pipeline replay --from 2026-05-01T09:00:00Z --through 2026-05-01T10:00:00Z
```

Both `default` and `size-labeling` can be paused independently. Pausing prevents new job claims; it does not stop jobs that are already running. For shutdown, send SIGTERM and allow Compose's 16-minute worker grace period. Confirm all writers have exited before handing intake to another stack. A paused queue stays paused across restarts. Size policy revisions and the write-fence epoch invalidate stale queued writes; opening the fence does not revive them.

Monitor `/health/live` and `/health/ready` separately and alert on sustained readiness failure. Observe queue age/depth by queue, discarded jobs, webhook intake failures, worker restarts, and failed review/publication/sync results. Use the Jobs page and staff-only River UI to investigate; both queues should complete the jobs from `queue-probe`. A database monitor with read-only access can group `river_job` by `queue` and `state`. Use `scheduled_at <= now()` for due `available`, `retryable`, or `scheduled` jobs and `finalized_at` for recent discarded jobs. Alert on growing due-job age using the deployment's expected load, and treat a missed worker heartbeat or stale sync checkpoint as independent signals. Size labels have a 15-minute checkpoint; Git polling is 15 minutes, stale sweeps six hours, and webhook pruning daily.

Use this query as a starting point for a queue alert. Route paused-queue and stale-worker alerts separately; a deliberate pause can produce a large due-job age. Rehearse the alert with a paused queue and a `queue-probe`; resume the queue and verify the due backlog clears.

```sql
SELECT j.queue,
       count(*) AS due_jobs,
       extract(epoch FROM now() - min(j.scheduled_at)) AS oldest_due_seconds,
       q.paused_at IS NOT NULL AS paused
FROM river_job AS j
LEFT JOIN river_queue AS q ON q.name = j.queue
WHERE j.state IN ('available', 'retryable', 'scheduled') AND j.scheduled_at <= now()
GROUP BY j.queue, q.paused_at;
```

## Backup and restore rehearsal

Keep the PostgreSQL backup, its deployment encryption key, the image revision, and the ingress/webhook configuration available according to your retention policy. Protect the dump as application data. The repository cache is rebuildable. Preserve the installation namespace in the dump so retry marker lookup remains consistent after restore.

From the Go Compose project, write a PostgreSQL custom-format dump on a protected workstation:

```sh
umask 077
docker compose exec -T db \
  pg_dump -U merge_pipeline_go -d merge_pipeline_go -Fc --no-owner --no-acl > merge-pipeline-go.dump
```

Restore into an **empty database on an isolated PostgreSQL host or Compose project**, with web, worker, and ingress disabled. Use the PostgreSQL 18 `pg_restore` client and the target connection options from the secret store:

```sh
pg_restore --exit-on-error --single-transaction --no-owner --no-acl \
  --dbname=merge_pipeline_go_restore merge-pipeline-go.dump
merge-pipeline write-fence close
```

Run the fence command using the *restored* DSN. A backup may contain an open fence, scheduled jobs, pending writes, and active sessions. Before serving a restore rehearsal, revoke restored sessions (`DELETE FROM staff_session` in the isolated rehearsal database), provision a fresh session, and leave intake disconnected. Start API/worker with the original encryption key and verify readiness, staff login, installation namespace, and decryption by testing a known disposable source or model over verified TLS. Check cache volume ownership (`10001:10001`, mode `0700`), and run both queue probes. Reject restored jobs that should not run before deliberately opening restored queues.

## Recover missed upstream events

Record the UTC interval during which intake failed and use `merge-pipeline replay` with overlap through confirmed intake. Inspect failed imports and check affected requests and discussions. Use provider redelivery for discussion-only events on already closed requests that did not appear in replay. A fresh installation has no prior delivery IDs or review history; comments already published upstream remain there.
