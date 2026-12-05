//go:build integration

package integration_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/k1-end/merge-pipeline/internal/platform/database"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/jobs"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

func TestDatabaseMigrationsReadinessAndWorker(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	t.Cleanup(cancel)
	pool := newDatabase(t, ctx)
	router := web.NewRouter(database.Readiness(pool))
	assertStatus := func(path string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil))
		if w.Code != want {
			t.Fatalf("GET %s = %d %s, want %d", path, w.Code, w.Body, want)
		}
	}
	assertStatus("/health/live", http.StatusOK)
	assertStatus("/health/ready", http.StatusServiceUnavailable)

	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate empty database: %v", err)
	}
	q := dbsql.New(pool)
	before, err := q.GetInstallation(ctx)
	if err != nil || !before.Namespace.Valid || before.UpstreamWritesEnabled {
		t.Fatalf("expected installation namespace and closed fence; got %+v, %v", before, err)
	}
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatalf("rerun migrations: %v", err)
	}
	after, err := q.GetInstallation(ctx)
	if err != nil || before != after {
		t.Fatalf("migration rerun changed installation: %+v, %v", after, err)
	}
	assertStatus("/health/ready", http.StatusOK)

	client, err := jobs.NewClient(pool, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := jobs.NewClient(pool, jobs.NewWorkers(), nil)
	if err != nil {
		t.Fatal(err)
	}
	events, unsubscribe := worker.Subscribe(river.EventKindJobCompleted, river.EventKindJobFailed)
	defer unsubscribe()
	if err := worker.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := worker.Stop(stopCtx); err != nil {
			t.Errorf("stop worker: %v", err)
		}
	}()

	rolledBack := enqueueProbes(t, ctx, pool, client, false)
	for _, id := range rolledBack {
		if _, err := client.JobGet(ctx, id); !errors.Is(err, rivertype.ErrNotFound) {
			t.Fatalf("rolled back job %d: expected not found, got %v", id, err)
		}
	}
	committed := enqueueProbes(t, ctx, pool, client, true)
	want := map[int64]string{committed[0]: jobs.DefaultQueue, committed[1]: jobs.SizeQueue}
	for len(want) > 0 {
		select {
		case event, ok := <-events:
			if !ok {
				t.Fatal("worker event stream closed")
			}
			if event.Kind != river.EventKindJobCompleted || want[event.Job.ID] != event.Job.Queue {
				t.Fatalf("unexpected event: %s for job %d on %s", event.Kind, event.Job.ID, event.Job.Queue)
			}
			job, err := client.JobGet(ctx, event.Job.ID)
			if err != nil || job.State != rivertype.JobStateCompleted || job.MaxAttempts != 3 || job.Attempt != 1 {
				t.Fatalf("unexpected persisted job: %+v, %v", job, err)
			}
			delete(want, job.ID)
		case <-ctx.Done():
			t.Fatalf("worker did not complete jobs on each queue: %v", want)
		}
	}
}

func TestReadinessWithUnavailablePostgres(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool := newDatabase(t, ctx)
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	router := web.NewRouter(database.Readiness(pool))
	check := func(path string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil))
		if w.Code != want {
			t.Fatalf("GET %s = %d %s, want %d", path, w.Code, w.Body, want)
		}
	}
	check("/health/ready", http.StatusOK)
	// Remove access at PostgreSQL, not in the handler or the pool. The
	// maintenance connection can still reclaim the fixture afterwards.
	admin, err := pgx.Connect(ctx, testURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(context.Background())
	name := pool.Config().ConnConfig.Database
	if _, err := admin.Exec(ctx, "ALTER DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH ALLOW_CONNECTIONS false"); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "SELECT pg_terminate_backend(pid, 5000) FROM pg_stat_activity WHERE datname = $1", name); err != nil {
		t.Fatal(err)
	}
	check("/health/ready", http.StatusServiceUnavailable)
	check("/health/live", http.StatusOK)
}

func enqueueProbes(t *testing.T, ctx context.Context, pool *pgxpool.Pool, client *river.Client[pgx.Tx], commit bool) []int64 {
	t.Helper()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	ids, err := jobs.InsertProbes(ctx, client, tx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 {
		t.Fatalf("got %d probe IDs, want 2", len(ids))
	}
	// A worker connection cannot see uncommitted jobs.
	for _, id := range ids {
		if _, err := client.JobGet(ctx, id); !errors.Is(err, rivertype.ErrNotFound) {
			t.Fatalf("uncommitted job %d is visible: %v", id, err)
		}
	}
	if commit {
		err = tx.Commit(ctx)
	} else {
		err = tx.Rollback(ctx)
	}
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

func testURL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("GO_TEST_DATABASE_URL")
	if url == "" {
		t.Fatal("set GO_TEST_DATABASE_URL to a disposable PostgreSQL server with CREATEDB privileges")
	}
	return url
}

func newDatabase(t *testing.T, ctx context.Context) *pgxpool.Pool {
	t.Helper()
	url := testURL(t)
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	var name string
	if err := admin.QueryRow(ctx, "SELECT 'mp_test_' || replace(gen_random_uuid()::text, '-', '')").Scan(&name); err != nil {
		t.Fatal(err)
	}
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident+" TEMPLATE template0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP DATABASE "+ident+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}
