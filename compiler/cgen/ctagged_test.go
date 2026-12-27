package cgen

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCTaggedPayloads(t *testing.T) {
	const source = `type Count = distinct i64

struct Row {
    count: Count
}

union Leaf {
    Empty
}

union Value {
    Empty
    Number(Count)
    Record(Row)
    Array([2]u8)
    ZeroLength([0]u8)
    Nested(Leaf)
    Handle(Handle[Row])
    Vector(Vec2)
    Lane(f32x4)
}

resource File

extern "open_file" fn open_file() -> Option[File]

fn inspect(value: ref Value) {
    match copy(value) {
        Value.Empty {}
        Value.Number(n) {}
        Value.Record(row) {}
        Value.Array(array) {}
        Value.ZeroLength(empty) {}
        Value.Nested(nested) {}
        Value.Handle(handle) {}
        Value.Vector(vector) {}
        Value.Lane(lane) {}
    }
}

fn main() {
    let value = Value.Record(Row{count: Count(1)})
    inspect(value)
}
`
	code := translateConstantData(t, source)
	for tag, tc := range []struct {
		typ, binding string
		wrapped      bool
	}{
		{},
		{"int64_t", "n", false},
		{"chdu_Row", "row", true},
		{"chd_arr_0", "array", true},
		{"chd_arr_1", "empty", true},
		{"chdu_Leaf", "nested", true},
		{"chd_handle", "handle", true},
		{"chd_vec2", "vector", true},
		{"chd_f32x4", "lane", true},
	} {
		if tc.typ == "" {
			continue
		}
		field := fmt.Sprintf("e%d", tag)
		declaration, access := field, field
		if tc.wrapped {
			declaration += "[1]"
			access += "[0]"
		}
		if !strings.Contains(code, tc.typ+" "+declaration+";\n") {
			t.Errorf("missing declaration of %s %s", tc.typ, declaration)
		}
		start := fmt.Sprintf("const %s chdu_%s = ", tc.typ, tc.binding)
		_, rest, found := strings.Cut(code, start)
		value, _, _ := strings.Cut(rest, ";")
		if !found || !strings.HasSuffix(value, ".u."+access) {
			t.Errorf("expected %s to read .u.%s, got %q", tc.binding, access, value)
		}
	}
	for _, want := range []string{"chdu_File e1;\n", ".u.e1 = p", ".u.e2[0] = chdt_"} {
		if !strings.Contains(code, want) {
			t.Errorf("missing generated C %q", want)
		}
	}
}

func TestCNestedTaggedPayloads(t *testing.T) {
	const levels = 40
	var source strings.Builder
	source.WriteString("union Tree0 {\n    Empty\n}\n\n")
	for level := 1; level <= levels; level++ {
		fmt.Fprintf(&source, `struct Left%d {
    child: Tree%d
}

struct Right%[1]d {
    child: Tree%[2]d
}

union Tree%[1]d {
    Left(Left%[1]d)
    Right(Right%[1]d)
    Empty
}

`, level, level-1)
	}
	fmt.Fprintf(&source, "fn main() {\n    var tree: Tree%d\n    tree = Tree%[1]d.Empty\n}\n", levels)
	code := translateConstantData(t, source.String())
	for level := 1; level <= levels; level++ {
		want := fmt.Sprintf("typedef struct { uint32_t tag; union {\nchdu_Left%d e0[1];\nchdu_Right%[1]d e1[1];\n} u; } chdu_Tree%[1]d;\n", level)
		if !strings.Contains(code, want) {
			t.Errorf("Tree%d does not have two wrapped payloads", level)
		}
	}
	if !strings.Contains(code, "chdu_Tree40 chdu_tree;") {
		t.Error("missing uninitialized local of the deepest type")
	}
	t.Run("Clang", func(t *testing.T) {
		clang, err := exec.LookPath("clang")
		if err != nil {
			t.Skip("Clang is unavailable")
		}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, clang, "-std=c11", "-O2",
			"-Werror=missing-braces", "-Werror=array-bounds",
			"-c", "-x", "c", "-", "-o", filepath.Join(t.TempDir(), "nested.o"))
		cmd.Stdin = strings.NewReader(code)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("compile nested tagged types: %v (context: %v)\n%s", err, ctx.Err(), out)
		}
	})
}
