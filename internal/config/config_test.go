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
    type: localfs
    localfs:
      path: /tmp/inbox
    poll_interval: 30s
    completion:
      action: archive
    scan_batch_mode: true
filing:
  id: archive
  type: localfs
  localfs:
    root: /srv/documents
  path_template: "{scope}/{entity}.pdf"
  category_view:
    root: /srv/doko/by-category
    path_template: "{category}/{document_year}/doc.pdf"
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
	if cfg.OCR.TextLayerPolicy != TextLayerAlwaysOCR {
		t.Errorf("ocr text layer policy default lost: %q", cfg.OCR.TextLayerPolicy)
	}

	if len(cfg.Sources) != 1 {
		t.Fatalf("sources = %d, want 1", len(cfg.Sources))
	}
	src := cfg.Sources[0]
	if src.PollInterval.Std() != 30*time.Second {
		t.Errorf("poll interval = %v, want 30s", src.PollInterval.Std())
	}
	if src.Completion.Action != "archive" || !src.ScanBatchMode {
		t.Errorf("source fields not parsed: %+v", src)
	}
	if src.LocalFS == nil || src.LocalFS.Path != "/tmp/inbox" {
		t.Errorf("localfs block not parsed: %+v", src.LocalFS)
	}

	if cfg.Filing.ID != "archive" {
		t.Errorf("filing id not parsed: %q", cfg.Filing.ID)
	}
	if cfg.Filing.LocalFS == nil || cfg.Filing.LocalFS.Root != "/srv/documents" {
		t.Errorf("filing localfs root not parsed: %+v", cfg.Filing.LocalFS)
	}
	if cfg.Filing.CategoryView == nil || cfg.Filing.CategoryView.Root != "/srv/doko/by-category" {
		t.Errorf("category view root not parsed: %+v", cfg.Filing.CategoryView)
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

const validBase = `
storage:
  root: /var/lib/doko
filing:
  id: archive
  type: localfs
  localfs:
    root: /srv/documents
  path_template: "{scope}/{entity}.pdf"
`

func TestCategoryViewModeParseAndValidation(t *testing.T) {
	cfg, err := writeAndLoad(t, `
storage:
  root: /var/lib/doko
filing:
  id: archive
  type: localfs
  localfs:
    root: /srv/documents
  path_template: "{scope}/{entity}.pdf"
  category_view:
    mode: copy
    root: /srv/doko/by-category
    path_template: "{category}/{document_year}/doc.pdf"
`)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Filing.CategoryView.Mode != "copy" {
		t.Errorf("category view mode = %q, want copy", cfg.Filing.CategoryView.Mode)
	}

	if _, err := writeAndLoad(t, `
storage:
  root: /var/lib/doko
filing:
  id: archive
  type: localfs
  localfs:
    root: /srv/documents
  path_template: "{scope}/{entity}.pdf"
  category_view:
    mode: hardlink
    root: /srv/doko/by-category
    path_template: "{category}/doc.pdf"
`); err == nil {
		t.Fatal("expected error for unknown category view mode")
	}
}

func TestCategoryRootOverlapRejected(t *testing.T) {
	base := "storage:\n  root: /var/lib/doko\n"
	cases := map[string]string{
		"inside destination root": base + `
filing:
  id: archive
  type: localfs
  localfs:
    root: /srv/documents
  path_template: "{scope}/{entity}.pdf"
  category_view:
    root: /srv/documents/by-category
    path_template: "{category}/doc.pdf"
`,
		"same as storage root": base + `
filing:
  id: archive
  type: localfs
  localfs:
    root: /srv/documents
  path_template: "{scope}/{entity}.pdf"
  category_view:
    root: /var/lib/doko
    path_template: "{category}/doc.pdf"
`,
		"inside a source": base + `
filing:
  id: archive
  type: localfs
  localfs:
    root: /srv/documents
  path_template: "{scope}/{entity}.pdf"
  category_view:
    root: /mnt/scans/by-category
    path_template: "{category}/doc.pdf"
sources:
  - name: scanner
    type: localfs
    localfs:
      path: /mnt/scans
`,
	}
	for name, content := range cases {
		if _, err := writeAndLoad(t, content); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}

	// A separate tree is fine.
	if _, err := writeAndLoad(t, base+`
filing:
  id: archive
  type: localfs
  localfs:
    root: /srv/documents
  path_template: "{scope}/{entity}.pdf"
  category_view:
    root: /srv/by-category
    path_template: "{category}/doc.pdf"
`); err != nil {
		t.Errorf("valid configuration rejected: %v", err)
	}
}

func TestOpenCloudFilingRequiresConnection(t *testing.T) {
	// Missing connection definition.
	if _, err := writeAndLoad(t, `
filing:
  id: cloud
  type: opencloud
  opencloud:
    connection: family-cloud
    space_id: "123"
    path: /Archive
  path_template: "{scope}/{entity}.pdf"
`); err == nil {
		t.Fatal("expected error for undefined connection")
	}

	// Valid opencloud filing with connection.
	cfg, err := writeAndLoad(t, `
connections:
  family-cloud:
    type: opencloud
    url: https://cloud.example.com
    auth:
      type: app_token
      username: "11111111-2222-3333-4444-555555555555"
      token:
        env: DOKO_OC_TOKEN
filing:
  id: cloud
  type: opencloud
  opencloud:
    connection: family-cloud
    space_id: "storage-users-1$space"
    path: /Archive
  path_template: "{scope}/{entity}.pdf"
`)
	if err != nil {
		t.Fatalf("valid opencloud filing rejected: %v", err)
	}
	if cfg.Filing.OpenCloud.SpaceID != "storage-users-1$space" {
		t.Errorf("space id not parsed: %q", cfg.Filing.OpenCloud.SpaceID)
	}
	if cfg.Filing.CategoryView != nil {
		// no category_view set: nil is fine
	}

	// Category view is rejected for opencloud destinations.
	if _, err := writeAndLoad(t, `
connections:
  family-cloud:
    type: opencloud
    url: https://cloud.example.com
    auth:
      type: app_token
      username: u
      token:
        env: DOKO_OC_TOKEN
filing:
  id: cloud
  type: opencloud
  opencloud:
    connection: family-cloud
    space_id: "s"
    path: /Archive
  path_template: "{scope}/{entity}.pdf"
  category_view:
    root: /srv/by-category
    path_template: "{category}/doc.pdf"
`); err == nil {
		t.Fatal("expected category_view rejection for opencloud destination")
	}
}

func TestConnectionAuthValidation(t *testing.T) {
	const tmpl = `
connections:
  family-cloud:
    type: opencloud
    url: %s
    auth:
      type: %s
      username: u
      token:
        env: DOKO_OC_TOKEN
filing:
  id: archive
  type: localfs
  localfs:
    root: /srv/documents
  path_template: "{scope}/{entity}.pdf"
`
	if _, err := writeAndLoad(t, `
filing:
  id: archive
  type: localfs
  localfs:
    root: /srv/documents
  path_template: "{scope}/{entity}.pdf"
connections:
  family-cloud:
    type: opencloud
    url: https://cloud.example.com
    auth:
      type: client_credentials
      client_id: doko
      client_secret:
        env: DOKO_OC_SECRET
      token_url: https://idm.example.com/oauth2/token
`); err != nil {
		t.Fatalf("valid client_credentials rejected: %v", err)
	}

	if _, err := writeAndLoad(t, `
filing:
  id: archive
  type: localfs
  localfs:
    root: /srv/documents
  path_template: "{scope}/{entity}.pdf"
connections:
  family-cloud:
    type: opencloud
    url: https://cloud.example.com
    auth:
      type: client_credentials
      client_id: doko
`); err == nil {
		t.Fatal("expected error for client_credentials without secret/token_url")
	}

	if _, err := writeAndLoad(t, `
filing:
  id: archive
  type: localfs
  localfs:
    root: /srv/documents
  path_template: "{scope}/{entity}.pdf"
connections:
  family-cloud:
    type: opencloud
    url: https://cloud.example.com
`); err == nil {
		t.Fatal("expected error for missing auth")
	}

	if _, err := writeAndLoad(t, `
filing:
  id: archive
  type: localfs
  localfs:
    root: /srv/documents
  path_template: "{scope}/{entity}.pdf"
connections:
  family-cloud:
    type: opencloud
    url: https://user:pass@cloud.example.com
    auth:
      type: app_token
      username: u
      token:
        env: T
`); err == nil {
		t.Fatal("expected error for credentials in URL")
	}

	if _, err := writeAndLoad(t, `
filing:
  id: archive
  type: localfs
  localfs:
    root: /srv/documents
  path_template: "{scope}/{entity}.pdf"
connections:
  family-cloud:
    type: opencloud
    url: http://cloud.example.com
    auth:
      type: app_token
      username: u
      token:
        env: T
`); err == nil {
		t.Fatal("expected error for non-https URL")
	}
}

func TestSourceValidation(t *testing.T) {
	// Duplicate names rejected.
	if _, err := writeAndLoad(t, validBase+`
sources:
  - name: scanner
    type: localfs
    localfs: {path: /mnt/a}
  - name: scanner
    type: localfs
    localfs: {path: /mnt/b}
`); err == nil {
		t.Fatal("expected error for duplicate source names")
	}

	// Type-specific block must match the type.
	if _, err := writeAndLoad(t, validBase+`
sources:
  - name: scanner
    type: opencloud
    localfs: {path: /mnt/a}
`); err == nil {
		t.Fatal("expected error for mismatched source block")
	}

	// Source must not monitor the filing root.
	if _, err := writeAndLoad(t, validBase+`
sources:
  - name: scanner
    type: localfs
    localfs: {path: /srv/documents/incoming}
`); err == nil {
		t.Fatal("expected error for source inside filing root")
	}

	// Invalid completion action rejected.
	if _, err := writeAndLoad(t, validBase+`
sources:
  - name: scanner
    type: localfs
    localfs: {path: /mnt/a}
    completion:
      action: shred
`); err == nil {
		t.Fatal("expected error for invalid completion action")
	}

	// Escaping archive path rejected.
	if _, err := writeAndLoad(t, validBase+`
sources:
  - name: scanner
    type: localfs
    localfs: {path: /mnt/a}
    completion:
      action: archive
      archive_path: ../elsewhere
`); err == nil {
		t.Fatal("expected error for escaping archive path")
	}
}

func TestAuthValidation(t *testing.T) {
	if _, err := writeAndLoad(t, validBase+`
auth:
  allowed_groups: [family]
`); err == nil {
		t.Fatal("expected error for allowed_groups without oidc")
	}

	if _, err := writeAndLoad(t, validBase+`
auth:
  oidc:
    issuer: https://idm.example.com
    client_id: doko
    redirect_url: https://doko.example.com/oidc/callback
  allowed_groups: [family]
`); err != nil {
		t.Fatalf("valid auth config rejected: %v", err)
	}

	if _, err := writeAndLoad(t, validBase+`
auth:
  oidc:
    client_id: doko
    redirect_url: https://doko.example.com/oidc/callback
`); err == nil {
		t.Fatal("expected error for incomplete oidc config")
	}
}

func TestSecretRefResolve(t *testing.T) {
	t.Setenv("DOKO_TEST_SECRET", "s3cret")

	if v, err := (SecretRef{Env: "DOKO_TEST_SECRET"}).Resolve(); err != nil || v != "s3cret" {
		t.Errorf("env resolve = %q, %v", v, err)
	}
	if _, err := (SecretRef{Env: "DOKO_TEST_MISSING"}).Resolve(); err == nil {
		t.Fatal("expected error for unset env var")
	}

	dir := t.TempDir()
	file := filepath.Join(dir, "token")
	if err := os.WriteFile(file, []byte(" filetoken \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if v, err := (SecretRef{File: file}).Resolve(); err != nil || v != "filetoken" {
		t.Errorf("file resolve = %q, %v", v, err)
	}
	if _, err := (SecretRef{}).Resolve(); err == nil {
		t.Fatal("expected error for empty ref")
	}
}

func TestValidateOCRRejectsUnknownTextLayerPolicy(t *testing.T) {
	if _, err := writeAndLoad(t, validBase+`
ocr:
  text_layer_policy: trust_everything
`); err == nil {
		t.Fatal("Validate accepted an unknown text_layer_policy")
	}
}

func TestValidateOCRAcceptsKnownTextLayerPolicies(t *testing.T) {
	for _, p := range []string{"always_ocr", "prefer_embedded"} {
		if _, err := writeAndLoad(t, validBase+`
ocr:
  text_layer_policy: `+p+`
`); err != nil {
			t.Fatalf("Validate(%q) = %v, want nil", p, err)
		}
	}
}
