// Package config defines Doko's configuration and loads it from a YAML file.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/kmetaxas/doko/internal/domain"
)

// Duration is a time.Duration that unmarshals from a YAML string such as "30s"
// or "5m".
type Duration time.Duration

// UnmarshalYAML implements yaml.Unmarshaler.
func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.ScalarNode {
		return fmt.Errorf("config: duration must be a string")
	}
	parsed, err := time.ParseDuration(value.Value)
	if err != nil {
		return fmt.Errorf("config: invalid duration %q: %w", value.Value, err)
	}
	*d = Duration(parsed)
	return nil
}

// Std returns the value as a time.Duration.
func (d Duration) Std() time.Duration { return time.Duration(d) }

// Config is the root Doko configuration.
type Config struct {
	Database  DatabaseConfig  `yaml:"database"`
	Storage   StorageConfig   `yaml:"storage"`
	Server    ServerConfig    `yaml:"server"`
	Log       LogConfig       `yaml:"log"`
	Sources   []SourceConfig  `yaml:"sources"`
	Routing   RoutingConfig   `yaml:"routing"`
	AI        AIConfig        `yaml:"ai"`
	OCR       OCRConfig       `yaml:"ocr"`
	Retention RetentionConfig `yaml:"retention"`
}

// RetentionConfig controls how long intermediate data is kept before cleanup.
type RetentionConfig struct {
	// Days is how long processed sources (".processed") and managed originals
	// are kept. After this, only filed documents remain. 0 disables cleanup.
	Days int `yaml:"days"`
}

// DatabaseConfig configures the PostgreSQL connection.
type DatabaseConfig struct {
	URL        string `yaml:"url"`
	Migrations bool   `yaml:"migrations"`
	MaxConns   int    `yaml:"max_conns"`
}

// StorageConfig configures managed filesystem storage.
type StorageConfig struct {
	// Root is the managed storage directory holding originals and derived
	// assets. It is never a monitored source or a template override location.
	Root string `yaml:"root"`
}

// ServerConfig configures the HTTP server (REST API and Web UI).
type ServerConfig struct {
	Listen      string `yaml:"listen"`
	WebUIRoot   string `yaml:"web_ui_root"`
	TemplateDir string `yaml:"template_dir"`
}

// LogConfig controls logging.
type LogConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

// SourceConfig configures one monitored location.
type SourceConfig struct {
	Name           string   `yaml:"name"`
	Kind           string   `yaml:"kind"`
	Path           string   `yaml:"path"`
	PollInterval   Duration `yaml:"poll_interval"`
	Include        []string `yaml:"include"`
	Exclude        []string `yaml:"exclude"`
	Recursive      bool     `yaml:"recursive"`
	CopyMode       string   `yaml:"copy_mode"`
	RoutingProfile string   `yaml:"routing_profile"`
	ScanBatchMode  bool     `yaml:"scan_batch_mode"`
}

// RoutingConfig configures routing rules.
type RoutingConfig struct {
	DestinationRoot string `yaml:"destination_root"`
	PathTemplate    string `yaml:"path_template"`
	// CategoryDestinationRoot is the root for the parallel, category-first
	// view of filed documents. Empty disables the view.
	CategoryDestinationRoot string `yaml:"category_destination_root"`
	// CategoryPathTemplate renders the category-first relative path. It uses
	// the same placeholders as PathTemplate, with {category} expanding to the
	// document's full nested category path (e.g. "cars/c200d/insurances").
	CategoryPathTemplate string `yaml:"category_path_template"`
	// CategoryViewMode selects how category view entries are published:
	// "disabled" (no entries), "symlink" (link to the canonical file; needs a
	// symlink-capable filesystem), or "copy" (duplicate file contents; works
	// on any filesystem, including plain SMB shares). Empty keeps the
	// historical behavior (symlink when a category template is configured).
	// Regardless of the mode, the canonical filed documents are never
	// modified; view entries are derived and rebuildable
	// (see `doko views rebuild`).
	CategoryViewMode string `yaml:"category_view_mode"`
}

// AIConfig configures the AI provider (Ollama by default) used for
// classification, description, and embeddings. Hosted providers are permitted;
// credentials must be supplied out-of-band, never inside an exported config.
type AIConfig struct {
	// BaseURL is the provider endpoint (e.g. http://localhost:11434). Empty
	// falls back to the OLLAMA_API_BASE environment variable.
	BaseURL string `yaml:"base_url"`
	// Model is the chat model used for classification and description.
	Model string `yaml:"model"`
	// EmbeddingModel is the model used to produce dense vectors.
	EmbeddingModel string `yaml:"embedding_model"`
	// EmbeddingBaseURL is the endpoint for embeddings, when it differs from
	// BaseURL (e.g. a local Ollama server). Empty falls back to BaseURL.
	EmbeddingBaseURL string `yaml:"embedding_base_url"`
	// EmbeddingDims is the dimension of the embedding model's vectors.
	EmbeddingDims int `yaml:"embedding_dims"`
	// MinConfidence is the provider-confidence threshold below which a
	// classification is always routed to review.
	MinConfidence float64 `yaml:"min_confidence"`
	// Timeout bounds a single AI request (classification, reconstruction, or
	// embedding). Zero falls back to the OLLAMA_TIMEOUT environment variable,
	// then to the adapter default (10m). Large multi-page batches reconstructed
	// against a hosted provider can need more than the default.
	Timeout Duration `yaml:"timeout"`
}

// OCRConfig configures the OCR adapter.
type OCRConfig struct {
	Provider  string   `yaml:"provider"`
	Languages []string `yaml:"languages"`
}

// Default returns a configuration with safe defaults.
func Default() Config {
	return Config{
		Database: DatabaseConfig{
			URL:        "postgres://doko:doko@localhost:5432/doko?sslmode=disable",
			Migrations: true,
			MaxConns:   8,
		},
		Storage: StorageConfig{Root: "./data"},
		Server:  ServerConfig{Listen: "127.0.0.1:8080"},
		Log:     LogConfig{Level: "info", Format: "text"},
		Routing: RoutingConfig{
			DestinationRoot: "./inbox",
			PathTemplate:    "{scope}/{entity}/{category}/{year}/{document_date}_{issuer}_{document_type}.pdf",
		},
		Retention: RetentionConfig{Days: 5},
	}
}

// Load reads and parses the configuration file at path.
func Load(path string) (Config, error) {
	cfg := Default()

	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("config: read %q: %w", path, err)
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("config: parse %q: %w", path, err)
	}
	if err := cfg.validate(); err != nil {
		return cfg, fmt.Errorf("config: %w", err)
	}
	return cfg, nil
}

// validate rejects inconsistent configuration early, at load time, instead of
// at first use.
func (c Config) validate() error {
	switch domain.ViewMode(c.Routing.CategoryViewMode) {
	case "", domain.ViewModeDisabled, domain.ViewModeSymlink, domain.ViewModeCopy:
	default:
		return fmt.Errorf("routing.category_view_mode must be one of disabled, symlink, copy; got %q",
			c.Routing.CategoryViewMode)
	}

	if c.Routing.CategoryDestinationRoot == "" {
		return nil
	}

	// The category view is a derived tree of the canonical documents. Sharing
	// a location with the canonical filing destination, managed storage, or a
	// monitored source would let view rebuilds observe or clobber inputs.
	view := absPath(c.Routing.CategoryDestinationRoot)
	for _, name := range []struct{ label, path string }{
		{"routing.destination_root", c.Routing.DestinationRoot},
		{"storage.root", c.Storage.Root},
	} {
		if other := absPath(name.path); other != "" && pathsOverlap(view, other) {
			return fmt.Errorf("routing.category_destination_root %q overlaps %s %q",
				c.Routing.CategoryDestinationRoot, name.label, name.path)
		}
	}
	for _, src := range c.Sources {
		if other := absPath(src.Path); other != "" && pathsOverlap(view, other) {
			return fmt.Errorf("routing.category_destination_root %q overlaps source %q (%q)",
				c.Routing.CategoryDestinationRoot, src.Name, src.Path)
		}
	}
	return nil
}

// absPath makes a configured path absolute (relative to the working
// directory) for comparison. Empty stays empty.
func absPath(p string) string {
	if p == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	return abs
}

// pathsOverlap reports whether two cleaned absolute paths are equal or one
// contains the other (directory-wise).
func pathsOverlap(a, b string) bool {
	return containsPath(a, b) || containsPath(b, a)
}

// containsPath reports whether child is root itself or lies under it.
func containsPath(root, child string) bool {
	if root == child {
		return true
	}
	rel, err := filepath.Rel(root, child)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
