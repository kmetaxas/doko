package tesseract

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestContextWithTimeoutRespectsExistingDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	bounded, cancelBounded := contextWithTimeout(ctx, time.Hour)
	defer cancelBounded()
	if bounded != ctx {
		t.Error("contextWithTimeout replaced a context that already had a deadline")
	}

	deadline, ok := bounded.Deadline()
	if !ok {
		t.Fatal("bounded context has no deadline")
	}
	if remaining := time.Until(deadline); remaining > time.Minute {
		t.Errorf("deadline extends beyond the caller's deadline: %v", remaining)
	}
}

func TestContextWithTimeoutAddsDefault(t *testing.T) {
	bounded, cancel := contextWithTimeout(context.Background(), time.Minute)
	defer cancel()

	if _, ok := bounded.Deadline(); !ok {
		t.Fatal("contextWithTimeout returned a context without a deadline")
	}
}

func TestRunReportsExitStatusAndStderr(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test helper script requires a POSIX shell")
	}
	script := writeScript(t, "#!/bin/sh\nprintf 'boom: %s' \"$1\" >&2\nexit 3\n")

	// The argument contains a shell metacharacter; it must reach the child
	// verbatim because run never performs shell interpolation.
	_, err := run(context.Background(), time.Minute, script, "a;b")
	if err == nil {
		t.Fatal("run: got nil error, want an error for a failing command")
	}
	message := err.Error()
	if !strings.Contains(message, "boom") {
		t.Errorf("error = %v, want it to include stderr", err)
	}
	if !strings.Contains(message, "a;b") {
		t.Errorf("error = %v, want the argument to be passed verbatim", err)
	}
	if !strings.Contains(message, "exit status 3") {
		t.Errorf("error = %v, want it to include the exit status", err)
	}
}

func TestRunHonorsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := run(ctx, time.Minute, "/nonexistent/binary")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("run error = %v, want context.Canceled", err)
	}
}

func TestRunReturnsStdout(t *testing.T) {
	script := writeScript(t, "#!/bin/sh\nprintf 'hello'\n")

	out, err := run(context.Background(), time.Minute, script)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if string(out) != "hello" {
		t.Errorf("stdout = %q, want %q", out, "hello")
	}
}

// writeScript writes an executable shell script and returns its path.
func writeScript(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("test helper script requires a POSIX shell")
	}
	path := filepath.Join(t.TempDir(), "tool.sh")
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}
	return path
}
