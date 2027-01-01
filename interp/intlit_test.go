package interp

import (
	"strings"
	"testing"
)

// TestIntLitValues checks the values of the literals of 2.7, and that text
// that is no such literal, or is out of range, stops the interpreter.
func TestIntLitValues(t *testing.T) {
	zeros := strings.Repeat("0", 70000)
	for _, tc := range []struct {
		text string
		neg  bool
		want uint64
	}{
		{"0", false, 0},
		{"0", true, 0},
		{"1_000_000", false, 1000000},
		{"18446744073709551615", false, 1<<64 - 1},
		{"18_446_744_073_709_551_615", false, 1<<64 - 1},
		{"9223372036854775808", true, 1 << 63},
		{"42", true, 1<<64 - 42},
		{"0x1F", false, 31},
		{"0xabcdef", false, 0xabcdef},
		{"0xABCDEF", false, 0xabcdef},
		{"0xffff_ffff_ffff_ffff", false, 1<<64 - 1},
		{"0b1010", false, 10},
		{"0b" + strings.Repeat("1", 64), false, 1<<64 - 1},
		{"0x" + zeros + "_1a", false, 26},
	} {
		if got := evalIntLit(&IntLitExpr{Text: tc.text, Neg: tc.neg}); got.u != tc.want {
			t.Errorf("%.40s neg=%v: got %d, want %d", tc.text, tc.neg, got.u, tc.want)
		}
	}
	for _, text := range []string{
		"", "0x", "0b", "_",
		"18446744073709551616", "18446744073709551620", "184467440737095516150",
		"0x10000000000000000", "0b1" + strings.Repeat("0", 64),
		"0b2", "1a", "0xg", "1 2",
	} {
		func() {
			defer func() {
				if _, ok := recover().(interpErr); !ok {
					t.Errorf("%.40q is taken", text)
				}
			}()
			evalIntLit(&IntLitExpr{Text: text})
		}()
	}
}

// TestIntLitNoCopy keeps a long literal from costing memory again for every
// instance of a generic function (#1410).
func TestIntLitNoCopy(t *testing.T) {
	e := &IntLitExpr{Text: "0x" + strings.Repeat("0", 70000) + "_1"}
	if n := testing.AllocsPerRun(10, func() { evalIntLit(e) }); n != 0 {
		t.Errorf("%v allocations for one literal, want none", n)
	}
}
