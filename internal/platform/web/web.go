package web

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

func NewRouter(ready func(context.Context) error) *gin.Engine {
	router := gin.New()
	// Proxy headers are not trusted until the deployment config opts in.
	_ = router.SetTrustedProxies(nil)
	router.RedirectTrailingSlash = false
	router.RedirectFixedPath = false
	router.HandleMethodNotAllowed = true
	// Do not dump requests or panic values (these can contain credentials).
	router.Use(gin.CustomRecoveryWithWriter(nil, func(c *gin.Context, _ any) {
		slog.ErrorContext(c.Request.Context(), "HTTP handler panicked", "route", c.FullPath())
		abort(c, http.StatusInternalServerError, "internal_error", "An internal error occurred.")
	}))
	router.NoRoute(func(c *gin.Context) {
		abort(c, http.StatusNotFound, "not_found", "Route not found.")
	})
	router.NoMethod(func(c *gin.Context) {
		abort(c, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.")
	})
	statusOK := func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) }
	router.GET("/health/live", statusOK)
	router.GET("/health/ready", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if err := ready(ctx); err != nil {
			abort(c, http.StatusServiceUnavailable, "not_ready", "Database is not ready.")
			return
		}
		statusOK(c)
	})
	return router
}

func abort(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, gin.H{"code": code, "message": message})
}

func Run(ctx context.Context, addr string, handler http.Handler) error {
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	served := make(chan error, 1)
	go func() { served <- srv.ListenAndServe() }()
	select {
	case err := <-served:
		return fmt.Errorf("serve HTTP: %w", err)
	case <-ctx.Done():
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Shutdown(stopCtx); err != nil {
		_ = srv.Close()
		return fmt.Errorf("drain HTTP server: %w", err)
	}
	if err := <-served; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve HTTP: %w", err)
	}
	return nil
}
