package check

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

func TestParallelSourcesIndividually(t *testing.T) {
	for _, test := range []struct {
		name, params, stmt, source string
	}{
		{"zeroed", "a: mut Arena", "let xs: []i64 = alloc_zeroed(mut a, 1)", "alloc_zeroed"},
		{"filled", "a: mut Arena", "let xs = alloc_filled(mut a, 1, 0)", "alloc_filled"},
		{"list", "a: mut Arena", "let xs: List[i64] = alloc_list(mut a, 1)", "alloc_list"},
		{"pool", "a: mut Arena", "let xs: Pool[i64] = alloc_pool(mut a, 1)", "alloc_pool"},
		{"map", "a: mut Arena", "let xs: Map[i64, i64] = alloc_map(mut a, 1)", "alloc_map"},
		{"saves", "a: mut Arena, world: ref Pool[i64]", "let xs: Saves[Pool[i64]] = alloc_saves(mut a, world, 1)", "alloc_saves"},
		{"string", "a: mut Arena, b: ref []u8", "let s = copy_string(mut a, b)", "copy_string"},
		{"attempt", "a: mut Arena", "let result = attempt(mut a, tick())", "attempt"},
		{"save", "s: mut Saves[Pool[i64]], world: ref Pool[i64]", "save(mut s, 0, world)", ""},
		{"restore", "world: mut Pool[i64], s: ref Saves[Pool[i64]]", "restore(mut world, s, 0)", ""},
		{"print", "", "print(0)", "print"},
		{"clock", "", "let now = clock_ns()", "clock_ns"},
		{"extern", "", "external()", "external"},
		{"marked extern", "", "defer marked()", "marked"},
		{"arena", "", "arena a(1) {}", "arena"},
		{"parallel", "", "parallel p in parts(1, 1) {\n        tick()\n    }", "parallel"},
	} {
		t.Run(test.name, func(t *testing.T) {
			tree := parse(t, fmt.Sprintf(`fn tick() {}
extern "external" fn external()
@noalloc
extern "marked" fn marked()

fn probe(%s) {
    %s
}

fn main() {
    parallel p in parts(1, 1) {
        tick()
    }
}
`, test.params, test.stmt))
			c, diag := analyzeAll(tree)
			if diag != nil {
				t.Fatal(diag)
			}
			probe := tree.Decls[3].(*ast.Function)
			got := ""
			if node := c.parallelCalls[probe]; node != nil && node.distance != 0 {
				if node.distance != 1 {
					t.Fatalf("probe reaches an indirect source: %+v", node)
				}
				got = node.best.name.Text
			}
			if got != test.source {
				t.Fatalf("source = %q, want %q", got, test.source)
			}
		})
	}
}

func TestParallelArgumentDiagnostics(t *testing.T) {
	const head = "fn touch(dst: mut i64, xs: ref []i64) {}\n"
	for _, test := range []struct {
		name, decl, args string
		codes            []string
	}{
		{"unknown callee", head, "missing(mut n, xs[p])", []string{"E3001"}},
		{"wrong arity", head, "touch(mut n, xs[p], 1)", []string{"E4007"}},
		{"wrong mode and type", head, "touch(mut zs[p.index], mut text[p.index])", []string{"E4021"}},
		{"unknown generic expectation", "fn touch[T](x: ref []T, y: mut [2]T) {}\n", "touch(n, mut xs)", []string{"E4001"}},
		{"generic ref parameter", "fn touch[T](x: ref T) {}\n", "touch(xs[p])", []string{"E4001"}},
		{"generic value parameter", "fn touch[T](x: T) {}\n", "touch(xs[p])", []string{"E4001"}},
		{"shared immutable", head, "touch(mut n, xs[p])", []string{"E5020"}},
		{"shared length", head, "touch(mut xs.len, xs[p])", []string{"E5020"}},
		{"shared lane", head, "touch(mut lanes[0], xs[p])", []string{"E5020"}},
		{"split immutable", head, "touch(mut xs[p.index], xs[p])", []string{"E5003"}},
		{"nonindexable piece", head, "touch(mut zs[p.index], n[p])", []string{"E4006"}},
		{"part fields in fixed base", head, "touch(mut zs[p.index], grid[p.start][p])", []string{"E4042"}},
		{"invalid bare part", head, "touch(mut zs[p.index], p)", []string{"E4042"}},
		{"invalid part field", "fn read(x: i64) {}\n", "read(p.finish)", []string{"E4005"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := parse(t, test.decl+`
fn main() {
    let n = 1
    let xs: [2]i64 = zeroed()
    let grid: [2][2]i64 = zeroed()
    let text = "ab"
    var lanes: i32x4 = zeroed()
    var zs: [2]i64 = zeroed()
    parallel p in parts(2, 1) {
        `+test.args+`
    }
}
`)
			var codes []string
			c := newChecker(p, func(d lexer.Diagnostic) { codes = append(codes, d.Code) })
			c.checkTypes(p, nil)
			if !slices.Equal(codes, test.codes) {
				t.Fatalf("diagnostics = %v, want %v", codes, test.codes)
			}
		})
	}
}

func TestParallelFlowAndHelp(t *testing.T) {
	const update = "fn update(xs: mut []i64, n: i64) {}\n"
	const head = update + "fn main() {\n"
	const number = "fn number(n: i64) -> i64 {\n    return n\n}\n\n"
	const parallelCall = "fn main() {\n    parallel p in parts(1, 1) {\n        "
	const parallelEnd = "\n    }\n}\n"
	const parallelHelp = "Write a function without a result that calls it and uses the result, and call that here."
	for _, test := range []struct {
		name, src, code, anchor, help string
	}{
		{"uninitialized bound", head + "    var n: i64\n    parallel p in parts(n, 1) {\n        tick()\n    }\n}\nfn tick() {}\n",
			"E5001", "n, 1", ""},
		{"uninitialized piece", head + "    var xs: [2]i64\n    parallel p in parts(2, 1) {\n        update(mut xs[p], 0)\n    }\n}\n",
			"E5001", "xs[p]", ""},
		{"uninitialized piece index", head + "    var grid: [2][2]i64 = zeroed()\n    var j: i64\n    parallel p in parts(2, 1) {\n        update(mut grid[j][p], 0)\n    }\n}\n",
			"E5001", "j][p]", ""},
		{"overlap in own index", head + "    var grid: [2][2]i64 = zeroed()\n    parallel p in parts(2, 1) {\n        update(mut grid[grid[0][0]][p], 0)\n    }\n}\n",
			"E5009", "mut grid", "Another part may be writing there."},
		{"unreachable statement", head + "    return\n    parallel p in parts(0, 1) {\n        tick()\n    }\n}\nfn tick() {}\n",
			"E5006", "parallel p", ""},
		{"unknown callee phase", head + "    var xs: [2]i64\n    parallel p in parts(2, 1) {\n        missing(mut xs[p])\n    }\n}\n",
			"E3001", "missing(", ""},
		{"phase 5 before source", "fn worker(x: mut i64) {\n    print(x)\n}\nfn main() {\n    var x = 0\n    parallel p in parts(1, 1) {\n        worker(mut x)\n    }\n}\n",
			"E5020", "mut x)", "Give each its own piece"},
		// 39.11 takes precedence over 37.8 for the call in the block.
		{"discarded i64 in parallel", number + parallelCall + "number(1)" + parallelEnd,
			"E4017", "number(1)", parallelHelp},
		{"discarded Result in parallel", "fn check() -> Result[bool] {\n    return Ok\n}\n\n" + parallelCall + "check()" + parallelEnd,
			"E4017", "check()\n", parallelHelp},
		{"discarded generic result in parallel", "fn identity[T](x: T) -> T {\n    return copy(x)\n}\n\n" + parallelCall + "identity(1)" + parallelEnd,
			"E4017", "identity(1)", parallelHelp},
		{"discarded i64 in parallel worker", number + "fn worker() {\n    number(1)\n}\n\n" + parallelCall + "worker()" + parallelEnd,
			"E4017", "number(1)", "Write `drop f(x)` if the value is not needed, or give it a name with `let`."},
		{"generic source before initialization", `@noalloc
fn show(n: i64) {
    print(n)
}

fn work[T](x: ref T, n: i64) {
    defer show(n)
}

fn launch[T](x: ref T) {
    var n: i64
    parallel p in parts(1, 1) {
        work(x, n)
    }
}

fn main() {}
`, "E5021", "work(x, n)", "`work` calls `show`, which calls `print`. Do this before or after the statement."},
	} {
		t.Run(test.name, func(t *testing.T) {
			at := strings.Index(test.src, test.anchor)
			line := int32(1 + strings.Count(test.src[:at], "\n"))
			column := int32(at - strings.LastIndex(test.src[:at], "\n"))
			d := Check(parse(t, test.src))
			if d == nil || d.Code != test.code || d.Line != line || d.Column != column || !strings.Contains(d.Help, test.help) {
				t.Fatalf("got %+v, want %s at %d:%d with help containing %q", d, test.code, line, column, test.help)
			}
			if test.code == "E4017" && (d.Message != "call result cannot be discarded" || d.Help != test.help) {
				t.Fatalf("got message %q and help %q, want discarded call result with help %q", d.Message, d.Help, test.help)
			}
		})
	}
}

func TestParallelGenericNotices(t *testing.T) {
	const source = `fn consume[T](xs: ref []T, n: i64) {}

fn work[T](xs: ref [2]T, grid: ref [2][2]i64, ix: i64) {
    parallel part in parts(xs.len, 1) {
        consume(xs[part], grid[part.index][ix])
    }
}

fn main() {
    let xs: [2]i32 = [1, 2]
    let grid: [2][2]i64 = zeroed()
    work(xs, grid, 0)
}
`
	tree := parse(t, source)
	tokens, _ := lexer.Scan([]byte(source))
	notices, diagnostic := Notices(tree, tokens, true, false)
	if diagnostic != nil {
		t.Fatal(diagnostic)
	}
	line := strings.Split(source, "\n")[4]
	var columns []int32
	for _, notice := range notices {
		if notice.Text == "bounds check" {
			if notice.Line != 5 {
				t.Fatal(notice)
			}
			columns = append(columns, notice.Column)
		}
	}
	want := []int32{int32(strings.Index(line, "[part.index]") + 1), int32(strings.Index(line, "[ix]") + 1)}
	if !slices.Equal(columns, want) {
		t.Fatalf("bounds checks at %v, want %v", columns, want)
	}
}

func TestParallelHeaderMovesResource(t *testing.T) {
	const source = `resource File

extern "file_close" fn close_file(f: move File)

fn count_file(f: move File) -> i64 {
    close_file(move f)
    return 1
}

fn tick() {}

fn work(f: move File) {
    parallel parts in parts(count_file(move f), 1) {
        tick()
    }
    close_file(move f)
}

fn main() {}
`
	if d := Check(parse(t, source)); d == nil || d.Code != "E5013" || d.Line != 16 {
		t.Fatalf("expected E5013 for the second move, got %+v", d)
	}
	withoutSecondMove := source[:strings.LastIndex(source, "    close_file(move f)")] + "}\n\nfn main() {}\n"
	if d := Check(parse(t, withoutSecondMove)); d != nil {
		t.Fatalf("header move should end the resource: %+v", d)
	}
}

// The state of the statement ends with it.
func TestStatementsAfterParallel(t *testing.T) {
	const head = "fn tick() {}\n\nfn two(x: mut i64, y: i64) {}\n\nfn main() {\n    parallel p in parts(1, 1) {\n        tick()\n    }\n"
	d := Check(parse(t, head+"    var n = 0\n    two(mut n, n)\n}\n"))
	if d == nil || d.Code != "E5009" || d.Line != 10 || strings.Contains(d.Help, "part") {
		t.Errorf("expected the ordinary E5009, got %+v", d)
	}
	const big = ": [4194304]i32 = zeroed()\n"
	if d := Check(parse(t, head+"    let a"+big+"    let b"+big+"    let c"+big+"}\n")); d == nil || d.Code != "E4019" {
		t.Errorf("expected E4019 for the locals after the statement, got %+v", d)
	}
}

// 39.1: `parallel` is no keyword, so an extern of that name is a function.
func TestExternNamedParallelCountsInRoute(t *testing.T) {
	help := func(name, last string) string {
		var src strings.Builder
		fmt.Fprintf(&src, "extern \"par\" fn %s()\n\nfn f1() {\n    %s()\n}\n", name, name)
		for i := 2; i <= 8; i++ {
			fmt.Fprintf(&src, "fn f%d() {\n    f%d()\n}\n", i, i-1)
		}
		src.WriteString(last)
		d := Check(parse(t, src.String()))
		if d == nil {
			t.Fatal("expected an error")
		}
		return d.Code + ": " + d.Help
	}
	for _, test := range []struct{ code, last string }{
		{"E5018", "@noalloc\nfn g() {\n    f8()\n}\nfn main() {}\n"},
		{"E5021", "fn main() {\n    parallel p in parts(1, 1) {\n        f8()\n    }\n}\n"},
	} {
		got, want := help("parallel", test.last), strings.ReplaceAll(help("parallex", test.last), "parallex", "parallel")
		if got != want || !strings.HasPrefix(got, test.code) || !strings.Contains(got, "…") {
			t.Errorf("got  %q\nwant %q", got, want)
		}
	}
}

// 13.5: a literal whose element has no layout gets the error of the call.
func TestParallelGenericLiteralLayout(t *testing.T) {
	const source = `fn take[T](a: ref T, xs: ref [][2]T) {}

fn main() {
    let b: [9000000]u8 = zeroed()
    parallel p in parts(2, 1) {
        take(b, [[1, 2], [3, 4]])
    }
}
`
	if d := Check(parse(t, source)); d == nil || d.Code != "E4012" || d.Line != 6 || d.Column != 9 {
		t.Fatalf("expected E4012 at take, got %+v", d)
	}
}

// A piece of a column overlaps a field below an element of that column (39.4).
func TestParallelColumnPieceAndFieldBelow(t *testing.T) {
	const head = `struct Box {
    ys: [4]i64
}

struct Dot {
    b: Box
    other: i64
}

fn into(out: mut i64, bs: ref []Box) {
    out = bs[0].ys[0] + 1
}

fn into_all(out: mut []i64, bs: ref []Box) {
    out[0] = bs[0].ys[0] + 1
}

fn from(bs: mut []Box, n: i64) {
    bs[0].ys[0] = n
}

fn main() {
    var ps: soa [4]Dot = zeroed()
    parallel part in parts(4, 1) {
        %s
    }
}
`
	for _, test := range []struct {
		call string
		ok   bool
	}{
		{"into(mut ps[0].b.ys[part.index], ps.b[part])", false},
		{"into_all(mut ps[0].b.ys[part], ps.b[part])", false},
		{"from(mut ps.b[part], ps[0].b.ys[1])", false},
		{"from(mut ps.b[(part)], ps[part.start].b.ys[1])", false},
		{"from(mut ps.b[part], ps[0].other)", true},
	} {
		t.Run(test.call, func(t *testing.T) {
			_, d := analyzeAll(parse(t, fmt.Sprintf(head, test.call)))
			switch {
			case test.ok && d != nil:
				t.Fatalf("got %+v, want no error", d)
			case !test.ok && (d == nil || d.Code != "E5009" || d.Line != 25 || d.Column != int32(9+strings.Index(test.call, "mut"))):
				t.Fatalf("got %+v, want E5009 at 25:%d", d, 9+strings.Index(test.call, "mut"))
			}
		})
	}
}
