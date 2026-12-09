// Package server implements Doko's HTTP transport (REST API and Web UI) over
// Echo. It serves the embedded Web UI and exposes the application services.
package server

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"

	"github.com/kmetaxas/doko/internal/config"
	"github.com/kmetaxas/doko/internal/container"
	"github.com/kmetaxas/doko/internal/transport/httpapi"
	"github.com/kmetaxas/doko/web"
)

// Serve runs the HTTP server until ctx is cancelled.
func Serve(ctx context.Context, cfg config.Config, c *container.Container) error {
	e := newRouter(cfg.Server, c)

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = e.Shutdown(shutdownCtx)
	}()

	if err := e.Start(cfg.Server.Listen); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("server: start: %w", err)
	}
	return nil
}

// newRouter builds the Echo router with the REST and Web UI routes.
func newRouter(cfg config.ServerConfig, c *container.Container) *echo.Echo {
	e := echo.New()
	e.HideBanner = true
	e.HidePort = true
	e.Use(middleware.Recover(), middleware.Logger())

	e.GET("/healthz", func(c echo.Context) error {
		return c.JSON(http.StatusOK, map[string]string{
			"status": "ok",
			"time":   time.Now().UTC().Format(time.RFC3339),
		})
	})

	httpapi.Register(e, c)
	registerWebUI(e, cfg)
	return e
}

// registerWebUI serves the embedded UI, or a trusted disk override.
func registerWebUI(e *echo.Echo, cfg config.ServerConfig) {
	var root fs.FS = web.Assets

	if cfg.WebUIRoot != "" {
		// A disk location replaces the embedded UI bundle. It must not be
		// confused with document storage.
		root = os.DirFS(filepath.Clean(cfg.WebUIRoot))
	}

	staticFS, err := fs.Sub(root, "static")
	if err != nil {
		// Fall back to the raw root if there is no "static" subdirectory.
		staticFS = root
	}

	e.StaticFS("/", staticFS)
}
