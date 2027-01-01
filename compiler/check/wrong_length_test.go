package check

import (
	"fmt"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
	"github.com/chidoli-lang/chidoli/compiler/parser"
)

func TestWrongLengthDiagnostics(t *testing.T) {
	// 13.3 and 17.1: a bad length does not consume the element
	// declaration's diagnostic. 17.2 still hides doubtful names.
	for _, tc := range []struct{ name, typ, want string }{
		{"pool", "Pool[[zork]D]", "E3001@2:14 E3001@5:8"},
		{"handle", "Handle[[zork]D]", "E3001@2:16 E3001@5:8"},
		{"noninteger", "Pool[[true]D]", "E4010@2:14 E3001@5:8"},
		{"string", "Pool[[\"a\"]D]", "E7002@2:14 E3001@5:8"},
		{"option", "Pool[Option[[zork]D]]", "E3001@2:21 E3001@5:8"},
		{"result", "Handle[Result[[zork]i64, D]]", "E3001@2:23 E3001@5:8"},
		{"columns", "Handle[soa [zork]D]", "E3001@2:20 E3001@5:8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := fmt.Sprintf("struct A {\n    f: %s\n}\nstruct D {\n    g: Bad\n}\nfn main() {}\n", tc.typ)
			checkDiagnostics(t, source, tc.want)
		})
	}

	t.Run("generic containing an unprepared payload", func(t *testing.T) {
		checkDiagnostics(t, `struct A[T] {
    f: Handle[Result[[zork]i64, D]]
    t: T
}
struct D {
    g: Bad
}
fn main() {}
`, "E3001@2:23 E3001@6:8")
	})

	t.Run("doubtful field type", func(t *testing.T) {
		// 5.10 makes C doubtful in the first pass. 17.2 suppresses
		// its field error and the initializer type comparison in g.
		checkDiagnostics(t, `struct B {
    f: Pool[[zork]C]
}
struct C {
    g: B
}
fn g(c: ref C) {
    let x: str = c
}
fn main() {}
`, "E3001@2:14")
	})

	t.Run("union before constant", func(t *testing.T) {
		// 5.10 rejects a pool struct payload. By 17.1 its anchor
		// precedes the undefined name in the length's input.
		checkDiagnostics(t, `union B {
    K1(A)
}
let k2: i64 = zork
struct A {
    f0: Pool[[k2]B]
}
fn main() {}
`, "E4020@2:8 E3001@4:15")
	})
}

func TestWrongLengthSignatureDiagnostics(t *testing.T) {
	// Resolving Result's copy class must not check D under A.
	// Once D is doubtful, each bracketed parameter is unknown (13.3, 17.2).
	const prefix = `struct A {
    f: Handle[Result[[zork]i64, D]]
}
struct D {
    g: Bad
}
`
	for _, typ := range []string{"List[D]", "Map[i32, D]", "Saves[Pool[[2]D]]", "soa []D", "Box[D]"} {
		t.Run(typ, func(t *testing.T) {
			source := prefix + fmt.Sprintf("fn f(x: ref %s) {\n    let x2: str = x\n}\nfn main() {}\n", typ)
			if typ == "Box[D]" {
				// Keep the nongeneric preparation path in the other cases.
				source += "struct Box[T] {\n    item: T\n}\n"
			}
			checkDiagnostics(t, source, "E3001@2:23 E3001@5:8")
		})
	}

	t.Run("external array of a doubtful element", func(t *testing.T) {
		checkDiagnostics(t, `let n: i64 = zork
struct D {
    g: Bad
}
extern "f" fn f(x: [n]D)
fn main() {}
`, "E3001@1:14 E3001@3:8")
	})
	t.Run("column array of an unknown bracketed element", func(t *testing.T) {
		checkDiagnostics(t, `let n: i64 = zork
struct D {
    g: Bad
}
fn f(x: ref soa [n][2]D) {}
fn main() {}
`, "E3001@1:14 E3001@3:8")
	})
}

func TestUnknownSizeLiteralDiagnostics(t *testing.T) {
	const prefix = `let n: i64 = zork
struct L {
    f: [n]i64
}
`
	t.Run("borrowed", func(t *testing.T) {
		// 6.2 and 13.3: L remains the expected element type.
		checkDiagnostics(t, prefix+`fn a(x: ref []L) {}
fn main() {
    a([true])
}
`, "E3001@1:14 E4001@7:8")
	})
	t.Run("inferred", func(t *testing.T) {
		// The first element still determines the expected type of true.
		checkDiagnostics(t, prefix+`fn main() {
    let a = [L{f: []}, true]
}
`, "E3001@1:14 E4001@6:24")
	})
	t.Run("borrowed generic element", func(t *testing.T) {
		checkDiagnostics(t, prefix+`struct Box[T] {
    item: T
}
fn a(x: ref []Box[[n]i32]) {}
fn main() {
    a([true])
}
`, "E3001@1:14 E4001@10:8")
	})
	for _, tc := range []struct{ expr, want string }{
		{"Some(L{f: []})", "E4001@6:11"},
		{"ok_or(Some(1), L{f: []})", "E4001@6:11"},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			// An unknown payload size does not erase the constructor's type.
			checkDiagnostics(t, prefix+"fn main() {\n    print("+tc.expr+")\n}\n", "E3001@1:14 "+tc.want)
		})
	}
}

func TestDoubtfulOperandDiagnostics(t *testing.T) {
	// 22.4 and 13.3 leave the second operand of * and / untyped
	// when the first is unknown. The other calls have no expectation.
	for _, tc := range []struct {
		expr          string
		col           int
		doubtfulError bool
	}{
		{"a / zeroed()", 15, false},
		{"a / filled(1)", 15, false},
		{"a == zeroed()", 16, true},
		{"zeroed() / a", 11, true},
		{"wrapping_add(a, zeroed())", 27, true},
		{"a * zeroed()", 15, false},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			const source = "let a: i32 = %s\nfn main() {\n    print(%s)\n}\n"
			contextError := fmt.Sprintf("E4009@3:%d", tc.col)
			want := "E3001@1:14"
			if tc.doubtfulError {
				want += " " + contextError
			}
			checkDiagnostics(t, fmt.Sprintf(source, "zork", tc.expr), want)
			checkDiagnostics(t, fmt.Sprintf(source, "1", tc.expr), contextError)
		})
	}
	checkDiagnostics(t, `struct P {
    v: Vec2
    g: Bad
}
fn f(p: ref P) {
    let w = p.v * zeroed()
}
fn main() {}
`, "E3001@3:8")
}

func TestNonIntegerLengthWithUntypedLiteralParts(t *testing.T) {
	// 5.3 and 13.3. Untyped parts leave the literal's non-integer type
	// available for the length check.
	const prefix = `struct S {
    x: i64
}
union U {
    Item(i64)
}
let a: i64 = 1
`
	for _, length := range []string{"S{x: 1 << 2}", "S{x: -zeroed()}", "S{x: a + zeroed()}", "U.Item(1 << 2)"} {
		t.Run(length, func(t *testing.T) {
			checkDiagnostics(t, prefix+fmt.Sprintf(`fn f(b: ref [%s]i32) {}
struct Field {
    a: [%s]i32
}
fn main() {
    var a: [%s]i32
}
`, length, length, length), "E4010@8:14 E4010@10:9 E4010@13:13")
		})
	}
	// Errors in the parts still make both literals unknown.
	checkAllDiagnosticAnchors(t, parse(t, prefix+`fn f(b: ref [S{x: -missing}]i32) {}
fn g(b: ref [U.Item(1 << false)]i32) {}
fn main() {}
`), "[E3001@0:8:20 E4015@0:9:23]")
}

func TestCallWithUntypedArgument(t *testing.T) {
	// 13.3 and 17.2. The unknown type comes from the parameter
	// declaration. Its local uses contain no doubtful lookup.
	checkDiagnostics(t, `struct D {
    x: i64
    g: Bad
}
fn good(a: i64) -> i64 {
    return a
}
fn field(d: ref D) {
    let s: str = good(d.x)
}
fn whole(d: ref D) {
    let s: str = good(d)
}
fn main() {}
`, "E3001@3:8 E4001@9:18 E4001@12:18")
}

func TestCompositeWithUntypedOperand(t *testing.T) {
	// 13.3. A fixed composite type remains available when only its
	// operand's type is unknown.
	checkDiagnostics(t, `struct D {
    x: i64
    g: Bad
}
struct S {
    x: i64
}
union U {
    Item(i64)
}
fn record(d: ref D) {
    let s: str = S{x: -d.x}
}
fn tagged(d: ref D) {
    let s: str = U.Item(-d.x)
}
fn main() {}
`, "E3001@3:8 E4001@12:18 E4001@15:18")
}

func TestDoubtfulSubexpressionDiagnostics(t *testing.T) {
	// 13.3 and 17.2. The unknown type must survive both call levels.
	// The bad numeric literal and implicit copy keep their types.
	checkDiagnostics(t, `let bad: i64 = zork
fn good(x: i64) -> i64 {
    return 1
}
fn from_bad() {
    let x: str = good(good(bad))
}
fn from_mask() {
    let x: i32 = any_of(bad)
}
fn from_load() {
    let xs: [4]f32 = zeroed()
    let x: i32 = load4(xs, bad)
}
fn from_select() {
    let v: f32x4 = zeroed()
    print(select(bad == 1, v, v))
}
fn main() {}
`, "E3001@1:16")

	checkAllDiagnosticAnchors(t, parse(t, `fn good(x: f64) -> i64 {
    return 1
}
fn main() {
    let x: str = good(1 + 2.0)
}
`), "[E4001@0:5:23 E4001@0:5:18]")

	checkAllDiagnosticAnchors(t, parse(t, `fn good(x: [1]i64) -> i64 {
    return x[0]
}
fn main() {
    let a: [1]i64 = zeroed()
    let x: str = good(a)
}
`), "[E6001@0:6:23 E4001@0:6:18]")
}

func TestLiteralSubexpressionDiagnostics(t *testing.T) {
	// 13.3. A shape error makes the literal unknown even if all its
	// children are valid. A call containing it also has an unknown type.
	checkAllDiagnosticAnchors(t, parse(t, `struct S {
    item: i64
}
union U {
    Item(i64)
}
fn take_array(x: [2]i64) -> i64 {
    return 0
}
fn take_struct(x: S) -> i64 {
    return 0
}
fn take_union(x: U) -> i64 {
    return 0
}
fn main() {
    let a: str = take_array([1])
    let b: str = take_struct(S{wrong: 1})
    let c: str = take_union(U.Item())
}
`), "[E4018@0:17:29 E4008@0:18:30 E4007@0:19:31]")
}

func TestQualifiedPoolLiteralDiagnostics(t *testing.T) {
	p := parse(t, `import m

struct V {
    p: Pool[i32]
}

fn f() {
    print(m.W{p: 1})
}

fn g() {
    print(V{p: 1})
}

fn main() {}
`)
	tokens, d := lexer.ScanFile([]byte("pub struct W {\n    p: Pool[i32]\n}\n"), 1)
	if d != nil {
		t.Fatal(d)
	}
	module, d := parser.ParseModule(tokens, p.ExprCount, nil)
	if d != nil {
		t.Fatal(d)
	}
	p.Modules = []ast.Module{{}, {Name: "m"}}
	p.Imports = map[*ast.Import]ast.ImportTarget{p.Decls[0].(*ast.Import): {File: 1}}
	p.Public = module.Public
	p.Decls = append(p.Decls, module.Decls...)
	p.ExprCount = module.ExprCount
	p.TokenCount += module.TokenCount

	// 20.2, 13.3 and 23.12 anchor E4030 at W and V. 20.2
	// still checks the fields, which both have E4001 at 1.
	checkAllDiagnosticAnchors(t, p, "[E4030@0:8:13 E4001@0:8:18 E4030@0:12:11 E4001@0:12:16]")
	_, ds := analyzeAll(p)
	if ds == nil || ds.Code != "E4030" || ds.File != 0 || ds.Line != 8 || ds.Column != 13 ||
		len(ds.Rest) != 1 || ds.Rest[0].Code != "E4030" || ds.Rest[0].File != 0 ||
		ds.Rest[0].Line != 12 || ds.Rest[0].Column != 11 || ds.More != 0 {
		t.Fatalf("wrong 17.1 report: %+v", ds)
	}
}

func checkAllDiagnosticAnchors(t *testing.T, p *ast.Program, want string) {
	t.Helper()
	var got []string
	checkDeclarations(p, func(d lexer.Diagnostic) {
		got = append(got, fmt.Sprintf("%s@%d:%d:%d", d.Code, d.File, d.Line, d.Column))
	})
	if fmt.Sprint(got) != want {
		t.Errorf("got %v, want %s", got, want)
	}
}

func TestDoubtfulNoneAsCallee(t *testing.T) {
	// 13.3 and 17.2. The doubtful name makes the literals around it unknown.
	checkDiagnostics(t, `struct None {
    x: i64
}
struct S {
    x: i64
}
let g: i64 = S{x: None(1)}
fn f(a: ref [S{x: None(1)}]i32) {}
fn main() {}
`, "E3002@1:8")
}

func TestErrorsThatKeepTheType(t *testing.T) {
	// 13.3. An argument with such an error leaves the call its type.
	checkAllDiagnosticAnchors(t, parse(t, `fn g(b: bool) -> i64 {
    return 1
}
fn main() {
    let x: str = g(1)
}
`), "[E4001@0:5:20 E4001@0:5:18]")
}
