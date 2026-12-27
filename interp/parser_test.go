package interp

import (
	"bytes"
	"fmt"
	"testing"
)

func TestParseBitwiseShiftAddPrecedence(t *testing.T) {
	t.Parallel()
	// Grammar (section 3): | < ^ < & < (<<, >>) < +.
	cases := []struct {
		name  string
		expr  string
		paren string
		want  string
	}{
		{"bor_bxor_band", "32 | 57 ^ 32 & 58", "32 | (57 ^ (32 & 58))", "57"},
		{"band_shl", "6 & 1 << 2", "6 & (1 << 2)", "4"},
		{"shl_band", "1 << 2 & 3", "(1 << 2) & 3", "0"},
		{"band_shr", "5 & 8 >> 1", "5 & (8 >> 1)", "4"},
		{"shl_add", "1 << 1 + 2", "1 << (1 + 2)", "8"},
		{"add_shl", "1 + 2 << 1", "(1 + 2) << 1", "6"},
		{"shr_add", "16 >> 1 + 1", "16 >> (1 + 1)", "4"},
		{"add_shr", "4 + 4 >> 1", "(4 + 4) >> 1", "4"},
		{"all_five", "1 | 2 ^ 6 & 1 << 1 + 1", "1 | (2 ^ (6 & (1 << (1 + 1))))", "7"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := fmt.Sprintf("fn main() {\n    let a: u8 = %s\n    let b: u8 = %s\n    print(a)\n    print(b)\n}\n", tc.expr, tc.paren)
			cp := mustCheck(t, src)
			var out bytes.Buffer
			stop := Run(cp, RunOptions{
				VirtualClock: true,
				WriteLine: func(line []byte) error {
					out.Write(line)
					return nil
				},
			})
			if stop != nil {
				t.Fatalf("unexpected stop: %+v", stop)
			}
			want := tc.want + "\n" + tc.want + "\n"
			if out.String() != want {
				t.Fatalf("%s: got %q, want %q", tc.expr, out.String(), want)
			}
		})
	}
}
