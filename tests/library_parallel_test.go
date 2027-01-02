package tests

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/interp"
)

// parallelTranslated is set to true once the compiler translates the parallel
// statement (section 39) in libraries, including CHIDOLI_PARALLEL_<start> in
// `chidoli check --c-header` and `chidoli build --library`.
const parallelTranslated = false

const parallelSkipReason = "compiler does not translate the parallel statement (section 39) yet"

// parallelStopAnchorPrefixes maps stop codes used in libraryParallelCallCases
// to the token prefixes allowed at their reported line and column (11.2, 39.6,
// 39.7, 39.11).
var parallelStopAnchorPrefixes = map[string][]string{
	"R0102": {"/"},
	"R0201": {"store4", "["},
	"R0301": {"assert"},
	"R0401": {"parallel", "mid", "down", "leaf_over", "check_over"},
	"R0511": {"parts", "["},
}

// guardedStackHelperC is a shared C translation unit (39.12, 35.9, 35.12) that
// runs a worker on another thread whose stack is the smallest page-aligned
// stack covering `told_stack` plus the probed worker overhead, with a PROT_NONE
// guard page directly below it. Before starting the worker it fills the usable
// stack with 0xA5; after checking pthread_join it measures the high-water mark
// and verifies that actual stack consumption stayed within `told_stack`.
const guardedStackHelperC = `#define _POSIX_C_SOURCE 200809L
#define _DEFAULT_SOURCE
#ifdef __APPLE__
#define _DARWIN_C_SOURCE
#endif
#include <pthread.h>
#include <stddef.h>
#include <stdint.h>
#include <string.h>
#include <sys/mman.h>
#include <unistd.h>

#ifndef MAP_ANONYMOUS
#define MAP_ANONYMOUS MAP_ANON
#endif

struct guarded_probe_ctx {
    void *stack_base;
    size_t stack_sz;
    size_t overhead;
    int ok;
};

static void *guarded_probe_worker(void *arg) {
    volatile uint8_t anchor = 0;
    struct guarded_probe_ctx *p = (struct guarded_probe_ctx *)arg;
    uintptr_t base = (uintptr_t)p->stack_base;
    uintptr_t top = base + p->stack_sz;
    uintptr_t cur = (uintptr_t)&anchor;
    if (cur < base || cur >= top) {
        p->ok = 0;
        return NULL;
    }
    p->overhead = (size_t)(top - cur);
    p->ok = 1;
    return NULL;
}

static int probe_worker_overhead(size_t page, size_t *out_overhead) {
    static int probed = 0;
    static size_t cached = 0;
    if (probed) {
        *out_overhead = cached;
        return 1;
    }
    size_t probe_sz = (page > 65536) ? page : 65536;
    size_t total = page + probe_sz;
    void *region = mmap(NULL, total, PROT_READ | PROT_WRITE,
                        MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    if (region == MAP_FAILED) {
        return 0;
    }
    if (mprotect(region, page, PROT_NONE) != 0) {
        munmap(region, total);
        return 0;
    }
    void *stack_addr = (char *)region + page;
    pthread_attr_t attr;
    if (pthread_attr_init(&attr) != 0) {
        munmap(region, total);
        return 0;
    }
    if (pthread_attr_setstack(&attr, stack_addr, probe_sz) != 0) {
        pthread_attr_destroy(&attr);
        munmap(region, total);
        return 0;
    }
    struct guarded_probe_ctx pctx;
    pctx.stack_base = stack_addr;
    pctx.stack_sz = probe_sz;
    pctx.overhead = 0;
    pctx.ok = 0;
    pthread_t th;
    if (pthread_create(&th, &attr, guarded_probe_worker, &pctx) != 0) {
        pthread_attr_destroy(&attr);
        munmap(region, total);
        return 0;
    }
    int jrc = pthread_join(th, NULL);
    pthread_attr_destroy(&attr);
    if (jrc != 0) {
        return 0;
    }
    munmap(region, total);
    if (!pctx.ok) {
        return 0;
    }
    cached = pctx.overhead;
    probed = 1;
    *out_overhead = cached;
    return 1;
}

struct guarded_run_ctx {
    void *stack_base;
    size_t stack_sz;
    void *(*fn)(void *);
    void *arg;
    size_t entry_off;
    int ok;
};

static void *guarded_trampoline(void *arg) {
    volatile uint8_t anchor = 0;
    struct guarded_run_ctx *c = (struct guarded_run_ctx *)arg;
    uintptr_t base = (uintptr_t)c->stack_base;
    uintptr_t top = base + c->stack_sz;
    uintptr_t cur = (uintptr_t)&anchor;
    if (cur < base || cur >= top) {
        c->ok = 0;
        return NULL;
    }
    c->entry_off = (size_t)(cur - base);
    c->ok = 1;
    void *(*volatile call)(void *) = c->fn;
    (void)call(c->arg);
    return NULL;
}

static size_t measure_pattern_low(const uint8_t *base, size_t limit) {
    size_t i = 0;
    const uint64_t pat = 0xA5A5A5A5A5A5A5A5ULL;
    while (i + 8 <= limit) {
        uint64_t v = 0;
        memcpy(&v, base + i, sizeof(v));
        if (v != pat) {
            break;
        }
        i += 8;
    }
    while (i < limit && base[i] == 0xA5) {
        i++;
    }
    return i;
}

int run_on_guarded_stack(size_t told_stack, void *(*fn)(void *), void *arg) {
    long ps = sysconf(_SC_PAGESIZE);
    size_t page = (ps > 0) ? (size_t)ps : 4096;
    size_t overhead = 0;
    if (!probe_worker_overhead(page, &overhead)) {
        return 0;
    }
    size_t stack_sz = ((told_stack + overhead + 256 + page - 1) / page) * page;
    size_t total = page + stack_sz;
    void *region = mmap(NULL, total, PROT_READ | PROT_WRITE,
                        MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    if (region == MAP_FAILED) {
        return 0;
    }
    if (mprotect(region, page, PROT_NONE) != 0) {
        munmap(region, total);
        return 0;
    }
    uint8_t *stack_addr = (uint8_t *)region + page;
    memset(stack_addr, 0xA5, stack_sz);
    pthread_attr_t attr;
    if (pthread_attr_init(&attr) != 0) {
        munmap(region, total);
        return 0;
    }
    if (pthread_attr_setstack(&attr, stack_addr, stack_sz) != 0) {
        pthread_attr_destroy(&attr);
        munmap(region, total);
        return 0;
    }
    struct guarded_run_ctx rctx;
    rctx.stack_base = stack_addr;
    rctx.stack_sz = stack_sz;
    rctx.fn = fn;
    rctx.arg = arg;
    rctx.entry_off = 0;
    rctx.ok = 0;
    pthread_t th;
    if (pthread_create(&th, &attr, guarded_trampoline, &rctx) != 0) {
        pthread_attr_destroy(&attr);
        munmap(region, total);
        return 0;
    }
    int jrc = pthread_join(th, NULL);
    pthread_attr_destroy(&attr);
    if (jrc != 0) {
        return 0;
    }
    if (!rctx.ok || rctx.entry_off < told_stack) {
        munmap(region, total);
        return 0;
    }
    size_t low = measure_pattern_low(stack_addr, rctx.entry_off);
    size_t used = (low < rctx.entry_off) ? (rctx.entry_off - low) : 0;
    munmap(region, total);
    if (used == 0 || used > told_stack) {
        return 0;
    }
    return 1;
}
`

// sizedWorkerHelperC runs a driver body on a pthread with an explicitly sized
// stack (at least stack_sz bytes, or 8 GiB under CHIDOLI_SANITIZED per 35.10)
// and checks pthread_join, so drivers establish the free stack they promise
// (35.9) without relying on the main thread's default stack.
const sizedWorkerHelperC = `#define _POSIX_C_SOURCE 200809L
#include <pthread.h>
#include <stddef.h>

int run_on_sized_worker(size_t stack_sz, void *(*fn)(void *), void *arg) {
#ifdef CHIDOLI_SANITIZED
    (void)stack_sz;
    size_t eff_sz = (size_t)8 * 1024 * 1024 * 1024;
#else
    size_t eff_sz = stack_sz;
#endif
    pthread_attr_t attr;
    if (pthread_attr_init(&attr) != 0) {
        return 0;
    }
    if (pthread_attr_setstacksize(&attr, eff_sz) != 0) {
        pthread_attr_destroy(&attr);
        return 0;
    }
    pthread_t th;
    if (pthread_create(&th, &attr, fn, arg) != 0) {
        pthread_attr_destroy(&attr);
        return 0;
    }
    int jrc = pthread_join(th, NULL);
    pthread_attr_destroy(&attr);
    return jrc == 0;
}
`

type libraryParallelHeaderCase struct {
	name string
	src  string
	want string
	// wantCosts maps function names (for non-generic functions) to their
	// expected cost(f) per 11.3 and 39.7, cross-checked against interp.Check.
	wantCosts map[string]int64
}

var libraryParallelHeaderCases = []libraryParallelHeaderCase{
	{
		// Rules 39.10, 11.3, 39.7: the example of 39.10 word for word (568),
		// also an exported function that itself has the statement.
		//
		// cost(fill_all):
		//   256 (base, 11.3)
		// +  16 (param xs: mut []i64, 11.3)
		// +   8 (expr xs.len: i64; receiver xs adds 0, 11.3)
		// +   8 (expr 1024: i64, 11.3)
		// + 256 (parallel statement, 39.7)
		// +  16 (piece xs[part], 39.7)
		// +   8 (local name xs in arguments outside indices, 39.7)
		// = 568.
		name: "example_39_10",
		src: `fn fill(xs: mut []i64, first: i64) {
    for i in 0..xs.len {
        xs[i] = first + i
    }
}

export "demo_start"

export "demo_fill" fn fill_all(xs: mut []i64) {
    parallel part in parts(xs.len, 1024) {
        fill(mut xs[part], part.start)
    }
}
`,
		want: `#ifndef CHIDOLI_HEADER_demo_start
#define CHIDOLI_HEADER_demo_start
#include <stdbool.h>
#include <stdint.h>
int32_t demo_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t demo_fill(int64_t *xs, int64_t xs_len_);
#define CHIDOLI_PARALLEL_demo_start 568
#endif
`,
		wantCosts: map[string]int64{
			"fill_all": 568,
		},
	},
	{
		// Rules 39.10, 11.3, 39.7: a chain of several functions, the largest of
		// several chains, and an exported function that itself has parallel.
		//
		// cost(run_par):
		//   256 (base) + 8 (param n) + 8 (expr n) + 8 (expr 1) + 256 (parallel)
		// = 536.
		// cost(mid_small):
		//   256 (base) + 8 (param n) + 8 (arg n)
		// = 272.
		// cost(mid_big):
		//   256 (base) + 8 (param n) + 128 (let pad: [16]i64) + 128 (zeroed()) + 8 (arg n)
		// = 528.
		// cost(direct):
		//   256 (base) + 8 (param n) + 8 (expr n) + 8 (expr 1) + 256 (parallel)
		// = 536.
		// cost(short_entry):
		//   256 (base) + 8 (param n) + 8 (arg n)
		// = 272.
		// cost(long_entry):
		//   256 (base) + 8 (param n) + 8 (let a) + 8 (expr n) + 8 (arg a)
		// = 288.
		//
		// Chains:
		//   direct: 536
		//   short_entry -> mid_small -> run_par: 272 + 272 + 536 = 1080
		//   long_entry  -> mid_big   -> run_par: 288 + 528 + 536 = 1352
		// Largest = 1352.
		name: "chain_and_largest_of_several",
		src: `fn leaf(n: i64) {}

fn run_par(n: i64) {
    parallel part in parts(n, 1) {
        leaf(part.start)
    }
}

fn mid_small(n: i64) {
    run_par(n)
}

fn mid_big(n: i64) {
    let pad: [16]i64 = zeroed()
    run_par(n)
}

export "chain_start"

export "chain_direct" fn direct(n: i64) {
    parallel part in parts(n, 1) {
        leaf(part.start)
    }
}

export "chain_short" fn short_entry(n: i64) {
    mid_small(n)
}

export "chain_long" fn long_entry(n: i64) {
    let a: i64 = n
    mid_big(a)
}
`,
		want: `#ifndef CHIDOLI_HEADER_chain_start
#define CHIDOLI_HEADER_chain_start
#include <stdbool.h>
#include <stdint.h>
int32_t chain_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t chain_direct(int64_t n);
int32_t chain_short(int64_t n);
int32_t chain_long(int64_t n);
#define CHIDOLI_PARALLEL_chain_start 1352
#endif
`,
		wantCosts: map[string]int64{
			"run_par":     536,
			"mid_small":   272,
			"mid_big":     528,
			"direct":      536,
			"short_entry": 272,
			"long_entry":  288,
		},
	},
	{
		// Rules 39.10, 11.3, 39.7: exported function with parallel using a
		// piece, an element, and an extra local variable in the arguments.
		//
		// cost(both):
		//   256 (base)
		// +  16 (param xs: mut []i64)
		// +  16 (param sums: mut []i64)
		// +   8 (param bias: i64)
		// +   8 (expr xs.len)
		// +   8 (expr 4)
		// + 256 (parallel)
		// +  16 (piece xs[part])
		// +  16 (element sums[part.index])
		// +   8 (local xs in args)
		// +   8 (local sums in args)
		// +   8 (local bias in args)
		// = 624.
		name: "exported_self_piece_element_and_local",
		src: `fn work(xs: mut []i64, sum: mut i64, bias: i64) {
    var acc: i64 = bias
    for i in 0..xs.len {
        xs[i] += bias
        acc += xs[i]
    }
    sum = acc
}

export "self_start"

export "self_both" fn both(xs: mut []i64, sums: mut []i64, bias: i64) {
    parallel part in parts(xs.len, 4) {
        work(mut xs[part], mut sums[part.index], bias)
    }
}
`,
		want: `#ifndef CHIDOLI_HEADER_self_start
#define CHIDOLI_HEADER_self_start
#include <stdbool.h>
#include <stdint.h>
int32_t self_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t self_both(int64_t *xs, int64_t xs_len_, int64_t *sums, int64_t sums_len_, int64_t bias);
#define CHIDOLI_PARALLEL_self_start 624
#endif
`,
		wantCosts: map[string]int64{
			"both": 624,
		},
	},
	{
		// Rules 39.10, 11.3, 24.3, 24.6, 24.10, 39.7: a generic function used
		// with two types; each use is one function with its own cost.
		//
		// cost(work[u8]):
		//   256 (base) + 16 (param x: ref u8) + 8 (param n)
		// + 1 (let buf: u8) + 1 (copy(x): u8; operand x excluded, 11.3)
		// + 8 (expr n) + 8 (expr 1) + 256 (parallel)
		// = 554.
		// cost(work[[8]i64]):
		//   256 (base) + 16 (param x: ref [8]i64) + 8 (param n)
		// + 64 (let buf: [8]i64) + 64 (copy(x): [8]i64; operand x excluded, 11.3)
		// + 8 (expr n) + 8 (expr 1) + 256 (parallel)
		// = 680.
		// cost(call_small):
		//   256 (base) + 8 (param n) + 1 (let v: u8) + 1 (expr 0: u8)
		// + 16 (ref arg v) + 8 (arg n)
		// = 290.
		// cost(call_big):
		//   256 (base) + 8 (param n) + 64 (let v: [8]i64) + 64 (zeroed())
		// + 16 (ref arg v) + 8 (arg n)
		// = 416.
		//
		// Chains:
		//   call_small -> work[u8]:     290 + 554 = 844
		//   call_big   -> work[[8]i64]: 416 + 680 = 1096
		// Largest = 1096.
		name: "generic_two_types",
		src: `fn leaf(n: i64) {}

fn work[T](x: ref T, n: i64) {
    let buf: T = copy(x)
    parallel part in parts(n, 1) {
        leaf(part.start)
    }
}

export "gen_start"

export "gen_small" fn call_small(n: i64) {
    let v: u8 = 0
    work(v, n)
}

export "gen_big" fn call_big(n: i64) {
    let v: [8]i64 = zeroed()
    work(v, n)
}
`,
		want: `#ifndef CHIDOLI_HEADER_gen_start
#define CHIDOLI_HEADER_gen_start
#include <stdbool.h>
#include <stdint.h>
int32_t gen_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t gen_small(int64_t n);
int32_t gen_big(int64_t n);
#define CHIDOLI_PARALLEL_gen_start 1096
#endif
`,
		wantCosts: map[string]int64{
			"call_small": 290,
			"call_big":   416,
		},
	},
	{
		// Rules 39.10, 11.3, 39.7: a call that can never run still counts.
		//
		// cost(run_par) = 256 + 8 (param n) + 8 (expr n) + 8 (expr 1) + 256 (parallel) = 536.
		// cost(dead_fn) = 256 + 8 (param n) + 1 (expr false: bool) + 8 (arg n) = 273.
		// Chain: dead_fn -> run_par = 273 + 536 = 809.
		name: "dead_call_counts",
		src: `fn leaf(n: i64) {}

fn run_par(n: i64) {
    parallel part in parts(n, 1) {
        leaf(part.start)
    }
}

export "dead_start"

export "dead_fn" fn dead_fn(n: i64) {
    if false {
        run_par(n)
    }
}
`,
		want: `#ifndef CHIDOLI_HEADER_dead_start
#define CHIDOLI_HEADER_dead_start
#include <stdbool.h>
#include <stdint.h>
int32_t dead_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t dead_fn(int64_t n);
#define CHIDOLI_PARALLEL_dead_start 809
#endif
`,
		wantCosts: map[string]int64{
			"run_par": 536,
			"dead_fn": 273,
		},
	},
	{
		// Rules 39.10, 39.5, 11.3, 39.7: functions with @noalloc still count.
		//
		// cost(run_par) = 256 + 8 + 8 + 8 + 256 = 536.
		// cost(na_fn)   = 256 + 8 + 8 = 272.
		// Chain: na_fn -> run_par = 272 + 536 = 808.
		name: "noalloc_counts",
		src: `fn leaf(n: i64) {}

@noalloc
fn run_par(n: i64) {
    parallel part in parts(n, 1) {
        leaf(part.start)
    }
}

export "na_start"

@noalloc
export "na_fn" fn na_fn(n: i64) {
    run_par(n)
}
`,
		want: `#ifndef CHIDOLI_HEADER_na_start
#define CHIDOLI_HEADER_na_start
#include <stdbool.h>
#include <stdint.h>
int32_t na_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t na_fn(int64_t n);
#define CHIDOLI_PARALLEL_na_start 808
#endif
`,
		wantCosts: map[string]int64{
			"run_par": 536,
			"na_fn":   272,
		},
	},
	{
		// Rules 39.10, 11.3, 39.7: calls in the block of a parallel statement
		// are left out — so neither part_work's large frame nor its recursion
		// (circle) affects CHIDOLI_PARALLEL_blk_start.
		//
		// cost(blk_fn) = 256 + 8 (param n) + 8 (expr n) + 8 (expr 1) + 256 (parallel) = 536.
		name: "calls_in_block_left_out",
		src: `fn part_work(n: i64) {
    let big: [16]i64 = zeroed()
    if n > 0 {
        part_work(n - 1)
    }
}

export "blk_start"

export "blk_fn" fn blk_fn(n: i64) {
    parallel part in parts(n, 1) {
        part_work(part.start)
    }
}
`,
		want: `#ifndef CHIDOLI_HEADER_blk_start
#define CHIDOLI_HEADER_blk_start
#include <stdbool.h>
#include <stdint.h>
int32_t blk_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t blk_fn(int64_t n);
#define CHIDOLI_PARALLEL_blk_start 536
#endif
`,
		wantCosts: map[string]int64{
			"blk_fn": 536,
		},
	},
	{
		// Rule 39.10: no parallel statement at all -> no CHIDOLI_PARALLEL_ line.
		name: "no_parallel_no_line",
		src: `export "nopar_start"

export "nopar_fn" fn f(n: i64) -> i64 {
    return n + 1
}
`,
		want: `#ifndef CHIDOLI_HEADER_nopar_start
#define CHIDOLI_HEADER_nopar_start
#include <stdbool.h>
#include <stdint.h>
int32_t nopar_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t nopar_fn(int64_t n, int64_t *result_);
#endif
`,
		wantCosts: map[string]int64{
			"f": 256 + 8 + 8 + 8 + 8 + 8, // 296
		},
	},
	{
		// Rule 39.10: a parallel statement only in a function that no exported
		// one reaches -> no chain, so no CHIDOLI_PARALLEL_ line.
		name: "unreachable_parallel_no_line",
		src: `fn leaf(n: i64) {}

fn unused_par(n: i64) {
    parallel part in parts(n, 1) {
        leaf(part.start)
    }
}

export "unreach_start"

export "unreach_fn" fn f(n: i64) -> i64 {
    return n + 1
}
`,
		want: `#ifndef CHIDOLI_HEADER_unreach_start
#define CHIDOLI_HEADER_unreach_start
#include <stdbool.h>
#include <stdint.h>
int32_t unreach_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t unreach_fn(int64_t n, int64_t *result_);
#endif
`,
		wantCosts: map[string]int64{
			"unused_par": 536,
			"f":          296,
		},
	},
	{
		// Rule 39.10: direct recursion on a chain reaching a parallel statement
		// -> circle comment before #endif.
		name: "circle_direct",
		src: `fn leaf(n: i64) {}

fn rec(n: i64) {
    if n > 0 {
        rec(n - 1)
    } else {
        parallel part in parts(1, 1) {
            leaf(part.start)
        }
    }
}

export "cyc_start"

export "cyc_fn" fn entry(n: i64) {
    rec(n)
}
`,
		want: `#ifndef CHIDOLI_HEADER_cyc_start
#define CHIDOLI_HEADER_cyc_start
#include <stdbool.h>
#include <stdint.h>
int32_t cyc_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t cyc_fn(int64_t n);
/* CHIDOLI_PARALLEL_cyc_start: no largest value, functions call each other in a circle */
#endif
`,
	},
	{
		// Rule 39.10: mutual recursion on a chain reaching a parallel statement
		// -> circle comment before #endif.
		name: "circle_mutual",
		src: `fn leaf(n: i64) {}

fn step_a(n: i64) {
    if n > 0 {
        step_b(n - 1)
    }
}

fn step_b(n: i64) {
    if n > 0 {
        step_a(n - 1)
    } else {
        parallel part in parts(1, 1) {
            leaf(part.start)
        }
    }
}

export "mcyc_start"

export "mcyc_fn" fn entry(n: i64) {
    step_a(n)
}
`,
		want: `#ifndef CHIDOLI_HEADER_mcyc_start
#define CHIDOLI_HEADER_mcyc_start
#include <stdbool.h>
#include <stdint.h>
int32_t mcyc_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t mcyc_fn(int64_t n);
/* CHIDOLI_PARALLEL_mcyc_start: no largest value, functions call each other in a circle */
#endif
`,
	},
	{
		// Rule 39.10: f calls big (with a [512]i64 and no parallel statement)
		// and has its own parallel statement. The chain f -> big does not end
		// at a parallel statement, so big's frame (8448) must not be added.
		//
		// cost(big): 256 (base) + 4096 (let pad: [512]i64) + 4096 (zeroed()) = 8448.
		// cost(f):   256 (base) + 8 (param n) + 8 (expr n) + 8 (expr 1) + 256 (parallel) = 536.
		// Largest chain reaching parallel = 536.
		name: "calls_big_no_parallel",
		src: `fn leaf(n: i64) {}

fn big() {
    let pad: [512]i64 = zeroed()
}

export "big_start"

export "big_fn" fn f(n: i64) {
    big()
    parallel part in parts(n, 1) {
        leaf(part.start)
    }
}
`,
		want: `#ifndef CHIDOLI_HEADER_big_start
#define CHIDOLI_HEADER_big_start
#include <stdbool.h>
#include <stdint.h>
int32_t big_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t big_fn(int64_t n);
#define CHIDOLI_PARALLEL_big_start 536
#endif
`,
		wantCosts: map[string]int64{
			"big": 8448,
			"f":   536,
		},
	},
	{
		// Rule 39.10: f calls a recursive rec that has no parallel statement
		// (and reaches none), and f has its own parallel statement. Because rec
		// is not on any chain reaching a parallel statement, there is no circle
		// for CHIDOLI_PARALLEL_recnp_start.
		//
		// cost(rec): 256 (base) + 8 (param n) + 17 (n > 0) + 24 (n - 1) = 305.
		// cost(f):   256 (base) + 8 (param n) + 8 (arg n in rec(n))
		//          + 8 (expr n) + 8 (expr 1) + 256 (parallel) = 544.
		// Largest chain reaching parallel = 544.
		name: "calls_rec_no_parallel",
		src: `fn leaf(n: i64) {}

fn rec(n: i64) {
    if n > 0 {
        rec(n - 1)
    }
}

export "recnp_start"

export "recnp_fn" fn f(n: i64) {
    rec(n)
    parallel part in parts(n, 1) {
        leaf(part.start)
    }
}
`,
		want: `#ifndef CHIDOLI_HEADER_recnp_start
#define CHIDOLI_HEADER_recnp_start
#include <stdbool.h>
#include <stdint.h>
int32_t recnp_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t recnp_fn(int64_t n);
#define CHIDOLI_PARALLEL_recnp_start 544
#endif
`,
		wantCosts: map[string]int64{
			"rec": 305,
			"f":   544,
		},
	},
	{
		// Rule 39.10: f calls a (a [16]i64 and a parallel statement), then b
		// (a parallel statement), then has its own parallel statement. The
		// header must report the largest chain (f -> a = 1344), neither f alone
		// (552) nor the sum of sibling callees (552 + 792 + 536 = 1880).
		//
		// cost(a): 256 (base) + 8 (param n) + 128 (let pad) + 128 (zeroed())
		//        + 8 (expr n) + 8 (expr 1) + 256 (parallel) = 792.
		// cost(b): 256 (base) + 8 (param n) + 8 (expr n) + 8 (expr 1)
		//        + 256 (parallel) = 536.
		// cost(f): 256 (base) + 8 (param n) + 8 (arg n to a) + 8 (arg n to b)
		//        + 8 (expr n) + 8 (expr 1) + 256 (parallel) = 552.
		// Chains:
		//   f:      552
		//   f -> a: 552 + 792 = 1344
		//   f -> b: 552 + 536 = 1088
		// Largest = 1344.
		name: "calls_a_then_b_then_self",
		src: `fn leaf(n: i64) {}

fn a(n: i64) {
    let pad: [16]i64 = zeroed()
    parallel part in parts(n, 1) {
        leaf(part.start)
    }
}

fn b(n: i64) {
    parallel part in parts(n, 1) {
        leaf(part.start)
    }
}

export "ab_start"

export "ab_fn" fn f(n: i64) {
    a(n)
    b(n)
    parallel part in parts(n, 1) {
        leaf(part.start)
    }
}
`,
		want: `#ifndef CHIDOLI_HEADER_ab_start
#define CHIDOLI_HEADER_ab_start
#include <stdbool.h>
#include <stdint.h>
int32_t ab_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t ab_fn(int64_t n);
#define CHIDOLI_PARALLEL_ab_start 1344
#endif
`,
		wantCosts: map[string]int64{
			"a": 792,
			"b": 536,
			"f": 552,
		},
	},
}

// buildDeepBytesParallelCase builds the 39.12 test for `read_bytes` of the
// deepest type in a parallel part on the smallest aligned stack covering the
// told stack with a guard page below it, called from another thread than start.
//
// Depth calculation (5.6, 33.1, 35.6):
//
//	Option[i32] has depth 1; S1 { v: Option[i32] } has depth 2; ...;
//	S998 has depth 999 (Option[S998] has depth 1000); S999 has depth 1000.
//	append_bytes writes S999 (depth 1000), read_bytes reads S998 (depth 999).
//	R = 65536 + 4096 * (1000 + 2) = 4169728.
//
// cost(dp_run) (11.3, 33.2, 39.7):
//
//	256 (base) + 16 (param out: mut []i32)
//
// +  24 (arena a) + 8 (32)
// +  24 (var buf: List[u8]) + 24 (alloc_list) + 16 (mut a) + 8 (16)
// +   8 (var s: S999) + 8 (zeroed())
// +  16 (mut buf in append_bytes) + 16 (s as ref in append_bytes)
// +   8 (out.len) + 8 (1) + 256 (parallel) + 16 (element out[part.index])
// +   8 (local buf in args) + 8 (local out in args)
// = 728.
//
// Start -8 boundary (35.6): R + 4 * 728 = 4169728 + 2912 = 4172640.
// Parallel R0401 boundary (39.10): R + 4 * (728 + 1048576) = 4169728 + 4197216 = 8366944.
func buildDeepBytesParallelCase() libraryCallCase {
	var chi strings.Builder
	chi.WriteString("struct S1 {\n    v: Option[i32]\n}\n\n")
	for i := 2; i <= 999; i++ {
		fmt.Fprintf(&chi, "struct S%d {\n    v: S%d\n}\n\n", i, i-1)
	}
	// 999 structs * 4 lines = 3996 lines.
	// Line 3997: fn part_read(buf: ref []u8, dst: mut i32) {
	// Line 4010: export "dp_start"
	// Line 4012: export "dp_run" fn dp_run(out: mut []i32) {
	// Line 4017:         parallel part in parts(out.len, 1) {
	chi.WriteString(`fn part_read(buf: ref []u8, dst: mut i32) {
    var at: i64 = 0
    let r: Option[S998] = read_bytes(buf, mut at)
    match r {
        Some(v) {
            dst = i32(at)
        }
        None {
            dst = -1
        }
    }
}

export "dp_start"

export "dp_run" fn dp_run(out: mut []i32) {
    arena a(32) {
        var buf: List[u8] = alloc_list(mut a, 16)
        var s: S999 = zeroed()
        append_bytes(mut buf, s)
        parallel part in parts(out.len, 1) {
            part_read(buf, mut out[part.index])
        }
    }
}
`)
	return libraryCallCase{
		name:         "deep_read_bytes_in_part_guarded_stack_39_12",
		needsPthread: true,
		noSanitize:   true,
		libs: []librarySource{
			{
				fileName:    "deep_par.chi",
				headerName:  "deep_par.h",
				wantDefined: []string{"dp_start", "dp_run"},
				chiSrc:      chi.String(),
				handHeader: `#ifndef CHIDOLI_HEADER_dp_start
#define CHIDOLI_HEADER_dp_start
#include <stdbool.h>
#include <stdint.h>
int32_t dp_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t dp_run(int32_t *out, int64_t out_len_);
#define CHIDOLI_PARALLEL_dp_start 728
#endif
`,
			},
		},
		extraC: []cSource{
			{fileName: "guarded_stack.c", src: guardedStackHelperC},
		},
		cSrc: `#include "deep_par.h"
#include <inttypes.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>

int run_on_guarded_stack(size_t told_stack, void *(*fn)(void *), void *arg);

struct dp_ctx {
    int32_t out[4];
    int32_t rc;
};

static void *dp_worker(void *arg) {
    struct dp_ctx *c = (struct dp_ctx *)arg;
    c->rc = dp_run(c->out, 4);
    return NULL;
}

int main(void) {
    void *work = calloc(1, 64);
    if (!work) {
        return 2;
    }
    // 35.6: R = 4169728, cost(dp_run) = 728 -> min start stack = 4172640.
    // 39.10: min parallel stack = R + 4 * (728 + 1048576) = 8366944.
    int32_t rc_low = dp_start(work, 64, 4172639);
    int32_t rc_exact_start = dp_start(work, 64, 4172640);
    struct dp_ctx c_fail = {{9, 9, 9, 9}, -99};
    if (!run_on_guarded_stack(4172640, dp_worker, &c_fail)) {
        free(work);
        return 2;
    }

    int32_t rc_one_short = dp_start(work, 64, 8366943);
    struct dp_ctx c_short = {{8, 8, 8, 8}, -99};
    if (!run_on_guarded_stack(8366943, dp_worker, &c_short)) {
        free(work);
        return 2;
    }

    // Start on main thread; run dp_run on another thread with smallest aligned
    // stack covering 8366944 and a guard page below it (35.9, 39.12).
    int32_t rc_ok_start = dp_start(work, 64, 8366944);
    struct dp_ctx c_ok = {{0, 0, 0, 0}, -99};
    if (!run_on_guarded_stack(8366944, dp_worker, &c_ok)) {
        free(work);
        return 2;
    }

    printf("%d %d %d %" PRId32 " %d %d %" PRId32 " %d %d %" PRId32 " %" PRId32 " %" PRId32 " %" PRId32 "\n",
           (int)rc_low, (int)rc_exact_start, (int)c_fail.rc, c_fail.out[0],
           (int)rc_one_short, (int)c_short.rc, c_short.out[0],
           (int)rc_ok_start, (int)c_ok.rc,
           c_ok.out[0], c_ok.out[1], c_ok.out[2], c_ok.out[3]);
    free(work);
    return 0;
}
`,
		wantStdout: "-8 0 401 9 0 401 8 0 0 4 4 4 4\n",
		wantStops: []expectedError{
			{code: "R0401", line: 4017, column: 9},
			{code: "R0401", line: 4017, column: 9},
		},
		wantExit: 0,
	}
}

// buildLimitDriverC builds the shared C driver for the exact-limit cases
// (39.10, 39.12), using a single helper `try_stack` that starts the library,
// calls the exported function with both 5 elements and 0 elements on the
// guarded stack, and prints the return codes and untouched/written elements.
func buildLimitDriverC(header, startFn, callFn string, sTooLow, sMin, sOneShort, sExact int64) string {
	return fmt.Sprintf(`#include %q
#include <inttypes.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>

int run_on_guarded_stack(size_t told_stack, void *(*fn)(void *), void *arg);

struct lim_ctx {
    int64_t xs[5];
    int32_t rc_nonempty;
    int32_t rc_empty;
};

static void *lim_worker(void *arg) {
    struct lim_ctx *c = (struct lim_ctx *)arg;
    c->rc_nonempty = %s(c->xs, 5);
    c->rc_empty = %s(NULL, 0);
    return NULL;
}

static int try_stack(void *work, int64_t stack, int64_t sentinel, int show_all) {
    int32_t rc_s = %s(work, 64, stack);
    struct lim_ctx c = {{sentinel, sentinel, sentinel, sentinel, sentinel}, -99, -99};
    if (!run_on_guarded_stack((size_t)stack, lim_worker, &c)) {
        return 0;
    }
    if (show_all) {
        printf(" %%d %%d %%d %%" PRId64 " %%" PRId64 " %%" PRId64 " %%" PRId64 " %%" PRId64,
               (int)rc_s, (int)c.rc_nonempty, (int)c.rc_empty,
               c.xs[0], c.xs[1], c.xs[2], c.xs[3], c.xs[4]);
    } else {
        printf(" %%d %%d %%d %%" PRId64,
               (int)rc_s, (int)c.rc_nonempty, (int)c.rc_empty, c.xs[0]);
    }
    return 1;
}

int main(void) {
    void *work = calloc(1, 64);
    if (!work) {
        return 2;
    }
    int32_t rc_low = %s(work, 64, %d);
    printf("%%d", (int)rc_low);
    if (!try_stack(work, %d, 9, 0) ||
        !try_stack(work, %d, 8, 0) ||
        !try_stack(work, %d, 7, 1)) {
        free(work);
        return 2;
    }
    printf("\n");
    free(work);
    return 0;
}
`, header, callFn, callFn, startFn, startFn, sTooLow, sMin, sOneShort, sExact)
}

func buildLibraryParallelCallCases() []libraryCallCase {
	return []libraryCallCase{
		// Case 1 (Limits 2a): Rules 39.10, 39.6, 35.6.
		// Example of 39.10 (U = 568): stack 4,262,112 (0, also for 0 elements),
		// 4,262,111 (start 0, demo_fill 401, also for 0 elements),
		// 67,807 (start -8), and 67,808 (start 0, demo_fill 401).
		{
			name:         "limits_example_39_10",
			needsPthread: true,
			noSanitize:   true,
			libs: []librarySource{
				{
					fileName:    "demo_lim.chi",
					headerName:  "demo_lim.h",
					wantDefined: []string{"demo_start", "demo_fill"},
					chiSrc:      libraryParallelHeaderCases[0].src,
					handHeader:  libraryParallelHeaderCases[0].want,
				},
			},
			extraC: []cSource{
				{fileName: "guarded_stack.c", src: guardedStackHelperC},
			},
			cSrc:       buildLimitDriverC("demo_lim.h", "demo_start", "demo_fill", 67807, 67808, 4262111, 4262112),
			wantStdout: "-8 0 401 401 9 0 401 401 8 0 0 0 0 1 2 3 4\n",
			wantStops: []expectedError{
				{code: "R0401", line: 10, column: 5},
				{code: "R0401", line: 10, column: 5},
				{code: "R0401", line: 10, column: 5},
				{code: "R0401", line: 10, column: 5},
			},
			wantExit: 0,
		},

		// Case 2 (Limits 2b): Rules 39.10, 39.6, 35.6.
		// Longer 3-function chain: go -> mid -> run_par.
		//   cost(go)      = 256 + 16 (mut xs param) + 16 (mut xs arg) = 288.
		//   cost(mid)     = 256 + 16 (mut xs param) + 16 (mut xs arg) = 288.
		//   cost(run_par) = 256 + 16 + 8 + 8 + 256 + 16 + 8 = 568.
		//   U = 288 + 288 + 568 = 1144.
		//   Start -8 boundary: R + 4 * 288 = 65536 + 1152 = 66688 (66687 -> -8).
		//   Parallel R0401 boundary: R + 4 * (1144 + 1048576) = 4264416 (4264415 -> 401).
		{
			name:         "limits_longer_chain_39_10",
			needsPthread: true,
			noSanitize:   true,
			libs: []librarySource{
				{
					fileName:    "chain_lim.chi",
					headerName:  "chain_lim.h",
					wantDefined: []string{"lch_start", "lch_go"},
					chiSrc: `fn fill(xs: mut []i64, first: i64) {
    for i in 0..xs.len {
        xs[i] = first + i
    }
}

fn run_par(xs: mut []i64) {
    parallel part in parts(xs.len, 2) {
        fill(mut xs[part], part.start)
    }
}

fn mid(xs: mut []i64) {
    run_par(mut xs)
}

export "lch_start"

export "lch_go" fn go(xs: mut []i64) {
    mid(mut xs)
}
`,
					handHeader: `#ifndef CHIDOLI_HEADER_lch_start
#define CHIDOLI_HEADER_lch_start
#include <stdbool.h>
#include <stdint.h>
int32_t lch_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t lch_go(int64_t *xs, int64_t xs_len_);
#define CHIDOLI_PARALLEL_lch_start 1144
#endif
`,
				},
			},
			extraC: []cSource{
				{fileName: "guarded_stack.c", src: guardedStackHelperC},
			},
			cSrc:       buildLimitDriverC("chain_lim.h", "lch_start", "lch_go", 66687, 66688, 4264415, 4264416),
			wantStdout: "-8 0 401 401 9 0 401 401 8 0 0 0 0 1 2 3 4\n",
			wantStops: []expectedError{
				{code: "R0401", line: 20, column: 5},
				{code: "R0401", line: 20, column: 5},
				{code: "R0401", line: 8, column: 5},
				{code: "R0401", line: 8, column: 5},
			},
			wantExit: 0,
		},

		// Case 3 (Limits 2c): Rules 39.6, 39.10, 35.6.
		// U = 66,060,288 (fits at the 64 MiB stack budget cap) and U = 66,060,289
		// (one byte more: stops with R0401 at parallel even when stack exceeds
		// R + 4 * 67,108,864).
		//
		// cost(exact):
		//   256 (base) + 16777216 (let a) + 16777216 (zeroed)
		// + 16252664 (let b) + 16252664 (zeroed) + 8 (0) + 8 (1) + 256 (parallel)
		// = 66060288.
		// cost(over):
		//   cost(exact) + 1 (param pad: u8) = 66060289.
		{
			name:         "limits_u_max_66060288_39_10",
			needsPthread: true,
			noSanitize:   true,
			libs: []librarySource{
				{
					fileName:    "umax.chi",
					headerName:  "umax.h",
					wantDefined: []string{"umax_start", "umax_exact", "umax_over"},
					chiSrc: `fn tick() {}

export "umax_start"

export "umax_exact" fn exact() {
    let a: [4194304]i32 = zeroed()
    let b: [4063166]i32 = zeroed()
    parallel part in parts(0, 1) {
        tick()
    }
}

export "umax_over" fn over(pad: u8) {
    let a: [4194304]i32 = zeroed()
    let b: [4063166]i32 = zeroed()
    parallel part in parts(0, 1) {
        tick()
    }
}
`,
					handHeader: `#ifndef CHIDOLI_HEADER_umax_start
#define CHIDOLI_HEADER_umax_start
#include <stdbool.h>
#include <stdint.h>
int32_t umax_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t umax_exact(void);
int32_t umax_over(uint8_t pad);
#define CHIDOLI_PARALLEL_umax_start 66060289
#endif
`,
				},
			},
			extraC: []cSource{
				{fileName: "guarded_stack.c", src: guardedStackHelperC},
			},
			cSrc: `#include "umax.h"
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>

int run_on_guarded_stack(size_t told_stack, void *(*fn)(void *), void *arg);

struct umax_ctx {
    int run_over;
    int32_t rc_e;
    int32_t rc_o;
};

static void *umax_worker(void *arg) {
    struct umax_ctx *c = (struct umax_ctx *)arg;
    c->rc_e = umax_exact();
    if (c->run_over) {
        c->rc_o = umax_over(0);
    }
    return NULL;
}

int main(void) {
    void *work = calloc(1, 64);
    if (!work) {
        return 2;
    }
    // R = 65536; R + 4 * 67108864 = 268500992.
    int32_t rc_s1 = umax_start(work, 64, 268500991);
    struct umax_ctx c1 = {0, -99, -99};
    if (!run_on_guarded_stack(268500991, umax_worker, &c1)) {
        free(work);
        return 2;
    }
    int32_t rc_s2 = umax_start(work, 64, 268500992);
    struct umax_ctx c2 = {1, -99, -99};
    if (!run_on_guarded_stack(268500992, umax_worker, &c2)) {
        free(work);
        return 2;
    }
    // Larger than R + 4 * 67108864: budget is still capped at 64 MiB (35.6).
    int32_t rc_s3 = umax_start(work, 64, 268505088);
    struct umax_ctx c3 = {1, -99, -99};
    if (!run_on_guarded_stack(268505088, umax_worker, &c3)) {
        free(work);
        return 2;
    }
    printf("%d %d %d %d %d %d %d %d\n",
           (int)rc_s1, (int)c1.rc_e,
           (int)rc_s2, (int)c2.rc_e, (int)c2.rc_o,
           (int)rc_s3, (int)c3.rc_e, (int)c3.rc_o);
    free(work);
    return 0;
}
`,
			wantStdout: "0 401 0 0 401 0 0 401\n",
			wantStops: []expectedError{
				{code: "R0401", line: 8, column: 5},
				{code: "R0401", line: 16, column: 5},
				{code: "R0401", line: 16, column: 5},
			},
			wantExit: 0,
		},

		// Case 4 (Results 3): Rules 39.3, 39.6, 39.10.
		// Every kind of piece ([N]T, []T, List[T], pool.rows, map.keys,
		// map.values, soa.col) and every kind of element ([N]T, []T, List[T],
		// pool.rows, map.keys, map.values, soa struct & soa.col, str, lanes)
		// written by the parts and read by C afterwards; 0 parts, 1 part,
		// several parts, and sizes that do not divide.
		{
			name:         "results_pieces_elements_and_counts",
			needsPthread: true,
			libs: []librarySource{
				{
					fileName:   "res_par.chi",
					headerName: "res_par.h",
					wantDefined: []string{
						"rp_start", "rp_slices", "rp_arrays", "rp_open",
						"rp_world_run", "rp_world_read", "rp_map_soa",
					},
					chiSrc: `struct Dot {
    x: i64
    y: i64
}

struct Bag {
    items: Pool[i64]
    part_pool: Pool[i64]
    list: List[i64]
    part_list: List[i64]
    sl: []i64
}

fn fill_slice(dst: mut []i64, src: ref []i64, sum: mut i64, weight: i64, first: i64) {
    var acc: i64 = 0
    for i in 0..dst.len {
        let v = src[i] * weight + first + i
        dst[i] = v
        acc += v
    }
    sum = acc
}

fn fill_arr(dst: mut []i64, out_elem: mut i64, tag: u8, first: i64) {
    var acc: i64 = 0
    for i in 0..dst.len {
        dst[i] = i64(tag) + first + i
        acc += dst[i]
    }
    out_elem = acc
}

fn fill_world_pieces(rows: mut []i64, lst: mut []i64, sl: mut []i64, p_el: mut i64, l_el: mut i64, first: i64) {
    var acc: i64 = 0
    for i in 0..rows.len {
        rows[i] = first + i + 1
        lst[i] = (first + i + 1) * 10
        sl[i] = (first + i + 1) * 100
        acc += rows[i]
    }
    p_el = acc
    l_el = acc * 2
}

fn map_piece_work(ks: ref []i64, vs: mut []i64, first: i64) {
    for i in 0..ks.len {
        vs[i] = ks[i] * 3 + first + i
    }
}

fn map_elem_work(k: i64, v: mut i64) {
    v += k
}

fn soa_col_work(xs: mut []i64, ys: ref []i64, sl_xs: mut []i64, lane: f32, first: i64) {
    for i in 0..xs.len {
        xs[i] = ys[i] + first + i + i64(lane)
        sl_xs[i] = xs[i] * 2
    }
}

fn soa_elem_work(el_out: mut i64, d: Dot, lane: f32) {
    el_out = d.x + d.y + i64(lane)
}

export "rp_start"

export "rp_slices" fn rp_slices(
    dst: mut []i64,
    src: ref []i64,
    sums: mut []i64,
    weights: ref []i64,
    size: i64,
) {
    parallel part in parts(dst.len, size) {
        fill_slice(mut dst[part], src[part], mut sums[part.index], weights[part.index], part.start)
    }
}

export "rp_arrays" fn rp_arrays(arr: mut [7]i64, elems: mut [3]i64, tags: ref str) {
    parallel part in parts(7, 3) {
        fill_arr(mut arr[part], mut elems[part.index], tags[part.index], part.start)
    }
}

export "rp_open" fn rp_open(mem: mut Arena) -> Bag {
    return Bag{
        items: alloc_pool(mut mem, 7),
        part_pool: alloc_pool(mut mem, 3),
        list: alloc_list(mut mem, 7),
        part_list: alloc_list(mut mem, 3),
        sl: alloc_zeroed(mut mem, 7),
    }
}

export "rp_world_run" fn rp_world_run(b: mut Bag) {
    for i in 0..7 {
        let h = insert(mut b.items, 0)
        append(mut b.list, 0)
    }
    for i in 0..3 {
        let h = insert(mut b.part_pool, 0)
        append(mut b.part_list, 0)
    }
    parallel part in parts(7, 3) {
        fill_world_pieces(
            mut b.items.rows[part],
            mut b.list[part],
            mut b.sl[part],
            mut b.part_pool.rows[part.index],
            mut b.part_list[part.index],
            part.start,
        )
    }
}

export "rp_world_read" fn rp_world_read(b: ref Bag, out: mut [27]i64) {
    for i in 0..7 {
        out[i] = b.items.rows[i]
        out[7 + i] = b.list[i]
        out[14 + i] = b.sl[i]
    }
    for i in 0..3 {
        out[21 + i] = b.part_pool.rows[i]
        out[24 + i] = b.part_list[i]
    }
}

export "rp_map_soa" fn rp_map_soa(map_out: mut [7]i64, soa_x_out: mut [7]i64, soa_el_out: mut [3]i64) {
    arena a(2048) {
        var m: Map[i64, i64] = alloc_map(mut a, 7)
        for i in 0..7 {
            let old = put(mut m, i + 10, 0)
        }
        parallel part in parts(7, 3) {
            map_piece_work(m.keys[part], mut m.values[part], part.start)
        }
        parallel part in parts(7, 3) {
            map_elem_work(m.keys[part.index], mut m.values[part.index])
        }
        for i in 0..7 {
            map_out[i] = m.values[i]
        }

        var ps: soa [7]Dot = zeroed()
        var ps_sl: soa []Dot = alloc_zeroed(mut a, 7)
        for i in 0..7 {
            ps[i] = Dot{x: i + 1, y: (i + 1) * 10}
        }
        let lane_vals: [4]f32 = [2.0, 5.0, 9.0, 13.0]
        let lanes: f32x4 = load4(lane_vals, 0)
        parallel part in parts(7, 3) {
            soa_col_work(mut ps.x[part], ps.y[part], mut ps_sl.x[part], lanes[part.index], part.start)
        }
        parallel part in parts(7, 3) {
            soa_elem_work(mut soa_el_out[part.index], ps[part.index], lanes[part.index])
        }
        for i in 0..7 {
            soa_x_out[i] = ps[i].x + ps_sl[i].x
        }
    }
}
`,
					// CHIDOLI_PARALLEL_rp_start (11.3, 39.7):
					//   cost(rp_slices):
					//     256 (base) + 16*4 (mut/ref params) + 8 (param size)
					//   + 8 (dst.len) + 8 (size) + 256 (parallel)
					//   + 16*4 (2 pieces + 2 elements) + 8*4 (locals dst, src, sums, weights)
					//   = 696.
					//   cost(rp_arrays):
					//     256 (base) + 16*3 (mut/ref params)
					//   + 8 (7) + 8 (3) + 256 (parallel)
					//   + 16*3 (1 piece + 2 elements) + 8*3 (locals arr, elems, tags)
					//   = 648.
					//   cost(rp_world_run):
					//     256 (base) + 16 (mut b)
					//   + 2 * (8 (for i) + 8 (0) + 8 (7 or 3)
					//          + 12 (let h: Handle[i64]) + 12 (insert) + 16 (mut pool) + 8 (0)
					//          + 16 (mut list) + 8 (0))
					//   + 8 (7) + 8 (3) + 256 (parallel)
					//   + 16*5 (3 pieces + 2 elements) + 8*5 (local b five times)
					//   = 272 + 192 + 392 = 856.
					//   cost(rp_map_soa):
					//     256 (base) + 16*3 (3 mut params)                             = 304
					//   + 24 (arena a) + 8 (2048)                                      =  32
					//   + 40 (var m: Map[i64,i64], 5.11) + 40 (alloc_map) + 16 (mut a) + 8 (7) = 104
					//   + 8 (i) + 8 (0) + 8 (7) + 16 (let old: Option[i64]) + 16 (put)
					//     + 16 (mut m) + 8 (i) + 8 (10) + 8 (i+10) + 8 (0)             = 104
					//   + 8 (7) + 8 (3) + 256 (parallel) + 16*2 (2 pieces) + 8*2 (m,m) = 320
					//   + 8 (7) + 8 (3) + 256 (parallel) + 16*2 (2 elems) + 8*2 (m,m)  = 320
					//   + 8 (i) + 8 (0) + 8 (7) + 8 (idx i) + 8 (idx i) + 8 (m.values[i]) = 48
					//   + 112 (var ps: soa [7]Dot) + 112 (zeroed())                    = 224
					//   + 16 (var ps_sl: soa []Dot) + 16 (alloc_zeroed) + 16 (mut a) + 8 (7) = 56
					//   + 8 (i) + 8 (0) + 8 (7) + 8 (idx i) + 16 (Dot{...})
					//     + 8 (i) + 8 (1) + 8 (i+1)
					//     + 8 (i) + 8 (1) + 8 (i+1) + 8 (10) + 8 ((i+1)*10)            = 112
					//   + 16 (let lane_vals: [4]f32) + 16 ([...]) + 4*4 (f32 elems)
					//   + 16 (let lanes: f32x4) + 16 (load4) + 16 (ref lane_vals) + 8 (0) = 104
					//   + 8 (7) + 8 (3) + 256 (parallel) + 16*4 (3 pieces + 1 elem)
					//     + 8*4 (ps, ps, ps_sl, lanes)                                 = 368
					//   + 8 (7) + 8 (3) + 256 (parallel) + 16*3 (3 elems)
					//     + 8*3 (soa_el_out, ps, lanes)                                = 344
					//   + 8 (i) + 8 (0) + 8 (7) + 8 (idx i) + 8 (idx i) + 8 (ps[i].x)
					//     + 8 (idx i) + 8 (ps_sl[i].x) + 8 (+)                         =  72
					//   = 2512.
					//   Largest = 2512.
					handHeader: `#ifndef CHIDOLI_HEADER_rp_start
#define CHIDOLI_HEADER_rp_start
#include <stdbool.h>
#include <stdint.h>
struct Bag;
int32_t rp_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t rp_slices(int64_t *dst, int64_t dst_len_, const int64_t *src, int64_t src_len_, int64_t *sums, int64_t sums_len_, const int64_t *weights, int64_t weights_len_, int64_t size);
int32_t rp_arrays(int64_t (*arr)[7], int64_t (*elems)[3], const uint8_t *tags, int64_t tags_len_);
int32_t rp_open(void *mem, int64_t mem_len_, struct Bag **result_);
int32_t rp_world_run(struct Bag *b);
int32_t rp_world_read(const struct Bag *b, int64_t (*out)[27]);
int32_t rp_map_soa(int64_t (*map_out)[7], int64_t (*soa_x_out)[7], int64_t (*soa_el_out)[3]);
#define CHIDOLI_PARALLEL_rp_start 2512
#endif
`,
				},
			},
			extraC: []cSource{
				{fileName: "sized_worker.c", src: sizedWorkerHelperC},
			},
			cSrc: `#include "res_par.h"
#include <inttypes.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>

int run_on_sized_worker(size_t stack_sz, void *(*fn)(void *), void *arg);

struct rp_ctx {
    int rc_exit;
};

static void *rp_worker(void *arg) {
    struct rp_ctx *ctx = (struct rp_ctx *)arg;
    void *work = calloc(1, 4096);
    void *blk = calloc(1, 4096);
    if (!work || !blk) {
        free(blk);
        free(work);
        ctx->rc_exit = 2;
        return NULL;
    }
    // Worker has 6 MiB stack; promising 5 MiB (5242880) leaves ample headroom (35.9)
    // and covers 65536 + 4 * (2488 + 1048576) = 4269792.
    int32_t rc = rp_start(work, 4096, 5242880);
    printf("start:%d\n", (int)rc);

    // 0 parts: dst0 passed with length 0 stays untouched.
    int64_t dst0[2] = {99, 99};
    int64_t sums0[1] = {77};
    rc = rp_slices(dst0, 0, NULL, 0, sums0, 1, NULL, 0, 4);
    printf("p0:%d %" PRId64 " %" PRId64 "\n", (int)rc, dst0[0], sums0[0]);

    // 1 part (size > n: 1 by 4, and exact: 4 by 4).
    int64_t src1[1] = {5}, dst1[1] = {0}, sums1[1] = {0}, w1[1] = {10};
    rc = rp_slices(dst1, 1, src1, 1, sums1, 1, w1, 1, 4);
    printf("p1a:%d %" PRId64 " %" PRId64 "\n", (int)rc, dst1[0], sums1[0]);

    int64_t src4[4] = {1, 2, 3, 4}, dst4[4] = {0}, sums4[1] = {0}, w4[1] = {2};
    rc = rp_slices(dst4, 4, src4, 4, sums4, 1, w4, 1, 4);
    printf("p1b:%d %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 "\n",
           (int)rc, dst4[0], dst4[1], dst4[2], dst4[3], sums4[0]);

    // Divides evenly (6 by 2 -> 3 parts).
    int64_t src6[6] = {1, 1, 2, 2, 3, 3}, dst6[6] = {0}, sums6[3] = {0}, w6[3] = {1, 2, 3};
    rc = rp_slices(dst6, 6, src6, 6, sums6, 3, w6, 3, 2);
    printf("peven:%d %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 "\n",
           (int)rc, dst6[5], sums6[0], sums6[1], sums6[2]);

    // Does not divide (10 by 4 -> parts of 4, 4, 2).
    int64_t src10[10] = {1, 2, 3, 4, 5, 6, 7, 8, 9, 10};
    int64_t dst10[10] = {0}, sums10[3] = {0}, w10[3] = {1, 1, 1};
    rc = rp_slices(dst10, 10, src10, 10, sums10, 3, w10, 3, 4);
    printf("podd:%d %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 "\n",
           (int)rc, dst10[9], sums10[0], sums10[1], sums10[2]);

    // Fixed arrays + str element (7 by 3 -> parts of 3, 3, 1).
    int64_t arr[7] = {0}, elems[3] = {0};
    const uint8_t tags[3] = {'A', 'B', 'C'};
    rc = rp_arrays(&arr, &elems, tags, 3);
    printf("arr:%d %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 "\n",
           (int)rc, arr[0], arr[3], arr[6], elems[0], elems[1], elems[2]);

    // World: Pool.rows, List, managed slice pieces + Pool.rows, List elements.
    struct Bag *bag = NULL;
    int32_t rco = rp_open(blk, 4096, &bag);
    int32_t rcr = rp_world_run(bag);
    int64_t wout[27] = {0};
    int32_t rcrd = rp_world_read(bag, &wout);
    printf("world:%d %d %d %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 "\n",
           (int)rco, (int)rcr, (int)rcrd,
           wout[0], wout[6], wout[13], wout[20], wout[21], wout[23], wout[26]);

    // Map keys/values (piece + element), soa columns/struct + distinct lanes element.
    int64_t map_out[7] = {0}, soa_x[7] = {0}, soa_el[3] = {0};
    rc = rp_map_soa(&map_out, &soa_x, &soa_el);
    printf("mapsoa:%d %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 "\n",
           (int)rc, map_out[0], map_out[2], map_out[6], soa_x[0], soa_x[6], soa_el[0], soa_el[1], soa_el[2]);

    free(blk);
    free(work);
    ctx->rc_exit = 0;
    return NULL;
}

int main(void) {
    struct rp_ctx ctx = {2};
    if (!run_on_sized_worker((size_t)6 * 1024 * 1024, rp_worker, &ctx)) {
        return 2;
    }
    return ctx.rc_exit;
}
`,
			wantStdout: "" +
				"start:0\n" +
				"p0:0 99 77\n" +
				"p1a:0 50 50\n" +
				"p1b:0 2 5 8 11 26\n" +
				"peven:0 14 3 13 27\n" +
				"podd:0 19 16 48 36\n" +
				"arr:0 65 69 73 198 210 73\n" +
				"world:0 0 0 1 7 70 700 6 7 14\n" +
				"mapsoa:0 40 50 54 36 255 24 48 73\n",
			wantExit: 0,
		},

		// Case 5 (Stops 4): Rules 39.6, 39.10, 39.12, 35.7, 35.8, 34.4, 34.5.
		// Stops in a part:
		//   - result code and single stderr message with line and column;
		//   - lowest stopping part wins: both part 1 R0102 beating part 2 R0301
		//     and part 1 R0301 beating part 2 R0102 (not smallest code or
		//     earliest source location), plus first-part and last-part stops;
		//   - later parts still run, which C sees in what they wrote;
		//   - ordinary argument index stop (R0201) with later parts still writing;
		//   - library state after stop (35.8): mut World closed (-7), ref World
		//     stays open (0), open arena closed (work block free again), library
		//     works afterwards;
		//   - stop caught by an attempt and by nested attempts inside the
		//     exported function (returns 0, mut slice restored, mut World stays
		//     open);
		//   - runtime U distinguished from largest chain: at stack 4,263,968
		//     (U = 1032), sp_run succeeds while sp_attempt (U = 1560) catches
		//     R0401 (omitted under CHIDOLI_SANITIZED);
		//   - R0511 for n < 0, size <= 0, piece length != n, element length < parts,
		//     and R0511 reported before R0401 when stack is insufficient (39.6).
		{
			name:         "stops_in_part_and_r0511",
			needsPthread: true,
			libs: []librarySource{
				{
					fileName:   "stop_par.chi",
					headerName: "stop_par.h",
					wantDefined: []string{
						"sp_start", "sp_open", "sp_read_w", "sp_run",
						"sp_attempt", "sp_work_arena", "sp_r0511",
						"sp_arg_stop", "sp_nested_attempt",
					},
					chiSrc: `struct Box {
    p: Pool[i64]
    val: i64
}

fn part_stop(out: mut []i64, kind: i64, first: i64) {
    if kind == 1 {
        out[0] = first + 20
        let z: i64 = 0
        out[1] = 100 / z
        return
    }
    if kind == 2 {
        out[0] = first + 30
        assert(false)
        return
    }
    for i in 0..out.len {
        out[i] = first + i + 10
    }
}

fn run_step(out: mut []i64, kinds: ref []i64) {
    parallel part in parts(out.len, 2) {
        part_stop(mut out[part], kinds[part.index], part.start)
    }
}

export "sp_start"

export "sp_open" fn sp_open(mem: mut Arena, v: i64) -> Box {
    return Box{p: alloc_pool(mut mem, 1), val: v}
}

export "sp_read_w" fn sp_read_w(b: ref Box) -> i64 {
    return b.val
}

export "sp_run" fn sp_run(out: mut []i64, kinds: ref []i64, mw: mut Box, rw: ref Box) -> i64 {
    arena a(128) {
        mw.val += 1
        run_step(mut out, kinds)
        return mw.val + rw.val
    }
}

export "sp_attempt" fn sp_attempt(out: mut []i64, kinds: ref []i64, mw: mut Box) -> i64 {
    arena room(256) {
        match attempt(mut room, run_step(mut out, kinds)) {
            Ok {
                return 0
            }
            Err(stop) {
                mw.val += 10
                return stop.code
            }
        }
    }
}

export "sp_work_arena" fn sp_work_arena() -> i64 {
    arena a(256) {
        return 256
    }
}

export "sp_r0511" fn sp_r0511(xs: mut []i64, elems: mut []i64, n: i64, size: i64) {
    parallel part in parts(n, size) {
        part_stop(mut xs[part], 0, elems[part.index])
    }
}

fn write_val(dst: mut []i64, v: i64) {
    for i in 0..dst.len {
        dst[i] = v + i
    }
}

export "sp_arg_stop" fn sp_arg_stop(out: mut []i64, vals: ref []i64) {
    parallel part in parts(out.len, 2) {
        write_val(mut out[part], vals[2 - part.index])
    }
}

fn inner_attempt(out: mut []i64, kinds: ref []i64, mw: mut Box) -> i64 {
    arena inner(64) {
        mw.val += 3
        match attempt(mut inner, run_step(mut out, kinds)) {
            Ok {
                return 0
            }
            Err(stop) {
                mw.val += 100
                return stop.code
            }
        }
    }
}

export "sp_nested_attempt" fn sp_nested_attempt(out: mut []i64, kinds: ref []i64, mw: mut Box) -> i64 {
    arena outer(136) {
        match attempt(mut outer, inner_attempt(mut out, kinds, mut mw)) {
            Ok(code) {
                return code
            }
            Err(stop) {
                return -stop.code
            }
        }
    }
}
`,
					// CHIDOLI_PARALLEL_sp_start (11.3, 39.7):
					//   cost(run_step) = 608.
					//   cost(sp_run) = 424.
					//   cost(sp_attempt) = 952.
					//   cost(sp_r0511) = 624.
					//   cost(sp_arg_stop):
					//     256 + 16 (mut out) + 16 (ref vals) + 8 (out.len) + 8 (2)
					//   + 256 (parallel) + 16 (piece out[part]) + 8 (local out) + 8 (local vals)
					//   = 592.
					//   cost(inner_attempt):
					//     cost(sp_attempt) + 8 (literal 3 in mw.val += 3) = 960.
					//   cost(sp_nested_attempt):
					//     256 + 16*3 + 8 (result) + 24 (arena) + 8 (128)
					//   + 512 (attempt) + 16 (Result[i64, Stop]) + 8 (inner_attempt call: i64) + 16*4 (args)
					//   + 8 (code) + 8 (expr code) + 8 (stop) + 8 (stop.code) + 8 (-stop.code)
					//   = 984.
					//   Chains:
					//     sp_run -> run_step:                      424 + 608 = 1032
					//     sp_attempt -> run_step:                  952 + 608 = 1560
					//     sp_nested_attempt -> inner_attempt -> run_step:
					//                                        984 + 960 + 608 = 2552
					//     sp_r0511:                                             624
					//     sp_arg_stop:                                          592
					//   Largest = 2552.
					handHeader: `#ifndef CHIDOLI_HEADER_sp_start
#define CHIDOLI_HEADER_sp_start
#include <stdbool.h>
#include <stdint.h>
struct Box;
int32_t sp_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t sp_open(void *mem, int64_t mem_len_, int64_t v, struct Box **result_);
int32_t sp_read_w(const struct Box *b, int64_t *result_);
int32_t sp_run(int64_t *out, int64_t out_len_, const int64_t *kinds, int64_t kinds_len_, struct Box *mw, const struct Box *rw, int64_t *result_);
int32_t sp_attempt(int64_t *out, int64_t out_len_, const int64_t *kinds, int64_t kinds_len_, struct Box *mw, int64_t *result_);
int32_t sp_work_arena(int64_t *result_);
int32_t sp_r0511(int64_t *xs, int64_t xs_len_, int64_t *elems, int64_t elems_len_, int64_t n, int64_t size);
int32_t sp_arg_stop(int64_t *out, int64_t out_len_, const int64_t *vals, int64_t vals_len_);
int32_t sp_nested_attempt(int64_t *out, int64_t out_len_, const int64_t *kinds, int64_t kinds_len_, struct Box *mw, int64_t *result_);
#define CHIDOLI_PARALLEL_sp_start 2552
#endif
`,
				},
			},
			extraC: []cSource{
				{fileName: "sized_worker.c", src: sizedWorkerHelperC},
			},
			cSrc: `#include "stop_par.h"
#include <inttypes.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>

int run_on_sized_worker(size_t stack_sz, void *(*fn)(void *), void *arg);

struct sp_ctx {
    int rc_exit;
};

static void *sp_worker(void *arg) {
    struct sp_ctx *ctx = (struct sp_ctx *)arg;
    void *work = calloc(1, 256);
    void *blk_m = calloc(1, 256);
    void *blk_r = calloc(1, 256);
    if (!work || !blk_m || !blk_r) {
        free(blk_r);
        free(blk_m);
        free(work);
        ctx->rc_exit = 2;
        return NULL;
    }
    // Worker has 6 MiB stack; promising 5 MiB (5242880) leaves ample headroom (35.9)
    // and covers 65536 + 4 * (2544 + 1048576) = 4270016.
    int32_t rc = sp_start(work, 256, 5242880);
    struct Box *mw = NULL, *rw = NULL;
    int32_t rcm = sp_open(blk_m, 256, 5, &mw);
    int32_t rcr = sp_open(blk_r, 256, 7, &rw);
    printf("init:%d %d %d\n", (int)rc, (int)rcm, (int)rcr);

    // Uncaught stop in parts: part 0 ok, part 1 R0102, part 2 R0301, part 3 ok.
    // Lowest part (1 -> R0102) wins; parts 2 and 3 still run; result_ unchanged.
    int64_t out[8] = {999, 999, 999, 999, 999, 999, 999, 999};
    int64_t kinds[4] = {0, 1, 2, 0};
    int64_t res = 555;
    rc = sp_run(out, 8, kinds, 4, mw, rw, &res);
    printf("stop:%d %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 "\n",
           (int)rc, res, out[0], out[1], out[2], out[3], out[4], out[5], out[6], out[7]);

    // After stop (35.8): mw is closed (-7), rw stays open (0, val 7), full work block free (256).
    int64_t mv = -1, rv = -1, av = -1;
    int32_t rc_mv = sp_read_w(mw, &mv);
    int32_t rc_rv = sp_read_w(rw, &rv);
    int32_t rc_av = sp_work_arena(&av);
    printf("after:%d %d %" PRId64 " %d %" PRId64 "\n", (int)rc_mv, (int)rc_rv, rv, (int)rc_av, av);

    // Reversed stops: part 1 R0301 (line 15:9) beats part 2 R0102 (line 10:22).
    // Later division part's write out[4] == 24 is still visible to C.
    rcm = sp_open(blk_m, 256, 5, &mw);
    int64_t out_rev[8] = {999, 999, 999, 999, 999, 999, 999, 999};
    int64_t kinds_rev[4] = {0, 2, 1, 0};
    res = 555;
    rc = sp_run(out_rev, 8, kinds_rev, 4, mw, rw, &res);
    printf("stop_rev:%d %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 "\n",
           (int)rc, res, out_rev[0], out_rev[1], out_rev[2], out_rev[3], out_rev[4], out_rev[5], out_rev[6], out_rev[7]);

    // First-part stop (part 0 R0102) and last-part stop (part 3 R0301).
    rcm = sp_open(blk_m, 256, 5, &mw);
    int64_t out_first[8] = {999, 999, 999, 999, 999, 999, 999, 999};
    int64_t kinds_first[4] = {1, 0, 0, 0};
    rc = sp_run(out_first, 8, kinds_first, 4, mw, rw, &res);
    printf("stop_first:%d %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 "\n",
           (int)rc, out_first[0], out_first[1], out_first[2], out_first[7]);

    rcm = sp_open(blk_m, 256, 5, &mw);
    int64_t out_last[8] = {999, 999, 999, 999, 999, 999, 999, 999};
    int64_t kinds_last[4] = {0, 0, 0, 2};
    rc = sp_run(out_last, 8, kinds_last, 4, mw, rw, &res);
    printf("stop_last:%d %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 "\n",
           (int)rc, out_last[0], out_last[5], out_last[6], out_last[7]);

    // Ordinary argument index stop (39.3, 39.6): part 0 stops with R0201; parts 1 and 2 write.
    int64_t out_arg[6] = {99, 99, 99, 99, 99, 99};
    int64_t vals_arg[2] = {10, 20};
    rc = sp_arg_stop(out_arg, 6, vals_arg, 2);
    printf("arg_stop:%d %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 "\n",
           (int)rc, out_arg[0], out_arg[1], out_arg[2], out_arg[3], out_arg[4], out_arg[5]);

    // Reopen mw; attempt catches the same stop, restores out, leaves mw open.
    rcm = sp_open(blk_m, 256, 5, &mw);
    int64_t out2[8] = {101, 102, 103, 104, 105, 106, 107, 108};
    int64_t ares = -1;
    rc = sp_attempt(out2, 8, kinds, 4, mw, &ares);
    rc_mv = sp_read_w(mw, &mv);
    printf("attempt:%d %d %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %d %" PRId64 "\n",
           (int)rcm, (int)rc, ares, out2[0], out2[2], out2[6], (int)rc_mv, mv);

    // Nested attempt catches part stop, restores out, leaves mw open (val 15 + 3 + 100 = 118).
    int64_t out3[8] = {201, 202, 203, 204, 205, 206, 207, 208};
    int64_t nres = -1;
    rc = sp_nested_attempt(out3, 8, kinds, 4, mw, &nres);
    rc_mv = sp_read_w(mw, &mv);
    printf("nested:%d %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %d %" PRId64 "\n",
           (int)rc, nres, out3[0], out3[2], out3[6], (int)rc_mv, mv);

    // Normal call succeeds afterwards (mw.val becomes 119; 119 + 7 = 126).
    int64_t ok_kinds[4] = {0, 0, 0, 0};
    rc = sp_run(out2, 8, ok_kinds, 4, mw, rw, &res);
    printf("ok:%d %" PRId64 " %" PRId64 " %" PRId64 "\n", (int)rc, res, out2[0], out2[7]);

    // R0511 checks (39.6): n < 0, size == 0, size < 0, piece != n, elem < parts, and exact fit.
    int64_t xs4[4] = {0, 0, 0, 0};
    int64_t el2[2] = {0, 0};
    int64_t el1[1] = {0};
    int32_t r1 = sp_r0511(xs4, 4, el2, 2, -1, 2);
    int32_t r2 = sp_r0511(xs4, 4, el2, 2, 4, 0);
    int32_t r3 = sp_r0511(xs4, 4, el2, 2, 4, -2);
    int32_t r4 = sp_r0511(xs4, 3, el2, 2, 4, 2);
    int32_t r5 = sp_r0511(xs4, 4, el2, 2, 3, 2);
    int32_t r6 = sp_r0511(xs4, 1, el2, 2, 0, 2);
    int32_t r7 = sp_r0511(xs4, 4, el1, 1, 4, 2);
    int32_t r8 = sp_r0511(xs4, 4, el2, 2, 4, 2);
    printf("r0511:%d %d %d %d %d %d %d %d\n",
           (int)r1, (int)r2, (int)r3, (int)r4, (int)r5, (int)r6, (int)r7, (int)r8);

#ifndef CHIDOLI_SANITIZED
    // Runtime U vs largest chain (39.10): 65536 + 4 * (1032 + 1048576) = 4263968.
    // sp_run (U = 1032) succeeds; sp_attempt (U = 1560) catches R0401.
    int32_t rc_su = sp_start(work, 256, 4263968);
    int64_t out_u[8] = {0};
    int64_t ures = -1;
    int32_t rc_ur = sp_run(out_u, 8, ok_kinds, 4, mw, rw, &ures);
    int64_t out_ua[8] = {301, 302, 303, 304, 305, 306, 307, 308};
    int64_t uares = -1;
    int32_t rc_ua = sp_attempt(out_ua, 8, ok_kinds, 4, mw, &uares);
    printf("rt_u:%d %d %" PRId64 " %" PRId64 " %d %" PRId64 " %" PRId64 "\n",
           (int)rc_su, (int)rc_ur, ures, out_u[7], (int)rc_ua, uares, out_ua[0]);

    // Precheck order (39.6): with stack = 72000 (enough to enter sp_r0511, not
    // enough for parallel), invalid n/size/lengths must report R0511 before R0401.
    int32_t rc_so = sp_start(work, 256, 72000);
    int64_t xs_ord[4] = {42, 42, 42, 42};
    int32_t o1 = sp_r0511(xs_ord, 4, el2, 2, -1, 2);
    int32_t o2 = sp_r0511(xs_ord, 3, el2, 2, 4, 2);
    int32_t o3 = sp_r0511(xs_ord, 4, el1, 1, 4, 2);
    int32_t o4 = sp_r0511(xs_ord, 4, el2, 2, 4, 2);
    printf("order:%d %d %d %d %d %" PRId64 "\n",
           (int)rc_so, (int)o1, (int)o2, (int)o3, (int)o4, xs_ord[0]);
#endif

    free(blk_r);
    free(blk_m);
    free(work);
    ctx->rc_exit = 0;
    return NULL;
}

int main(void) {
    struct sp_ctx ctx = {2};
    if (!run_on_sized_worker((size_t)6 * 1024 * 1024, sp_worker, &ctx)) {
        return 2;
    }
    return ctx.rc_exit;
}
`,
			wantStdout: "" +
				"init:0 0 0\n" +
				"stop:102 555 10 11 22 999 34 999 16 17\n" +
				"after:-7 0 7 0 256\n" +
				"stop_rev:301 555 10 11 32 999 24 999 16 17\n" +
				"stop_first:102 20 999 12 17\n" +
				"stop_last:301 10 15 36 999\n" +
				"arg_stop:201 99 99 20 21 10 11\n" +
				"attempt:0 0 102 101 103 107 0 15\n" +
				"nested:0 102 201 203 207 0 118\n" +
				"ok:0 126 10 17\n" +
				"r0511:511 511 511 511 511 511 511 0\n" +
				"rt_u:0 0 127 17 0 401 301\n" +
				"order:0 511 511 511 401 42\n",
			sanWantStdout: "" +
				"init:0 0 0\n" +
				"stop:102 555 10 11 22 999 34 999 16 17\n" +
				"after:-7 0 7 0 256\n" +
				"stop_rev:301 555 10 11 32 999 24 999 16 17\n" +
				"stop_first:102 20 999 12 17\n" +
				"stop_last:301 10 15 36 999\n" +
				"arg_stop:201 99 99 20 21 10 11\n" +
				"attempt:0 0 102 101 103 107 0 15\n" +
				"nested:0 102 201 203 207 0 118\n" +
				"ok:0 126 10 17\n" +
				"r0511:511 511 511 511 511 511 511 0\n",
			wantStops: []expectedError{
				{code: "R0102", line: 10, column: 22},
				{code: "R0301", line: 15, column: 9},
				{code: "R0102", line: 10, column: 22},
				{code: "R0301", line: 15, column: 9},
				{code: "R0201", line: 81, column: 38},
				{code: "R0102", line: 10, column: 22},
				{code: "R0102", line: 10, column: 22},
				{code: "R0511", line: 68, column: 22},
				{code: "R0511", line: 68, column: 22},
				{code: "R0511", line: 68, column: 22},
				{code: "R0511", line: 69, column: 25},
				{code: "R0511", line: 69, column: 25},
				{code: "R0511", line: 69, column: 25},
				{code: "R0511", line: 69, column: 41},
				{code: "R0401", line: 24, column: 5},
				{code: "R0511", line: 68, column: 22},
				{code: "R0511", line: 69, column: 25},
				{code: "R0511", line: 69, column: 41},
				{code: "R0401", line: 68, column: 5},
			},
			sanWantStops: []expectedError{
				{code: "R0102", line: 10, column: 22},
				{code: "R0301", line: 15, column: 9},
				{code: "R0102", line: 10, column: 22},
				{code: "R0301", line: 15, column: 9},
				{code: "R0201", line: 81, column: 38},
				{code: "R0102", line: 10, column: 22},
				{code: "R0102", line: 10, column: 22},
				{code: "R0511", line: 68, column: 22},
				{code: "R0511", line: 68, column: 22},
				{code: "R0511", line: 68, column: 22},
				{code: "R0511", line: 69, column: 25},
				{code: "R0511", line: 69, column: 25},
				{code: "R0511", line: 69, column: 25},
				{code: "R0511", line: 69, column: 41},
			},
			wantExit: 0,
		},

		// Case 5b (Stops with store4 and defer): Rules 28.4, 7.12, 39.6, 39.10.
		// A middle part writes an element, then its store4 at a place that does
		// not fit stops with R0201 (writing no lane of the store4), its defer
		// does not run, and the last part still runs (with its own defer). C
		// inspects all elements of out and flags.
		{
			name:         "store4_stop_in_part_39_10",
			needsPthread: true,
			libs: []librarySource{
				{
					fileName:    "st4_par.chi",
					headerName:  "st4_par.h",
					wantDefined: []string{"st4_start", "st4_run"},
					chiSrc: `fn mark_defer(flag: mut i32) {
    flag = 77
}

fn part_store(xs: mut []i32, flag: mut i32, idx: i64) {
    defer mark_defer(mut flag)
    if idx == 1 {
        xs[0] = 55
        store4(mut xs, 1, filled(11))
        return
    }
    store4(mut xs, 0, filled(i32(idx + 1) * 10))
}

export "st4_start"

export "st4_run" fn st4_run(out: mut []i32, flags: mut []i32) {
    parallel part in parts(out.len, 4) {
        part_store(mut out[part], mut flags[part.index], part.index)
    }
}
`,
					// cost(st4_run) (11.3, 39.7):
					//   256 (base) + 16 (mut out) + 16 (mut flags)
					// + 8 (out.len) + 8 (4) + 256 (parallel)
					// + 16 (piece out[part]) + 16 (elem flags[part.index])
					// + 8 (local out) + 8 (local flags)
					// = 608.
					handHeader: `#ifndef CHIDOLI_HEADER_st4_start
#define CHIDOLI_HEADER_st4_start
#include <stdbool.h>
#include <stdint.h>
int32_t st4_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t st4_run(int32_t *out, int64_t out_len_, int32_t *flags, int64_t flags_len_);
#define CHIDOLI_PARALLEL_st4_start 608
#endif
`,
				},
			},
			extraC: []cSource{
				{fileName: "sized_worker.c", src: sizedWorkerHelperC},
			},
			cSrc: `#include "st4_par.h"
#include <inttypes.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>

int run_on_sized_worker(size_t stack_sz, void *(*fn)(void *), void *arg);

struct st4_ctx {
    int rc_exit;
};

static void *st4_worker(void *arg) {
    struct st4_ctx *ctx = (struct st4_ctx *)arg;
    void *work = calloc(1, 64);
    if (!work) {
        ctx->rc_exit = 2;
        return NULL;
    }
    // Worker has 6 MiB stack; promising 5 MiB (5242880) leaves ample headroom (35.9)
    // and covers 65536 + 4 * (608 + 1048576) = 4262272.
    int32_t rc_s = st4_start(work, 64, 5242880);
    int32_t out[12] = {90, 91, 92, 93, 94, 95, 96, 97, 98, 99, 100, 101};
    int32_t flags[3] = {0, 0, 0};
    int32_t rc = st4_run(out, 12, flags, 3);
    printf("%d %d", (int)rc_s, (int)rc);
    for (int i = 0; i < 12; i++) {
        printf(" %" PRId32, out[i]);
    }
    printf(" | %" PRId32 " %" PRId32 " %" PRId32 "\n", flags[0], flags[1], flags[2]);
    free(work);
    ctx->rc_exit = 0;
    return NULL;
}

int main(void) {
    struct st4_ctx ctx = {2};
    if (!run_on_sized_worker((size_t)6 * 1024 * 1024, st4_worker, &ctx)) {
        return 2;
    }
    return ctx.rc_exit;
}
`,
			wantStdout: "0 201 10 10 10 10 55 95 96 97 30 30 30 30 | 77 0 77\n",
			wantStops: []expectedError{
				{code: "R0201", line: 9, column: 9},
			},
			wantExit: 0,
		},

		// Case 6 (Thread of C 5a): Rules 35.9, 39.8, 39.10, 39.12.
		// Start on main thread; exported function with parallel called on
		// another thread with the smallest aligned stack covering 4,262,208 and
		// a PROT_NONE guard page below it, then called again on a third thread
		// confirming sequential cross-thread visibility.
		// Note (35.4, 39.8, 39.10): a library that spawns threads or reads
		// environment variables (such as CHIDOLI_THREADS or CHIDOLI_PARTS) is
		// already refused by checkObjectSymbols (35.4), which rejects
		// undefined pthread_create / getenv symbols on every library object
		// file with wantDefined != nil.
		{
			name:         "thread_guarded_stack_39_10_39_12",
			needsPthread: true,
			noSanitize:   true,
			libs: []librarySource{
				{
					fileName:    "th_par.chi",
					headerName:  "th_par.h",
					wantDefined: []string{"tp_start", "tp_open", "tp_init", "tp_step", "tp_sum"},
					chiSrc: `struct State {
    rows: Pool[i64]
    calls: i64
}

fn bump(xs: mut []i64, add: i64, first: i64) {
    for i in 0..xs.len {
        xs[i] += add + first + i
    }
}

export "tp_start"

export "tp_open" fn tp_open(mem: mut Arena) -> State {
    return State{rows: alloc_pool(mut mem, 10), calls: 0}
}

export "tp_init" fn tp_init(st: mut State) {
    for i in 0..10 {
        let h = insert(mut st.rows, 0)
    }
}

export "tp_step" fn tp_step(st: mut State, add: i64) {
    st.calls += 1
    parallel part in parts(st.rows.rows.len, 4) {
        bump(mut st.rows.rows[part], add, part.start)
    }
}

export "tp_sum" fn tp_sum(st: ref State) -> i64 {
    var total: i64 = st.calls * 1000
    for i in 0..st.rows.rows.len {
        total += st.rows.rows[i]
    }
    return total
}
`,
					// cost(tp_step):
					//   256 (base) + 16 (mut st) + 8 (param add)
					// +   8 (1 in st.calls += 1)
					// +   8 (st.rows.rows.len) + 8 (4)
					// + 256 (parallel) + 16 (piece st.rows.rows[part])
					// +   8 (local st in args) + 8 (local add in args)
					// = 592.
					// R = 65536; min parallel stack = 65536 + 4 * (592 + 1048576) = 4262208.
					handHeader: `#ifndef CHIDOLI_HEADER_tp_start
#define CHIDOLI_HEADER_tp_start
#include <stdbool.h>
#include <stdint.h>
struct State;
int32_t tp_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t tp_open(void *mem, int64_t mem_len_, struct State **result_);
int32_t tp_init(struct State *st);
int32_t tp_step(struct State *st, int64_t add);
int32_t tp_sum(const struct State *st, int64_t *result_);
#define CHIDOLI_PARALLEL_tp_start 592
#endif
`,
				},
			},
			extraC: []cSource{
				{fileName: "guarded_stack.c", src: guardedStackHelperC},
			},
			cSrc: `#include "th_par.h"
#include <inttypes.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>

int run_on_guarded_stack(size_t told_stack, void *(*fn)(void *), void *arg);

struct tp_ctx {
    struct State *st;
    int64_t add;
    int32_t rc;
};

static void *tp_worker(void *arg) {
    struct tp_ctx *c = (struct tp_ctx *)arg;
    c->rc = tp_step(c->st, c->add);
    return NULL;
}

int main(void) {
    void *work = calloc(1, 64);
    void *blk = calloc(1, 1024);
    if (!work || !blk) {
        return 2;
    }
    // Start and open on main thread with exact stack = 65536 + 4 * (592 + 1048576) = 4262208.
    int32_t rc_s = tp_start(work, 64, 4262208);
    struct State *st = NULL;
    int32_t rc_o = tp_open(blk, 1024, &st);
    int32_t rc_i = tp_init(st);

    // Call tp_step on worker thread 1 with smallest aligned stack + guard page.
    struct tp_ctx w1 = {st, 1, -99};
    if (!run_on_guarded_stack(4262208, tp_worker, &w1)) {
        free(blk);
        free(work);
        return 2;
    }

    // Call tp_step again on worker thread 2; sees thread 1's writes (35.9).
    struct tp_ctx w2 = {st, 2, -99};
    if (!run_on_guarded_stack(4262208, tp_worker, &w2)) {
        free(blk);
        free(work);
        return 2;
    }

    // Read sum back on main thread:
    // calls = 2 -> 2000; sum_{i=0..9} ((1+i) + (2+i)) = 10*3 + 2*45 = 120 -> 2120.
    int64_t total = -1;
    int32_t rc_sum = tp_sum(st, &total);
    printf("%d %d %d %d %d %d %" PRId64 "\n",
           (int)rc_s, (int)rc_o, (int)rc_i, (int)w1.rc, (int)w2.rc, (int)rc_sum, total);
    free(blk);
    free(work);
    return 0;
}
`,
			wantStdout: "0 0 0 0 0 0 2120\n",
			wantExit:   0,
		},

		// Case 7 (Thread of C 5b): Rules 35.6, 35.9, 39.10, 39.12.
		// read_bytes of the deepest type (S998/S999) in a parallel part on the
		// smallest aligned stack covering told_stack with a guard page below.
		buildDeepBytesParallelCase(),

		// Case 8 (Part 1 MiB budget & down recursion): Rules 39.7, 39.10, 39.12.
		// Independent 1 MiB budget per part on a library given a ~4 MiB budget
		// (16 MiB stack) on the guarded stack:
		//   - `down` of 11.3 inside a part at exact limit (3434) and one call
		//     beyond (3435 -> R0401 at `down`), with part 2 still writing after
		//     part 1 stops;
		//   - part frame + callee costing exact 1,048,576 (succeeds) and
		//     1,048,577 (one byte more -> R0401 at `leaf_over`);
		//   - oversized part argument frame > 1,048,576 -> R0401 at `parallel`
		//     before arguments are evaluated (and succeeds for 0 parts).
		{
			name:         "part_budget_1mib_and_down_39_7_39_12",
			needsPthread: true,
			noSanitize:   true,
			libs: []librarySource{
				{
					fileName:   "part_budget.chi",
					headerName: "part_budget.h",
					wantDefined: []string{
						"pb_start", "pb_down", "pb_exact", "pb_over", "pb_bigframe",
					},
					chiSrc: `fn down(n: i64) {
    if n > 0 {
        down(n - 1)
    }
}

fn part_down(out: mut i64, depth: i64) {
    down(depth)
    out = depth + 1
}

fn leaf_exact(out: mut i64, idx: i64) {
    let a: [130996]i32 = zeroed()
    out = idx + 10
}

fn leaf_over(out: mut i64, idx: i64) {
    let a: [130994]i32 = zeroed()
    if idx == 0 {
        out = idx + 20
    }
}

fn take_big(v: i64, x: ref Option[[262144]i32]) {}

export "pb_start"

export "pb_down" fn pb_down(out: mut []i64, depths: ref []i64) {
    parallel part in parts(out.len, 1) {
        part_down(mut out[part.index], depths[part.index])
    }
}

export "pb_exact" fn pb_exact(out: mut []i64) {
    parallel part in parts(out.len, 1) {
        leaf_exact(mut out[part.index], part.index)
    }
}

export "pb_over" fn pb_over(out: mut []i64) {
    parallel part in parts(out.len, 1) {
        leaf_over(mut out[part.index], part.index)
    }
}

export "pb_bigframe" fn pb_bigframe(n: i64, vals: ref []i64) {
    parallel part in parts(n, 1) {
        take_big(vals[part.index + 99], None)
    }
}
`,
					// Costs (11.3, 39.7):
					//   cost(down)       = 305.
					//   cost(part_down)  = 312.
					//   part frame of pb_down = 256 + 24 + 16 + 8 = 304.
					//   304 + 312 + 3435 * 305 = 1,048,291 <= 1,048,576 (depth 3434 fits).
					//   304 + 312 + 3436 * 305 = 1,048,596 >  1,048,576 (depth 3435 stops).
					//   cost(leaf_exact) = 304 + 130996 * 8 = 1,048,272; + 304 = 1,048,576.
					//   cost(leaf_over)  = 321 + 130994 * 8 = 1,048,273; + 304 = 1,048,577.
					//   cost(pb_down)     = 608.
					//   cost(pb_exact)    = 568.
					//   cost(pb_over)     = 568.
					//   cost(pb_bigframe) = 256 + 8 + 16 + 8 + 8 + 256 + 8 = 560; None counts only in the part.
					//   Largest = 608.
					handHeader: `#ifndef CHIDOLI_HEADER_pb_start
#define CHIDOLI_HEADER_pb_start
#include <stdbool.h>
#include <stdint.h>
int32_t pb_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t pb_down(int64_t *out, int64_t out_len_, const int64_t *depths, int64_t depths_len_);
int32_t pb_exact(int64_t *out, int64_t out_len_);
int32_t pb_over(int64_t *out, int64_t out_len_);
int32_t pb_bigframe(int64_t n, const int64_t *vals, int64_t vals_len_);
#define CHIDOLI_PARALLEL_pb_start 608
#endif
`,
				},
			},
			extraC: []cSource{
				{fileName: "guarded_stack.c", src: guardedStackHelperC},
			},
			cSrc: `#include "part_budget.h"
#include <inttypes.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>

int run_on_guarded_stack(size_t told_stack, void *(*fn)(void *), void *arg);

struct pb_ctx {
    int32_t rc_down_ok;
    int64_t down_ok[3];
    int32_t rc_down_over;
    int64_t down_over[3];
    int32_t rc_exact;
    int64_t exact_out[3];
    int32_t rc_over;
    int64_t over_out[3];
    int32_t rc_big0;
    int32_t rc_big2;
};

static void *pb_worker(void *arg) {
    struct pb_ctx *c = (struct pb_ctx *)arg;
    int64_t d_ok[3] = {3434, 3434, 3434};
    c->rc_down_ok = pb_down(c->down_ok, 3, d_ok, 3);
    int64_t d_over[3] = {3434, 3435, 3434};
    c->rc_down_over = pb_down(c->down_over, 3, d_over, 3);
    c->rc_exact = pb_exact(c->exact_out, 3);
    c->rc_over = pb_over(c->over_out, 3);
    int64_t vals[1] = {7};
    c->rc_big0 = pb_bigframe(0, vals, 1);
    c->rc_big2 = pb_bigframe(2, vals, 1);
    return NULL;
}

int main(void) {
    void *work = calloc(1, 64);
    if (!work) {
        return 2;
    }
    // 16 MiB stack -> budget = (16777216 - 65536) / 4 = 4,177,920, well above
    // 608 + 1,048,576 = 1,049,184, so parts must still be capped at 1 MiB.
    int32_t rc_s = pb_start(work, 64, 16777216);
    struct pb_ctx c = {
        -99, {0, 0, 0},
        -99, {99, 99, 99},
        -99, {0, 0, 0},
        -99, {88, 88, 88},
        -99, -99,
    };
    if (!run_on_guarded_stack(16777216, pb_worker, &c)) {
        free(work);
        return 2;
    }
    printf("start:%d\n", (int)rc_s);
    printf("down_ok:%d %" PRId64 " %" PRId64 " %" PRId64 "\n",
           (int)c.rc_down_ok, c.down_ok[0], c.down_ok[1], c.down_ok[2]);
    printf("down_over:%d %" PRId64 " %" PRId64 " %" PRId64 "\n",
           (int)c.rc_down_over, c.down_over[0], c.down_over[1], c.down_over[2]);
    printf("exact:%d %" PRId64 " %" PRId64 " %" PRId64 "\n",
           (int)c.rc_exact, c.exact_out[0], c.exact_out[1], c.exact_out[2]);
    printf("over:%d %" PRId64 " %" PRId64 " %" PRId64 "\n",
           (int)c.rc_over, c.over_out[0], c.over_out[1], c.over_out[2]);
    printf("big:%d %d\n", (int)c.rc_big0, (int)c.rc_big2);
    free(work);
    return 0;
}
`,
			wantStdout: "" +
				"start:0\n" +
				"down_ok:0 3435 3435 3435\n" +
				"down_over:401 3435 99 3435\n" +
				"exact:0 10 11 12\n" +
				"over:401 88 88 88\n" +
				"big:0 401\n",
			wantStops: []expectedError{
				{code: "R0401", line: 3, column: 9},
				{code: "R0401", line: 42, column: 9},
				{code: "R0401", line: 47, column: 5},
			},
			wantExit: 0,
		},

		// Case 9 (Caller stack budget restoration & second parallel after caught stop):
		// Rules 39.7, 39.9, 34.9, 39.10.
		// After a successful parallel statement and after a caught part stop,
		// calls a callee whose frame fits exactly at the restored caller budget
		// (succeeds), then one costing one byte more (stops with R0401 at the
		// callee). Also makes a second call with a parallel statement in the
		// same export after the caught stop.
		{
			name:         "budget_restore_and_after_caught_39_7_39_10",
			needsPthread: true,
			noSanitize:   true,
			libs: []librarySource{
				{
					fileName:    "budget_restore.chi",
					headerName:  "budget_restore.h",
					wantDefined: []string{"br_start", "br_after_ok", "br_after_caught"},
					chiSrc: `fn work_ok(xs: mut []i64, first: i64) {
    for i in 0..xs.len {
        xs[i] = first + i + 1
    }
}

fn work_stop(xs: mut []i64, idx: i64) {
    if idx == 0 {
        assert(false)
    }
    for i in 0..xs.len {
        xs[i] = 99
    }
}

fn check_fit() {
    let a: [131040]i32 = zeroed()
}

fn check_over(pad: u8) {
    let a: [131040]i32 = zeroed()
}

fn check_fit_caught() {
    let a: [131111]i32 = zeroed()
}

fn check_over_caught(pad: u8) {
    let a: [131111]i32 = zeroed()
}

fn run_stop(xs: mut []i64) {
    parallel part in parts(xs.len, 2) {
        work_stop(mut xs[part], part.index)
    }
}

fn run_ok(xs: mut []i64) {
    parallel part in parts(xs.len, 2) {
        work_ok(mut xs[part], part.start)
    }
}

export "br_start"

export "br_after_ok" fn br_after_ok(xs: mut []i64, over: bool) {
    parallel part in parts(xs.len, 2) {
        work_ok(mut xs[part], part.start)
    }
    if over {
        check_over(0)
    } else {
        check_fit()
    }
}

export "br_after_caught" fn br_after_caught(xs: mut []i64, over: bool) -> i64 {
    arena room(128) {
        var code: i64 = 0
        match attempt(mut room, run_stop(mut xs)) {
            Ok {
                code = 0
            }
            Err(stop) {
                code = stop.code
            }
        }
        if over {
            check_over_caught(0)
        } else {
            check_fit_caught()
            run_ok(mut xs)
        }
        return code
    }
}
`,
					// Costs (11.3, 34.9, 39.7):
					//   cost(check_fit)         = 256 + 131040 * 8 = 1,048,576.
					//   cost(check_over)        = 256 + 1 + 131040 * 8 = 1,048,577.
					//   cost(check_fit_caught)  = 256 + 131111 * 8 = 1,049,144 (= 1,048,576 + 568).
					//   cost(check_over_caught) = 256 + 1 + 131111 * 8 = 1,049,145.
					//   cost(run_stop)          = 568.
					//   cost(run_ok)            = 568.
					//   cost(br_after_ok)       = 571.
					//   cost(br_after_caught)   = 939.
					//   Chains:
					//     br_after_ok:                  571
					//     br_after_caught -> run_stop:  939 + 568 = 1507
					//     br_after_caught -> run_ok:    939 + 568 = 1507
					//   Largest = 1507.
					//   Exact stacks:
					//     br_after_ok:     65536 + 4 * (571 + 1048576)  = 4,262,124.
					//     br_after_caught: 65536 + 4 * (1507 + 1048576) = 4,265,868.
					handHeader: `#ifndef CHIDOLI_HEADER_br_start
#define CHIDOLI_HEADER_br_start
#include <stdbool.h>
#include <stdint.h>
int32_t br_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t br_after_ok(int64_t *xs, int64_t xs_len_, bool over);
int32_t br_after_caught(int64_t *xs, int64_t xs_len_, bool over, int64_t *result_);
#define CHIDOLI_PARALLEL_br_start 1507
#endif
`,
				},
			},
			extraC: []cSource{
				{fileName: "guarded_stack.c", src: guardedStackHelperC},
			},
			cSrc: `#include "budget_restore.h"
#include <inttypes.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>

int run_on_guarded_stack(size_t told_stack, void *(*fn)(void *), void *arg);

struct br_ok_ctx {
    int64_t xs[4];
    int32_t rc_fit;
    int32_t rc_over;
};

static void *br_ok_worker(void *arg) {
    struct br_ok_ctx *c = (struct br_ok_ctx *)arg;
    c->rc_fit = br_after_ok(c->xs, 4, false);
    c->rc_over = br_after_ok(c->xs, 4, true);
    return NULL;
}

struct br_caught_ctx {
    int64_t xs_fit[4];
    int64_t xs_over[4];
    int64_t code_fit;
    int64_t code_over;
    int32_t rc_fit;
    int32_t rc_over;
};

static void *br_caught_worker(void *arg) {
    struct br_caught_ctx *c = (struct br_caught_ctx *)arg;
    c->rc_fit = br_after_caught(c->xs_fit, 4, false, &c->code_fit);
    c->rc_over = br_after_caught(c->xs_over, 4, true, &c->code_over);
    return NULL;
}

int main(void) {
    void *work = calloc(1, 256);
    if (!work) {
        return 2;
    }
    int32_t s1 = br_start(work, 256, 4262124);
    struct br_ok_ctx okc = {{0, 0, 0, 0}, -99, -99};
    if (!run_on_guarded_stack(4262124, br_ok_worker, &okc)) {
        free(work);
        return 2;
    }
    int32_t s2 = br_start(work, 256, 4265868);
    struct br_caught_ctx cc = {
        {11, 12, 13, 14},
        {21, 22, 23, 24},
        -1, -1, -99, -99,
    };
    if (!run_on_guarded_stack(4265868, br_caught_worker, &cc)) {
        free(work);
        return 2;
    }
    printf("ok:%d %d %d %" PRId64 " %" PRId64 "\n",
           (int)s1, (int)okc.rc_fit, (int)okc.rc_over, okc.xs[0], okc.xs[3]);
    printf("caught:%d %d %" PRId64 " %" PRId64 " %" PRId64 " %d %" PRId64 " %" PRId64 "\n",
           (int)s2, (int)cc.rc_fit, cc.code_fit, cc.xs_fit[0], cc.xs_fit[3],
           (int)cc.rc_over, cc.code_over, cc.xs_over[0]);
    free(work);
    return 0;
}
`,
			wantStdout: "" +
				"ok:0 0 401 1 4\n" +
				"caught:0 0 301 1 4 401 -1 21\n",
			wantStops: []expectedError{
				{code: "R0401", line: 51, column: 9},
				{code: "R0301", line: 9, column: 9},
				{code: "R0301", line: 9, column: 9},
				{code: "R0401", line: 69, column: 13},
			},
			wantExit: 0,
		},
	}
}

func checkParallelStopAnchors(t *testing.T, tc libraryCallCase) {
	t.Helper()
	checkList := func(stops []expectedError) {
		if len(stops) == 0 {
			return
		}
		base := tc.stopBase
		if base == "" {
			base = tc.libs[0].fileName
		}
		var src string
		for _, lib := range tc.libs {
			if lib.fileName == base {
				src = lib.chiSrc
				break
			}
		}
		lines := strings.Split(src, "\n")
		for i, s := range stops {
			if s.line < 1 || s.line > len(lines) {
				t.Errorf("stop %d (%s): line %d out of range 1..%d", i, s.code, s.line, len(lines))
				continue
			}
			line := lines[s.line-1]
			if s.column < 1 || s.column > len(line) {
				t.Errorf("stop %d (%s): col %d out of range for line %d %q", i, s.code, s.column, s.line, line)
				continue
			}
			rest := line[s.column-1:]
			matched := false
			for _, pfx := range parallelStopAnchorPrefixes[s.code] {
				if strings.HasPrefix(rest, pfx) {
					matched = true
					break
				}
			}
			if !matched {
				t.Errorf("stop %d (%s) at %s:%d:%d points to %q, want one of %v", i, s.code, base, s.line, s.column, rest, parallelStopAnchorPrefixes[s.code])
			}
		}
	}
	checkList(tc.wantStops)
	checkList(tc.sanWantStops)
}

func checkChiWithInterp(t *testing.T, name, chiSrc string, wantCosts map[string]int64) *interp.CheckedProgram {
	t.Helper()
	srcWithMain := chiSrc + "\nfn main() {}\n"
	toks, err := interp.Lex([]byte(srcWithMain))
	if err != nil {
		t.Fatalf("%s: interp.Lex failed: %v", name, err)
	}
	prog, err := interp.Parse(toks)
	if err != nil {
		t.Fatalf("%s: interp.Parse failed: %v", name, err)
	}
	cp, err := interp.Check(prog)
	if err != nil {
		t.Fatalf("%s: interp.Check failed: %v", name, err)
	}
	if len(wantCosts) > 0 {
		byName := make(map[string]int64)
		for _, fn := range prog.Funcs {
			byName[fn.Name] = fn.FrameCost
		}
		for fnName, want := range wantCosts {
			got, ok := byName[fnName]
			if !ok {
				t.Errorf("%s: function %q not found in AST", name, fnName)
				continue
			}
			if got != want {
				t.Errorf("%s: cost(%s) = %d, want %d", name, fnName, got, want)
			}
		}
	}
	return cp
}

// TestLibraryParallelHeaderCasesValid verifies everything in
// libraryParallelHeaderCases that does not need compiler translation of
// parallel: each .chi program is accepted by the interpreter (with a trivial
// main), each documented cost(f) matches interp.Check, and each hand-written
// 35.5+39.10 header compiles cleanly under C11 (included twice).
func TestLibraryParallelHeaderCasesValid(t *testing.T) {
	ccs := requireCCompilers(t)
	runner := testRunner{timeout: processTimeout}

	for _, hc := range libraryParallelHeaderCases {
		hc := hc
		t.Run(hc.name, func(t *testing.T) {
			t.Parallel()
			checkChiWithInterp(t, hc.name, hc.src, hc.wantCosts)

			dir := t.TempDir()
			writeCLIFile(t, filepath.Join(dir, "lib.h"), hc.want)
			cPath := filepath.Join(dir, "check.c")
			writeCLIFile(t, cPath, "#include \"lib.h\"\n#include \"lib.h\"\n")
			for _, cc := range ccs {
				ccRes := runner.execCmd(dir, cc.path, "-std=c11", "-Wall", "-Wextra", "-Werror", "-pedantic", "-fsyntax-only", cPath)
				if err := runner.checkBuildOK(ccRes, cc.name+" -std=c11", "check.c"); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// TestLibraryParallelCallCasesValid verifies everything in
// libraryParallelCallCases that does not need compiler translation of parallel:
// stop anchors point to the right tokens (11.2, 39.6, 39.7), each .chi library
// is accepted by the interpreter, the non-opening parallel functions run in the
// interpreter as ordinary programs, and every C driver compiles cleanly under
// C11 against its hand-written 35.5+39.10 header (and with CHIDOLI_SANITIZED=1
// when !noSanitize).
func TestLibraryParallelCallCasesValid(t *testing.T) {
	ccs := requireCCompilers(t)
	interpBin := buildInterp(t)
	runner := testRunner{kind: implInterp, bin: interpBin, timeout: processTimeout}
	cases := buildLibraryParallelCallCases()

	callCaseWantCosts := map[string]map[string]int64{
		"demo_lim.chi":  {"fill_all": 568},
		"chain_lim.chi": {"go": 288, "mid": 288, "run_par": 568},
		"umax.chi":      {"exact": 66060288, "over": 66060289},
		"res_par.chi": {
			"rp_slices":    696,
			"rp_arrays":    648,
			"rp_world_run": 856,
			"rp_map_soa":   2512,
		},
		"stop_par.chi": {
			"run_step":          608,
			"sp_run":            424,
			"sp_attempt":        952,
			"sp_r0511":          624,
			"sp_arg_stop":       592,
			"inner_attempt":     960,
			"sp_nested_attempt": 984,
		},
		"st4_par.chi":  {"st4_run": 608},
		"th_par.chi":   {"tp_init": 344, "tp_step": 592},
		"deep_par.chi": {"dp_run": 728},
		"part_budget.chi": {
			"down":        305,
			"part_down":   312,
			"leaf_exact":  1048272,
			"leaf_over":   1048273,
			"pb_down":     608,
			"pb_exact":    568,
			"pb_over":     568,
			"pb_bigframe": 560,
		},
		"budget_restore.chi": {
			"check_fit":         1048576,
			"check_over":        1048577,
			"check_fit_caught":  1049144,
			"check_over_caught": 1049145,
			"run_stop":          568,
			"run_ok":            568,
			"br_after_ok":       571,
			"br_after_caught":   939,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			checkParallelStopAnchors(t, tc)

			dir := t.TempDir()
			for _, lib := range tc.libs {
				checkChiWithInterp(t, lib.fileName, lib.chiSrc, callCaseWantCosts[lib.fileName])
				writeCLIFile(t, filepath.Join(dir, lib.headerName), lib.handHeader)
			}

			cPath := filepath.Join(dir, "main.c")
			writeCLIFile(t, cPath, tc.cSrc)
			for _, ec := range tc.extraC {
				writeCLIFile(t, filepath.Join(dir, ec.fileName), ec.src)
			}
			for _, cc := range ccs {
				objPath := filepath.Join(dir, cc.name+"_main.o")
				ccArgs := []string{"-std=c11", "-Wall", "-Wextra", "-Werror"}
				if tc.needsPthread {
					ccArgs = append(ccArgs, "-pthread")
				}
				ccArgs = append(ccArgs, "-c", cPath, "-o", objPath)
				ccRes := runner.execCmd(dir, cc.path, ccArgs...)
				if err := runner.checkBuildOK(ccRes, cc.name+" -std=c11", "main.c"); err != nil {
					t.Fatal(err)
				}
				if !tc.noSanitize {
					sanObjPath := filepath.Join(dir, cc.name+"_main_san.o")
					sanArgs := []string{"-std=c11", "-Wall", "-Wextra", "-Werror", "-pthread", "-DCHIDOLI_SANITIZED=1", "-Dmain=chidoli_test_main", "-c", cPath, "-o", sanObjPath}
					sanRes := runner.execCmd(dir, cc.path, sanArgs...)
					if err := runner.checkBuildOK(sanRes, cc.name+" -std=c11 -DCHIDOLI_SANITIZED=1", "main.c"); err != nil {
						t.Fatal(err)
					}
				}
				for _, ec := range tc.extraC {
					ecPath := filepath.Join(dir, ec.fileName)
					ecObjPath := filepath.Join(dir, cc.name+"_"+strings.TrimSuffix(ec.fileName, ".c")+".o")
					ecArgs := []string{"-std=c11", "-Wall", "-Wextra", "-Werror"}
					if tc.needsPthread {
						ecArgs = append(ecArgs, "-pthread")
					}
					ecArgs = append(ecArgs, "-c", ecPath, "-o", ecObjPath)
					ecRes := runner.execCmd(dir, cc.path, ecArgs...)
					if err := runner.checkBuildOK(ecRes, cc.name+" -std=c11", ec.fileName); err != nil {
						t.Fatal(err)
					}
					if !tc.noSanitize {
						ecSanObjPath := filepath.Join(dir, cc.name+"_"+strings.TrimSuffix(ec.fileName, ".c")+"_san.o")
						ecSanArgs := []string{"-std=c11", "-Wall", "-Wextra", "-Werror", "-pthread", "-DCHIDOLI_SANITIZED=1", "-c", ecPath, "-o", ecSanObjPath}
						ecSanRes := runner.execCmd(dir, cc.path, ecSanArgs...)
						if err := runner.checkBuildOK(ecSanRes, cc.name+" -std=c11 -DCHIDOLI_SANITIZED=1", ec.fileName); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
		})
	}

	// Run the 39.10 example and the results/map/soa functions in the
	// interpreter as ordinary programs to confirm runtime semantics (35.12).
	t.Run("interp_run_demo_and_results", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		demoSrc := libraryParallelHeaderCases[0].src + `
fn main() {
    var xs: [5]i64 = zeroed()
    fill_all(mut xs)
    for i in 0..xs.len {
        print(xs[i])
    }
}
`
		writeCLIFile(t, filepath.Join(dir, "demo.chi"), demoSrc)
		res := runner.execCmd(dir, interpBin, "demo.chi")
		if err := runner.checkExecOK(res, 0, "interp demo.chi", nil); err != nil {
			t.Fatal(err)
		}
		want := "0\n1\n2\n3\n4\n"
		if res.stdout != want {
			t.Fatalf("interp demo.chi stdout mismatch:\n%s", diffOutput(want, res.stdout))
		}
		if res.stderr != "" {
			t.Fatalf("interp demo.chi unexpected stderr: %q", res.stderr)
		}

		var resParSrc string
		for _, tc := range cases {
			for _, lib := range tc.libs {
				if lib.fileName == "res_par.chi" {
					resParSrc = lib.chiSrc
				}
			}
		}
		if resParSrc == "" {
			t.Fatal("res_par.chi fixture not found")
		}
		resMainSrc := resParSrc + `
fn main() {
    var dst1: [1]i64 = zeroed()
    let src1: [1]i64 = [5]
    var sums1: [1]i64 = zeroed()
    let w1: [1]i64 = [10]
    rp_slices(mut dst1, src1, mut sums1, w1, 4)
    print(dst1[0])
    print(sums1[0])

    var dst4: [4]i64 = zeroed()
    let src4: [4]i64 = [1, 2, 3, 4]
    var sums4: [1]i64 = zeroed()
    let w4: [1]i64 = [2]
    rp_slices(mut dst4, src4, mut sums4, w4, 4)
    print(dst4[0])
    print(dst4[3])
    print(sums4[0])

    var dst6: [6]i64 = zeroed()
    let src6: [6]i64 = [1, 1, 2, 2, 3, 3]
    var sums6: [3]i64 = zeroed()
    let w6: [3]i64 = [1, 2, 3]
    rp_slices(mut dst6, src6, mut sums6, w6, 2)
    print(dst6[5])
    print(sums6[0])
    print(sums6[1])
    print(sums6[2])

    var dst10: [10]i64 = zeroed()
    let src10: [10]i64 = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10]
    var sums10: [3]i64 = zeroed()
    let w10: [3]i64 = [1, 1, 1]
    rp_slices(mut dst10, src10, mut sums10, w10, 4)
    print(dst10[9])
    print(sums10[0])
    print(sums10[1])
    print(sums10[2])

    var arr: [7]i64 = zeroed()
    var elems: [3]i64 = zeroed()
    let tags: str = "ABC"
    rp_arrays(mut arr, mut elems, tags)
    print(arr[0])
    print(arr[3])
    print(arr[6])
    print(elems[0])
    print(elems[1])
    print(elems[2])

    arena mem(4096) {
        var bag: Bag = Bag{
            items: alloc_pool(mut mem, 7),
            part_pool: alloc_pool(mut mem, 3),
            list: alloc_list(mut mem, 7),
            part_list: alloc_list(mut mem, 3),
            sl: alloc_zeroed(mut mem, 7),
        }
        rp_world_run(mut bag)
        var wout: [27]i64 = zeroed()
        rp_world_read(bag, mut wout)
        print(wout[0])
        print(wout[6])
        print(wout[13])
        print(wout[20])
        print(wout[21])
        print(wout[23])
        print(wout[26])
    }

    var map_out: [7]i64 = zeroed()
    var soa_x: [7]i64 = zeroed()
    var soa_el: [3]i64 = zeroed()
    rp_map_soa(mut map_out, mut soa_x, mut soa_el)
    print(map_out[0])
    print(map_out[2])
    print(map_out[6])
    print(soa_x[0])
    print(soa_x[6])
    print(soa_el[0])
    print(soa_el[1])
    print(soa_el[2])
}
`
		writeCLIFile(t, filepath.Join(dir, "res_main.chi"), resMainSrc)
		res2 := runner.execCmd(dir, interpBin, "res_main.chi")
		if err := runner.checkExecOK(res2, 0, "interp res_main.chi", nil); err != nil {
			t.Fatal(err)
		}
		want2 := strings.Join([]string{
			"50", "50",
			"2", "11", "26",
			"14", "3", "13", "27",
			"19", "16", "48", "36",
			"65", "69", "73", "198", "210", "73",
			"1", "7", "70", "700", "6", "7", "14",
			"40", "50", "54", "36", "255", "24", "48", "73",
		}, "\n") + "\n"
		if res2.stdout != want2 {
			t.Fatalf("interp res_main.chi stdout mismatch:\n%s", diffOutput(want2, res2.stdout))
		}
		if res2.stderr != "" {
			t.Fatalf("interp res_main.chi unexpected stderr: %q", res2.stderr)
		}
	})
}

// TestCompilerLibraryParallelHeader checks rule 39.10 for
// `chidoli check --c-header` on libraries with and without parallel statements.
func TestCompilerLibraryParallelHeader(t *testing.T) {
	if !parallelTranslated {
		t.Skip(parallelSkipReason)
	}
	runner, listed := setupLayoutSectionTest(t, "35")
	needsLibraryHeader(t, runner)
	ccs := requireCCompilers(t)

	for _, hc := range libraryParallelHeaderCases {
		hc := hc
		t.Run(hc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCLIFile(t, filepath.Join(dir, "lib.chi"), hc.src)

			fmtRes := runner.execCmd(dir, runner.bin, "fmt", "--check", "lib.chi")
			failListed(t, listed, runner.checkBuildOK(fmtRes, "fmt --check", "lib.chi"))

			res := runner.execCmd(dir, runner.bin, "check", "--c-header", "lib.chi")
			if err := runner.checkExecOK(res, 0, "check --c-header", nil); err != nil {
				failListed(t, listed, err)
				return
			}
			if res.stderr != "" {
				failListed(t, listed, fmt.Errorf("expected empty stderr, got %q", res.stderr))
				return
			}
			if res.stdout != hc.want {
				failListed(t, listed, fmt.Errorf("check --c-header mismatch:\n%s", diffOutput(hc.want, res.stdout)))
				return
			}

			hdrPath := filepath.Join(dir, "lib.h")
			writeCLIFile(t, hdrPath, res.stdout)
			cPath := filepath.Join(dir, "check.c")
			writeCLIFile(t, cPath, "#include \"lib.h\"\n#include \"lib.h\"\n")
			for _, cc := range ccs {
				ccRes := runner.execCmd(dir, cc.path, "-std=c11", "-Wall", "-Wextra", "-Werror", "-pedantic", "-fsyntax-only", cPath)
				failListed(t, listed, runner.checkBuildOK(ccRes, cc.name+" -std=c11", "check.c"))
			}
		})
	}
}

// TestCompilerLibraryParallelCalls checks rules 39.10 and the library points
// of 39.12 by building each library with `chidoli build --library`, checking
// its header with `chidoli check --c-header`, linking against C with Clang and
// real GCC, and checking exact stdout, stderr, and exit code.
func TestCompilerLibraryParallelCalls(t *testing.T) {
	if !parallelTranslated {
		t.Skip(parallelSkipReason)
	}
	runner, listed := setupLayoutSectionTest(t, "35")
	ccs := requireCCompilers(t)
	cases := buildLibraryParallelCallCases()

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for _, lib := range tc.libs {
				writeCLIFile(t, filepath.Join(dir, lib.fileName), lib.chiSrc)
				fmtRes := runner.execCmd(dir, runner.bin, "fmt", "--check", lib.fileName)
				failListed(t, listed, runner.checkBuildOK(fmtRes, "fmt --check", lib.fileName))
			}
			for _, cc := range ccs {
				cc := cc
				t.Run(cc.name, func(t *testing.T) {
					runLibraryCallCase(t, runner, listed, cc, tc)
				})
			}
		})
	}
}

// TestCompilerLibraryParallelCallsSanitized runs the 39.10/39.12 library call
// cases under UndefinedBehaviorSanitizer (all cases) and AddressSanitizer
// (cases without noSanitize), reusing the 35.10/35.12 sanitizer helpers.
func TestCompilerLibraryParallelCallsSanitized(t *testing.T) {
	if !parallelTranslated {
		t.Skip(parallelSkipReason)
	}
	runner, listed := setupLayoutSectionTest(t, "35")
	ccs := requireCCompilers(t)
	cases := buildLibraryParallelCallCases()

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, cc := range ccs {
				cc := cc
				t.Run(cc.name+"_ubsan", func(t *testing.T) {
					runLibraryCallCaseSanitized(t, runner, listed, cc, libSanUBSan, tc)
				})
				if !tc.noSanitize {
					t.Run(cc.name+"_asan", func(t *testing.T) {
						runLibraryCallCaseSanitized(t, runner, listed, cc, libSanASan, tc)
					})
				}
			}
		})
	}
}
