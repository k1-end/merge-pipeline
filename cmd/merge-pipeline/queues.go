package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/k1-end/merge-pipeline/internal/platform/jobs"
	"github.com/riverqueue/river/rivertype"
)

func runQueueCommand(ctx context.Context, pool *pgxpool.Pool, args []string, out io.Writer, logger *slog.Logger) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client, err := jobs.NewClient(pool, nil, logger)
	if err != nil {
		return err
	}
	action, name := args[0], args[1]
	switch action {
	case "pause":
		err = client.QueuePause(ctx, name, nil)
	case "resume":
		err = client.QueueResume(ctx, name, nil)
	}
	if err != nil {
		return errors.New("Could not change the queue state.")
	}
	queue, err := client.QueueGet(ctx, name)
	paused := false
	switch {
	case errors.Is(err, rivertype.ErrNotFound):
		// A configured queue appears once River starts or pauses it.
	case err != nil:
		return errors.New("Could not read the queue state.")
	default:
		paused = queue.PausedAt != nil
	}
	return json.NewEncoder(out).Encode(struct {
		Queue  string `json:"queue"`
		Paused bool   `json:"paused"`
	}{Queue: name, Paused: paused})
}
