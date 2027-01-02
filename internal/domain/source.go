package domain

import "time"

// SourceKind discriminates the connector type of a monitored location.
type SourceKind string

const (
	// SourceLocalFS is a local directory source.
	SourceLocalFS SourceKind = "localfs"
	// SourceOpenCloud is a remote OpenCloud space directory source.
	SourceOpenCloud SourceKind = "opencloud"
)

// SourceSetting keys for type-specific source settings, stored in the
// settings jsonb column and populated from configuration.
const (
	// SourceSettingConnection names the connection a remote source uses.
	SourceSettingConnection = "connection"
	// SourceSettingSpaceID is the remote space id a remote source reads.
	SourceSettingSpaceID = "space_id"
)

// CompletionAction controls what happens to a source file after it has been
// fully acquired and its acquisition is durably recorded.
type CompletionAction string

const (
	// CompletionKeep leaves the source file untouched. This is the default
	// for remote sources; retention is the operator's business.
	CompletionKeep CompletionAction = "keep"
	// CompletionArchive moves the source file into a hidden processed
	// directory inside the source, preserving it. This is the default for
	// local sources (historical behavior).
	CompletionArchive CompletionAction = "archive"
	// CompletionDelete removes the source file. Explicit opt-in only; Doko
	// never deletes remote originals unless this is configured.
	CompletionDelete CompletionAction = "delete"
)

// SourceCompletion describes post-acquisition source handling.
type SourceCompletion struct {
	Action CompletionAction
	// ArchivePath is the directory (relative to the source root) into which
	// archived files are moved. Defaults to ".processed". The archiving
	// adapter must reject absolute or escaping values.
	ArchivePath string
}

// DefaultArchivePath is the archive directory used when none is configured.
const DefaultArchivePath = ".processed"

// ResolvedArchivePath returns the archive directory to use, defaulting to
// DefaultArchivePath when empty.
func (c SourceCompletion) ResolvedArchivePath() string {
	if c.ArchivePath == "" {
		return DefaultArchivePath
	}
	return c.ArchivePath
}

// IncludeExclude selects which files a source will consider.
type IncludeExclude struct {
	Include   []string `yaml:"include" json:"include"`
	Exclude   []string `yaml:"exclude" json:"exclude"`
	Recursive bool     `yaml:"recursive" json:"recursive"`
}

// Source is a monitored location from which incoming documents are ingested.
type Source struct {
	ID   ID
	Name string
	Kind SourceKind

	// Path is the connector-specific primary locator: a local directory for
	// localfs sources, or the remote directory path (e.g. "/Inbox") for
	// opencloud sources.
	Path string

	// Settings carries type-specific settings (connection name, space id)
	// that only the connector interprets; the core persists and passes them
	// through opaquely.
	Settings map[string]string

	// PollInterval is how often the connector reconciles the location. Local
	// connectors may additionally use filesystem notifications, but polling
	// remains authoritative.
	PollInterval time.Duration

	// Patterns selects candidate files.
	Patterns IncludeExclude

	// Completion determines what happens to a source file after successful
	// acquisition.
	Completion SourceCompletion

	// RoutingProfile selects the routing rules used to file documents from
	// this source.
	RoutingProfile ID

	// ScanBatchMode indicates whether files from this source accumulate in a
	// scan batch until the user declares the batch complete.
	ScanBatchMode bool

	CreatedAt time.Time
	UpdatedAt time.Time
}
