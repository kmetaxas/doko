package domain

import "time"

// SourceKind discriminates the connector type of a monitored location.
type SourceKind string

const (
	SourceLocal SourceKind = "local"
	SourceSFTP  SourceKind = "sftp"
)

// CopyMode controls what happens to a source file after it has been fully
// acquired and its configured completion condition is met.
type CopyMode string

const (
	// CopyModeCopy leaves the source file in place. This is the default.
	CopyModeCopy CopyMode = "copy"
	// CopyModeMove removes the source file after successful acquisition.
	CopyModeMove CopyMode = "move"
)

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

	// Path is the local directory or SFTP path being monitored.
	Path string

	// PollInterval is how often the connector reconciles the location. Local
	// connectors may additionally use filesystem notifications, but polling
	// remains authoritative.
	PollInterval time.Duration

	// Patterns selects candidate files.
	Patterns IncludeExclude

	// CopyMode determines copy-vs-move behavior on completion.
	CopyMode CopyMode

	// RoutingProfile selects the routing rules used to file documents from
	// this source.
	RoutingProfile ID

	// ScanBatchMode indicates whether files from this source accumulate in a
	// scan batch until the user declares the batch complete.
	ScanBatchMode bool

	CreatedAt time.Time
	UpdatedAt time.Time
}
