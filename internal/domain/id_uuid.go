package domain

import "github.com/google/uuid"

// newUUID returns a new random (version 4) UUID string.
func newUUID() string {
	return uuid.NewString()
}

// ParseID validates and normalizes an identifier from an external string.
func ParseID(s string) (ID, error) {
	if _, err := uuid.Parse(s); err != nil {
		return "", err
	}
	return ID(s), nil
}
