package check

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

const (
	byteHandleHelp    = "A handle means something in this run only. Write the number of its row, and look the handle up again after reading."
	byteParameterHelp = "Bytes need a type that is known. Write a function for each type."
	byteSequenceHelp  = "Write its length first, then its elements in a loop."
	byteReadTypeHelp  = "Write the type: `let x: Option[T] = read_bytes(data, mut at)`."
	byteMutHelp       = "The function changes this argument. Write `mut x`."
	byteOverlapHelp   = "Nothing else in the statement may use what is passed as `mut`. Bind the value with `let` first, or pass the whole and the indices: `f(mut a, i, j)`."
	byteRowHelp       = "An element of a column array or column slice is no single piece of memory. Pass the fields that are needed, `f(mut a[i].x)`, or read the element with `let` or `var`, with `copy` if its type needs it, pass that and write it back."
)

// Rules 33.1–33.5 and 33.7. @ marks the diagnostic anchor.
func TestBytes(t *testing.T) {
	const head = `struct Enemy {
    health: i64
}

struct Dot {
    x: u8
}

struct Tag[T] {
    number: i64
}

struct Box[T] {
    value: T
}

struct Two[A, B] {
    a: A
    b: B
}

struct Bad {
    handle: Handle[Enemy]
    number: u8
}

union Choice {
    Live(Handle[Enemy])
    Number(u8)
}

type Raw = distinct u8

resource File

fn probe[T](out: mut List[u8], numbers: mut List[i32], raw: mut List[Raw], xs: ref []u8, at: mut i64, h: Handle[Enemy], ps: ref soa [2]Dot, x: ref T, arr: ref [4]T, result: ref Result[Handle[Enemy], u8], mixed: ref Result[T, Handle[Enemy]], handle: Handle[u8], two: ref Two[u8, Handle[u8]], open: ref Two[u8, T]) {
    let data: [6]u8 = [2, 1, 0, 0, 0, 1]
    `
	const read = "let b: Option[bool] = "
	for _, tc := range []struct{ stmt, code, help string }{
		{"append_bytes(@out, 1)", "E4021", byteMutHelp},
		{"append_bytes(mut out, @None)", "E4009", ""},
		{"append_bytes(mut @numbers, 1)", "E4001", ""},
		{"append_bytes(mut out, @\"x\")", "E4001", byteSequenceHelp},
		{"append_bytes(mut out, @xs)", "E4001", byteSequenceHelp},
		{"append_bytes(mut out, @numbers)", "E4001", byteSequenceHelp},
		{"append_bytes(mut out, @file)", "E4001", ""},
		{"@append_bytes(mut out, h)", "E4020", byteHandleHelp},
		{"@append_bytes(mut out, Some(h))", "E4020", byteHandleHelp},
		{"append_bytes(mut @raw, 1)", "E4001", ""},
		{"@append_bytes(mut out, Bad{handle: h, number: 0})", "E4020", byteHandleHelp},
		{"@append_bytes(mut out, Box{value: handle})", "E4020", byteHandleHelp},
		{"@append_bytes(mut out, two)", "E4020", byteHandleHelp},
		{"@append_bytes(mut out, open)", "E4020", byteParameterHelp},
		{"@append_bytes(mut out, Choice.Live(h))", "E4020", byteHandleHelp},
		{"@append_bytes(mut out, result)", "E4020", byteHandleHelp},
		{"@append_bytes(mut out, mixed)", "E4020", byteHandleHelp},
		{"let a: [0]Handle[Enemy] = []\n    @append_bytes(mut out, a)", "E4020", byteHandleHelp},
		{"@append_bytes(mut out, x)", "E4020", byteParameterHelp},
		{"@append_bytes(mut out, arr)", "E4020", byteParameterHelp},
		{"append_bytes(@mut out, out[0])", "E5009", byteOverlapHelp},
		{"append_bytes(mut out, @ps[0])", "E5012", byteRowHelp},
		{"let z = @append_bytes(mut out, 1)", "E4017", ""},
		{"let b = @read_bytes(data, mut at)", "E4009", byteReadTypeHelp},
		{"let b: bool = @read_bytes(data, mut at)", "E4001", ""},
		{"let b: bool = @read_bytes(\"ab\", at)", "E4001", ""},
		{"let b = @filled(read_bytes(data, mut at))", "E4009", ""},
		{read + "read_bytes(data, @at)", "E4021", byteMutHelp},
		{read + "read_bytes(@\"ab\", mut at)", "E4001", ""},
		{read + "read_bytes(data, mut @numbers[0])", "E4001", ""},
		{"let b: Option[Handle[Enemy]] = @read_bytes(data, mut at)", "E4020", byteHandleHelp},
		{"let b: Option[Bad] = @read_bytes(data, mut at)", "E4020", byteHandleHelp},
		{"let b: Option[Two[Handle[u8], u8]] = @read_bytes(data, mut at)", "E4020", byteHandleHelp},
		{"let b: Option[Two[T, u8]] = @read_bytes(data, mut at)", "E4020", byteParameterHelp},
		{"let b: Option[Choice] = @read_bytes(data, mut at)", "E4020", byteHandleHelp},
		{"let b: Option[Result[Handle[Enemy], u8]] = @read_bytes(data, mut at)", "E4020", byteHandleHelp},
		{"let b: Option[Result[T, Handle[Enemy]]] = @read_bytes(data, mut at)", "E4020", byteHandleHelp},
		{"let b: Option[T] = @read_bytes(data, mut at)", "E4020", byteParameterHelp},
		{"let b: Option[File] = @read_bytes(data, mut at)", "E4020", ""},
		{"@read_bytes(data, mut at)", "E4017", "Give the value a name and a type: `let x: T = zeroed()`."},
		{"for i in 0..6 {\n        " + read + "read_bytes(data, mut @i)\n    }", "E5003", ""},
		{"let b: @Option[[16777216]u8] = read_bytes(data, mut at)", "E4012", ""},
		{"let tag: Tag[Handle[Enemy]] = Tag{number: 1}\n    append_bytes(mut out, tag)", "", ""},
		{"append_bytes(mut out, ps)\n    append_bytes(mut out, ps[0].x)", "", ""},
		{"let a: [16777216]u8 = zeroed()\n    append_bytes(mut out, a)", "", ""},
		{"let v: Option[Vec3] = None\n    append_bytes(mut out, v)", "", ""},
		{"let b: Option[u8] = read_bytes(ps.x, mut at)", "", ""},
	} {
		t.Run(tc.stmt, func(t *testing.T) {
			src := head + tc.stmt + "\n}\n\nfn main() {}\n"
			if strings.Contains(tc.stmt, "file") || strings.Contains(tc.stmt, "File") {
				src = strings.NewReplacer("probe[T]", "probe", "x: ref T, arr: ref [4]T", "file: ref File", "Result[T, Handle[Enemy]]", "Result[u8, Handle[Enemy]]", "Two[u8, T]", "Two[u8, u8]").Replace(src)
			}
			if tc.code == "" {
				if d := Check(parse(t, src)); d != nil {
					t.Fatal(d)
				}
				return
			}
			src, at := marked(t, src)
			d := Check(parse(t, src))
			if d == nil || d.Code != tc.code || d.Position != at {
				t.Fatalf("got %+v, want %s at %v", d, tc.code, at)
			}
			if d.Help != tc.help {
				t.Errorf("help = %q, want %q", d.Help, tc.help)
			}
		})
	}
}

// Rule 24.6 accounts for uses separately from these classification walks.
func genericStorageTree(depth int, unions bool, leaf string) string {
	var source strings.Builder
	for i := range depth {
		if unions {
			fmt.Fprintf(&source, "union S%d[T] {\n    A(S%d[[1]T])\n    B(S%d[[0]T])\n}\n\n", i, i+1, i+1)
		} else {
			fmt.Fprintf(&source, "struct S%d[T] {\n    a: S%d[[1]T]\n    b: S%d[[0]T]\n}\n\n", i, i+1, i+1)
		}
	}
	fmt.Fprintf(&source, "struct S%d[T] {\n    n: %s\n}\n\n", depth, leaf)
	return source.String()
}

// Rules 24.6, 33.1 and 33.7. Member substitution would visit exponentially
// many different applications, even though the leaf uses no parameter.
func TestGenericByteTypeWork(t *testing.T) {
	const depth = 40
	checkTree := func(t *testing.T, source string, report func(lexer.Diagnostic)) *checker {
		t.Helper()
		tree := parse(t, source)
		c := newChecker(tree, report)
		steps := 0
		c.testCounts.byteTypeStep = func() {
			steps++
			if steps > 4*depth {
				t.Fatalf("visited %d types at depth %d, limit %d", steps, depth, 4*depth)
			}
		}
		c.checkTypes(tree, nil)
		if steps < depth {
			t.Fatalf("visited %d types at depth %d", steps, depth)
		}
		return c
	}
	const write = "fn f[T](out: mut List[u8], v: ref S0[T]) {\n    append_bytes(mut out, v)\n}\n"
	const read = "fn f[T](data: ref []u8, at: mut i64, marker: Handle[T]) {\n    let v: Option[S0[T]] = read_bytes(data, mut at)\n}\n"
	for _, tc := range []struct {
		name                   string
		unions                 bool
		leaf, fn, code, anchor string
	}{
		{"struct-write", false, "u8", write, "", ""},
		{"union-write", true, "u8", write, "", ""},
		{"union-read", true, "u8", read, "", ""},
		{"handle-write", false, "Handle[u8]", write, "E4020", "append_bytes"},
		{"handle-read", true, "Handle[u8]", read, "E4020", "read_bytes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := genericStorageTree(depth, tc.unions, tc.leaf) + tc.fn + "\nfn main() {}\n"
			var at lexer.Position
			if tc.anchor != "" {
				source, at = marked(t, strings.Replace(source, tc.anchor+"(", "@"+tc.anchor+"(", 1))
			}
			diagnostics := 0
			checkTree(t, source, func(d lexer.Diagnostic) {
				diagnostics++
				if d.Code != tc.code || d.Position != at || d.Help != byteHandleHelp {
					t.Fatalf("unexpected diagnostic %+v", d)
				}
			})
			if (diagnostics == 1) != (tc.code != "") || diagnostics > 1 {
				t.Fatalf("got %d diagnostics, want %q", diagnostics, tc.code)
			}
		})
	}
	t.Run("concrete-budget", func(t *testing.T) {
		source := genericStorageTree(depth, true, "u8") +
			"fn f(out: mut List[u8], v: ref @S0[u8]) {\n    append_bytes(mut out, v)\n}\n\nfn main() {}\n"
		source, at := marked(t, source)
		c := checkTree(t, source, func(d lexer.Diagnostic) { t.Fatal(d) })
		if d := c.collectUses(); d == nil || d.Code != "E9001" || d.Position != at {
			t.Fatalf("expected E9001 at %+v, got %+v", at, d)
		}
	})
}
