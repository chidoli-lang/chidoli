package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/cgen"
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

// 39.9 and 11.8. Charge inlined calls without calling anything in the loop.
func TestParallelCallFreeLoop(t *testing.T) {
	const source = `fn add(x: f64, y: f64) -> f64 {
    return x + y
}

fn scale(x: f64, factor: f64) -> f64 {
    return x * factor
}

fn step(ps: mut []f64, vs: ref []f64) {
    for i in 0..ps.len {
        ps[i] = add(ps[i], scale(vs[i], 0.5))
    }
}

fn main() {
    var ps: [128]f64 = filled(2.0)
    let vs: [128]f64 = filled(4.0)
    parallel p in parts(ps.len, 32) {
        step(mut ps[p], vs[p])
    }
    print(ps[127])
}
`
	code, frames := translateStackSource(t, source)
	for _, name := range []string{"chdu_add", "chdu_scale"} {
		if !frames.Inline[name] {
			t.Fatalf("%s is missing from the inline compilation", name)
		}
	}
	var marked bytes.Buffer
	if err := cgen.WriteInline(strings.NewReader(code), &marked, frames.Inline); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cFile := testFile(t, filepath.Join(dir, "loop.c"), marked.String(), 0600)
	asm := filepath.Join(dir, "loop.s")
	flags := append(parallelCFlags(t, ""), "-S", cFile, "-o", asm)
	if out, err := testCommand(t, compilerName(), flags...).CombinedOutput(); err != nil {
		t.Fatalf("compile assembly: %v\n%s", err, out)
	}
	data, err := os.ReadFile(asm)
	if err != nil {
		t.Fatal(err)
	}
	header := regexp.MustCompile(`(?m)^_?chdu_step:[^\n]*\n`).FindIndex(data)
	if header == nil {
		t.Fatal("missing assembly for step")
	}
	body, _, ok := strings.Cut(string(data[header[1]:]), ".cfi_endproc")
	if !ok {
		t.Fatal("missing end of step")
	}
	label := regexp.MustCompile(`^\s*([.$\w]+):`)
	branch := regexp.MustCompile(`^\s*(?:b(?:\.\w+)?|cbn?z|tbn?z|j\w+)\s+(?:.*,\s*)?([.$\w]+)`)
	call := regexp.MustCompile(`^\s*(?:bl|blr|blraa|blrab|callq?|calll)\s+`)
	lines := strings.Split(body, "\n")
	labels := make(map[string]int)
	loops := 0
	for i, line := range lines {
		if m := label.FindStringSubmatch(line); m != nil {
			labels[m[1]] = i
		}
		if m := branch.FindStringSubmatch(line); m != nil {
			if start, found := labels[m[1]]; found && start < i {
				loops++
				for _, instruction := range lines[start:i] {
					if call.MatchString(instruction) {
						t.Errorf("call inside loop in step: %s", instruction)
					}
				}
			}
		}
	}
	if loops == 0 {
		t.Fatalf("no loop found in step:\n%s", body)
	}
}

// 11.8. The unoptimized retry must not spill one stack slot per charge.
func TestParallelUnoptimizedCallCharges(t *testing.T) {
	source := "fn tick() {}\n\nfn work() {\n" + strings.Repeat("    tick()\n", 512) + `}

fn main() {
    parallel p in parts(4, 1) {
        work()
    }
}
`
	code, frames := translateStackSource(t, source)
	dir := t.TempDir()
	first := testFile(t, filepath.Join(dir, "first.c"), code, 0600)
	retry := filepath.Join(dir, "retry.c")
	if err := writeStackRetry(first, retry, frames, map[string]bool{"chdu_work": true}); err != nil {
		t.Fatal(err)
	}
	flags := append(parallelCFlags(t, ""), "-c", retry, "-o", filepath.Join(dir, "retry.o"))
	if out, err := testCommand(t, compilerName(), flags...).CombinedOutput(); err != nil {
		t.Fatalf("compile unoptimized retry: %v\n%s", err, out)
	}
	failures, err := checkStackReports(frames, retry, filepath.Join(dir, "retry.su"))
	if err != nil || len(failures) != 0 {
		t.Fatalf("unoptimized stack reports: %v, %v", failures, err)
	}
}

func TestParallelSanitizers(t *testing.T) {
	t.Setenv("CHIDOLI_THREADS", "4")
	t.Setenv("CHIDOLI_PARTS", "mixed")
	checked, _ := buildProgram(t, parallelProbe, "--sanitize")
	parallelCase{stdout: "42\n"}.check(t, testCommand(t, checked))
	address := compileParallelC(t, parallelCSource(t, parallelProbe), "address")
	parallelCase{stdout: "42\n"}.check(t, testCommand(t, address))
}

// 39.9. The caller must acquire the worker's writes before reading the pieces.
func TestParallelThreadSanitizer(t *testing.T) {
	t.Setenv("CHIDOLI_THREADS", "4")
	t.Setenv("CHIDOLI_PARTS", "mixed")
	t.Setenv("TSAN_OPTIONS", "halt_on_error=1:exitcode=66:atexit_sleep_ms=0")
	dir := t.TempDir()
	empty := testFile(t, filepath.Join(dir, "empty.c"), "int main(void) { return 0; }\n", 0600)
	exe := filepath.Join(dir, "empty")
	flags := parallelCFlags(t, "thread")
	unavailable := func(format string, args ...any) {
		t.Helper()
		if os.Getenv("GITHUB_ACTIONS") == "true" {
			t.Fatalf(format, args...)
		}
		t.Skipf(format, args...)
	}
	if out, err := testCommand(t, compilerName(), append(flags, empty, "-o", exe)...).CombinedOutput(); err != nil {
		unavailable("cannot build an empty program with ThreadSanitizer: %v\n%s", err, out)
	}
	if out, err := testCommand(t, exe).CombinedOutput(); err != nil {
		unavailable("cannot start an empty program with ThreadSanitizer: %v\n%s", err, out)
	}

	const source = `fn update(out: mut []i64, xs: ref []i64) {
    for i in 0..out.len {
        out[i] = xs[i] + 1
    }
}

fn stop_one(out: mut []i64, index: i64) {
    out[0] = 99
    assert(index != 2)
}

fn fail(out: mut [16]i64) {
    parallel p in parts(out.len, 2) {
        stop_one(mut out[p], p.index)
    }
}

fn main() {
    var xs: [16]i64 = zeroed()
    var out: [16]i64 = zeroed()
    parallel p in parts(xs.len, 4) {
        update(mut out[p], xs[p])
    }
    for i in 0..16 {
        assert(out[i] == 1)
    }
    for i in 0..2048 {
        parallel p in parts(out.len, 2) {
            update(mut xs[p], out[p])
        }
        parallel p in parts(xs.len, 2) {
            update(mut out[p], xs[p])
        }
    }
    arena a(4096) {
        match attempt(mut a, fail(mut out)) {
            Ok {
                assert(false)
            }
            Err(stop) {
                assert(stop.code == 301)
            }
        }
    }
    for i in 0..out.len {
        assert(out[i] == 4097)
    }
    print(out[0])
}
`
	code := parallelCSource(t, source)
	// For the four-part statement, give each participant one ticket before
	// anyone can finish. The relaxed rendezvous orders no accesses to pieces.
	code = replaceParallelC(t, code, "    chd_job job = {site, captures, n, size, count, 0};",
		"    if (count == 4 && workers != 3) abort();\n    chd_job job = {site, captures, n, size, count, 0};")
	code = replaceParallelC(t, code, "static void chd_work(", "static _Atomic unsigned test_participants;\n\nstatic void chd_work(")
	code = replaceParallelC(t, code, "        if (ticket >= (uint64_t)job->count) return;", `        if (job->count == 4 && step == 0) {
            atomic_fetch_add_explicit(&test_participants, 1, memory_order_relaxed);
            while (atomic_load_explicit(&test_participants, memory_order_relaxed) != 4) chd_pause_cpu();
        }
        if (ticket >= (uint64_t)job->count) return;`)
	// Exercise the direct IDLE handoff, away from the sleep and wake paths
	// that can also publish the worker's writes.
	code = replaceParallelC(t, code, "} else if (++spins == CHD_IDLE_SPINS) {",
		"} else if (++spins >= CHD_IDLE_SPINS && atomic_load_explicit(&test_participants, memory_order_relaxed) != 4) {")
	code = replaceParallelC(t, code, "        chd_finish_work(worker);", `        if (count == 4) {
            while (atomic_load_explicit(&worker->state, memory_order_relaxed) != CHD_IDLE) chd_pause_cpu();
        }
        chd_finish_work(worker);`)
	code = replaceParallelC(t, code, "    if (workers != 0) chd_active_job = NULL;", `    if (workers != 0) chd_active_job = NULL;
    if (count == 4) atomic_store_explicit(&test_participants, 0, memory_order_relaxed);`)
	probe := compileParallelCWithFlags(t, code, flags)
	parallelCase{stdout: "4097\n", stderr: []string{"stop[R0301]"}}.check(t, testCommand(t, probe))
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
	return compileParallelCWithFlags(t, code, parallelCFlags(t, sanitizer))
}

func compileParallelCWithFlags(t *testing.T, code string, flags []string) string {
	t.Helper()
	dir := t.TempDir()
	cFile, exe := filepath.Join(dir, "probe.c"), filepath.Join(dir, "probe")
	testFile(t, cFile, code, 0600)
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
	if want := parallelPhysicalCores(t); fallback != want {
		t.Errorf("default thread count = %d, want %d", fallback, want)
	}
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

func parallelPhysicalCores(t *testing.T) int {
	t.Helper()
	switch runtime.GOOS {
	case "darwin":
		out, err := testCommand(t, "/usr/sbin/sysctl", "-n", "hw.physicalcpu").Output()
		if err != nil {
			t.Fatal(err)
		}
		cores, err := strconv.Atoi(strings.TrimSpace(string(out)))
		if err != nil || cores < 1 {
			t.Fatalf("invalid physical core count %q", out)
		}
		return min(cores, 64)
	case "linux":
		cpus, err := filepath.Glob("/sys/devices/system/cpu/cpu[0-9]*")
		if err != nil {
			t.Fatal(err)
		}
		groups := make(map[string]bool)
		for _, cpu := range cpus {
			if _, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(cpu), "cpu")); err != nil {
				continue
			}
			siblings, err := os.ReadFile(filepath.Join(cpu, "topology", "thread_siblings_list"))
			if err != nil {
				online, _ := os.ReadFile(filepath.Join(cpu, "online"))
				if strings.TrimSpace(string(online)) == "0" {
					continue
				}
				return 1 // Unknown topology.
			}
			group := strings.TrimSpace(string(siblings))
			if group == "" {
				return 1
			}
			groups[group] = true
			if len(groups) == 64 {
				return 64
			}
		}
		return max(1, len(groups))
	default:
		return 1
	}
}

// 39.9. Inspect the actual worker stacks and the masks on both threads.
func TestParallelWorkerStacksAndMasks(t *testing.T) {
	code := "#define _GNU_SOURCE 1\n" + parallelCSource(t, parallelProbe)
	code = replaceParallelC(t, code, "    if (!ready) return NULL;", `    if (!ready) return NULL;
    sigset_t mask;
    if (pthread_sigmask(SIG_SETMASK, NULL, &mask) != 0 ||
        sigismember(&mask, SIGINT) != 1 || sigismember(&mask, SIGTERM) != 1 ||
        sigismember(&mask, SIGSEGV) != 0 || sigismember(&mask, SIGBUS) != 0 ||
        sigismember(&mask, SIGFPE) != 0) abort();
    size_t stack_size;
#ifdef __APPLE__
    stack_size = pthread_get_stacksize_np(pthread_self());
#elif defined(__linux__)
    pthread_attr_t attr;
    void *base;
    if (pthread_getattr_np(pthread_self(), &attr) != 0 ||
        pthread_attr_getstack(&attr, &base, &stack_size) != 0 ||
        pthread_attr_destroy(&attr) != 0) abort();
#endif
    stack_t signal_stack;
    if (sigaltstack(NULL, &signal_stack) != 0) abort();
#if CHD_ASAN
    // The sanitizer provides its own signal handling and uses a larger stack.
    if (stack_size != ((size_t)8 << 30) || signal_stack.ss_sp == worker->alternate) abort();
#else
    if (stack_size != ((size_t)12 << 20) || (signal_stack.ss_flags & SS_DISABLE) ||
        signal_stack.ss_sp != worker->alternate || signal_stack.ss_size != 64 * 1024) abort();
#endif`)
	code = replaceParallelC(t, code, "    chd_pool_start();", `    sigset_t saved, before, after;
    if (pthread_sigmask(SIG_SETMASK, NULL, &saved) != 0) abort();
    before = saved;
    sigaddset(&before, SIGFPE);
    sigdelset(&before, SIGINT);
    if (pthread_sigmask(SIG_SETMASK, &before, NULL) != 0) abort();
    chd_pool_start();
    if (chd_worker_count != 1 || pthread_sigmask(SIG_SETMASK, NULL, &after) != 0) abort();
    for (int sig = 1; sig < NSIG; ++sig)
        if (sigismember(&before, sig) != sigismember(&after, sig)) abort();
    if (pthread_sigmask(SIG_SETMASK, &saved, NULL) != 0) abort();`)
	t.Setenv("CHIDOLI_THREADS", "2")
	for _, sanitizer := range []string{"", "address"} {
		t.Run("sanitizer="+sanitizer, func(t *testing.T) {
			exe := compileParallelC(t, code, sanitizer)
			parallelCase{stdout: "42\n"}.check(t, testCommand(t, exe))
		})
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

func TestParallelConcurrentFatalWorkers(t *testing.T) {
	source := strings.Replace(parallelProbe, "alloc_zeroed(mut a, 2)", "alloc_zeroed(mut a, 4)", 1)
	code := parallelCSource(t, source)
	for _, tc := range []struct {
		name, action, message string
	}{
		{"overflow", "(void)test_recurse(0);", "internal error: stack overflow"},
		{"fail", `chd_fail("internal error: concurrent worker failure\n");`, "internal error: concurrent worker failure"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Count losers entering pause and threads that have written a
			// message. Keep the process alive until all three are counted.
			probe := replaceParallelC(t, code, "static atomic_flag chd_fatal", "static _Atomic unsigned test_leaving;\n\nstatic atomic_flag chd_fatal")
			probe = replaceParallelC(t, probe,
				"    if (atomic_flag_test_and_set_explicit(&chd_fatal, memory_order_relaxed))\n        for (;;) pause();",
				`    if (atomic_flag_test_and_set_explicit(&chd_fatal, memory_order_relaxed)) {
        atomic_fetch_add_explicit(&test_leaving, 1, memory_order_relaxed);
        for (;;) pause();
    }`)
			exit := "    _exit(3);"
			if tc.name == "fail" {
				exit = "    _Exit(3);"
				probe = replaceParallelC(t, probe, "static _Noreturn void chd_fail(", "static inline void chd_pause_cpu(void);\n\nstatic _Noreturn void chd_fail(")
			}
			probe = replaceParallelC(t, probe, exit, `    atomic_fetch_add_explicit(&test_leaving, 1, memory_order_relaxed);
    while (atomic_load_explicit(&test_leaving, memory_order_relaxed) != 3) chd_pause_cpu();
`+exit)
			probe = replaceParallelC(t, probe, "static void *chd_worker_main(", `static _Atomic unsigned test_arrived;

static unsigned test_overflow(unsigned depth);
static unsigned (*volatile test_recurse)(unsigned) = test_overflow;
static __attribute__((noinline)) unsigned test_overflow(unsigned depth) {
    volatile unsigned char frame[1024];
    unsigned slot = depth % sizeof frame;
    frame[slot] = 1;
    return test_recurse(depth + 1) + frame[slot];
}

static void *chd_worker_main(`)
			probe = replaceParallelC(t, probe, "            chd_work(chd_active_job, true, &worker->result);",
				`            atomic_fetch_add_explicit(&test_arrived, 1, memory_order_relaxed);
            while (atomic_load_explicit(&test_arrived, memory_order_relaxed) != 3) chd_pause_cpu();
            `+tc.action+"\n            abort();")
			probe = replaceParallelC(t, probe, "    chd_work(&job, workers != 0, &first);",
				"    if (workers != 3) abort();\n    for (;;) pause();")
			exe := compileParallelC(t, probe, "")
			t.Setenv("CHIDOLI_THREADS", "4")
			parallelCase{exit: 3, stderr: []string{tc.message}}.check(t, testCommand(t, exe))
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
