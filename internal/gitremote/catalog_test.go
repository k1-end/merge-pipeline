package gitremote

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestGitProviderDiscovery(t *testing.T) {
	for _, provider := range []struct {
		name, prefix, route, filter, fixture string
	}{
		{"github", "/api/v3", "/user/repos", "sort=updated", `{"id":%d,"name":"repo","full_name":"team/repo","html_url":"https://github.example/team/repo","clone_url":"https://github.example/team/repo.git","default_branch":"trunk"}`},
		{"gitlab", "/gitlab/api/v4", "/projects", "membership=true", `{"id":%d,"name":"repo","path_with_namespace":"team/repo","web_url":"https://gitlab.example/team/repo","http_url_to_repo":"https://gitlab.example/team/repo.git","default_branch":"trunk"}`},
	} {
		t.Run(provider.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Header.Get("Authorization") != "Bearer fixture-token" || r.Method != http.MethodGet {
					t.Error("missing expected Git authentication or method")
				}
				if r.URL.Path == provider.prefix+"/user" {
					io.WriteString(w, `{"id":5}`)
					return
				}
				if r.URL.Path != provider.prefix+provider.route || !strings.Contains(r.URL.RawQuery, provider.filter) || r.URL.Query().Get("per_page") != "100" {
					t.Errorf("unexpected project request: %s", r.URL)
				}
				first, last := 1, 100
				switch r.URL.Query().Get("page") {
				case "1":
				case "2":
					first, last = 101, 101
				default:
					t.Error("unexpected page")
					http.Error(w, "unexpected page", http.StatusBadRequest)
					return
				}
				rows := make([]json.RawMessage, 0, last-first+1)
				for i := first; i <= last; i++ {
					rows = append(rows, json.RawMessage(fmt.Sprintf(provider.fixture, i)))
				}
				w.Header().Set("Link", `<https://unrelated.example/collect>; rel="next"`)
				json.NewEncoder(w).Encode(rows)
			}))
			defer server.Close()
			client := fixtureClient(t, provider.name, server, provider.prefix)
			if err := client.Test(t.Context()); err != nil {
				t.Fatal(err)
			}
			count := 0
			for project, err := range client.Projects(t.Context()) {
				if err != nil {
					t.Fatal(err)
				}
				count++
				if project.ID != int64(count) || project.FullName != "team/repo" || project.DefaultBranch != "trunk" || !strings.HasSuffix(project.CloneURL, "/repo.git") {
					t.Fatalf("unexpected project: %+v", project)
				}
			}
			if count != 101 || calls.Load() != 3 {
				t.Fatalf("got %d projects in %d calls, want 101 in 3", count, calls.Load())
			}
		})
	}
}

func TestGitTransportBoundsAndCredentialDestination(t *testing.T) {
	var hit atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit.Add(1)
		switch r.URL.Path {
		case "/redirect/user":
			http.Redirect(w, r, "/unexpected/user", http.StatusFound)
		case "/oversized/user":
			io.WriteString(w, strings.Repeat(" ", maxResponse+1))
		default:
			t.Error("unexpected credentialed request")
		}
	}))
	defer server.Close()
	blocked, err := NewTransport("")
	if err != nil {
		t.Fatal(err)
	}
	client, err := blocked.Client("github", server.URL, "fixture-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Test(t.Context()); err == nil || !strings.Contains(err.Error(), "unapproved address") || hit.Load() != 0 {
		t.Fatalf("unapproved destination not blocked before sending: %v", err)
	}
	approved, err := NewTransport(server.URL + "=127.0.0.1/32")
	if err != nil {
		t.Fatal(err)
	}
	client, err = approved.Client("github", server.URL, "fixture-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Test(t.Context()); err == nil || hit.Load() != 0 {
		t.Fatal("untrusted TLS endpoint received a request")
	}
	for prefix, message := range map[string]string{"/redirect": "HTTP 302", "/oversized": "oversized or invalid response"} {
		client := fixtureClient(t, "github", server, prefix)
		if err := client.Test(t.Context()); err == nil || !strings.Contains(err.Error(), message) {
			t.Fatalf("%s: expected %s; got %v", prefix, message, err)
		}
	}
	if got := hit.Load(); got != 2 {
		t.Fatalf("got %d requests, want two explicitly approved requests", got)
	}
}

func fixtureClient(t *testing.T, kind string, server *httptest.Server, prefix string) *Client {
	t.Helper()
	transport, err := NewTransport(server.URL + "=127.0.0.1/32")
	if err != nil {
		t.Fatal(err)
	}
	client, err := transport.Client(kind, server.URL+prefix, "fixture-token")
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	client.http.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: roots}
	return client
}
