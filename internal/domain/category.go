package domain

import "time"

// Category is a filing category, arranged in a tree: a category with an empty
// ParentID is a root. Documents are assigned to a category (by the AI or a
// user) and filed under its full nested path.
type Category struct {
	ID        ID
	Name      string
	ParentID  ID
	CreatedAt time.Time
	UpdatedAt time.Time
}

// IsRoot reports whether the category has no parent.
func (c Category) IsRoot() bool { return c.ParentID == "" }
