//go:build browser

package main

import (
	"context"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/k1-end/merge-pipeline/internal/platform/database"
	"github.com/k1-end/merge-pipeline/internal/staff"
)

func TestDashboardBrowser(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dsn := browserDatabase(t, ctx)
	pool, err := database.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := database.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := staff.New(pool, false, slog.Default()).Create(ctx, "staff@example.test", "Browser Staff", []byte("browser-only-password")); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
  INSERT INTO git_sources (name,source_type,base_url,sync_enabled) VALUES ('Fixture Git','github','https://api.github.com',false);
  INSERT INTO git_projects (source_id,external_id,name,full_name) VALUES (1,99,'Fixture project','team/fixture');
  INSERT INTO git_merge_requests (project_id,external_id,external_iid,title,description,state,author_username,source_branch,target_branch,web_url,opened_at,external_updated_at)
  VALUES (1,100,9,'Validate configuration','Fixture description','opened','dev','topic','main','https://github.com/team/fixture/pull/9',now(),now());
  INSERT INTO git_revisions (merge_request_id,base_sha,start_sha,head_sha) VALUES (1,repeat('1',40),'',repeat('2',40));
  UPDATE git_merge_requests SET current_revision_id=1;
  INSERT INTO git_revision_changes (revision_id,file_path,old_path,change_type,diff)
  VALUES (1,'settings.go','settings.go','modified',E'@@ -1 +1 @@\n-old\n+new\n');`); err != nil {
		t.Fatal(err)
	}

	modelCalled := make(chan struct{}, 1)
	modelCancelled := make(chan struct{}, 1)
	stopModel := make(chan struct{})
	model := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer browser-only-ai-key" {
			http.Error(w, "unexpected fixture request", http.StatusBadRequest)
			return
		}
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Error("read fixture model request:", err)
			return
		}
		select {
		case modelCalled <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
			select {
			case modelCancelled <- struct{}{}:
			default:
			}
		case <-stopModel:
		}
	}))
	defer model.Close()
	defer close(stopModel)
	tmp := t.TempDir()
	ca := filepath.Join(tmp, "model-ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: model.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(tmp, "merge-pipeline")
	build := exec.CommandContext(ctx, "go", "build", "-o", bin, "./cmd/merge-pipeline")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build Go stack: %v\n%s", err, out)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MERGE_PIPELINE_DATABASE_URL", dsn)
	t.Setenv("MERGE_PIPELINE_HTTP_ADDR", addr)
	t.Setenv("MERGE_PIPELINE_WEB_DIST", filepath.Join(root, "web", "dist"))
	t.Setenv("MERGE_PIPELINE_ENCRYPTION_KEY", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	t.Setenv("MERGE_PIPELINE_SECURE_COOKIES", "false")
	t.Setenv("MERGE_PIPELINE_AI_PRIVATE_ENDPOINTS", model.URL+"=127.0.0.1/32")
	t.Setenv("MERGE_PIPELINE_REPOSITORY_CACHE", filepath.Join(tmp, "cache"))
	t.Setenv("MERGE_PIPELINE_OPENCODE_PROFILES", "")
	t.Setenv("SSL_CERT_FILE", ca)
	t.Setenv("BROWSER_TEST_URL", "http://"+addr)
	t.Setenv("BROWSER_TEST_MODEL_URL", model.URL+"/v1")
	for _, name := range []string{"web", "worker"} {
		process := exec.Command(bin, name)
		process.Stdout, process.Stderr = os.Stdout, os.Stderr
		if err := process.Start(); err != nil {
			t.Fatal(err)
		}
		defer stopBrowserProcess(t, process)
	}
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	probe := &http.Client{Timeout: time.Second}
ready:
	for {
		select {
		case <-deadline.C:
			t.Fatal("Go web did not become ready")
		case <-ticker.C:
			response, err := probe.Get("http://" + addr + "/health/ready")
			if err != nil {
				continue
			}
			io.Copy(io.Discard, response.Body)
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				break ready
			}
		}
	}
	browser := exec.CommandContext(ctx, "./node_modules/.bin/playwright", "test")
	browser.Dir = filepath.Join(root, "web")
	browser.Stdout, browser.Stderr = os.Stdout, os.Stderr
	if err := browser.Run(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-modelCalled:
	default:
		t.Fatal("worker did not contact the fixture model")
	}
	select {
	case <-modelCancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("cancelling the review did not close the model request")
	}
}

func browserDatabase(t *testing.T, ctx context.Context) string {
	t.Helper()
	original := os.Getenv("GO_TEST_DATABASE_URL")
	parsed, err := url.Parse(original)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") {
		t.Fatal("set GO_TEST_DATABASE_URL to a disposable PostgreSQL URL with CREATEDB privileges")
	}
	admin, err := pgx.Connect(ctx, original)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close(context.Background()) })
	var name string
	if err := admin.QueryRow(ctx, "SELECT 'mp_browser_' || replace(gen_random_uuid()::text, '-', '')").Scan(&name); err != nil {
		t.Fatal(err)
	}
	identifier := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+identifier+" TEMPLATE template0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP DATABASE "+identifier+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	parsed.Path, parsed.RawPath = "/"+name, ""
	return parsed.String()
}

func stopBrowserProcess(t *testing.T, process *exec.Cmd) {
	t.Helper()
	_ = process.Process.Signal(os.Interrupt)
	done := make(chan error, 1)
	go func() { done <- process.Wait() }()
	select {
	case err := <-done:
		if err != nil && !t.Failed() {
			t.Error(fmt.Errorf("stop %s: %w", process.Args[1], err))
		}
	case <-time.After(10 * time.Second):
		_ = process.Process.Kill()
		<-done
		t.Errorf("%s did not shut down", process.Args[1])
	}
}
