package tesseract

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// DefaultTimeout bounds a single subprocess invocation when the caller's
// context carries no deadline of its own.
const DefaultTimeout = 2 * time.Minute

// ErrBinaryNotFound reports that a required external tool is not on PATH (or
// is not executable), so the adapter cannot be constructed.
var ErrBinaryNotFound = errors.New("ocr binary not found")

// locateBinary resolves name to an absolute path. A lookup failure is reported
// with ErrBinaryNotFound so callers can test for a missing dependency with
// errors.Is.
func locateBinary(tool, name string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("%s: %w: %q: %v", tool, ErrBinaryNotFound, name, err)
	}
	return path, nil
}

// run executes name with args and returns its standard output.
//
// No shell is involved: every element of args is passed to the child process
// verbatim. A non-zero exit status is reported as an error that includes the
// captured standard error, because both tesseract and pdftoppm explain failures
// (missing language data, unreadable files, ...) on stderr. A cancelled or
// expired context is reported as the context error so that errors.Is works.
func run(ctx context.Context, timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := contextWithTimeout(ctx, timeout)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(name), ctxErr)
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			if msg := strings.TrimSpace(stderr.String()); msg != "" {
				return nil, fmt.Errorf("%s: %w: %s", filepath.Base(name), err, msg)
			}
		}
		return nil, fmt.Errorf("%s: %w", filepath.Base(name), err)
	}
	return stdout.Bytes(), nil
}

// contextWithTimeout returns ctx unchanged when it already carries a deadline
// (or when timeout disables the default), otherwise it derives a bounded
// context from it.
func contextWithTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return ctx, func() {}
	}
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, timeout)
}
