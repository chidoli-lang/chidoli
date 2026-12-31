package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/interp"
)

func TestRunCaughtStopFollowedByFinalStop(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	helperPath := filepath.Join(dir, "helper.chi")
	const helperSrc = `pub fn boom() -> i64 {
    assert(false)
    return 0
}
`
	if err := os.WriteFile(helperPath, []byte(helperSrc), 0o600); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, "stops.chi")
	const src = `import helper

fn main() {
    arena a(0) {
        let r = attempt(mut a, helper.boom())
    }
    assert(false)
}
`
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	code := Run([]string{path}, "v0.6.0", interp.RunOptions{
		WriteLine: func([]byte) error { return nil },
	}, &stderr)
	if code != 101 {
		t.Fatalf("exit code = %d, want 101 (stderr=%q)", code, stderr.String())
	}

	lines := strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("stderr lines = %q, want 2 lines", stderr.String())
	}
	wantFirst := "stop[R0301] " + helperPath + ":2:5: "
	wantSecond := "stop[R0301] " + path + ":7:5: "
	if !strings.HasPrefix(lines[0], wantFirst) {
		t.Fatalf("line 1 = %q, want prefix %q", lines[0], wantFirst)
	}
	if !strings.HasPrefix(lines[1], wantSecond) {
		t.Fatalf("line 2 = %q, want prefix %q", lines[1], wantSecond)
	}
}
