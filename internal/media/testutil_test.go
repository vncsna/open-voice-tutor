//go:build linux

package media

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeExecutable creates an executable POSIX shell script in dir.
func writeExecutable(t *testing.T, dir, name, script string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake %s: %v", name, err)
	}
	return path
}

// fakePathEnv returns an environment PATH containing dir first.
func prependPath(dir string) string {
	return dir + string(os.PathListSeparator) + os.Getenv("PATH")
}

func readLog(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatalf("read fake log: %v", err)
	}
	return string(data)
}

func lastArgScript(t *testing.T, name string) string {
	t.Helper()
	// Every fake screenshot tool writes an image to its final argument and
	// logs its full command line.
	return `#!/bin/sh
echo "` + name + ` $*" >> "$FAKE_LOG"
for last; do :; done
printf 'FAKE-IMAGE-DATA' > "$last"
`
}

func requireContains(t *testing.T, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Errorf("output %q does not contain %q", got, want)
	}
}
