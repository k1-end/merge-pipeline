package limits

import (
	"context"
	"net/http"
	"time"
)

const (
	ReviewTimeout   = 15 * time.Minute
	OpenCodeTimeout = 10 * time.Minute
	ProviderTimeout = 2 * time.Minute
)

// ProviderClient bounds the whole request (including the body). A provider
// adapter must still validate its destination before sending credentials.
func ProviderClient(transport http.RoundTripper) *http.Client {
	return &http.Client{
		Transport: transport,
		Timeout:   ProviderTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// OpenCodeContext keeps an earlier caller deadline and propagates cancellation.
func OpenCodeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, OpenCodeTimeout)
}
