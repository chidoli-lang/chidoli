package check

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

// 26.4 exempts exactly one source position, even if it was recorded twice.
func TestRepeatedTransferOrigin(t *testing.T) {
	first, second := lexer.Position{Line: 1}, lexer.Position{Line: 2}
	var s transfers
	s.transfer(second, false)
	s.transfer(first, true)
	s.transfer(first, true)
	if s.first != first || s.second != second {
		t.Fatalf("transfer positions = %v, %v, want %v, %v", s.first, s.second, first, second)
	}
}

// 26.4 still examines questions in a statement with an arity error.
func TestPropagationFromMissingConstructorArgument(t *testing.T) {
	const source = `fn work() -> Option[File] {
    pair(open_file()?, @Some()?)
    return None
}
`
	input, at := marked(t, resourceDecls+source)
	d := Check(parse(t, input))
	if d == nil || d.Code != "E4007" || d.Position != at {
		t.Fatalf("diagnostic = %+v, want E4007 at %+v", d, at)
	}
}

// 5.13, 7.10 and 24.4 keep these names in the user union. 26.1 rejects
// resource payloads even for cases spelled like predeclared constructors.
func TestUserUnionWithPredeclaredCaseNames(t *testing.T) {
	const head = `union Choice {
    Err(i64)
    Some(i64)
    None(i64)
    Ok(i64)
}

fn echo[T](x: T) -> T {
    return copy(x)
}

fn read(x: Choice) -> i64 {
    match x {
        Choice.Ok(n) {
            return n
        }
        Choice.None(n) {
            return n
        }
        Choice.Some(n) {
            return n
        }
        Choice.Err(n) {
            return n
        }
    }
}

`
	for _, name := range []string{"Err", "Some", "None", "Ok"} {
		t.Run(name, func(t *testing.T) {
			body := fmt.Sprintf("fn main() {\n    let x = echo(Choice.%s(1))\n    print(read(x))\n}\n", name)
			tree := parse(t, head+body)
			if d := Check(tree); d != nil {
				t.Fatal(d)
			}
			call := tree.Decls[3].(*ast.Function).Body.Stmts[0].(*ast.Binding).Value.(*ast.Call)
			if _, ok := call.Args[0].Value.(*ast.CaseValue); !ok {
				t.Fatalf("expected a user union constructor, got %T", call.Args[0].Value)
			}
			// Give each case a resource payload in turn. Its constructor
			// still has union syntax and provides no propagation exemption.
			invalidHead := "resource File\n\n" + strings.Replace(head, name+"(i64)", name+"(@File)", 1)
			input, at := marked(t, invalidHead+`extern "open_file" fn open_file() -> Option[File]

fn work() -> Option[i64] {
`+fmt.Sprintf("    let x = echo(Choice.%s(open_file()?))\n", name)+`    return Some(read(x))
}

fn main() {}
`)
			tree = parse(t, input)
			d := Check(tree)
			if d == nil || d.Code != "E4020" || d.Position != at {
				t.Fatalf("diagnostic = %+v, want E4020 at %+v", d, at)
			}
			work := tree.Decls[len(tree.Decls)-2].(*ast.Function)
			call = work.Body.Stmts[0].(*ast.Binding).Value.(*ast.Call)
			if got := origin(call.Args[0].Value); got != (lexer.Position{}) {
				t.Errorf("user union was treated as forwarding a resource from %+v", got)
			}
			withoutArm := strings.Replace(head, fmt.Sprintf("        Choice.%s(n) {\n            return n\n        }\n", name), "", 1)
			d = Check(parse(t, withoutArm+body))
			want := "Write an arm for each missing case: `" + name + "`."
			if d == nil || d.Code != "E4026" || d.Help != want {
				t.Fatalf("diagnostic = %+v, want E4026 with help %q", d, want)
			}
		})
	}
}

// 21.9 captures the slice length and individual fields, including
// every component of a swizzle.
func TestIndependentColumnLoopInputs(t *testing.T) {
	for _, tc := range []struct {
		row, update string
		length      bool
		columns     []int
	}{
		{"Row", "ps[i].x = f32(ps.len)", true, []int{0}},
		{"Row", "ps[i].x = ps[i].len", false, []int{0, 1}},
		{"Vec4", "ps[i].x = ps[i].wz.x", false, []int{0, 2, 3}},
	} {
		t.Run(tc.update, func(t *testing.T) {
			source := fmt.Sprintf(`struct Row {
    x: f32
    len: f32
}

fn step(ps: mut soa []%s, n: i64) {
    for i in 0..n {
        %s
    }
}

fn main() {}
`, tc.row, tc.update)
			tree := parse(t, source)
			c, ds := analyzeAll(tree)
			if ds != nil {
				t.Fatal(ds)
			}
			fn := tree.Decls[1].(*ast.Function)
			loop := fn.Body.Stmts[0].(*ast.For)
			plan := c.Body(fn).ColumnLoop(loop).Function
			if plan == nil || plan.Length != tc.length || !slices.Equal(plan.Columns, tc.columns) {
				t.Fatalf("loop inputs = %+v, want length %t and columns %v", plan, tc.length, tc.columns)
			}
		})
	}
}

// Only an innermost loop is written in two forms, so that nested loops do not
// multiply the C code.
func TestColumnLoopIsInnermost(t *testing.T) {
	tree := parse(t, `fn step(ps: mut soa []Vec2, n: i64) {
    for i in 0..n {
        ps[i].x = 1.0
        for j in 0..n {
            ps[j].y = 2.0
        }
    }
}

fn main() {}
`)
	c, ds := analyzeAll(tree)
	if ds != nil {
		t.Fatal(ds)
	}
	fn := tree.Decls[0].(*ast.Function)
	outer := fn.Body.Stmts[0].(*ast.For)
	inner := outer.Body.Stmts[1].(*ast.For)
	if got := len(c.Body(fn).ColumnLoop(outer).Slices); got != 0 {
		t.Errorf("the outer loop is planned with %d slices, want none", got)
	}
	if got := len(c.Body(fn).ColumnLoop(inner).Slices); got != 1 {
		t.Errorf("the inner loop is planned with %d slices, want 1", got)
	}
}

// 21.9 excludes moves and writes to slice length even during error recovery.
func TestColumnLoopPlanAfterError(t *testing.T) {
	for _, tc := range []struct{ body, code string }{
		{"var file: File\n        let moved = move file", "E4022"},
		{"ps.len = 1", "E5008"},
		{"var o: Option[i64]\n        if o is None {}", "E5001"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			tree := parse(t, fmt.Sprintf(`resource File

fn step(ps: mut soa []Vec2, n: i64) {
    for i in 0..n {
        ps[i].x = 1.0
        %s
    }
}

fn main() {}
`, tc.body))
			c, ds := analyzeAll(tree)
			if ds == nil || ds.Code != tc.code {
				t.Fatalf("diagnostic = %+v, want %s", ds, tc.code)
			}
			fn := tree.Decls[1].(*ast.Function)
			plan := c.Body(fn).ColumnLoop(fn.Body.Stmts[0].(*ast.For))
			if len(plan.Slices) != 1 || plan.Function != nil {
				t.Fatalf("expected a guarded copy without a loop function, got %+v", plan)
			}
		})
	}
}

// 30.2 needs a proof at both ends of the shift range. A rejected signed
// amount can reach planning with a high endpoint below the width.
func TestLeftShiftProofNeedsNonnegativeAmount(t *testing.T) {
	input, at := marked(t, `fn main() {
    let s = -(clock_ns() & 9223372036854775807)
    var x: u32 = 1
    x @<<= s
    print(x)
}
`)
	d := Check(parse(t, input))
	if d == nil || d.Code != "E4015" || d.Position != at {
		t.Fatalf("diagnostic = %+v, want E4015 at %+v", d, at)
	}
}
