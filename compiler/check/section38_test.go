package check

import (
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/ast"
)

func TestManagedFieldBoundsPlans(t *testing.T) {
	tree := parse(t, `struct World {
    pool: Pool[u8]
    log: List[u8]
    marks: []u8
}

fn probe(w: mut World, saves: ref Saves[World], xs: ref []u8, list: ref List[u8]) {
    for i in 0..w.log.len {
        let before = w.log[i]
        clear(mut w.log)
        restore(mut w, saves, 0)
        let after = w.log[i]
    }
    for i in 0..w.marks.len {
        let value = w.marks[i]
    }
    for i in 0..xs.len {
        let value = xs[i]
    }
    for i in 0..list.len {
        let value = list[i]
    }
}

fn main() {}
`)
	p, d := AnalyzeForTranslation(tree)
	if d != nil {
		t.Fatal(d)
	}
	fn := tree.Decls[1].(*ast.Function)
	body := p.Body(fn)
	number := 0
	for _, stmt := range fn.Body.Stmts {
		for _, stmt := range stmt.(*ast.For).Body.Stmts {
			if binding, ok := stmt.(*ast.Binding); ok {
				index := binding.Value.(*ast.Index)
				got := body.Checks(index.Open)
				want := runtimeChecks(0)
				if number < 3 {
					want = boundsCheck
				}
				if got != want {
					t.Errorf("index %v has checks %v, want %v", index.Open, got, want)
				}
				number++
			}
		}
	}
	if number != 5 {
		t.Fatalf("examined %d indices, want 5", number)
	}
}

func TestSaveRestoreAndHandleAtBoundsPlans(t *testing.T) {
	tree := parse(t, `fn probe(p: mut Pool[u8], saves: mut Saves[Pool[u8]]) {
    save(mut saves, 0, p)
    restore(mut p, saves, 0)
    drop handle_at(p, 0)
}

fn main() {}
`)
	p, d := AnalyzeForTranslation(tree)
	if d != nil {
		t.Fatal(d)
	}
	fn := tree.Decls[0].(*ast.Function)
	body := p.Body(fn)
	for _, stmt := range fn.Body.Stmts {
		call := stmt.(*ast.CallStmt).Call
		if got := body.Checks(call.Callee.Position); got != boundsCheck {
			t.Errorf("%s has checks %v, want %v", call.Callee.Text, got, boundsCheck)
		}
	}
}

func TestManagedFieldSizeLimits(t *testing.T) {
	checkedV003(t, `struct World {
    list: List[[1]Element]
    data: [16777176]u8
    slice: []Element
}

struct Element {
    data: [16777216]u8
}

fn main() {}
`)
	checkDiagnostics(t, `struct World {
    list: List[u8]
    data: [16777177]u8
    slice: []u8
}

fn main() {}
`, "E4012@1:8")
	checkDiagnostics(t, `struct World {
    list: List[[16777217]u8]
}

fn main() {}
`, "E4012@2:16")
}
