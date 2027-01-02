package opencloud

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// Typed errors shared by the OpenCloud adapters. Callers distinguish them
// with errors.Is; the journal and lazy validation map them to behavior.
var (
	// ErrUnauthenticated reports rejected credentials (401). Retrying
	// without operator intervention is pointless.
	ErrUnauthenticated = errors.New("opencloud: unauthenticated")
	// ErrPermissionDenied reports missing permissions (403). The file may
	// still exist; this is not proof of deletion.
	ErrPermissionDenied = errors.New("opencloud: permission denied")
	// ErrNotFound reports a missing resource (404). It may still be a
	// permissions artifact for hidden shares; it is not proof of deletion.
	ErrNotFound = errors.New("opencloud: not found")
	// ErrAlreadyExists reports a destination that already exists.
	ErrAlreadyExists = errors.New("opencloud: already exists")
	// ErrPreconditionFailed reports a failed WebDAV precondition (412),
	// such as a MOVE with Overwrite: F onto an existing file.
	ErrPreconditionFailed = errors.New("opencloud: precondition failed")
	// ErrConflict reports a conflict the server expressed differently.
	ErrConflict = errors.New("opencloud: conflict")
	// ErrProcessing reports a file still being processed by the server
	// (425 Too Early).
	ErrProcessing = errors.New("opencloud: still processing")
	// ErrRateLimited reports 429 responses.
	ErrRateLimited = errors.New("opencloud: rate limited")
	// ErrUnavailable reports transient server or network failures (5xx,
	// timeouts).
	ErrUnavailable = errors.New("opencloud: unavailable")
	// ErrTooLarge reports a file exceeding the configured size limit.
	ErrTooLarge = errors.New("opencloud: file exceeds limit")
)

// httpStatusError maps an HTTP response to a typed error. The status line is
// included; response bodies are not trusted into logs.
func httpStatusError(resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return fmt.Errorf("%w: %s", ErrUnauthenticated, resp.Status)
	case http.StatusForbidden:
		return fmt.Errorf("%w: %s", ErrPermissionDenied, resp.Status)
	case http.StatusNotFound:
		return fmt.Errorf("%w: %s", ErrNotFound, resp.Status)
	case http.StatusConflict:
		return fmt.Errorf("%w: %s", ErrConflict, resp.Status)
	case http.StatusPreconditionFailed:
		return fmt.Errorf("%w: %s", ErrPreconditionFailed, resp.Status)
	case http.StatusTooEarly:
		return fmt.Errorf("%w: %s", ErrProcessing, resp.Status)
	case http.StatusTooManyRequests:
		return fmt.Errorf("%w: %s", ErrRateLimited, resp.Status)
	case http.StatusInsufficientStorage:
		return fmt.Errorf("%w: %s", ErrUnavailable, resp.Status)
	case http.StatusMethodNotAllowed, http.StatusNotImplemented, http.StatusBadGateway:
		return fmt.Errorf("%w: %s", ErrUnavailable, resp.Status)
	}
	if resp.StatusCode >= 500 {
		return fmt.Errorf("%w: %s", ErrUnavailable, resp.Status)
	}
	return fmt.Errorf("opencloud: unexpected response %s", resp.Status)
}

// decodeJSONBody decodes a JSON response body.
func decodeJSONBody(r io.Reader, v any) error {
	data, err := io.ReadAll(io.LimitReader(r, 1<<20))
	if err != nil {
		return fmt.Errorf("opencloud: read body: %w", err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("opencloud: decode body: %w", err)
	}
	return nil
}
