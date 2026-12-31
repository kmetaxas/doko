package domain

import "time"

// ViewMode selects how an alternate filesystem view publishes each filed
// document. The canonical filed PDF is always authoritative; view entries
// are derived and rebuildable.
type ViewMode string

const (
	// ViewModeDisabled creates no view entries.
	ViewModeDisabled ViewMode = "disabled"
	// ViewModeSymlink links to the canonical filed PDF. It requires a
	// symlink-capable filesystem.
	ViewModeSymlink ViewMode = "symlink"
	// ViewModeCopy publishes a separate file with identical contents. It
	// works on any filesystem (including plain SMB shares) at the cost of
	// duplicated storage.
	ViewModeCopy ViewMode = "copy"
)

// CategoryView is the identifier of the category-first alternate view.
const CategoryView = "category"

// ViewEntry records one filesystem object doko created in an alternate view.
//
// Entries are the ownership record that makes views safely rebuildable and
// prunable: only objects with a matching entry may be replaced or removed.
// The filesystem is inspected before every mutation; an object whose content
// or kind no longer matches the record is reported as a conflict instead of
// being overwritten.
type ViewEntry struct {
	ID         ID
	DocumentID ID
	// View identifies the view this entry belongs to (e.g. CategoryView).
	View string
	// Root is the view root (absolute) the entry was created under. Entries
	// under a root that is no longer configured become prunable.
	Root string
	// RelPath is the entry's path relative to Root.
	RelPath string
	// Mode is the view mode the entry was created with. When the configured
	// mode changes, the entry is replaced and its record updated.
	Mode ViewMode
	// Target is the absolute path of the canonical filed file this entry
	// was derived from (symlink target or copy source).
	Target string
	// Fingerprint is the hex SHA-256 of the entry content at creation time
	// (copy mode); empty for symlinks.
	Fingerprint string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}
