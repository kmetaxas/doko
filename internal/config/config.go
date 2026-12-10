// Package config defines Doko's configuration and loads it from a YAML file.
package config

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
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
	DestinationRoot string            `yaml:"destination_root"`
	PathTemplate    string            `yaml:"path_template"`
	Categories      map[string]string `yaml:"categories"`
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
	return cfg, nil
}
