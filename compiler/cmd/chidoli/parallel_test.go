package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParallelTranslationRefusal(t *testing.T) {
	const source = `fn tick(n: i64) {}

fn main() {
    parallel p in parts(2, 1) {
        tick(p.index)
    }
}
`
	dir := t.TempDir()
	path := filepath.Join(dir, "parts.chi")
	output := filepath.Join(dir, "program")
	cFile := filepath.Join(dir, "program.c")
	write := func(src string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(source)
	var stderr bytes.Buffer
	if code := run([]string{"check", path}, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("check exited %d with %q", code, &stderr)
	}
	for _, args := range [][]string{
		{"build", "-o", output, "--emit-c", cFile, path},
		{"run", path},
	} {
		stderr.Reset()
		if code := run(args, &stderr); code != 2 || stderr.String() != "usage error: translation of parallel statements is not implemented\n" {
			t.Fatalf("%s exited %d with %q", args[0], code, &stderr)
		}
	}
	write(strings.Replace(source, "p.index", "p.end", 1))
	for _, command := range []string{"build", "check", "run"} {
		stderr.Reset()
		args := []string{command}
		if command == "build" {
			args = append(args, "-o", output)
		}
		if code := run(append(args, path), &stderr); code != 1 || !strings.HasPrefix(stderr.String(), "error[E4005] ") {
			t.Fatalf("%s exited %d with %q", command, code, &stderr)
		}
	}
	for _, path := range []string{output, cFile} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("translation left %s with stat error %v", path, err)
		}
	}
}
