package interp

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

func TestFieldIndex(t *testing.T) {
	t.Parallel()

	sizes := []int{0, 1, nameIndexMin - 1, nameIndexMin, nameIndexMin + 1, 100}
	for _, n := range sizes {
		t.Run(fmt.Sprintf("n=%d", n), func(t *testing.T) {
			t.Parallel()
			fields := make([]StructField, n)
			for i := range n {
				fields[i] = StructField{Name: fmt.Sprintf("f%d", i), Type: TypeI32}
			}
			st := ComputeStructLayout("S", fields)

			wantMap := n >= nameIndexMin
			if (st.fieldIndex != nil) != wantMap {
				t.Fatalf("fieldIndex != nil is %v, want %v (n=%d, nameIndexMin=%d)",
					st.fieldIndex != nil, wantMap, n, nameIndexMin)
			}
			if wantMap && len(st.fieldIndex) != n {
				t.Fatalf("len(fieldIndex) = %d, want %d", len(st.fieldIndex), n)
			}

			if got := st.FieldIndex("unknown"); got != -1 {
				t.Errorf("FieldIndex(unknown) = %d, want -1", got)
			}
			if n == 0 {
				if got := st.FieldIndex("f0"); got != -1 {
					t.Errorf("FieldIndex(f0) on empty struct = %d, want -1", got)
				}
				return
			}

			checks := []int{0, n / 2, n - 1}
			for _, want := range checks {
				name := fmt.Sprintf("f%d", want)
				if got := st.FieldIndex(name); got != want {
					t.Errorf("FieldIndex(%q) = %d, want %d", name, got, want)
				}
			}
		})
	}
}

func TestCaseIndex(t *testing.T) {
	t.Parallel()

	sizes := []int{1, nameIndexMin - 1, nameIndexMin, nameIndexMin + 1, 100}
	for _, n := range sizes {
		t.Run(fmt.Sprintf("n=%d", n), func(t *testing.T) {
			t.Parallel()
			cases := make([]UnionCase, n)
			for i := range n {
				cases[i] = UnionCase{Name: fmt.Sprintf("C%d", i)}
			}
			ut := NewUnionType("U", cases)

			wantMap := n >= nameIndexMin
			if (ut.caseIndex != nil) != wantMap {
				t.Fatalf("caseIndex != nil is %v, want %v (n=%d, nameIndexMin=%d)",
					ut.caseIndex != nil, wantMap, n, nameIndexMin)
			}
			if wantMap && len(ut.caseIndex) != n {
				t.Fatalf("len(caseIndex) = %d, want %d", len(ut.caseIndex), n)
			}

			if got := ut.CaseIndex("Unknown"); got != -1 {
				t.Errorf("CaseIndex(Unknown) = %d, want -1", got)
			}
			checks := []int{0, n / 2, n - 1}
			for _, want := range checks {
				name := fmt.Sprintf("C%d", want)
				if got := ut.CaseIndex(name); got != want {
					t.Errorf("CaseIndex(%q) = %d, want %d", name, got, want)
				}
			}
		})
	}

	opt := NewOptionType(TypeI32)
	if opt.caseIndex != nil {
		t.Errorf("Option built unexpected caseIndex map")
	}
	if opt.CaseIndex("None") != 0 || opt.CaseIndex("Some") != 1 || opt.CaseIndex("Other") != -1 {
		t.Errorf("Option CaseIndex unexpected: None=%d Some=%d Other=%d",
			opt.CaseIndex("None"), opt.CaseIndex("Some"), opt.CaseIndex("Other"))
	}

	res := NewResultType(TypeI32, TypeU8)
	if res.caseIndex != nil {
		t.Errorf("Result built unexpected caseIndex map")
	}
	if res.CaseIndex("Ok") != 0 || res.CaseIndex("Err") != 1 || res.CaseIndex("Other") != -1 {
		t.Errorf("Result CaseIndex unexpected: Ok=%d Err=%d Other=%d",
			res.CaseIndex("Ok"), res.CaseIndex("Err"), res.CaseIndex("Other"))
	}
}

func TestParseTypeDeepPrefixChain(t *testing.T) {
	// Not parallel: measures goroutine stack growth via runtime.MemStats.
	const depth = 50000
	tokens := make([]Token, 0, depth*2+2)
	for i := range depth {
		tokens = append(tokens,
			Token{Kind: TokLBracket, Pos: Pos{Line: 1, Col: i + 1}},
			Token{Kind: TokRBracket, Pos: Pos{Line: 1, Col: i + 1}},
		)
	}
	tokens = append(tokens,
		Token{Kind: TokIdent, Text: "i64", Pos: Pos{Line: 1, Col: depth + 1}},
		Token{Kind: TokEOF, Pos: Pos{Line: 1, Col: depth + 2}},
	)

	var before, after runtime.MemStats
	runtime.GC()
	// A collection would shrink the stack before it is measured.
	prev := debug.SetGCPercent(-1)
	t.Cleanup(func() { debug.SetGCPercent(prev) })
	runtime.ReadMemStats(&before)

	p := &parser{tokens: tokens}
	got := p.parseType()

	runtime.ReadMemStats(&after)
	// Recursive parseType holds one stack frame per prefix (tens of MB of stack
	// for 50,000 prefixes); iterative parseType keeps stack usage flat.
	const maxStackDelta = 4 << 20
	if after.StackInuse > before.StackInuse && after.StackInuse-before.StackInuse > maxStackDelta {
		t.Fatalf("parseType grew StackInuse by %d bytes (limit %d)", after.StackInuse-before.StackInuse, maxStackDelta)
	}

	cur := got
	for i := range depth {
		st, ok := cur.(*SliceTypeExpr)
		if !ok {
			t.Fatalf("depth %d: got %T, want *SliceTypeExpr", i, cur)
		}
		if st.Pos.Col != i+1 {
			t.Fatalf("depth %d: pos col = %d, want %d", i, st.Pos.Col, i+1)
		}
		cur = st.Elem
	}
	named, ok := cur.(*NamedTypeExpr)
	if !ok || named.Name != "i64" || named.Pos.Col != depth+1 {
		t.Fatalf("innermost type = %#v, want NamedTypeExpr i64 at col %d", cur, depth+1)
	}

	// Verify mixed prefix kinds preserve node types, lengths and positions, from the
	// outermost inwards.
	mixed := []Token{
		{Kind: TokSoa, Pos: Pos{Line: 1, Col: 1}},
		{Kind: TokLBracket, Pos: Pos{Line: 1, Col: 5}},
		{Kind: TokRBracket, Pos: Pos{Line: 1, Col: 6}},
		{Kind: TokSoa, Pos: Pos{Line: 1, Col: 8}},
		{Kind: TokLBracket, Pos: Pos{Line: 1, Col: 12}},
		{Kind: TokInt, Text: "3", Pos: Pos{Line: 1, Col: 13}},
		{Kind: TokRBracket, Pos: Pos{Line: 1, Col: 14}},
		{Kind: TokLBracket, Pos: Pos{Line: 1, Col: 15}},
		{Kind: TokInt, Text: "2", Pos: Pos{Line: 1, Col: 16}},
		{Kind: TokRBracket, Pos: Pos{Line: 1, Col: 17}},
		{Kind: TokLBracket, Pos: Pos{Line: 1, Col: 18}},
		{Kind: TokRBracket, Pos: Pos{Line: 1, Col: 19}},
		{Kind: TokIdent, Text: "u8", Pos: Pos{Line: 1, Col: 20}},
		{Kind: TokEOF, Pos: Pos{Line: 1, Col: 22}},
	}
	mt := (&parser{tokens: mixed}).parseType()
	s0, ok := mt.(*SoaSliceTypeExpr)
	if !ok || s0.Pos.Col != 1 {
		t.Fatalf("mixed[0] = %#v, want SoaSliceTypeExpr at col 1", mt)
	}
	s1, ok := s0.Elem.(*SoaArrayTypeExpr)
	if !ok || s1.Pos.Col != 12 {
		t.Fatalf("mixed[1] = %#v, want SoaArrayTypeExpr at col 12", s0.Elem)
	}
	if n, ok := s1.Len.(*IntLitExpr); !ok || n.Text != "3" {
		t.Fatalf("mixed[1] has length %#v, want 3", s1.Len)
	}
	s2, ok := s1.Elem.(*ArrayTypeExpr)
	if !ok || s2.Pos.Col != 15 {
		t.Fatalf("mixed[2] = %#v, want ArrayTypeExpr at col 15", s1.Elem)
	}
	if n, ok := s2.Len.(*IntLitExpr); !ok || n.Text != "2" {
		t.Fatalf("mixed[2] has length %#v, want 2", s2.Len)
	}
	s3, ok := s2.Elem.(*SliceTypeExpr)
	if !ok || s3.Pos.Col != 18 {
		t.Fatalf("mixed[3] = %#v, want SliceTypeExpr at col 18", s2.Elem)
	}
	s4, ok := s3.Elem.(*NamedTypeExpr)
	if !ok || s4.Name != "u8" || s4.Pos.Col != 20 {
		t.Fatalf("mixed[4] = %#v, want NamedTypeExpr u8 at col 20", s3.Elem)
	}
}

// Rule 5.15: distinct types have a primitive base type; recursive distinct
// declarations must fail cleanly rather than overflowing the stack, while
// valid distinct types with primitive bases still resolve and run.
func TestResolveDistinctRecursive(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		src     string
		wantErr string
		wantOut string
	}{
		{
			name: "self",
			src: `type A = distinct A

fn main() {
    let x: A = zeroed()
    print(1)
}
`,
			wantErr: `E4020: recursive distinct type "A" at 1:6`,
		},
		{
			name: "two_ring",
			src: `type A = distinct B

type B = distinct A

fn main() {
    let x: A = zeroed()
    print(1)
}
`,
			wantErr: `E4020: recursive distinct type "A" at 1:6`,
		},
		{
			name: "three_ring",
			src: `type A = distinct B

type B = distinct C

type C = distinct A

fn main() {
    let x: A = zeroed()
    print(1)
}
`,
			wantErr: `E4020: recursive distinct type "A" at 1:6`,
		},
		{
			name: "through_array",
			src: `type A = distinct [2]A

fn main() {
    let x: A = zeroed()
    print(1)
}
`,
			wantErr: `E4020: recursive distinct type "A" at 1:6`,
		},
		{
			name: "through_option",
			src: `type A = distinct Option[A]

fn main() {
    let x: A = zeroed()
    print(1)
}
`,
			wantErr: `E4020: recursive distinct type "A" at 1:6`,
		},
		{
			// Ended by the older struct recursion mark (resolvingStructs), not resolvingDistincts.
			name: "through_struct",
			src: `struct S {
    a: A
}

type A = distinct S

fn main() {
    let s: S = zeroed()
    print(1)
}
`,
			wantErr: `E4011: recursive type "S" at 1:8`,
		},
		{
			name: "unused_ring",
			src: `type A = distinct B

type B = distinct A

fn main() {
    print(1)
}
`,
			wantErr: `E4020: recursive distinct type "A" at 1:6`,
		},
		{
			name: "valid_distinct_types",
			src: `type Meters = distinct i32

type Seconds = distinct i32

fn add_meters(a: Meters, b: Meters) -> Meters {
    return a + b
}

fn main() {
    let d1: Meters = 10
    let d2: Meters = Meters(5)
    let total: Meters = add_meters(d1, d2)
    let t1: Seconds = 3
    let t2: Seconds = Seconds(4)
    let elapsed: Seconds = t1 + t2
    print(i32(total))
    print(i32(elapsed))
}
`,
			wantOut: "15\n7\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			toks, err := Lex([]byte(tc.src))
			if err != nil {
				t.Fatalf("Lex: %v", err)
			}
			prog, err := Parse(toks)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			cp, err := Check(prog)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("Check succeeded, want error %q", tc.wantErr)
				}
				if got := err.Error(); got != tc.wantErr {
					t.Fatalf("Check error = %q, want %q", got, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Check: %v", err)
			}
			var out bytes.Buffer
			stop := Run(cp, RunOptions{
				WriteLine: func(b []byte) error {
					out.Write(b)
					return nil
				},
			})
			if stop != nil {
				t.Fatalf("Run stopped: %v", stop)
			}
			if got := out.String(); got != tc.wantOut {
				t.Fatalf("output = %q, want %q", got, tc.wantOut)
			}
		})
	}
}

// Rules 5.3, 5.10, 5.15, 5.16, 6.9, 23.4, 28.1:
//   - Function calls (plain, generic, cross-module, external, disallowed
//     built-ins) are refused with E7002 in every constant context (global
//     initializers and array/column-array lengths in every type position)
//     before resolving the callee's signature.
//   - Distinct types whose base is not a primitive type are refused with E4020.
//   - Allowed constant expressions (primitive/distinct conversions, zeroed,
//     filled, copy, union/Option/Result constructors, literals, operators,
//     global constants) and primitive distinct bases are accepted and run.
func TestConstCallsAndDistinctBases(t *testing.T) {
	t.Parallel()

	const otherSrc = `pub type Meters = distinct f32

pub let limit: i64 = 2

pub fn f(x: i64) -> i64 {
    return x
}

pub fn gf[T](x: T) -> i64 {
    return 1
}

pub extern "other_ext" fn ext(x: i64) -> i64
`

	const decls = `import other

struct Elem {
    x: i32
}

union Kind {
    One(i32)
}

resource Res

type BaseDist = distinct i32

fn f(x: i64) -> i64 {
    return x
}

fn gf[T](x: T) -> i64 {
    return 1
}

extern "local_ext" fn ext(x: i64) -> i64
`

	type testCase struct {
		name     string
		src      string
		wantCode string // non-empty => Check must fail with this code (no panic / internal)
		wantOut  string // checked when wantCode == ""
	}

	var cases []testCase

	// 1. Constant contexts x disallowed call kinds.
	constContexts := []struct {
		name string
		wrap func(call string) string
	}{
		{"global_let_typed", func(c string) string {
			return fmt.Sprintf("let n: i64 = %s\n\nfn main() {}\n", c)
		}},
		{"global_let_inferred", func(c string) string {
			return fmt.Sprintf("let n = %s\n\nfn main() {}\n", c)
		}},
		{"global_let_after_its_length", func(c string) string {
			return fmt.Sprintf("let arr: [i32(1) + 1]i64 = [%s, 2]\n\nfn main() {}\n", c)
		}},
		{"global_let_array_len", func(c string) string {
			return fmt.Sprintf("let arr: [%s]i32 = zeroed()\n\nfn main() {}\n", c)
		}},
		{"fn_param_array_len", func(c string) string {
			return fmt.Sprintf("fn h(x: [%s]i32) -> i64 {\n    return 1\n}\n\nfn main() {}\n", c)
		}},
		{"fn_ret_array_len", func(c string) string {
			return fmt.Sprintf("fn h() -> [%s]i32 {\n    return zeroed()\n}\n\nfn main() {}\n", c)
		}},
		{"gen_fn_param_array_len", func(c string) string {
			return fmt.Sprintf("let a: [1]i32 = [0]\n\nfn h[T](x: [%s]T) -> i64 {\n    return 1\n}\n\nfn main() {\n    let n = h(a)\n}\n", c)
		}},
		{"gen_fn_ret_array_len", func(c string) string {
			return fmt.Sprintf("fn h[T](x: T) -> [%s]T {\n    return filled(copy(x))\n}\n\nfn main() {\n    let x = h(1)\n}\n", c)
		}},
		{"struct_field_array_len", func(c string) string {
			return fmt.Sprintf("struct S {\n    a: [%s]i32\n}\n\nfn main() {}\n", c)
		}},
		{"gen_struct_field_array_len", func(c string) string {
			return fmt.Sprintf("struct Box[T] {\n    a: [%s]T\n}\n\nfn main() {\n    let b: Box[i32] = zeroed()\n}\n", c)
		}},
		{"union_payload_array_len", func(c string) string {
			return fmt.Sprintf("union U {\n    A([%s]i32)\n}\n\nfn main() {}\n", c)
		}},
		{"local_let_array_len", func(c string) string {
			return fmt.Sprintf("fn main() {\n    let x: [%s]i32 = zeroed()\n}\n", c)
		}},
		{"soa_array_len", func(c string) string {
			return fmt.Sprintf("fn main() {\n    let x: soa [%s]Elem = zeroed()\n}\n", c)
		}},
		{"option_array_len", func(c string) string {
			return fmt.Sprintf("fn main() {\n    let x: Option[[%s]i32] = None\n}\n", c)
		}},
		{"extern_param_array_len", func(c string) string {
			return fmt.Sprintf("extern \"c_h\" fn c_h(x: ref [%s]i32)\n\nfn main() {}\n", c)
		}},
	}

	callKinds := []struct {
		name string
		expr string
	}{
		{"plain", "f(1)"},
		{"generic", "gf(1)"},
		{"other_mod", "other.f(1)"},
		{"other_mod_generic", "other.gf(1)"},
		{"extern", "ext(1)"},
		{"other_mod_extern", "other.ext(1)"},
		{"builtin_clock_ns", "clock_ns()"},
		{"builtin_ok_or", "ok_or(None, 1)"},
		{"builtin_wrong_arguments", "clock_ns(1)"},
		{"undefined", "missing()"},
		{"other_mod_undefined", "other.missing()"},
		{"copy_of_a_literal", "copy(1)"},
		{"copy_of_a_copy", "copy((copy(1)))"},
		{"question", "Some(1)?"},
	}

	for _, ctx := range constContexts {
		for _, ck := range callKinds {
			cases = append(cases, testCase{
				name:     "const/" + ctx.name + "/" + ck.name,
				src:      decls + "\n" + ctx.wrap(ck.expr),
				wantCode: "E7002",
			})
		}
	}

	// Self-referential crash cases from issue 1033.
	cases = append(cases,
		testCase{
			name: "const/self_ref_param",
			src: `fn f(x: [f(zeroed())]i32) -> i64 {
    return 1
}

fn main() {}
`,
			wantCode: "E7002",
		},
		testCase{
			name: "const/self_ref_generic_param",
			src: `let a: [1]i32 = [0]

fn f[T](x: [f(a)]T) -> i64 {
    return 1
}

fn main() {
    let n = f(a)
}
`,
			wantCode: "E7002",
		},
		testCase{name: "const/no_initializer", src: "let g\n\nfn main() {}\n", wantCode: "E7002"},
		testCase{name: "const/no_initializer_typed", src: "let g: i64\n\nfn main() {}\n", wantCode: "E7002"},
		testCase{name: "const/no_initializer_through_a_name", src: "let a = g\n\nlet g: i64\n\nfn main() {}\n", wantCode: "E7002"},
	)

	// 2. Non-primitive distinct bases (5.15, 5.10).
	badDistinctBases := []struct {
		name string
		base string
		body string
	}{
		{"array_conv", "[2]i32", "    let h: [2]i32 = [1, 2]\n    let x: A = A(copy(h))\n"},
		{"soa_array", "soa [2]Elem", ""},
		{"slice", "[]i32", ""},
		{"struct", "Elem", ""},
		{"vector", "Vec2", ""},
		{"union", "Kind", ""},
		{"option", "Option[i32]", ""},
		{"result", "Result[i32, i32]", ""},
		{"distinct_local", "BaseDist", ""},
		{"distinct_other_mod", "other.Meters", ""},
		{"lanes", "f32x4", ""},
		{"mask", "boolx4", ""},
		{"str", "str", ""},
		{"list", "List[i32]", ""},
		{"pool", "Pool[i32]", ""},
		{"handle", "Handle[i32]", ""},
		{"map", "Map[i32, i32]", ""},
		{"saves", "Saves[Pool[i32]]", ""},
		{"arena", "Arena", ""},
		{"resource", "Res", ""},
	}
	for _, bd := range badDistinctBases {
		cases = append(cases, testCase{
			name:     "distinct_bad/" + bd.name,
			src:      fmt.Sprintf("%s\ntype A = distinct %s\n\nfn main() {\n%s}\n", decls, bd.base, bd.body),
			wantCode: "E4020",
		})
	}

	// 3. Allowed constant expressions and primitive distinct bases.
	cases = append(cases, testCase{
		name: "allowed_const_exprs_and_distincts",
		src: `import other

type D8 = distinct i8
type D16 = distinct i16
type D32 = distinct i32
type D64 = distinct i64
type DU8 = distinct u8
type DU16 = distinct u16
type DU32 = distinct u32
type DU64 = distinct u64
type DF32 = distinct f32
type DF64 = distinct f64
type DBool = distinct bool

struct Pair {
    a: i32
    b: i32
}

union Shape {
    Nothing
    Circle(f32)
}

let c_conv: i32 = i32(3) + i32(1.0)
let c_dist: D32 = D32(5)
let c_mod_dist: other.Meters = other.Meters(2.5)
let c_flag: DBool = DBool(true)
let c_zero: [2]i32 = zeroed()
let c_fill: [i32(2) + 1]i32 = filled(7)
let c_copy: [3]i32 = copy(c_fill)
let c_lanes: f32x4 = filled(0.5)
let c_soa: soa [other.limit]Pair = filled(Pair{a: 1, b: 2})
let c_opt_some: Option[i64] = Some(9)
let c_opt_none: Option[i64] = None
let c_res_ok: Result[i64, i32] = Ok(4)
let c_res_err: Result[i64, i32] = Err(6)
let c_union_a: Shape = Shape.Circle(1.5)
let c_union_b: Shape = Shape.Nothing
let c_vec: Vec2 = Vec2{x: 1.0, y: 2.0} + Vec2{x: 3.0, y: 4.0}
let c_lit: [2]i64 = [10, 20]

struct Row[T] {
    a: [i64(D64(1)) + 1]T
}

fn sized[T](x: T) -> i64 {
    let a: [i64(D64(2)) + 1]T = filled(copy(x))
    let r: Row[T] = Row{a: filled(copy(x))}
    return other.f(a.len + r.a.len)
}

fn main() {
    let d8: D8 = 1
    let d16: D16 = 2
    let d64: D64 = 3
    let du8: DU8 = 4
    let du16: DU16 = 5
    let du32: DU32 = 6
    let du64: DU64 = 7
    let df32: DF32 = 1.0
    let df64: DF64 = 2.0
    print(c_conv)
    print(i32(c_dist))
    print(f32(c_mod_dist))
    print(bool(c_flag))
    print(c_copy[2])
    print(c_soa[1].b)
    print(c_lit[1])
    print(i64(i8(d8)) + i64(i16(d16)))
    print(i64(d64) + i64(u8(du8)) + i64(u16(du16)) + i64(u32(du32)) + i64(u64(du64)))
    print(f32(df32) + f32(f64(df64)))
    // After a constant length in a body, calls are allowed again.
    let local: [other.limit + 1]i64 = filled(8)
    print(other.f(local[2]))
    print(sized(true))
}
`,
		wantOut: "4\n5\n2.5\ntrue\n7\n2\n20\n3\n25\n3\n8\n5\n",
	})

	parseProg := func(t *testing.T, src string) *Program {
		t.Helper()
		toks, err := Lex([]byte(src))
		if err != nil {
			t.Fatalf("Lex: %v", err)
		}
		prog, err := Parse(toks)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		return prog
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mainProg := parseProg(t, tc.src)
			if len(mainProg.Imports) > 0 {
				otherProg := parseProg(t, otherSrc)
				mainProg.Modules = []*Module{
					{Name: "", Path: "main.chi", Prog: mainProg},
					{Name: "other", Path: "other.chi", Prog: otherProg},
				}
			}
			cp, err := Check(mainProg)
			if tc.wantCode != "" {
				if err == nil {
					t.Fatalf("Check succeeded, want error with %s", tc.wantCode)
				}
				msg := err.Error()
				if strings.Contains(msg, "internal") {
					t.Fatalf("Check returned internal error %q, want ordinary %s error", msg, tc.wantCode)
				}
				if !strings.Contains(msg, tc.wantCode) {
					t.Fatalf("Check error = %q, want %s", msg, tc.wantCode)
				}
				return
			}
			if err != nil {
				t.Fatalf("Check: %v", err)
			}
			var out bytes.Buffer
			stop := Run(cp, RunOptions{
				WriteLine: func(b []byte) error {
					out.Write(b)
					return nil
				},
			})
			if stop != nil {
				t.Fatalf("Run stopped: %+v", stop)
			}
			if got := out.String(); got != tc.wantOut {
				t.Fatalf("output = %q, want %q", got, tc.wantOut)
			}
		})
	}
}

// TestRefusedProgramsDoNotCrash runs the check on every program of the
// conformance tests that the compiler refuses (expect: compile-error). The
// interpreter may accept one (D23), but not crash.
func TestRefusedProgramsDoNotCrash(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("../tests/v*/*/*.chi")
	if err != nil {
		t.Fatal(err)
	}
	mains, err := filepath.Glob("../tests/v*/*/*/main.chi")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, mains...)
	check := func(file string) {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("%s: %v", file, r)
			}
		}()
		// An ordinary refusal is an error, a crash a panic.
		if prog, err := LoadProgram(file); err == nil {
			_, _ = Check(prog)
		}
	}
	n := 0
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(src, []byte("// expect: compile-error")) {
			continue
		}
		n++
		check(file)
	}
	if n < 1000 {
		t.Fatalf("only %d compile-error programs found", n)
	}
}

// TestArrayLenSizeAndConversions checks array length rules (5.3, E4010), type
// size limits (5.6, E4012), and conversion rules (6.14, 5.15, 28.1, E4014),
// including the four programs of issue 1061 and accepted programs next to them.
func TestArrayLenSizeAndConversions(t *testing.T) {
	t.Parallel()

	const otherSrc = `let limit: i64 = 3
type Meters = distinct f32
`

	type testCase struct {
		name     string
		src      string
		wantCode string // non-empty => Check must fail with this code
		wantOut  string // checked when wantCode == ""
	}

	cases := []testCase{
		// Issue 1061 direct cases.
		{
			name:     "issue1061/float_array_len",
			src:      "fn main() {\n    let x: [1.5]i32 = zeroed()\n}\n",
			wantCode: "E4010",
		},
		{
			name:     "issue1061/conv_bool_to_i64",
			src:      "fn main() {\n    let x = i64(true)\n}\n",
			wantCode: "E4014",
		},
		{
			name:     "issue1061/conv_array_to_i64",
			src:      "fn main() {\n    let g: [2]i32 = [1, 2]\n    let x = i64(g)\n}\n",
			wantCode: "E4014",
		},
		{
			name:     "issue1061/huge_array_len",
			src:      "fn main() {\n    let x: [9000000000000]i32 = zeroed()\n}\n",
			wantCode: "E4010",
		},

		// Wrong array lengths (5.3, E4010).
		{
			name:     "len/float_const",
			src:      "let n: f32 = 2.0\n\nfn main() {\n    let x: [n]i32 = zeroed()\n}\n",
			wantCode: "E4010",
		},
		{
			name:     "len/bool_lit",
			src:      "fn main() {\n    let x: [true]i32 = zeroed()\n}\n",
			wantCode: "E4010",
		},
		{
			name:     "len/string_lit",
			src:      "fn main() {\n    let x: [\"4\"]i32 = zeroed()\n}\n",
			wantCode: "E4010",
		},
		{
			name:     "len/struct_const",
			src:      "struct S {\n    a: i32\n}\n\nlet s: S = S{a: 1}\n\nfn main() {\n    let x: [s]i32 = zeroed()\n}\n",
			wantCode: "E4010",
		},
		{
			name:     "len/distinct_int",
			src:      "type Count = distinct u8\n\nlet n: Count = 3\n\nfn main() {\n    let x: [n]i32 = zeroed()\n}\n",
			wantCode: "E4010",
		},
		{
			name:     "len/negative_i8",
			src:      "let n: i8 = -1\n\nfn main() {\n    let x: [n]i32 = zeroed()\n}\n",
			wantCode: "E4010",
		},
		{
			name:     "len/u64_over_max",
			src:      "let n: u64 = 2147483648\n\nfn main() {\n    let x: [n]u8 = zeroed()\n}\n",
			wantCode: "E4010",
		},
		{
			name:     "len/u64_high_bit",
			src:      "let n: u64 = 18446744073709551615\n\nfn main() {\n    let x: [n]u8 = zeroed()\n}\n",
			wantCode: "E4010",
		},

		// Type size limits (5.6, E4012) without overflow.
		{
			name:     "size/array_over_16mib",
			src:      "fn main() {\n    var x: [16777217]u8\n}\n",
			wantCode: "E4012",
		},
		{
			name:     "size/nested_array_over_limit",
			src:      "fn main() {\n    var x: [256][16777216]u8\n}\n",
			wantCode: "E4012",
		},
		{
			name:     "size/longest_array_over_limit",
			src:      "fn main() {\n    var x: [2147483647]i64\n}\n",
			wantCode: "E4012",
		},
		{
			name:     "size/struct_over_16mib",
			src:      "struct Big {\n    a: [8388609]u8\n    b: [8388608]u8\n}\n\nfn main() {}\n",
			wantCode: "E4012",
		},
		{
			name:     "size/struct_padding_over_16mib",
			src:      "struct Big {\n    a: i64\n    b: [16777209]u8\n}\n\nfn main() {}\n",
			wantCode: "E4012",
		},
		{
			name:     "size/pool_struct_over_16mib",
			src:      "struct BigWorld {\n    pad: [16777177]u8\n    p: Pool[i64]\n}\n\nfn main() {}\n",
			wantCode: "E4012",
		},
		{
			name:     "size/union_over_16mib",
			src:      "union Big {\n    A([16777213]u8)\n}\n\nfn main() {}\n",
			wantCode: "E4012",
		},
		{
			name:     "size/option_over_16mib",
			src:      "fn main() {\n    var o: Option[[16777213]u8]\n}\n",
			wantCode: "E4012",
		},
		{
			name:     "size/result_over_16mib",
			src:      "fn main() {\n    var r: Result[i32, [16777213]u8]\n}\n",
			wantCode: "E4012",
		},
		{
			// 27 bytes for each element are 10 less than the limit, the padding 18.
			name:     "size/soa_padding_over_16mib",
			src:      "struct Tile {\n    a: u8\n    b: f64\n    c: u8\n    d: f64\n    e: u8\n    f: f64\n}\n\nfn main() {\n    var t: soa [621378]Tile\n}\n",
			wantCode: "E4012",
		},
		{
			name:     "size/soa_over_16mib",
			src:      "struct Tile {\n    kind: u8\n    height: f32\n    links: [2]u16\n}\n\nfn main() {\n    var t: soa [1864136]Tile\n}\n",
			wantCode: "E4012",
		},
		{
			name:     "size/lanes_array_over_16mib",
			src:      "fn main() {\n    var x: [1048577]f32x4\n}\n",
			wantCode: "E4012",
		},

		{
			name:     "size/globals_over_64mib",
			src:      "let a: [16777216]u8 = zeroed()\nlet b: [16777216]u8 = zeroed()\nlet c: [16777216]u8 = zeroed()\nlet d: [16777216]u8 = zeroed()\nlet e: u8 = 0\n\nfn main() {}\n",
			wantCode: "E9001",
		},
		{
			name:    "size/globals_of_64mib",
			src:     "let a: [16777216]u8 = zeroed()\nlet b: [16777216]u8 = zeroed()\nlet c: [16777216]u8 = zeroed()\nlet d: [16777216]u8 = zeroed()\n\nfn main() {\n    print(d.len)\n}\n",
			wantOut: "16777216\n",
		},

		// Operands, places and loops.
		{
			name:     "refused/vector_times_distinct",
			src:      "type M = distinct f32\n\nfn main() {\n    let v = Vec2{x: 1.0, y: 2.0} * M(2.0)\n}\n",
			wantCode: "E4001",
		},
		{
			name:     "refused/break_outside_loop",
			src:      "fn main() {\n    break\n}\n",
			wantCode: "E5005",
		},
		{
			name:     "refused/copy_of_no_place",
			src:      "fn main() {\n    let a = copy(1)\n}\n",
			wantCode: "E6002",
		},
		{
			name:     "refused/global_of_other_type",
			src:      "let a: i32 = true\n\nfn main() {}\n",
			wantCode: "E4001",
		},

		// Wrong conversions (6.14, 5.15, 28.1).
		{
			name:     "conv/bool_from_int",
			src:      "fn main() {\n    let x = bool(1)\n}\n",
			wantCode: "E4014",
		},
		{
			name:     "conv/bool_from_bool",
			src:      "fn main() {\n    let x = bool(true)\n}\n",
			wantCode: "E4014",
		},
		{
			name:     "conv/struct_to_i64",
			src:      "struct S {\n    a: i64\n}\n\nfn main() {\n    let s = S{a: 1}\n    let x = i64(s)\n}\n",
			wantCode: "E4014",
		},
		{
			name:     "conv/string_to_i64",
			src:      "fn main() {\n    let x = i64(\"1\")\n}\n",
			wantCode: "E4014",
		},
		{
			name:     "conv/union_to_i64",
			src:      "union U {\n    A(i64)\n}\n\nfn main() {\n    let u = U.A(1)\n    let x = i64(u)\n}\n",
			wantCode: "E4014",
		},
		{
			name:     "conv/slice_to_i64",
			src:      "fn f(s: ref []i32) {\n    let x = i64(s)\n}\n\nfn main() {}\n",
			wantCode: "E4014",
		},
		{
			name:     "conv/void_call_to_i64",
			src:      "fn nop() {}\n\nfn main() {\n    let x = i64(nop())\n}\n",
			wantCode: "E4017", // 7.4, 13.3
		},
		{
			name:     "conv/lanes_to_f32",
			src:      "fn main() {\n    let v: f32x4 = zeroed()\n    let x = f32(v)\n}\n",
			wantCode: "E4014",
		},
		{
			name:     "conv/mask_to_bool",
			src:      "fn main() {\n    let m: boolx4 = zeroed()\n    let x = bool(m)\n}\n",
			wantCode: "E4014",
		},
		{
			name:     "conv/same_type_literal",
			src:      "fn main() {\n    let x = i64(1)\n}\n",
			wantCode: "E4014",
		},
		{
			name:     "conv/distinct_to_other_prim",
			src:      "type Meters = distinct f32\n\nfn main() {\n    let m: Meters = 1.0\n    let x = f64(m)\n}\n",
			wantCode: "E4014",
		},
		{
			name:     "conv/bool_to_numeric_distinct",
			src:      "type Meters = distinct f32\n\nfn main() {\n    let m = Meters(true)\n}\n",
			wantCode: "E4001",
		},
		{
			name:     "conv/other_distinct_to_distinct",
			src:      "type Meters = distinct f32\ntype Pixels = distinct f32\n\nfn main() {\n    let p: Pixels = 1.0\n    let m = Meters(p)\n}\n",
			wantCode: "E4001",
		},
		{
			name:     "conv/void_call_to_distinct",
			src:      "type Meters = distinct f32\n\nfn nop() {}\n\nfn main() {\n    let m = Meters(nop())\n}\n",
			wantCode: "E4017", // 7.4, 13.3
		},

		// Accepted lengths, exact 16 MiB types, and conversions.
		{
			name: "accepted/lengths_and_conversions",
			src: `import other

type Meters = distinct f32
type Flag = distinct bool

let c_i8: i8 = 1
let c_i16: i16 = 2
let c_i32: i32 = 3
let c_i64: i64 = 4
let c_u8: u8 = 1
let c_u16: u16 = 2
let c_u32: u32 = 3
let c_u64: u64 = 4

struct Buf[T] {
    data: [c_u8 + 1]T
}

fn make_buf[T](x: T) -> [other.limit]T {
    return filled(copy(x))
}

struct Tile {
    kind: u8
    height: f32
    links: [2]u16
}

struct ExactWorld {
    pad: [16777176]u8
    p: Pool[i64]
}

fn check_exact_sizes(
    a: ref [16777216]u8,
    b: ref Option[[16777212]u8],
    c: ref soa [1864135]Tile,
    d: ref [1048576]f32x4,
    w: ref ExactWorld,
) -> i64 {
    return a.len + c.len + d.len
}

fn main() {
    let a0: [0]i32 = zeroed()
    let a1: [c_i8]i32 = zeroed()
    let a2: [c_i16]i32 = zeroed()
    let a3: [c_i32]i32 = zeroed()
    let a4: [c_i64]i32 = zeroed()
    let a5: [c_u8]i32 = zeroed()
    let a6: [c_u16]i32 = zeroed()
    let a7: [c_u32]i32 = zeroed()
    let a8: [c_u64]i32 = zeroed()
    let b: Buf[i32] = zeroed()
    let g = make_buf(i32(7))
    let lanes: [2]f32x4 = [filled(1.5), filled(2.5)]
    let masks: [2]boolx8 = zeroed()
    let m = Meters(3.5)
    let om = other.Meters(4.5)
    let fl = Flag(true)
    print(a0.len + a1.len + a2.len + a3.len + a4.len + a5.len + a6.len + a7.len + a8.len)
    print(b.data.len + g.len + lanes.len + masks.len)
    print(f64(lanes[0][0]) + f64(f32(m)) + f64(f32(om)))
    print(bool(fl))
    print(i32(2.5) + i32(c_u8) + i32(i64(c_i8)))
}
`,
			wantOut: "20\n9\n9.5\ntrue\n4\n",
		},
	}

	parseProg := func(t *testing.T, src string) *Program {
		t.Helper()
		toks, err := Lex([]byte(src))
		if err != nil {
			t.Fatalf("Lex: %v", err)
		}
		prog, err := Parse(toks)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		return prog
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mainProg := parseProg(t, tc.src)
			if len(mainProg.Imports) > 0 {
				otherProg := parseProg(t, otherSrc)
				mainProg.Modules = []*Module{
					{Name: "", Path: "main.chi", Prog: mainProg},
					{Name: "other", Path: "other.chi", Prog: otherProg},
				}
			}
			cp, err := Check(mainProg)
			if tc.wantCode != "" {
				if err == nil {
					t.Fatalf("Check succeeded, want error with %s", tc.wantCode)
				}
				if !strings.Contains(err.Error(), tc.wantCode) {
					t.Fatalf("Check error = %q, want %s", err.Error(), tc.wantCode)
				}
				return
			}
			if err != nil {
				t.Fatalf("Check: %v", err)
			}
			var out bytes.Buffer
			stop := Run(cp, RunOptions{
				WriteLine: func(b []byte) error {
					out.Write(b)
					return nil
				},
			})
			if stop != nil {
				t.Fatalf("Run stopped: %+v", stop)
			}
			if got := out.String(); got != tc.wantOut {
				t.Fatalf("output = %q, want %q", got, tc.wantOut)
			}
		})
	}
}

func TestTypeEqualSharedDAG(t *testing.T) {
	const depth = 20
	build := func(leaf *Type) *Type {
		cur := leaf
		for range depth {
			cur = NewResultType(cur, cur)
		}
		return cur
	}

	a := build(TypeI64)
	b := build(TypeI64)
	eq, steps := a.equalCount(b)
	if !eq {
		t.Fatal("expected equal shared Result DAGs")
	}
	const maxSteps = depth*4 + 4
	if steps > maxSteps {
		t.Fatalf("Equal took %d steps for depth %d, want <= %d", steps, depth, maxSteps)
	}
	allocs := testing.AllocsPerRun(5, func() {
		if !a.Equal(b) {
			t.Fatal("expected equal shared Result DAGs")
		}
	})
	const maxAllocs = 50 // right ~5, nested Equal call ~6,208 at depth 20
	if allocs > maxAllocs {
		t.Fatalf("Equal did %.0f allocs/run for depth %d, want <= %d", allocs, depth, maxAllocs)
	}

	c := build(TypeI32)
	if a.Equal(c) {
		t.Fatal("expected unequal shared Result DAGs")
	}

	// Cache key must hold both sides: S == S1 must not cache S == S2.
	s := NewResultType(TypeI64, TypeI64)
	s1 := NewResultType(TypeI64, TypeI64)
	s2 := NewResultType(TypeI64, TypeU64)
	r1 := NewResultType(s, s)
	r2 := NewResultType(s1, s2)
	if r1.Equal(r2) || r2.Equal(r1) {
		t.Fatal("expected Result[S, S] != Result[S1, S2] in both directions")
	}

	// Shared equal left sub-DAGs, differing only at one deep leaf on the right.
	leftA, leftB := build(TypeI64), build(TypeI64)
	deepA, deepB := TypeI64, TypeI32
	for range depth {
		deepA = NewResultType(leftA, deepA)
		deepB = NewResultType(leftB, deepB)
	}
	eq, steps = deepA.equalCount(deepB)
	if eq {
		t.Fatal("expected unequal DAGs differing only deep inside")
	}
	if steps > maxSteps*2 {
		t.Fatalf("deep-diff Equal took %d steps for depth %d, want <= %d", steps, depth, maxSteps*2)
	}
}
