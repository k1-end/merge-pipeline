package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/k1-end/merge-pipeline/internal/gitremote"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/secrets"
)

func TestOpenCodeIsolatedGateway(t *testing.T) {
	const key = "top-secret-fixture-key"
	const header = "top-secret-fixture-header"
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || string(request["model"]) != `"fixture-model"` || len(request["tools"]) != 0 {
			t.Error("invalid model request")
		}
		if r.Header.Get("Authorization") != "Bearer "+key {
			t.Error("incorrect upstream authorization")
		}
		switch r.URL.Path {
		case "/v1/chat/completions":
			maxTokens := request["max_tokens"]
			if maxTokens == nil {
				maxTokens = request["max_completion_tokens"]
			}
			if r.Header.Get("X-Fixture") != header || string(maxTokens) != "32" || !strings.Contains(string(request["messages"]), "connection test") {
				t.Error("connection test request did not match its fixed input")
			}
			if string(request["stream"]) == "true" {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"fixture-model\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"OK\"},\"finish_reason\":null}]}\n\n")
				fmt.Fprint(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"fixture-model\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
				return
			}
		case "/v1/responses":
			if string(request["max_output_tokens"]) != "64" || !strings.Contains(string(request["input"]), "+pinned") {
				t.Error("review request did not match its pinned input")
			}
		default:
			t.Error("unapproved upstream path")
		}
		fmt.Fprint(w, `{"fixture":true}`)
	}))
	defer fixture.Close()
	tmp := t.TempDir()
	cert := filepath.Join(tmp, "ca.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: fixture.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", cert)
	t.Setenv("FIXTURE_DEPLOYMENT_KEY", key)
	transport, err := gitremote.NewTransport(fixture.URL + "=127.0.0.1/32")
	if err != nil {
		t.Fatal(err)
	}
	box, err := secrets.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	profiles := filepath.Join(tmp, "profiles.json")
	if err := os.WriteFile(profiles, fmt.Appendf(nil, `{"deployment/fixture-model":{"api_base_url":%q,"transport":"responses","api_key_env":"FIXTURE_DEPLOYMENT_KEY"}}`, fixture.URL+"/v1"), 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(tmp, "fake-opencode")
	if err := os.WriteFile(binary, []byte(`#!/usr/bin/env python3
import json, os, pathlib, sys, urllib.request
assert 'FIXTURE_DEPLOYMENT_KEY' not in os.environ
assert sys.argv[1:3] == ['run', '--standalone']
assert sys.argv[sys.argv.index('--agent')+1] == 'review'
assert not pathlib.Path('.git').exists()
assert not pathlib.Path('.opencode').exists()
assert not pathlib.Path('AGENTS.md').exists()
config = json.loads((pathlib.Path(os.environ['XDG_CONFIG_HOME'])/'opencode'/'opencode.json').read_text())
assert config['permissions'][0]['effect'] == 'deny'
assert 'top-secret' not in json.dumps(config)
provider = config['providers']['pipeline-review']
text = pathlib.Path(sys.argv[sys.argv.index('--file')+1]).read_text()
if 'cancel marker' in text:
    import subprocess
    subprocess.run(['sleep', '60'])
if provider['package'].endswith('/responses'):
    path, payload = '/responses', {'input': text}
else:
    assert '+pinned' not in text
    path, payload = '/chat/completions', {'messages': [{'role': 'user', 'content': text}]}
with urllib.request.urlopen(urllib.request.Request(provider['settings']['baseURL']+path, json.dumps(payload).encode(), method='POST')) as response:
    assert response.status == 200
print(json.dumps({'type': 'text', 'part': {'text': '{"summary":"OK","findings":[]}'}}))
print(json.dumps({'type': 'step_finish', 'part': {'tokens': {'input': 11, 'output': 4}}}))
`), 0700); err != nil {
		t.Fatal(err)
	}
	s := New(nil, box, transport, 10)
	if err := s.ConfigureOpenCode(binary, fixture.URL+"/v1", profiles, nil); err != nil {
		t.Fatal(err)
	}
	row := dbsql.AiProvider{ID: 7, ProviderType: "opencode", ModelName: "panel/fixture-model", ApiBaseUrl: fixture.URL + "/v1", MaxTokensPerRequest: 64, OpencodeTransport: "chat"}
	row.ApiKey = box.Seal(key, keyBinding(row))
	row.OpencodeHeaders = box.Seal(`{"x-fixture":"`+header+`"}`, keyBinding(row)+":headers")
	if err := s.checkConnection(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	if installed := os.Getenv("TEST_REAL_OPENCODE_BINARY"); installed != "" {
		s.openCode.binary = installed
		if err := s.checkConnection(t.Context(), row); err != nil {
			t.Fatal(err)
		}
		s.openCode.binary = binary
	}
	row.OpencodeTransport, row.ModelName = "", "deployment/fixture-model"
	result, err := s.reviewDiff(t.Context(), row, dbsql.GitMergeRequest{}, "@@ -1 +1 @@\n-old\n+pinned\n")
	if err != nil || result.Summary != "OK" || result.InputTokens != 11 || result.OutputTokens != 4 {
		t.Fatalf("unexpected review result: %+v (%v)", result, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	start := time.Now()
	if _, err := s.openCodeCompletion(ctx, row, "", "cancel marker"); err == nil || ctx.Err() == nil || time.Since(start) > 4*time.Second {
		t.Fatalf("OpenCode process group was not cancelled: %v", err)
	}
}
