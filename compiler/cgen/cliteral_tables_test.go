package cgen

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/check"
)

// Keep the boundary independent of the implementation's cutoff.
const tableTestLength = 64

func tableTestItems(first, last string) string {
	return "[" + strings.Repeat(first+", ", tableTestLength-1) + last + "]"
}

func checkLocalLiteralTables(t *testing.T, code string, want int) {
	t.Helper()
	decls := regexp.MustCompile(`(?m)^static const chd_arr_\d+ (chd_literal_table_\d+) = \{\{`).FindAllStringSubmatch(code, -1)
	if len(decls) != want {
		t.Fatalf("got %d local table declarations, want %d", len(decls), want)
	}
	for _, decl := range decls {
		if !strings.Contains(code, " = "+decl[1]+";") {
			t.Errorf("missing automatic copy of %s", decl[1])
		}
	}
}

func TestWrittenLiteralTableBoundary(t *testing.T) {
	for _, n := range []int{tableTestLength - 1, tableTestLength} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			literal := "[" + strings.Repeat("1, ", n-1) + "2]"
			source := fmt.Sprintf("fn main() {\n    let a: [%d]i64 = %s\n    print(a[0])\n}\n", n, literal)
			code := translateConstantData(t, source)
			if n == tableTestLength {
				checkLocalLiteralTables(t, code, 1)
				if strings.Contains(code, ".e[63] =") {
					t.Error("table still uses element stores")
				}
			} else {
				checkLocalLiteralTables(t, code, 0)
				if !strings.Contains(code, "chdt_1.e[62] = chdt_1s;") {
					t.Error("last short-literal store changed")
				}
			}
		})
	}
}

func TestWrittenLiteralTableScalars(t *testing.T) {
	const decls = `let nan32: f32 = 0.0 / 0.0
let nan64: f64 = 0.0 / 0.0
let inf32: f32 = 1.0 / 0.0
let inf64: f64 = -1.0 / 0.0
type Count = distinct u64
let count: Count = Count(18446744073709551615)

extern "literal_f32_bits" fn f32_bits(x: f32) -> u32
extern "literal_f64_bits" fn f64_bits(x: f64) -> u64

struct Row {
    flag: bool
    a: i8
    b: i16
    c: i32
    d: i64
    e: u8
    f: u16
    g: u32
    h: u64
    x: f32
    y: f64
    n: Count
}

`
	const low = "Row{flag: false, a: -128, b: -32768, c: -2147483648, d: -9223372036854775808, e: 0, f: 0, g: 0, h: 0, x: -0.0, y: -0.0, n: count}"
	const high = "Row{flag: true, a: 127, b: 32767, c: 2147483647, d: 9223372036854775807, e: 255, f: 65535, g: 4294967295, h: 18446744073709551615, x: 3.4028234663852886e38, y: 1.7976931348623157e308, n: count}"
	const negative = "Row{flag: false, a: 0, b: 0, c: 0, d: 0, e: 0, f: 0, g: 0, h: 0, x: -3.4028234663852886e38, y: -1.7976931348623157e308, n: count}"
	const subnormal = "Row{flag: false, a: 0, b: 0, c: 0, d: 0, e: 0, f: 0, g: 0, h: 0, x: 1.401298464324817e-45, y: 4.9406564584124654e-324, n: count}"
	const special = "Row{flag: false, a: 0, b: 0, c: 0, d: 0, e: 0, f: 0, g: 0, h: 0, x: nan32, y: nan64, n: count}"
	const infinite = "Row{flag: false, a: 0, b: 0, c: 0, d: 0, e: 0, f: 0, g: 0, h: 0, x: inf32, y: inf64, n: count}"
	tail := []string{high, negative, subnormal, special, infinite}
	literal := "[" + strings.Repeat(low+", ", tableTestLength-len(tail)) + strings.Join(tail, ", ") + "]"
	source := decls + "let global: [64]Row = " + literal + "\n\n" + `fn verify(rows: ref []Row) {
    let lo = rows[0]
    let hi = rows[59]
    assert(not lo.flag and hi.flag)
    assert(lo.a == -128 and hi.a == 127)
    assert(lo.b == -32768 and hi.b == 32767)
    assert(lo.c == -2147483648 and hi.c == 2147483647)
    assert(lo.d == -9223372036854775808 and hi.d == 9223372036854775807)
    assert(lo.e == 0 and hi.e == 255)
    assert(lo.f == 0 and hi.f == 65535)
    assert(lo.g == 0 and hi.g == 4294967295)
    assert(lo.h == 0 and hi.h == 18446744073709551615)
    assert(f32_bits(lo.x) == 0x80000000 and f64_bits(lo.y) == 0x8000000000000000)
    assert(f32_bits(hi.x) == 0x7f7fffff and f64_bits(hi.y) == 0x7fefffffffffffff)
    assert(f32_bits(rows[60].x) == 0xff7fffff and f64_bits(rows[60].y) == 0xffefffffffffffff)
    assert(f32_bits(rows[61].x) == 1 and f64_bits(rows[61].y) == 1)
    assert(f32_bits(rows[62].x) == f32_bits(nan32))
    assert(f64_bits(rows[62].y) == f64_bits(nan64))
    assert(f32_bits(rows[63].x) == 0x7f800000 and f64_bits(rows[63].y) == 0xfff0000000000000)
    assert(u64(lo.n) == 18446744073709551615)
}

fn main() {
    verify(global)
    verify(` + literal + `)
}
`
	code := translateConstantData(t, source)
	checkLocalLiteralTables(t, code, 1)
	checkConstantStorage(t, code, "global", true, false)
	const bitReaders = `
uint32_t literal_f32_bits(float value) {
    uint32_t bits;
    memcpy(&bits, &value, sizeof bits);
    return bits;
}
uint64_t literal_f64_bits(double value) {
    uint64_t bits;
    memcpy(&bits, &value, sizeof bits);
    return bits;
}
`
	compileBracketLimitedC(t, code+bitReaders, true)
}

func TestWrittenLiteralTableStructField(t *testing.T) {
	first := tableTestItems("7", "11")
	second := tableTestItems("13", "17")
	zero := tableTestItems("0", "0")
	source := `struct Box {
    tag: u8
    rows: [2][64]i64
}

let global = Box{tag: 3, rows: [` + zero + ", " + second + `]}
let zeros: [64]i64 = ` + zero + `

fn main() {
    assert(global.tag == 3 and global.rows[0][63] == 0 and global.rows[1][63] == 17)
    assert(zeros[63] == 0)
    let box = Box{tag: 5, rows: [` + first + ", " + second + `]}
    assert(box.tag == 5)
    assert(box.rows[0][0] == 7 and box.rows[0][63] == 11)
    assert(box.rows[1][0] == 13 and box.rows[1][63] == 17)
}
`
	code := translateConstantData(t, source)
	checkLocalLiteralTables(t, code, 2)
	checkConstantStorage(t, code, "global", true, false)
	checkConstantStorage(t, code, "zeros", false, false)
	compileBracketLimitedC(t, code, true)
}

func TestWrittenLiteralTableFresh(t *testing.T) {
	source := `fn previous() {}

fn main() {
    for i in 0..2 {
        var a: [64]i64 = ` + tableTestItems("7", "11") + `
        assert(a[0] == 7 and a[63] == 11)
        a[0] = i
        assert(a[0] == i)
    }
}
`
	code := translateConstantData(t, source)
	checkLocalLiteralTables(t, code, 1)
	_, afterTable, _ := strings.Cut(code, "chd_literal_table_0 = ")
	if !strings.Contains(afterTable, "\n#line 3 \"constants.chi\"\n") {
		t.Error("table declaration shifted the line mapping of main")
	}
	compileBracketLimitedC(t, code, true)
}

func TestWrittenLiteralTableNestedAsOne(t *testing.T) {
	source := "fn main() {\n    let a: [64][2]i64 = " + tableTestItems("[1, 2]", "[3, 4]") +
		"\n    assert(a[0][1] == 2 and a[63][0] == 3 and a[63][1] == 4)\n}\n"
	code := translateConstantData(t, source)
	checkLocalLiteralTables(t, code, 1)
	compileBracketLimitedC(t, code, true)
}

func TestWrittenLiteralTableBudget(t *testing.T) {
	source := "let a = " + tableTestItems("7", "11") + "\n\nfn main() {}\n"
	tree := parse(t, source)
	program, diag := check.AnalyzeForTranslation(tree)
	if diag != nil {
		t.Fatal(diag)
	}
	binding := tree.Decls[0].(*ast.Binding)
	typ, value := program.Global(binding)
	g := generator{literalBytes: literalBytesPerToken * tree.TokenCount}
	data := g.literalInitializer(typ, binding.Value, value, 0)
	if data == "" {
		t.Fatal("written literal did not fit its source budget")
	}
	cost := int(typ.Size()) + len(data)
	g.literalBytes = cost
	if got := g.literalInitializer(typ, binding.Value, value, 0); got != data || g.literalBytes != 0 {
		t.Fatal("table must spend exactly the object and initializer bytes")
	}
	g.literalBytes = cost - 1
	if got := g.literalInitializer(typ, binding.Value, value, 0); got != "" || g.literalBytes != cost-1 {
		t.Fatal("an over-budget table must fall back without spending the budget")
	}
}

func TestWrittenLiteralTableWideScalars(t *testing.T) {
	const n = 4096
	for _, tc := range []struct {
		typ, first, last string
	}{
		{"f64", "0.1", "0.2"},
		{"u64", "12000000000000000000", "18446744073709551615"},
	} {
		decl := fmt.Sprintf("let a: [%d]%s = [%s%s]\n", n, tc.typ, strings.Repeat(tc.first+", ", n-1), tc.last)
		body := fmt.Sprintf("    assert(a[0] == %s and a[%d] == %s)\n}\n", tc.first, n-1, tc.last)
		t.Run(tc.typ+"/global", func(t *testing.T) {
			code := translateConstantData(t, decl+"\nfn main() {\n"+body)
			checkConstantStorage(t, code, "a", true, false)
			compileBracketLimitedC(t, code, true)
		})
		t.Run(tc.typ+"/local", func(t *testing.T) {
			code := translateConstantData(t, "fn main() {\n    "+decl+body)
			checkLocalLiteralTables(t, code, 1)
			compileBracketLimitedC(t, code, true)
		})
	}
}

func TestWrittenLiteralTableKeepsSmallGlobalStatic(t *testing.T) {
	source := "let a = [" + strings.Repeat("12345678901234, ", 4095) + "12345678901235]\n" +
		"let b: [16]i64 = filled(7000)\n\nfn main() {}\n"
	code := translateConstantData(t, source)
	checkConstantStorage(t, code, "a", true, false)
	checkConstantStorage(t, code, "b", true, false)
}

func TestWrittenLiteralTableNestedLineLimit(t *testing.T) {
	const depth = 128
	nested := func(value string) string {
		return strings.Repeat("[", depth) + value + strings.Repeat("]", depth)
	}
	source := "let a: [64]" + strings.Repeat("[1]", depth) + "i64 = " +
		tableTestItems(nested("1"), nested("2")) + "\n\nfn main() {}\n"
	code := translateConstantData(t, source)
	checkConstantStorage(t, code, "a", true, false)
	for line := range strings.SplitSeq(code, "\n") {
		if len(line) > cLineLimit {
			t.Fatalf("C line has %d bytes, want at most %d", len(line), cLineLimit)
		}
	}
	compileBracketLimitedC(t, code, false)
}

func TestWrittenLiteralTableStreamedBody(t *testing.T) {
	const n = 30000
	source := "fn main() {\n    let a = " + tableTestItems("7", "11") + "\n    let x = a[0]\n" +
		fmt.Sprintf("    let b: [%d]i64 = [", n) + strings.Repeat("x, ", n-1) + "x]\n    print(b[0])\n}\n"
	code := translateConstantData(t, source)
	if len(code) < 1<<20 {
		t.Fatal("fixture did not exceed the function buffer")
	}
	checkLocalLiteralTables(t, code, 1)
}

func TestWrittenLiteralTableRuntimeElements(t *testing.T) {
	const decls = `fn mark(value: i64) -> i64 {
    print(value)
    return value
}

fn main() {
    let x = 9223372036854775807
    let a: [64]i64 = [
        mark(1),
`
	source := decls + strings.Repeat("        7,\n", tableTestLength-3) + `        x + 1,
        mark(2),
    ]
    print(a[0])
}
`
	code := translateConstantData(t, source)
	checkLocalLiteralTables(t, code, 0)
	before, rest, ok := strings.Cut(code, "CHD_ADD(chdu_x, ")
	if !ok || !strings.Contains(before, "= chdu_mark(") || !strings.Contains(rest, "= chdu_mark(") {
		t.Fatal("expected the overflow check between the two calls")
	}
	line := strings.Count(source[:strings.Index(source, "        x + 1")], "\n") + 1
	if !strings.Contains(rest, fmt.Sprintf(", %d, 11);", line)) {
		t.Errorf("overflow check lost its position, want line %d, column 11", line)
	}
	source = strings.Replace(source, "9223372036854775807", "8", 1)
	code = translateConstantData(t, source)
	if got := compileBracketLimitedC(t, code, true); got != "1\n2\n1\n" {
		t.Errorf("call order or stored value changed: %q", got)
	}
}
