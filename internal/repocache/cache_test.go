package repocache

import (
	"context"
	"encoding/base64"
	"encoding/pem"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/k1-end/merge-pipeline/internal/gitremote"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
)

func TestRepositoryCacheCloneAndPinnedDiff(t *testing.T) {
	src := filepath.Join(t.TempDir(), "team", "review.git")
	if err := os.MkdirAll(src, 0700); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = src
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	run("init", "--initial-branch=main", "--template=")
	run("config", "user.name", "Fixture")
	run("config", "user.email", "fixture@example.test")
	commit := func(text string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(src, "file.txt"), []byte(text+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		run("add", "file.txt")
		run("commit", "-m", "Fixture change")
		return run("rev-parse", "HEAD")
	}
	base := commit("first")
	const token = "fixture-cache-token"
	var requests atomic.Int32
	var mode atomic.Int32
	backend := &cgi.Handler{Path: filepath.Join(run("--exec-path"), "git-http-backend"),
		Env: []string{"GIT_PROJECT_ROOT=" + filepath.Dir(filepath.Dir(src)), "GIT_HTTP_EXPORT_ALL=1"}}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if !strings.HasPrefix(r.URL.Path, "/team/review.git/") {
			t.Error("Git requested an unapproved path")
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token)) {
			t.Error("Git did not authenticate to the configured repository")
			http.Error(w, "ignored", http.StatusUnauthorized)
			return
		}
		switch mode.Load() {
		case 1:
			http.Redirect(w, r, "/not-approved", http.StatusTemporaryRedirect)
		case 2:
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
				t.Error("Git did not cancel its HTTP request")
			}
		default:
			backend.ServeHTTP(w, r)
		}
	}))
	defer server.Close()
	cert := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", cert)
	remoteTransport, err := gitremote.NewTransport(server.URL + "=127.0.0.1/32")
	if err != nil {
		t.Fatal(err)
	}
	remote, err := remoteTransport.Client("github", server.URL+"/api/v3", token)
	if err != nil {
		t.Fatal(err)
	}
	project := dbsql.GitProject{ID: 4, FullName: "team/review", CloneUrl: server.URL + "/team/review.git"}
	cacheDir := filepath.Join(t.TempDir(), "cache")
	s := New(nil, nil, cacheDir)
	if err := s.refresh(t.Context(), project, remote); err != nil {
		t.Fatal(err)
	}
	second := commit("second")
	commit("third")
	got, err := s.pinnedDiff(t.Context(), project, dbsql.GitRevision{BaseSha: base, HeadSha: second}, remote)
	if err != nil || !strings.Contains(got, "+second") || strings.Contains(got, "third") {
		t.Fatalf("diff = %q, %v", got, err)
	}
	cacheInfo, err := os.Stat(cacheDir)
	if err != nil || cacheInfo.Mode().Perm() != 0700 {
		t.Fatalf("cache permissions: %v: %v", cacheInfo, err)
	}
	config, err := os.ReadFile(filepath.Join(cacheDir, "project-4.git", "config"))
	if err != nil || strings.Contains(string(config), token) || strings.Contains(strings.ToLower(string(config)), "extraheader") {
		t.Fatal("Git credentials were stored in the cache")
	}
	before := requests.Load()
	other := project
	other.CloneUrl = server.URL + "/team/other.git"
	if err := s.refresh(t.Context(), other, remote); err == nil || requests.Load() != before {
		t.Fatalf("wrong clone path: %v", err)
	}
	mode.Store(1)
	if err := s.refresh(t.Context(), project, remote); err == nil || requests.Load() != before+1 {
		t.Fatalf("redirect handling: %v", err)
	}
	mode.Store(2)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := s.refresh(ctx, project, remote); err == nil || ctx.Err() == nil {
		t.Fatalf("cancelled fetch: %v", err)
	}
}
