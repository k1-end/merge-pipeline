package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/k1-end/merge-pipeline/internal/gitremote"
	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
	"github.com/k1-end/merge-pipeline/internal/platform/secrets"
)

func TestHTTPProviderTransportAndBudget(t *testing.T) {
	const key = "secret-for-fixture"
	var calls atomic.Int32
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/catch/chat/completions":
			t.Error("provider followed a redirect")
			return
		case "/redirect/chat/completions":
			http.Redirect(w, r, "/catch/chat/completions", http.StatusTemporaryRedirect)
			return
		case "/slow/chat/completions":
			_, _ = io.Copy(io.Discard, r.Body)
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
				t.Error("timed-out review did not cancel the HTTP request")
			}
			return
		case "/anthropic/messages":
			if r.Header.Get("X-API-Key") != key || r.Header.Get("Authorization") != "" {
				t.Error("Anthropic credential headers were incorrect")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"content": []map[string]string{{"type": "text", "text": `{"summary":"OK","findings":[]}`}},
				"usage": map[string]int{"input_tokens": 15, "output_tokens": 7}})
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+key || r.URL.Path != "/v1/chat/completions" {
			t.Error("OpenAI-compatible request did not use the approved endpoint and authorization")
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"summary\":\"OK\",\"findings\":[]}"}}],"usage":{"prompt_tokens":15,"completion_tokens":7}}`)
	}))
	defer fixture.Close()
	cert := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: fixture.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", cert)
	box, err := secrets.New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	transport, err := gitremote.NewTransport(fixture.URL + "=127.0.0.1/32")
	if err != nil {
		t.Fatal(err)
	}
	service := New(nil, box, transport, 10)
	for _, kind := range []string{"openai", "ollama", "vllm", "custom", "anthropic"} {
		t.Run(kind, func(t *testing.T) {
			provider := dbsql.AiProvider{ID: 1, ProviderType: kind, ModelName: "fixture", ApiBaseUrl: fixture.URL + "/v1", MaxTokensPerRequest: 32}
			if kind == "anthropic" {
				provider.ApiBaseUrl = fixture.URL + "/anthropic"
			}
			provider.ApiKey = box.Seal(key, keyBinding(provider))
			result, err := service.Review(t.Context(), provider, dbsql.GitMergeRequest{}, nil)
			if err != nil || result.Summary != "OK" || result.InputTokens != 15 || result.OutputTokens != 7 {
				t.Fatalf("review: %+v: %v", result, err)
			}
		})
	}
	provider := dbsql.AiProvider{ID: 1, ProviderType: "openai", ModelName: "fixture", ApiBaseUrl: fixture.URL + "/v1", MaxTokensPerRequest: 32, OutputCostPerMillion: 1_000_000}
	provider.ApiKey = box.Seal(key, keyBinding(provider))
	_, err = service.Review(t.Context(), provider, dbsql.GitMergeRequest{}, nil)
	if err == nil || err.Error() != "Review exceeds the configured estimated cost limit." || calls.Load() != 5 {
		t.Fatalf("budget exceeded: calls=%d, error=%v", calls.Load(), err)
	}
	provider.OutputCostPerMillion = 0
	provider.ApiBaseUrl = fixture.URL + "/redirect"
	_, err = service.Review(t.Context(), provider, dbsql.GitMergeRequest{}, nil)
	if err == nil || err.Error() != "AI credential could not be decrypted." || calls.Load() != 5 {
		t.Fatalf("credential accepted with wrong binding: calls=%d, error=%v", calls.Load(), err)
	}
	provider.ApiKey = box.Seal(key, keyBinding(provider))
	_, err = service.Review(t.Context(), provider, dbsql.GitMergeRequest{}, nil)
	if err == nil || err.Error() != "AI provider returned HTTP 307." || calls.Load() != 6 {
		t.Fatalf("redirect: calls=%d, error=%v", calls.Load(), err)
	}
	provider.ApiBaseUrl = fixture.URL + "/slow"
	provider.ApiKey = box.Seal(key, keyBinding(provider))
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err = service.Review(ctx, provider, dbsql.GitMergeRequest{}, nil)
	var failure *Failure
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) || !errors.As(err, &failure) || !failure.Retryable {
		t.Fatalf("timeout: context=%v, error=%v", ctx.Err(), err)
	}
}
