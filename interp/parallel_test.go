package interp

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runParallelSrc(t *testing.T, src string, opts RunOptions) (string, *StopError, *CheckedProgram) {
	t.Helper()
	tokens, err := Lex([]byte(src))
	if err != nil {
		t.Fatalf("Lex: %v", err)
	}
	prog, err := Parse(tokens)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cp, err := Check(prog)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	var out bytes.Buffer
	if opts.WriteLine == nil {
		opts.WriteLine = func(b []byte) error {
			out.Write(b)
			return nil
		}
	}
	stop := Run(cp, opts)
	return out.String(), stop, cp
}

func checkParallelErr(t *testing.T, src, wantCode string) {
	t.Helper()
	tokens, err := Lex([]byte(src))
	if err != nil {
		if strings.Contains(err.Error(), wantCode) {
			return
		}
		t.Fatalf("Lex error %v, want %s", err, wantCode)
	}
	prog, err := Parse(tokens)
	if err != nil {
		if strings.Contains(err.Error(), wantCode) {
			return
		}
		t.Fatalf("Parse error %v, want %s", err, wantCode)
	}
	_, err = Check(prog)
	if err == nil {
		t.Fatalf("expected error %s, got nil", wantCode)
	}
	if !strings.Contains(err.Error(), wantCode) {
		t.Fatalf("Check error %v, want %s", err, wantCode)
	}
}

// 39.1, 39.2: example from 39.1, soft words, trailing comma, generics, and
// syntax/type errors.
func TestParallelBasicAndSoftWords(t *testing.T) {
	src391 := `fn fill(xs: mut []i64, first: i64) {
    for i in 0..xs.len {
        xs[i] = first + i
    }
}

fn add_up(sum: mut i64, xs: ref []i64) {
    for i in 0..xs.len {
        sum += xs[i]
    }
}

fn main() {
    var xs: [10]i64 = zeroed()
    parallel part in parts(xs.len, 4) {
        fill(mut xs[part], part.start)
    }
    var sums: [3]i64 = zeroed()
    parallel part in parts(xs.len, 4,) {
        add_up(mut sums[part.index], xs[part])
    }
    print(xs[9])
    for i in 0..sums.len {
        print(sums[i])
    }
}
`
	for _, order := range []string{"", "reverse"} {
		t.Run("example39_1_"+order, func(t *testing.T) {
			t.Setenv("CHIDOLI_PARTS", order)
			out, stop, _ := runParallelSrc(t, src391, RunOptions{})
			if stop != nil {
				t.Fatalf("unexpected stop: %+v", stop)
			}
			want := "9\n6\n22\n17\n"
			if out != want {
				t.Fatalf("got %q, want %q", out, want)
			}
		})
	}

	// Soft words: parallel and parts as ordinary names, functions, and part name.
	softSrc := `fn parts(n: i64) -> i64 {
    return n * 2
}

fn tick(n: i64) {
    let x = n
}

fn set_one(dst: mut i64, v: i64) {
    dst = v
}

fn main() {
    let parallel = 7
    var out: [4]i64 = zeroed()
    parallel part in parts(parts(2), 1) {
        set_one(mut out[part.index], parallel + part.start)
    }
    parallel parts in parts(2, 1) {
        tick(parts.len)
    }
    print(out[0])
    print(out[3])
}
`
	out, stop, _ := runParallelSrc(t, softSrc, RunOptions{})
	if stop != nil {
		t.Fatalf("soft words stop: %+v", stop)
	}
	if out != "7\n10\n" {
		t.Fatalf("soft words out = %q, want 7\\n10\\n", out)
	}

	// Generic callee and parallel inside a generic function.
	genSrc := `fn copy_piece[T](dst: mut []T, src: ref []T) {
    for i in 0..dst.len {
        dst[i] = src[i]
    }
}

fn run_copy[T](dst: mut []T, src: ref []T) {
    parallel part in parts(dst.len, 2) {
        copy_piece(mut dst[part], src[part])
    }
}

fn main() {
    let src: [5]i64 = [10, 20, 30, 40, 50]
    var dst: [5]i64 = zeroed()
    run_copy(mut dst, src)
    print(dst[0])
    print(dst[4])
}
`
	out, stop, _ = runParallelSrc(t, genSrc, RunOptions{})
	if stop != nil {
		t.Fatalf("generic parallel stop: %+v", stop)
	}
	if out != "10\n50\n" {
		t.Fatalf("generic parallel out = %q, want 10\\n50\\n", out)
	}

	// Error checks (39.1, 39.2, 39.3).
	errCases := []struct {
		name string
		src  string
		code string
	}{
		{
			name: "E2013_empty_block",
			src:  "fn main() {\n    parallel part in parts(1, 1) {}\n}\n",
			code: "E2013",
		},
		{
			name: "E2013_let_in_block",
			src:  "fn main() {\n    parallel part in parts(1, 1) {\n        let a = 1\n    }\n}\n",
			code: "E2013",
		},
		{
			name: "E2013_two_calls",
			src:  "fn tick() {}\nfn main() {\n    parallel part in parts(1, 1) {\n        tick()\n        tick()\n    }\n}\n",
			code: "E2013",
		},
		{
			name: "E2013_conv_in_arg",
			src:  "fn tick(x: i64) {}\nfn main() {\n    parallel part in parts(1, 1) {\n        tick(i64(part.start))\n    }\n}\n",
			code: "E2013",
		},
		{
			name: "E2013_some_in_arg",
			src:  "fn tick(x: Option[i64]) {}\nfn main() {\n    parallel part in parts(1, 1) {\n        tick(Some(part.start))\n    }\n}\n",
			code: "E2013",
		},
		{
			name: "E2001_range_not_parts",
			src:  "fn tick() {}\nfn main() {\n    parallel part in 0..4 {\n        tick()\n    }\n}\n",
			code: "E2001",
		},
		{
			name: "E4041_builtin_print",
			src:  "fn main() {\n    parallel part in parts(1, 1) {\n        print(part.start)\n    }\n}\n",
			code: "E4041",
		},
		{
			name: "E4017_return_value",
			src:  "fn twice(n: i64) -> i64 { return n * 2 }\nfn main() {\n    parallel part in parts(1, 1) {\n        twice(part.start)\n    }\n}\n",
			code: "E4017",
		},
		{
			name: "E4005_bad_part_field",
			src:  "fn tick(n: i64) {}\nfn main() {\n    parallel part in parts(1, 1) {\n        tick(part.end)\n    }\n}\n",
			code: "E4005",
		},
		{
			name: "E4042_bare_part",
			src:  "fn tick(n: i64) {}\nfn main() {\n    parallel part in parts(1, 1) {\n        tick(part)\n    }\n}\n",
			code: "E4042",
		},
		{
			name: "E4042_piece_indexed",
			src:  "fn tick(n: i64) {}\nfn main() {\n    let xs: [2]i64 = [1, 2]\n    parallel part in parts(2, 1) {\n        tick(xs[part][0])\n    }\n}\n",
			code: "E4042",
		},
		{
			name: "E4042_soa_whole_piece",
			src:  "struct Dot { x: i64 }\nfn tick(xs: ref []Dot) {}\nfn main() {\n    var ps: soa [2]Dot = zeroed()\n    parallel part in parts(2, 1) {\n        tick(ps[part])\n    }\n}\n",
			code: "E4042",
		},
		{
			name: "E5020_mut_scalar",
			src:  "fn inc(x: mut i64) { x += 1 }\nfn main() {\n    var total: i64 = 0\n    parallel part in parts(2, 1) {\n        inc(mut total)\n    }\n}\n",
			code: "E5020",
		},
		{
			name: "E5020_mut_double_index",
			src:  "fn inc(x: mut i64) { x += 1 }\nfn main() {\n    var grid: [2][2]i64 = zeroed()\n    parallel part in parts(2, 1) {\n        inc(mut grid[part.index][part.index])\n    }\n}\n",
			code: "E5020",
		},
		{
			name: "E5003_mut_map_keys",
			src:  "fn f(ks: mut []i64) {}\nfn main() {\n    arena a(4096) {\n        var m: Map[i64, i64] = alloc_map(mut a, 4)\n        parallel part in parts(0, 1) {\n            f(mut m.keys[part])\n        }\n    }\n}\n",
			code: "E5003",
		},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			checkParallelErr(t, tc.src, tc.code)
		})
	}
}

// 39.3: pieces and elements of arrays, slices, lists, pools, maps, soa columns,
// strings, lanes, and nested arrays.
func TestParallelPiecesAndElements(t *testing.T) {
	src := `struct Dot {
    x: i64
    y: i64
}

fn fill_slice(xs: mut []i64, base: i64) {
    for i in 0..xs.len {
        xs[i] = base + i
    }
}

fn add_cols(xs: mut []i64, ys: ref []i64) {
    for i in 0..xs.len {
        xs[i] += ys[i]
    }
}

fn bump_rows(rows: mut []Dot) {
    for i in 0..rows.len {
        rows[i].x += 10
    }
}

fn copy_map(dst: mut []i64, ks: ref []i64, vs: mut []i64) {
    for i in 0..dst.len {
        vs[i] += ks[i]
        dst[i] = vs[i]
    }
}

fn set_row(row: mut []i64, v: i64) {
    for i in 0..row.len {
        row[i] = v
    }
}

fn read_misc(out: mut i64, b: u8, f: f32, flag: bool, d: Dot) {
    var acc: i64 = i64(b) + i64(f) + d.x
    if flag {
        acc += 100
    }
    out = acc
}

fn main() {
    arena a(16384) {
        var list: List[i64] = alloc_list(mut a, 6)
        for i in 0..6 {
            append(mut list, 0)
        }
        parallel part in parts(list.len, 2) {
            fill_slice(mut list[(part)], part.start)
        }
        print(list[5])

        var ps: soa [4]Dot = zeroed()
        for i in 0..4 {
            ps[i] = Dot{x: i, y: i * 10}
        }
        parallel part in parts(ps.len, 2) {
            add_cols(mut ps.x[part], (ps.y[part]))
        }
        print(ps[3].x)

        var pool: Pool[Dot] = alloc_pool(mut a, 4)
        drop insert(mut pool, Dot{x: 1, y: 0})
        drop insert(mut pool, Dot{x: 2, y: 0})
        parallel part in parts(pool.rows.len, 1) {
            bump_rows(mut pool.rows[part])
        }
        print(pool.rows[1].x)

        var m: Map[i64, i64] = alloc_map(mut a, 4)
        put(mut m, 10, 1)
        put(mut m, 20, 2)
        var mdst: [2]i64 = zeroed()
        parallel part in parts(m.keys.len, 1) {
            copy_map(mut mdst[part], m.keys[part], mut m.values[part])
        }
        print(mdst[0] + mdst[1])

        var grid: [2][3]i64 = zeroed()
        parallel part in parts(2, 1) {
            set_row(mut grid[part.index], part.index + 5)
        }
        print(grid[1][2])

        let s = "AB"
        let farr: [4]f32 = [1.0, 2.0, 3.0, 4.0]
        let fthr: [4]f32 = [1.5, 1.5, 1.5, 1.5]
        let vf: f32x4 = load4(farr, 0)
        let vm: boolx4 = vf > load4(fthr, 0)
        var res: [2]i64 = zeroed()
        parallel part in parts(2, 1) {
            read_misc(mut res[part.index], s[part.index], vf[part.index], vm[part.index], ps[part.index])
        }
        print(res[0])
        print(res[1])
    }
}
`
	out, stop, _ := runParallelSrc(t, src, RunOptions{})
	if stop != nil {
		t.Fatalf("unexpected stop: %+v", stop)
	}
	// list[5]=5
	// ps[3].x = 3 + 30 = 33
	// pool.rows[1].x = 2 + 10 = 12
	// mdst[0]+mdst[1] = (10+1) + (20+2) = 33
	// grid[1][2] = 6
	// res[0] = 'A'(65) + 1 + ps[0].x(0) + 0 = 66
	// res[1] = 'B'(66) + 2 + ps[1].x(11) + 100 = 179
	want := "5\n33\n12\n33\n6\n66\n179\n"
	if out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}

// 39.6: order of steps (n, size, R0511 at parts; pieces/elements left to right,
// base evaluated once, R0511 at `[`; then R0401 at parallel; all also with 0
// parts) and overflow-free numParts for largest i64.
func TestParallelStepOrderAndOverflow(t *testing.T) {
	// 1. n evaluated before size: stop in n prevents size from stopping.
	{
		src := `fn tick() {}
fn main() {
    var z: i64 = 0
    parallel part in parts(1 / z, -1) {
        tick()
    }
}
`
		_, stop, _ := runParallelSrc(t, src, RunOptions{})
		if stop == nil || stop.Code != "R0102" {
			t.Fatalf("got stop %+v, want R0102", stop)
		}
	}

	// 2. R0511 at `parts` before evaluating piece base x (which would stop R0201).
	{
		src := `fn work(xs: mut []i64) {}
fn main() {
    var grid: [1][4]i64 = zeroed()
    var bad: i64 = 99
    parallel part in parts(-1, 2) {
        work(mut grid[bad][part])
    }
}
`
		_, stop, _ := runParallelSrc(t, src, RunOptions{})
		if stop == nil || stop.Code != "R0511" || stop.Pos.Line != 5 || stop.Pos.Col != 22 {
			t.Fatalf("got stop %+v, want R0511 at 5:22 (parts)", stop)
		}
	}

	// 3. size == 0 stops with R0511 at `parts`.
	{
		src := `fn tick() {}
fn main() {
    parallel part in parts(4, 0) {
        tick()
    }
}
`
		_, stop, _ := runParallelSrc(t, src, RunOptions{})
		if stop == nil || stop.Code != "R0511" || stop.Pos.Line != 3 || stop.Pos.Col != 22 {
			t.Fatalf("got stop %+v, want R0511 at 3:22 (parts)", stop)
		}
	}

	// 4. Piece/element bases evaluated left to right: 1st piece wrong length
	// stops with R0511 at its `[` before 2nd piece's out-of-bounds index runs.
	{
		src := `fn work(a: mut []i64, b: ref []i64) {}
fn main() {
    var a: [3]i64 = zeroed()
    var grid: [1][4]i64 = zeroed()
    var bad: i64 = 99
    parallel part in parts(4, 2) {
        work(mut a[part], grid[bad][part])
    }
}
`
		_, stop, _ := runParallelSrc(t, src, RunOptions{})
		if stop == nil || stop.Code != "R0511" || stop.Pos.Line != 7 || stop.Pos.Col != 19 {
			t.Fatalf("got stop %+v, want R0511 at 7:19 ([)", stop)
		}
	}

	// 5. Piece with n == 0 and non-empty array still stops R0511 at `[` (even
	// when step 3 would stop R0401!).
	{
		src := `fn work(a: ref []i64) {}
fn main() {
    let big1: [4194304]i32 = zeroed()
    let big2: [4063232]i32 = zeroed()
    let a: [1]i64 = [7]
    parallel part in parts(0, 1) {
        work(a[part])
    }
}
`
		_, stop, _ := runParallelSrc(t, src, RunOptions{})
		if stop == nil || stop.Code != "R0511" || stop.Pos.Line != 7 || stop.Pos.Col != 15 {
			t.Fatalf("got stop %+v, want R0511 at 7:15 ([) before step 3 R0401", stop)
		}
	}

	// 6. Element base length compared to numParts: 2 < 3 stops R0511 at `[`.
	{
		src := `fn work(x: mut i64) {}
fn main() {
    var sums: [2]i64 = zeroed()
    parallel part in parts(10, 4) {
        work(mut sums[part.index])
    }
}
`
		_, stop, _ := runParallelSrc(t, src, RunOptions{})
		if stop == nil || stop.Code != "R0511" || stop.Pos.Line != 5 || stop.Pos.Col != 22 {
			t.Fatalf("got stop %+v, want R0511 at 5:22 ([)", stop)
		}
	}

	// 7. Base place x is evaluated ONCE (even with multiple parts), and its
	// index expression is NOT re-evaluated per part.
	{
		src := `fn set_one(x: mut i64, v: i64) {
    x = v
}

fn main() {
    var rows: [2][3]i64 = zeroed()
    var idx: i64 = 0
    parallel part in parts(3, 1) {
        set_one(mut rows[idx][part.index], part.index + 1)
    }
    print(rows[0][0])
    print(rows[0][2])
}
`
		out, stop, _ := runParallelSrc(t, src, RunOptions{})
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		if out != "1\n3\n" {
			t.Fatalf("got %q, want 1\\n3\\n", out)
		}
	}

	// 8. Largest i64 without overflow: (MaxInt64, MaxInt64) -> 1 part;
	// (MaxInt64, MaxInt64-1) -> 2 parts; (0, MaxInt64) -> 0 parts;
	// (MaxInt64, 1) with [1]i64 element -> R0511 without overflow.
	{
		src := `fn record_part(dst: mut i64, start: i64, n: i64) {
    dst = start + n
}

fn main() {
    var a: [1]i64 = zeroed()
    parallel part in parts(9223372036854775807, 9223372036854775807) {
        record_part(mut a[part.index], part.start, part.len)
    }
    print(a[0])

    var b: [2]i64 = zeroed()
    parallel part in parts(9223372036854775807, 9223372036854775806) {
        record_part(mut b[part.index], part.start, part.len)
    }
    print(b[0])
    print(b[1])

    parallel part in parts(0, 9223372036854775807) {
        record_part(mut a[part.index], part.start, part.len)
    }
}
`
		out, stop, _ := runParallelSrc(t, src, RunOptions{})
		if stop != nil {
			t.Fatalf("max i64 stop: %+v", stop)
		}
		want := "9223372036854775807\n9223372036854775806\n9223372036854775807\n"
		if out != want {
			t.Fatalf("max i64 out = %q, want %q", out, want)
		}
	}
	{
		src := `fn tick(x: mut i64) {}
fn main() {
    var a: [1]i64 = zeroed()
    parallel part in parts(9223372036854775807, 1) {
        tick(mut a[part.index])
    }
}
`
		_, stop, _ := runParallelSrc(t, src, RunOptions{})
		if stop == nil || stop.Code != "R0511" {
			t.Fatalf("max i64 / 1 got stop %+v, want R0511", stop)
		}
	}
}

// 39.6, 39.7: arguments evaluated in each part, stop in an argument stops that
// part, and a part whose frame alone exceeds 1 MiB stops R0401 at `parallel`
// before any argument is evaluated (and does not stop when there are 0 parts).
func TestParallelArgEvalAndPartFrameTooLarge(t *testing.T) {
	// Stop in an argument: part 1 stops with R0102, part 2 stops with R0201;
	// part 0 succeeds; lowest part (1) wins in both orders.
	argStopSrc := `fn write_val(dst: mut i64, v: i64) {
    dst = v
}

fn main() {
    var out: [3]i64 = zeroed()
    let xs: [3]i64 = [1, 0, 2]
    parallel part in parts(3, 1) {
        write_val(mut out[part.index], 10 / xs[part.index])
    }
}
`
	for _, order := range []string{"", "reverse"} {
		t.Run("arg_stop_"+order, func(t *testing.T) {
			t.Setenv("CHIDOLI_PARTS", order)
			_, stop, _ := runParallelSrc(t, argStopSrc, RunOptions{})
			if stop == nil || stop.Code != "R0102" {
				t.Fatalf("got stop %+v, want R0102", stop)
			}
		})
	}

	// Part frame alone > 1 MiB stops with R0401 at `parallel` BEFORE evaluating
	// `1 / z` (which would stop with R0102).
	bigPartSrc := `fn take(a: [300000]i32, x: i64) {}

fn main() {
    let big: [300000]i32 = zeroed()
    var z: i64 = 0
    parallel part in parts(1, 1) {
        take(big, 1 / z)
    }
}
`
	_, stop, _ := runParallelSrc(t, bigPartSrc, RunOptions{})
	if stop == nil || stop.Code != "R0401" || stop.Pos.Line != 6 || stop.Pos.Col != 5 {
		t.Fatalf("big part frame got stop %+v, want R0401 at 6:5 (parallel)", stop)
	}

	// Same statement with 0 parts: no part runs, so no R0401 (main's own cost
	// is well under 63 MiB).
	bigPartZeroSrc := `fn take(a: [300000]i32, x: i64) {}

fn main() {
    let big: [300000]i32 = zeroed()
    var z: i64 = 0
    parallel part in parts(0, 1) {
        take(big, 1 / z)
    }
    print(42)
}
`
	out, stop, _ := runParallelSrc(t, bigPartZeroSrc, RunOptions{})
	if stop != nil {
		t.Fatalf("big part 0 parts got stop %+v, want nil", stop)
	}
	if out != "42\n" {
		t.Fatalf("got %q, want 42\\n", out)
	}
}

// 39.6: every part runs although another stopped; only the stop of the lowest
// part counts in both orders, with one line of output, caught by attempt which
// restores what all parts wrote.
func TestParallelStopsLowestPartAndAttempt(t *testing.T) {
	// Exact example from 39.6.
	src396 := `fn divide(out: mut []i64, xs: ref []i64) {
    for i in 0..xs.len {
        out[i] = 100 / xs[i]
    }
}

fn step(out: mut []i64, xs: ref []i64) {
    parallel part in parts(xs.len, 2) {
        divide(mut out[part], xs[part])
    }
}

fn main() {
    let xs: [6]i64 = [1, 2, 3, 0, 0, 5]
    var out: [6]i64 = zeroed()
    arena room(48) {
        match attempt(mut room, step(mut out, xs)) {
            Ok {
                print(out[0])
            }
            Err(stop) {
                print(stop.code)
            }
        }
    }
    print(out[0])
}
`
	for _, order := range []string{"", "reverse"} {
		t.Run("example39_6_"+order, func(t *testing.T) {
			t.Setenv("CHIDOLI_PARTS", order)
			var stops []*StopError
			out, stop, _ := runParallelSrc(t, src396, RunOptions{
				OnStop: func(se *StopError) { stops = append(stops, se) },
			})
			if stop != nil {
				t.Fatalf("unexpected uncaught stop: %+v", stop)
			}
			if out != "102\n0\n" {
				t.Fatalf("got %q, want 102\\n0\\n", out)
			}
			if len(stops) != 1 || stops[0].Code != "R0102" {
				t.Fatalf("got %d stops (%+v), want exactly 1 R0102", len(stops), stops)
			}
		})
	}

	// Distinct stop codes in parts 1 (R0102), 2 (R0201), 3 (R0301); part 0 and
	// part 4 write to out. Both orders must report only part 1 (R0102), once,
	// and attempt must restore writes from both part 0 and part 4.
	multiStopSrc := `fn work(out: mut i64, idx: i64) {
    if idx == 0 {
        out = 11
        return
    }
    if idx == 1 {
        var z: i64 = 0
        out = 1 / z
        return
    }
    if idx == 2 {
        let a: [1]i64 = [1]
        var bad: i64 = 5
        out = a[bad]
        return
    }
    if idx == 3 {
        assert(false)
        return
    }
    out = 44
}

fn step(out: mut []i64) {
    parallel part in parts(5, 1) {
        work(mut out[part.index], part.index)
    }
}

fn main() {
    var out: [5]i64 = zeroed()
    arena room(64) {
        match attempt(mut room, step(mut out)) {
            Ok {
                print(999)
            }
            Err(stop) {
                print(stop.code)
            }
        }
    }
    print(out[0])
    print(out[4])
}
`
	for _, order := range []string{"", "reverse"} {
		t.Run("lowest_part_wins_"+order, func(t *testing.T) {
			t.Setenv("CHIDOLI_PARTS", order)
			var stops []*StopError
			out, stop, _ := runParallelSrc(t, multiStopSrc, RunOptions{
				OnStop: func(se *StopError) { stops = append(stops, se) },
			})
			if stop != nil {
				t.Fatalf("unexpected uncaught stop: %+v", stop)
			}
			if out != "102\n0\n0\n" {
				t.Fatalf("got %q, want 102\\n0\\n0\\n", out)
			}
			if len(stops) != 1 || stops[0].Code != "R0102" {
				t.Fatalf("got %d stops (%+v), want exactly 1 R0102", len(stops), stops)
			}
		})
	}
}

// 11.7, 39.6: a stop that ends the whole program at once (IsMemErr, exit 104)
// does not wait for other parts.
func TestParallelFatalStopDoesNotWait(t *testing.T) {
	src := `fn work(idx: i64) {
    if idx == 0 {
        arena a(64) {}
        return
    }
    for {}
}

fn main() {
    parallel part in parts(2, 1) {
        work(part.index)
    }
}
`
	t.Setenv("CHIDOLI_PARTS", "")
	_, stop, _ := runParallelSrc(t, src, RunOptions{
		AllocArena: func(int64) ([]byte, error) {
			return nil, errors.New("out of memory")
		},
	})
	if stop == nil || !stop.IsMemErr {
		t.Fatalf("got stop %+v, want IsMemErr (exit 104)", stop)
	}
}

// 39.6, 39.7, 39.10, 11.3: exact frame costs of the spec examples, per-part
// 1 MiB budget, and surrounding `used` preserved after `parallel`.
func TestParallelExactCostsAndStackBudgets(t *testing.T) {
	// 39.6 example: cost(main) = 66,060,288 + 528 stops R0401 at parallel even
	// with 0 parts; with [4063166]i32 it is 66,060,288 and fits exactly.
	{
		srcStop := `fn tick() {}
fn main() {
    let a: [4194304]i32 = zeroed()
    let b: [4063232]i32 = zeroed()
    parallel part in parts(0, 1) {
        tick()
    }
}
`
		_, stop, cp := runParallelSrc(t, srcStop, RunOptions{})
		if cp.Main.FrameCost != 66060288+528 {
			t.Fatalf("39.6 stop main.FrameCost = %d, want %d", cp.Main.FrameCost, 66060288+528)
		}
		if stop == nil || stop.Code != "R0401" || stop.Pos.Line != 5 || stop.Pos.Col != 5 {
			t.Fatalf("39.6 stop got %+v, want R0401 at 5:5", stop)
		}

		srcFit := strings.Replace(srcStop, "4063232", "4063166", 1)
		_, stop, cp = runParallelSrc(t, srcFit, RunOptions{})
		if cp.Main.FrameCost != 66060288 {
			t.Fatalf("39.6 fit main.FrameCost = %d, want 66060288", cp.Main.FrameCost)
		}
		if stop != nil {
			t.Fatalf("39.6 fit got unexpected stop %+v", stop)
		}
	}

	// 39.7 example 1: frame of the part in 39.1's first statement is 304.
	{
		src := `fn fill(xs: mut []i64, first: i64) {
    for i in 0..xs.len {
        xs[i] = first + i
    }
}

fn main() {
    var xs: [10]i64 = zeroed()
    parallel part in parts(xs.len, 4) {
        fill(mut xs[part], part.start)
    }
}
`
		_, stop, cp := runParallelSrc(t, src, RunOptions{})
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		ps := cp.Main.Body.Stmts[1].(*ParallelStmt)
		if ps.PartFrameCost != 304 {
			t.Fatalf("39.7 part frame cost = %d, want 304", ps.PartFrameCost)
		}
	}

	// 39.7 example 2: down(3436) fits (frame 288 + 3437*305 = 1,048,573 <= 1 MiB);
	// down(3437) stops with R0401 at `down` on line 3.
	{
		makeDownSrc := func(n int) string {
			return fmt.Sprintf(`fn down(n: i64) {
    if n > 0 {
        down(n - 1)
    }
}

fn main() {
    parallel part in parts(1, 1) {
        down(%d)
    }
}
`, n)
		}
		_, stop, cp := runParallelSrc(t, makeDownSrc(3436), RunOptions{})
		if stop != nil {
			t.Fatalf("down(3436) got unexpected stop: %+v", stop)
		}
		ps := cp.Main.Body.Stmts[0].(*ParallelStmt)
		if ps.PartFrameCost != 288 {
			t.Fatalf("39.7 down part frame cost = %d, want 288", ps.PartFrameCost)
		}
		_, stop, _ = runParallelSrc(t, makeDownSrc(3437), RunOptions{})
		if stop == nil || stop.Code != "R0401" || stop.Pos.Line != 3 || stop.Pos.Col != 9 {
			t.Fatalf("down(3437) got stop %+v, want R0401 at 3:9", stop)
		}
	}

	// 39.10 example: fill_all cost is 256 + 16 + 8 + 8 + 256 + 16 + 8 = 568.
	{
		src := `fn fill(xs: mut []i64, first: i64) {
    for i in 0..xs.len {
        xs[i] = first + i
    }
}

fn fill_all(xs: mut []i64) {
    parallel part in parts(xs.len, 1024) {
        fill(mut xs[part], part.start)
    }
}

fn main() {
    var xs: [4]i64 = zeroed()
    fill_all(mut xs)
}
`
		_, stop, cp := runParallelSrc(t, src, RunOptions{})
		if stop != nil {
			t.Fatalf("unexpected stop: %+v", stop)
		}
		var fillAll *FnDecl
		for _, fn := range cp.Program.Funcs {
			if fn.Name == "fill_all" {
				fillAll = fn
			}
		}
		if fillAll == nil {
			t.Fatal("fill_all not found")
		}
		if fillAll.FrameCost != 568 {
			t.Fatalf("39.10 fill_all.FrameCost = %d, want 568", fillAll.FrameCost)
		}
	}

	// 39.7: `used` after parallel is exactly what it was before.
	{
		baseSrc := `fn tick() {}

fn down(n: i64) {
    if n > 0 {
        down(n - 1)
    }
}

fn main() {
    let a: [16000000]u8 = zeroed()
    let b: [16000000]u8 = zeroed()
    var rem: [REM]u8
    parallel part in parts(2, 1) {
        tick()
    }
    down(DEPTH)
}
`
		// First check with dummy REM=1, DEPTH=0 to measure exact main & down costs.
		probe := strings.ReplaceAll(strings.ReplaceAll(baseSrc, "REM", "1"), "DEPTH", "0")
		_, stop, cp := runParallelSrc(t, probe, RunOptions{})
		if stop != nil {
			t.Fatalf("probe stop: %+v", stop)
		}
		var downCost int64
		for _, fn := range cp.Program.Funcs {
			if fn.Name == "down" {
				downCost = fn.FrameCost
			}
		}
		mainWithoutRem := cp.Main.FrameCost - 1
		avail := StackBudget - mainWithoutRem
		depth := avail/downCost - 1
		rem := avail - (depth+1)*downCost
		if rem == 0 {
			depth--
			rem += downCost
		}

		fitSrc := strings.ReplaceAll(strings.ReplaceAll(baseSrc, "REM", fmt.Sprintf("%d", rem)), "DEPTH", fmt.Sprintf("%d", depth))
		_, stop, cp = runParallelSrc(t, fitSrc, RunOptions{})
		if cp.Main.FrameCost+(depth+1)*downCost != StackBudget {
			t.Fatalf("exact budget setup mismatch: %d != %d", cp.Main.FrameCost+(depth+1)*downCost, StackBudget)
		}
		if stop != nil {
			t.Fatalf("exact post-parallel budget got stop %+v, want nil", stop)
		}

		overSrc := strings.ReplaceAll(strings.ReplaceAll(baseSrc, "REM", fmt.Sprintf("%d", rem)), "DEPTH", fmt.Sprintf("%d", depth+1))
		_, stop, _ = runParallelSrc(t, overSrc, RunOptions{})
		if stop == nil || stop.Code != "R0401" {
			t.Fatalf("post-parallel budget + 1 got stop %+v, want R0401", stop)
		}
	}
}

// 39.8: CHIDOLI_PARTS=reverse runs parts from last to first; other values are
// ignored; a program without `parallel` does not read CHIDOLI_PARTS.
func TestParallelChidoliPartsEnv(t *testing.T) {
	// Reverse order runs part 1 before part 0: part 1 triggers IsMemErr while
	// part 0 loops forever.
	revSrc := `fn work(idx: i64) {
    if idx == 1 {
        arena a(64) {}
        return
    }
    for {}
}

fn main() {
    parallel part in parts(2, 1) {
        work(part.index)
    }
}
`
	t.Setenv("CHIDOLI_PARTS", "reverse")
	_, stop, _ := runParallelSrc(t, revSrc, RunOptions{
		AllocArena: func(int64) ([]byte, error) {
			return nil, errors.New("out of memory")
		},
	})
	if stop == nil || !stop.IsMemErr {
		t.Fatalf("reverse order got stop %+v, want IsMemErr", stop)
	}

	// Non-reverse values are ignored (run forward: part 0 triggers IsMemErr
	// while part 1 loops forever).
	fwdSrc := `fn work(idx: i64) {
    if idx == 0 {
        arena a(64) {}
        return
    }
    for {}
}

fn main() {
    parallel part in parts(2, 1) {
        work(part.index)
    }
}
`
	for _, val := range []string{"", "mixed", "forward", "REVERSE", " reverse"} {
		t.Run("ignore_"+val, func(t *testing.T) {
			t.Setenv("CHIDOLI_PARTS", val)
			_, stop, _ := runParallelSrc(t, fwdSrc, RunOptions{
				AllocArena: func(int64) ([]byte, error) {
					return nil, errors.New("out of memory")
				},
			})
			if stop == nil || !stop.IsMemErr {
				t.Fatalf("CHIDOLI_PARTS=%q got stop %+v, want IsMemErr", val, stop)
			}
		})
	}

	// A program without `parallel` must not read CHIDOLI_PARTS.
	origGetenv := getenvParts
	reads := 0
	getenvParts = func() string {
		reads++
		return origGetenv()
	}
	defer func() { getenvParts = origGetenv }()

	noParSrc := `fn main() {
    print(123)
}
`
	out, stop, _ := runParallelSrc(t, noParSrc, RunOptions{})
	if stop != nil || out != "123\n" {
		t.Fatalf("no parallel: out=%q stop=%+v", out, stop)
	}
	if reads != 0 {
		t.Fatalf("program without parallel read CHIDOLI_PARTS %d times, want 0", reads)
	}
}

// 18, 39.5, 39.6: records record nothing inside a part; replay reproduces the
// same results before, across, and after parallel statements in both orders.
func TestParallelRecords(t *testing.T) {
	src := `fn fill(xs: mut []i64, base: i64) {
    for i in 0..xs.len {
        xs[i] = base + i
    }
}

fn main() {
    let t0 = clock_ns()
    var xs: [4]i64 = zeroed()
    parallel part in parts(xs.len, 2) {
        fill(mut xs[part], t0 + part.start)
    }
    let t1 = clock_ns()
    print(xs[0])
    print(xs[3])
    print(t1)
}
`
	tokens, err := Lex([]byte(src))
	if err != nil {
		t.Fatalf("Lex: %v", err)
	}
	prog, err := Parse(tokens)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cp, err := Check(prog)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	hash := recordProgramHash([]byte(src))
	recText := fmt.Sprintf("chidoli-record %s\nprogram %x\nclock 100\nclock 250\n", DefaultRecordVersion, hash)

	recPath := filepath.Join(t.TempDir(), "run.rec")
	if err := os.WriteFile(recPath, []byte(recText), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	for _, order := range []string{"", "reverse"} {
		t.Run("replay_"+order, func(t *testing.T) {
			t.Setenv("CHIDOLI_PARTS", order)
			rec, err := OpenRecord(recPath, []byte(src))
			if err != nil {
				t.Fatalf("OpenRecord: %v", err)
			}
			defer rec.Close()
			var out bytes.Buffer
			stop := Run(cp, RunOptions{
				Replay: rec,
				WriteLine: func(b []byte) error {
					out.Write(b)
					return nil
				},
			})
			if stop != nil {
				t.Fatalf("replay stop: %+v", stop)
			}
			if out.String() != "100\n103\n250\n" {
				t.Fatalf("replay out = %q, want 100\\n103\\n250\\n", out.String())
			}
		})
	}
}
