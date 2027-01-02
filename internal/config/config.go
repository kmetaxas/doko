// Package config defines Doko's configuration and loads it from a YAML file.
package config

import (
	"fmt"
	"net/url"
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
	Database    DatabaseConfig              `yaml:"database"`
	Storage     StorageConfig               `yaml:"storage"`
	Server      ServerConfig                `yaml:"server"`
	Log         LogConfig                   `yaml:"log"`
	Auth        AuthConfig                  `yaml:"auth"`
	Connections map[string]ConnectionConfig `yaml:"connections"`
	Sources     []SourceConfig              `yaml:"sources"`
	Filing      FilingConfig                `yaml:"filing"`
	AI          AIConfig                    `yaml:"ai"`
	OCR         OCRConfig                   `yaml:"ocr"`
	Retention   RetentionConfig             `yaml:"retention"`
}

// AuthConfig configures who may use Doko.
type AuthConfig struct {
	// AllowedGroups restricts access to users that are members of at least
	// one of these groups (as asserted by the configured identity provider).
	// Empty disables the group restriction.
	AllowedGroups []string `yaml:"allowed_groups"`
	// OIDC configures browser login against an external identity provider.
	// When nil or empty, Doko serves without authentication, for trusted
	// local deployments only.
	OIDC *OIDCConfig `yaml:"oidc"`
}

// OIDCConfig configures the OIDC identity provider Doko authenticates
// browser users against (authorization-code flow with PKCE).
type OIDCConfig struct {
	// Issuer is the OIDC issuer URL (e.g. https://idm.example.com/realms/x).
	Issuer string `yaml:"issuer"`
	// ClientID is the OIDC client registered for Doko.
	ClientID string `yaml:"client_id"`
	// ClientSecretFile is an optional file with the client secret
	// (confidential clients). Public PKCE-only clients leave it empty.
	ClientSecretFile string `yaml:"client_secret_file"`
	// RedirectURL is Doko's OAuth redirect URL (e.g. https://doko.example.com/oidc/callback).
	RedirectURL string `yaml:"redirect_url"`
	// GroupsClaim names the token claim listing group memberships checked
	// against AllowedGroups. Defaults to "groups".
	GroupsClaim string `yaml:"groups_claim"`
	// UsernameClaim names the token claim identifying the user. Defaults to "preferred_username".
	UsernameClaim string `yaml:"username_claim"`
	// CAFile optionally verifies the issuer's TLS certificate against this CA bundle.
	CAFile string `yaml:"ca_file"`
	// Insecure skips TLS verification of the issuer. Not for production.
	Insecure bool `yaml:"insecure"`
}

// SecretRef references a secret out of band: by environment variable name or
// by file path. Exactly one form is set; secrets never live in the config
// file itself.
type SecretRef struct {
	Env  string `yaml:"env"`
	File string `yaml:"file"`
}

// Empty reports whether no reference is configured.
func (s SecretRef) Empty() bool { return s.Env == "" && s.File == "" }

// Resolve returns the secret's value.
func (s SecretRef) Resolve() (string, error) {
	switch {
	case s.Env != "" && s.File != "":
		return "", fmt.Errorf("config: secret must use env or file, not both")
	case s.Env != "":
		v, ok := os.LookupEnv(s.Env)
		if !ok || v == "" {
			return "", fmt.Errorf("config: environment variable %s is not set", s.Env)
		}
		return v, nil
	case s.File != "":
		data, err := os.ReadFile(s.File)
		if err != nil {
			return "", fmt.Errorf("config: read secret file %q: %w", s.File, err)
		}
		v := strings.TrimSpace(string(data))
		if v == "" {
			return "", fmt.Errorf("config: secret file %q is empty", s.File)
		}
		return v, nil
	default:
		return "", fmt.Errorf("config: secret is not set")
	}
}

// TLSConfig controls TLS verification for outbound connections.
type TLSConfig struct {
	// CAFile optionally points at a CA bundle used to verify the server.
	CAFile string `yaml:"ca_file"`
	// Insecure skips TLS certificate verification. Never for production.
	Insecure bool `yaml:"insecure"`
}

// ConnectionAuthType selects how Doko authenticates to a remote connection.
type ConnectionAuthType string

const (
	// AuthAppToken authenticates with an OpenCloud app token using basic
	// auth (username + token). The verified default.
	AuthAppToken ConnectionAuthType = "app_token"
	// AuthClientCredentials authenticates via OAuth2 client-credentials
	// against the configured token URL. Requires the deployment-side
	// changes documented in docs/opencloud.rst.
	AuthClientCredentials ConnectionAuthType = "client_credentials"
)

// ConnectionAuthConfig configures one connection's authentication.
type ConnectionAuthConfig struct {
	Type ConnectionAuthType `yaml:"type"`
	// AppToken settings.
	Username string    `yaml:"username"`
	Token    SecretRef `yaml:"token"`
	// Client-credentials settings.
	ClientID     string    `yaml:"client_id"`
	ClientSecret SecretRef `yaml:"client_secret"`
	// TokenURL overrides the OAuth token endpoint. Required for
	// client_credentials when the issuer's well-known endpoint cannot
	// provide it (Kanidm exposes one token URL per client).
	TokenURL string `yaml:"token_url"`
	// Scopes requested for client_credentials tokens.
	Scopes []string `yaml:"scopes"`
}

// ConnectionConfig configures a named remote connection. Connections are
// shared between sources and the filing destination so URLs and credentials
// are never duplicated.
type ConnectionConfig struct {
	// Type is the connection backend; currently "opencloud".
	Type string `yaml:"type"`
	// URL is the OpenCloud base URL (e.g. https://cloud.example.com). Must
	// not contain credentials.
	URL  string               `yaml:"url"`
	Auth ConnectionAuthConfig `yaml:"auth"`
	TLS  TLSConfig            `yaml:"tls"`
	// RequestTimeout bounds a single HTTP request.
	RequestTimeout Duration `yaml:"request_timeout"`
	// MaxFileBytes bounds downloads and uploads through this connection.
	// Zero disables the limit.
	MaxFileBytes int64 `yaml:"max_file_bytes"`
}

// CompletionConfig configures post-acquisition source handling.
type CompletionConfig struct {
	// Action is "keep", "archive", or "delete".
	Action string `yaml:"action"`
	// ArchivePath is the archive directory for "archive", relative to the
	// source root. Defaults to ".processed".
	ArchivePath string `yaml:"archive_path"`
}

// LocalSourceConfig holds localfs-specific source settings.
type LocalSourceConfig struct {
	Path string `yaml:"path"`
}

// OpenCloudSourceConfig holds opencloud-specific source settings.
type OpenCloudSourceConfig struct {
	Connection string `yaml:"connection"`
	SpaceID    string `yaml:"space_id"`
	// Path is the remote directory monitored, e.g. "/Inbox".
	Path string `yaml:"path"`
}

// SourceConfig configures one monitored location.
type SourceConfig struct {
	Name          string                 `yaml:"name"`
	Type          string                 `yaml:"type"`
	PollInterval  Duration               `yaml:"poll_interval"`
	Include       []string               `yaml:"include"`
	Exclude       []string               `yaml:"exclude"`
	Recursive     bool                   `yaml:"recursive"`
	ScanBatchMode bool                   `yaml:"scan_batch_mode"`
	Completion    CompletionConfig       `yaml:"completion"`
	LocalFS       *LocalSourceConfig     `yaml:"localfs"`
	OpenCloud     *OpenCloudSourceConfig `yaml:"opencloud"`
}

// LocalFilingConfig holds localfs-specific filing destination settings.
type LocalFilingConfig struct {
	// Root is the directory filed documents are published under.
	Root string `yaml:"root"`
}

// OpenCloudFilingConfig holds opencloud-specific filing destination settings.
type OpenCloudFilingConfig struct {
	Connection string `yaml:"connection"`
	SpaceID    string `yaml:"space_id"`
	// Path is the remote directory documents are filed under, e.g. "/Archive".
	Path string `yaml:"path"`
}

// CategoryViewConfig configures the parallel category-first view of filed
// documents. Only supported for localfs filing destinations: OpenCloud has no
// symlinks, and copying remote documents would create divergent copies.
type CategoryViewConfig struct {
	// Mode is "disabled", "symlink", or "copy". Empty keeps the historical
	// behavior (symlink when a template is set).
	Mode         string `yaml:"mode"`
	Root         string `yaml:"root"`
	PathTemplate string `yaml:"path_template"`
}

// FilingConfig configures the filing destination and path templates. There
// is exactly one active destination; its id is recorded with every filed
// document so historical documents stay resolvable after configuration
// changes.
type FilingConfig struct {
	ID           string                 `yaml:"id"`
	Type         string                 `yaml:"type"`
	PathTemplate string                 `yaml:"path_template"`
	LocalFS      *LocalFilingConfig     `yaml:"localfs"`
	OpenCloud    *OpenCloudFilingConfig `yaml:"opencloud"`
	CategoryView *CategoryViewConfig    `yaml:"category_view"`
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

// TextLayerPolicy controls when Doko uses text embedded in incoming PDFs
// instead of OCR.
type TextLayerPolicy string

const (
	// TextLayerAlwaysOCR runs OCR on every page, regardless of embedded
	// text. The safe default.
	TextLayerAlwaysOCR TextLayerPolicy = "always_ocr"
	// TextLayerPreferEmbedded skips OCR on pages whose embedded text passes
	// Doko's conservative usability checks, and OCRs the rest.
	TextLayerPreferEmbedded TextLayerPolicy = "prefer_embedded"
)

// OCRConfig configures the OCR adapter and PDF text policy.
type OCRConfig struct {
	Provider  string   `yaml:"provider"`
	Languages []string `yaml:"languages"`
	// TextLayerPolicy selects how embedded PDF text is treated. Defaults to
	// always_ocr.
	TextLayerPolicy TextLayerPolicy `yaml:"text_layer_policy"`
	// SearchablePDF, when true, adds the OCR text as an invisible searchable
	// layer to the filed PDFs. Defaults to false.
	SearchablePDF bool `yaml:"searchable_pdf"`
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
		Filing: FilingConfig{
			Type:         string(domain.DestinationLocalFS),
			PathTemplate: "{scope}/{entity}/{category}/{year}/{document_date}_{issuer}_{document_type}.pdf",
		},
		OCR: OCRConfig{
			Provider:        "tesseract",
			TextLayerPolicy: TextLayerAlwaysOCR,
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
	if err := cfg.Validate(); err != nil {
		return cfg, fmt.Errorf("config: %w", err)
	}
	return cfg, nil
}

// Validate rejects inconsistent configuration early, at load time, instead of
// at first use.
func (c Config) Validate() error {
	if err := c.validateFiling(); err != nil {
		return err
	}
	if err := c.validateConnections(); err != nil {
		return err
	}
	if err := c.validateSources(); err != nil {
		return err
	}
	if err := c.validateAuth(); err != nil {
		return err
	}
	if err := c.validateOCR(); err != nil {
		return err
	}
	return c.validateOverlaps()
}

// validateOCR checks the OCR configuration.
func (c Config) validateOCR() error {
	switch c.OCR.TextLayerPolicy {
	case TextLayerAlwaysOCR, TextLayerPreferEmbedded:
	default:
		return fmt.Errorf("ocr.text_layer_policy must be always_ocr or prefer_embedded; got %q", c.OCR.TextLayerPolicy)
	}
	return nil
}

// validateFiling checks the single active filing destination.
func (c Config) validateFiling() error {
	f := c.Filing
	if f.ID == "" {
		return fmt.Errorf("filing.id is required")
	}
	switch domain.DestinationKind(f.Type) {
	case domain.DestinationLocalFS:
		if f.LocalFS == nil || f.LocalFS.Root == "" {
			return fmt.Errorf("filing.type localfs requires filing.localfs.root")
		}
		if f.OpenCloud != nil {
			return fmt.Errorf("filing.opencloud must not be set when filing.type is localfs")
		}
	case domain.DestinationOpenCloud:
		if f.OpenCloud == nil {
			return fmt.Errorf("filing.type opencloud requires filing.opencloud")
		}
		if f.LocalFS != nil {
			return fmt.Errorf("filing.localfs must not be set when filing.type is opencloud")
		}
		oc := f.OpenCloud
		if oc.Connection == "" || oc.SpaceID == "" || oc.Path == "" {
			return fmt.Errorf("filing.opencloud requires connection, space_id, and path")
		}
		if _, ok := c.Connections[oc.Connection]; !ok {
			return fmt.Errorf("filing.opencloud connection %q is not defined in connections", oc.Connection)
		}
	default:
		return fmt.Errorf("filing.type must be localfs or opencloud; got %q", f.Type)
	}
	if f.PathTemplate == "" {
		return fmt.Errorf("filing.path_template is required")
	}
	if f.CategoryView != nil {
		if domain.DestinationKind(f.Type) != domain.DestinationLocalFS {
			return fmt.Errorf("filing.category_view is only supported for localfs filing destinations")
		}
		switch domain.ViewMode(f.CategoryView.Mode) {
		case "", domain.ViewModeDisabled, domain.ViewModeSymlink, domain.ViewModeCopy:
		default:
			return fmt.Errorf("filing.category_view.mode must be one of disabled, symlink, copy; got %q",
				f.CategoryView.Mode)
		}
	}
	return nil
}

// validateConnections checks every named connection.
func (c Config) validateConnections() error {
	for name, conn := range c.Connections {
		if conn.Type != "opencloud" {
			return fmt.Errorf("connections.%s: unsupported type %q", name, conn.Type)
		}
		u, err := url.Parse(conn.URL)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return fmt.Errorf("connections.%s: url %q is not a valid absolute URL", name, conn.URL)
		}
		if u.User != nil {
			return fmt.Errorf("connections.%s: url must not contain credentials", name)
		}
		if u.Scheme != "https" && !isLocalhostHost(u.Hostname()) {
			return fmt.Errorf("connections.%s: url must use https", name)
		}
		switch conn.Auth.Type {
		case AuthAppToken:
			if conn.Auth.Username == "" || conn.Auth.Token.Empty() {
				return fmt.Errorf("connections.%s: app_token auth requires username and token", name)
			}
		case AuthClientCredentials:
			if conn.Auth.ClientID == "" || conn.Auth.ClientSecret.Empty() {
				return fmt.Errorf("connections.%s: client_credentials auth requires client_id and client_secret", name)
			}
			if conn.Auth.TokenURL == "" {
				return fmt.Errorf("connections.%s: client_credentials auth requires token_url", name)
			}
			if conn.Auth.Username != "" || !conn.Auth.Token.Empty() {
				return fmt.Errorf("connections.%s: username/token are app_token settings and must not be mixed into client_credentials", name)
			}
		case "":
			return fmt.Errorf("connections.%s: auth.type is required", name)
		default:
			return fmt.Errorf("connections.%s: auth.type must be app_token or client_credentials; got %q", name, conn.Auth.Type)
		}
		if conn.TLS.Insecure && u.Scheme == "https" {
			// Allowed but loudly discouraged; docs cover it.
			_ = conn.TLS.Insecure
		}
	}
	return nil
}

// validateSources checks every source and its type-specific block.
func (c Config) validateSources() error {
	seen := map[string]bool{}
	for _, src := range c.Sources {
		if src.Name == "" {
			return fmt.Errorf("sources: every source requires a name")
		}
		if seen[src.Name] {
			return fmt.Errorf("sources: duplicate source name %q", src.Name)
		}
		seen[src.Name] = true

		switch domain.SourceKind(src.Type) {
		case domain.SourceLocalFS:
			if src.OpenCloud != nil {
				return fmt.Errorf("sources.%s: opencloud block must not be set for a localfs source", src.Name)
			}
			if src.LocalFS == nil || src.LocalFS.Path == "" {
				return fmt.Errorf("sources.%s: localfs sources require localfs.path", src.Name)
			}
		case domain.SourceOpenCloud:
			if src.LocalFS != nil {
				return fmt.Errorf("sources.%s: localfs block must not be set for an opencloud source", src.Name)
			}
			if src.OpenCloud == nil {
				return fmt.Errorf("sources.%s: opencloud sources require an opencloud block", src.Name)
			}
			oc := src.OpenCloud
			if oc.Connection == "" || oc.SpaceID == "" || oc.Path == "" {
				return fmt.Errorf("sources.%s: opencloud requires connection, space_id, and path", src.Name)
			}
			if _, ok := c.Connections[oc.Connection]; !ok {
				return fmt.Errorf("sources.%s: opencloud connection %q is not defined in connections", src.Name, oc.Connection)
			}
			if conn := c.Connections[oc.Connection]; conn.Type != "opencloud" {
				return fmt.Errorf("sources.%s: connection %q is not an opencloud connection", src.Name, oc.Connection)
			}
		default:
			return fmt.Errorf("sources.%s: type must be localfs or opencloud; got %q", src.Name, src.Type)
		}

		switch domain.CompletionAction(src.Completion.Action) {
		case "", domain.CompletionKeep, domain.CompletionArchive, domain.CompletionDelete:
		default:
			return fmt.Errorf("sources.%s: completion.action must be keep, archive, or delete; got %q",
				src.Name, src.Completion.Action)
		}
		if src.Completion.ArchivePath != "" {
			if filepath.IsAbs(src.Completion.ArchivePath) || strings.HasPrefix(filepath.ToSlash(filepath.Clean(src.Completion.ArchivePath)), "../") {
				return fmt.Errorf("sources.%s: completion.archive_path must stay inside the source root", src.Name)
			}
		}
		// Remote sources default to keep; destructive completion on a
		// remote requires explicit configuration, which the value itself is.
	}
	return nil
}

// validateAuth checks the access configuration.
func (c Config) validateAuth() error {
	if c.Auth.OIDC != nil {
		o := c.Auth.OIDC
		if o.Issuer == "" || o.ClientID == "" || o.RedirectURL == "" {
			return fmt.Errorf("auth.oidc requires issuer, client_id, and redirect_url")
		}
	}
	if len(c.Auth.AllowedGroups) > 0 && c.Auth.OIDC == nil {
		return fmt.Errorf("auth.allowed_groups requires auth.oidc to be configured")
	}
	return nil
}

// validateOverlaps rejects locations that would let filing or views observe
// or clobber inputs.
func (c Config) validateOverlaps() error {
	var view string
	if c.Filing.CategoryView != nil && c.Filing.CategoryView.Root != "" {
		view = c.Filing.CategoryView.Root
		if domain.ViewMode(c.Filing.CategoryView.Mode) != domain.ViewModeDisabled {
			// The category view is a derived tree of the canonical documents.
			// Sharing a location with the filing destination, managed storage,
			// or a monitored source would let view rebuilds observe or clobber
			// inputs.
			viewAbs := absPath(view)
			for _, name := range []struct{ label, path string }{
				{"filing.localfs.root", c.filingRoot()},
				{"storage.root", c.Storage.Root},
			} {
				if name.path == "" {
					continue
				}
				if pathsOverlap(viewAbs, absPath(name.path)) {
					return fmt.Errorf("filing.category_view.root %q overlaps %s %q",
						view, name.label, name.path)
				}
			}
			for _, src := range c.Sources {
				if src.LocalFS == nil {
					continue
				}
				if pathsOverlap(viewAbs, absPath(src.LocalFS.Path)) {
					return fmt.Errorf("filing.category_view.root %q overlaps source %q (%q)",
						view, src.Name, src.LocalFS.Path)
				}
			}
		}
	}

	// Local sources must not monitor the filing root or managed storage.
	filingRoot := absPath(c.filingRoot())
	storageRoot := absPath(c.Storage.Root)
	for _, src := range c.Sources {
		if src.LocalFS == nil {
			continue
		}
		root := absPath(src.LocalFS.Path)
		if root == "" {
			continue
		}
		for _, name := range []struct{ label, path string }{
			{"filing.localfs.root", filingRoot},
			{"storage.root", storageRoot},
		} {
			if name.path != "" && (containsPath(name.path, root) || containsPath(root, name.path)) {
				return fmt.Errorf("sources.%s: path %q overlaps %s", src.Name, src.LocalFS.Path, name.label)
			}
		}
	}
	return nil
}

// filingRoot returns the configured local filing root, or "" for remote
// destinations.
func (c Config) filingRoot() string {
	if c.Filing.LocalFS != nil {
		return c.Filing.LocalFS.Root
	}
	return ""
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

// isLocalhostHost reports whether development hosts may use http.
func isLocalhostHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}
