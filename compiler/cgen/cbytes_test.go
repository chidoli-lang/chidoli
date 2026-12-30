package cgen

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// 11.8 and 14.5. Byte calls share one cursor per function without a block.
func TestByteCursorPerFunction(t *testing.T) {
	source := `fn append_later() {
    arena a(16) {
        var out: List[u8] = alloc_list(mut a, 16)
        let x: Option[u8] = Some(1)
        defer append_bytes(mut out, x)
    }
}

fn fixed(out: mut List[u8]) {
    append_bytes(mut out, u8(1))
}

fn main() {
    arena a(512) {
        var out: List[u8] = alloc_list(mut a, 512)
        var at: i64 = 0
        let x: Option[u8] = Some(1)
` + strings.Repeat("        append_bytes(mut out, x)\n", 400) + `        let first: Option[Option[u8]] = read_bytes(out, mut at)
        let second: Option[Option[u8]] = read_bytes(out, mut at)
    }
    append_later()
}
`
	code := translateConstantData(t, source)
	for _, fn := range []struct {
		name    string
		cursors int
	}{{"main", 1}, {"append_later", 1}, {"fixed", 0}} {
		body := generatedFunction(t, code, fn.name)
		if got := strings.Count(body, "chd_bytes "); got != fn.cursors {
			t.Errorf("%s declares %d byte cursors, want %d", fn.name, got, fn.cursors)
		}
	}
}

// 33.1 and 33.6. Only integer array storage has the wire representation.
func TestByteArrayEncoding(t *testing.T) {
	for _, tc := range []struct {
		typ       string
		size      int
		blockCopy bool
	}{
		{"[4]u8", 4, true},
		{"[4]i64", 32, true},
		{"[4]Count", 8, true},
		{"[2][4]Count", 16, true},
		{"[17][2]u8", 34, true},
		{"[4]f32", 16, false},
		{"[17]f32", 68, false},
		{"[4]bool", 4, false},
		{"[17]bool", 17, false},
		{"[1]boolx4", 4, false},
		{"[1]boolx8", 8, false},
		{"[1]f32x4", 16, false},
		{"[1]f32x8", 32, false},
		{"[4]Row", 36, false},
		{"soa [4]Row", 36, false},
		{"[4]Tagged", -1, false},
		{"[0]u8", 0, false},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			code := translateConstantData(t, fmt.Sprintf(`type Count = distinct u16

struct Row {
    first: bool
    second: i64
}

struct Tagged {
    row: Option[Row]
}

fn main() {
    arena a(80) {
        var out: List[u8] = alloc_list(mut a, 80)
        var at: i64 = 0
        let value: %s = zeroed()
        append_bytes(mut out, value)
        let read: Option[%s] = read_bytes(out, mut at)
    }
}
`, tc.typ, tc.typ))
			body := generatedFunction(t, code, "main")
			helper := "chd_bytes_0"
			copyCall := fmt.Sprintf("__builtin_memcpy(b->output + b->pos, s, %d);", tc.size)
			if strings.Contains(body, "chd_bytes_0_write(") {
				helper += "_write"
				copyCall = fmt.Sprintf("__builtin_memcpy(o + 0, &(*s), %d);", tc.size)
			}
			writer := generatedSymbol(t, code, helper)
			if got := strings.Contains(writer, copyCall); got != tc.blockCopy {
				t.Errorf("block copy = %t, want %t:\n%s", got, tc.blockCopy, writer)
			}
			calls := strings.Count(body, "chd_bytes_0(") + strings.Count(body, "chd_bytes_0_write(") + strings.Count(body, "chd_bytes_0_read(")
			if tc.size < 0 && calls != 3 || tc.size >= 0 && calls != 2 {
				t.Errorf("got %d calls, fixed size = %d:\n%s", calls, tc.size, body)
			}
			if tc.size >= 0 {
				guard := regexp.MustCompile(fmt.Sprintf(`if \(%d > \w+->cap - \w+->len\) chd_stop\("R0504"`, tc.size))
				if !guard.MatchString(body) {
					t.Errorf("missing capacity guard with size %d:\n%s", tc.size, body)
				}
			}
		})
	}
}

// 33.1–33.3. [2]T uses the fixed form and [17][2]T the cursor block copy.
func TestByteIntegerArrayRoundTrip(t *testing.T) {
	var source strings.Builder
	source.WriteString("fn main() {\n    arena a(280) {\n        var out: List[u8] = alloc_list(mut a, 280)\n")
	for _, tc := range []struct {
		typ, min, max string
		width         int
		signed        bool
	}{
		{"i8", "-128", "127", 1, true},
		{"i16", "-32768", "32767", 2, true},
		{"i32", "-2147483648", "2147483647", 4, true},
		{"i64", "-9223372036854775808", "9223372036854775807", 8, true},
		{"u8", "0", "255", 1, false},
		{"u16", "0", "65535", 2, false},
		{"u32", "0", "4294967295", 4, false},
		{"u64", "0", "18446744073709551615", 8, false},
	} {
		fmt.Fprintf(&source, `        if true {
            clear(mut out)
            let lo: %[1]s = %[2]s
            let hi: %[1]s = %[3]s
            let pair: [2]%[1]s = [lo, hi]
            append_bytes(mut out, pair)
            assert(out.len == %[4]d)
`, tc.typ, tc.min, tc.max, 2*tc.width)
		for i := range tc.width {
			low, high := 0, 255
			if tc.signed && i == tc.width-1 {
				low, high = 128, 127
			}
			fmt.Fprintf(&source, "            assert(out[%d] == %d and out[%d] == %d)\n", i, low, tc.width+i, high)
		}
		fmt.Fprintf(&source, `            var at: i64 = 1
            let short: Option[[2]%[1]s] = read_bytes(out, mut at)
            match copy(short) {
                Some(value) {
                    assert(false)
                }
                None {
                    assert(at == 1)
                }
            }
            at = 0
            let decoded: Option[[2]%[1]s] = read_bytes(out, mut at)
            match copy(decoded) {
                Some(value) {
                    assert(value[0] == lo and value[1] == hi)
                }
                None {
                    assert(false)
                }
            }
            assert(at == out.len)
            clear(mut out)
            let pairs: [17][2]%[1]s = filled(copy(pair))
            append_bytes(mut out, pairs)
            assert(out.len == %[2]d)
            at = 1
            let truncated: Option[[17][2]%[1]s] = read_bytes(out, mut at)
            match copy(truncated) {
                Some(value) {
                    assert(false)
                }
                None {
                    assert(at == 1)
                }
            }
            at = 0
            let back: Option[[17][2]%[1]s] = read_bytes(out, mut at)
            match copy(back) {
                Some(value) {
                    assert(value[16][0] == lo and value[16][1] == hi)
                }
                None {
                    assert(false)
                }
            }
            assert(at == out.len)
        }
`, tc.typ, 34*tc.width)
	}
	source.WriteString("    }\n}\n")
	compileBracketLimitedC(t, translateConstantData(t, source.String()), true)
}

// 11.8. Both sets of generated helpers share the fixed frame limit.
func TestHelperFrameRegistration(t *testing.T) {
	const source = `fn main() {
    arena a(64) {
        let rows: soa []Vec3 = alloc_zeroed(mut a, 1)
        var out: List[u8] = alloc_list(mut a, 8)
        append_bytes(mut out, rows[0].x)
        let x: Option[u8] = None
        append_bytes(mut out, x)
    }
}
`
	var out strings.Builder
	frames, diagnostic, err := (Recording{}).Translate(parse(t, source), "frames.chi", false, nil, &out)
	if diagnostic != nil || err != nil {
		t.Fatalf("translate: %v, %v", diagnostic, err)
	}
	for _, sym := range []string{"chd_cols_0_offset", "chd_bytes_0_write", "chd_bytes_0_read", "chd_bytes_1"} {
		generatedSymbol(t, out.String(), sym)
		if kind := frames.Symbols[sym].Kind; kind != FrameBytes && kind != FrameColumn {
			t.Errorf("%s must be registered as a fixed-limit helper", sym)
		}
	}
}

// Rule 33.6. Fixed form depends on parts and on the types at every depth.
func TestByteFixedForm(t *testing.T) {
	const source = `type Count = distinct u16

struct Pair {
    x: bool
    y: f32
}

struct Nested {
    rows: [7]Pair
    count: Count
    empty: [0]bool
}

struct Mixed {
    prefix: Nested
    suffix: Option[Pair]
}

union Tagged {
    No
    Yes(Pair)
}

fn main() {
    arena mem(256) {
        var dst: List[u8] = alloc_list(mut mem, 256)
        let value: %s = zeroed()
        append_bytes(mut dst, value)
        var at = 0
        let result: Option[%s] = read_bytes(dst, mut at)
    }
}
`
	for _, tc := range []struct {
		typ   string
		fixed bool
	}{
		{"[15]bool", true}, {"[16]bool", true}, {"[17]bool", false},
		{"[2]f32x8", true}, {"[3]f32x8", false},
		{"[4]boolx4", true}, {"[3]boolx8", false},
		{"Nested", true}, {"[8]Pair", true}, {"[9]Pair", false},
		{"Count", true}, {"[128]Count", true},
		{"[16][2]Count", true}, {"[17][2]Count", false},
		{"[0][17]bool", true}, {"[0]Tagged", false},
		{"soa [0]Pair", false}, {"soa [2]Pair", false}, {"[0]soa [2]Pair", false},
		{"Tagged", false}, {"Option[Pair]", false}, {"Result[Pair, bool]", false}, {"Mixed", false},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			code := translateConstantData(t, fmt.Sprintf(source, tc.typ, tc.typ))
			main := generatedFunction(t, code, "main")
			if cursor := strings.Contains(main, "chd_bytes chd_byte_cursor;"); cursor == tc.fixed {
				t.Fatalf("cursor = %t with fixed form = %t", cursor, tc.fixed)
			}
			if !tc.fixed {
				generatedSymbol(t, code, "chd_bytes_0")
				return
			}
			for _, name := range []string{"chd_bytes_0_read", "chd_bytes_0_write"} {
				helper := generatedSymbol(t, code, name)
				if strings.Contains(helper, "chd_bytes_") || strings.Contains(helper, "chd_take_bytes") || strings.Contains(helper, "chd_put_bytes") {
					t.Errorf("%s calls another bytes function:\n%s", name, helper)
				}
				if got := strings.Count(helper, "len - at"); (got == 1) != strings.HasSuffix(name, "_read") {
					t.Errorf("%s has %d room checks", name, got)
				}
			}
		})
	}
	t.Run("empty struct", func(t *testing.T) {
		var out strings.Builder
		_, diagnostic, err := (Recording{}).Translate(parse(t, "struct Empty {}\n\nfn main() {}\n"), "empty.chi", false, nil, &out)
		if diagnostic == nil || !strings.Contains(fmt.Sprint(diagnostic), "E4013 struct has no fields") || err != nil {
			t.Fatalf("empty struct: want E4013, got %v, %v", diagnostic, err)
		}
	})
}

// Rule 33.6. Fields and elements without bytes add no C of their own, nor for
// their copy.
func TestByteFixedFormEmptyParts(t *testing.T) {
	code := translateConstantData(t, `struct Row {
    none: [1000000][0]u8
    count: i32
    rest: [2][0]bool
}

fn main() {
    arena mem(64) {
        var dst: List[u8] = alloc_list(mut mem, 16)
        let row: Row = zeroed()
        append_bytes(mut dst, row)
        var at = 0
        let back: Option[Row] = read_bytes(dst, mut at)
    }
}
`)
	for _, name := range []string{"chd_bytes_0_read", "chd_bytes_0_write"} {
		helper := generatedSymbol(t, code, name)
		if got := strings.Count(helper, "chdu_"); got != 1 || !strings.Contains(helper, "chdu_count") {
			t.Errorf("%s names %d fields, want count only:\n%s", name, got, helper)
		}
	}
}

// Rule 33.6. Neither inline calls nor shared calls are needed for empty fields.
func TestByteSkipEmptyFields(t *testing.T) {
	for _, n := range []int{8, 9} {
		code := translateConstantData(t, `struct Empty {
    a: [0]u8
    b: [0]bool
}

struct Row {
    tag: Option[u8]
    none: [0]u8
    empty: Empty
`+fields(n, "[16]bool")+`}

fn main() {
    arena a(256) {
        var dst: List[u8] = alloc_list(mut a, 256)
        let row: Row = zeroed()
        append_bytes(mut dst, row)
    }
}
`)
		body := generatedSymbol(t, code, "chd_bytes_0")
		if strings.Contains(body, "chdu_none") || strings.Contains(body, "chdu_empty") {
			t.Errorf("%d parts: byte helper names an empty field", n*16)
		}
	}
}

// Rule 33.6. A fixed form is at most 16 deep, and at most 128 parts of such
// forms stand in the function of another type or in a Chidoli function; above
// that it calls shared functions.
func TestByteFixedFormLimits(t *testing.T) {
	const use = `fn main() {
    arena mem(64) {
        var dst: List[u8] = alloc_list(mut mem, 16)
        let value: %s = zeroed()
        append_bytes(mut dst, value)
        var at = 0
        let back: Option[%s] = read_bytes(dst, mut at)
    }
}
`
	for depth, fixed := range map[int]bool{16: true, 17: false} {
		// The deepest field decides, not the last one.
		for _, last := range []string{"", "    b: bool\n"} {
			var src strings.Builder
			prev := "bool"
			for i := 1; i <= depth; i++ {
				end := ""
				if i == depth {
					end = last
				}
				fmt.Fprintf(&src, "struct D%d {\n    v: %s\n%s}\n\n", i, prev, end)
				prev = fmt.Sprintf("D%d", i)
			}
			fmt.Fprintf(&src, use, prev, prev)
			if usesCursor(t, src.String()) == fixed {
				t.Errorf("%d structs, last field %q: fixed form = %t", depth, last, !fixed)
			}
		}
		array := strings.Repeat("[1]", depth) + "bool"
		if usesCursor(t, fmt.Sprintf(use, array, array)) == fixed {
			t.Errorf("%d arrays: fixed form = %t", depth, !fixed)
		}
	}
	for _, tc := range []struct {
		name, decl, typ string
		wide            bool
	}{
		{"struct of 128", "struct W {\n    o: Option[u8]\n" + fields(8, "[16]bool") + "}\n\n", "W", false},
		{"struct of 129", "struct W {\n    o: Option[u8]\n    b: bool\n" + fields(8, "[16]bool") + "}\n\n", "W", true},
		{"union of 129", "union W {\n    B(bool)\n" + cases(8, "[16]bool") + "}\n\n", "W", true},
		{"columns of 129", "struct W {\n    b: bool\n" + fields(8, "[16]bool") + "}\n\n", "soa [2]W", true},
		{"long array", "", "[300]bool", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := translateConstantData(t, tc.decl+fmt.Sprintf(use, tc.typ, tc.typ))
			// Each of the two types is written once, however many fields have it.
			want := 0
			if tc.wide {
				want = 2
			}
			if got := len(regexp.MustCompile(`noinline\)\) bool chd_bytes_\d+_part\(`).FindAllString(code, -1)); got != want {
				t.Errorf("%d functions for a part, want %d", got, want)
			}
		})
	}
}

// Each call in a Chidoli function counts, and what comes after 128 parts calls
// the shared function. The next function starts again.
func TestByteFixedFormCalls(t *testing.T) {
	const call = "    append_bytes(mut dst, v)\n"
	body := func(calls int) string {
		return "(dst: mut List[u8], v: [16]bool) {\n" + strings.Repeat(call, calls) + "}\n\n"
	}
	code := translateConstantData(t, "fn a"+body(8)+"fn b"+body(9)+"fn c"+body(8)+`fn main() {
    arena mem(512) {
        var dst: List[u8] = alloc_list(mut mem, 400)
        let v: [16]bool = zeroed()
        a(mut dst, copy(v))
        b(mut dst, copy(v))
        c(mut dst, copy(v))
        var at = 0
`+strings.Repeat("        assert(is_read(read_bytes(dst, mut at)))\n", 9)+`    }
}

fn is_read(v: Option[[16]bool]) -> bool {
    match copy(v) {
        Some(x) {
            return not x[0]
        }
        None {
            return false
        }
    }
}
`)
	for name, want := range map[string][2]int{"a": {8, 0}, "b": {8, 1}, "c": {8, 0}, "main": {8, 1}} {
		text := generatedFunction(t, code, name)
		inline := len(regexp.MustCompile(`chd_bytes_\d+_(write|read)\(`).FindAllString(text, -1))
		shared := len(regexp.MustCompile(`chd_bytes_\d+_part\(`).FindAllString(text, -1))
		if got := [2]int{inline, shared}; got != want {
			t.Errorf("%s: %v calls, want %v", name, got, want)
		}
	}
}

func usesCursor(t *testing.T, src string) bool {
	t.Helper()
	return strings.Contains(generatedFunction(t, translateConstantData(t, src), "main"), "chd_bytes chd_byte_cursor;")
}

func fields(n int, typ string) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "    x%d: %s\n", i, typ)
	}
	return b.String()
}

func cases(n int, typ string) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "    X%d(%s)\n", i, typ)
	}
	return b.String()
}

// Rules 33.1–33.4, 33.6 and 11.8. Exercise both sides of the split,
// including a short final chunk and a refusal after a successful chunk.
func TestWideByteChunks(t *testing.T) {
	source := "struct Row {\n" + fields(129, "bool") + "}\n\nstruct Mixed {\n" + fields(128, "bool") + "    last: u8\n}\n\n" +
		"struct Boundary {\n" + fields(127, "bool") + "    last: Option[u8]\n}\n\n" +
		"struct Pair {\n    row: Row\n    last: u8\n}\n\nunion Holder {\n    One(Row)\n}\n\n" +
		"union Exact {\n" + cases(128, "bool") + "}\n\nunion Value {\n" + cases(129, "bool") + `    Empty
}

fn main() {
    arena a(1024) {
        var out: List[u8] = alloc_list(mut a, 1024)
        var row: Row = zeroed()
        row.x128 = true
        append(mut out, 42)
        append_bytes(mut out, row)
        assert(out.len == 130 and out[128] == 0 and out[129] == 1)
        var at: i64 = 1
        let r: Option[Row] = read_bytes(out, mut at)
        match r {
            Some(v) {
                assert(not v.x127 and v.x128)
            }
            None {
                assert(false)
            }
        }
        assert(at == 130)
        out[129] = 2
        at = 1
        let bad: Option[Row] = read_bytes(out, mut at)
        match bad {
            Some(v) {
                assert(false)
            }
            None {}
        }
        assert(at == 1)

        // The last part takes any byte, so only the first one refuses.
        clear(mut out)
        let mixed: Mixed = zeroed()
        append_bytes(mut out, mixed)
        out[0] = 2
        at = 0
        let first: Option[Mixed] = read_bytes(out, mut at)
        match first {
            Some(v) {
                assert(false)
            }
            None {}
        }
        assert(at == 0)

        clear(mut out)
        var boundary: Boundary = zeroed()
        boundary.x126 = true
        boundary.last = Some(7)
        append_bytes(mut out, boundary)
        assert(out.len == 132 and out[126] == 1 and out[127] == 1 and out[131] == 7)
        at = 0
        let exact: Option[Boundary] = read_bytes(out, mut at)
        match exact {
            Some(v) {
                assert(v.x126)
                match v.last {
                    Some(n) {
                        assert(n == 7)
                    }
                    None {
                        assert(false)
                    }
                }
            }
            None {
                assert(false)
            }
        }
        assert(at == 132)

        // A wide struct as a field, an element and a payload.
        clear(mut out)
        append_bytes(mut out, Pair{row: row, last: 7})
        let two: [2]Row = [zeroed(), row]
        append_bytes(mut out, two)
        let some: Option[Row] = Some(row)
        append_bytes(mut out, some)
        append_bytes(mut out, Holder.One(row))
        assert(out.len == 654 and out[128] == 1 and out[129] == 7)
        assert(out[258] == 0 and out[387] == 1 and out[520] == 1 and out[653] == 1)
        at = 0
        let pair: Option[Pair] = read_bytes(out, mut at)
        match pair {
            Some(v) {
                assert(v.row.x128 and not v.row.x127 and v.last == 7)
            }
            None {
                assert(false)
            }
        }
        out[258] = 2
        let refused: Option[[2]Row] = read_bytes(out, mut at)
        assert(at == 130)
        at = 388
        let inner: Option[Option[Row]] = read_bytes(out, mut at)
        let held: Option[Holder] = read_bytes(out, mut at)
        match held {
            Some(v) {
                append_bytes(mut out, v)
            }
            None {
                assert(false)
            }
        }
        assert(at == 654 and out.len == 787 and out[786] == 1)

        clear(mut out)
        var rows: soa [2]Row = zeroed()
        rows[0].x128 = true
        rows[1].x127 = true
        append_bytes(mut out, rows)
        assert(out.len == 258 and out[128] == 1 and out[256] == 1)
        at = 0
        let loaded: Option[soa [2]Row] = read_bytes(out, mut at)
        match copy(loaded) {
            Some(v) {
                assert(v[0].x128 and v[1].x127)
            }
            None {
                assert(false)
            }
        }
        assert(at == 258)

        clear(mut out)
        append_bytes(mut out, Exact.X127(true))
        assert(out.len == 5 and out[0] == 127 and out[4] == 1)

        clear(mut out)
        append_bytes(mut out, Value.X127(true))
        append_bytes(mut out, Value.X128(false))
        append_bytes(mut out, Value.Empty)
        let expected: [14]u8 = [127, 0, 0, 0, 1, 128, 0, 0, 0, 0, 129, 0, 0, 0]
        assert(out.len == 14)
        for i in 0..14 {
            assert(out[i] == expected[i])
        }
        at = 0
        let values: Option[[3]Value] = read_bytes(out, mut at)
        match copy(values) {
            Some(v) {
                append_bytes(mut out, v)
            }
            None {
                assert(false)
            }
        }
        assert(at == 14 and out.len == 28)
        for i in 0..14 {
            assert(out[14 + i] == expected[i])
        }
        out[9] = 2
        at = 5
        let invalid: Option[Value] = read_bytes(out, mut at)
        match invalid {
            Some(v) {
                assert(false)
            }
            None {}
        }
        assert(at == 5)
        out[5] = 130
        out[9] = 0
        let unknown: Option[Value] = read_bytes(out, mut at)
        match unknown {
            Some(v) {
                assert(false)
            }
            None {}
        }
        assert(at == 5)
    }
}
`
	var out strings.Builder
	frames, diagnostic, err := (Recording{}).Translate(parse(t, source), "wide.chi", false, nil, &out)
	if diagnostic != nil || err != nil {
		t.Fatalf("translate: %v, %v", diagnostic, err)
	}
	code := out.String()
	for _, name := range []string{"Boundary", "Exact"} {
		definitions := regexp.MustCompile(`(?m)^static .*noinline\)\) bool (chd_bytes_\w+)\(chd_bytes \*b, const chdu_`+name+` \*s,`).FindAllStringSubmatch(code, -1)
		if len(definitions) != 1 || strings.Contains(definitions[0][1], "_chunk_") {
			t.Errorf("want one unsplit byte function for %s, got definitions %v", name, definitions)
		}
		if regexp.MustCompile(`(?m)^static bool \(\*const chd_bytes_\w+\[\]\)\(chd_bytes \*, const chdu_` + name + ` \*,`).MatchString(code) {
			t.Errorf("%s has a table of parts", name)
		}
	}
	chunks := regexp.MustCompile(`(?m)^static .*noinline\)\) bool (chd_bytes_\d+_(?:row_)?(?:chunk_\d+|tag))\(`).FindAllStringSubmatch(code, -1)
	if len(chunks) != 9 {
		t.Fatalf("got %d helpers, want four pairs of chunks and a tag", len(chunks))
	}
	for _, m := range chunks {
		if frames.Symbols[m[1]].Kind != FrameBytes || frames.Inline[m[1]] {
			t.Errorf("wrong frame or inline mark for %s", m[1])
		}
	}
	compileBracketLimitedC(t, code, true)
}
