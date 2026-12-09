package domain

import "time"

// EntityKind discriminates whether a registered entity is a person or a
// company. It determines the "scope" of a document during routing.
type EntityKind string

const (
	EntityPerson  EntityKind = "person"
	EntityCompany EntityKind = "company"
)

// Entity is a known person or company that documents can concern. The issuer
// of a document is never used alone to decide the entity: a configurable
// registry of entities, aliases, and identifiers resolves ownership.
type Entity struct {
	ID   ID
	Kind EntityKind
	Name string
	// Aliases are alternative spellings the classifier may encounter.
	Aliases []string
	// Identifiers are account numbers, national identifiers, or other values
	// that strongly associate a document with this entity.
	Identifiers []string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Scope returns the routing scope for the entity ("person" or "company"). It
// is the {scope} placeholder value in a routing template.
func (e Entity) Scope() EntityKind {
	if e.Kind == EntityCompany {
		return EntityCompany
	}
	return EntityPerson
}
