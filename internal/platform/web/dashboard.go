package web

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
)

// MountDashboard keeps SPA fallback out of the API, health and webhook paths.
func MountDashboard(router *gin.Engine, directory string) error {
	index, err := os.ReadFile(filepath.Join(directory, "index.html"))
	if err != nil {
		return fmt.Errorf("load dashboard: %w", err)
	}
	assets := filepath.Join(directory, "assets")
	router.GET("/assets/:name", func(c *gin.Context) {
		name := c.Param("name")
		if strings.HasPrefix(name, ".") || !strings.Contains(name, ".") {
			c.Status(http.StatusNotFound)
			return
		}
		file, err := os.OpenInRoot(assets, name)
		if err != nil {
			c.Status(http.StatusNotFound)
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			c.Status(http.StatusNotFound)
			return
		}
		c.Header("Cache-Control", "public, max-age=31536000, immutable")
		c.Header("X-Content-Type-Options", "nosniff")
		http.ServeContent(c.Writer, c.Request, name, info.ModTime(), file)
	})
	serve := func(c *gin.Context) {
		c.Header("Cache-Control", "no-cache")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Content-Security-Policy", "default-src 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'; style-src 'self' 'unsafe-inline'; img-src 'self' data:")
		c.Data(http.StatusOK, "text/html; charset=utf-8", index)
	}
	for _, path := range []string{"/", "/admin", "/admin/login", "/dashboard", "/dashboard/*route"} {
		router.GET(path, serve)
	}
	return nil
}
