package parser_test

import (
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/ast"
)

// Rule 3.23 leaves qualified types in the ordinary named and applied forms.
func TestQualifiedBuiltinTypeSpelling(t *testing.T) {
	t.Run("named", func(t *testing.T) {
		p := accepted(t, "import score\n\nfn f(a: score.List) {}\n")
		typ := p.Decls[1].(*ast.Function).Params[0].Type
		named, ok := typ.(*ast.NamedType)
		if !ok || named.Name.Qualifier != "score" || named.Name.Text != "List" {
			t.Fatalf("expected a named score.List, got %+v", typ)
		}
	})
	t.Run("applied", func(t *testing.T) {
		p := accepted(t, "import score\n\nfn f(a: score.Result[i32]) {}\n")
		typ := p.Decls[1].(*ast.Function).Params[0].Type
		applied, ok := typ.(*ast.AppliedType)
		if !ok || applied.Name.Qualifier != "score" || applied.Name.Text != "Result" || len(applied.Args) != 1 {
			t.Fatalf("expected an applied score.Result with one argument, got %+v", typ)
		}
	})
}

// Rule 23.4 makes the qualified operand a module member, not a local variable.
func TestMoveQualifiedName(t *testing.T) {
	rejected(t, "import m\n\n"+body("    let f = move @m.q"), "E5008", "")
}

func TestQualifiedPatternWithoutCase(t *testing.T) {
	p := accepted(t, `import level

fn main() {
    match value {
        level.Nothing {}
        level.Nothing(x) {}
        level.Shape.Nothing {}
    }
}
`)
	arms := p.Decls[1].(*ast.Function).Body.Stmts[0].(*ast.Match).Arms
	for i, want := range []struct{ union, caseName, binding string }{
		{"Nothing", "", ""},
		{"Nothing", "", "x"},
		{"Shape", "Nothing", ""},
	} {
		got := arms[i].Pattern
		if got.Union.Qualifier != "level" || got.Union.Text != want.union || got.Case.Text != want.caseName || got.Binding.Text != want.binding {
			t.Errorf("arm %d: got %+v, want %+v", i, got, want)
		}
	}
}

func TestImportModeDiagnostics(t *testing.T) {
	const mode = "`ref` and `mut` stand before the type of a parameter, and `mut` before an argument."
	const move = "`move x` stands only as an argument, after the `=` of a `let` or `var`, after `return`, after `match` and in `if move x is Some(y) {`."
	const single = "Write one import on each line, with the name of the file without `.chi`: `import level`."
	for _, prefix := range []string{"import ", "import level "} {
		rejected(t, prefix+"@mut", "E2010", mode)
		rejected(t, prefix+"@ref", "E2010", mode)
		rejected(t, prefix+"@move", "E2010", move)
		rejected(t, prefix+"@.chi", "E2001", single)
	}
}

// Rule 23.13 checks the whole file, including tokens after the method error.
func TestMethodImportHelp(t *testing.T) {
	const method = "let x = p@.update()\n"
	const basic = "There is no method syntax. Write `f(x, ...)`."
	const suggest = basic + " To call a function of the file `p.chi`, write `import p` at the top of this file."
	const lenHelp = "`len` is not a function. Write `a.len`."
	for _, tc := range []struct{ name, source, help string }{
		{"no conflict", method, suggest},
		{"len", "let x = p@.len()", lenHelp},
		{"predeclared receiver", "let x = print@.update()", basic},
		{"receiver not in snake_case", "let x = myP@.update()", basic},
		{"non-name receiver", "let x = (p)@.update()", basic},
		{"qualified receiver", "import m\nlet x = m.p@.update()", basic},
		{"function", method + "fn p() {}", basic},
		{"struct", method + "struct p {}", basic},
		{"union", method + "union p {}", basic},
		{"type", method + "type p = distinct i32", basic},
		{"let", "let p = 1\n" + method, basic},
		{"var", "fn f() {\n    var p = 1\n    p@.update()\n}", basic},
		{"arena", "fn f() {\n    arena p(64) {\n        p@.update()\n    }\n}", basic},
		{"resource", method + "resource p", basic},
		{"for variable", "fn f() {\n    for p in 0..1 {\n        p@.update()\n    }\n}", basic},
		{"parameter", "fn f(p: i32) {\n    p@.update()\n}", basic},
		{"is binding", method + "fn f() {\n    if o is Some(p) {}\n}", basic},
		{"pattern after open brace", "fn f() {\n    match x {\n        Some(p) {\n            p@.update()\n        }\n    }\n}", basic},
		{"qualified pattern after NL", "import m\n" + method + "fn f() {\n    match x {\n        None {}\n        m.U.C(p) {}\n    }\n}", basic},
		// An earlier import would make p.update() a qualified call.
		{"import after error", method + "import p", basic},
		{"different names", "fn q() {}\nlet q = 1\n" + method + "fn f(q: i32) {\n    for q in 0..p {}\n    match p {\n        Some(q) {}\n    }\n}", suggest},
		{"field", "struct S {\n    p: i32\n}\n" + method, suggest},
		{"case", "union U {\n    p(i32)\n}\n" + method, suggest},
		{"argument", method + "fn f() {\n    f(p)\n}", suggest},
		{"for condition", method + "fn f() {\n    for p {}\n}", suggest},
		{"if condition with argument", method + "fn f() {\n    if f(p) {}\n}", suggest},
		// Malformed suffixes isolate the scan's depth and token boundaries.
		{"nested function name", method + "fn f() {\n    fn p() {}\n}", suggest},
		{"colon at depth zero", method + "fn f p: i32", suggest},
		{"colon at depth two", method + "fn f(a: T[p: i32]) {}", suggest},
		{"name without parameter colon", method + "fn f(p) {}", suggest},
		{"signature ends at body", method + "fn f() {\n    p: i32\n}", suggest},
		{"signature ends at NL", method + "extern \"f\" fn f()\n(p: i32)", suggest},
		{"NL within signature", method + "fn f(a: i32\n, p: i32) {}", basic},
		{"depth floors at zero", method + ")\nfn p() {}", basic},
		{"depth returns to zero", method + "struct S[T] {}\nfn p() {}", basic},
		{"pattern without opening parenthesis", method + "fn f() { X + p) {} }", suggest},
		{"pattern without closing parenthesis", method + "fn f() { Some(p, {} }", suggest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rejected(t, tc.source, "E2002", tc.help)
		})
	}
}
