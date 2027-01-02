package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const parallelProbe = `fn tick() {}

fn main() {
    arena a(64) {
        var xs: []i64 = alloc_zeroed(mut a, 2)
        parallel p in parts(xs.len, 1) {
            tick()
        }
    }
    print(42)
}
`

func TestParallelSanitizers(t *testing.T) {
	t.Setenv("CHIDOLI_THREADS", "4")
	t.Setenv("CHIDOLI_PARTS", "mixed")
	checked, _ := buildProgram(t, parallelProbe, "--sanitize")
	parallelCase{stdout: "42\n"}.check(t, testCommand(t, checked))
	address := compileParallelC(t, parallelCSource(t, parallelProbe), "address")
	parallelCase{stdout: "42\n"}.check(t, testCommand(t, address))
}

func parallelCSource(t *testing.T, source string) string {
	t.Helper()
	cFile := filepath.Join(t.TempDir(), "program.c")
	buildProgram(t, source, "--emit-c", cFile)
	code, err := os.ReadFile(cFile)
	if err != nil {
		t.Fatal(err)
	}
	return string(code)
}

func replaceParallelC(t *testing.T, code, old, replacement string) string {
	t.Helper()
	if strings.Count(code, old) != 1 {
		t.Fatalf("expected exactly one occurrence of %q in emitted C", old)
	}
	return strings.Replace(code, old, replacement, 1)
}

func compileParallelC(t *testing.T, code, sanitizer string) string {
	t.Helper()
	dir := t.TempDir()
	cFile, exe := filepath.Join(dir, "probe.c"), filepath.Join(dir, "probe")
	testFile(t, cFile, code, 0600)
	flags := parallelCFlags(t, sanitizer)
	parallelCase{}.check(t, testCommand(t, compilerName(), append(flags, cFile, "-lm", "-o", exe)...))
	return exe
}

func TestParallelThreadSettings(t *testing.T) {
	code := parallelCSource(t, parallelProbe)
	code = replaceParallelC(t, code, "    chd_pool_start();", `    chd_pool_start();
    dprintf(STDOUT_FILENO, "%d %d\n", chd_thread_count(), chd_worker_count + 1);`)
	exe := compileParallelC(t, code, "")
	run := func(value string) (int, int) {
		t.Helper()
		cmd := testCommand(t, exe)
		cmd.Env = append(os.Environ(), "CHIDOLI_THREADS="+value)
		out, err := cmd.CombinedOutput()
		var requested, started int
		if err != nil {
			t.Fatalf("threads %q: %v: %s", value, err, out)
		}
		if _, err := fmt.Sscanf(string(out), "%d %d\n42\n", &requested, &started); err != nil ||
			started < 1 || started > requested || requested > 64 ||
			string(out) != fmt.Sprintf("%d %d\n42\n", requested, started) {
			t.Fatalf("threads %q: unexpected output %q (%v)", value, out, err)
		}
		return requested, started
	}
	fallback, _ := run("")
	for _, value := range []string{
		"0", "00", "01", "064", "65", "99", "100", "18446744073709551616",
		"+2", "-2", " 2", "2 ", "\t2", "2\n", "two", "2x", "2.0", "２", "\xff",
	} {
		if got, _ := run(value); got != fallback {
			t.Errorf("threads %q = %d, want default %d", value, got, fallback)
		}
	}
	for _, count := range []int{1, 2, 9, 10, 63, 64} {
		if got, _ := run(fmt.Sprint(count)); got != count {
			t.Errorf("threads %d = %d", count, got)
		}
	}
}

func TestParallelPartOrder(t *testing.T) {
	source := strings.Replace(parallelProbe, "alloc_zeroed(mut a, 2)", "alloc_zeroed(mut a, 5)", 1)
	code := parallelCSource(t, source)
	code = replaceParallelC(t, code, "        chd_part_stop stop = chd_run_part(job->site, &args);",
		"        dprintf(STDOUT_FILENO, \"%\" PRId64 \"\\n\", index);\n        chd_part_stop stop = chd_run_part(job->site, &args);")
	exe := compileParallelC(t, code, "")
	t.Setenv("CHIDOLI_THREADS", "1")
	for _, tc := range []struct{ order, indices string }{
		{"", "0\n1\n2\n3\n4\n"},
		{"reverse", "4\n3\n2\n1\n0\n"},
		{"mixed", "4\n0\n3\n1\n2\n"},
		{"reverse ", "0\n1\n2\n3\n4\n"},
	} {
		t.Setenv("CHIDOLI_PARTS", tc.order)
		parallelCase{stdout: tc.indices + "42\n"}.check(t, testCommand(t, exe))
	}
}

func TestParallelRefusedWorker(t *testing.T) {
	code := parallelCSource(t, parallelProbe)
	code = replaceParallelC(t, code, "static bool chd_start_worker(", `static int test_creates, test_unmaps;
static int test_unmap(void *mapping, size_t size) {
    ++test_unmaps;
    return munmap(mapping, size);
}
static int test_create(pthread_t *thread, const pthread_attr_t *attr, void *(*fn)(void *), void *arg) {
    if (++test_creates == 2) return EAGAIN;
    return pthread_create(thread, attr, fn, arg);
}
static bool chd_start_worker(`)
	code = replaceParallelC(t, code, "static void chd_release_worker(", "static int test_unmap(void *, size_t);\n\nstatic void chd_release_worker(")
	code = replaceParallelC(t, code, "munmap(worker->mapping, worker->mapping_size);",
		"test_unmap(worker->mapping, worker->mapping_size);")
	code = replaceParallelC(t, code, "pthread_create(&worker->thread, &attr, chd_worker_main, worker);",
		"test_create(&worker->thread, &attr, chd_worker_main, worker);")
	code = replaceParallelC(t, code, "    chd_pool_start();", `    chd_pool_start();
    if (test_creates != 2 || chd_worker_count != 1 || test_unmaps != 1) abort();`)
	code = replaceParallelC(t, code, "    chd_pool_finish();", `    chd_pool_finish();
    if (test_unmaps != 2) abort();`)
	exe := compileParallelC(t, code, "")
	t.Setenv("CHIDOLI_THREADS", "4")
	parallelCase{stdout: "42\n"}.check(t, testCommand(t, exe))
}

func TestParallelFatalWorker(t *testing.T) {
	code := parallelCSource(t, parallelProbe)
	for _, fault := range []struct {
		name, probe string
		want        parallelCase
	}{
		{"guard", "(void)*(volatile unsigned char *)worker->mapping;", parallelCase{exit: 3, stderr: []string{"internal error: stack overflow"}}},
		{"arena", `long page = sysconf(_SC_PAGESIZE);
            if (page <= 0 || mprotect(chd_region, (size_t)page, PROT_NONE) != 0) abort();
            (void)*(volatile unsigned char *)chd_region;`, parallelCase{exit: 104}},
	} {
		t.Run(fault.name, func(t *testing.T) {
			probe := replaceParallelC(t, code, "            chd_work(chd_active_job, true, &worker->result);",
				"            "+fault.probe+"\n            abort();")
			// Leave the caller waiting for the fatal fault from the selected worker.
			probe = replaceParallelC(t, probe, "    chd_work(&job, workers != 0, &first);",
				"    if (workers != 1) abort();\n    for (;;) pause();")
			exe := compileParallelC(t, probe, "")
			t.Setenv("CHIDOLI_THREADS", "2")
			fault.want.check(t, testCommand(t, exe))
		})
	}
}

func TestParallelStress(t *testing.T) {
	const source = `extern "test_pause" fn pause_between(i: i64)

fn add(slot: mut i64, delta: i64) {
    slot += delta
}

fn main() {
    var many: [17]i64 = zeroed()
    var few: [2]i64 = zeroed()
    for i in 0..50000 {
        pause_between(i)
        parallel p in parts(17, 1) {
            add(mut many[p.index], p.index + 1)
        }
        parallel p in parts(2, 1) {
            add(mut few[p.index], p.index + 3)
        }
    }
    for i in 0..many.len {
        assert(many[i] == 50000 * (i + 1))
    }
    for i in 0..few.len {
        assert(few[i] == 50000 * (i + 3))
    }
    parallel p in parts(1, 1) {
        add(mut few[p.index], 1)
    }
    assert(few[0] == 150001)
}
`
	const pauseC = `#define _POSIX_C_SOURCE 200809L
#include <stdint.h>
#include <stdlib.h>
#include <time.h>

void test_pause(int64_t i) {
    if (i % 256 != 0) return;
    const char *pause = getenv("CHIDOLI_TEST_PAUSE");
    if (!pause || pause[0] != '1') return;
    const struct timespec idle = {.tv_nsec = 2000000};
    nanosleep(&idle, NULL);
}
`
	link := testFile(t, filepath.Join(t.TempDir(), "pause.c"), pauseC, 0600)
	exe, _ := buildProgram(t, source, "--link", link)
	for _, threads := range []string{"2", "4", "8"} {
		for _, paused := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/paused=%t", threads, paused), func(t *testing.T) {
				t.Setenv("CHIDOLI_THREADS", threads)
				t.Setenv("CHIDOLI_PARTS", "mixed")
				if paused {
					t.Setenv("CHIDOLI_TEST_PAUSE", "1")
				} else {
					t.Setenv("CHIDOLI_TEST_PAUSE", "0")
				}
				parallelCase{}.check(t, testCommand(t, exe))
			})
		}
	}
}

func TestParallelEveryPartStops(t *testing.T) {
	const source = `fn stop_each(index: i64) {
    if index == 0 {
        assert(false)
    }
    let zero = index - index
    let unused = index / zero
}

fn main() {
    parallel p in parts(1024, 1) {
        stop_each(p.index)
    }
}
`
	code := parallelCSource(t, source)
	code = replaceParallelC(t, code, "static _Noreturn __attribute__((noinline)) void chd_stop(",
		"static _Atomic unsigned test_stops;\n\nstatic _Noreturn __attribute__((noinline)) void chd_stop(")
	code = replaceParallelC(t, code, "    if (chd_run.jump) {", `    if (chd_run.jump) {
        atomic_fetch_add_explicit(&test_stops, 1, memory_order_relaxed);`)
	code = replaceParallelC(t, code, "    if (first.stop.code) chd_stop(", `    if (atomic_load(&test_stops) != 1024) abort();
    if (first.stop.code) chd_stop(`)
	exe := compileParallelC(t, code, "")
	t.Setenv("CHIDOLI_THREADS", "8")
	for _, order := range []string{"", "reverse", "mixed"} {
		t.Setenv("CHIDOLI_PARTS", order)
		parallelCase{exit: 101, stderr: []string{"stop[R0301]"}}.check(t, testCommand(t, exe))
	}
}
