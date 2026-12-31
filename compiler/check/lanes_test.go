package check

import (
	"fmt"
	"slices"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
	"github.com/chidoli-lang/chidoli/compiler/parser"
)

// 28.7. Check the selected diagnostic after the other operand is known.
func TestLaneHelp(t *testing.T) {
	const prefix = `fn main() {
    var v: f32x4 = zeroed()
    let m: boolx4 = zeroed()
    let x: f32 = 2.0
    var i: i32x8 = zeroed()
    let j: i32x8 = zeroed()
    `
	const spread = "Spread the number first: `let all: f32x4 = filled(x)`, with the type of the other operand. With float lanes, an integer literal needs a fraction there: `2.0` for `2`."
	const comparison = "A comparison does not give its operands a type. Bind the value first: `let limit: f32x4 = filled(x)`."
	const mul = "Integer lanes have no `*` that is checked. Write `wrapping_mul(a, b)` if it may wrap, or multiply single numbers in a loop. Spread a single number first: `let b: i32x8 = filled(x)`, with the type of the lanes."
	const div = "Integer lanes have no division. Divide single numbers in a loop. `v >> n` divides by 2 to the power `n`, but rounds down: -7 gives -4 for `n` = 1."
	const shl = "Integer lanes have no `<<` that is checked. Write `wrapping_shl(v, n)` if bits may be lost, or shift single numbers in a loop."
	const amount = "One amount serves all lanes. Give a single `u32`."
	const negate = "Declare `let zero: i32x8 = zeroed()`, with the type of the lanes, and write `wrapping_sub(zero, v)`."
	const condition = "A mask has a `bool` for each lane. Ask `any_of(m)` or `all_of(m)`; join masks with `&`, `|` and `~`."
	for _, tc := range []struct{ body, code, help string }{
		{"let w: f32x4 = @x + v", "E4001", spread},
		{"let w: f32 = @v * x", "E4001", spread},
		{"let w: f32x8 = 2.0 / @v", "E4001", spread},
		{"let w = v * @2", "E4001", spread},
		{"let w = x < @v", "E4001", spread},
		{"v += @2.0", "E4001", spread},
		{"let w = v + @i", "E4001", ""},
		{"let n = i @* j", "E4002", mul},
		{"let n = i * @2", "E4001", mul},
		{"i @*= j", "E4002", mul},
		{"i *= @2", "E4001", mul},
		{"let n = i @/ j", "E4002", div},
		{"let n = i % @2", "E4001", div},
		{"i @/= j", "E4002", div},
		{"i %= @2", "E4001", div},
		{"let w = v @% v", "E4002", ""},
		{"let d: f64x4 = zeroed()\n    let w = d @& d", "E4002", ""},
		{"let n = i @<< 1", "E4002", shl},
		{"i @<<= 1", "E4002", shl},
		{"let n = i @>> j", "E4015", amount},
		{"i @>>= j", "E4015", amount},
		{"let n = @wrapping_shl(i, j)", "E4015", amount},
		{"let n = i @>> i[0]", "E4015", ""},
		{"let n = wrapping_neg(@i)", "E4001", negate},
		{"let n: i32 = wrapping_neg(@i)", "E4001", negate},
		{"let w = @f32x8(x)", "E3005", "Write `let v: f32x8 = filled(x)`, with the type that was written, or load the lanes with `load8(xs, i)`."},
		{"let w = @i32x4(x)", "E3005", "Write `let v: i32x4 = filled(x)`, with the type that was written, or load the lanes with `load4(xs, i)`."},
		{"let w = @i32x8(i)", "E3005", "Write `let v: i32x8 = filled(x)`, with the type that was written, or load the lanes with `load8(xs, i)`."},
		{"let n = @boolx4(true)", "E3005", "Write `let m: boolx4 = filled(x)`, or compare lanes."},
		{"let n = @boolx4(m)", "E3005", "Write `let m: boolx4 = filled(x)`, or compare lanes."},
		{"let w = @f32x8", "E3005", ""},
		{"let n = v < @filled(1.0)", "E4009", comparison},
		{"let n = @zeroed() < v", "E4009", comparison},
		{"let w = select(m, v, @filled(1.0))", "E4009", ""},
		{"if @m {}", "E4003", condition},
		{"if @v {}", "E4003", ""},
		{"assert(@m)", "E4001", condition},
		{"let n = any_of(@v)", "E4001", ""},
		{"let n = m @and m", "E4002", condition},
		{"let n = m @or m", "E4002", condition},
		{"let n = @not m", "E4002", condition},
		{"let n = m @^ m", "E4002", ""},
		{"@v[0] = 1.0", "E5008", "A lane is a value. Write the numbers into an array and load it, or choose lanes with `select`."},
	} {
		t.Run(tc.body, func(t *testing.T) {
			source, at := marked(t, prefix+tc.body+"\n}\n")
			_, ds := analyzeAll(parse(t, source))
			if ds == nil || ds.Code != tc.code || ds.Position != at || ds.Help != tc.help {
				t.Fatalf("want %s at %v with help %q, got %+v", tc.code, at, tc.help, ds)
			}
		})
	}
}

// 28.4. Pass the numeric column instead of the entire column slice.
func TestLaneColumnSliceHelp(t *testing.T) {
	source, at := marked(t, `struct Cell {
    x: f32
}

fn probe(ps: ref soa []Cell) {
    let v = load4(@ps, 0)
}

fn main() {}
`)
	_, d := analyzeAll(parse(t, source))
	if d == nil || d.Code != "E4001" || d.Position != at || d.Help != "Pass a numeric column, such as `ps.x`." {
		t.Fatalf("want E4001 at %v with numeric column help, got %+v", at, d)
	}
}

// 28.4 and 13.3 supply the fallback slice type. The parser checks the
// shape of a mut argument before the checker can use that type.
func TestLaneTransferSliceExpressions(t *testing.T) {
	for _, width := range []int{4, 8} {
		for _, tc := range []struct{ expr, loadCode, storeCode string }{
			{"None", "E4001", "E4001"},
			{"Some(1)", "E4001", "E5008"},
			{"zeroed()", "E4001", "E5008"},
			{"filled(1.0)", "E4001", "E5008"},
			{"[1.0, 2.0, 3.0, 4.0, 5.0, 6.0, 7.0, 8.0]", "", "E5008"},
		} {
			for _, transfer := range []struct{ stmt, code string }{
				{fmt.Sprintf("let v: f32x%d = load%d(@%s, 0)", width, width, tc.expr), tc.loadCode},
				{fmt.Sprintf("store%d(mut @%s, 0, zeroed())", width, tc.expr), tc.storeCode},
			} {
				t.Run(transfer.stmt, func(t *testing.T) {
					source := "fn main() {\n    " + transfer.stmt + "\n}\n"
					source, at := marked(t, source)
					tokens, d := lexer.Scan([]byte(source))
					if d != nil {
						t.Fatal(d)
					}
					tree, d := parser.Parse(tokens)
					if transfer.code != "E5008" && d == nil {
						_, ds := analyzeAll(tree)
						if ds != nil {
							d = &ds.Diagnostic
						}
					}
					if transfer.code == "" && d == nil {
						return
					}
					if d == nil || d.Code != transfer.code || d.Position != at {
						t.Fatalf("want %q at %v, got %+v", transfer.code, at, d)
					}
				})
			}
		}
	}
}

// 6.1, 13.3, 28.4 and 28.5. Check every error before selection by declaration.
func TestLaneDiagnosticDependencies(t *testing.T) {
	for _, tc := range []struct{ expr, code string }{
		{"300 + @u", "E4001"},
		{"@u << 1", "E4001"},
		{"@u + 300", "E4001"},
		{"@300 < u", "E4004"},
		{"@u < 1", "E4001"},
		{"u < @300", "E4004"},
		{"load4(xs, @missing)", "E3001"},
		{"load4(xs, id(@missing))", "E3001"},
		{"load4(@missing, 0)", "E3001"},
		{"load4(xs, @true)", "E4001"},
		{"any_of(@missing)", "E3001"},
		{"any_of(id(@missing))", "E3001"},
		{"any_of(@true)", "E4001"},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			source, at := marked(t, `fn id(x: i64) -> i64 {
    return x
}

fn probe(u: u8, xs: ref []f32) {
    let x: i32 = `+tc.expr+"\n}\n\nfn main() {}\n")
			var got []lexer.Diagnostic
			checkDeclarations(parse(t, source), func(d lexer.Diagnostic) { got = append(got, d) })
			if len(got) != 1 || got[0].Code != tc.code || got[0].Position != at {
				t.Fatalf("want only %s at %v, got %+v", tc.code, at, got)
			}
		})
	}
}

// 13.3 and 28.5. An unknown condition without a new error preserves the pair type.
func TestLaneSelectUnknownCondition(t *testing.T) {
	for _, cond := range []string{"~b", "b == 1", "not b"} {
		t.Run(cond, func(t *testing.T) {
			checkDiagnostics(t, `let a = nope
let b = a

fn main() {
    let v: f32x4 = zeroed()
    print(select(`+cond+`, v, v))
}
`, "E3001@1:9 E4001@6:11")
		})
	}
}

// 13.3 and 28.4. An unknown slice makes the whole load unknown.
func TestLaneUnknownArguments(t *testing.T) {
	for _, call := range []string{
		"load4(xs, b)", "load4(xs, b + 1)",
		"any_of(b)", "any_of(~b)", "all_of(b)", "count_of(b)",
	} {
		t.Run(call, func(t *testing.T) {
			checkDiagnostics(t, `let a = nope
let b = a

fn main() {
    let xs: [4]f32 = zeroed()
    let x: i32 = `+call+"\n}\n", "E3001@1:9 E4001@6:18")
		})
	}
	checkDiagnostics(t, `let a = nope
let b = a

fn main() {
    let x: i32 = load4(b, 0)
}
`, "E3001@1:9")
	checkDiagnostics(t, `let a = nope
let b = a

fn main() {
    store4(mut b, 0, zeroed())
}
`, "E3001@1:9 E5003@5:16")
	for _, tc := range []struct{ mode, call, extra string }{
		{"ref", "let v = load4(cs.p, 0)", ""}, {"mut", "store4(mut cs.p, 0, zeroed())", ""},
		{"ref", "store4(mut cs.p, 0, zeroed())", " E5003@10:16"},
		{"ref", "store4(cs.p, 0, zeroed())", " E4021@10:12"},
	} {
		checkDiagnostics(t, `struct Part {
    x: Nope
}

struct Cell {
    p: Part
}

fn first(cs: `+tc.mode+` soa []Cell) {
    `+tc.call+`
}

fn main() {}
`, "E3001@2:8"+tc.extra)
	}
	checkDiagnostics(t, `let size: i64 = nope

struct Grid {
    xs: [size]i32
}

fn first(g: ref Grid) {
    let v: f32x4 = load4(g.xs, 0)
}

fn fill(g: mut Grid) {
    store4(mut g.xs, 0, filled(0.5))
}

fn main() {}
`, "E3001@1:17 E4001@8:20 E4001@12:32")
}

// 28.1–28.5. Verify codes and anchors before declaration-level suppression.
func TestLaneRejectedExamples(t *testing.T) {
	const setup = `struct Cell {
    v: f32x4
}

fn raise(x: mut f32) {}

fn probe(ns: ref []i32, ps: mut []u32, ds: ref []f64, ls: mut []i64) {
    var xs: [6]f32 = zeroed()
    var v: f32x8 = zeroed()
    let w: f32x8 = zeroed()
    var u: f32x4 = zeroed()
    var x: f32 = 2.0
    let m: boolx8 = zeroed()
    let n: boolx4 = zeroed()
    var i: i32x8 = zeroed()
    let j: i32x8 = zeroed()
    let p: u32x8 = zeroed()
    let a: u32x4 = zeroed()
    let k: i32x4 = zeroed()
    let d: f64x4 = zeroed()
    let scalar: i32 = 1
    var s: Cell = zeroed()
    `
	for _, tc := range []struct{ code, stmt string }{
		{"E4009", "let out = @filled(1.0)"},
		{"E4001", "let out: f32x8 = @1.0"},
		{"E4001", "let out: f32x8 = filled(@1)"},
		{"E4001", "let out: f32x4 = @v"},
		{"E4001", "let out: f32x4 = @k"},
		{"E4001", "let out: f32x4 = @d"},
		{"E4002", "let out: u32x4 = filled(@-1)"},
		{"E4005", "let out = v.@x"},
		{"E4005", "let out = v.@len"},
		{"E6002", "let out = @copy(v)"},
		{"E4001", "print(@v)"},
		{"E4020", "let out: Map[@f32x4, i64]"},
		{"E4014", "let out = @f32(v)"},
		{"E4014", "let out = @i32(v)"},
		{"E4001", "let out = v * @2.0"},
		{"E4001", "let out = @2.0 * v"},
		{"E4001", "let out = v * @x"},
		{"E4001", "let out = x * @v"},
		{"E4001", "let out = v + @u"},
		{"E4009", "let out = v < @filled(1.0)"},
		{"E4001", "v += @1.0"},
		{"E4002", "let out = v @% w"},
		{"E4002", "let out = v @<< 1"},
		{"E4002", "let out = v @>> 1"},
		{"E4002", "let out = v @& w"},
		{"E4002", "let out = m @== m"},
		{"E4002", "let out = m @+ m"},
		{"E4002", "let out = m @^ m"},
		{"E4002", "let out = m @and m"},
		{"E4003", "if @v < w {}"},
		{"E4002", "let out = i @* j"},
		{"E4002", "let out = i @/ j"},
		{"E4002", "let out = i @% j"},
		{"E4002", "let out = i @<< 1"},
		{"E4002", "i @*= j"},
		{"E4001", "let out = i + @1"},
		{"E4001", "let out = i + @scalar"},
		{"E4001", "let out = i + @p"},
		{"E4002", "let out = @-p"},
		{"E4015", "let out = i @>> j"},
		{"E4015", "let out = i @>> scalar"},
		{"E5008", "@u[0] = 1.0"},
		{"E5008", "raise(mut @u[0])"},
		{"E5008", "@s.v[0] += 1.0"},
		{"E4001", "let out = u[@1.0]"},
		{"E4006", "let out = u@[true]"},
		{"E4005", "let out = u[0].@x"},
		{"E4007", "let out = @load4(xs)"},
		{"E4001", "let out = load4(xs, @0.5)"},
		{"E4001", "let out = load4(xs, @true)"},
		{"E4021", "let out: i32 = load4(@mut xs, 0)"},
		{"E4001", "let out = load4(@1.0, 0)"},
		{"E4001", "store8(mut xs, 0, @u)"},
		{"E4021", "store4(@xs, 0, u)"},
		{"E4021", "store4(@[1, 2, 3, 4], 0, filled(1))"},
		{"E4017", "let out = @store4(mut xs, 0, u)"},
		{"E4017", "@load4(xs, 0)"},
		{"E4001", "let out: f32x8 = @load8(ns, 0)"},
		{"E4001", "store4(mut ps, 0, @load4(ns, 0))"},
		{"E4001", "store4(mut ps, 0, filled(@0.5))"},
		{"E4001", "let out: f64x4 = @load4([1.0, 2.0, 3.0, 4.0], 0)"},
		{"E4001", "let out = load4([@1, 2, 3, 4], 0)"},
		{"E4001", "let out: f64x4 = load4(@ls, 0)"},
		{"E4021", "store4(@ls, 0, filled(1))"},
		{"E4001", "store4(mut @x, 0, filled(1.0))"},
		{"E5009", "store8(@mut ps, 0, load8(ps, 0) + p)"},
		{"E4001", "let out = select(m, v, @u)"},
		{"E4001", "let out = select(n, @v, v)"},
		{"E4001", "let out = select(m, @1.0, 2.0)"},
		{"E4001", "let out = select(@v, v, v)"},
		{"E4001", "let out = select(m & @n, v, v)"},
		{"E4009", "let out = select(m, v, @filled(0.0))"},
		{"E4001", "let out = any_of(@v)"},
		{"E4001", "let out = any_of(@true)"},
		{"E4001", "assert(@m)"},
		{"E4017", "@count_of(m)"},
		{"E4001", "let out = wrapping_mul(a, @3)"},
		{"E4001", "let out = wrapping_add(a, @k)"},
		{"E4001", "let out = wrapping_add(@u, u)"},
		{"E4001", "let out = wrapping_add(@m, m)"},
		{"E4015", "let out = @wrapping_shl(a, a)"},
		{"E4001", "let out = sqrt(@a)"},
		{"E4001", "let out = wrapping_neg(@k)"},
		{"E4001", "let out = checked_add(@a, a)"},
		{"E4001", "let out = saturating_add(@k, k)"},
	} {
		t.Run(tc.stmt, func(t *testing.T) {
			checkLaneDiagnostic(t, setup+tc.stmt+"\n}\n\nfn main() {}\n", tc.code)
		})
	}
	for _, tc := range []struct{ code, decl string }{
		{"E4020", "type Speed = distinct @f32x4"},
		{"E3002", "struct @f32x4 {\n    x: f32\n}"},
		{"E3002", "struct @i32x4 {\n    x: i32\n}"},
		{"E4020", "extern \"lanes\" fn lanes(x: ref @[1]i32x4)"},
		{"E7002", "let x = @wrapping_add(ones, ones)"},
		{"E7002", "let x = ones@[0]"},
		{"E7001", "let x: i32x4 = filled(2147483647) @+ filled(1)"},
		{"E7001", "let x: u32x4 = zeroed() @- filled(1)"},
		{"E7001", "let x: i32x4 = @-filled(-2147483648)"},
		{"E7001", "let x = ones @>> 32"},
	} {
		t.Run(tc.decl, func(t *testing.T) {
			checkLaneDiagnostic(t, "let ones: i32x4 = filled(1)\n"+tc.decl+"\n\nfn main() {}\n", tc.code)
		})
	}
}

func checkLaneDiagnostic(t *testing.T, source, code string) {
	t.Helper()
	source, at := marked(t, source)
	tree := parse(t, source)
	_, got := analyzeAll(tree)
	if got == nil || got.Code != code || got.Position != at {
		t.Fatalf("want %s at %v, got %+v", code, at, got)
	}
	if code == "E4021" {
		var all []lexer.Diagnostic
		checkDeclarations(tree, func(d lexer.Diagnostic) { all = append(all, d) })
		if len(all) != 1 || all[0].Code != code || all[0].Position != at {
			t.Fatalf("want only %s at %v, got %+v", code, at, all)
		}
	}
}

// 36.2. Check the table independently of the C layout assertions.
func TestLaneMemoryLayout(t *testing.T) {
	tree := parse(t, `struct Cell {
    hit: boolx4
    at: f64x4
    n: i32x4
}

struct Mark {
    on: bool
    at: f64x4
}

struct Both {
    n: i32
    at: f64x8
    hit: boolx8
}

let value: Option[f64x4] = None
let flags: Option[boolx4] = None
let items: [3]f64x8 = zeroed()

fn main() {}
`)
	p, d := AnalyzeForTranslation(tree)
	if d != nil {
		t.Fatal(d)
	}
	for i, want := range []struct {
		size, align, payload int64
		fields               []int64
	}{
		{64, 8, 0, []int64{0, 16, 48}},
		{40, 8, 0, []int64{0, 8}},
		{104, 8, 0, []int64{0, 8, 72}},
		{40, 8, 8, nil},
		{20, 4, 4, nil},
		{192, 8, 0, nil},
	} {
		decl := tree.Decls[i]
		var typ Type
		if b, ok := decl.(*ast.Binding); ok {
			typ, _ = p.Global(b)
		} else {
			typ = p.DeclType(decl)
		}
		if typ.Size() != want.size || typ.Align() != want.align || typ.t.payloadOffset != want.payload ||
			!slices.Equal(typ.t.fieldOffsets, want.fields) {
			t.Errorf("layout %d: size %d align %d, payload %d, fields %v", i, typ.Size(), typ.Align(), typ.t.payloadOffset, typ.t.fieldOffsets)
		}
	}
}
