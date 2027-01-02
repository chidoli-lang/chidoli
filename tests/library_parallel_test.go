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
	"R0201": {"store4"},
	"R0301": {"assert"},
	"R0401": {"parallel", "mid"},
	"R0511": {"parts", "["},
}

// guardedStackHelperC is a shared C translation unit (39.12, 35.9) that runs a
// worker on another thread whose stack is the smallest page-aligned stack
// covering `told_stack` (with minimal headroom for pthread TCB/worker frame on
// 4 KiB systems) and a PROT_NONE guard page directly below it.
const guardedStackHelperC = `#define _POSIX_C_SOURCE 200809L
#ifdef __APPLE__
#define _DARWIN_C_SOURCE
#endif
#include <pthread.h>
#include <stddef.h>
#include <stdint.h>
#include <sys/mman.h>
#include <unistd.h>

#ifndef MAP_ANONYMOUS
#define MAP_ANONYMOUS MAP_ANON
#endif

int run_on_guarded_stack(size_t told_stack, void *(*fn)(void *), void *arg) {
    long ps = sysconf(_SC_PAGESIZE);
    size_t page = (ps > 0) ? (size_t)ps : 4096;
    size_t stack_sz = ((told_stack + page - 1) / page) * page;
    while (stack_sz - told_stack < 8192) {
        stack_sz += page;
    }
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
    void *stack_addr = (char *)region + page;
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
    pthread_t th;
    if (pthread_create(&th, &attr, fn, arg) != 0) {
        pthread_attr_destroy(&attr);
        munmap(region, total);
        return 0;
    }
    pthread_join(th, NULL);
    pthread_attr_destroy(&attr);
    munmap(region, total);
    return 1;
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

    printf("%d %d %d %d %d %d %d %" PRId32 " %" PRId32 " %" PRId32 " %" PRId32 "\n",
           (int)rc_low, (int)rc_exact_start, (int)c_fail.rc,
           (int)rc_one_short, (int)c_short.rc,
           (int)rc_ok_start, (int)c_ok.rc,
           c_ok.out[0], c_ok.out[1], c_ok.out[2], c_ok.out[3]);
    free(work);
    return 0;
}
`,
		wantStdout: "-8 0 401 0 401 0 0 4 4 4 4\n",
		wantStops: []expectedError{
			{code: "R0401", line: 4017, column: 9},
			{code: "R0401", line: 4017, column: 9},
		},
		wantExit: 0,
	}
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
					chiSrc: `fn fill(xs: mut []i64, first: i64) {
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
					handHeader: `#ifndef CHIDOLI_HEADER_demo_start
#define CHIDOLI_HEADER_demo_start
#include <stdbool.h>
#include <stdint.h>
int32_t demo_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t demo_fill(int64_t *xs, int64_t xs_len_);
#define CHIDOLI_PARALLEL_demo_start 568
#endif
`,
				},
			},
			extraC: []cSource{
				{fileName: "guarded_stack.c", src: guardedStackHelperC},
			},
			cSrc: `#include "demo_lim.h"
#include <inttypes.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>

int run_on_guarded_stack(size_t told_stack, void *(*fn)(void *), void *arg);

struct demo_ctx {
    int64_t xs[5];
    int32_t rc_nonempty;
    int32_t rc_empty;
};

static void *demo_worker(void *arg) {
    struct demo_ctx *c = (struct demo_ctx *)arg;
    c->rc_nonempty = demo_fill(c->xs, 5);
    c->rc_empty = demo_fill(NULL, 0);
    return NULL;
}

int main(void) {
    void *work = calloc(1, 64);
    if (!work) {
        return 2;
    }
    // 39.10: U = 568.
    // 65536 + 4 * 568 = 67808 -> 67807 gives -8.
    // 65536 + 4 * (568 + 1048576) = 4262112 -> 4262111 gives 401, 4262112 gives 0.
    int32_t rc_67807 = demo_start(work, 64, 67807);
    int32_t rc_67808 = demo_start(work, 64, 67808);
    struct demo_ctx c0 = {{9, 9, 9, 9, 9}, -99, -99};
    if (!run_on_guarded_stack(67808, demo_worker, &c0)) {
        free(work);
        return 2;
    }

    int32_t rc_4262111 = demo_start(work, 64, 4262111);
    struct demo_ctx c1 = {{8, 8, 8, 8, 8}, -99, -99};
    if (!run_on_guarded_stack(4262111, demo_worker, &c1)) {
        free(work);
        return 2;
    }

    int32_t rc_4262112 = demo_start(work, 64, 4262112);
    struct demo_ctx c2 = {{7, 7, 7, 7, 7}, -99, -99};
    if (!run_on_guarded_stack(4262112, demo_worker, &c2)) {
        free(work);
        return 2;
    }

    printf("%d %d %d %d %d %d %d %d %d %d %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 "\n",
           (int)rc_67807, (int)rc_67808, (int)c0.rc_nonempty, (int)c0.rc_empty,
           (int)rc_4262111, (int)c1.rc_nonempty, (int)c1.rc_empty,
           (int)rc_4262112, (int)c2.rc_nonempty, (int)c2.rc_empty,
           c2.xs[0], c2.xs[1], c2.xs[2], c2.xs[3], c2.xs[4]);
    free(work);
    return 0;
}
`,
			wantStdout: "-8 0 401 401 0 401 401 0 0 0 0 1 2 3 4\n",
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
			cSrc: `#include "chain_lim.h"
#include <inttypes.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>

int run_on_guarded_stack(size_t told_stack, void *(*fn)(void *), void *arg);

struct lch_ctx {
    int64_t xs[5];
    int32_t rc_nonempty;
    int32_t rc_empty;
};

static void *lch_worker(void *arg) {
    struct lch_ctx *c = (struct lch_ctx *)arg;
    c->rc_nonempty = lch_go(c->xs, 5);
    c->rc_empty = lch_go(NULL, 0);
    return NULL;
}

int main(void) {
    void *work = calloc(1, 64);
    if (!work) {
        return 2;
    }
    int32_t rc_66687 = lch_start(work, 64, 66687);
    int32_t rc_66688 = lch_start(work, 64, 66688);
    struct lch_ctx c0 = {{9, 9, 9, 9, 9}, -99, -99};
    if (!run_on_guarded_stack(66688, lch_worker, &c0)) {
        free(work);
        return 2;
    }

    int32_t rc_4264415 = lch_start(work, 64, 4264415);
    struct lch_ctx c1 = {{8, 8, 8, 8, 8}, -99, -99};
    if (!run_on_guarded_stack(4264415, lch_worker, &c1)) {
        free(work);
        return 2;
    }

    int32_t rc_4264416 = lch_start(work, 64, 4264416);
    struct lch_ctx c2 = {{7, 7, 7, 7, 7}, -99, -99};
    if (!run_on_guarded_stack(4264416, lch_worker, &c2)) {
        free(work);
        return 2;
    }

    printf("%d %d %d %d %d %d %d %d %d %d %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 "\n",
           (int)rc_66687, (int)rc_66688, (int)c0.rc_nonempty, (int)c0.rc_empty,
           (int)rc_4264415, (int)c1.rc_nonempty, (int)c1.rc_empty,
           (int)rc_4264416, (int)c2.rc_nonempty, (int)c2.rc_empty,
           c2.xs[0], c2.xs[1], c2.xs[2], c2.xs[3], c2.xs[4]);
    free(work);
    return 0;
}
`,
			wantStdout: "-8 0 401 401 0 401 401 0 0 0 0 1 2 3 4\n",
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
			cSrc: `#define _POSIX_C_SOURCE 200809L
#include "umax.h"
#include <pthread.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>

struct umax_ctx {
    void *work;
    int32_t rc_s1;
    int32_t rc_e1;
    int32_t rc_s2;
    int32_t rc_e2;
    int32_t rc_o2;
    int32_t rc_s3;
    int32_t rc_e3;
    int32_t rc_o3;
};

static void *umax_worker(void *arg) {
    struct umax_ctx *c = (struct umax_ctx *)arg;
    // R = 65536; R + 4 * 67108864 = 268500992.
    c->rc_s1 = umax_start(c->work, 64, 268500991);
    c->rc_e1 = umax_exact();
    c->rc_s2 = umax_start(c->work, 64, 268500992);
    c->rc_e2 = umax_exact();
    c->rc_o2 = umax_over(0);
    // Larger than R + 4 * 67108864: budget is still capped at 64 MiB (35.6).
    c->rc_s3 = umax_start(c->work, 64, 268505088);
    c->rc_e3 = umax_exact();
    c->rc_o3 = umax_over(0);
    return NULL;
}

int main(void) {
    void *work = calloc(1, 64);
    if (!work) {
        return 2;
    }
    struct umax_ctx ctx;
    ctx.work = work;
    pthread_attr_t attr;
    if (pthread_attr_init(&attr) != 0) {
        free(work);
        return 2;
    }
    size_t stack_sz = (size_t)272 * 1024 * 1024;
    if (pthread_attr_setstacksize(&attr, stack_sz) != 0) {
        pthread_attr_destroy(&attr);
        free(work);
        return 2;
    }
    pthread_t th;
    if (pthread_create(&th, &attr, umax_worker, &ctx) != 0) {
        pthread_attr_destroy(&attr);
        free(work);
        return 2;
    }
    pthread_join(th, NULL);
    pthread_attr_destroy(&attr);
    printf("%d %d %d %d %d %d %d %d\n",
           (int)ctx.rc_s1, (int)ctx.rc_e1,
           (int)ctx.rc_s2, (int)ctx.rc_e2, (int)ctx.rc_o2,
           (int)ctx.rc_s3, (int)ctx.rc_e3, (int)ctx.rc_o3);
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
			name: "results_pieces_elements_and_counts",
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
        let lanes: f32x4 = filled(5.0)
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
					//   + 16 (let lanes: f32x4) + 16 (filled) + 4 (5.0: f32)           =  36
					//   + 8 (7) + 8 (3) + 256 (parallel) + 16*4 (3 pieces + 1 elem)
					//     + 8*4 (ps, ps, ps_sl, lanes)                                 = 368
					//   + 8 (7) + 8 (3) + 256 (parallel) + 16*3 (3 elems)
					//     + 8*3 (soa_el_out, ps, lanes)                                = 344
					//   + 8 (i) + 8 (0) + 8 (7) + 8 (idx i) + 8 (idx i) + 8 (ps[i].x)
					//     + 8 (idx i) + 8 (ps_sl[i].x) + 8 (+)                         =  72
					//   = 2444.
					//   Largest = 2444.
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
#define CHIDOLI_PARALLEL_rp_start 2444
#endif
`,
				},
			},
			cSrc: `#include "res_par.h"
#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>

int main(void) {
    void *work = calloc(1, 4096);
    void *blk = calloc(1, 4096);
    if (!work || !blk) {
        return 2;
    }
    int32_t rc = rp_start(work, 4096, 8388608);
    printf("start:%d\n", (int)rc);

    // 0 parts: dst untouched.
    int64_t dst0[2] = {99, 99};
    int64_t sums0[1] = {77};
    rc = rp_slices(NULL, 0, NULL, 0, sums0, 1, NULL, 0, 4);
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

    // Map keys/values (piece + element), soa columns/struct + lanes element.
    int64_t map_out[7] = {0}, soa_x[7] = {0}, soa_el[3] = {0};
    rc = rp_map_soa(&map_out, &soa_x, &soa_el);
    printf("mapsoa:%d %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 "\n",
           (int)rc, map_out[0], map_out[2], map_out[6], soa_x[0], soa_x[6], soa_el[0], soa_el[2]);

    free(blk);
    free(work);
    return 0;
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
				"mapsoa:0 40 50 54 45 243 30 72\n",
			wantExit: 0,
		},

		// Case 5 (Stops 4): Rules 39.6, 39.10, 39.12, 35.7, 35.8, 34.4, 34.5.
		// Stops in a part:
		//   - result code and single stderr message with line and column;
		//   - lowest stopping part wins (part 1 R0102 beats part 2 R0301);
		//   - later parts still run, which C sees in what they wrote;
		//   - library state after stop (35.8): mut World closed (-7), ref World
		//     stays open (0), open arena closed (work block free again), library
		//     works afterwards;
		//   - stop caught by an attempt inside the exported function (returns 0,
		//     *result_ == 102, mut slice restored, mut World stays open);
		//   - R0511 for n < 0, size <= 0, piece length != n, element length < parts.
		{
			name: "stops_in_part_and_r0511",
			libs: []librarySource{
				{
					fileName:   "stop_par.chi",
					headerName: "stop_par.h",
					wantDefined: []string{
						"sp_start", "sp_open", "sp_read_w", "sp_run",
						"sp_attempt", "sp_work_arena", "sp_r0511",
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
`,
					// CHIDOLI_PARALLEL_sp_start (11.3, 39.7):
					//   cost(run_step):
					//     256 (base) + 16 (mut out) + 16 (ref kinds)
					//   + 8 (out.len) + 8 (2) + 256 (parallel)
					//   + 16 (piece out[part]) + 16 (elem kinds[part.index])
					//   + 8 (local out) + 8 (local kinds)
					//   = 608.
					//   cost(sp_run):
					//     256 (base) + 16*4 (mut/ref params) + 8 (result i64)
					//   + 24 (arena a) + 8 (128) + 8 (1 in mw.val += 1)
					//   + 16 (mut out) + 16 (ref kinds)
					//   + 8 (mw.val) + 8 (rw.val) + 8 (+)
					//   = 424.
					//   cost(sp_attempt):
					//     256 (base) + 16*3 (mut/ref params) + 8 (result i64)
					//   + 24 (arena room) + 8 (256)
					//   + 512 (attempt, 34.9) + 16 (attempt expr: Result[Stop])
					//   + 16 (mut room) + 16 (mut out) + 16 (ref kinds)
					//   + 8 (0) + 8 (payload stop: Stop) + 8 (10) + 8 (stop.code)
					//   = 952.
					//   cost(sp_r0511):
					//     256 (base) + 16 (mut xs) + 16 (mut elems) + 8 (n) + 8 (size)
					//   + 8 (n) + 8 (size) + 256 (parallel)
					//   + 16 (piece xs[part]) + 16 (elem elems[part.index])
					//   + 8 (local xs) + 8 (local elems)
					//   = 624.
					//   Chains:
					//     sp_run -> run_step:     424 + 608 = 1032
					//     sp_attempt -> run_step: 952 + 608 = 1560
					//     sp_r0511:                           624
					//   Largest = 1560.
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
#define CHIDOLI_PARALLEL_sp_start 1560
#endif
`,
				},
			},
			cSrc: `#include "stop_par.h"
#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>

int main(void) {
    void *work = calloc(1, 256);
    void *blk_m = calloc(1, 256);
    void *blk_r = calloc(1, 256);
    if (!work || !blk_m || !blk_r) {
        return 2;
    }
    int32_t rc = sp_start(work, 256, 8388608);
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

    // Reopen mw; attempt catches the same stop, restores out, leaves mw open.
    rcm = sp_open(blk_m, 256, 5, &mw);
    int64_t out2[8] = {101, 102, 103, 104, 105, 106, 107, 108};
    int64_t ares = -1;
    rc = sp_attempt(out2, 8, kinds, 4, mw, &ares);
    rc_mv = sp_read_w(mw, &mv);
    printf("attempt:%d %d %" PRId64 " %" PRId64 " %" PRId64 " %" PRId64 " %d %" PRId64 "\n",
           (int)rcm, (int)rc, ares, out2[0], out2[2], out2[6], (int)rc_mv, mv);

    // Normal call succeeds afterwards.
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

    free(blk_r);
    free(blk_m);
    free(work);
    return 0;
}
`,
			wantStdout: "" +
				"init:0 0 0\n" +
				"stop:102 555 10 11 22 999 34 999 16 17\n" +
				"after:-7 0 7 0 256\n" +
				"attempt:0 0 102 101 103 107 0 15\n" +
				"ok:0 23 10 17\n" +
				"r0511:511 511 511 511 511 511 511 0\n",
			wantStops: []expectedError{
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
			name: "store4_stop_in_part_39_10",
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
			cSrc: `#include "st4_par.h"
#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>

int main(void) {
    void *work = calloc(1, 64);
    if (!work) {
        return 2;
    }
    int32_t rc_s = st4_start(work, 64, 8388608);
    int32_t out[12] = {90, 91, 92, 93, 94, 95, 96, 97, 98, 99, 100, 101};
    int32_t flags[3] = {0, 0, 0};
    int32_t rc = st4_run(out, 12, flags, 3);
    printf("%d %d", (int)rc_s, (int)rc);
    for (int i = 0; i < 12; i++) {
        printf(" %" PRId32, out[i]);
    }
    printf(" | %" PRId32 " %" PRId32 " %" PRId32 "\n", flags[0], flags[1], flags[2]);
    free(work);
    return 0;
}
`,
			wantStdout: "0 201 10 10 10 10 55 95 96 97 30 30 30 30 | 77 0 77\n",
			wantStops: []expectedError{
				{code: "R0201", line: 9, column: 9},
			},
			wantExit: 0,
		},

		// Case 6 (Thread of C 5a): Rules 35.9, 39.10, 39.12.
		// Start on main thread; exported function with parallel called on
		// another thread with the smallest aligned stack covering 4,262,208 and
		// a PROT_NONE guard page below it, then called again on a third thread
		// confirming sequential cross-thread visibility.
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
			"rp_map_soa":   2444,
		},
		"stop_par.chi": {
			"run_step":   608,
			"sp_run":     424,
			"sp_attempt": 952,
			"sp_r0511":   624,
		},
		"st4_par.chi":  {"st4_run": 608},
		"th_par.chi":   {"tp_init": 344, "tp_step": 592},
		"deep_par.chi": {"dp_run": 728},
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
				}
			}
		})
	}

	// Run the 39.10 example and the results/map/soa functions in the
	// interpreter as an ordinary program to confirm runtime semantics too.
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
