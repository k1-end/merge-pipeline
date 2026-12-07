# Merge Pipeline

Merge Pipeline imports and reviews GitHub pull requests and GitLab merge requests, including self-hosted GitLab. The Go application serves the React staff dashboard; PostgreSQL stores application data and backs the River job queues. Staff can manage integrations, trigger reviews, inspect jobs, and publish inline findings.

## Start fresh with Docker Compose

1. Copy `.env.example` to `.env`. If a previous checkout already has a `.env`, set it aside first. Set a new `MERGE_PIPELINE_GO_DB_PASSWORD` and generate a deployment encryption key with `openssl rand -base64 32` for `MERGE_PIPELINE_ENCRYPTION_KEY`. Keep the key with your deployment secrets; backups require the original key.
2. Start the application and create a staff login:

   ```sh
   docker compose up -d --build
   curl -fsS http://127.0.0.1:8080/health/ready
   docker compose exec web merge-pipeline staff create admin@example.com 'Pipeline Admin'
   ```

3. Open <http://127.0.0.1:8080/dashboard> and sign in. Add a Git source, discover or add a project, then configure an AI provider and assign it to the project or make it the default. Configure provider webhooks using the new source IDs and secrets.

Compose initializes PostgreSQL and River before starting the web and worker services. The default project is `merge-pipeline-go`; it does not import old data. If you previously used that project name for Go and want a completely fresh database and repository cache, set `COMPOSE_PROJECT_NAME` to a new name in `.env` before starting. New installations start with upstream writes fenced and project automation disabled.

## Reference

- [Development and integrations](docs/go-development.md): local builds, Git and AI settings, OpenCode, and checks.
- [Deployment and operations](docs/go-release.md): TLS ingress, queues, monitoring, backup, and restore.
- [Dashboard API](docs/api/v1/contract.md) and [inline review comments](docs/inline-review-comments.md).
