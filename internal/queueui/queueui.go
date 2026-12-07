package queueui

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
	"github.com/k1-end/merge-pipeline/internal/staff"
	"github.com/riverqueue/river"
	"riverqueue.com/riverui"
)

const Prefix = "/admin/queues"

func Start[Tx any](ctx context.Context, client *river.Client[Tx], logger *slog.Logger) (*riverui.Handler, error) {
	ui, err := riverui.NewHandler(&riverui.HandlerOpts{
		Endpoints: riverui.NewEndpoints(client, nil), Prefix: Prefix,
		Logger: logger, JobListHideArgsByDefault: true,
	})
	if err != nil {
		return nil, err
	}
	if err := ui.Start(ctx); err != nil {
		return nil, err
	}
	return ui, nil
}

// Mount intercepts the full subtree, including arbitrary HTTP methods, before
// passing anything to the upstream UI. Run it before registering feature
// routes; Gin also applies global middleware to unmatched routes.
func Mount(router *gin.Engine, auth *staff.Service, ui http.Handler) {
	router.Use(func(c *gin.Context) {
		requestPath := c.Request.URL.Path
		if requestPath != Prefix && !strings.HasPrefix(requestPath, Prefix+"/") {
			return
		}
		suffix := strings.TrimPrefix(requestPath, Prefix)
		if c.Request.Method == http.MethodGet && c.GetHeader("Sec-Fetch-Mode") == "navigate" && browserPath(suffix) {
			auth.RequireStaffPage(c)
		} else {
			auth.RequireStaff(c)
		}
		if c.IsAborted() {
			return
		}
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			c.Header("Allow", "GET, HEAD")
			web.Fail(c, http.StatusMethodNotAllowed, "read_only", "The queue dashboard is read-only. Use application job controls.")
			return
		}
		if requestPath == Prefix {
			c.Redirect(http.StatusTemporaryRedirect, Prefix+"/")
			c.Abort()
			return
		}
		if !knownReadPath(strings.TrimPrefix(requestPath, Prefix)) {
			web.Fail(c, http.StatusNotFound, "not_found", "Route not found.")
			return
		}
		c.Abort()
		ui.ServeHTTP(c.Writer, c.Request)
	})
}

func browserPath(suffix string) bool {
	section, _, _ := strings.Cut(strings.TrimPrefix(suffix, "/"), "/")
	switch section {
	case "", "jobs", "queues", "settings", "about":
		return path.Ext(suffix) == ""
	default:
		return false
	}
}

// Keep the pinned upstream handler's SPA fallback away from unknown APIs and
// assets. The explicit API list also keeps newly added upstream handlers from
// becoming accessible by default after a dependency upgrade.
func knownReadPath(p string) bool {
	if p == "/" {
		return true
	}
	if path.Clean(p) != strings.TrimSuffix(p, "/") {
		return false
	}
	switch p {
	case "/api/autocomplete", "/api/features", "/api/jobs", "/api/queues", "/api/states", "/api/version",
		"/api/health-checks/minimal", "/api/health-checks/complete":
		return true
	}
	if singleSegmentSuffix(p, "/api/jobs/") {
		id := strings.TrimPrefix(p, "/api/jobs/")
		return strings.IndexFunc(id, func(r rune) bool { return r < '0' || r > '9' }) == -1
	}
	if singleSegmentSuffix(p, "/api/queues/") {
		return true
	}
	if strings.HasPrefix(p, "/api/") || p == "/api" {
		return false
	}
	if strings.HasPrefix(p, "/assets/") || path.Ext(p) != "" {
		if !strings.HasPrefix(p, "/assets/") {
			switch p {
			case "/apple-icon.png", "/favicon.ico", "/icon.svg", "/robots.txt":
			default:
				return false
			}
		}
		file, err := fs.Stat(riverui.FrontendIndex, "dist"+p)
		return err == nil && !file.IsDir()
	}
	for _, prefix := range []string{"/jobs", "/queues", "/settings", "/about"} {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}
	return false
}

func singleSegmentSuffix(p, prefix string) bool {
	return strings.HasPrefix(p, prefix) && len(p) > len(prefix) && !strings.Contains(p[len(prefix):], "/")
}
