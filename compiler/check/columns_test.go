package check

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

func TestRecursiveColumnLoop(t *testing.T) {
	genericError(t, `struct @Row {
    next: Row
    n: u8
}

fn step(rows: mut soa []Row, n: i64) {
    for i in 0..n {
        rows[i].n = 1
    }
}

fn main() {}
`, "E4011")
}

// The loop planner should inspect the declaration graph without specializing
// the exponentially many row member types.
func TestGenericColumnTypeWork(t *testing.T) {
	const depth = 40
	source := genericStorageTree(depth, false, "u8") + `fn step(rows: ref soa []S0[u8], n: i64) {
    for i in 0..n {
        let row = rows[i].a
    }
}

fn main() {}
`
	tree := parse(t, source)
	c := newChecker(tree, func(d lexer.Diagnostic) { t.Fatal(d) })
	var steps int
	c.testCounts.columnTypeStep = func() {
		steps++
		if steps > 4*depth {
			t.Fatalf("visited %d types at depth %d, limit %d", steps, depth, 4*depth)
		}
	}
	c.checkTypes(tree, nil)
	if steps < depth {
		t.Fatalf("visited %d types at depth %d", steps, depth)
	}
	fn := tree.Decls[len(tree.Decls)-2].(*ast.Function)
	if plan := c.bodies[fn].ColumnLoop(fn.Body.Stmts[0].(*ast.For)); plan.Function == nil {
		t.Fatal("expected an independent column loop")
	}
}

// Rule 21.9 item 1 requires a plain element type for a loop function.
func TestNonPlainGenericColumnLoop(t *testing.T) {
	const head = `struct Two[A, B] {
    a: A
    b: B
    n: u8
}

struct Fixed[T] {
    value: T
    handle: Handle[u8]
    n: u8
}

`
	for _, tc := range []struct{ name, row string }{
		{"step", "Two[u8, Handle[u8]]"},
		{"step", "Two[Handle[u8], u8]"},
		{"step", "Fixed[u8]"},
		{"step[T]", "Two[u8, T]"},
		{"step[T]", "Two[T, u8]"},
	} {
		t.Run(tc.row, func(t *testing.T) {
			source := head + "fn " + tc.name + "(rows: mut soa []" + tc.row + `, n: i64) {
    for i in 0..n {
        rows[i].n = 1
    }
}

fn main() {}
`
			tree := parse(t, source)
			c := newChecker(tree, func(d lexer.Diagnostic) { t.Fatal(d) })
			c.checkTypes(tree, nil)
			fn := tree.Decls[2].(*ast.Function)
			plan := c.bodies[fn].ColumnLoop(fn.Body.Stmts[0].(*ast.For))
			if len(plan.Slices) != 1 || plan.Function != nil {
				t.Fatalf("expected one loop slice and no loop function, got %+v", plan)
			}
		})
	}
}

func TestColumnLoopCannotAssignSlice(t *testing.T) {
	source, at := marked(t, `fn step(ps: mut soa []Vec2, other: ref soa []Vec2, n: i64) {
    for i in 0..n {
        ps[i].x = 1.0
        @ps = other
    }
}

fn main() {}
`)
	if d := Check(parse(t, source)); d == nil || d.Code != "E5003" || d.Position != at {
		t.Fatalf("diagnostic = %+v, want E5003 at %+v", d, at)
	}
}

func TestNestedColumnBorrowPaths(t *testing.T) {
	const head = `struct Pair {
    x: i64
    y: i64
}

struct Row {
    left: soa [2]Pair
    right: soa [2]Pair
}

fn use(a: mut i64, b: ref i64) {}

fn take(p: ref Pair) {}

fn f(rows: mut soa []Row) {
`
	for _, tc := range []struct{ call, code string }{
		{"use(mut rows[0].left[0].x, rows[1].right[1].x)", ""},
		{"use(mut rows[0].left[0].x, rows[1].left[1].y)", ""},
		{"use(mut rows[0].left[0].x, rows[1].left[1].x)", "E5009"},
		{"use(mut rows[0].left[0].x, rows[1].left.len)", "E5009"},
		{"use(mut rows[0].left[0].x, rows.len)", "E5009"},
		{"take(((rows)[0].left[1]))", "E5012"},
	} {
		t.Run(tc.call, func(t *testing.T) {
			tree := parse(t, head+"    "+tc.call+"\n}\n\nfn main() {}\n")
			c, d := analyze(tree)
			if tc.code == "" {
				if d != nil {
					t.Fatal(d)
				}
				f := c.names[declarationKey{name: "f"}].(*ast.Function)
				// One mode parameter, two mode arguments and four i64 indices.
				if got := c.Body(f).FrameCost(); got != 256+16+32+32 {
					t.Errorf("frame cost = %d, want 336", got)
				}
				return
			}
			if d == nil || d.Code != tc.code {
				t.Fatalf("diagnostic = %v, want %s", d, tc.code)
			}
			if tc.code == "E5012" && d.Column != 12 {
				t.Errorf("column = %d, want 12 at rows", d.Column)
			}
		})
	}
}

func TestColumnSliceRejectsPoolRows(t *testing.T) {
	for _, mode := range []string{"ref", "mut"} {
		t.Run(mode, func(t *testing.T) {
			arg := "b.@rows"
			if mode == "mut" {
				arg = "mut " + arg
			}
			source, at := marked(t, fmt.Sprintf(`fn use(rows: %s soa []Vec2) {}

fn main() {
    arena a(1024) {
        var b: Pool[Vec2] = alloc_pool(mut a, 1)
        use(%s)
    }
}
`, mode, arg))
			if d := Check(parse(t, source)); d == nil || d.Code != "E4029" || d.Position != at {
				t.Fatalf("diagnostic = %+v, want E4029 at %+v", d, at)
			}
		})
	}
}

// The layout help in 21.7 applies to typed sequences, including with inference.
func TestGenericColumnLayoutHelp(t *testing.T) {
	const help = "The two layouts are different types. Declare both with the same one, or copy the elements in a loop."
	const types = `struct Cell {
    x: f32
}

struct Pair[A, B] {
    first: A
    second: B
}

struct Holder[T] {
    xs: [2]T
}

`
	for _, tc := range []struct {
		name, params, call, help, message string
	}{
		{"slice", "[T](xs: ref []T)", "use(@cols)", help, "expected []?T, found soa [2]Cell"},
		{"array", "[T](xs: ref [2]T)", "use(@cols)", help, "expected [2]?T, found soa [2]Cell"},
		{"different length", "[T](xs: ref [2]T)", "use(@long_cols)", help, "expected [2]?T, found soa [3]Cell"},
		{"column slice", "[T](xs: ref []T)", "use(@col_slice)", help, "expected []?T, found soa []Cell"},
		{"row array", "[A, B](xs: ref soa []Pair[A, B])", "use(@rows)", help, "expected soa []Pair[?A, ?B], found [2]Pair[Cell, i64]"},
		{"row list", "[A, B](xs: ref soa []Pair[A, B])", "use(@row_list)", help, "expected soa []Pair[?A, ?B], found List[Pair[Cell, i64]]"},
		{"mut parameter", "[T](xs: mut [2]T)", "use(mut @mutable_cols)", help, "expected [2]?T, found soa [2]Cell"},
		{"value parameter", "[T](xs: [2]T)", "use(@cols)", help, "expected [2]?T, found soa [2]Cell"},
		{"struct field", "[T](xs: ref T)", "let holder = Holder{xs: @cols}", help, "expected [2]?T, found soa [2]Cell"},
		{"ref array literal", "[A, B](xs: ref soa [2]Pair[A, B])", "use((@[Pair{first: 1, second: 2}, Pair{first: 3, second: 4}]))", "", "expected soa [2]Pair[?A, ?B], found [2]Pair[i64, i64]"},
		{"value array literal", "[A, B](xs: soa [2]Pair[A, B])", "use(@[Pair{first: 1, second: 2}, Pair{first: 3, second: 4}])", "", "expected soa [2]Pair[?A, ?B], found [2]Pair[i64, i64]"},
		{"settled same", "[T](first: T, xs: ref []T)", "use(cell, @cols)", help, "expected []Cell, found soa [2]Cell"},
		{"settled different", "[T](first: T, xs: ref []T)", "use(other, @cols)", "", "expected []i64, found soa [2]Cell"},
		{"different shape", "[T](xs: ref []Option[T])", "use(@cols)", "", "expected []Option[?T], found soa [2]Cell"},
		{"partially settled", "[A, B](first: A, xs: ref []Pair[A, B])", "use(cell, @pairs)", help, "expected []Pair[Cell, ?B], found soa [2]Pair[Cell, i64]"},
		{"partially settled different", "[A, B](first: A, xs: ref []Pair[A, B])", "use(other, @pairs)", "", "expected []Pair[i64, ?B], found soa [2]Pair[Cell, i64]"},
		{"conflicting bindings", "[T](xs: ref []Pair[T, T])", "use(@pairs)", "", "expected []Pair[?T, ?T], found soa [2]Pair[Cell, i64]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, at := marked(t, fmt.Sprintf(`%sfn use%s {}

fn probe(
    cols: ref soa [2]Cell,
    long_cols: ref soa [3]Cell,
    col_slice: ref soa []Cell,
    mutable_cols: mut soa [2]Cell,
    cell: Cell,
    other: i64,
    pairs: ref soa [2]Pair[Cell, i64],
    rows: ref [2]Pair[Cell, i64],
    row_list: ref List[Pair[Cell, i64]],
) {
    %s
}

fn main() {}
`, types, tc.params, tc.call))
			if _, d := analyzeAll(parse(t, source)); d == nil || d.Code != "E4001" ||
				d.Position != at || d.Message != tc.message || d.Help != tc.help || len(d.Rest) != 0 {
				t.Fatalf("diagnostic = %+v, want only E4001 at %+v with help %q", d, at, tc.help)
			}
		})
	}
}

func TestColumnArrayDepthLimit(t *testing.T) {
	source, at := marked(t, fmt.Sprintf(`struct Row {
    field: %su8
}

fn use(rows: ref soa @[1]Row) {}

fn main() {}
`, strings.Repeat("[1]", 999)))
	if d := Check(parse(t, source)); d == nil || d.Code != "E4012" || d.Position != at {
		t.Fatalf("diagnostic = %+v, want E4012 at %+v", d, at)
	}
}

func TestIncompleteArrayLayoutMismatch(t *testing.T) {
	source, at := marked(t, `fn use(ps: ref soa [2]Vec2) {}

fn main() {
    var ps: [missing]Vec2 = zeroed()
    use(@ps)
}
`)
	tree := parse(t, source)
	var diagnostics []lexer.Diagnostic
	c := newChecker(tree, func(d lexer.Diagnostic) { diagnostics = append(diagnostics, d) })
	c.checkTypes(tree, nil)
	for _, d := range diagnostics {
		// The unknown length cannot hide a definite layout mismatch.
		if d.Code == "E4001" && d.Position == at {
			return
		}
	}
	t.Fatalf("diagnostics = %+v, want E4001 at %+v", diagnostics, at)
}
