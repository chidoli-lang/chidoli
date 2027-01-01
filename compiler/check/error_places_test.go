package check

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
	"github.com/chidoli-lang/chidoli/compiler/parser"
)

func TestErrorPlacesUnknownOperands(t *testing.T) {
	const head = `struct D {
    x: i64
    b: [4]u8
    g: Bad
}

type Count = distinct i64

fn pick[T](v: T, n: i64) -> T {
    return copy(v)
}

fn keep[T](v: T) -> T {
    return copy(v)
}

fn show(d: ref D, xs: ref []i64, v: Vec3, a: mut Arena) {
`
	for _, tc := range []struct {
		name, binding string
		mismatch      bool
	}{
		{"primitive_conversion", "let s: str = i64(d.x)", true},
		{"distinct_conversion", "let s: str = Count(d.x)", true},
		{"settled_inference", "let s: str = pick(1, d.x)", true},
		{"unsettled_inference", "let s: str = keep(d.x)", false},
		{"utf8", "let s: str = is_utf8(d.b)", true},
		{"cross", "let s: str = cross(d.x, v)", true},
		{"copy_string", "let s: str = copy_string(mut a, d.b)", false},
		{"copy_string_mismatch", "let s: i64 = copy_string(mut a, d.b)", true},
		{"index", "let s: str = xs[d.x]", true},
		{"comparison", "let s: str = d.x == 1", false},
		{"boolean_operator", "let s: str = d.x and true", true},
		{"boolean_left_spine", "let s: str = d.x and true and true", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := "E3001@4:8"
			if tc.mismatch {
				want += " E4001@18:18"
			}
			checkDiagnostics(t, head+"    "+tc.binding+"\n}\n\nfn main() {}\n", want)
		})
	}
}

func TestErrorPlacesCallErrors(t *testing.T) {
	const head = `let bad: i64 = zork

fn good(a: i64) -> i64 {
    return a
}

fn show(a: i64, xs: ref []i64) {
`
	for _, tc := range []struct{ name, binding, want string }{
		{"nested_doubtful", "let x: str = good(good(bad))", "E3001@1:16"},
		{"select_wrong_shape", "let x: str = select(bad == 1, a, a)", "E3001@1:16 E4001@8:18"},
		{"select_doubtful_condition", "let x: str = good(select(bad == 1, a, a))", "E3001@1:16"},
		{"comparison_doubtful_left_spine", "let x = (bad and true) == 1", "E3001@1:16"},
		{"nested_undefined", "let x: str = good(good(zork))", "E3001@1:16 E3001@8:28"},
		{"indexed_doubtful", "let x: str = good([1, 2][bad])", "E3001@1:16"},
		{"field_after_doubtful_index", "let x: str = xs[bad].missing", "E3001@1:16"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkDiagnostics(t, head+"    "+tc.binding+"\n}\n\nfn main() {}\n", tc.want)
		})
	}
}

func TestErrorPlacesCopyKeepsCallType(t *testing.T) {
	// Check both errors before 17.1 selects one for the function.
	const source = `fn good(a: ref str) -> i64 {
    return a.len
}

fn show(a: ref str) {
    let x: bool = good(copy(a))
}

fn main() {}
`
	checkAllErrorPlaces(t, parse(t, source), "E6003@6:29 E4001@6:19")
	checkDiagnostics(t, source, "E6003@6:29")
}

func TestErrorPlacesResultPropagationHelp(t *testing.T) {
	const source = `resource File

extern "close_file" fn close_file(file: move File)

fn finish(file: move File) -> Result[i64] {
    close_file(move file)
    return Ok
}

fn step(file: move File) -> Result[i64] {
    finish(move file)?
    return Ok
}

fn main() {}
`
	checkDiagnostics(t, source, "E5016@11:22")
	_, ds := analyzeAll(parse(t, source))
	if ds == nil || ds.Help != "Write `match` on the value before the `?`." {
		t.Fatalf("wrong help: %+v", ds)
	}
}

func TestErrorPlacesQualifiedPatterns(t *testing.T) {
	const prefix = "import gone\nimport m\n\nfn main() {\n"
	for _, tc := range []struct{ name, stmt, want, all string }{
		{"is_private_unknown", "if gone.x is m.P.A(q) {}", "E3008@1:8 E3010@5:20", "E3008@1:8 E3010@5:20"},
		{"match_private_unknown", "match gone.x {\n        m.P.A(q) {}\n    }", "E3008@1:8 E3010@6:11", "E3008@1:8 E3010@6:11"},
		{"is_private_wrong_type", "if 1 is m.P.A(q) {}", "E3008@1:8 E4040@5:8", "E3008@1:8 E4040@5:8 E3010@5:15"},
		{"is_missing_unknown", "if gone.x is m.Missing.A(q) {}", "E3008@1:8 E3001@5:20", "E3008@1:8 E3001@5:20"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := parse(t, prefix+"    "+tc.stmt+"\n}\n")
			p.Modules = []ast.Module{{Name: "main", Path: "main.chi"}, {Name: "gone", Path: "gone.chi"}, {Name: "m", Path: "m.chi"}}
			p.Imports = map[*ast.Import]ast.ImportTarget{
				p.Decls[0].(*ast.Import): {File: 1, Missing: true},
				p.Decls[1].(*ast.Import): {File: 2},
			}
			tokens, d := lexer.ScanFile([]byte("union P {\n    A(i64)\n}\n"), 2)
			if d != nil {
				t.Fatal(d)
			}
			m, d := parser.ParseModule(tokens, p.ExprCount, nil)
			if d != nil {
				t.Fatal(d)
			}
			p.Decls = append(p.Decls, m.Decls...)
			checkAllErrorPlaces(t, p, tc.all)
			checkErrorPlacesProgram(t, p, tc.want)
		})
	}
}

func TestErrorPlacesPrivateCycles(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"constant", "let a: i64 = m.b\nlet b: i64 = a\n", "E3009@1:8 E7003@2:5"},
		{"struct", "struct Row {\n    next: m.Row\n}\n", "E3009@1:8 E4011@2:8"},
		{"generic_containment", "struct Row {\n    next: m.Box[Row]\n}\nstruct Box[T] {\n    item: T\n}\n", "E3009@1:8 E4011@2:8"},
		{"generic_growth", "struct Row[T] {\n    next: Handle[m.Row[[1]T]]\n}\n", "E3009@1:8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := parse(t, "import m\n"+tc.body+"\nfn main() {}\n")
			p.Modules = []ast.Module{{Name: "m", Path: "m.chi"}}
			p.Imports = map[*ast.Import]ast.ImportTarget{p.Decls[0].(*ast.Import): {File: 0}}
			checkErrorPlacesProgram(t, p, tc.want)
		})
	}
}

func checkAllErrorPlaces(t *testing.T, p *ast.Program, want string) {
	t.Helper()
	var got []string
	checkDeclarations(p, func(d lexer.Diagnostic) {
		got = append(got, fmt.Sprintf("%s@%d:%d", d.Code, d.Line, d.Column))
	})
	if strings.Join(got, " ") != want {
		t.Errorf("all diagnostics = %v, want %s", got, want)
	}
}

func checkErrorPlacesProgram(t *testing.T, p *ast.Program, want string) {
	t.Helper()
	_, ds := analyzeAll(p)
	if ds == nil {
		t.Fatal("accepted")
	}
	got := fmt.Sprintf("%s@%d:%d", ds.Code, ds.Line, ds.Column)
	for _, d := range ds.Rest {
		got += fmt.Sprintf(" %s@%d:%d", d.Code, d.Line, d.Column)
	}
	if got != want || ds.More != 0 {
		t.Fatalf("got %s, want %s\n%s", got, want, ds.Format("main.chi"))
	}
}
