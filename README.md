# Merge Pipeline

Merge Pipeline is a Laravel 13 application for importing and reviewing merge requests from GitHub and GitLab, including self-hosted GitLab. Staff use the dashboard to manage projects and providers, trigger review and sync jobs, check execution logs, and publish inline findings. MySQL stores application data; Redis backs the queue, cache, and sessions.

The [Go release candidate](docs/go-development.md) runs alongside Laravel with fresh PostgreSQL and a separate Compose project. See the [Go release and handoff runbook](docs/go-release.md) for the verification gates and rollout sequence.

## Start with Docker Compose

Requires Docker Compose 2.24.4+ and a Linux host. The Compose file mounts the host's `/etc/localtime` and `/etc/timezone` read-only. Set `TIME_ZONE` to override the dashboard display zone; data and scheduled jobs remain on UTC.

1. Copy `.env.example` to `.env`. Set fresh values for `DB_PASSWORD` and `DB_ROOT_PASSWORD`. Generate an application key with `php -r 'echo "base64:".base64_encode(random_bytes(32)).PHP_EOL;'` and set `APP_KEY` to the result.
2. Run the database migration and create a staff login:

   ```sh
   docker compose run --rm --build web php artisan migrate
   docker compose run --rm web php artisan pipeline:staff admin@example.com "Pipeline Admin"
   docker compose up -d --build
   ```

3. Open <http://localhost:8000/dashboard/>. Add a source with its API URL, token, and webhook secret. Use **Discover projects** on the source or **Add project** on the Projects page. Configure a default AI provider or assign one per project.

For an HTTPS deployment, set `APP_ENV=production`, `APP_DEBUG=false`, `APP_URL` to the public URL, and `SESSION_SECURE_COOKIE=true`. Use `docker compose -f compose.yaml -f compose.production.yaml` for the production commands; the override serves PHP-FPM through Nginx on loopback for a TLS-terminating ingress. Back up the database and keep `APP_KEY` secure: source tokens, webhook secrets and provider API keys are encrypted with it.

This port uses a **fresh database and Redis namespace**. It does not import Django users, Fernet credentials, historical reviews, or Celery jobs. Do not run the Laravel migrations against a Django database or mount its data volumes in the Laravel stack. The original Django design and test evidence are retained in `PLAN.md`, `docs/testing/`, and `.github/tdd/` for reference.

## Integrations

- **Git webhooks:** use `/webhooks/github/{source_id}/` for pull request and discussion events, or `/webhooks/gitlab/{source_id}/` for merge request and note events. GitHub signs the raw body with HMAC-SHA256; GitLab uses its secret-token header. Polling and reconciliation cover missed events.
- **AI reviews:** Anthropic and OpenAI-compatible providers use HTTP. OpenCode uses 2.3+ and a model in `provider/model` format. See [Configure OpenCode](#configure-opencode) for panel and worker setups.
- **Publishing:** automatic reviewing and automatic inline publishing are separate opt-in project settings. Publishing refuses stale diffs, recovers already-posted comments by marker, and records a reason when a finding cannot be anchored. The dashboard can resolve a finding locally without changing remote discussion state. See [inline review comments](docs/inline-review-comments.md).
- **Size labels:** a dedicated `size-labeling` worker replaces only `size/*` labels. Staff can change the XS–XL thresholds and queue relabels from the dashboard.

### Configure OpenCode

Under **AI providers**, add a provider of type `opencode`. Enter the model as `provider/model`, then choose either **OpenAI Responses API** or **OpenAI Chat Completions API** under **OpenCode settings**. Enter the approved HTTPS API base URL, API key, and any required `X-` gateway headers as a JSON object. Reasoning effort is optional. Saved keys and headers are encrypted and not displayed; changing the endpoint requires a new key and does not carry over saved headers.

Panel configuration is limited to deployment-approved destinations. It defaults to `https://api.openai.com/v1`. To trust a custom gateway, set `OPENCODE_ALLOWED_ENDPOINTS` to a comma-separated list of exact HTTPS base URLs in the deployment `.env` and apply the Compose environment change. Only allow gateways that can receive the reviewed code and credentials. No restart is needed for subsequent edits made in the panel.

Save the provider and click **Test connection** on its edit page. The worker sends a short prompt with no repository data. Refresh the page to see the result. Then assign the provider to a project or mark it as the default, and use **Clone cache** on the project before running a review.

For OAuth or other providers that require a configuration on disk, choose **Use existing worker configuration**. Use the worker's dedicated OpenCode data/config (for example, `docker compose run --rm worker opencode --standalone auth login`); don't mount a developer home. Both modes use the deployment's review agent and attach a pinned diff from a separate scratch directory. The agent does not execute tools or load configuration from the reviewed repository.

## Local development and verification

With PHP 8.5, Composer, Node.js 24, Git, MySQL and Redis, point `.env` at your local services, run `composer install`, `npm ci`, and `npm run build`, and generate `APP_KEY` with `php artisan key:generate`. Use `npm run dev` while editing the React admin panel for live asset updates. Docker builds the frontend assets automatically.

Then run `php artisan migrate`, create a staff user, and start the web and background processes:

```sh
php artisan serve
php artisan horizon
php artisan schedule:work
```

The scheduler polls every 15 minutes. `php artisan pipeline:sync` queues an immediate poll; `php artisan pipeline:reconcile --dry-run` reports locally active requests that have closed upstream. The staff-only `/horizon` dashboard monitors both Redis queues. One Horizon instance gives `default` and `size-labeling` a dedicated worker each.

When upgrading an existing deployment, let the old queue workers stop gracefully before starting Horizon, and retire the old `size-labeling-worker` container. Keep the existing Redis connection and prefix so queued jobs stay available.

```sh
composer test               # PHPUnit with SQLite, fake external providers
vendor/bin/pint --test      # PHP formatting
composer audit              # Dependency advisories
```

CI also runs the suite against MySQL and tests real Redis dispatch/consumption. To run that locally, set the `DB_*` and `REDIS_*` variables in your command environment and set `RUN_REDIS_TESTS=1`. Use a disposable MySQL database ending in `_test` or `_testing`: the suite recreates its schema.
