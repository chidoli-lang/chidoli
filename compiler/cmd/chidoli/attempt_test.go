package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/cgen"
)

func runAttempts(t *testing.T, source, stdout string, exit int, stops ...string) string {
	t.Helper()
	var plainDiagnostic string
	for _, flags := range [][]string{nil, {"--sanitize"}} {
		exe, path := buildProgram(t, source, flags...)
		cmd := exec.Command(exe)
		var out, diag bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &diag
		err := cmd.Run()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != exit || out.String() != stdout {
			t.Fatalf("%v: %v stdout %q stderr %s", flags, err, &out, &diag)
		}
		diagnostics := diag.String()
		if len(flags) == 0 {
			plainDiagnostic = diagnostics
		}
		lines := strings.Split(diagnostics, "\n")
		if len(lines) != len(stops)+1 || lines[len(stops)] != "" {
			t.Fatalf("want %v, got %s", stops, &diag)
		}
		for i, s := range stops {
			code, at, _ := strings.Cut(s, ":")
			want := "stop[" + code + "] " + path + ":" + at
			match := strings.HasPrefix(lines[i], want+":")
			if strings.Contains(at, ": ") {
				match = lines[i] == want
			}
			if !match {
				t.Fatalf("want %s, got %s", s, lines[i])
			}
		}
	}
	return plainDiagnostic
}

const attemptExample1 = `fn pay(total: mut i32, amounts: mut List[i32], amount: i32) -> Result[i32, i32] {
    append(mut amounts, amount)
    total += amount
    if total > 100 {
        return Err(total)
    }
    return Ok(total)
}

fn show(paid: Result[Result[i32, i32], Stop]) {
    match paid {
        Ok(done) {
            match done {
                Ok(total) {
                    print(total)
                }
                Err(total) {
                    print(-total)
                }
            }
        }
        Err(stop) {
            print(stop.code)
        }
    }
}

fn main() {
    arena storage(48) {
        var amounts: List[i32] = alloc_list(mut storage, 2)
        var total: i32 = 0
        show(attempt(mut storage, pay(mut total, mut amounts, 40)))
        show(attempt(mut storage, pay(mut total, mut amounts, 70)))
        show(attempt(mut storage, pay(mut total, mut amounts, 2147483647)))
        show(attempt(mut storage, pay(mut total, mut amounts, 50)))
        show(attempt(mut storage, pay(mut total, mut amounts, 1)))
        print(total)
        print(amounts.len)
    }
}
`
const attemptExample2 = `fn grow(n: mut i64, bytes: i64) -> i64 {
    n += 1
    arena work(bytes) {
        n += 1
    }
    return n
}

fn twice(a: mut Arena, n: mut i64, step: i64) -> i64 {
    match attempt(mut a, grow(mut n, 1073741824)) {
        Ok(now) {
            print(now)
        }
        Err(stop) {
            print(stop.code)
        }
    }
    match attempt(mut a, grow(mut n, 16)) {
        Ok(now) {
            print(now)
        }
        Err(stop) {
            print(stop.code)
        }
    }
    return n + step
}

fn main() {
    var n: i64 = 0
    arena outer(64) {
        arena inner(64) {
            match attempt(mut outer, twice(mut inner, mut n, 9223372036854775807)) {
                Ok(now) {
                    print(now)
                }
                Err(stop) {
                    print(stop.code)
                }
            }
        }
    }
    print(n)
}
`
const attemptExample3 = `fn add(p: mut Pool[i64], n: i64) -> Result[i64, Handle[i64]] {
    let h = insert(mut p, n)
    return Err(h)
}

fn main() {
    arena storage(120) {
        var p: Pool[i64] = alloc_pool(mut storage, 2)
        match attempt(mut storage, add(mut p, 5)) {
            Ok(done) {
                match done {
                    Ok(n) {
                        print(n)
                    }
                    Err(old) {
                        let h = insert(mut p, 6)
                        print(h == old)
                        print(p.rows.len)
                        match get(p, old) {
                            Some(n) {
                                print(n)
                            }
                            None {
                                print("gone")
                            }
                        }
                    }
                }
            }
            Err(stop) {
                print(stop.code)
            }
        }
    }
}
`
const attemptExample4 = `extern "abs" fn absolute(x: i32) -> i32

fn size(n: i32) -> i32 {
    return absolute(n)
}

fn main() {
    arena room(0) {
        match attempt(mut room, size(-3)) {
            Ok(n) {
                print(n)
            }
            Err(stop) {
                print(stop.code)
            }
        }
    }
}
`

// 34.2–34.6. Exact boundaries, effects, stop order and source locations.
func TestAttemptExamples(t *testing.T) {
	t.Parallel()
	runAttempts(t, attemptExample1, "40\n-110\n101\n90\n504\n90\n2\n", 0, "R0101:3:11", "R0504:2:5")
	runAttempts(t, strings.Replace(attemptExample1, "storage(48)", "storage(47)", 1), "", 101, "R0503:32:14")
	runAttempts(t, attemptExample2, "502\n2\n101\n0\n", 0, "R0502:3:5", "R0101:26:14")
	runAttempts(t, attemptExample3, "false\n1\ngone\n", 0)
	runAttempts(t, strings.Replace(attemptExample3, "storage(120)", "storage(119)", 1), "", 101, "R0503:9:15")
	runAttempts(t, attemptExample4, "3\n", 0)
}

func TestAttemptReplay(t *testing.T) {
	bin := testCLI(t)
	linkDir(t)
	src := attemptExample4
	recordRun(t, bin, src, 0, "3\n", "", "--record", "r")
	recordRun(t, bin, src, 0, "3\n", "", "--replay", "r")
	recordRun(t, bin, strings.Replace(src, "size(-3)", "size(-4)", 1), 101, "", "stop[R0601] p.chi:4:12:", "--replay", "r")
	testFile(t, "r", header(src)+strings.Repeat("call abs -3 = 3\n", 2), 0600)
	recordRun(t, bin, src, 101, "3\n", "stop[R0602] p.chi:7:4:", "--replay", "r")
	src = strings.Replace(src, "return absolute(n)", "let x = absolute(n)\n    assert(false)\n    return x", 1)
	src = strings.Replace(src, "print(stop.code)", "print(stop.code)\n                print(absolute(-8))", 1)
	for _, mode := range []string{"--record", "--replay"} {
		recordRun(t, bin, src, 0, "301\n8\n", "stop[R0301] p.chi:5:5:", mode, "r")
		requireFileContents(t, "r", header(src)+"call abs -3 = 3\ncall abs -8 = 8\n")
	}
}

// 34.4. Each inner outcome with each outer outcome, including generic
// instantiations whose concrete tag determines whether to discard.
func TestAttemptOutcomes(t *testing.T) {
	const src = `union Choice {
    Err
}

fn step[T](n: mut i64, v: ref T, fail: bool) -> T {
    n += 1
    assert(not fail)
    return copy(v)
}

fn pair[T, U](n: mut i64, v: ref T, w: ref U, inner: bool, outer: bool) -> U {
    n += 10
    arena a(8) {
        let r = attempt(mut a, step(mut n, v, inner))
    }
    print(n)
    assert(not outer)
    return copy(w)
}

fn main() {
    var n: i64 = 0
    let bad: Result[i64, i64] = Err(0)
    let empty: Option[i64] = None
    let deep: Result[Result[i64, i64], i64] = Ok(bad)
    arena room(8) {
`
	var code, out strings.Builder
	code.WriteString(src)
	var stops []string
	for i, x := range []string{"Choice.Err", "bad", "empty", "deep"} {
		for j, y := range []string{"Some(empty)", "bad", "empty", "deep"} {
			fmt.Fprintf(&code, "        n = 0\n        let r%d = attempt(mut room, pair(mut n, %s, %s, %t, %t))\n        print(n)\n", i*4+j, x, y, i == 3, j == 3)
			n := 10
			if i == 0 {
				n++
			}
			fmt.Fprintln(&out, n)
			if j != 0 {
				n = 0
			}
			fmt.Fprintln(&out, n)
			if i == 3 {
				stops = append(stops, "R0301:7:5")
			}
			if j == 3 {
				stops = append(stops, "R0301:17:5")
			}
		}
	}
	code.WriteString("        let kept = attempt(mut room, step(mut n, deep, false))\n        print(n)\n    }\n}\n")
	runAttempts(t, code.String(), out.String()+"1\n", 0, stops...)
}

// 34.3–34.5. A nested reservation or argument can fail before the
// inner handler exists. Abandoned defers must never run.
func TestAttemptRecursion(t *testing.T) {
	runAttempts(t, `fn bump(n: mut i64, x: i64) -> i64 {
    n += x
    return n
}

fn dive(n: mut i64, depth: i64) -> i64 {
    defer print(99)
    n += 1
    arena a(8) {
        if depth == 0 {
            assert(false)
        }
        let r = attempt(mut a, dive(mut n, depth - 1))
    }
    return n
}

fn before(n: mut i64, x: i64) -> i64 {
    arena tiny(7) {
        let r = attempt(mut tiny, bump(mut n, 1 / x))
    }
    return n
}

fn main() {
    var n: i64 = 0
    arena room(8) {
        for i in 0..2 {
            let r = attempt(mut room, before(mut n, i))
            print(n)
        }
        let r = attempt(mut room, dive(mut n, 3))
        print(n)
    }
}
`, "0\n0\n99\n99\n99\n3\n", 0, "R0102:20:49", "R0503:20:17", "R0301:11:13")
}

// 11.2, 34.3–34.6. Each marked operation stops in its own attempt.
// The marker is removed before parsing and supplies the expected location.
func TestAttemptStops(t *testing.T) {
	const pool = "var p: Pool[u8] = alloc_pool(mut a, 0)\n        "
	const saves = pool + "var s: Saves[Pool[u8]] = alloc_saves(mut a, p, 1)\n        "
	cases := []struct {
		code int
		stmt string
	}{
		{101, "let v = 9223372036854775807 @+ one"},
		{102, "let v = one @/ zero"},
		{103, "let v = one @<< u64(64)"},
		{104, "let v = @u8(-one)"},
		{201, "let v: [1]i64 = [one]\n        print(v@[one])"},
		{301, "@assert(false)"},
		{501, "@arena bad(-one) {}"},
		{502, "@arena big(1073741824) {}"},
		{503, "let x = @copy_string(mut a, text)"},
		{504, "var l: List[i64] = alloc_list(mut a, 0)\n        @append(mut l, one)"},
		{505, "let bad: [1]u8 = [255]\n        let x = @copy_string(mut a, bad)"},
		{506, pool + "let h = @insert(mut p, 1)"},
		{508, "var m: Map[u8, i64] = alloc_map(mut a, 0)\n        let h = @put(mut m, 1, one)"},
		{509, saves + "@restore(mut p, s, 0)"},
		{510, saves + "var q: Pool[u8] = alloc_pool(mut a, 0)\n        @save(mut s, 0, q)"},
	}
	for _, alloc := range []string{
		"let v: []i64 = @alloc_zeroed(mut a, N)",
		"let v: []i64 = @alloc_filled(mut a, N, one)",
		"let v: List[i64] = @alloc_list(mut a, N)",
		"let v: Pool[i64] = @alloc_pool(mut a, N)",
		"let v: Map[u8, i64] = @alloc_map(mut a, N)",
		pool + "let v: Saves[Pool[u8]] = @alloc_saves(mut a, p, N)",
	} {
		for _, n := range []string{"-one", "9223372036854775807"} {
			code := 503
			if n == "-one" {
				code = 501
			}
			cases = append(cases, struct {
				code int
				stmt string
			}{code, strings.Replace(alloc, "N", n, 1)})
		}
	}
	var src, main, out strings.Builder
	var stops []string
	main.WriteString("fn main() {\n    arena room(0) {\n")
	for i, tc := range cases {
		fmt.Fprintf(&src, "fn fail%d(one: i64, zero: i64) -> i64 {\n    arena a(64) {\n        let text: [65]u8 = filled(65)\n        ", i)
		before, after, ok := strings.Cut(tc.stmt, "@")
		if !ok {
			t.Fatal(tc)
		}
		src.WriteString(before)
		stops = append(stops, fmt.Sprintf("R%04d:%d:%d", tc.code, 1+strings.Count(src.String(), "\n"), src.Len()-strings.LastIndex(src.String(), "\n")))
		src.WriteString(after + "\n    }\n    return 0\n}\n\n")
		fmt.Fprintf(&main, `        match attempt(mut room, fail%d(1, 0)) {
            Ok(x) {
                print(x)
            }
            Err(stop) {
                print(stop.code)
            }
        }
`, i)
		fmt.Fprintln(&out, tc.code)
	}
	main.WriteString("    }\n    arena all(1073741824) {}\n}\n")
	runAttempts(t, src.String()+main.String(), out.String(), 0, stops...)
}

// 11.3 and 34.3. The first check is inside. The counter must be
// restored on both paths, including a much deeper stop.
func TestAttemptStack(t *testing.T) {
	runAttempts(t, `fn big() -> i64 {
    let a: [16777216]u8 = zeroed()
    return a.len
}

fn deep() -> i64 {
    let a: [1048576]u8 = zeroed()
    return deep()
}

fn main() {
    let a: [16777216]u8 = zeroed()
    arena room(0) {
        for i in 0..2 {
            let x = attempt(mut room, big())
            let y = attempt(mut room, deep())
        }
    }
}
`, "", 0, "R0401:15:39", "R0401:8:12", "R0401:15:39", "R0401:8:12")
}

// 34.9, 37. A caught stop must release the charge even without a result.
func TestAttemptVoidStack(t *testing.T) {
	stops := make([]string, 200)
	for i := range stops {
		stops[i] = "R0301:3:5"
	}
	runAttempts(t, `fn big() {
    let a: [1048576]u8 = zeroed()
    assert(a.len == 0)
}

fn main() {
    arena room(0) {
        for i in 0..200 {
            match attempt(mut room, big()) {
                Ok {
                    assert(false)
                }
                Err(stop) {
                    assert(stop.code == 301)
                }
            }
        }
    }
}
`, "", 0, stops...)
}

// 34.1 and 33.1.
func TestAttemptStopBytes(t *testing.T) {
	runAttempts(t, `fn f(n: i64) -> Result[i64, Stop] {
    return Err(Stop{code: n})
}

fn main() {
    arena a(8) {
        var bytes: List[u8] = alloc_list(mut a, 8)
        let s = Stop{code: -7}
        let t = s
        append_bytes(mut bytes, t)
        var at: i64 = 0
        let read: Option[Stop] = read_bytes(bytes, mut at)
        match read {
            Some(stop) {
                print(stop.code)
            }
            None {}
        }
    }
}
`, "-7\n", 0)
}

// 34.3, 34.5. One byte of prior use, then 8 (alignment), 8 (arena),
// 8 (value), 8 (slice), 32 (columns), 0 (empty), 24+8 (list),
// 40+16+8+16 (map), 40+24+16 (pool), 32+2*80 (saves).
func TestAttemptCopy(t *testing.T) {
	const source = `struct Row {
    small: u8
    wide: i64
}

fn discard(a: mut Arena, n: mut u8, xs: mut []u8, ys: mut soa []Row, empty: mut []u8, l: mut List[u8], m: mut Map[u8, i64], p: mut Pool[i64], s: mut Saves[Pool[i64]]) -> Option[i64] {
    let bytes: []u8 = alloc_zeroed(mut a, 8)
    n = 3
    xs[1] = 4
    ys[2].wide = 5
    clear(mut l)
    append(mut l, 99)
    let old = remove(mut m, 7)
    let prev = put(mut m, 9, 5)
    let h = insert(mut p, 88)
    save(mut s, 1, p)
    save(mut s, 0, p)
    return None
}

fn empty_place(p: mut Pool[i64], s: ref Saves[Pool[i64]]) -> i64 {
    restore(mut p, s, 1)
    return 0
}

fn columns(x: mut []u8, y: mut []i64) -> Option[i64] {
    x[0] = 3
    y[2] = 7
    return None
}

fn main() {
    arena storage(512) {
        arena work(8) {
            arena room(448) {
                let pad: []u8 = alloc_zeroed(mut room, 1)
                var n: u8 = 1
                var xs: [2]u8 = [1, 2]
                var ys: soa [3]Row = zeroed()
                var z: [0]u8 = zeroed()
                var l: List[u8] = alloc_list(mut storage, 3)
                append(mut l, 8)
                append(mut l, 9)
                var m: Map[u8, i64] = alloc_map(mut storage, 2)
                let first = put(mut m, 7, 70)
                let second = put(mut m, 8, 80)
                var p: Pool[i64] = alloc_pool(mut storage, 2)
                var s: Saves[Pool[i64]] = alloc_saves(mut storage, p, 2)
                save(mut s, 0, p)
                let h = insert(mut p, 10)
                for i in 0..2 {
                    let r = attempt(mut room, discard(mut work, mut n, mut xs, mut ys, mut z, mut l, mut m, mut p, mut s))
                }
                let c = attempt(mut room, columns(mut ys.small, mut ys.wide))
                assert(n == 1 and xs[1] == 2 and ys[0].small == 0 and ys[2].wide == 0)
                assert(l.len == 2 and l[0] == 8 and l[1] == 9)
                assert(m.keys[0] == 7 and m.values[1] == 80)
                let old = remove(mut m, 7)
                assert(m.keys.len == 1 and m.keys[0] == 8)
                assert(p.rows.len == 1 and p.rows[0] == 10 and h == handle_at(p, 0))
                let r = attempt(mut room, empty_place(mut p, s))
                restore(mut p, s, 0)
                print(p.rows.len)
                let full: []u8 = alloc_zeroed(mut room, 447)
            }
        }
    }
}
`
	runAttempts(t, source, "0\n", 0, "R0509:22:5")
	runAttempts(t, strings.Replace(source, "room(448)", "room(447)", 1), "", 101, "R0503:52:29")
}

func TestAttemptZeroRoom(t *testing.T) {
	const src = `fn run(xs: mut []u8) -> i64 {
    return xs.len
}

fn main() {
    arena a(8) {
        let pad: []u8 = alloc_zeroed(mut a, 1)
        var z: [0]u8 = zeroed()
        let r = attempt(mut a, run(mut z))
        let rest: []u8 = alloc_zeroed(mut a, 7)
    }
}
`
	runAttempts(t, src, "", 0)
	runAttempts(t, strings.Replace(src, "a(8)", "a(7)", 1), "", 101, "R0503:9:17")
}

// 32.4 and 34.5. The inner discard raises the generation floor even
// when the outer discard sees only the original slots.
func TestAttemptHandles(t *testing.T) {
	runAttempts(t, `fn replace(p: mut Pool[u8], h: Handle[u8], used: bool) -> Result[i64, Handle[u8]] {
    if used {
        let old = remove(mut p, h)
    }
    let next = insert(mut p, 2)
    return Err(next)
}

fn nested(p: mut Pool[u8], h: Handle[u8], used: bool) -> Result[i64, Handle[u8]] {
    arena scratch(64) {
        match attempt(mut scratch, replace(mut p, h, used)) {
            Ok(v) {
                return v
            }
            Err(stop) {
                return Ok(stop.code)
            }
        }
    }
}

fn main() {
    arena a(512) {
        for i in 0..3 {
            var p: Pool[u8] = alloc_pool(mut a, 1)
            var h: Handle[u8] = zeroed()
            if i > 0 {
                h = insert(mut p, 1)
                if i == 1 {
                    let v = remove(mut p, h)
                }
            }
            var s: Saves[Pool[u8]] = alloc_saves(mut a, p, 1)
            save(mut s, 0, p)
            var prior: Handle[u8] = zeroed()
            for j in 0..3 {
                match attempt(mut a, nested(mut p, h, i == 2)) {
                    Ok(result) {
                        match result {
                            Err(old) {
                                assert(not (prior == old))
                                prior = old
                                match get(p, old) {
                                    Some(v) {
                                        assert(false)
                                    }
                                    None {}
                                }
                            }
                            Ok(code) {
                                print(code)
                            }
                        }
                    }
                    Err(stop) {
                        print(stop.code)
                    }
                }
                restore(mut p, s, 0)
            }
            if i == 2 {
                assert(handle_at(p, 0) == h)
                let v = remove(mut p, h)
            }
            let last = insert(mut p, 7)
            print(last == prior)
        }
    }
}
`, "false\nfalse\nfalse\n", 0)
}

// 32.7, 34.5. Start next to both limits instead of executing billions
// of insertions. Neither outer rollback nor recovery resets the floor.
func TestAttemptLimits(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "limits.c")
	_, path := buildProgram(t, attemptExample3, "--emit-c", file)
	code, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	const harness = `
#undef main
CHD_DEFINE_POOL(trial_pool, uint8_t, CHD_POOL_ASSIGN)

static _Noreturn void test_full_snapshot(const chd_arena *arena, const void *args) {
    chd_arena_stop(arena, 2 * CHD_ARENA_BUDGET, 9, 5);
}

static void check_limits(void) {
    chd_arena a = {malloc(512), 512, 0};
    if (!a.base) abort();
    trial_pool p = trial_pool_alloc(&a, 2, 1, 1);
    const chd_saved_pool desc = {0, 1};
    const chd_world w = {sizeof p, 1, &desc};
    a.used = chd_align_up(a.used, 8);
    chd_snapshot outer = {a, &a, NULL, NULL, CHD_COPY};
    chd_snapshot_world(&outer, &p, &w);
    chd_snapshot inner = {outer.cursor, &outer.cursor, NULL, NULL, CHD_COPY};
    chd_snapshot_world(&inner, &p, &w);
    p.low = UINT32_MAX - 1;
    uint8_t x = 9;
    if (trial_pool_insert(&p, &x, 1, 1).gen != UINT32_MAX - 1) abort();
    inner.cursor = outer.cursor;
    inner.phase = CHD_DISCARD;
    chd_snapshot_world(&inner, &p, &w);
    outer.cursor = a;
    outer.phase = CHD_DISCARD;
    chd_snapshot_world(&outer, &p, &w);
    if (p.low != UINT32_MAX || p.fresh || p.len) abort();

    jmp_buf here;
    chd_handler = &here;
    if (_setjmp(here) == 0) {
        trial_pool_insert(&p, &x, 7, 3);
        abort();
    }
    if (chd_caught != 506) abort();
    chd_pools_made = UINT32_MAX;
    const int64_t used = a.used;
    if (_setjmp(here) == 0) {
        trial_pool_alloc(&a, 1, 8, 4);
        abort();
    }
    if (chd_caught != 507 || a.used != used) abort();

    // The largest end of a part, 2^31, is no negative number.
    chd_arena exhausted = {a.base, CHD_ARENA_BUDGET, CHD_ARENA_BUDGET};
    chd_snapshot full = {exhausted, &exhausted, NULL, test_full_snapshot, CHD_COPY};
    if (_setjmp(here) == 0) {
        chd_room(&full, CHD_ARENA_BUDGET);
        abort();
    }
    if (chd_caught != 503) abort();
    chd_handler = NULL;
    free(a.base);
}

int main(void) {
    check_limits();
    return 0;
}
`
	testFile(t, file, "#define main chd_test_program\n"+string(code)+harness, 0600)
	for _, sanitize := range []bool{false, true} {
		exe := filepath.Join(dir, "instrumented")
		var stderr bytes.Buffer
		if _, err := interrupts(nil).compileC(compilerName(), file, exe, sanitize, &stderr); err != nil {
			t.Fatalf("%v: %s", err, &stderr)
		}
		out, err := exec.Command(exe).CombinedOutput()
		if err != nil || string(out) != "stop[R0506] "+path+":7:3: pool generations exhausted\nstop[R0507] "+path+":8:4: no pool id left\nstop[R0503] "+path+":9:5: allocation needs 1073741824 bytes, 0 bytes remain\n" {
			t.Fatalf("%v: %s", err, out)
		}
	}
}

// 10.10, 34.5. A caught stop does not return the last pool ID.
func TestAttemptDoesNotReusePoolID(t *testing.T) {
	const source = `fn stop_after_pool(a: mut Arena) -> i64 {
    var p: Pool[u8] = alloc_pool(mut a, 1)
    assert(false)
    return p.rows.len
}

fn main() {
    arena storage(24) {
        arena scratch(8) {
            let r = attempt(mut scratch, stop_after_pool(mut storage))
            var p: Pool[u8] = alloc_pool(mut storage, 1)
            print(p.rows.len)
        }
    }
}
`
	dir := t.TempDir()
	file := filepath.Join(dir, "pool-id.c")
	_, path := buildProgram(t, source, "--emit-c", file)
	code, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	before, after, ok := strings.Cut(string(code), "static uint32_t chd_pools_made;")
	if !ok {
		t.Fatal("missing pool counter")
	}
	testFile(t, file, before+"static uint32_t chd_pools_made = UINT32_MAX - 1;"+after, 0600)
	exe := filepath.Join(dir, "instrumented")
	var stderr bytes.Buffer
	if _, err := interrupts(nil).compileC(compilerName(), file, exe, true, &stderr); err != nil {
		t.Fatalf("%v: %s", err, &stderr)
	}
	out, err := exec.Command(exe).CombinedOutput()
	want := "stop[R0301] " + path + ":3:5: assertion failed\n" +
		"stop[R0507] " + path + ":11:31: no pool id left\n"
	checkExit(t, err, 101)
	if string(out) != want {
		t.Fatalf("output = %q, want %q", out, want)
	}
}

// 11.8, 34.9. The three reports plus 16 bytes each fit exactly.
func TestAttemptReports(t *testing.T) {
	const a = "chd_attempt_2_chdu_run"
	frames := cgen.StackFrames{Symbols: map[string]cgen.Frame{
		a:          {Kind: cgen.FrameAttempt, Report: cgen.ExactReport, Owner: "chdu_run"},
		"chdu_run": {Kind: cgen.FrameUser, Limit: 400, Report: cgen.ExactReport},
	}}
	file := filepath.Join(t.TempDir(), "usage.su")
	const own = "a.c:1:chdu_run\t128\tstatic\n"
	const exact = "a.c:2:" + a + "\t128\tstatic\n"
	const part = "a.c:3:" + a + ".cold\t96\tdynamic,bounded\n"
	for _, tc := range []struct {
		report string
		pass   bool
	}{
		{own + exact + part, true}, {own + part, false}, {exact + part, false}, {own + exact + part + part, false},
		{own + strings.Replace(exact, "static", "dynamic", 1), false},
	} {
		testFile(t, file, tc.report, 0600)
		failures, err := checkStackReports(frames, "a.c", file)
		if err != nil || (len(failures) == 0) != tc.pass || len(failures) > 0 && failures[0].name != "chdu_run" {
			t.Fatalf("%q: %v %v", tc.report, failures, err)
		}
	}
}

// The first compilation inlines the helpers of a snapshot with the flags of a
// real build, which lower Clang's limit for inlining.
func TestAttemptHelpersInlined(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("REAL_CC", compilerName())
	t.Setenv("CC", testFile(t, "./cc", `#!/bin/sh
set -eu
"$REAL_CC" "$@"
if [ "$1" = --version ]; then exit; fi
while [ "$1" != -o ]; do shift; done
cat "$2"*.su >> reports
`, 0700))
	path := testFile(t, "program.chi", "fn step(x: mut i64) -> i64 {\n    x += 1\n    return x\n}\n\nfn main() {\n    arena a(16) {\n        var x = 0\n        let r = attempt(mut a, step(mut x))\n        print(x)\n    }\n}\n", 0600)
	var stderr bytes.Buffer
	if code := run([]string{"build", path, "-o", "out", "--no-cache"}, &stderr); code != 0 {
		t.Fatalf("build exit %d, stderr %q", code, &stderr)
	}
	reports, err := os.ReadFile("reports")
	if err != nil || !bytes.Contains(reports, []byte(":chd_attempt_")) {
		t.Fatalf("no report of the attempt: %v\n%s", err, reports)
	}
	if line := regexp.MustCompile(`(?m)^.*:chd_(room|snapshot_part)[.\t].*$`).Find(reports); line != nil {
		t.Errorf("a helper is out of line: %s", line)
	}
}

// Rules 11.8 and 34.9. The third compilation must fit many snapshots even
// when the attempt functions are marked unoptimized.
func TestAttemptManyMutStackRetry(t *testing.T) {
	t.Parallel()
	var source, params, args strings.Builder
	for i := range 100 {
		fmt.Fprintf(&params, "    m%d: mut Map[i64, i64],\n", i)
		fmt.Fprintf(&args, "            mut m%d,\n", i)
	}
	// Eight functions, since attempts of the same one share their C (34.9).
	for i := range 8 {
		fmt.Fprintf(&source, "fn f%d(\n%s) -> i64 {\n    return 0\n}\n\n", i, &params)
	}
	fmt.Fprintf(&source, "fn go(\n    s: mut Arena,\n%s) {\n", &params)
	for i := range 8 {
		fmt.Fprintf(&source, "    let r%d = attempt(\n        mut s,\n        f%d(\n%s        ),\n    )\n", i, i, &args)
	}
	source.WriteString("}\n\nfn main() {}\n")
	program := source.String()
	for _, mode := range []string{"plain", "sanitize"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			testFile(t, filepath.Join(dir, "cc"), `#!/bin/sh
set -eu
if [ "$1" = --version ]; then exec "$REAL_CC" "$@"; fi
printf x >> calls
case "$TMPDIR" in
    */retry/retry)
        "$REAL_CC" "$@"
        while [ "$1" != -o ]; do shift; done
        report="$2.su"
        if [ ! -f "$report" ]; then report="$2-program.su"; fi
        cp "$report" final.su
        ;;
    *)
        while [ "$1" != -o ]; do source=$1; shift; done
        {
            printf 'program.c:1:chdu_go\t1000000\tstatic\n'
            for name in chdu_f0 chdu_f1 chdu_f2 chdu_f3 chdu_f4 chdu_f5 chdu_f6 chdu_f7 chdu_main $(sed -n 's/^static .* void \(chd_attempt_[0-9]*_chdu_go\)(.* {$/\1/p' "$source"); do
                printf 'program.c:1:%s\t16\tstatic\n' "$name"
            done
        } > "$2.su"
        ;;
esac
`, 0700)
			testFile(t, filepath.Join(dir, "program.chi"), program, 0600)
			flags := []string{"build", "program.chi", "-o", "out", "--no-cache"}
			if mode == "sanitize" {
				flags = append(flags, "--sanitize")
			}
			code, stderr := runIsolatedBuild(t, dir, []string{"REAL_CC=" + compilerName(), "CC=./cc"}, flags)
			report, err := os.ReadFile(filepath.Join(dir, "final.su"))
			if err != nil {
				t.Fatalf("build exit %d, stderr %q, report: %v", code, stderr, err)
			}
			requireFileContents(t, filepath.Join(dir, "calls"), "xxx")
			records := regexp.MustCompile(`(?m):(?:chdu_go|chd_attempt_[0-9]+_chdu_go)(?:\.[^\t]+)?\t([0-9]+)\t`).FindAllSubmatch(report, -1)
			if len(records) < 9 {
				t.Fatalf("missing stack reports for go or its attempts:\n%s", report)
			}
			total, largestAttempt := 0, 0
			for _, record := range records {
				size, err := strconv.Atoi(string(record[1]))
				if err != nil {
					t.Fatal(err)
				}
				total += size + 16
				if bytes.HasPrefix(record[0], []byte(":chd_attempt_")) {
					largestAttempt = max(largestAttempt, size)
				}
			}
			const limit = 76864 // Four times the cost of go in this fixture.
			t.Logf("third compilation: %d bytes including report overhead, limit %d, largest attempt frame %d bytes", total, limit, largestAttempt)
			if code != 0 || total > limit {
				t.Fatalf("build exit %d, frame total %d, stderr %q", code, total, stderr)
			}
		})
	}
}

// 32.4, 34.5. Two pools surround a value field. The saved state differs
// from the live state, and both have to survive a restore and a new save.
// Each world occupies 88 + 2 * (16 + 8) bytes, plus 32 for the Saves.
func TestAttemptWorld(t *testing.T) {
	const src = `struct World {
    first: Pool[u8]
    tick: i64
    last: Pool[u8]
}

fn change(w: mut World, s: mut Saves[World]) -> i64 {
    restore(mut w, s, 0)
    w.tick = 9
    w.first.rows[0] = 7
    w.last.rows[0] = 8
    save(mut s, 0, w)
    assert(false)
    return 0
}

fn main() {
    arena storage(256) {
        arena scratch(304) {
            var w = World{first: alloc_pool(mut storage, 1), tick: 1, last: alloc_pool(mut storage, 1)}
            let h = insert(mut w.first, 2)
            let k = insert(mut w.last, 3)
            var s: Saves[World] = alloc_saves(mut storage, w, 1)
            save(mut s, 0, w)
            w.tick = 4
            w.first.rows[0] = 5
            w.last.rows[0] = 6
            let r = attempt(mut scratch, change(mut w, mut s))
            assert(w.tick == 4 and w.first.rows[0] == 5 and w.last.rows[0] == 6)
            restore(mut w, s, 0)
            assert(w.tick == 1 and w.first.rows[0] == 2 and w.last.rows[0] == 3)
            assert(handle_at(w.first, 0) == h and handle_at(w.last, 0) == k)
        }
    }
}
`
	runAttempts(t, src, "", 0, "R0301:13:5")
	runAttempts(t, strings.Replace(src, "scratch(304)", "scratch(303)", 1), "", 101, "R0503:28:21: allocation needs 304 bytes, 303 bytes remain")
}

// 34.5, 34.9. Leaving room would itself reset both arena counters.
func TestAttemptArenaAfterStop(t *testing.T) {
	runAttempts(t, `fn stop_in(n: i64) -> i64 {
    arena x(n) {
        assert(false)
    }
    return 0
}

fn main() {
    arena room(0) {
        for i in 0..3 {
            let r = attempt(mut room, stop_in(600000000))
        }
        arena y(1000000000) {
            let pad: List[u8] = alloc_list(mut y, 999999999)
            var last: []u8 = alloc_zeroed(mut y, 1)
            last[0] = 42
            print(last[0])
        }
    }
}
`, "42\n", 0, "R0301:3:9", "R0301:3:9", "R0301:3:9")
}

// 34.3–34.5. The scalar copies fit before the final slice is checked.
func TestAttemptPartialRoom(t *testing.T) {
	t.Parallel()
	const source = `fn step(x: mut i64, y: mut i64, z: mut []u8) -> i64 {
    x += 1
    y += 1
    z[0] += 1
    print(z[0])
    return x + y
}

fn run(a: mut Arena) -> i64 {
    var x = 41
    var y = 42
    var z: [%d]u8 = filled(3)
    let r = attempt(mut a, step(mut x, mut y, mut z))
    return x + y
}

fn main() {
    arena outer(8) {
        arena work(%d) {
            var first: []u8 = alloc_filled(mut work, 1, 77)
            match attempt(mut outer, run(mut work)) {
                Ok(n) {
                    print(n)
                }
                Err(stop) {
                    print(stop.code)
                }
            }
            print(first[0])
            let reuse: []u8 = alloc_zeroed(mut work, 15)
            for i in 0..reuse.len {
                assert(reuse[i] == 0)
            }
            var v: [15]u8 = filled(9)
            let cleared = attempt(mut work, clear_bytes(mut v))
            print(v[0])
        }
    }
}

fn clear_bytes(v: mut []u8) -> i64 {
    v[0] = 0
    return v.len
}
`
	runAttempts(t, fmt.Sprintf(source, 9, 32), "503\n77\n0\n", 0, "R0503:13:13")
	runAttempts(t, fmt.Sprintf(source, 1, 32), "4\n85\n77\n0\n", 0)
	runAttempts(t, fmt.Sprintf(source, 1, 31), "503\n77\n", 101, "R0503:13:13", "R0503:35:27")
}

// 34.3. A part that does not fit is not written into the arena behind it.
// All arenas lie in one mapping, so the sanitizer would not see it.
func TestAttemptRoomLeavesNextArena(t *testing.T) {
	runAttempts(t, `fn step(x: mut i64, y: mut []u8) -> i64 {
    y[0] += 1
    x += 1
    return x
}

fn run(a: mut Arena) -> i64 {
    var x = 41
    var y: [32]u8 = filled(3)
    let r = attempt(mut a, step(mut x, mut y))
    return x
}

fn main() {
    arena outer(48) {
        arena room(16) {
            arena next(32) {
                let z: []u8 = alloc_filled(mut next, 32, 7)
                match attempt(mut outer, run(mut room)) {
                    Ok(n) {
                        print(n)
                    }
                    Err(stop) {
                        print(stop.code)
                    }
                }
                for i in 0..z.len {
                    assert(z[i] == 7)
                }
            }
        }
    }
}
`, "503\n", 0, "R0503:10:13")
}

// 34.5. A discarded phase uses up generations in every pool of a state, so a
// handle from inside it finds no later element.
func TestAttemptLowInEveryPool(t *testing.T) {
	runAttempts(t, `struct World {
    a: Pool[i64]
    b: Pool[i64]
    c: Pool[i64]
}

struct Made {
    a: Handle[i64]
    b: Handle[i64]
    c: Handle[i64]
}

fn fill(w: mut World, v: i64) -> Made {
    let a = insert(mut w.a, v)
    let b = insert(mut w.b, v + 1)
    let c = insert(mut w.c, v + 2)
    return Made{a: a, b: b, c: c}
}

fn refused(w: mut World) -> Result[i64, Made] {
    return Err(fill(mut w, 10))
}

fn show(o: Option[i64]) {
    match o {
        Some(v) {
            print(v)
        }
        None {
            print("none")
        }
    }
}

fn show_all(w: ref World, m: Made) {
    show(get(w.a, m.a))
    show(get(w.b, m.b))
    show(get(w.c, m.c))
}

fn main() {
    arena mem(1024) {
        var w = World{a: alloc_pool(mut mem, 1), b: alloc_pool(mut mem, 1), c: alloc_pool(mut mem, 1)}
        match attempt(mut mem, refused(mut w)) {
            Ok(r) {
                match r {
                    Ok(n) {
                        print(n)
                    }
                    Err(old) {
                        let made = fill(mut w, 20)
                        show_all(w, old)
                        show_all(w, made)
                    }
                }
            }
            Err(stop) {
                print(stop.code)
            }
        }
    }
}
`, "none\nnone\nnone\n20\n21\n22\n", 0)
}

// 34.5. The copy, not what the phase left, says how many rows go back.
func TestAttemptShorterPool(t *testing.T) {
	runAttempts(t, `fn shorten(p: mut Pool[i64]) -> Option[i64] {
    let h = handle_at(p, 2)
    p.rows[2] = 99
    let gone = remove(mut p, h)
    return None
}

fn main() {
    arena mem(1024) {
        var p: Pool[i64] = alloc_pool(mut mem, 3)
        for i in 1..4 {
            let h = insert(mut p, i * 10)
        }
        let r = attempt(mut mem, shorten(mut p))
        for i in 0..p.rows.len {
            print(p.rows[i])
        }
    }
}
`, "10\n20\n30\n", 0)
}

// 34.4, 34.9. The stack charge must not accumulate on normal returns.
func TestAttemptKeptStack(t *testing.T) {
	runAttempts(t, `fn big() -> i64 {
    let a: [16777216]u8 = zeroed()
    return a.len
}

fn main() {
    arena room(0) {
        for i in 0..20 {
            match attempt(mut room, big()) {
                Ok(n) {
                    assert(n == 16777216)
                }
                Err(stop) {
                    print(stop.code)
                }
            }
        }
    }
}
`, "", 0)
}

// 34.9, 37. Normal returns without a result release the charge too.
func TestAttemptVoidKeptStack(t *testing.T) {
	runAttempts(t, `fn big() {
    let a: [1048576]u8 = zeroed()
    assert(a.len == 1048576)
}

fn main() {
    arena room(0) {
        for i in 0..200 {
            match attempt(mut room, big()) {
                Ok {}
                Err(stop) {
                    print(stop.code)
                }
            }
        }
    }
}
`, "", 0)
}

// 34.3. Even without a single part to copy, round the start.
func TestAttemptNoMutRoom(t *testing.T) {
	runAttempts(t, `fn step() -> i64 {
    return 1
}

fn main() {
    arena a(7) {
        let pad: []u8 = alloc_zeroed(mut a, 1)
        let r = attempt(mut a, step())
    }
}
`, "", 101, "R0503:8:17")
}

// 34.5, 34.9. All three slots belong to the free list in the saved
// state, even though there are no rows to copy.
func TestAttemptSavedSlots(t *testing.T) {
	runAttempts(t, `fn fill(p: mut Pool[i64]) {
    for i in 0..3 {
        let h = insert(mut p, i)
    }
}

fn discard(p: mut Pool[i64], s: mut Saves[Pool[i64]]) -> Option[i64] {
    fill(mut p)
    let h = handle_at(p, 0)
    let old = remove(mut p, h)
    save(mut s, 0, p)
    return None
}

fn main() {
    arena a(512) {
        var p: Pool[i64] = alloc_pool(mut a, 3)
        var s: Saves[Pool[i64]] = alloc_saves(mut a, p, 1)
        fill(mut p)
        for i in 0..3 {
            let h = handle_at(p, 0)
            let old = remove(mut p, h)
        }
        save(mut s, 0, p)
        let r = attempt(mut a, discard(mut p, mut s))
        restore(mut p, s, 0)
        fill(mut p)
        print(p.rows.len)
    }
}
`, "3\n", 0)
}

// 34.9, 11.3 and 11.8. At the limit the exact and split reports
// fit once, and one byte more must fail the enclosing function.
func TestSharedAttemptReports(t *testing.T) {
	code, frames := translateStackSource(t, `fn f() -> i64 {
    return 1
}

fn main() {
    arena a(0) {
        let x = attempt(mut a, f())
        let y = attempt(mut a, f())
    }
}
`)
	const cost = 256 + 24 + 8 + 2*(16+16+16+8+512)
	attempts := attemptOwners(frames)
	if frames.Symbols["chdu_main"].Limit != 4*cost || len(attempts) != 1 ||
		strings.Count(code, "static const chd_attempt_site ") != 2 ||
		strings.Count(code, "_setjmp(here)") != 1 {
		t.Fatalf("main frame %v, attempts %v", frames.Symbols["chdu_main"], attempts)
	}
	for name, owner := range attempts {
		// The aligned declaration, the definition and two calls.
		if owner != "chdu_main" || strings.Count(code, name+"(") != 4 || strings.Count(code, name+"_stop(") != 1 {
			t.Fatal(name, owner)
		}
		for extra := range 2 {
			report := fmt.Sprintf("a.c:1:chdu_main\t128\tstatic\na.c:2:chdu_f\t16\tstatic\na.c:3:%s\t128\tstatic\na.c:4:%s.cold\t%d\tstatic\n",
				name, name, 4*cost-256-3*16+extra)
			file := testFile(t, filepath.Join(t.TempDir(), "usage.su"), report, 0600)
			failures, err := checkStackReports(frames, "a.c", file)
			if err != nil || len(failures) != extra || extra == 1 && failures[0].name != owner {
				t.Fatalf("extra %d: %v %v", extra, failures, err)
			}
		}
	}
}

func attemptOwners(frames cgen.StackFrames) map[string]string {
	attempts := make(map[string]string)
	for name, frame := range frames.Symbols {
		if frame.Kind == cgen.FrameAttempt {
			attempts[name] = frame.Owner
		}
	}
	return attempts
}

// 34.9 and 24.9. Each pair here has exactly one source attempt.
func TestSeparateAttemptPairs(t *testing.T) {
	const f = `fn f() -> i64 {
    return 1
}

`
	for _, tc := range []struct{ name, defs, calls string }{
		{"targets", f + "fn g() -> i64 {\n    return 2\n}\n\n", "let x = attempt(mut a, f())\n        let y = attempt(mut a, g())"},
		{"owners", f + "fn run(a: mut Arena) {\n    let x = attempt(mut a, f())\n}\n\n", "run(mut a)\n        let y = attempt(mut a, f())"},
		{"target uses", "fn g[T](v: T) -> i64 {\n    return 1\n}\n\n", "let x = attempt(mut a, g(1))\n        let y = attempt(mut a, g(true))"},
		{"owner uses", f + "fn run[T](a: mut Arena, v: T) {\n    let x = attempt(mut a, f())\n}\n\n", "run(mut a, 1)\n        run(mut a, true)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, frames := translateStackSource(t, tc.defs+"fn main() {\n    arena a(0) {\n        "+tc.calls+"\n    }\n}\n")
			attempts := attemptOwners(frames)
			if len(attempts) != 2 || strings.Count(code, "_setjmp(here)") != 2 || strings.Contains(code, "chd_attempt_site") {
				t.Fatal(attempts)
			}
			for name := range attempts {
				// The aligned declaration, the definition and one call.
				if strings.Count(code, name+"(") != 3 {
					t.Fatal(name)
				}
			}
		})
	}
}

// 34.9, 21.9 and 11.8. A copied call is still one source attempt.
func TestSharedAttemptLoops(t *testing.T) {
	const source = `struct P {
    x: i64
    y: i64
}

fn inc(n: mut i64) -> i64 {
    n += 1
    return n
}

fn fill(ps: mut soa []P, n: i64) {
    arena a(8) {
        var count = 0
        for i in 0..n {
            ps[i].x = i
            let x = attempt(mut a, inc(mut count))
            let y = attempt(mut a, inc(mut count))
        }
        print(count)
    }
}

fn main() {
    var ps: soa [2]P = zeroed()
    fill(mut ps, 2)
}
`
	versions, exit, output := buildThirdTime(t, source, []string{"chdu_fill"})
	if exit != 0 || output != "4\n" {
		t.Fatal(exit, output)
	}
	for i, code := range versions {
		copies := []int{2, 2, 1}[i]
		mark := ""
		if i == 2 {
			mark = "CHD_STACK_UNOPTIMIZED "
		}
		if loopCopies(t, code, "chdu_fill") != copies || strings.Count(code, "_setjmp(here)") != 1 ||
			strings.Count(code, "\n"+mark+"static __attribute__((used)) __attribute__((noinline)) void chd_attempt_") != 1 ||
			strings.Count(code, "static const chd_attempt_site ") != 2*copies {
			t.Errorf("compilation %d: wrong loops, sites or helper marks", i+1)
		}
	}
	single, frames := translateStackSource(t, strings.Replace(source, "            let y = attempt(mut a, inc(mut count))\n", "", 1))
	attempts := attemptOwners(frames)
	if loopCopies(t, single, "chdu_fill") != 2 || len(attempts) != 1 || strings.Contains(single, "chd_attempt_site") {
		t.Fatal(attempts)
	}
	for name := range attempts {
		// The aligned declaration, the definition and two copies of the call.
		if strings.Count(single, name+"(") != 4 {
			t.Fatal(name)
		}
	}
}

// 34.3, 34.4 and 34.9. Two frames fit. The third call either fails
// reservation outside its handler or exceeds the budget inside it.
func TestSharedAttemptReentry(t *testing.T) {
	t.Chdir(t.TempDir())
	testFile(t, "nested.chi", `fn code(r: Result[i64, Stop]) -> i64 {
    match r {
        Ok(v) {
            return v
        }
        Err(s) {
            return s.code
        }
    }
}

pub fn dive(n: mut i64, room: i64, second: bool) -> i64 {
    let pad: [12000000]u8 = zeroed()
    n += 1
    arena a(select(n == 1, 8, room)) {
        if n == 1 or second {
            let r = attempt(mut a, dive(mut n, room, second))
            return code(r)
        }
        let first_site = attempt(
            mut a,
            dive(mut n, room, second),
        )
        return code(first_site)
    }
}
`, 0600)
	testFile(t, "main.chi", `import nested

fn main() {
    for i in 7..9 {
        var n = 0
        print(nested.dive(mut n, i, false))
        print(n)
        n = 0
        print(nested.dive(mut n, i, true))
        print(n)
    }
}
`, 0600)
	var diag bytes.Buffer
	if exit := run([]string{"build", "--no-cache", "main.chi", "-o", "out", "--emit-c", "out.c"}, &diag); exit != 0 {
		t.Fatal(exit, diag.String())
	}
	code, err := os.ReadFile("out.c")
	if err != nil || bytes.Count(code, []byte("_setjmp(here)")) != 1 {
		t.Fatal("expected one recursive helper", err)
	}
	cmd := exec.Command("./out")
	cmd.Stderr = &diag
	out, err := cmd.Output()
	const want = `stop[R0503] nested.chi:20:26: allocation needs 8 bytes, 7 bytes remain
stop[R0503] nested.chi:17:21: allocation needs 8 bytes, 7 bytes remain
stop[R0401] nested.chi:22:13: stack budget exceeded
stop[R0401] nested.chi:17:36: stack budget exceeded
`
	if err != nil || string(out) != "503\n1\n503\n1\n401\n2\n401\n2\n" || diag.String() != want {
		t.Fatalf("%v stdout %q stderr %s", err, out, &diag)
	}
}

// 34.3 and 34.9. The room is computed again for the message, from the
// arguments, which a function without parameters does not have.
func TestSharedAttemptRoom(t *testing.T) {
	for _, tc := range []struct{ name, source, stop string }{
		{"arguments", `fn size(l: mut List[i64]) -> i64 {
    return l.len
}

fn main() {
    arena b(80) {
        var l: List[i64] = alloc_list(mut b, 10)
        arena a(100) {
            let x = attempt(mut a, size(mut l))
            let y = attempt(mut a, size(mut l))
        }
    }
}
`, ":9:21: allocation needs 104 bytes, 100 bytes remain\n"},
		{"none", `fn step() -> i64 {
    return 1
}

fn main() {
    arena a(7) {
        let pad: []u8 = alloc_zeroed(mut a, 1)
        let r = attempt(mut a, step())
        let s = attempt(mut a, step())
    }
}
`, ":8:17: allocation needs 7 bytes, 6 bytes remain\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exe, path := buildProgram(t, tc.source)
			out, err := exec.Command(exe).CombinedOutput()
			if err == nil || string(out) != "stop[R0503] "+path+tc.stop {
				t.Fatalf("%v: %s", err, out)
			}
		})
	}
}

// 34.9. Qualified names distinguish two otherwise identical signatures.
func TestSeparateAttemptModules(t *testing.T) {
	t.Chdir(t.TempDir())
	for i, name := range []string{"left", "right"} {
		testFile(t, name+".chi", fmt.Sprintf("pub fn f() -> i64 {\n    print(%d)\n    return 0\n}\n", i), 0600)
	}
	testFile(t, "main.chi", `import left
import right

fn main() {
    arena a(0) {
        let x = attempt(mut a, left.f())
        let y = attempt(mut a, right.f())
    }
}
`, 0600)
	var diag bytes.Buffer
	if exit := run([]string{"build", "--no-cache", "main.chi", "-o", "out", "--emit-c", "out.c"}, &diag); exit != 0 {
		t.Fatal(exit, diag.String())
	}
	code, err := os.ReadFile("out.c")
	if err != nil || bytes.Count(code, []byte("_setjmp(here)")) != 2 {
		t.Fatal("expected two module helpers", err)
	}
	if out, err := exec.Command("./out").CombinedOutput(); err != nil || string(out) != "0\n1\n" {
		t.Fatal(err, string(out))
	}
}

// 34.3, 34.9 and 35.8. After the first attempt returns, a failed
// reservation for the second goes through the export. It can be called again.
func TestSharedAttemptExport(t *testing.T) {
	bin := testCLI(t)
	t.Chdir(t.TempDir())
	testFile(t, "lib.chi", `export "demo_start"

fn inc(n: mut i64) -> i64 {
    n += 1
    return n
}

export "demo_call" fn run(room: i64) -> i64 {
    var n = 0
    arena a(8) {
        let x = attempt(mut a, inc(mut n))
    }
    arena b(room) {
        let y = attempt(mut b, inc(mut n))
    }
    return n
}
`, 0600)
	var diag bytes.Buffer
	if exit := run([]string{"build", "--library", "--no-cache", "lib.chi", "--emit-c", "lib.c"}, &diag); exit != 0 {
		t.Fatal(exit, diag.String())
	}
	code, err := os.ReadFile("lib.c")
	if err != nil || bytes.Count(code, []byte("_setjmp(here)")) != 1 {
		t.Fatal("expected one export helper", err)
	}
	header, err := testCommand(t, bin, "check", "--c-header", "lib.chi").Output()
	if err != nil {
		t.Fatal(err)
	}
	testFile(t, "lib.h", string(header), 0600)
	testFile(t, "host.c", `#include "lib.h"
#include <assert.h>
#include <stddef.h>

int main(void) {
    _Alignas(16) unsigned char work[128];
    int64_t result = -1;
    assert(demo_start(work, sizeof work, 1048576) == 0);
    assert(demo_call(7, &result) == 503 && result == -1);
    assert(demo_call(8, &result) == 0 && result == 2);
    return 0;
}
`, 0600)
	if out, err := exec.Command("clang", "-std=c11", "host.c", "lib.o", "-lm", "-o", "host").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if out, err := exec.Command("./host").CombinedOutput(); err != nil || string(out) != "stop[R0503] lib.chi:14:17: allocation needs 8 bytes, 7 bytes remain\n" {
		t.Fatal(err, string(out))
	}
}
