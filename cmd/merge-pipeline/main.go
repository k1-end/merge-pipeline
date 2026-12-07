package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/k1-end/merge-pipeline/internal/ai"
	"github.com/k1-end/merge-pipeline/internal/gitcatalog"
	"github.com/k1-end/merge-pipeline/internal/gitremote"
	"github.com/k1-end/merge-pipeline/internal/gitsync"
	"github.com/k1-end/merge-pipeline/internal/platform/database"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/jobs"
	"github.com/k1-end/merge-pipeline/internal/platform/secrets"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
	"github.com/k1-end/merge-pipeline/internal/queueui"
	"github.com/k1-end/merge-pipeline/internal/repocache"
	"github.com/k1-end/merge-pipeline/internal/reviews"
	"github.com/k1-end/merge-pipeline/internal/sizelabels"
	"github.com/k1-end/merge-pipeline/internal/staff"
)

const usage = "Usage: merge-pipeline <web|worker|migrate|queue-probe|queue status/pause/resume QUEUE|staff create|sync [--stale]|reconcile [PROJECT_ID] [--dry-run]|replay --from UTC --through UTC|prune-webhooks|size-backfill [--force]|write-fence status/open/close>"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, logger); err != nil {
		stop()
		logger.Error("merge-pipeline failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, in io.Reader, out io.Writer, logger *slog.Logger) error {
	if len(args) == 1 && (args[0] == "help" || args[0] == "--help" || args[0] == "-h") {
		_, err := fmt.Fprintln(out, usage)
		return err
	}
	if len(args) == 0 {
		return errors.New(usage)
	}
	command := args[0]
	switch command {
	case "web", "worker", "migrate", "queue-probe", "prune-webhooks":
		if len(args) != 1 {
			return errors.New(usage)
		}
	case "staff", "sync", "reconcile", "replay":
	case "queue":
		if len(args) != 3 || (args[1] != "status" && args[1] != "pause" && args[1] != "resume") ||
			(args[2] != jobs.DefaultQueue && args[2] != jobs.SizeQueue) {
			return errors.New(usage)
		}
	case "size-backfill":
		if len(args) > 2 || (len(args) == 2 && args[1] != "--force") {
			return errors.New(usage)
		}
	case "write-fence":
		if len(args) != 2 || (args[1] != "status" && args[1] != "open" && args[1] != "close") {
			return errors.New(usage)
		}
	default:
		return errors.New(usage)
	}
	dsn := os.Getenv("MERGE_PIPELINE_DATABASE_URL")
	if dsn == "" && os.Getenv("PGHOST") == "" {
		return errors.New("configure PostgreSQL with MERGE_PIPELINE_DATABASE_URL or PGHOST and PG* variables")
	}
	pool, err := database.Open(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()

	var catalog *gitcatalog.Catalog
	var gitSync *gitsync.Service
	var aiProviders *ai.Service
	var reviewService *reviews.Service
	var repositoryCache *repocache.Service
	var sizeLabels *sizelabels.Service
	if command == "web" || command == "worker" || command == "reconcile" || command == "replay" {
		box, err := secrets.New(os.Getenv("MERGE_PIPELINE_ENCRYPTION_KEY"))
		if err != nil {
			return err
		}
		transport, err := gitremote.NewTransport(os.Getenv("MERGE_PIPELINE_GIT_PRIVATE_ENDPOINTS"))
		if err != nil {
			return err
		}
		catalog = gitcatalog.New(pool, box, transport)
		sizeLabels = sizelabels.New(pool, catalog)
		enqueuer, err := jobs.NewClient(pool, nil, logger)
		if err != nil {
			return err
		}
		gitSync = gitsync.New(pool, catalog, reviews.AutomaticIntent(enqueuer))
		if command == "web" || command == "worker" {
			aiTransport, err := gitremote.NewTransport(os.Getenv("MERGE_PIPELINE_AI_PRIVATE_ENDPOINTS"))
			if err != nil {
				return errors.New("MERGE_PIPELINE_AI_PRIVATE_ENDPOINTS must contain HTTPS origin=CIDR entries")
			}
			budget := 10.0
			if value := os.Getenv("MERGE_PIPELINE_REVIEW_BUDGET_USD"); value != "" {
				budget, err = strconv.ParseFloat(value, 64)
				if err != nil || math.IsNaN(budget) || math.IsInf(budget, 0) || budget < 0 {
					return errors.New("MERGE_PIPELINE_REVIEW_BUDGET_USD must be a nonnegative finite number")
				}
			}
			aiProviders = ai.New(pool, box, aiTransport, budget)
			reviewService = reviews.New(pool, aiProviders, catalog, reviews.PublicationIntent(enqueuer))
			cacheDir := os.Getenv("MERGE_PIPELINE_REPOSITORY_CACHE")
			if cacheDir == "" {
				cacheDir = "/home/merge-pipeline/repository-cache"
			}
			repositoryCache = repocache.New(pool, catalog, cacheDir)
			if err := aiProviders.ConfigureOpenCode(os.Getenv("MERGE_PIPELINE_OPENCODE_BINARY"), os.Getenv("MERGE_PIPELINE_OPENCODE_ENDPOINTS"), os.Getenv("MERGE_PIPELINE_OPENCODE_PROFILES"), repositoryCache); err != nil {
				return err
			}
		}
	}

	switch command {
	case "web":
		if os.Getenv("GIN_MODE") == "" {
			gin.SetMode(gin.ReleaseMode)
		}
		addr := os.Getenv("MERGE_PIPELINE_HTTP_ADDR")
		if addr == "" {
			addr = "127.0.0.1:8080"
		}
		secureCookies := true
		if value := os.Getenv("MERGE_PIPELINE_SECURE_COOKIES"); value != "" {
			secureCookies, err = strconv.ParseBool(value)
			if err != nil {
				return errors.New("MERGE_PIPELINE_SECURE_COOKIES must be true or false")
			}
		}
		client, err := jobs.NewClient(pool, nil, logger)
		if err != nil {
			return err
		}
		uiCtx, stopUI := context.WithCancel(ctx)
		defer stopUI()
		ui, err := queueui.Start(uiCtx, client, logger)
		if err != nil {
			return fmt.Errorf("configure River UI: %w", err)
		}
		router := web.NewRouter(database.Readiness(pool))
		if raw := os.Getenv("MERGE_PIPELINE_TRUSTED_PROXIES"); raw != "" {
			proxies := strings.Split(raw, ",")
			for i := range proxies {
				proxies[i] = strings.TrimSpace(proxies[i])
			}
			if err := router.SetTrustedProxies(proxies); err != nil {
				return errors.New("MERGE_PIPELINE_TRUSTED_PROXIES must contain explicit IP addresses or CIDRs")
			}
		}
		auth := staff.New(pool, secureCookies, logger)
		queueui.Mount(router, auth, ui)
		api := auth.Register(router)
		catalog.Register(api, client)
		aiProviders.Register(api, client)
		reviewService.Register(api, client)
		repositoryCache.Register(api, client)
		gitSync.Register(api, client)
		sizeLabels.Register(api, client)
		gitSync.RegisterWebhooks(router, client)
		if directory := os.Getenv("MERGE_PIPELINE_WEB_DIST"); directory != "" {
			if err := web.MountDashboard(router, directory); err != nil {
				return err
			}
		}
		logger.Info("starting HTTP server", "address", addr)
		return web.Run(ctx, addr, router)
	case "worker":
		workers := jobs.NewWorkers()
		catalog.RegisterWorkers(workers, gitsync.EnqueueDiscovered)
		gitSync.RegisterWorkers(workers)
		aiProviders.RegisterWorkers(workers)
		reviewService.RegisterWorkers(workers)
		repositoryCache.RegisterWorkers(workers)
		sizeLabels.RegisterWorkers(workers)
		client, err := jobs.NewClient(pool, workers, logger)
		if err != nil {
			return err
		}
		gitsync.RegisterSchedule(client)
		reviews.RegisterSchedule(client)
		sizelabels.RegisterSchedule(client)
		return jobs.Run(ctx, client)
	case "size-backfill":
		client, err := jobs.NewClient(pool, nil, logger)
		if err != nil {
			return err
		}
		id, err := sizelabels.New(pool, nil).EnqueueBackfill(ctx, client, len(args) == 2)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(map[string]string{"job_id": strconv.FormatInt(id, 10)})
	case "sync", "reconcile", "replay", "prune-webhooks":
		return runSyncCommand(ctx, pool, gitSync, args, out, logger)
	case "migrate":
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		if err := database.Migrate(ctx, pool); err != nil {
			return err
		}
		_, err := fmt.Fprintln(out, "App and River schemas are up to date.")
		return err
	case "queue-probe":
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		client, err := jobs.NewClient(pool, nil, logger)
		if err != nil {
			return err
		}
		var ids []int64
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			var err error
			ids, err = jobs.InsertProbes(ctx, client, tx)
			return err
		}); err != nil {
			return fmt.Errorf("enqueue probes: %w", err)
		}
		return json.NewEncoder(out).Encode(struct {
			JobIDs []int64 `json:"job_ids"`
		}{JobIDs: ids})
	case "staff":
		return runStaff(ctx, staff.New(pool, true, logger), args[1:], in, out)
	case "queue":
		return runQueueCommand(ctx, pool, args[1:], out, logger)
	case "write-fence":
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		q := dbsql.New(pool)
		if args[1] != "status" {
			if err := q.SetUpstreamWriteFence(ctx, args[1] == "open"); err != nil {
				return errors.New("The upstream write fence could not be changed.")
			}
		}
		row, err := q.GetInstallation(ctx)
		if err != nil {
			return errors.New("The upstream write fence could not be read.")
		}
		return json.NewEncoder(out).Encode(map[string]bool{"upstream_writes_enabled": row.UpstreamWritesEnabled})
	default:
		return errors.New(usage)
	}
}
