package cgen

import (
	"strings"
	"testing"
)

// A call of a user's function adds little C, in each form of its charge.
// Long lines made large programs slow to build.
func TestCallGeneratedSize(t *testing.T) {
	const header = `fn step(s: i64) -> Result[i64, i64] {
    return Ok(s + 1)
}

fn one(x: mut i64) {
    x = 1
}

fn chain() -> Result[i64, i64] {
    var s: i64 = 0
`
	const footer = `    return Ok(s)
}

fn main() {
    let result = chain()
`
	const parallel = `    var xs: [2]i64 = zeroed()
    parallel part in parts(2, 2) {
        one(mut xs[part.index])
    }
`
	program := func(t *testing.T, calls int, rest string) string {
		t.Helper()
		return translateConstantData(t, header+strings.Repeat("    s = step(s)?\n", calls)+footer+rest+"}\n")
	}
	const few, short, long = 1, 1000, 2000
	for _, test := range []struct {
		form, rest string
		others     int   // calls with another form, at the start of a function
		counts     []int // of calls; the growth is measured between two
	}{
		{"CHD_ENTER", "", 0, []int{few}},
		{"CHD_ENTER_PTR", "", dedicatedParameterCalls, []int{short, long}},
		{"CHD_ENTER_LOCAL", parallel, 0, []int{short, long}},
	} {
		t.Run(test.form, func(t *testing.T) {
			var sizes []int
			for _, calls := range test.counts {
				code := program(t, calls, test.rest)
				sizes = append(sizes, len(code))
				if got := strings.Count(code, test.form+"(chd_cost_step,"); got != calls-test.others {
					t.Errorf("%d calls of step have %d charges of this form, want %d", calls, got, calls-test.others)
				}
			}
			if len(sizes) < 2 {
				return
			}
			const limit = 360
			if added := sizes[1] - sizes[0]; added > limit*(long-short) {
				t.Errorf("generated C grew by %.2f bytes per added call, want at most %d", float64(added)/(long-short), limit)
			} else {
				t.Logf("%.2f bytes per added call", float64(added)/(long-short))
			}
		})
	}
}
