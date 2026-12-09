// Package domain contains the core value objects and entities of Doko.
//
// These types are the shared contract used by the application services, the
// infrastructure adapters, and all three transports. They must not depend on
// any particular transport, database driver, or AI provider.
package domain

// ID is a unique identifier for a Doko entity. It is an opaque string that
// carries no meaning and is typically a UUIDv4.
type ID string

// NewID returns a new unique identifier.
func NewID() ID { return ID(newUUID()) }
