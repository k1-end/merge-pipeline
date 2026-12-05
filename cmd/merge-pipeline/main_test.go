package main

import (
	"bytes"
	"io"
	"log/slog"
	"strings"
	"testing"
)

func TestHelpAndMissingConfig(t *testing.T) {
	t.Setenv("MERGE_PIPELINE_DATABASE_URL", "")
	t.Setenv("PGHOST", "")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	var out bytes.Buffer
	if err := run(t.Context(), []string{"--help"}, nil, &out, logger); err != nil || !strings.Contains(out.String(), "queue-probe") {
		t.Fatalf("help: %q, %v", &out, err)
	}
	if err := run(t.Context(), []string{"web"}, nil, &out, logger); err == nil || !strings.Contains(err.Error(), "configure PostgreSQL") {
		t.Fatalf("expected missing database configuration error, got %v", err)
	}
}

func TestMalformedConfigIsNotEchoed(t *testing.T) {
	t.Setenv("MERGE_PIPELINE_DATABASE_URL", "postgres://user:secret-value@host:bad/db")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := run(t.Context(), []string{"migrate"}, nil, io.Discard, logger); err == nil || strings.Contains(err.Error(), "secret-value") {
		t.Fatalf("expected sanitized configuration error, got %v", err)
	}
}
