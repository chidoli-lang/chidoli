package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

const exports = `struct World {
    shots: Pool[i64]
}

export "game_start"

export "game_open" fn open(a: mut Arena) -> World {
    return World{shots: alloc_pool(mut a, 4)}
}

export "game_step" fn step(n: i64) -> i64 {
    return n + 1
}
`

func TestExportCommands(t *testing.T) {
	bin := testCLI(t)
	const program = exports + `
fn first[T](a: mut Arena, v: ref T) -> T {
    let xs = alloc_filled(mut a, 3, copy(v))
    return copy(xs[0])
}

fn main() {
    arena a(256) {
        var xs = alloc_filled(mut a, 4, step(6))
        let row = first(mut a, [10, 11])
        print(xs[2] + row[1])
    }
}
`
	for _, tc := range []struct {
		source, command string
		exit            int
		text            string
	}{
		{exports, "check", 0, ""},
		{exports, "check --c-header", 0, "#ifndef CHIDOLI_HEADER_game_start\n"},
		{exports, "build", 1, "error[E3006]"},
		{exports, "run", 1, "error[E3006]"},
		{exports, "build --library", 2, "usage error: build --library is not yet implemented\n"},
		{"fn main() {}\n", "build --library", 2, "usage error: build --library is not yet implemented\n"},
		{program, "build", 0, ""},
		{program, "run", 0, "18\n"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			path := writeModules(t, map[string]string{"main": tc.source})
			cmd := testCommand(t, bin, append(strings.Fields(tc.command), path)...)
			cmd.Dir = filepath.Dir(path)
			out, err := cmd.CombinedOutput()
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.exit || !strings.HasPrefix(string(out), tc.text) ||
				(tc.exit == 2 || tc.command == "run" && tc.exit == 0) && string(out) != tc.text {
				t.Fatalf("%s: %v, output %q", tc.command, err, out)
			}
		})
	}
}

func TestExportModules(t *testing.T) {
	for _, tc := range []struct{ main, other, want string }{
		{"fn main() {}", "export \"b_f\" fn f() {}", "error[E3012] OTHER:1:1"},
		{"fn main() {}", "export \"_bad\"", "error[E3012] OTHER:1:1"},
		{exports, "extern \"game_step\" fn next()", "error[E3007] MAIN:13:8"},
	} {
		src := "import other\n\n" + tc.main
		path := writeModules(t, map[string]string{"main": src, "other": tc.other})
		want := strings.NewReplacer("MAIN", path, "OTHER", filepath.Join(filepath.Dir(path), "other.chi")).Replace(tc.want)
		var out, diag bytes.Buffer
		if code := checkSource(options{command: "check", source: path}, []byte(src), &out, &diag); code != 1 || !strings.HasPrefix(diag.String(), want) || strings.Count(diag.String(), "error[") != 1 {
			t.Fatalf("got %d, %s, want %s", code, &diag, want)
		}
	}
}
