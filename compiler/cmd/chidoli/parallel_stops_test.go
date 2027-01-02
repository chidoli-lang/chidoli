package main

import (
	"strings"
	"testing"
)

// The stop of the lowest part counts, in every order of the parts (39.6), and
// the run writes it once, also when it is recorded and replayed (18.5). That
// an order is taken at all cannot be seen in what a program does.
func TestParallelStopsInEveryOrder(t *testing.T) {
	bin := testCLI(t)
	t.Chdir(t.TempDir())
	const source = `fn div(x: mut i64, d: i64) {
    assert(d != 2)
    x = 100 / d
}

fn run(xs: mut []i64, z: i64) {
    parallel p in parts(xs.len, 1) {
        div(mut xs[p.index], p.index - z)
    }
}

fn main() {
    print(clock_ns())
    arena a(1000) {
        var xs: [5]i64 = zeroed()
        for z in 1..6 {
            match attempt(mut a, run(mut xs, z)) {
                Ok {
                    print("ok")
                }
                Err(s) {
                    print(s.code)
                }
            }
            print(xs[4])
        }
    }
    print(clock_ns())
    var ys: [5]i64 = zeroed()
    run(mut ys, 2)
}
`
	// Only part z divides by zero, and only part z + 2 fails the assertion.
	const stdout = "0\n102\n0\n102\n0\n102\n0\n102\n0\nok\n-100\n1000\n"
	// Four stops are caught, and the fifth ends the run.
	stops := strings.Repeat("stop[R0102] p.chi:3:13: division by zero\n", 5)
	for _, order := range []string{"", "reverse", "mixed"} {
		t.Run("order "+order, func(t *testing.T) {
			t.Setenv("CHIDOLI_PARTS", order)
			if got := recordRun(t, bin, source, 101, stdout, stops, "--virtual-clock", "--record", "r"); got != stops {
				t.Errorf("recorded: %q", got)
			}
			requireFileContents(t, "r", header(source)+"clock 0\nclock 1000\n")
			if got := recordRun(t, bin, source, 101, stdout, stops, "--replay", "r"); got != stops {
				t.Errorf("replayed: %q", got)
			}
		})
	}
}
