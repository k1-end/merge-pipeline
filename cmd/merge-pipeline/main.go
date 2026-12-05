package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/k1-end/merge-pipeline/internal/platform/database"
	"github.com/k1-end/merge-pipeline/internal/platform/jobs"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
)

const usage = "Usage: merge-pipeline <web|worker|migrate|queue-probe>"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(ctx, os.Args[1:], os.Stdout, logger); err != nil {
		stop()
		logger.Error("merge-pipeline failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer, logger *slog.Logger) error {
	if len(args) == 1 && (args[0] == "help" || args[0] == "--help" || args[0] == "-h") {
		_, err := fmt.Fprintln(out, usage)
		return err
	}
	if len(args) != 1 {
		return errors.New(usage)
	}
	command := args[0]
	switch command {
	case "web", "worker", "migrate", "queue-probe":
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

	switch command {
	case "web":
		if os.Getenv("GIN_MODE") == "" {
			gin.SetMode(gin.ReleaseMode)
		}
		addr := os.Getenv("MERGE_PIPELINE_HTTP_ADDR")
		if addr == "" {
			addr = "127.0.0.1:8080"
		}
		logger.Info("starting HTTP server", "address", addr)
		return web.Run(ctx, addr, web.NewRouter(database.Readiness(pool)))
	case "worker":
		client, err := jobs.NewClient(pool, jobs.NewWorkers(), logger)
		if err != nil {
			return err
		}
		return jobs.Run(ctx, client)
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
	default:
		return errors.New(usage)
	}
}
