package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestLiteralTablesOptimizedBuild(t *testing.T) {
	table := func(first, last string) string {
		return "[" + strings.Repeat(first+", ", 63) + last + "]"
	}
	vectors := table("Vec3{x: 0.1, y: 2.0, z: 3.0}", "Vec3{x: 4.0, y: 5.0, z: 6.0}")
	source := `struct Tag[T] {
    value: i64
}

let vectors: [64]Vec3 = ` + vectors + `

fn read[T](input: T) -> i64 {
    let tags: [64]Tag[T] = ` + table("Tag{value: 1}", "Tag{value: 2}") + `
    return tags[0].value + tags[63].value
}

fn main() {
    assert(read(u8(0)) == 3 and read(0) == 3)
    let local: [64]Vec3 = ` + vectors + `
    assert(vectors[0].x == 0.1 and vectors[63].z == 6.0)
    assert(local[0].x == 0.1 and local[63].z == 6.0)

    for i in 0..2 {
        var a: [64]i64 = ` + table("7", "11") + `
        assert(a[0] == 7 and a[63] == 11)
        a[0] = i
        a[63] = i + 1
        assert(a[0] == i and a[63] == i + 1)
        defer print(i)
        match Some(i) {
            Some(value) {
                assert(value == i)
                continue
            }
            None {
                assert(false)
            }
        }
    }
}
`
	cFile := filepath.Join(t.TempDir(), "tables.c")
	runProgram(t, source, "0\n1\n", "", "--no-cache", "--emit-c", cFile)
	data, err := os.ReadFile(cFile)
	if err != nil {
		t.Fatal(err)
	}
	code := string(data)
	tables := regexp.MustCompile(`(?m)^static const [^\n]+ chd_literal_table_\d+ = `).FindAllString(code, -1)
	if len(tables) != 4 {
		t.Errorf("got %d local tables, want one per generic instance, one for Vec3 and one for the loop", len(tables))
	}
	if !regexp.MustCompile(`(?m)^static const [^\n]+ chdu_vectors = `).MatchString(code) {
		t.Error("global Vec3 table has no static initializer")
	}
	// The shared defer exit makes the emitter write the loop in two passes.
	if !regexp.MustCompile(`chdt_M[0-9a-z]+: goto`).MatchString(code) {
		t.Error("missing shared match exit")
	}
}
