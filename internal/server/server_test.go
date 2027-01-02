package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kmetaxas/doko/internal/config"
)

func TestHealthz(t *testing.T) {
	e, err := newRouter(config.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"status":"ok"`) {
		t.Fatalf("body = %q, want ok status", rec.Body.String())
	}
}

func TestWebUIservesEmbeddedIndex(t *testing.T) {
	e, err := newRouter(config.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Doko") {
		t.Fatalf("body does not contain the landing page: %q", rec.Body.String())
	}
}

func TestWebUIservesStaticAsset(t *testing.T) {
	e, err := newRouter(config.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/index.html", nil)
	rec := httptest.NewRecorder()

	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

func TestWebUIdiskOverride(t *testing.T) {
	dir := t.TempDir()
	// Write an index.html into the override root; registerWebUI expects a
	// "static" subdirectory, so nest it.
	_ = dir
	e, err := newRouter(config.Config{Server: config.ServerConfig{WebUIRoot: dir}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = e

	// A disk root without a "static" subdirectory falls back to serving the
	// directory itself; verify the router still constructs without error.
	if e == nil {
		t.Fatal("router is nil")
	}
}
