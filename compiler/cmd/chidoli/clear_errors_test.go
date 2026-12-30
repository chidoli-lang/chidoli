package main

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func TestDiagnosticQualifiedTypes(t *testing.T) {
	const module = "pub struct Item {\n    weight: i32\n}\n"
	path := writeModules(t, map[string]string{"east": module, "west": module})
	const source = `import east
import west

fn accept(v: Option[east.Item]) {}

fn main() {
    let item: west.Item = zeroed()
    let some = Some(item)
    accept(some)
}
`
	testFile(t, path, source, 0600)
	var stderr bytes.Buffer
	want := fmt.Sprintf("error[E4001] %s:9:12: expected Option[east.Item], found Option[west.Item]\n", path)
	if exit := run([]string{"check", path}, &stderr); exit != 1 || stderr.String() != want {
		t.Fatalf("check = %d, %q, want 1, %q", exit, &stderr, want)
	}
}

func TestArenaStopDetails(t *testing.T) {
	const source = `fn main() {
    arena a(64) {
        let buf: []u8 = @alloc_zeroed(mut a, 100)
    }
}
`
	const padding = `fn main() {
    arena a(64) {
        let first: []u8 = alloc_zeroed(mut a, 1)
        let buf: []i64 = @alloc_zeroed(mut a, 8)
    }
}
`
	const caught = `fn allocate(a: mut Arena) -> i64 {
    let buf: []u8 = @alloc_zeroed(mut a, 100)
    return buf.len
}

fn main() {
    arena a(64) {
        arena scratch(16) {
            let result = attempt(mut scratch, allocate(mut a))
            match result {
                Ok(count) {
                    print(count)
                }
                Err(stop) {
                    print(stop.code)
                }
            }
        }
    }
}
`
	const snapshot = `fn step(a: mut i64, b: mut i64) -> i64 {
    return a + b
}

fn main() {
    var a = 1
    var b = 2
    arena scratch(4) {
        let result = @attempt(mut scratch, step(mut a, mut b))
    }
}
`
	// Both products of this pool are multiples of 2^64.
	const poolOverflow = `fn main() {
    arena a(64) {
        var p: Pool[u32] = @alloc_pool(mut a, 4611686018427387904)
    }
}
`
	// 2^26 slots and rows of 16 bytes together fill the largest arena.
	const poolBudget = `fn main() {
    arena a(1073741824) {
        var p: Pool[u32] = alloc_pool(mut a, 67108864)
        print(p.rows.len)
    }
    arena a(1073741824) {
        var p: Pool[u32] = @alloc_pool(mut a, 67108865)
    }
}
`
	const mapRequest = `fn main() {
    arena a(64) {
        let first: []u8 = alloc_zeroed(mut a, 1)
        let m: Map[u8, i64] = @alloc_map(mut a, 4)
    }
}
`
	const columns = `fn main() {
    arena a(1) {
        let first: []u8 = alloc_zeroed(mut a, 1)
        let rows: soa []Vec3 = @alloc_zeroed(mut a, 5)
    }
}
`
	const alignedColumns = `struct Row {
    a: u8
    b: i64
    c: u8
}

fn main() {
    arena a(1) {
        let first: []u8 = alloc_zeroed(mut a, 1)
        let rows: soa []Row = @alloc_zeroed(mut a, 3)
    }
}
`
	for _, tc := range []struct {
		name, source, message, stdout string
		exit                          int
	}{
		{"plain", source, "allocation needs 100 bytes, 64 bytes remain", "", 101},
		{"padding", padding, "allocation needs 71 bytes, 63 bytes remain", "", 101},
		{"overflow", strings.Replace(padding, "mut a, 8)", "mut a, 9223372036854775807)", 1), "allocation request does not fit in i64", "", 101},
		{"caught", caught, "allocation needs 100 bytes, 64 bytes remain", "503\n", 0},
		{"snapshot total", snapshot, "allocation needs 16 bytes, 4 bytes remain", "", 101},
		{"map total", mapRequest, "allocation needs 71 bytes, 63 bytes remain", "", 101},
		{"pool overflow", poolOverflow, "allocation request does not fit in i64", "", 101},
		{"pool budget", poolBudget, "allocation needs 1073741844 bytes, 1073741824 bytes remain", "0\n", 101},
		{"column pre-check", columns, "allocation needs 63 bytes, 0 bytes remain", "", 101},
		{"column full check", strings.Replace(columns, "a(1)", "a(9)", 1), "allocation needs 63 bytes, 8 bytes remain", "", 101},
		{"column padding", alignedColumns, "allocation needs 47 bytes, 0 bytes remain", "", 101},
		{"column overflow", strings.Replace(columns, "mut a, 5)", "mut a, 4611686018427387904)", 1), "allocation request does not fit in i64", "", 101},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, after, _ := strings.Cut(tc.source, "@")
			line, column := strings.Count(before, "\n")+1, len(before)-strings.LastIndexByte(before, '\n')
			exe, path := buildProgram(t, before+after, "--sanitize")
			cmd := testCommand(t, exe)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if tc.exit == 0 && err != nil {
				t.Fatal(err)
			} else if tc.exit != 0 {
				checkExit(t, err, tc.exit)
			}
			want := "stop[R0503] " + path + ":" + strconv.Itoa(line) + ":" + strconv.Itoa(column) + ": " + tc.message + "\n"
			if stderr.String() != want || string(out) != tc.stdout {
				t.Fatalf("got stdout %q and stderr %q, want %q and %q", out, &stderr, tc.stdout, want)
			}
		})
	}
}
