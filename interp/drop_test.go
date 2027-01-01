package interp

import (
	"bytes"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// 11.3, 37.2, 37.7: `drop` adds nothing to cost(f); the exact recursion depth
// that fills StackBudget succeeds and depth+1 stops with R0401.
func TestDropFrameCostExactDepth(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		src      string
		leafName string
		wantLeaf int64
		wantDown int64
		wantMain int64 // excluding rem's [REM]u8 size
	}{
		{
			name: "drop_call",
			src: `fn id(x: i64) -> i64 {
    return x
}

fn down(n: i64) {
    drop id(n)
    if n > 0 {
        down(n - 1)
    }
}

fn main() {
    let a: [16000000]u8 = zeroed()
    let b: [16000000]u8 = zeroed()
    var rem: [REM]u8
    down(DEPTH)
    print(1)
}
`,
			leafName: "id",
			// id: 256 + param(8) + ret(8) + return x(8) = 280
			wantLeaf: 256 + 8 + 8 + 8,
			// down: 256 + param(8) + drop id(n)(call 8 + n 8) + (n>0: 1+8+8) + (n-1: 8+8+8) = 321
			wantDown: 256 + 8 + 16 + 17 + 24,
			// main (without rem): 256 + 2*(16000000+16000000) + DEPTH(8) + 1(8) = 64000272
			wantMain: 256 + 64000000 + 8 + 8,
		},
		{
			name: "drop_try",
			src: `fn ok_val(x: i64) -> Result[i64, i64] {
    return Ok(x)
}

fn down(n: i64) -> Result[i64] {
    drop ok_val(n)?
    if n > 0 {
        down(n - 1)?
    }
    return Ok
}

fn main() {
    let a: [16000000]u8 = zeroed()
    let b: [16000000]u8 = zeroed()
    var rem: [REM]u8
    match down(DEPTH) {
        Ok {
            print(1)
        }
        Err(e) {
            print(e)
        }
    }
}
`,
			leafName: "ok_val",
			// ok_val: 256 + param(8) + ret(16) + Ok(x)(16+8) = 304
			wantLeaf: 256 + 8 + 16 + 24,
			// down: 256 + param(8) + ret(16) + drop ok_val(n)?(8 + 16 + 8) + (n>0: 17) + down(n-1)?(16 + 24) + Ok(16) = 385
			wantDown: 256 + 8 + 16 + 32 + 17 + 40 + 16,
			// main (without rem): 256 + 64000000 + down(DEPTH)(16+8) + 1(8) + e(8) + print(e)(8) = 64000304
			wantMain: 256 + 64000000 + 24 + 8 + 8 + 8,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Choose depth and rem so that mainCost + (depth+1)*downCost + leafCost == StackBudget exactly.
			avail := StackBudget - tc.wantMain - tc.wantLeaf
			depth := avail/tc.wantDown - 1
			rem := avail - (depth+1)*tc.wantDown
			if rem == 0 {
				depth--
				rem = tc.wantDown
			}
			makeSrc := func(d int64) string {
				s := strings.ReplaceAll(tc.src, "REM", strconv.FormatInt(rem, 10))
				return strings.ReplaceAll(s, "DEPTH", strconv.FormatInt(d, 10))
			}

			fitSrc := makeSrc(depth)
			cp := mustCheck(t, fitSrc)
			byName := map[string]*FnDecl{}
			for _, f := range cp.Program.Funcs {
				byName[f.Name] = f
			}
			if got := byName[tc.leafName].FrameCost; got != tc.wantLeaf {
				t.Fatalf("11.3: cost(%s) = %d, want %d", tc.leafName, got, tc.wantLeaf)
			}
			if got := byName["down"].FrameCost; got != tc.wantDown {
				t.Fatalf("11.3, 37.2: cost(down) = %d, want %d", got, tc.wantDown)
			}
			if got := byName["main"].FrameCost; got != tc.wantMain+rem {
				t.Fatalf("11.3: cost(main) = %d, want %d", got, tc.wantMain+rem)
			}
			if peak := byName["main"].FrameCost + (depth+1)*byName["down"].FrameCost + byName[tc.leafName].FrameCost; peak != StackBudget {
				t.Fatalf("peak stack = %d, want exact StackBudget %d", peak, StackBudget)
			}

			// Exact depth fits.
			out, stop, _ := runCollect(t, fitSrc)
			if stop != nil || out != "1\n" {
				t.Fatalf("exact depth %d: out=%q stop=%+v, want \"1\\n\" and no stop", depth, out, stop)
			}
			// One more frame overflows StackBudget with R0401.
			out, stop, _ = runCollect(t, makeSrc(depth+1))
			if stop == nil || stop.Code != "R0401" || out != "" {
				t.Fatalf("depth+1 (%d): out=%q stop=%+v, want R0401 and empty output", depth+1, out, stop)
			}
		})
	}
}

// 37.2, 37.7: `drop copy(x)` uses lowerDiscard without copying x, while keeping
// every side effect and stop inside x at the exact same position.
func TestDropCopyLowerDiscard(t *testing.T) {
	// Not parallel because runtime.ReadMemStats is process-wide.
	t.Run("alloc_bound", func(t *testing.T) {
		const src = `fn main() {
    var a: [1048576]u8 = zeroed()
    for i in 0..32 {
        drop copy(a)
    }
    print(a.len)
}
`
		cp := mustCheck(t, src)
		var out bytes.Buffer
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		stop := Run(cp, RunOptions{
			WriteLine: func(b []byte) error {
				out.Write(b)
				return nil
			},
		})
		runtime.ReadMemStats(&after)
		if stop != nil || out.String() != "1048576\n" {
			t.Fatalf("out=%q stop=%+v, want 1048576 and no stop", out.String(), stop)
		}
		// 32 copies of a 1 MiB array would allocate >= 32 MiB; discarding
		// allocates only the single 1 MiB local plus tiny VM overhead.
		const maxBytes = 4 << 20
		if got := after.TotalAlloc - before.TotalAlloc; got > maxBytes {
			t.Fatalf("32 drops of copy([1048576]u8) allocated %d bytes (> %d)", got, maxBytes)
		}
	})

	t.Run("effects_and_stop", func(t *testing.T) {
		const src = `fn bump(n: mut i64) -> i64 {
    n += 1
    return n
}

fn main() {
    var a: [2][4]i64 = zeroed()
    var n: i64 = 0
    drop copy(a[bump(mut n)])
    print(n)
    drop copy(a[bump(mut n)])
}
`
		out, stop, _ := runCollect(t, src)
		if out != "1\n" {
			t.Fatalf("out=%q, want \"1\\n\" (side effect inside first drop copy)", out)
		}
		// Line 11: `    drop copy(a[bump(mut n)])` -> `[` is at column 16.
		if stop == nil || stop.Code != "R0201" || stop.Pos != (Pos{11, 16}) {
			t.Fatalf("stop=%+v, want R0201 at 11:16", stop)
		}
	})
}
