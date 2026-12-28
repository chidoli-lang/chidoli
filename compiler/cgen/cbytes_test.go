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
        defer append_bytes(mut out, u8(1))
    }
}

fn empty() {}

fn main() {
    arena a(512) {
        var out: List[u8] = alloc_list(mut a, 512)
        var at: i64 = 0
` + strings.Repeat("        append_bytes(mut out, u8(1))\n", 400) + `        let first: Option[u8] = read_bytes(out, mut at)
        let second: Option[u8] = read_bytes(out, mut at)
    }
    append_later()
}
`
	code := translateConstantData(t, source)
	for _, fn := range []struct {
		name    string
		cursors int
	}{{"main", 1}, {"append_later", 1}, {"empty", 0}} {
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
		{"[4]f32", 16, false},
		{"[4]bool", 4, false},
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
    arena a(64) {
        var out: List[u8] = alloc_list(mut a, 64)
        var at: i64 = 0
        let value: %s = zeroed()
        append_bytes(mut out, value)
        let read: Option[%s] = read_bytes(out, mut at)
    }
}
`, tc.typ, tc.typ))
			helper := generatedSymbol(t, code, "chd_bytes_0")
			if copies := strings.Count(helper, "__builtin_memcpy("); tc.blockCopy && copies != 2 || !tc.blockCopy && copies != 0 {
				t.Errorf("block copy = %d memcpy calls, want enabled = %t:\n%s", copies, tc.blockCopy, helper)
			}
			body := generatedFunction(t, code, "main")
			if calls := strings.Count(body, "chd_bytes_0("); tc.size < 0 && calls != 3 || tc.size >= 0 && calls != 2 {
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

// 33.1–33.3. Exercise the array copy path at every integer type's limits.
func TestByteIntegerArrayRoundTrip(t *testing.T) {
	var source strings.Builder
	source.WriteString("fn main() {\n    arena a(16) {\n        var out: List[u8] = alloc_list(mut a, 16)\n")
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
        }
`, tc.typ)
	}
	source.WriteString("    }\n}\n")
	compileBracketLimitedC(t, translateConstantData(t, source.String()), true)
}

// 11.8. Both sets of generated helpers share the fixed frame limit.
func TestHelperFrameRegistration(t *testing.T) {
	const source = `fn main() {
    arena a(64) {
        let rows: soa []Vec3 = alloc_zeroed(mut a, 1)
        var out: List[u8] = alloc_list(mut a, 4)
        append_bytes(mut out, rows[0].x)
    }
}
`
	var out strings.Builder
	frames, diagnostic, err := (Recording{}).Translate(parse(t, source), "frames.chi", false, nil, &out)
	if diagnostic != nil || err != nil {
		t.Fatalf("translate: %v, %v", diagnostic, err)
	}
	for _, sym := range []string{"chd_cols_0_offset", "chd_bytes_0"} {
		generatedSymbol(t, out.String(), sym)
		if !frames.HelperFrames[sym] || frames.Runtime[sym] {
			t.Errorf("%s must be registered as a fixed-limit helper", sym)
		}
	}
}
