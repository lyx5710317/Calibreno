// Package tooltest builds a native stand-in for the shell fixtures on Windows.
package tooltest

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func Build(t *testing.T, signedIn bool) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake.exe")
	args := []string{"build", "-o", path}
	if signedIn {
		args = append(args, "-ldflags=-X=main.signedIn=yes")
	}
	args = append(args, "dalibre/internal/plugin/testdata/tooltest/fake")
	if out, err := exec.CommandContext(t.Context(), "go", args...).CombinedOutput(); err != nil {
		t.Fatalf("build test tool: %v\n%s", err, out)
	}
	return path
}
