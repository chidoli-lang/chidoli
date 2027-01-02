package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestParallelChecksAndLayout(t *testing.T) {
	const source = `struct Limits {
    flag: u8
    values: [4]i64
}

fn fill(xs: mut []i64, limit: i64) {}

fn step(grid: mut [2][2]i64, i: i64, limits: ref Limits) {
    parallel p in parts(2, 1) {
        fill(mut grid[i][p], limits.values[p.index + 1])
    }
}

fn main() {
    var grid: [2][2]i64 = zeroed()
    let limits: Limits = zeroed()
    step(mut grid, 0, limits)
}
`
	const checks = "a.chi:10:22: bounds check\na.chi:10:43: bounds check\na.chi:10:52: overflow check\n"
	const layout = `a.chi:1:8: struct Limits: size 40, alignment 8, padding 7
a.chi:2:5:   field flag: offset 0, size 1
a.chi:3:5:   field values: offset 8, size 32
`
	var stdout, stderr bytes.Buffer
	opts := options{source: "a.chi", checks: true, layout: true}
	if exit := checkSource(opts, []byte(source), &stdout, &stderr); exit != 0 || stderr.Len() != 0 || stdout.String() != layout+checks {
		t.Fatalf("check exited %d, stdout %q, stderr %q; want %q", exit, &stdout, &stderr, layout+checks)
	}
	emitted := filepath.Join(t.TempDir(), "parts.c")
	buildProgram(t, source, "--emit-c", emitted)
	code, err := os.ReadFile(emitted)
	if err != nil {
		t.Fatal(err)
	}
	compareChecksWithC(t, checks, code)
	// What an order changes cannot be seen in a program without threads.
	if !bytes.Contains(code, []byte(`getenv("CHIDOLI_PARTS")`)) {
		t.Error("the program never reads the order of the parts")
	}
}

// 39.3 and 39.9. Capture repeated names in expressions and reuse a ref slice.
func TestParallelRepeatedCaptures(t *testing.T) {
	const source = `fn work(out: mut i64, a: i64, b: i64, first: ref []i64, second: ref []i64) {
    out = a * first[0] + b * second[1]
}

fn main() {
    let x = 3
    let k = 5
    var out: [4]i64 = zeroed()
    arena a(64) {
        var xs: []i64 = alloc_zeroed(mut a, 2)
        xs[0] = 7
        xs[1] = 11
        parallel p in parts(out.len, 1) {
            work(mut out[p.index], x + k, x * k - x, xs, xs)
        }
    }
    for i in 0..out.len {
        print(out[i])
    }
}
`
	t.Setenv("CHIDOLI_THREADS", "4")
	runProgram(t, source, "188\n188\n188\n188\n", "")
}

// 39.3, 26.1. Every part gets the same resource as `ref`.
func TestParallelResource(t *testing.T) {
	linkDir(t)
	const source = `resource File

extern "acquire" fn acquire(path: ref str) -> Option[File]

extern "peek" fn peek(file: ref File) -> i64

extern "release" fn release(file: move File)

fn same(file: ref File, i: i64) -> i64 {
    return i + 1
}

fn fill(out: mut i64, file: ref File, i: i64) {
    out = same(file, i)
}

fn run() -> Option[i64] {
    let file = acquire("abc")?
    defer release(move file)
    var xs: [3]i64 = zeroed()
    parallel part in parts(xs.len, 1) {
        fill(mut xs[part.index], file, part.index)
    }
    print(xs[0] + 10 * xs[1] + 100 * xs[2])
    return Some(peek(file))
}

fn main() {
    match run() {
        Some(n) {
            print(n)
        }
        None {
            print("none")
        }
    }
}
`
	testFile(t, "file.c", `#include <stdint.h>
struct File { int64_t x; };
static struct File f;
struct File *acquire(const uint8_t *p, int64_t n) {if (!n) return 0; f.x = *p; return &f;}
int64_t peek(const struct File *p) {return p->x;}
void release(struct File *p) {p->x=0;}
`, 0600)
	for _, order := range []string{"", "reverse", "mixed"} {
		t.Setenv("CHIDOLI_PARTS", order)
		runProgram(t, source, "321\n97\n", "", "--link", "file.c", "--sanitize")
	}
}

func TestParallelRecordReplay(t *testing.T) {
	bin := testCLI(t)
	t.Chdir(t.TempDir())
	const source = `fn update(x: mut i64, i: i64) {
    x += i
}

fn main() {
    print(clock_ns())
    var xs: [3]i64 = zeroed()
    parallel p in parts(xs.len, 1) {
        update(mut xs[p.index], p.index)
    }
    print(xs[2])
    print(clock_ns())
}
`
	t.Setenv("CHIDOLI_PARTS", "reverse")
	t.Setenv("CHIDOLI_THREADS", "2")
	recordRun(t, bin, source, 0, "0\n2\n1000\n", "", "--virtual-clock", "--record", "r")
	requireFileContents(t, "r", header(source)+"clock 0\nclock 1000\n")
	t.Setenv("CHIDOLI_PARTS", "mixed")
	t.Setenv("CHIDOLI_THREADS", "4")
	recordRun(t, bin, source, 0, "0\n2\n1000\n", "", "--replay", "r")
}

func TestParallelColumnArraysDebug(t *testing.T) {
	const source = `struct Row {
    tag: u8
    values: [2]i64
}

fn sum(out: mut i64, values: ref [][2]i64) {
    for i in 0..values.len {
        out += values[i][1]
    }
}

fn tally(rows: ref soa []Row) {
    var totals: [2]i64 = zeroed()
    parallel p in parts(rows.len, 2) {
        sum(mut totals[p.index], rows.values[p])
    }
    print(totals[0])
    print(totals[1])
}

fn main() {
    arena a(512) {
        let rows: soa []Row = alloc_filled(mut a, 3, Row{tag: 0, values: [4, 7]})
        tally(rows)
    }
}
`
	dir := t.TempDir()
	cFile, exe := filepath.Join(dir, "debug.c"), filepath.Join(dir, "debug")
	optimized, path := buildProgram(t, source, "--emit-c", cFile)
	checkProgramRun(t, optimized, path, "14\n7\n", "")
	args := []string{"-std=c11", "-O0", "-g", "-fwrapv", "-fno-strict-aliasing", "-ffp-contract=off",
		"-fno-optimize-sibling-calls", "-pthread", cFile, "-lm", "-o", exe}
	if runtime.GOOS == "darwin" {
		args = append(args, "-Wl,-stack_size,0x14800000")
	}
	if out, err := testCommand(t, compilerName(), args...).CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("compile debug C: %v\n%s", err, out)
	}
	checkProgramRun(t, exe, path, "14\n7\n", "")
}

func TestParallelLibrary(t *testing.T) {
	bin := testCLI(t)
	t.Chdir(t.TempDir())
	testFile(t, "parts.chi", `export "demo_start"

fn fill(xs: mut []i64, first: i64) {
    xs[0] = first + 1
    assert(first != 0)
}

export "demo_fill" fn fill_all(xs: mut []i64) {
    parallel part in parts(xs.len, 1024) {
        fill(mut xs[part], part.start)
    }
}

fn check_values(xs: ref []i64) {
    assert(xs[0] == 17)
}

export "demo_read" fn read_all(xs: ref []i64) {
    parallel part in parts(xs.len, 1024) {
        check_values(xs[part])
    }
}

fn try_all(room: mut Arena, xs: mut []i64) -> i64 {
    match attempt(mut room, fill_all(mut xs)) {
        Ok {
            return 0
        }
        Err(stop) {
            return stop.code
        }
    }
}

export "demo_try" fn try_fill(xs: mut []i64) -> i64 {
    arena room(128) {
        return try_all(mut room, mut xs)
    }
}
`, 0600)
	run := func(tool string, args ...string) string {
		t.Helper()
		out, err := testCommand(t, tool, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", tool, args, err, out)
		}
		return string(out)
	}
	header := run(bin, "check", "--c-header", "parts.chi")
	// fill_all 568, try_all 880 with the attempt, and try_fill 352.
	if !strings.HasSuffix(header, "#define CHIDOLI_PARALLEL_demo_start 1800\n#endif\n") {
		t.Fatalf("header: %s", header)
	}
	testFile(t, "parts.h", header, 0600)
	if out := run(bin, "build", "--library", "parts.chi", "--emit-c", "parts.c"); out != "" {
		t.Fatalf("build wrote %q", out)
	}
	code, err := os.ReadFile("parts.c")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(code, []byte("CHIDOLI_PARTS")) {
		t.Fatal("a library reads the part-order variable")
	}
	testFile(t, "host.c", `#define _POSIX_C_SOURCE 200809L
#include "parts.h"
#include <assert.h>
#include <pthread.h>
#include <stddef.h>
#include <unistd.h>

static const int64_t fill_stack = 65536 + 4 * (568 + 1048576);
static const int64_t stack = 65536 + 4 * (CHIDOLI_PARALLEL_demo_start + 1048576);

static void *calls(void *unused) {
    (void)unused;
    static int64_t xs[2049];
    static const int64_t immutable[] = {17};
    assert(demo_start(NULL, 0, 67807) == -8);
    assert(demo_start(NULL, 0, fill_stack - 1) == 0);
    assert(demo_fill(NULL, 0) == 401);
    assert(demo_start(NULL, 0, fill_stack) == 0);
    assert(demo_fill(NULL, 0) == 0);
    assert(demo_read(immutable, 1) == 0);
    assert(demo_fill(xs, 2049) == 301);
    assert(xs[0] == 1 && xs[1024] == 1025 && xs[2048] == 2049);
    assert(demo_fill(NULL, 0) == 0);
    int64_t code = -1;
    static _Alignas(16) unsigned char memory[1024];
    assert(demo_start(memory, sizeof memory, stack) == 0);
    xs[0] = 5;
    assert(demo_try(xs, 1, &code) == 0 && code == 301 && xs[0] == 5);
    assert(demo_fill(xs, 1) == 301 && xs[0] == 1);
    assert(demo_try(NULL, 0, &code) == 0 && code == 0);
    return NULL;
}

int main(void) {
    long page = sysconf(_SC_PAGESIZE);
    assert(page > 0);
    pthread_attr_t attr;
    pthread_t thread;
    assert(pthread_attr_init(&attr) == 0);
    assert(pthread_attr_setstacksize(&attr, (size_t)((stack + page - 1) / page * page)) == 0);
    assert(pthread_attr_setguardsize(&attr, (size_t)page) == 0);
    assert(pthread_create(&thread, &attr, calls, NULL) == 0);
    assert(pthread_attr_destroy(&attr) == 0);
    assert(pthread_join(thread, NULL) == 0);
}
`, 0600)
	run(compilerName(), "-std=c11", "-Wall", "-Wextra", "-Werror", "host.c", "parts.o", "-pthread", "-lm", "-o", "host")
	t.Setenv("CHIDOLI_PARTS", "reverse")
	out := run("./host")
	// An attempt writes the stop that it catches too (34.6).
	const failed = "stop[R0301] parts.chi:5:5: assertion failed\n"
	if out != "stop[R0401] parts.chi:9:5: stack budget exceeded\n"+failed+failed+failed {
		t.Fatalf("host stops: %q", out)
	}
}
