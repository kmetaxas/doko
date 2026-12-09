package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestLoadMergesDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "doko.yaml")
	content := `
database:
  url: postgres://example/doko
sources:
  - name: inbox
    kind: local
    path: /tmp/inbox
    poll_interval: 30s
    copy_mode: move
    scan_batch_mode: true
routing:
  categories:
    CCSS: company_statements
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Database.URL != "postgres://example/doko" {
		t.Errorf("database url not overridden: %q", cfg.Database.URL)
	}
	// Defaults not present in the file are retained.
	if cfg.Storage.Root != "./data" {
		t.Errorf("storage root default lost: %q", cfg.Storage.Root)
	}
	if cfg.Database.MaxConns != 8 {
		t.Errorf("max conns default lost: %d", cfg.Database.MaxConns)
	}

	if len(cfg.Sources) != 1 {
		t.Fatalf("sources = %d, want 1", len(cfg.Sources))
	}
	src := cfg.Sources[0]
	if src.PollInterval.Std() != 30*time.Second {
		t.Errorf("poll interval = %v, want 30s", src.PollInterval.Std())
	}
	if src.CopyMode != "move" || !src.ScanBatchMode {
		t.Errorf("source fields not parsed: %+v", src)
	}
	if cfg.Routing.Categories["CCSS"] != "company_statements" {
		t.Errorf("categories not parsed: %+v", cfg.Routing.Categories)
	}
}

func TestDurationUnmarshal(t *testing.T) {
	var d Duration
	node := &yaml.Node{Kind: yaml.ScalarNode, Value: "90s"}
	if err := d.UnmarshalYAML(node); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if d.Std() != 90*time.Second {
		t.Errorf("duration = %v, want 90s", d.Std())
	}
}
