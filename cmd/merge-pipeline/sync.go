package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/k1-end/merge-pipeline/internal/gitsync"
	"github.com/k1-end/merge-pipeline/internal/platform/jobs"
)

func runSyncCommand(ctx context.Context, pool *pgxpool.Pool, sync *gitsync.Service, args []string, out io.Writer, logger *slog.Logger) error {
	encode := json.NewEncoder(out)
	switch args[0] {
	case "sync":
		if len(args) > 2 || (len(args) == 2 && args[1] != "--stale") {
			return errors.New("Usage: merge-pipeline sync [--stale]")
		}
		queue, err := jobs.NewClient(pool, nil, logger)
		if err != nil {
			return err
		}
		id, err := gitsync.EnqueueSync(ctx, queue, 0, len(args) == 2)
		if err != nil {
			return err
		}
		return encode.Encode(map[string]string{"job_id": strconv.FormatInt(id, 10)})
	case "reconcile":
		var id int64
		var dryRun bool
		for _, arg := range args[1:] {
			if arg == "--dry-run" && !dryRun {
				dryRun = true
				continue
			}
			v, err := strconv.ParseInt(arg, 10, 64)
			if id != 0 || v <= 0 || err != nil {
				return errors.New("Usage: merge-pipeline reconcile [PROJECT_ID] [--dry-run]")
			}
			id = v
		}
		result, err := sync.Reconcile(ctx, id, dryRun)
		return errors.Join(encode.Encode(result), err)
	case "replay":
		flags := flag.NewFlagSet("replay", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		from := flags.String("from", "", "UTC start")
		through := flags.String("through", "", "UTC end")
		if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
			return errors.New("Usage: merge-pipeline replay --from UTC --through UTC")
		}
		start, startErr := time.Parse(time.RFC3339, *from)
		end, endErr := time.Parse(time.RFC3339, *through)
		if startErr != nil || endErr != nil {
			return errors.New("replay requires RFC3339 timestamps for --from and --through")
		}
		result, err := sync.Replay(ctx, start.UTC(), end.UTC())
		return errors.Join(encode.Encode(result), err)
	default:
		deleted, err := gitsync.New(pool, nil, nil).Prune(ctx)
		if err != nil {
			return err
		}
		return encode.Encode(map[string]int64{"deleted": deleted})
	}
}
