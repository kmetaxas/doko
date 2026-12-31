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
  category_destination_root: /srv/doko/by-category
  category_path_template: "{category}/{document_year}/doc.pdf"
ai:
  timeout: 20m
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

	if cfg.Routing.CategoryDestinationRoot != "/srv/doko/by-category" {
		t.Errorf("category destination root not parsed: %q", cfg.Routing.CategoryDestinationRoot)
	}
	if cfg.Routing.CategoryPathTemplate != "{category}/{document_year}/doc.pdf" {
		t.Errorf("category path template not parsed: %q", cfg.Routing.CategoryPathTemplate)
	}

	if cfg.AI.Timeout.Std() != 20*time.Minute {
		t.Errorf("ai timeout = %v, want 20m", cfg.AI.Timeout.Std())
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

func writeAndLoad(t *testing.T, content string) (Config, error) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "doko.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

func TestCategoryViewModeParseAndValidation(t *testing.T) {
	cfg, err := writeAndLoad(t, `
routing:
  category_destination_root: /srv/doko/by-category
  category_path_template: "{category}/{document_year}/doc.pdf"
  category_view_mode: copy
`)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Routing.CategoryViewMode != "copy" {
		t.Errorf("category view mode = %q, want copy", cfg.Routing.CategoryViewMode)
	}

	if _, err := writeAndLoad(t, `
routing:
  category_view_mode: hardlink
`); err == nil {
		t.Fatal("expected error for unknown category view mode")
	}
}

func TestCategoryRootOverlapRejected(t *testing.T) {
	cases := map[string]string{
		"inside destination root": `
storage:
  root: /var/lib/doko
routing:
  destination_root: /srv/documents
  category_destination_root: /srv/documents/by-category
  category_path_template: "{category}/doc.pdf"
`,
		"same as storage root": `
storage:
  root: /var/lib/doko
routing:
  destination_root: /srv/documents
  category_destination_root: /var/lib/doko
  category_path_template: "{category}/doc.pdf"
`,
		"inside a source": `
storage:
  root: /var/lib/doko
routing:
  destination_root: /srv/documents
  category_destination_root: /mnt/scans/by-category
  category_path_template: "{category}/doc.pdf"
sources:
  - name: scanner
    kind: local
    path: /mnt/scans
`,
	}
	for name, content := range cases {
		if _, err := writeAndLoad(t, content); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}

	// A separate tree is fine.
	if _, err := writeAndLoad(t, `
storage:
  root: /var/lib/doko
routing:
  destination_root: /srv/documents
  category_destination_root: /srv/by-category
  category_path_template: "{category}/doc.pdf"
`); err != nil {
		t.Errorf("valid configuration rejected: %v", err)
	}
}
