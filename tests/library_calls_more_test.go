package tests

import (
	"fmt"
	"strings"
	"testing"
)

func buildDeepBytesLibraryCase() libraryCallCase {
	var chi strings.Builder
	chi.WriteString("struct S1 {\n    v: Option[i32]\n}\n\n")
	for i := 2; i <= 999; i++ {
		fmt.Fprintf(&chi, "struct S%d {\n    v: S%d\n}\n\n", i, i-1)
	}
	// Line count so far: 999 structs * 4 lines = 3996 lines.
	// Line 3997: fn do_deep(x: i32) -> i32 {
	chi.WriteString(`fn do_deep(x: i32) -> i32 {
    arena a(32) {
        var out: List[u8] = alloc_list(mut a, 16)
        var s: S999 = zeroed()
        append_bytes(mut out, s)
        var at: i64 = 0
        let r: Option[S998] = read_bytes(out, mut at)
        match r {
            Some(v) {
                return i32(at) + x
            }
            None {
                return -1
            }
        }
    }
}

export "deep_start"

export "deep_run" fn deep_run(x: i32) -> i32 {
    return do_deep(x)
}
`)
	// deep_run is at line 3996 + 21 = 4017; `return do_deep(x)` is line 4018, col 12.
	return libraryCallCase{
		name:         "stack_deepest_type_33_35_6",
		needsPthread: true,
		noSanitize:   true,
		libs: []librarySource{
			{
				fileName:    "deep.chi",
				headerName:  "deep.h",
				wantDefined: []string{"deep_start", "deep_run"},
				chiSrc:      chi.String(),
				handHeader: `#ifndef CHIDOLI_HEADER_deep_start
#define CHIDOLI_HEADER_deep_start
#include <stdbool.h>
#include <stdint.h>
int32_t deep_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t deep_run(int32_t x, int32_t *result_);
#endif
`,
			},
		},
		cSrc: `#define _POSIX_C_SOURCE 200809L
#include "deep.h"
#include <inttypes.h>
#include <pthread.h>
#include <stdio.h>
#include <stdlib.h>

struct deep_ctx {
    void *work;
    int32_t rc_start_low;
    int32_t rc_start_exact;
    int32_t rc_stop;
    int32_t rc_start_ok;
    int32_t rc_ok;
    int32_t out_stop;
    int32_t out_ok;
};

static void *deep_worker(void *arg) {
    struct deep_ctx *c = (struct deep_ctx *)arg;
    // 35.6: d = 1000 (S999 has depth 1000), R = 65536 + 4096 * (1000 + 2) = 4169728.
    // cost(deep_run) = 256 + 4 + 4 + 4 + 4 = 272; R + 4 * 272 = 4170816.
    c->out_stop = 777;
    c->out_ok = 888;
    c->rc_start_low = deep_start(c->work, 64, 4170815);
    c->rc_start_exact = deep_start(c->work, 64, 4170816);
    c->rc_stop = deep_run(5, &c->out_stop);
    c->rc_start_ok = deep_start(c->work, 64, 4179008);
    c->rc_ok = deep_run(5, &c->out_ok);
    return NULL;
}

int main(void) {
    void *work = calloc(1, 64);
    if (!work) {
        return 2;
    }
    struct deep_ctx ctx;
    ctx.work = work;
    pthread_attr_t attr;
    if (pthread_attr_init(&attr) != 0) {
        free(work);
        return 2;
    }
    // Thread stack hardly larger than 4179008 (4179008 + ~80 KiB margin, multiple of 64 KiB).
    size_t stack_sz = 4259840;
    if (pthread_attr_setstacksize(&attr, stack_sz) != 0) {
        pthread_attr_destroy(&attr);
        free(work);
        return 2;
    }
    pthread_t th;
    if (pthread_create(&th, &attr, deep_worker, &ctx) != 0) {
        pthread_attr_destroy(&attr);
        free(work);
        return 2;
    }
    pthread_join(th, NULL);
    pthread_attr_destroy(&attr);

    printf("%d %d %d %" PRId32 " %d %d %" PRId32 "\n",
           (int)ctx.rc_start_low, (int)ctx.rc_start_exact,
           (int)ctx.rc_stop, ctx.out_stop,
           (int)ctx.rc_start_ok, (int)ctx.rc_ok, ctx.out_ok);
    free(work);
    return 0;
}
`,
		wantStdout: "-8 0 401 777 0 0 9\n",
		wantStops: []expectedError{
			{code: "R0401", line: 4018, column: 12},
		},
		wantExit: 0,
	}
}

func buildAllStopsCase() libraryCallCase {
	// Stop anchors in stop_kind (lines 14..101 of stops_more.chi).
	kindAnchors := []expectedError{
		{code: "R0101", line: 16, column: 21},
		{code: "R0102", line: 21, column: 18},
		{code: "R0103", line: 26, column: 18},
		{code: "R0104", line: 30, column: 20},
		{code: "R0201", line: 35, column: 19},
		{code: "R0301", line: 38, column: 9},
		{code: "R0401", line: 9, column: 12},
		{code: "R0501", line: 45, column: 9},
		{code: "R0502", line: 48, column: 9},
		{code: "R0503", line: 52, column: 28},
		{code: "R0504", line: 60, column: 13},
		{code: "R0505", line: 66, column: 21},
		{code: "R0506", line: 74, column: 22},
		{code: "R0508", line: 81, column: 22},
		{code: "R0509", line: 88, column: 13},
		{code: "R0510", line: 96, column: 13},
	}
	var wantStops []expectedError
	// 16 direct stops + 16 single-attempt stops + 16 nested-inner-catch stops.
	wantStops = append(wantStops, kindAnchors...)
	wantStops = append(wantStops, kindAnchors...)
	wantStops = append(wantStops, kindAnchors...)
	// 2 nested-outer-stop calls (R0102, R0301).
	wantStops = append(wantStops, kindAnchors[1], kindAnchors[5])
	// 1 inner-caught (R0102) followed by uncaught outer stop (R0301 at line 179).
	wantStops = append(wantStops, kindAnchors[1], expectedError{code: "R0301", line: 179, column: 5})
	// 4 stops in openings: R0501 (line 186), R0503 (line 189), R0102 (in stop_kind),
	// and caught R0102 inside opening attempt (in stop_kind).
	wantStops = append(wantStops,
		expectedError{code: "R0501", line: 186, column: 23},
		expectedError{code: "R0503", line: 189, column: 23},
		kindAnchors[1],
		kindAnchors[1],
	)
	var sanWantStops []expectedError
	for _, s := range wantStops {
		if s.code == "R0401" {
			continue
		}
		sanWantStops = append(sanWantStops, s)
	}

	return libraryCallCase{
		name: "stops_all_codes_attempts_nested_and_opening",
		libs: []librarySource{
			{
				fileName:   "stops_more.chi",
				headerName: "stops_more.h",
				wantDefined: []string{
					"sm_start", "sm_direct", "sm_attempt", "sm_nested_inner",
					"sm_nested_outer", "sm_inner_then_uncaught", "sm_open_stop", "sm_read_bag",
				},
				chiSrc: `struct Bag {
    p: Pool[i64]
}

fn recurse(n: i64) -> i64 {
    if n == 0 {
        return 0
    }
    return recurse(n - 1) + 1
}

fn stop_kind(kind: i32, x: mut i64) -> i64 {
    x += 10
    if kind == 1 {
        let hi: i64 = 9223372036854775807
        let ov = hi + 1
        return ov
    }
    if kind == 2 {
        let z: i64 = 0
        return 1 / z
    }
    if kind == 3 {
        let v: i64 = 1
        let sh: u64 = 64
        return v << sh
    }
    if kind == 4 {
        let neg: i64 = -1
        return i64(u8(neg))
    }
    if kind == 5 {
        let arr: [2]i64 = [1, 2]
        let idx: i64 = 2
        return arr[idx]
    }
    if kind == 6 {
        assert(false)
    }
    if kind == 7 {
        return recurse(100000)
    }
    if kind == 8 {
        let neg: i64 = -1
        arena a(neg) {}
    }
    if kind == 9 {
        arena a(1025) {}
    }
    if kind == 10 {
        arena a(8) {
            let s: []i64 = alloc_zeroed(mut a, 10)
            return s.len
        }
    }
    if kind == 11 {
        arena a(64) {
            var l: List[i64] = alloc_list(mut a, 1)
            append(mut l, 1)
            append(mut l, 2)
        }
    }
    if kind == 12 {
        arena a(64) {
            let bad: [1]u8 = [255]
            let s = copy_string(mut a, bad)
            return s.len
        }
    }
    if kind == 13 {
        arena a(128) {
            var p: Pool[i64] = alloc_pool(mut a, 1)
            let h1 = insert(mut p, 1)
            let h2 = insert(mut p, 2)
        }
    }
    if kind == 14 {
        arena a(256) {
            var m: Map[i64, i64] = alloc_map(mut a, 1)
            let o1 = put(mut m, 1, 1)
            let o2 = put(mut m, 2, 2)
        }
    }
    if kind == 15 {
        arena a(256) {
            var p: Pool[i64] = alloc_pool(mut a, 1)
            var sv: Saves[Pool[i64]] = alloc_saves(mut a, p, 1)
            restore(mut p, sv, 0)
        }
    }
    if kind == 16 {
        arena a(256) {
            var p1: Pool[i64] = alloc_pool(mut a, 1)
            var p2: Pool[i64] = alloc_pool(mut a, 1)
            var sv: Saves[Pool[i64]] = alloc_saves(mut a, p1, 1)
            save(mut sv, 0, p2)
        }
    }
    return 0
}

fn add_five(x: mut i64) -> i64 {
    x += 5
    return x
}

fn outer_catch_inner(a2: mut Arena, kind: i32, x: mut i64) -> i64 {
    x += 100
    match attempt(mut a2, stop_kind(kind, mut x)) {
        Ok(v) {
            return v
        }
        Err(stop) {
            return stop.code
        }
    }
}

fn outer_stop_after_inner(a2: mut Arena, kind: i32, x: mut i64) -> i64 {
    x += 100
    let ignored = attempt(mut a2, add_five(mut x))
    return stop_kind(kind, mut x)
}

export "sm_start"

export "sm_direct" fn direct(kind: i32, x: mut i64) -> i64 {
    return stop_kind(kind, mut x)
}

export "sm_attempt" fn in_attempt(kind: i32, x: mut i64) -> i64 {
    arena a(64) {
        match attempt(mut a, stop_kind(kind, mut x)) {
            Ok(v) {
                return v
            }
            Err(stop) {
                return stop.code
            }
        }
    }
}

export "sm_nested_inner" fn nested_inner(kind: i32, x: mut i64) -> i64 {
    arena a1(64) {
        arena a2(64) {
            match attempt(mut a1, outer_catch_inner(mut a2, kind, mut x)) {
                Ok(v) {
                    return v
                }
                Err(stop) {
                    return -stop.code
                }
            }
        }
    }
}

export "sm_nested_outer" fn nested_outer(kind: i32, x: mut i64) -> i64 {
    arena a1(64) {
        arena a2(64) {
            match attempt(mut a1, outer_stop_after_inner(mut a2, kind, mut x)) {
                Ok(v) {
                    return v
                }
                Err(stop) {
                    return stop.code
                }
            }
        }
    }
}

export "sm_inner_then_uncaught" fn inner_then_uncaught(x: mut i64) -> i64 {
    x += 100
    arena a(64) {
        let ignored = attempt(mut a, stop_kind(2, mut x))
    }
    assert(false)
    return x
}

export "sm_open_stop" fn open_stop(mem: mut Arena, kind: i32, x: mut i64) -> Bag {
    x += 10
    if kind == 1 {
        return Bag{p: alloc_pool(mut mem, -1)}
    }
    if kind == 2 {
        return Bag{p: alloc_pool(mut mem, 100)}
    }
    if kind == 3 {
        let ignored = stop_kind(2, mut x)
    }
    if kind == 4 {
        arena a(64) {
            let ignored = attempt(mut a, stop_kind(2, mut x))
        }
    }
    return Bag{p: alloc_pool(mut mem, 1)}
}

export "sm_read_bag" fn read_bag(b: ref Bag) -> i64 {
    return b.p.rows.len
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_sm_start
#define CHIDOLI_HEADER_sm_start
#include <stdbool.h>
#include <stdint.h>
struct Bag;
int32_t sm_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t sm_direct(int32_t kind, int64_t *x, int64_t *result_);
int32_t sm_attempt(int32_t kind, int64_t *x, int64_t *result_);
int32_t sm_nested_inner(int32_t kind, int64_t *x, int64_t *result_);
int32_t sm_nested_outer(int32_t kind, int64_t *x, int64_t *result_);
int32_t sm_inner_then_uncaught(int64_t *x, int64_t *result_);
int32_t sm_open_stop(void *mem, int64_t mem_len_, int32_t kind, int64_t *x, struct Bag **result_);
int32_t sm_read_bag(const struct Bag *b, int64_t *result_);
#endif
`,
			},
		},
		cSrc: `#include "stops_more.h"
#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>

int main(void) {
    void *work = malloc(1024);
    void *blk = malloc(256);
    if (!work || !blk) {
        return 2;
    }
    int32_t rc = sm_start(work, 1024, 1048576);
    printf("start: %d\n", (int)rc);

    static const int32_t want_codes[16] = {
        101, 102, 103, 104, 201, 301, 401, 501,
        502, 503, 504, 505, 506, 508, 509, 510,
    };

    // Direct: each stop returns code, leaves result_ unchanged, keeps mut x + 10.
    // Kind 7 (R0401) is omitted under AddressSanitizer (14.7, 35.12).
    int direct_ok = 1;
    for (int32_t k = 1; k <= 16; k++) {
#ifdef CHIDOLI_SANITIZED
        if (k == 7) {
            continue;
        }
#endif
        int64_t x = k;
        int64_t res = 900 + k;
        int32_t r = sm_direct(k, &x, &res);
        if (r != want_codes[k - 1] || x != k + 10 || res != 900 + k) {
            direct_ok = 0;
        }
    }
    printf("direct: %d\n", direct_ok);

    // Single attempt: returns 0, result_ = stop code, mut x restored to k.
    int attempt_ok = 1;
    for (int32_t k = 1; k <= 16; k++) {
#ifdef CHIDOLI_SANITIZED
        if (k == 7) {
            continue;
        }
#endif
        int64_t x = k;
        int64_t res = -1;
        int32_t r = sm_attempt(k, &x, &res);
        if (r != 0 || x != k || res != want_codes[k - 1]) {
            attempt_ok = 0;
        }
    }
    printf("attempt: %d\n", attempt_ok);

    // Nested attempts (inner catches, outer keeps): returns 0, result_ = code, x = k + 100.
    int nested_in_ok = 1;
    for (int32_t k = 1; k <= 16; k++) {
#ifdef CHIDOLI_SANITIZED
        if (k == 7) {
            continue;
        }
#endif
        int64_t x = k;
        int64_t res = -1;
        int32_t r = sm_nested_inner(k, &x, &res);
        if (r != 0 || x != k + 100 || res != want_codes[k - 1]) {
            nested_in_ok = 0;
        }
    }
    printf("nested_in: %d\n", nested_in_ok);

    // Nested attempts (inner succeeds +5, outer stops): returns 0, result_ = code, x restored.
    int64_t x1 = 7, res1 = -1;
    int32_t r1 = sm_nested_outer(2, &x1, &res1);
    int64_t x2 = 8, res2 = -1;
    int32_t r2 = sm_nested_outer(6, &x2, &res2);
    printf("nested_out: %d %" PRId64 " %" PRId64 " %d %" PRId64 " %" PRId64 "\n",
           (int)r1, x1, res1, (int)r2, x2, res2);

    // Inner catches R0102, outer stops uncaught R0301: returns 301, x = 109, result_ unchanged.
    int64_t x3 = 9, res3 = 555;
    int32_t r3 = sm_inner_then_uncaught(&x3, &res3);
    printf("in_uncaught: %d %" PRId64 " %" PRId64 "\n", (int)r3, x3, res3);

    // Stops in an opening (501, 503, 102) and attempt inside opening (0).
    // Check a distinct result sentinel immediately after each refused read.
    struct Bag *sentinel = (struct Bag *)work;
    struct Bag *bag = sentinel;
    int64_t ox = 1;
    int32_t ro1 = sm_open_stop(blk, 256, 1, &ox, &bag);
    int64_t rlen1 = -11;
    int32_t rr1 = sm_read_bag((const struct Bag *)blk, &rlen1);
    int keep1 = (bag == sentinel);
    int64_t ox1 = ox;

    ox = 2;
    int32_t ro2 = sm_open_stop(blk, 256, 2, &ox, &bag);
    int64_t rlen2 = -12;
    int32_t rr2 = sm_read_bag((const struct Bag *)blk, &rlen2);
    int keep2 = (bag == sentinel);
    int64_t ox2 = ox;

    ox = 3;
    int32_t ro3 = sm_open_stop(blk, 256, 3, &ox, &bag);
    int64_t rlen3 = -13;
    int32_t rr3 = sm_read_bag((const struct Bag *)blk, &rlen3);
    int keep3 = (bag == sentinel);
    int64_t ox3 = ox;

    ox = 4;
    int32_t ro4 = sm_open_stop(blk, 256, 4, &ox, &bag);
    int64_t rlen4 = -14;
    int32_t rr4 = sm_read_bag(bag, &rlen4);
    printf("open_stops: %d %d %" PRId64 " %d %" PRId64 " %d %d %" PRId64 " %d %" PRId64 " %d %d %" PRId64 " %d %" PRId64 " %d %d %" PRId64 " %d %" PRId64 "\n",
           (int)ro1, (int)rr1, rlen1, keep1, ox1,
           (int)ro2, (int)rr2, rlen2, keep2, ox2,
           (int)ro3, (int)rr3, rlen3, keep3, ox3,
           (int)ro4, (void *)bag == blk, ox, (int)rr4, rlen4);

    free(blk);
    free(work);
    return 0;
}
`,
		wantStdout: "" +
			"start: 0\n" +
			"direct: 1\n" +
			"attempt: 1\n" +
			"nested_in: 1\n" +
			"nested_out: 0 7 102 0 8 301\n" +
			"in_uncaught: 301 109 555\n" +
			"open_stops: 501 -7 -11 1 11 503 -7 -12 1 12 102 -7 -13 1 23 0 1 14 0 0\n",
		wantStops:    wantStops,
		sanWantStops: sanWantStops,
		wantExit:     0,
	}
}

var libraryCallMoreCases = []libraryCallCase{
	// Case 1 (Item 1): Rules 35.6, 35.7, 35.9, 10.4.
	// Threads ordered strictly by mutexes and conditions: second thread while
	// first is inside an external function gives -1, third thread while first
	// still runs gives -1 too, then after first returns another thread succeeds
	// and sees the updated state.
	{
		name:         "threads_35_6_35_7",
		needsPthread: true,
		libs: []librarySource{
			{
				fileName:       "threads.chi",
				headerName:     "threads.h",
				buildArgs:      []string{"--virtual-clock"},
				wantDefined:    []string{"th_start", "th_open", "th_run", "th_read", "th_tick", "th_arena64"},
				allowedExterns: []string{"th_hold"},
				chiSrc: `struct Box {
    p: Pool[i64]
    val: i64
}

extern "th_hold" fn th_hold(x: i64) -> i64

export "th_start"

export "th_open" fn open_box(mem: mut Arena, cap: i64, v: i64) -> Box {
    return Box{p: alloc_pool(mut mem, cap), val: v}
}

export "th_run" fn run_box(b: mut Box, x: i64) -> i64 {
    b.val += x
    let r = th_hold(b.val)
    b.val += r
    return b.val
}

export "th_read" fn read_box(b: ref Box) -> i64 {
    return b.val
}

export "th_tick" fn tick() -> i64 {
    return clock_ns()
}

export "th_arena64" fn arena64() -> i64 {
    arena a(64) {
        return 64
    }
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_th_start
#define CHIDOLI_HEADER_th_start
#include <stdbool.h>
#include <stdint.h>
struct Box;
int64_t th_hold(int64_t x);
int32_t th_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t th_open(void *mem, int64_t mem_len_, int64_t cap, int64_t v, struct Box **result_);
int32_t th_run(struct Box *b, int64_t x, int64_t *result_);
int32_t th_read(const struct Box *b, int64_t *result_);
int32_t th_tick(int64_t *result_);
int32_t th_arena64(int64_t *result_);
#endif
`,
			},
		},
		cSrc: `#define _POSIX_C_SOURCE 200809L
#include "threads.h"
#include <inttypes.h>
#include <pthread.h>
#include <stdio.h>
#include <stdlib.h>

static pthread_mutex_t g_mu = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t g_cv = PTHREAD_COND_INITIALIZER;
static int g_stage = 0;

static struct Box *g_box = NULL;
static void *g_work = NULL;

static int32_t g_t1_rc = -99;
static int64_t g_t1_val = -99;
static int32_t g_t2_read = -99;
static int64_t g_t2_dummy = -99;
static int32_t g_t2_start = -99;
static int32_t g_t3_read = -99;
static int64_t g_t3_dummy = -99;
static int32_t g_t3_start = -99;
static int32_t g_t4_read = -99;
static int64_t g_t4_val = -99;
static int32_t g_t4_arena = -99;
static int64_t g_t4_ar_val = -99;
static int32_t g_t4_tick = -99;
static int64_t g_t4_clk = -99;
static int32_t g_t4_start = -99;

int64_t th_hold(int64_t x) {
    pthread_mutex_lock(&g_mu);
    g_stage = 1;
    pthread_cond_broadcast(&g_cv);
    while (g_stage < 3) {
        pthread_cond_wait(&g_cv, &g_mu);
    }
    pthread_mutex_unlock(&g_mu);
    return x + 5;
}

static void *worker1(void *arg) {
    (void)arg;
    g_t1_rc = th_run(g_box, 5, &g_t1_val);
    // If th_run was wrongly refused, th_hold never ran; wake the other threads
    // so the program ends with wrong output instead of waiting forever.
    pthread_mutex_lock(&g_mu);
    if (g_stage < 1) {
        g_stage = 3;
        pthread_cond_broadcast(&g_cv);
    }
    pthread_mutex_unlock(&g_mu);
    return NULL;
}

static void *worker2(void *arg) {
    (void)arg;
    pthread_mutex_lock(&g_mu);
    while (g_stage < 1) {
        pthread_cond_wait(&g_cv, &g_mu);
    }
    pthread_mutex_unlock(&g_mu);

    int64_t dummy = 777;
    g_t2_read = th_read(g_box, &dummy);
    g_t2_dummy = dummy;
    // Different valid arguments (NULL, 0) from the first start (g_work, 256) so
    // worker4 can confirm that this refused start changed nothing.
    g_t2_start = th_start(NULL, 0, 1048576);

    pthread_mutex_lock(&g_mu);
    if (g_stage < 2) {
        g_stage = 2;
        pthread_cond_broadcast(&g_cv);
    }
    pthread_mutex_unlock(&g_mu);
    return NULL;
}

static void *worker3(void *arg) {
    (void)arg;
    pthread_mutex_lock(&g_mu);
    while (g_stage < 2) {
        pthread_cond_wait(&g_cv, &g_mu);
    }
    pthread_mutex_unlock(&g_mu);

    int64_t dummy = 888;
    g_t3_read = th_read(g_box, &dummy);
    g_t3_dummy = dummy;
    g_t3_start = th_start(NULL, -1, 0);

    pthread_mutex_lock(&g_mu);
    if (g_stage < 3) {
        g_stage = 3;
        pthread_cond_broadcast(&g_cv);
    }
    pthread_mutex_unlock(&g_mu);
    return NULL;
}

static void *worker4(void *arg) {
    (void)arg;
    g_t4_read = th_read(g_box, &g_t4_val);
    g_t4_arena = th_arena64(&g_t4_ar_val);
    g_t4_tick = th_tick(&g_t4_clk);
    g_t4_start = th_start(g_work, 128, 1048576);
    return NULL;
}

int main(void) {
    g_work = calloc(1, 256);
    void *blk = malloc(256);
    if (!g_work || !blk) {
        return 2;
    }
    int32_t rc_s = th_start(g_work, 256, 1048576);
    int32_t rc_o = th_open(blk, 256, 1, 10, &g_box);
    int64_t t0 = -1;
    int32_t rc_t0 = th_tick(&t0);

    // 35.9: each thread must have at least the told stack (1048576) plus margin
    // (or the 8 GiB stack of 14.7 under AddressSanitizer).
    pthread_attr_t attr;
    if (pthread_attr_init(&attr) != 0) {
        return 2;
    }
#ifdef CHIDOLI_SANITIZED
    size_t th_stack = (size_t)8 * 1024 * 1024 * 1024;
#else
    size_t th_stack = 2097152;
#endif
    if (pthread_attr_setstacksize(&attr, th_stack) != 0) {
        pthread_attr_destroy(&attr);
        return 2;
    }

    pthread_t t1, t2, t3, t4;
    if (pthread_create(&t1, &attr, worker1, NULL) != 0 ||
        pthread_create(&t2, &attr, worker2, NULL) != 0 ||
        pthread_create(&t3, &attr, worker3, NULL) != 0) {
        pthread_attr_destroy(&attr);
        return 2;
    }
    pthread_join(t1, NULL);
    pthread_join(t2, NULL);
    pthread_join(t3, NULL);

    if (pthread_create(&t4, &attr, worker4, NULL) != 0) {
        pthread_attr_destroy(&attr);
        return 2;
    }
    pthread_join(t4, NULL);
    pthread_attr_destroy(&attr);

    printf("init: %d %d %d %" PRId64 "\n", (int)rc_s, (int)rc_o, (int)rc_t0, t0);
    printf("t1: %d %" PRId64 "\n", (int)g_t1_rc, g_t1_val);
    printf("t2: %d %" PRId64 " %d\n", (int)g_t2_read, g_t2_dummy, (int)g_t2_start);
    printf("t3: %d %" PRId64 " %d\n", (int)g_t3_read, g_t3_dummy, (int)g_t3_start);
    printf("t4: %d %" PRId64 " %d %" PRId64 " %d %" PRId64 " %d\n",
           (int)g_t4_read, g_t4_val, (int)g_t4_arena, g_t4_ar_val,
           (int)g_t4_tick, g_t4_clk, (int)g_t4_start);

    free(blk);
    free(g_work);
    return 0;
}
`,
		wantStdout: "" +
			"init: 0 0 0 0\n" +
			"t1: 0 35\n" +
			"t2: -1 777 -1\n" +
			"t3: -1 888 -1\n" +
			"t4: 0 35 0 64 0 1000 0\n",
		wantStops: nil,
		wantExit:  0,
	},

	// Case 2 (Item 2): Rules 35.1, 35.5, 35.10, 27.6.
	// Exported names, struct/world tags, parameters and fields that system
	// headers define as macros, with the generated header compiled with the C
	// program.
	{
		name: "names_macros_27_6_35_5",
		libs: []librarySource{
			{
				fileName:   "names.chi",
				headerName: "names.h",
				wantDefined: []string{
					"SEEK_SET", "BUFSIZ", "EOF", "EINVAL", "SIGINT",
					"NAN", "INFINITY", "PRId64", "ENOMEM", "offsetof", "assert",
				},
				chiSrc: `struct EOF {
    errno: i32
    offsetof: i32
    assert: i32
    isnan: i32
    isinf: i32
    signbit: i32
    fpclassify: i32
    stdin: i32
    stdout: i32
    stderr: i32
    setjmp: i32
    atomic_x: i32
    item_t: i32
}

struct SIGINT {
    v: i32
}

struct EINVAL {
    v: i32
}

struct PRId64 {
    v: i32
}

struct NULL {
    p: Pool[i64]
    tag: i64
}

export "SEEK_SET"

export "BUFSIZ" fn f_bufsiz(e: ref EOF, errno: i32, offsetof: i32) -> i32 {
    return e.errno + e.offsetof + e.assert + e.isnan + e.isinf + e.signbit + e.fpclassify + e.stdin + e.stdout + e.stderr + e.setjmp + e.atomic_x + e.item_t + errno + offsetof
}

export "EOF" fn f_eof(s: ref SIGINT, signbit: i32) -> i32 {
    return s.v + signbit
}

export "EINVAL" fn f_einval(e: ref EINVAL, isnan: i32) -> i32 {
    return e.v + isnan
}

export "SIGINT" fn f_sigint(p: ref PRId64, isinf: i32) -> i32 {
    return p.v + isinf
}

export "NAN" fn f_nan(stderr: i32) -> i32 {
    return stderr + 1
}

export "INFINITY" fn f_inf(setjmp: i32) -> i32 {
    return setjmp + 2
}

export "PRId64" fn f_pri(errno: ref str, atomic_s: ref str) -> i64 {
    return errno.len + atomic_s.len
}

export "ENOMEM" fn f_enomem(mem: mut Arena, tag: i64) -> NULL {
    return NULL{p: alloc_pool(mut mem, 1), tag: tag}
}

export "offsetof" fn f_offsetof(w: ref NULL) -> i64 {
    return w.tag
}

export "assert" fn f_assert(atomic_n: i32, item_t: i32) -> i32 {
    return atomic_n + item_t
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_SEEK_SET
#define CHIDOLI_HEADER_SEEK_SET
#include <stdbool.h>
#include <stdint.h>
struct struct_EOF {
    int32_t errno_;
    int32_t offsetof_;
    int32_t assert_;
    int32_t isnan_;
    int32_t isinf_;
    int32_t signbit_;
    int32_t fpclassify_;
    int32_t stdin_;
    int32_t stdout_;
    int32_t stderr_;
    int32_t setjmp_;
    int32_t atomic_x__;
    int32_t item_t_;
};
struct struct_SIGINT {
    int32_t v;
};
struct struct_EINVAL {
    int32_t v;
};
struct struct_PRId64 {
    int32_t v;
};
struct struct_NULL;
int32_t SEEK_SET(void *memory, int64_t memory_len_, int64_t stack);
int32_t BUFSIZ(const struct struct_EOF *e, int32_t errno_, int32_t offsetof_, int32_t *result_);
int32_t EOF(const struct struct_SIGINT *s, int32_t signbit_, int32_t *result_);
int32_t EINVAL(const struct struct_EINVAL *e, int32_t isnan_, int32_t *result_);
int32_t SIGINT(const struct struct_PRId64 *p, int32_t isinf_, int32_t *result_);
int32_t NAN(int32_t stderr_, int32_t *result_);
int32_t INFINITY(int32_t setjmp_, int32_t *result_);
int32_t PRId64(const uint8_t *errno_, int64_t errno_len_, const uint8_t *atomic_s__, int64_t atomic_s_len_, int64_t *result_);
int32_t ENOMEM(void *mem, int64_t mem_len_, int64_t tag, struct struct_NULL **result_);
int32_t offsetof(const struct struct_NULL *w, int64_t *result_);
int32_t assert(int32_t atomic_n__, int32_t item_t_, int32_t *result_);
#endif
`,
			},
		},
		extraC: []cSource{
			{
				fileName: "wrappers.c",
				// Includes only the generated header (no conflicting system
				// headers) and exposes ordinary wrapper names to main.c
				// (35.1, 35.12, C11 7.1.3).
				src: `#include "names.h"
#include "names.h"

int32_t wrap_start(void *m, int64_t n, int64_t s) { return SEEK_SET(m, n, s); }
int32_t wrap_bufsiz(const int32_t vals[13], int32_t a, int32_t b, int32_t *r) {
    struct struct_EOF e;
    e.errno_ = vals[0];
    e.offsetof_ = vals[1];
    e.assert_ = vals[2];
    e.isnan_ = vals[3];
    e.isinf_ = vals[4];
    e.signbit_ = vals[5];
    e.fpclassify_ = vals[6];
    e.stdin_ = vals[7];
    e.stdout_ = vals[8];
    e.stderr_ = vals[9];
    e.setjmp_ = vals[10];
    e.atomic_x__ = vals[11];
    e.item_t_ = vals[12];
    return BUFSIZ(&e, a, b, r);
}
int32_t wrap_eof(int32_t v, int32_t a, int32_t *r) {
    struct struct_SIGINT s = {v};
    return EOF(&s, a, r);
}
int32_t wrap_einval(int32_t v, int32_t a, int32_t *r) {
    struct struct_EINVAL e = {v};
    return EINVAL(&e, a, r);
}
int32_t wrap_sigint(int32_t v, int32_t a, int32_t *r) {
    struct struct_PRId64 p = {v};
    return SIGINT(&p, a, r);
}
int32_t wrap_nan(int32_t a, int32_t *r) { return NAN(a, r); }
int32_t wrap_inf(int32_t a, int32_t *r) { return INFINITY(a, r); }
int32_t wrap_pri(const uint8_t *a, int64_t al, const uint8_t *b, int64_t bl, int64_t *r) { return PRId64(a, al, b, bl, r); }
int32_t wrap_open(void *m, int64_t ml, int64_t tag, void **r) {
    struct struct_NULL *w = 0;
    int32_t rc = ENOMEM(m, ml, tag, &w);
    if (rc == 0) {
        *r = w;
    }
    return rc;
}
int32_t wrap_read(const void *w, int64_t *r) { return offsetof((const struct struct_NULL *)w, r); }
int32_t wrap_assert(int32_t a, int32_t b, int32_t *r) { return assert(a, b, r); }
`,
			},
		},
		cSrc: `#include <assert.h>
#include <errno.h>
#include <inttypes.h>
#include <math.h>
#include <setjmp.h>
#include <signal.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>

int32_t wrap_start(void *m, int64_t n, int64_t s);
int32_t wrap_bufsiz(const int32_t vals[13], int32_t a, int32_t b, int32_t *r);
int32_t wrap_eof(int32_t v, int32_t a, int32_t *r);
int32_t wrap_einval(int32_t v, int32_t a, int32_t *r);
int32_t wrap_sigint(int32_t v, int32_t a, int32_t *r);
int32_t wrap_nan(int32_t a, int32_t *r);
int32_t wrap_inf(int32_t a, int32_t *r);
int32_t wrap_pri(const uint8_t *a, int64_t al, const uint8_t *b, int64_t bl, int64_t *r);
int32_t wrap_open(void *m, int64_t ml, int64_t tag, void **r);
int32_t wrap_read(const void *w, int64_t *r);
int32_t wrap_assert(int32_t a, int32_t b, int32_t *r);

int main(void) {
    void *blk = malloc(256);
    if (!blk) {
        return 2;
    }
    int32_t rc_s = wrap_start(NULL, 0, 1048576);

    int32_t e_vals[13] = {1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13};
    void *w = NULL;
    uint8_t s1[2] = {'o', 'k'};
    uint8_t s2[3] = {'a', 'b', 'c'};

    int32_t r_buf = 0, r_eof = 0, r_ein = 0, r_sig = 0, r_nan = 0, r_inf = 0, r_ass = 0;
    int64_t r_pri = 0, r_tag = 0;

    int32_t c1 = wrap_bufsiz(e_vals, 14, 15, &r_buf);
    int32_t c2 = wrap_eof(20, 2, &r_eof);
    int32_t c3 = wrap_einval(30, 3, &r_ein);
    int32_t c4 = wrap_sigint(40, 4, &r_sig);
    int32_t c5 = wrap_nan(5, &r_nan);
    int32_t c6 = wrap_inf(6, &r_inf);
    int32_t c7 = wrap_pri(s1, 2, s2, 3, &r_pri);
    int32_t c8 = wrap_open(blk, 256, 777, &w);
    int32_t c9 = wrap_read(w, &r_tag);
    int32_t c10 = wrap_assert(10, 20, &r_ass);

    int32_t ok = rc_s | c1 | c2 | c3 | c4 | c5 | c6 | c7 | c8 | c9 | c10;
    printf("%d %" PRId32 " %" PRId32 " %" PRId32 " %" PRId32 " %" PRId32 " %" PRId32 " %" PRId64 " %" PRId64 " %" PRId32 "\n",
           (int)ok, r_buf, r_eof, r_ein, r_sig, r_nan, r_inf, r_pri, r_tag, r_ass);

    free(blk);
    return 0;
}
`,
		wantStdout: "0 120 22 33 44 6 8 5 777 30\n",
		wantStops:  nil,
		wantExit:   0,
	},

	// Case 3 (Item 3): Rules 35.3, 35.6, 35.7, 35.8, 35.9, 10.10, 12.4, 20.4.
	// A ref to a world after output that failed; a handle from before a new
	// opening in the same block, used after it; another type opened over a
	// world that is still open; every opening's block just long enough and one
	// byte short.
	{
		name: "worlds_ref_output_handles_reopen_and_sizes",
		libs: []librarySource{
			{
				fileName:   "worlds_more.chi",
				headerName: "worlds_more.h",
				wantDefined: []string{
					"wm_start", "wm_open_a", "wm_open_b", "wm_get_a", "wm_get_b",
					"wm_print_ref_mut", "wm_insert_save", "wm_insert_own", "wm_lookup",
				},
				chiSrc: `struct WorldA {
    p: Pool[i64]
    tag: i64
}

struct WorldB {
    q: Pool[u8]
    saved: Handle[i64]
    tag: i32
}

export "wm_start"

export "wm_open_a" fn open_a(mem: mut Arena, cap: i64, tag: i64) -> WorldA {
    return WorldA{p: alloc_pool(mut mem, cap), tag: tag}
}

export "wm_open_b" fn open_b(mem: mut Arena, cap: i64, tag: i32) -> WorldB {
    return WorldB{q: alloc_pool(mut mem, cap), saved: zeroed(), tag: tag}
}

export "wm_get_a" fn get_a(w: ref WorldA) -> i64 {
    return w.tag
}

export "wm_get_b" fn get_b(w: ref WorldB) -> i32 {
    return w.tag
}

export "wm_print_ref_mut" fn print_ref_mut(r: ref WorldA, m: mut WorldA) -> i64 {
    print(1)
    return r.tag + m.tag
}

export "wm_insert_save" fn insert_save(a: mut WorldA, holder: mut WorldB, v: i64) -> i64 {
    holder.saved = insert(mut a.p, v)
    return a.p.rows.len
}

export "wm_insert_own" fn insert_own(a: mut WorldA, v: i64) -> i64 {
    let h = insert(mut a.p, v)
    match get(a.p, h) {
        Some(x) {
            return x
        }
        None {
            return -1
        }
    }
}

export "wm_lookup" fn lookup(a: ref WorldA, holder: ref WorldB) -> i64 {
    match get(a.p, holder.saved) {
        Some(x) {
            return x
        }
        None {
            return 0
        }
    }
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_wm_start
#define CHIDOLI_HEADER_wm_start
#include <stdbool.h>
#include <stdint.h>
struct WorldA;
struct WorldB;
int32_t wm_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t wm_open_a(void *mem, int64_t mem_len_, int64_t cap, int64_t tag, struct WorldA **result_);
int32_t wm_open_b(void *mem, int64_t mem_len_, int64_t cap, int32_t tag, struct WorldB **result_);
int32_t wm_get_a(const struct WorldA *w, int64_t *result_);
int32_t wm_get_b(const struct WorldB *w, int32_t *result_);
int32_t wm_print_ref_mut(const struct WorldA *r, struct WorldA *m, int64_t *result_);
int32_t wm_insert_save(struct WorldA *a, struct WorldB *holder, int64_t v, int64_t *result_);
int32_t wm_insert_own(struct WorldA *a, int64_t v, int64_t *result_);
int32_t wm_lookup(const struct WorldA *a, const struct WorldB *holder, int64_t *result_);
#endif
`,
			},
		},
		cSrc: `#define _POSIX_C_SOURCE 200809L
#include "worlds_more.h"
#include <inttypes.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>

int main(void) {
    void *b1 = malloc(512);
    void *b2 = malloc(512);
    void *b3 = malloc(512);
    if (!b1 || !b2 || !b3) {
        return 2;
    }
    int32_t rc = wm_start(NULL, 0, 1048576);
    printf("start: %d\n", (int)rc);

    struct WorldA *a1 = NULL, *a2 = NULL;
    struct WorldB *holder = NULL, *wb = NULL;
    int64_t v64 = -1;
    int32_t v32 = -1;

    // 1. A ref world stays open after -103 output failure; mut world is closed.
    int32_t r1 = wm_open_a(b1, 512, 2, 10, &a1);
    int32_t r2 = wm_open_a(b2, 512, 2, 20, &a2);
    fflush(stdout);
    int saved_out = dup(1);
    if (saved_out < 0) {
        return 2;
    }
    signal(SIGPIPE, SIG_IGN);
    int pfd[2];
    if (pipe(pfd) != 0) {
        return 2;
    }
    close(pfd[0]);
    if (dup2(pfd[1], 1) < 0) {
        return 2;
    }
    close(pfd[1]);

    int64_t pres = 999;
    int32_t r_fail = wm_print_ref_mut(a1, a2, &pres);

    if (dup2(saved_out, 1) < 0) {
        return 2;
    }
    close(saved_out);

    int64_t tag1 = -1, tag2 = -1;
    int32_t r_ref = wm_get_a(a1, &tag1);
    int32_t r_mut = wm_get_a(a2, &tag2);
    printf("out_ref: %d %d %d %" PRId64 " %d %" PRId64 " %d\n",
           (int)r1, (int)r2, (int)r_fail, pres, (int)r_ref, tag1, (int)r_mut);

    // 2. Handle from before a new opening in the same block, used after it.
    int32_t rh = wm_open_b(b3, 512, 1, 5, &holder);
    int64_t n1 = 0, before_v = -1, own_v = -1, after_v = -1;
    int32_t ri = wm_insert_save(a1, holder, 111, &n1);
    int32_t rl1 = wm_lookup(a1, holder, &before_v);
    int32_t r_reopen = wm_open_a(b1, 512, 2, 15, &a1);
    int32_t r_own = wm_insert_own(a1, 222, &own_v);
    int32_t rl2 = wm_lookup(a1, holder, &after_v);
    printf("old_handle: %d %d %d %" PRId64 " %d %d %" PRId64 " %d %" PRId64 "\n",
           (int)rh, (int)ri, (int)rl1, before_v, (int)r_reopen,
           (int)r_own, own_v, (int)rl2, after_v);

    // 3. Another type opened over a world that is still open, and a failing
    // opening over a still-open world closes the old world.
    int32_t r_over = wm_open_b(b1, 512, 2, 77, &wb);
    int32_t r_gb = wm_get_b(wb, &v32);
    int32_t r_old_a = wm_get_a((const struct WorldA *)wb, &v64);
    int32_t r_back_a = wm_open_a(b1, 512, 1, 33, &a1);
    struct WorldB *keep = holder;
    int32_t r_stop_over = wm_open_b(b1, 512, -1, 88, &keep);
    int32_t r_closed_a = wm_get_a(a1, &v64);
    printf("over_open: %d %d %" PRId32 " %d %d %d %d %d\n",
           (int)r_over, (int)r_gb, v32, (int)r_old_a,
           (int)r_back_a, (int)r_stop_over, keep == holder, (int)r_closed_a);

    // 4. Every opening's block just long enough and one byte short (35.3, 20.4).
    // WorldA: s = 48 -> 32+s = 80; cap=3 -> 32+48 + round8(36)=40 + 24 = 144.
    int32_t sa1 = wm_open_a(b1, 79, 0, 1, &a1);
    int32_t sa2 = wm_open_a(b1, 80, 0, 1, &a1);
    int32_t sa3 = wm_open_a(b1, 144, 3, 2, &a1);
    int32_t sa4 = wm_open_a(b1, 143, 3, 3, &a1);
    printf("size_a: %d %d %d %d\n", (int)sa1, (int)sa2, (int)sa3, (int)sa4);

    // WorldB: s = 56 -> 32+s = 88; cap=5 -> 32+56 + round8(60)=64 + 5 = 157.
    int32_t sb1 = wm_open_b(b2, 87, 0, 1, &wb);
    int32_t sb2 = wm_open_b(b2, 88, 0, 1, &wb);
    int32_t sb3 = wm_open_b(b2, 157, 5, 2, &wb);
    int32_t sb4 = wm_open_b(b2, 156, 5, 3, &wb);
    printf("size_b: %d %d %d %d\n", (int)sb1, (int)sb2, (int)sb3, (int)sb4);

    free(b3);
    free(b2);
    free(b1);
    return 0;
}
`,
		wantStdout: "" +
			"start: 0\n" +
			"out_ref: 0 0 -103 999 0 10 -7\n" +
			"old_handle: 0 0 0 111 0 0 222 0 0\n" +
			"over_open: 0 0 77 -7 0 501 1 -7\n" +
			"size_a: -4 0 0 503\n" +
			"size_b: -4 0 0 503\n",
		wantStops: []expectedError{
			{code: "R0501", line: 19, column: 22},
			{code: "R0503", line: 15, column: 22},
			{code: "R0503", line: 19, column: 22},
		},
		wantExit: 0,
	},

	// Case 4 (Item 4): Rules 35.7, 35.8, 11.2, 13.2, 34.4, 34.5, 34.6.
	buildAllStopsCase(),

	// Case 5 (Item 5): Rules 35.7, 35.9, 5.5.
	// All pairs of kinds (number mut, slice ref, slice mut, string, C value,
	// world, block, work block, place of result) not covered in the first file,
	// by as few bytes as their alignments allow (1 byte where alignments allow)
	// and by none (directly adjacent).
	// Omitted by specification:
	// - WK + WL: needs a start whose work block overlaps an open world, which
	//   35.9 forbids, so nothing is promised.
	// - WL + ST and WK + ST: UTF-8 is checked before overlap (35.7), and bytes
	//   of an opened world or the work block have no promised value, so -5
	//   would also be right.
	{
		name: "overlaps_all_pairs_35_7",
		libs: []librarySource{
			{
				fileName:   "overlaps.chi",
				headerName: "overlaps.h",
				wantDefined: []string{
					"ov_start", "ov_open", "ov_open_with", "ov_nm_nm",
					"ov_nm_sr_sm_st", "ov_nm_cv", "ov_cv_cv", "ov_sr_st_cv",
					"ov_sm_sm_st_cv", "ov_wl_all", "ov_wl_wl", "ov_wl_mm",
					"ov_wl_u8", "ov_u8_res",
				},
				chiSrc: `struct Pair {
    a: i32
    b: i32
}

struct W {
    p: Pool[i64]
    tag: i64
}

export "ov_start"

export "ov_open" fn open_w(mem: mut Arena, tag: i64) -> W {
    return W{p: alloc_pool(mut mem, 1), tag: tag}
}

export "ov_open_with" fn open_with(
    mem: mut Arena,
    nm: mut i32,
    sr: ref []u8,
    sm: mut []u8,
    st: ref str,
    cv: mut Pair,
    wr: ref W,
) -> W {
    nm += 1
    if sm.len > 0 {
        sm[0] = 1
    }
    cv.a += 1
    return W{p: alloc_pool(mut mem, 1), tag: sr.len + st.len + wr.tag}
}

export "ov_nm_nm" fn nm_nm(a: mut i32, b: mut i32) -> i32 {
    a += 1
    b += 2
    return a + b
}

export "ov_nm_sr_sm_st" fn nm_sr_sm_st(
    nm: mut i32,
    sr: ref []u8,
    sm: mut []u8,
    st: ref str,
) -> u8 {
    nm += 1
    if sm.len > 0 {
        sm[0] = 2
    }
    return u8((sr.len + st.len) % 256)
}

export "ov_nm_cv" fn nm_cv(nm: mut i32, cr: ref Pair, cm: mut Pair) -> i32 {
    nm += 1
    cm.a += cr.b
    return nm + cm.a
}

export "ov_cv_cv" fn cv_cv(a: ref Pair, b: mut Pair, c: mut Pair) -> u8 {
    b.a += a.a
    c.b += a.b
    return u8((b.a + c.b) & 255)
}

export "ov_sr_st_cv" fn sr_st_cv(sr: ref []i32, st: ref str, cr: ref Pair, cm: mut Pair) -> i32 {
    cm.a += cr.a
    return i32(sr.len + st.len) + cm.a
}

export "ov_sm_sm_st_cv" fn sm_sm_st_cv(
    s1: mut []u8,
    s2: mut []u8,
    st: ref str,
    cr: ref Pair,
    cm: mut Pair,
) -> u8 {
    if s1.len > 0 {
        s1[0] = 3
    }
    if s2.len > 0 {
        s2[0] = 4
    }
    cm.b += cr.a
    return u8(st.len % 256)
}

export "ov_wl_all" fn wl_all(
    wr: ref W,
    wm: mut W,
    nm: mut i32,
    sr: ref []u8,
    sm: mut []u8,
    st: ref str,
    cr: ref Pair,
    cm: mut Pair,
) -> i64 {
    nm += 1
    if sm.len > 0 {
        sm[0] = 5
    }
    cm.a += cr.a
    wm.tag += wr.tag + sr.len + st.len
    return wm.tag
}

export "ov_wl_wl" fn wl_wl(a: ref W, b: ref W) -> i64 {
    return a.tag + b.tag
}

export "ov_wl_mm" fn wl_mm(a: mut W, b: mut W) -> i64 {
    a.tag += 1
    b.tag += 2
    return a.tag + b.tag
}

export "ov_wl_u8" fn wl_u8(w: ref W) -> u8 {
    return u8(w.tag & 255)
}

export "ov_u8_res" fn u8_res(x: u8) -> u8 {
    return x
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_ov_start
#define CHIDOLI_HEADER_ov_start
#include <stdbool.h>
#include <stdint.h>
struct W;
struct Pair {
    int32_t a;
    int32_t b;
};
int32_t ov_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t ov_open(void *mem, int64_t mem_len_, int64_t tag, struct W **result_);
int32_t ov_open_with(void *mem, int64_t mem_len_, int32_t *nm, const uint8_t *sr, int64_t sr_len_, uint8_t *sm, int64_t sm_len_, const uint8_t *st, int64_t st_len_, struct Pair *cv, const struct W *wr, struct W **result_);
int32_t ov_nm_nm(int32_t *a, int32_t *b, int32_t *result_);
int32_t ov_nm_sr_sm_st(int32_t *nm, const uint8_t *sr, int64_t sr_len_, uint8_t *sm, int64_t sm_len_, const uint8_t *st, int64_t st_len_, uint8_t *result_);
int32_t ov_nm_cv(int32_t *nm, const struct Pair *cr, struct Pair *cm, int32_t *result_);
int32_t ov_cv_cv(const struct Pair *a, struct Pair *b, struct Pair *c, uint8_t *result_);
int32_t ov_sr_st_cv(const int32_t *sr, int64_t sr_len_, const uint8_t *st, int64_t st_len_, const struct Pair *cr, struct Pair *cm, int32_t *result_);
int32_t ov_sm_sm_st_cv(uint8_t *s1, int64_t s1_len_, uint8_t *s2, int64_t s2_len_, const uint8_t *st, int64_t st_len_, const struct Pair *cr, struct Pair *cm, uint8_t *result_);
int32_t ov_wl_all(const struct W *wr, struct W *wm, int32_t *nm, const uint8_t *sr, int64_t sr_len_, uint8_t *sm, int64_t sm_len_, const uint8_t *st, int64_t st_len_, const struct Pair *cr, struct Pair *cm, int64_t *result_);
int32_t ov_wl_wl(const struct W *a, const struct W *b, int64_t *result_);
int32_t ov_wl_mm(struct W *a, struct W *b, int64_t *result_);
int32_t ov_wl_u8(const struct W *w, uint8_t *result_);
int32_t ov_u8_res(uint8_t x, uint8_t *result_);
#endif
`,
			},
		},
		cSrc: `#include "overlaps.h"
#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static int check_pair(int32_t rc_ov, int32_t rc_adj) {
    return rc_ov == -6 && rc_adj == 0;
}

struct ov_snap {
    int32_t i32a[6];
    struct Pair p_arr[4];
    uint8_t u8a[16];
    uint8_t misc[256];
    int32_t r32;
    int64_t r64;
    uint8_t r8;
    struct W *w3;
};

static void snap_take(struct ov_snap *s, const int32_t i32a[6], const struct Pair p_arr[4],
                      const uint8_t u8a[16], const uint8_t *misc,
                      int32_t r32, int64_t r64, uint8_t r8, struct W *w3) {
    memcpy(s->i32a, i32a, sizeof(s->i32a));
    memcpy(s->p_arr, p_arr, sizeof(s->p_arr));
    memcpy(s->u8a, u8a, sizeof(s->u8a));
    memcpy(s->misc, misc, sizeof(s->misc));
    s->r32 = r32;
    s->r64 = r64;
    s->r8 = r8;
    s->w3 = w3;
}

static int snap_eq(const struct ov_snap *s, const int32_t i32a[6], const struct Pair p_arr[4],
                   const uint8_t u8a[16], const uint8_t *misc,
                   int32_t r32, int64_t r64, uint8_t r8, struct W *w3) {
    return memcmp(s->i32a, i32a, sizeof(s->i32a)) == 0 &&
           memcmp(s->p_arr, p_arr, sizeof(s->p_arr)) == 0 &&
           memcmp(s->u8a, u8a, sizeof(s->u8a)) == 0 &&
           memcmp(s->misc, misc, sizeof(s->misc)) == 0 &&
           s->r32 == r32 && s->r64 == r64 && s->r8 == r8 && s->w3 == w3;
}

int main(void) {
    // One 2048-byte malloc region for worlds/blocks/work so adjacent addresses
    // belong to the same allocation and obey C11 6.5.6 and 35.9.
    uint8_t *arena = (uint8_t *)calloc(1, 2048);
    uint8_t *misc = (uint8_t *)calloc(1, 256);
    int32_t *ro_pair = (int32_t *)malloc(2 * sizeof(int32_t));
    int32_t *ro_ascii = (int32_t *)malloc(sizeof(int32_t));
    if (!arena || !misc || !ro_pair || !ro_ascii) {
        return 2;
    }
    ro_pair[0] = 1;
    ro_pair[1] = 2;
    memset(ro_ascii, 'a', sizeof(int32_t));
    // Layout in arena (all offsets multiples of 16):
    //   [0..128)     b_w1 (128 or 129 bytes)
    //   [128..192)   b_g1 (directly after b_w1, separate from b_w2)
    //   [192..320)   b_w2 (128 or 129 bytes)
    //   [320..384)   b_g2 (directly after b_w2)
    //   [384..512)   b_bl_st (fresh block never opened before, filled with 'a')
    //   [512..640)   b_bl (112 or 113 bytes, neighbour at +112 = 624)
    //   [640..752)   b_bl2 (112 or 113 bytes, directly before b_w_next)
    //   [752..880)   b_w_next (128 bytes, open world directly after b_bl2)
    //   [896..1008)  b_bl_wk (112 or 113 bytes, directly before b_wk)
    //   [1008..1072) b_wk (64 or 65 bytes, work block)
    //   [1072..1200) b_adj (directly after b_wk)
    //   [1200..1328) b_wa (128 bytes, open world directly before b_wb)
    //   [1328..1456) b_wb (128 bytes, open world directly after b_wa)
    uint8_t *b_w1 = arena + 0;
    uint8_t *b_g1 = arena + 128;
    uint8_t *b_w2 = arena + 192;
    uint8_t *b_g2 = arena + 320;
    uint8_t *b_bl_st = arena + 384;
    uint8_t *b_bl = arena + 512;
    uint8_t *b_bl2 = arena + 640;
    uint8_t *b_w_next = arena + 752;
    uint8_t *b_bl_wk = arena + 896;
    uint8_t *b_wk = arena + 1008;
    uint8_t *b_adj = arena + 1072;
    uint8_t *b_wa = arena + 1200;
    uint8_t *b_wb = arena + 1328;
    memset(arena, 'a', 2048);
    memset(misc, 'a', 256);

    int32_t rc0 = ov_start(b_wk, 64, 1048576);
    struct W *w1 = NULL, *w2 = NULL, *w3 = NULL, *w_next = NULL;
    int32_t rc1 = ov_open(b_w1, 128, 10, &w1);
    int32_t rc2 = ov_open(b_w2, 128, 20, &w2);
    printf("init: %d %d %d\n", (int)rc0, (int)rc1, (int)rc2);

    int32_t i32a[6] = {1, 2, 3, 4, 5, 6};
    struct Pair p_arr[4] = {{1, 2}, {3, 4}, {5, 6}, {7, 8}};
    uint8_t u8a[16];
    memset(u8a, 'a', sizeof(u8a));
    int32_t r32 = 0;
    int64_t r64 = 0;
    uint8_t r8 = 0;
    struct ov_snap snap;
    uint8_t saved_buf[128];

#define SNAP() snap_take(&snap, i32a, p_arr, u8a, misc, r32, r64, r8, w3)
#define UNCHANGED() snap_eq(&snap, i32a, p_arr, u8a, misc, r32, r64, r8, w3)

    // 1. NM + NM, NM + RS (4 bytes / directly adjacent 0 bytes).
    SNAP();
    int32_t ov = ov_nm_nm(&i32a[0], &i32a[0], &r32);
    int ok1 = UNCHANGED();
    int32_t ad = ov_nm_nm(&i32a[0], &i32a[1], &r32);
    ok1 &= check_pair(ov, ad);
    SNAP();
    ov = ov_nm_nm(&i32a[0], &i32a[1], &i32a[1]);
    ok1 &= UNCHANGED();
    ad = ov_nm_nm(&i32a[0], &i32a[1], &i32a[2]);
    ok1 &= check_pair(ov, ad);

    // 2. NM + SR, NM + SM, NM + ST, SR + RS, SM + RS, ST + RS (1 byte / directly adjacent 0 bytes).
    int32_t *m_nm = (int32_t *)(void *)(misc + 0);
    *m_nm = 0x61616161;
    SNAP();
    ov = ov_nm_sr_sm_st(m_nm, misc + 3, 2, u8a + 0, 2, u8a + 4, 2, &r8);
    int ok2 = UNCHANGED();
    ad = ov_nm_sr_sm_st(m_nm, misc + 4, 2, u8a + 0, 2, u8a + 4, 2, &r8);
    ok2 &= check_pair(ov, ad);
    SNAP();
    ov = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, misc + 3, 2, u8a + 4, 2, &r8);
    ok2 &= UNCHANGED();
    ad = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, misc + 4, 2, u8a + 4, 2, &r8);
    ok2 &= check_pair(ov, ad);
    SNAP();
    ov = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, u8a + 4, 2, misc + 3, 2, &r8);
    ok2 &= UNCHANGED();
    ad = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, u8a + 4, 2, misc + 4, 2, &r8);
    ok2 &= check_pair(ov, ad);
    SNAP();
    ov = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, u8a + 4, 2, u8a + 8, 2, u8a + 1);
    ok2 &= UNCHANGED();
    ad = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, u8a + 4, 2, u8a + 8, 2, u8a + 2);
    ok2 &= check_pair(ov, ad);
    SNAP();
    ov = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, u8a + 4, 2, u8a + 8, 2, u8a + 5);
    ok2 &= UNCHANGED();
    ad = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, u8a + 4, 2, u8a + 8, 2, u8a + 6);
    ok2 &= check_pair(ov, ad);
    SNAP();
    ov = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, u8a + 4, 2, u8a + 8, 2, u8a + 9);
    ok2 &= UNCHANGED();
    ad = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, u8a + 4, 2, u8a + 8, 2, u8a + 10);
    ok2 &= check_pair(ov, ad);

    // 3. NM + CV (ref & mut, 4 bytes / directly adjacent 0 bytes),
    // CV + CV (ref+mut & mut+mut, 4 bytes / directly adjacent),
    // CV + RS (ref & mut, 1 byte via uint8_t* / directly adjacent).
    SNAP();
    ov = ov_nm_cv(&p_arr[0].b, &p_arr[0], &p_arr[2], &r32);
    int ok3 = UNCHANGED();
    ad = ov_nm_cv(&p_arr[1].a, &p_arr[0], &p_arr[2], &r32);
    ok3 &= check_pair(ov, ad);
    SNAP();
    ov = ov_nm_cv(&p_arr[2].b, &p_arr[0], &p_arr[2], &r32);
    ok3 &= UNCHANGED();
    ad = ov_nm_cv(&p_arr[3].a, &p_arr[0], &p_arr[2], &r32);
    ok3 &= check_pair(ov, ad);
    struct Pair *p_shift = (struct Pair *)((uintptr_t)&p_arr[0] + 4);
    SNAP();
    ov = ov_cv_cv(&p_arr[0], p_shift, &p_arr[3], &r8);
    ok3 &= UNCHANGED();
    ad = ov_cv_cv(&p_arr[0], &p_arr[1], &p_arr[3], &r8);
    ok3 &= check_pair(ov, ad);
    SNAP();
    ov = ov_cv_cv(&p_arr[3], &p_arr[0], p_shift, &r8);
    ok3 &= UNCHANGED();
    ad = ov_cv_cv(&p_arr[3], &p_arr[0], &p_arr[1], &r8);
    ok3 &= check_pair(ov, ad);
    SNAP();
    ov = ov_cv_cv(&p_arr[2], &p_arr[0], &p_arr[1], (uint8_t *)&p_arr[2] + 7);
    ok3 &= UNCHANGED();
    ad = ov_cv_cv(&p_arr[2], &p_arr[0], &p_arr[1], (uint8_t *)&p_arr[3]);
    ok3 &= check_pair(ov, ad);
    SNAP();
    ov = ov_cv_cv(&p_arr[0], &p_arr[1], &p_arr[2], (uint8_t *)&p_arr[2] + 7);
    ok3 &= UNCHANGED();
    ad = ov_cv_cv(&p_arr[0], &p_arr[1], &p_arr[2], (uint8_t *)&p_arr[3]);
    ok3 &= check_pair(ov, ad);

    // 4. SR + ST (same bytes, read-only allowed), SR + CV (ref allowed with
    // malloc int32_t[2], mut -6), SM + SM, SM + ST, SM + CV (ref & mut), ST + CV (mut).
    int32_t ro_sr_st = ov_sr_st_cv(ro_ascii, 1, (const uint8_t *)ro_ascii, 4, &p_arr[0], &p_arr[1], &r32);
    int32_t ro_sr_cv = ov_sr_st_cv(ro_pair, 2, u8a, 2, (const struct Pair *)(const void *)ro_pair, &p_arr[1], &r32);
    SNAP();
    ov = ov_sr_st_cv(&p_arr[1].b, 1, u8a, 2, &p_arr[0], &p_arr[1], &r32);
    int ok4 = (ro_sr_st == 0 && ro_sr_cv == 0) && UNCHANGED();
    ad = ov_sr_st_cv(&p_arr[2].a, 1, u8a, 2, &p_arr[0], &p_arr[1], &r32);
    ok4 &= check_pair(ov, ad);
    SNAP();
    ov = ov_sm_sm_st_cv(u8a + 0, 3, u8a + 2, 3, u8a + 8, 2, &p_arr[0], &p_arr[1], &r8);
    ok4 &= UNCHANGED();
    ad = ov_sm_sm_st_cv(u8a + 0, 3, u8a + 3, 3, u8a + 8, 2, &p_arr[0], &p_arr[1], &r8);
    ok4 &= check_pair(ov, ad);
    SNAP();
    ov = ov_sm_sm_st_cv(u8a + 0, 3, u8a + 6, 2, u8a + 2, 2, &p_arr[0], &p_arr[1], &r8);
    ok4 &= UNCHANGED();
    ad = ov_sm_sm_st_cv(u8a + 0, 3, u8a + 6, 2, u8a + 3, 2, &p_arr[0], &p_arr[1], &r8);
    ok4 &= check_pair(ov, ad);
    struct Pair *mp1 = (struct Pair *)(void *)(misc + 16);
    mp1->a = 0x61616161;
    mp1->b = 0x61616161;
    SNAP();
    ov = ov_sm_sm_st_cv(misc + 23, 2, u8a + 0, 2, u8a + 4, 2, mp1, &p_arr[1], &r8);
    ok4 &= UNCHANGED();
    ad = ov_sm_sm_st_cv(misc + 24, 2, u8a + 0, 2, u8a + 4, 2, mp1, &p_arr[1], &r8);
    ok4 &= check_pair(ov, ad);
    SNAP();
    ov = ov_sm_sm_st_cv(misc + 23, 2, u8a + 0, 2, u8a + 4, 2, &p_arr[0], mp1, &r8);
    ok4 &= UNCHANGED();
    ad = ov_sm_sm_st_cv(misc + 24, 2, u8a + 0, 2, u8a + 4, 2, &p_arr[0], mp1, &r8);
    ok4 &= check_pair(ov, ad);
    SNAP();
    ov = ov_sm_sm_st_cv(u8a + 0, 2, u8a + 4, 2, misc + 23, 2, &p_arr[0], mp1, &r8);
    ok4 &= UNCHANGED();
    ad = ov_sm_sm_st_cv(u8a + 0, 2, u8a + 4, 2, misc + 24, 2, &p_arr[0], mp1, &r8);
    ok4 &= check_pair(ov, ad);

    // 5. WL + {NM, SR, SM, CV, WL, RS} (1-byte overlap with 129-byte world vs
    // directly adjacent with 128-byte world; WL + ST omitted per 35.7 UTF-8 order).
    // b_g1 is directly after b_w1 (disjoint from b_w2); b_g2 is directly after b_w2.
    int32_t r129_1 = ov_open(b_w1, 129, 10, &w1);
    int32_t r129_2 = ov_open(b_w2, 129, 20, &w2);
    int ok5 = (r129_1 == 0 && r129_2 == 0);
    // All 1-byte overlap checks against 129-byte worlds (check non-world bytes unchanged):
    uint8_t saved_g1[63], saved_g2[63];
    memcpy(saved_g1, b_g1 + 1, sizeof(saved_g1));
    memcpy(saved_g2, b_g2 + 1, sizeof(saved_g2));
    SNAP();
    int32_t ov_wl_nm = ov_wl_all(w1, w2, (int32_t *)(void *)b_g2, u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], &p_arr[1], &r64);
    ok5 &= UNCHANGED() && memcmp(b_g2 + 1, saved_g2, sizeof(saved_g2)) == 0;
    int32_t ov_wl_sr = ov_wl_all(w1, w2, &i32a[0], b_g2, 2, u8a + 2, 1, u8a + 4, 1, &p_arr[0], &p_arr[1], &r64);
    ok5 &= UNCHANGED() && memcmp(b_g2 + 1, saved_g2, sizeof(saved_g2)) == 0;
    int32_t ov_wlr_sm = ov_wl_all(w1, w2, &i32a[0], u8a, 1, b_g1, 2, u8a + 4, 1, &p_arr[0], &p_arr[1], &r64);
    ok5 &= UNCHANGED() && memcmp(b_g1 + 1, saved_g1, sizeof(saved_g1)) == 0;
    int32_t ov_wlm_sm = ov_wl_all(w1, w2, &i32a[0], u8a, 1, b_g2, 2, u8a + 4, 1, &p_arr[0], &p_arr[1], &r64);
    ok5 &= UNCHANGED() && memcmp(b_g2 + 1, saved_g2, sizeof(saved_g2)) == 0;
    int32_t ov_wlm_cvr = ov_wl_all(w1, w2, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, (const struct Pair *)(void *)b_g2, &p_arr[1], &r64);
    ok5 &= UNCHANGED() && memcmp(b_g2 + 1, saved_g2, sizeof(saved_g2)) == 0;
    int32_t ov_wlr_cvm = ov_wl_all(w1, w2, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], (struct Pair *)(void *)b_g1, &r64);
    ok5 &= UNCHANGED() && memcmp(b_g1 + 1, saved_g1, sizeof(saved_g1)) == 0;
    int32_t ov_wlm_rs = ov_wl_all(w1, w2, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], &p_arr[1], (int64_t *)(void *)b_g2);
    ok5 &= UNCHANGED() && memcmp(b_g2 + 1, saved_g2, sizeof(saved_g2)) == 0;
    int32_t ov_wlr_rs = ov_wl_u8(w1, b_g1);
    ok5 &= UNCHANGED() && memcmp(b_g1 + 1, saved_g1, sizeof(saved_g1)) == 0;
    // Reopen w1 and w2 with 128 bytes so b_g1 and b_g2 are directly adjacent (0 bytes).
    int32_t r128_1 = ov_open(b_w1, 128, 10, &w1);
    int32_t r128_2 = ov_open(b_w2, 128, 20, &w2);
    ok5 &= (r128_1 == 0 && r128_2 == 0);
    memset(b_g1, 'a', 64);
    memset(b_g2, 'a', 64);
    int32_t ad_wl_nm = ov_wl_all(w1, w2, (int32_t *)(void *)b_g2, u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], &p_arr[1], &r64);
    int32_t ad_wl_sr = ov_wl_all(w1, w2, &i32a[0], b_g2, 2, u8a + 2, 1, u8a + 4, 1, &p_arr[0], &p_arr[1], &r64);
    int32_t ad_wlr_sm = ov_wl_all(w1, w2, &i32a[0], u8a, 1, b_g1, 2, u8a + 4, 1, &p_arr[0], &p_arr[1], &r64);
    int32_t ad_wlm_sm = ov_wl_all(w1, w2, &i32a[0], u8a, 1, b_g2, 2, u8a + 4, 1, &p_arr[0], &p_arr[1], &r64);
    int32_t ad_wlm_cvr = ov_wl_all(w1, w2, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, (const struct Pair *)(void *)b_g2, &p_arr[1], &r64);
    int32_t ad_wlr_cvm = ov_wl_all(w1, w2, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], (struct Pair *)(void *)b_g1, &r64);
    int32_t ad_wlm_rs = ov_wl_all(w1, w2, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], &p_arr[1], (int64_t *)(void *)b_g2);
    int32_t ad_wlr_rs = ov_wl_u8(w1, b_g1);
    ok5 &= check_pair(ov_wl_nm, ad_wl_nm);
    ok5 &= check_pair(ov_wl_sr, ad_wl_sr);
    ok5 &= check_pair(ov_wlr_sm, ad_wlr_sm);
    ok5 &= check_pair(ov_wlm_sm, ad_wlm_sm);
    ok5 &= check_pair(ov_wlm_cvr, ad_wlm_cvr);
    ok5 &= check_pair(ov_wlr_cvm, ad_wlr_cvm);
    ok5 &= check_pair(ov_wlm_rs, ad_wlm_rs);
    ok5 &= check_pair(ov_wlr_rs, ad_wlr_rs);
    // WL(ref) + WL(mut) same world -> -6; WL(ref) + WL(ref) same world -> 0;
    // WL(mut) + WL(mut) same world -> -6; directly adjacent open worlds
    // [1200..1328) and [1328..1456) succeed for mut/mut, ref/mut and ref/ref.
    SNAP();
    ov = ov_wl_all(w1, w1, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], &p_arr[1], &r64);
    ok5 &= UNCHANGED();
    ad = ov_wl_wl(w1, w1, &r64);
    ok5 &= check_pair(ov, ad);
    struct W *wa = NULL, *wb = NULL;
    int32_t r_wa = ov_open(b_wa, 128, 40, &wa);
    int32_t r_wb = ov_open(b_wb, 128, 50, &wb);
    ok5 &= (r_wa == 0 && r_wb == 0);
    SNAP();
    ov = ov_wl_mm(w1, w1, &r64);
    ok5 &= UNCHANGED();
    ad = ov_wl_mm(wa, wb, &r64);
    ok5 &= check_pair(ov, ad);
    ok5 &= (ov_wl_all(wa, wb, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], &p_arr[1], &r64) == 0);
    ok5 &= (ov_wl_wl(wa, wb, &r64) == 0);

    // 6. BL + {NM, SR, SM, ST, CV, WL, WK, RS} (all 1-byte overlap with length
    // 113 vs directly adjacent 0-byte with length 112).
    // BL + ST uses fresh b_bl_st (never opened before, filled with 'a').
    SNAP();
    memcpy(saved_buf, b_bl_st, 128);
    ov = ov_open_with(b_bl_st, 113, &i32a[0], u8a, 1, u8a + 2, 1, b_bl_st + 112, 2, &p_arr[0], w1, &w3);
    int ok6 = UNCHANGED() && memcmp(b_bl_st, saved_buf, 128) == 0;
    ad = ov_open_with(b_bl_st, 112, &i32a[0], u8a, 1, u8a + 2, 1, b_bl_st + 112, 2, &p_arr[0], w1, &w3);
    ok6 &= check_pair(ov, ad);
    uint8_t *bl_next = b_bl + 112;
    SNAP();
    memcpy(saved_buf, b_bl, 128);
    ov = ov_open_with(b_bl, 113, (int32_t *)(void *)bl_next, u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], w1, &w3);
    ok6 &= UNCHANGED() && memcmp(b_bl, saved_buf, 128) == 0;
    ad = ov_open_with(b_bl, 112, (int32_t *)(void *)bl_next, u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], w1, &w3);
    ok6 &= check_pair(ov, ad);
    SNAP();
    memcpy(saved_buf, bl_next, 16);
    ov = ov_open_with(b_bl, 113, &i32a[0], bl_next, 2, u8a + 2, 1, u8a + 4, 1, &p_arr[0], w1, &w3);
    ok6 &= UNCHANGED() && memcmp(bl_next, saved_buf, 16) == 0;
    ad = ov_open_with(b_bl, 112, &i32a[0], bl_next, 2, u8a + 2, 1, u8a + 4, 1, &p_arr[0], w1, &w3);
    ok6 &= check_pair(ov, ad);
    SNAP();
    memcpy(saved_buf, bl_next, 16);
    ov = ov_open_with(b_bl, 113, &i32a[0], u8a, 1, bl_next, 2, u8a + 4, 1, &p_arr[0], w1, &w3);
    ok6 &= UNCHANGED() && memcmp(bl_next, saved_buf, 16) == 0;
    ad = ov_open_with(b_bl, 112, &i32a[0], u8a, 1, bl_next, 2, u8a + 4, 1, &p_arr[0], w1, &w3);
    ok6 &= check_pair(ov, ad);
    SNAP();
    memcpy(saved_buf, bl_next, 16);
    ov = ov_open_with(b_bl, 113, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, (struct Pair *)(void *)bl_next, w1, &w3);
    ok6 &= UNCHANGED() && memcmp(bl_next, saved_buf, 16) == 0;
    ad = ov_open_with(b_bl, 112, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, (struct Pair *)(void *)bl_next, w1, &w3);
    ok6 &= check_pair(ov, ad);
    // BL + WL (1-byte overlap with w_next directly at b_bl2 + 112 vs adjacent 112).
    int32_t r_wn = ov_open(b_w_next, 128, 30, &w_next);
    SNAP();
    memcpy(saved_buf, b_bl2, 112);
    ov = ov_open_with(b_bl2, 113, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], w_next, &w3);
    ok6 &= (r_wn == 0) && UNCHANGED() && memcmp(b_bl2, saved_buf, 112) == 0;
    ad = ov_open_with(b_bl2, 112, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], w_next, &w3);
    ok6 &= check_pair(ov, ad);
    // BL + WK (1-byte overlap with b_wk directly at b_bl_wk + 112 vs adjacent 112).
    SNAP();
    memcpy(saved_buf, b_bl_wk, 112);
    ov = ov_open(b_bl_wk, 113, 1, &w3);
    ok6 &= UNCHANGED() && memcmp(b_bl_wk, saved_buf, 112) == 0;
    ad = ov_open(b_bl_wk, 112, 1, &w3);
    ok6 &= check_pair(ov, ad);
    // BL + RS (1-byte overlap with result directly at b_bl + 112 vs adjacent 112).
    SNAP();
    memcpy(saved_buf, bl_next, 16);
    ov = ov_open(b_bl, 113, 1, (struct W **)(void *)bl_next);
    ok6 &= UNCHANGED() && memcmp(bl_next, saved_buf, 16) == 0;
    ad = ov_open(b_bl, 112, 1, (struct W **)(void *)bl_next);
    ok6 &= check_pair(ov, ad);

    // 7. WK + {NM, SR, SM, CV, RS} (1-byte overlap with 65-byte work block vs
    // directly adjacent 64-byte work block; WK + WL omitted per 35.9, WK + ST
    // omitted per 35.7 UTF-8 order).
    int32_t rs65 = ov_start(b_wk, 65, 1048576);
    int ok7 = (rs65 == 0);
    uint8_t saved_adj[63];
    memcpy(saved_adj, b_adj + 1, sizeof(saved_adj));
    SNAP();
    int32_t ov_wk_nm = ov_nm_nm((int32_t *)(void *)b_adj, &i32a[0], &r32);
    ok7 &= UNCHANGED() && memcmp(b_adj + 1, saved_adj, sizeof(saved_adj)) == 0;
    int32_t ov_wk_sr = ov_nm_sr_sm_st(&i32a[0], b_adj, 2, u8a + 0, 1, u8a + 4, 1, &r8);
    ok7 &= UNCHANGED() && memcmp(b_adj + 1, saved_adj, sizeof(saved_adj)) == 0;
    int32_t ov_wk_sm = ov_nm_sr_sm_st(&i32a[0], u8a + 0, 1, b_adj, 2, u8a + 4, 1, &r8);
    ok7 &= UNCHANGED() && memcmp(b_adj + 1, saved_adj, sizeof(saved_adj)) == 0;
    int32_t ov_wk_cv = ov_nm_cv(&i32a[0], (const struct Pair *)(void *)b_adj, &p_arr[0], &r32);
    ok7 &= UNCHANGED() && memcmp(b_adj + 1, saved_adj, sizeof(saved_adj)) == 0;
    int32_t ov_wk_rs = ov_u8_res(7, b_adj);
    ok7 &= UNCHANGED() && memcmp(b_adj + 1, saved_adj, sizeof(saved_adj)) == 0;
    int32_t rs64 = ov_start(b_wk, 64, 1048576);
    ok7 &= (rs64 == 0);
    memset(b_adj, 'a', 64);
    int32_t ad_wk_nm = ov_nm_nm((int32_t *)(void *)b_adj, &i32a[0], &r32);
    int32_t ad_wk_sr = ov_nm_sr_sm_st(&i32a[0], b_adj, 2, u8a + 0, 1, u8a + 4, 1, &r8);
    int32_t ad_wk_sm = ov_nm_sr_sm_st(&i32a[0], u8a + 0, 1, b_adj, 2, u8a + 4, 1, &r8);
    int32_t ad_wk_cv = ov_nm_cv(&i32a[0], (const struct Pair *)(void *)b_adj, &p_arr[0], &r32);
    int32_t ad_wk_rs = ov_u8_res(7, b_adj);
    ok7 &= check_pair(ov_wk_nm, ad_wk_nm);
    ok7 &= check_pair(ov_wk_sr, ad_wk_sr);
    ok7 &= check_pair(ov_wk_sm, ad_wk_sm);
    ok7 &= check_pair(ov_wk_cv, ad_wk_cv);
    ok7 &= check_pair(ov_wk_rs, ad_wk_rs);
#undef UNCHANGED
#undef SNAP

    printf("ok: %d %d %d %d %d %d %d\n", ok1, ok2, ok3, ok4, ok5, ok6, ok7);

    free(ro_ascii);
    free(ro_pair);
    free(misc);
    free(arena);
    return 0;
}
`,
		wantStdout: "" +
			"init: 0 0 0\n" +
			"ok: 1 1 1 1 1 1 1\n",
		wantStops: nil,
		wantExit:  0,
	},

	// Case 6a (Item 6): Rules 35.6, 35.10, 11.3, 12.4.
	// Arenas one byte too large by rounding alone; the numbers of the example
	// of 35.6 on threads whose stacks are hardly larger; stack used by the
	// runtime for each kind of print (including extreme f64/f32 exponents and
	// subnormals) and for each stop code reachable within the least accepted
	// stack budget (66916), measured from a local anchor in the shared pattern
	// worker (calibrated with a 4096-byte positive control) against the 35.10
	// upper bound 16384 + 32768 + 4 * 345 = 50532. Not run with ASan.
	{
		name:         "stack_arenas_example_and_runtime_pattern",
		needsPthread: true,
		noSanitize:   true,
		extraC: []cSource{
			{fileName: "stack_pattern.c", src: stackPatternHelperC},
		},
		libs: []librarySource{
			{
				fileName:   "memstack.chi",
				headerName: "memstack.h",
				wantDefined: []string{
					"ms_start", "ms_down", "ms_round_zero", "ms_round_three",
					"ms_print_i64", "ms_print_u64", "ms_print_bool", "ms_print_str",
					"ms_print_f32", "ms_print_f64",
					"ms_stop_101", "ms_stop_102", "ms_stop_103", "ms_stop_104",
					"ms_stop_201", "ms_stop_301", "ms_stop_arena", "ms_stop_503",
				},
				chiSrc: `fn round_zero() {
    arena a(1) {
        arena b(0) {}
    }
}

fn round_three() {
    arena a(1) {
        arena b(1) {
            arena c(1) {}
        }
    }
}

export "ms_start"

export "ms_down" fn down(n: i64) -> i64 {
    if n == 0 {
        return 0
    }
    return down(n - 1) + 1
}

export "ms_round_zero" fn exp_round_zero() {
    round_zero()
}

export "ms_round_three" fn exp_round_three() {
    round_three()
}

export "ms_print_i64" fn p_i64(v: i64) {
    print(v)
}

export "ms_print_u64" fn p_u64(v: u64) {
    print(v)
}

export "ms_print_bool" fn p_bool(v: bool) {
    print(v)
}

export "ms_print_str" fn p_str(s: ref str) {
    print(s)
}

export "ms_print_f32" fn p_f32(v: f32) {
    print(v)
}

export "ms_print_f64" fn p_f64(v: f64) {
    print(v)
}

export "ms_stop_101" fn s101(a: i64, b: i64) -> i64 {
    return a + b
}

export "ms_stop_102" fn s102(a: i64, b: i64) -> i64 {
    return a / b
}

export "ms_stop_103" fn s103(a: i64, b: u64) -> i64 {
    return a << b
}

export "ms_stop_104" fn s104(a: i64) -> u8 {
    return u8(a)
}

export "ms_stop_201" fn s201(s: ref []i64, i: i64) -> i64 {
    return s[i]
}

export "ms_stop_301" fn s301() {
    assert(false)
}

export "ms_stop_arena" fn s_arena(n: i64) {
    arena a(n) {}
}

export "ms_stop_503" fn s503() {
    arena a(0) {
        let s: []u8 = alloc_zeroed(mut a, 1)
    }
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_ms_start
#define CHIDOLI_HEADER_ms_start
#include <stdbool.h>
#include <stdint.h>
int32_t ms_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t ms_down(int64_t n, int64_t *result_);
int32_t ms_round_zero(void);
int32_t ms_round_three(void);
int32_t ms_print_i64(int64_t v);
int32_t ms_print_u64(uint64_t v);
int32_t ms_print_bool(bool v);
int32_t ms_print_str(const uint8_t *s, int64_t s_len_);
int32_t ms_print_f32(float v);
int32_t ms_print_f64(double v);
int32_t ms_stop_101(int64_t a, int64_t b, int64_t *result_);
int32_t ms_stop_102(int64_t a, int64_t b, int64_t *result_);
int32_t ms_stop_103(int64_t a, uint64_t b, int64_t *result_);
int32_t ms_stop_104(int64_t a, uint8_t *result_);
int32_t ms_stop_201(const int64_t *s, int64_t s_len_, int64_t i, int64_t *result_);
int32_t ms_stop_301(void);
int32_t ms_stop_arena(int64_t n);
int32_t ms_stop_503(void);
#endif
`,
			},
		},
		cSrc: `#define _POSIX_C_SOURCE 200809L
#include "memstack.h"
#include <inttypes.h>
#include <math.h>
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

struct small_ctx {
    int32_t rc_low;
    int32_t rc_exact;
    int32_t rc0;
    int64_t r0;
    int32_t rc1;
};

static void *small_stack_worker(void *arg) {
    struct small_ctx *c = (struct small_ctx *)arg;
    // 35.6: max export cost is cost(down) = 345, R + 4 * 345 = 66916.
    c->rc_low = ms_start(NULL, 0, 66915);
    c->rc_exact = ms_start(NULL, 0, 66916);
    c->r0 = -1;
    c->rc0 = ms_down(0, &c->r0);
    int64_t dummy = -1;
    c->rc1 = ms_down(1, &dummy);
    return NULL;
}

struct big_ctx {
    int32_t rc_start;
    int32_t rc711;
    int64_t r711;
    int32_t rc712;
};

static void *big_stack_worker(void *arg) {
    struct big_ctx *c = (struct big_ctx *)arg;
    c->rc_start = ms_start(NULL, 0, 1048576);
    c->r711 = -1;
    c->rc711 = ms_down(711, &c->r711);
    int64_t dummy = -1;
    c->rc712 = ms_down(712, &dummy);
    return NULL;
}

typedef int32_t (*stack_pattern_fn)(int kind, void *arg);
int measure_stack_pattern(stack_pattern_fn fn, int kind, void *arg,
                          int32_t want_rc, size_t max_bound, size_t *out_used);

static int32_t run_pattern_case(int kind, void *arg) {
    (void)arg;
    static const uint8_t hello[5] = {'h', 'e', 'l', 'l', 'o'};
    static const int64_t one[1] = {42};
    int64_t r64 = 0;
    uint8_t r8 = 0;
    switch (kind) {
    case 0:
        return ms_print_i64(INT64_MIN);
    case 1:
        return ms_print_u64(UINT64_MAX);
    case 2:
        return ms_print_bool(true);
    case 3:
        return ms_print_str(hello, 5);
    case 4:
        return ms_print_f32(-1.25f);
    case 5:
        return ms_print_f32(3.40282347e+38f);
    case 6:
        return ms_print_f32(1.40129846e-45f);
    case 7:
        return ms_print_f64(1.7976931348623157e308);
    case 8:
        return ms_print_f64(5e-324);
    case 9:
        return ms_print_f64(2.2250738585072009e-308);
    case 10:
        return ms_print_f64(NAN);
    case 11:
        return ms_stop_101(INT64_MAX, 1, &r64);
    case 12:
        return ms_stop_102(1, 0, &r64);
    case 13:
        return ms_stop_103(1, 64, &r64);
    case 14:
        return ms_stop_104(-1, &r8);
    case 15:
        return ms_stop_201(one, 1, 1, &r64);
    case 16:
        return ms_stop_301();
    case 17:
        return ms_down(1, &r64);
    case 18:
        return ms_stop_arena(-1);
    case 19:
        return ms_stop_arena(16);
    case 20:
        return ms_stop_503();
    default:
        return -99;
    }
}

int main(void) {
    void *work = calloc(1, 32);
    if (!work) {
        return 2;
    }

    // 1. Arenas one byte too large by rounding alone (35.6).
    int32_t s7 = ms_start(work, 7, 1048576);
    int32_t rz7 = ms_round_zero();
    int32_t s8 = ms_start(work, 8, 1048576);
    int32_t rz8 = ms_round_zero();
    int32_t s16 = ms_start(work, 16, 1048576);
    int32_t r3_16 = ms_round_three();
    int32_t s17 = ms_start(work, 17, 1048576);
    int32_t r3_17 = ms_round_three();
    printf("round: %d %d %d %d %d %d %d %d\n",
           (int)s7, (int)rz7, (int)s8, (int)rz8,
           (int)s16, (int)r3_16, (int)s17, (int)r3_17);

    // 2. Numbers of 35.6 example on threads whose stacks are hardly larger.
    pthread_attr_t attr_small;
    if (pthread_attr_init(&attr_small) != 0 ||
        pthread_attr_setstacksize(&attr_small, 131072) != 0) {
        return 2;
    }
    struct small_ctx sc;
    pthread_t th_small;
    if (pthread_create(&th_small, &attr_small, small_stack_worker, &sc) != 0) {
        return 2;
    }
    pthread_join(th_small, NULL);
    pthread_attr_destroy(&attr_small);
    printf("small: %d %d %d %" PRId64 " %d\n",
           (int)sc.rc_low, (int)sc.rc_exact, (int)sc.rc0, sc.r0, (int)sc.rc1);

    pthread_attr_t attr_big;
    if (pthread_attr_init(&attr_big) != 0 ||
        pthread_attr_setstacksize(&attr_big, 1114112) != 0) {
        return 2;
    }
    struct big_ctx bc;
    pthread_t th_big;
    if (pthread_create(&th_big, &attr_big, big_stack_worker, &bc) != 0) {
        return 2;
    }
    pthread_join(th_big, NULL);
    pthread_attr_destroy(&attr_big);
    printf("big: %d %d %" PRId64 " %d\n",
           (int)bc.rc_start, (int)bc.rc711, bc.r711, (int)bc.rc712);

    // 3. Runtime stack for each kind of print and the 10 stops here, measured
    // from a local anchor in the shared calibrated pattern worker. By 35.10
    // and 11.3, used bytes are at most
    // 16384 (export wrapper) + 32768 (runtime + C library) + 4 * 345 (down) = 50532.
    const size_t told = 66916;
    const size_t max_bound = 16384 + 32768 + 4 * 345;
    int32_t sp = ms_start(work, 8, (int64_t)told);
    fflush(stdout);

    int all_ok = 1;
    static const int32_t want_rcs[21] = {
        0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
        101, 102, 103, 104, 201, 301, 401, 501, 502, 503,
    };
    for (int k = 0; k < 21; k++) {
        size_t used = 0;
        if (!measure_stack_pattern(run_pattern_case, k, NULL, want_rcs[k], max_bound, &used)) {
            all_ok = 0;
        }
    }
    printf("pat: %d %d\n", (int)sp, all_ok);

    free(work);
    return 0;
}
`,
		wantStdout: "" +
			"round: 0 502 0 0 0 502 0 0\n" +
			"small: -8 0 0 0 401\n" +
			"big: 0 0 711 401\n" +
			"-9223372036854775808\n" +
			"18446744073709551615\n" +
			"true\n" +
			"hello\n" +
			"-1.25\n" +
			"3.40282347e+38\n" +
			"1.40129846e-45\n" +
			"1.7976931348623157e+308\n" +
			"4.9406564584124654e-324\n" +
			"2.2250738585072009e-308\n" +
			"nan\n" +
			"pat: 0 1\n",
		wantStops: []expectedError{
			{code: "R0502", line: 3, column: 9},
			{code: "R0502", line: 10, column: 13},
			{code: "R0401", line: 21, column: 12},
			{code: "R0401", line: 21, column: 12},
			{code: "R0101", line: 57, column: 14},
			{code: "R0102", line: 61, column: 14},
			{code: "R0103", line: 65, column: 14},
			{code: "R0104", line: 69, column: 12},
			{code: "R0201", line: 73, column: 13},
			{code: "R0301", line: 77, column: 5},
			{code: "R0401", line: 21, column: 12},
			{code: "R0501", line: 81, column: 5},
			{code: "R0502", line: 81, column: 5},
			{code: "R0503", line: 86, column: 23},
		},
		wantExit: 0,
	},

	// Case 6a2 (Item 6): Rules 35.6, 35.10, 11.3, 34.4, 34.9.
	// Stack used by a stop caught inside an attempt, measured from a local
	// anchor in the worker before the call and scanned before the thread ends,
	// against 16384 + 32768 + 4 * (cost(do_attempt) + cost(fail_div)) = 53888.
	// Not run with ASan.
	{
		name:         "stack_pattern_attempt_35_6",
		needsPthread: true,
		noSanitize:   true,
		extraC: []cSource{
			{fileName: "stack_pattern.c", src: stackPatternHelperC},
		},
		libs: []librarySource{
			{
				fileName:    "pat_attempt.chi",
				headerName:  "pat_attempt.h",
				wantDefined: []string{"pa_start", "pa_attempt"},
				chiSrc: `fn fail_div() -> i64 {
    let z: i64 = 0
    return 1 / z
}

export "pa_start"

export "pa_attempt" fn do_attempt() -> i64 {
    arena a(64) {
        match attempt(mut a, fail_div()) {
            Ok(v) {
                return v
            }
            Err(stop) {
                return stop.code
            }
        }
    }
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_pa_start
#define CHIDOLI_HEADER_pa_start
#include <stdbool.h>
#include <stdint.h>
int32_t pa_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t pa_attempt(int64_t *result_);
#endif
`,
			},
		},
		cSrc: `#define _POSIX_C_SOURCE 200809L
#include "pat_attempt.h"
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>

typedef int32_t (*stack_pattern_fn)(int kind, void *arg);
int measure_stack_pattern(stack_pattern_fn fn, int kind, void *arg,
                          int32_t want_rc, size_t max_bound, size_t *out_used);

static int32_t call_pa_attempt(int kind, void *arg) {
    (void)kind;
    return pa_attempt((int64_t *)arg);
}

int main(void) {
    void *work = calloc(1, 64);
    if (!work) {
        return 2;
    }
    // 11.3: cost(do_attempt) = 880, cost(fail_div) = 304.
    // 35.10: 16384 (export) + 32768 (runtime + C library) + 4 * (880 + 304) = 53888.
    const size_t told = 65536 + 4 * (880 + 304);
    const size_t max_bound = 16384 + 32768 + 4 * (880 + 304);
    int32_t sp = pa_start(work, 64, (int64_t)told);
    size_t used = 0;
    int64_t res = -1;
    int ok = (sp == 0) &&
             measure_stack_pattern(call_pa_attempt, 0, &res, 0, max_bound, &used) &&
             res == 102;
    printf("pat_attempt: %d %d\n", (int)sp, ok);
    free(work);
    return 0;
}
`,
		wantStdout: "pat_attempt: 0 1\n",
		wantStops: []expectedError{
			{code: "R0102", line: 3, column: 14},
		},
		wantExit: 0,
	},

	// Case 6a3 (Item 6): Rules 35.6, 35.8, 35.10, 35.12, 11.2, 11.3.
	// Runtime stack for the remaining six stops (R0504, R0505, R0506, R0508,
	// R0509, R0510) and output that fails (-103) directly and in an attempt,
	// measured in a library told more stack and checked against
	// 16384 + 32768 + 4 * cost(functions that run). Not run with ASan.
	{
		name:         "stack_pattern_more_stops_35_6",
		needsPthread: true,
		noSanitize:   true,
		extraC: []cSource{
			{fileName: "stack_pattern.c", src: stackPatternHelperC},
		},
		libs: []librarySource{
			{
				fileName:   "pat_stops.chi",
				headerName: "pat_stops.h",
				wantDefined: []string{
					"ps_start", "ps_stop_504", "ps_stop_505", "ps_stop_506",
					"ps_stop_508", "ps_stop_509", "ps_stop_510",
					"ps_out_direct", "ps_out_attempt",
				},
				chiSrc: `fn out_fail() -> i64 {
    print(1)
    return 1
}

export "ps_start"

export "ps_stop_504" fn s504() {
    arena a(64) {
        var xs: List[i64] = alloc_list(mut a, 0)
        append(mut xs, 1)
    }
}

export "ps_stop_505" fn s505() {
    arena a(64) {
        let bad: [1]u8 = [255]
        let s: str = copy_string(mut a, bad)
    }
}

export "ps_stop_506" fn s506() {
    arena a(64) {
        var p: Pool[i64] = alloc_pool(mut a, 0)
        let h: Handle[i64] = insert(mut p, 1)
    }
}

export "ps_stop_508" fn s508() {
    arena a(128) {
        var m: Map[i64, i64] = alloc_map(mut a, 0)
        let prev: Option[i64] = put(mut m, 1, 2)
    }
}

export "ps_stop_509" fn s509() {
    arena a(256) {
        var p: Pool[i64] = alloc_pool(mut a, 1)
        var sv: Saves[Pool[i64]] = alloc_saves(mut a, p, 1)
        restore(mut p, sv, 0)
    }
}

export "ps_stop_510" fn s510() {
    arena a(256) {
        var p1: Pool[i64] = alloc_pool(mut a, 1)
        var p2: Pool[i64] = alloc_pool(mut a, 1)
        var sv: Saves[Pool[i64]] = alloc_saves(mut a, p1, 1)
        save(mut sv, 0, p2)
    }
}

export "ps_out_direct" fn out_direct() {
    print(1)
}

export "ps_out_attempt" fn out_attempt() -> i64 {
    arena a(64) {
        match attempt(mut a, out_fail()) {
            Ok(v) {
                return v
            }
            Err(stop) {
                return stop.code
            }
        }
    }
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_ps_start
#define CHIDOLI_HEADER_ps_start
#include <stdbool.h>
#include <stdint.h>
int32_t ps_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t ps_stop_504(void);
int32_t ps_stop_505(void);
int32_t ps_stop_506(void);
int32_t ps_stop_508(void);
int32_t ps_stop_509(void);
int32_t ps_stop_510(void);
int32_t ps_out_direct(void);
int32_t ps_out_attempt(int64_t *result_);
#endif
`,
			},
		},
		cSrc: `#define _POSIX_C_SOURCE 200809L
#include "pat_stops.h"
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>

typedef int32_t (*stack_pattern_fn)(int kind, void *arg);
int measure_stack_pattern(stack_pattern_fn fn, int kind, void *arg,
                          int32_t want_rc, size_t max_bound, size_t *out_used);

static int32_t run_ps_case(int kind, void *arg) {
    (void)arg;
    int64_t res = -1;
    switch (kind) {
    case 0:
        return ps_stop_504();
    case 1:
        return ps_stop_505();
    case 2:
        return ps_stop_506();
    case 3:
        return ps_stop_508();
    case 4:
        return ps_stop_509();
    case 5:
        return ps_stop_510();
    case 6:
        return ps_out_direct();
    case 7:
        return ps_out_attempt(&res);
    default:
        return -99;
    }
}

int main(void) {
    void *work = calloc(1, 1024);
    if (!work) {
        return 2;
    }
    int32_t sp = ps_start(work, 1024, 131072);

    // 11.3 costs of the functions that run in each case:
    // s504=384, s505=355, s506=440, s508=456, s509=536, s510=640,
    // out_direct=264, out_attempt+out_fail=880+280=1160.
    // 35.10 bound per case: 16384 + 32768 + 4 * cost.
    static const int32_t want_rcs[8] = {504, 505, 506, 508, 509, 510, -103, -103};
    static const size_t costs[8] = {384, 355, 440, 456, 536, 640, 264, 1160};
    int all_ok = (sp == 0);
    for (int k = 0; k < 6; k++) {
        size_t used = 0;
        size_t bound = 16384 + 32768 + 4 * costs[k];
        if (!measure_stack_pattern(run_ps_case, k, NULL, want_rcs[k], bound, &used)) {
            all_ok = 0;
        }
    }

    fflush(stdout);
    int saved_out = dup(1);
    if (saved_out < 0) {
        free(work);
        return 2;
    }
    signal(SIGPIPE, SIG_IGN);
    int pfd[2];
    if (pipe(pfd) != 0) {
        close(saved_out);
        free(work);
        return 2;
    }
    close(pfd[0]);
    if (dup2(pfd[1], 1) < 0) {
        close(pfd[1]);
        close(saved_out);
        free(work);
        return 2;
    }
    close(pfd[1]);

    for (int k = 6; k < 8; k++) {
        size_t used = 0;
        size_t bound = 16384 + 32768 + 4 * costs[k];
        if (!measure_stack_pattern(run_ps_case, k, NULL, want_rcs[k], bound, &used)) {
            all_ok = 0;
        }
    }

    if (dup2(saved_out, 1) < 0) {
        close(saved_out);
        free(work);
        return 2;
    }
    close(saved_out);

    printf("pat_stops: %d %d\n", (int)sp, all_ok);
    free(work);
    return 0;
}
`,
		wantStdout: "pat_stops: 0 1\n",
		wantStops: []expectedError{
			{code: "R0504", line: 11, column: 9},
			{code: "R0505", line: 18, column: 22},
			{code: "R0506", line: 25, column: 30},
			{code: "R0508", line: 32, column: 33},
			{code: "R0509", line: 40, column: 9},
			{code: "R0510", line: 49, column: 9},
		},
		wantExit: 0,
	},

	// Case 6b (Item 6): Rules 35.6, 33.1, 33.6, 5.6.
	buildDeepBytesLibraryCase(),

	// Case 7 (Item 7): Rules 35.8, 35.10, 12.4.
	// With a locale whose decimal point is a comma, or takes two bytes
	// (U+066B; ps_AF is the only such locale of glibc), printed f32 and f64
	// have a point. See needsLocale for systems without such a locale.
	buildLocaleLibraryCase("locale_decimal_point_35_8", "de_DE", ",",
		"de_DE", "fr_FR", "es_ES", "it_IT", "pt_BR", "nl_NL", "pl_PL"),
	buildLocaleLibraryCase("locale_long_decimal_point_35_8", "ps_AF", "\u066b",
		"ps_AF", "fa_IR", "ar_SA", "ar_EG"),

	// Case 8: Rules 28.4, 35.8, 36.2.
	// A store4 or store8 that stops with R0201 writes no byte, inside or
	// outside the slice, as seen from C; a store4 or store8 that succeeds
	// writes exactly those lanes and nothing else.
	buildLanesStoreStopCase(),
}

// buildLanesStoreStopCase checks rules 28.4, 35.8 and 36.2 from C: for each
// lane element type (f32, i32, u32, f64) and width (store4, store8), stopping
// indices and a slice shorter than the lanes return 201 and leave every byte
// of the buffer (including guard elements before and after the slice) intact;
// indices 0 and len - lanes return 0 and change only those lanes.
func buildLanesStoreStopCase() libraryCallCase {
	// Each of the 8 exported functions runs 8 stopping calls (6 bad indices on
	// len=11 plus short slices of len=lanes-1 and len=0 at index 0).
	storeLines := []int{5, 10, 15, 20, 25, 30, 35, 40}
	wantStops := make([]expectedError, 0, len(storeLines)*8)
	for _, line := range storeLines {
		for range 8 {
			wantStops = append(wantStops, expectedError{code: "R0201", line: line, column: 5})
		}
	}

	return libraryCallCase{
		name: "lanes_store_stop_no_write_28_35_8",
		libs: []librarySource{
			{
				fileName:   "lanes_store.chi",
				headerName: "lanes_store.h",
				wantDefined: []string{
					"ls_start",
					"ls_store4_f32", "ls_store8_f32",
					"ls_store4_i32", "ls_store8_i32",
					"ls_store4_u32", "ls_store8_u32",
					"ls_store4_f64", "ls_store8_f64",
				},
				chiSrc: `export "ls_start"

export "ls_store4_f32" fn store4_f32(xs: mut []f32, idx: i64) {
    let vals: [4]f32 = [1.25, -2.5, 3.75, -4.5]
    store4(mut xs, idx, load4(vals, 0))
}

export "ls_store8_f32" fn store8_f32(xs: mut []f32, idx: i64) {
    let vals: [8]f32 = [1.25, -2.5, 3.75, -4.5, 5.25, -6.5, 7.75, -8.5]
    store8(mut xs, idx, load8(vals, 0))
}

export "ls_store4_i32" fn store4_i32(xs: mut []i32, idx: i64) {
    let vals: [4]i32 = [101, -202, 303, -404]
    store4(mut xs, idx, load4(vals, 0))
}

export "ls_store8_i32" fn store8_i32(xs: mut []i32, idx: i64) {
    let vals: [8]i32 = [101, -202, 303, -404, 505, -606, 707, -808]
    store8(mut xs, idx, load8(vals, 0))
}

export "ls_store4_u32" fn store4_u32(xs: mut []u32, idx: i64) {
    let vals: [4]u32 = [1001, 2002, 3003, 4004]
    store4(mut xs, idx, load4(vals, 0))
}

export "ls_store8_u32" fn store8_u32(xs: mut []u32, idx: i64) {
    let vals: [8]u32 = [1001, 2002, 3003, 4004, 5005, 6006, 7007, 8008]
    store8(mut xs, idx, load8(vals, 0))
}

export "ls_store4_f64" fn store4_f64(xs: mut []f64, idx: i64) {
    let vals: [4]f64 = [1.125, -2.25, 3.375, -4.5]
    store4(mut xs, idx, load4(vals, 0))
}

export "ls_store8_f64" fn store8_f64(xs: mut []f64, idx: i64) {
    let vals: [8]f64 = [1.125, -2.25, 3.375, -4.5, 5.625, -6.75, 7.875, -8.5]
    store8(mut xs, idx, load8(vals, 0))
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_ls_start
#define CHIDOLI_HEADER_ls_start
#include <stdbool.h>
#include <stdint.h>
int32_t ls_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t ls_store4_f32(float *xs, int64_t xs_len_, int64_t idx);
int32_t ls_store8_f32(float *xs, int64_t xs_len_, int64_t idx);
int32_t ls_store4_i32(int32_t *xs, int64_t xs_len_, int64_t idx);
int32_t ls_store8_i32(int32_t *xs, int64_t xs_len_, int64_t idx);
int32_t ls_store4_u32(uint32_t *xs, int64_t xs_len_, int64_t idx);
int32_t ls_store8_u32(uint32_t *xs, int64_t xs_len_, int64_t idx);
int32_t ls_store4_f64(double *xs, int64_t xs_len_, int64_t idx);
int32_t ls_store8_f64(double *xs, int64_t xs_len_, int64_t idx);
#endif
`,
			},
		},
		cSrc: `#include "lanes_store.h"
#include <stdint.h>
#include <stdio.h>
#include <string.h>

#define GUARD 4
#define SLICE_LEN 11
#define TOTAL (GUARD + SLICE_LEN + GUARD)

#define DEFINE_CHECK(NAME, CTYPE, LANES, FN, INIT_EXPR) \
static int check_##NAME(const CTYPE vals[LANES]) { \
    CTYPE buf[TOTAL]; \
    CTYPE want[TOTAL]; \
    const int64_t bad_indices[6] = { \
        -1, \
        INT64_MIN, \
        SLICE_LEN - (LANES) + 1, \
        SLICE_LEN - 1, \
        SLICE_LEN, \
        INT64_MAX, \
    }; \
    int ok = 1; \
    for (int j = 0; j < 6; j++) { \
        for (int k = 0; k < TOTAL; k++) { \
            buf[k] = (INIT_EXPR); \
        } \
        memcpy(want, buf, sizeof(buf)); \
        int32_t rc = FN(buf + GUARD, SLICE_LEN, bad_indices[j]); \
        if (rc != 201 || memcmp(buf, want, sizeof(buf)) != 0) { \
            ok = 0; \
        } \
    } \
    const int64_t short_lens[2] = {(LANES) - 1, 0}; \
    for (int j = 0; j < 2; j++) { \
        for (int k = 0; k < TOTAL; k++) { \
            buf[k] = (INIT_EXPR); \
        } \
        memcpy(want, buf, sizeof(buf)); \
        int32_t rc = FN(buf + GUARD, short_lens[j], 0); \
        if (rc != 201 || memcmp(buf, want, sizeof(buf)) != 0) { \
            ok = 0; \
        } \
    } \
    const int64_t ok_indices[2] = {0, SLICE_LEN - (LANES)}; \
    for (int j = 0; j < 2; j++) { \
        for (int k = 0; k < TOTAL; k++) { \
            buf[k] = (INIT_EXPR); \
        } \
        memcpy(want, buf, sizeof(buf)); \
        for (int l = 0; l < (LANES); l++) { \
            want[GUARD + ok_indices[j] + l] = vals[l]; \
        } \
        int32_t rc = FN(buf + GUARD, SLICE_LEN, ok_indices[j]); \
        if (rc != 0 || memcmp(buf, want, sizeof(buf)) != 0) { \
            ok = 0; \
        } \
    } \
    return ok; \
}

DEFINE_CHECK(store4_f32, float, 4, ls_store4_f32, 100.0f + (float)k)
DEFINE_CHECK(store8_f32, float, 8, ls_store8_f32, 100.0f + (float)k)
DEFINE_CHECK(store4_i32, int32_t, 4, ls_store4_i32, (int32_t)(10000 + k))
DEFINE_CHECK(store8_i32, int32_t, 8, ls_store8_i32, (int32_t)(10000 + k))
DEFINE_CHECK(store4_u32, uint32_t, 4, ls_store4_u32, (uint32_t)(10000 + k))
DEFINE_CHECK(store8_u32, uint32_t, 8, ls_store8_u32, (uint32_t)(10000 + k))
DEFINE_CHECK(store4_f64, double, 4, ls_store4_f64, 100.0 + (double)k)
DEFINE_CHECK(store8_f64, double, 8, ls_store8_f64, 100.0 + (double)k)

int main(void) {
    int32_t rc = ls_start(NULL, 0, 1048576);
    printf("start: %d\n", (int)rc);

    /* The stops are compared in order, so no two calls share a printf. */
    int r4, r8;
    static const float f32_4[4] = {1.25f, -2.5f, 3.75f, -4.5f};
    static const float f32_8[8] = {1.25f, -2.5f, 3.75f, -4.5f, 5.25f, -6.5f, 7.75f, -8.5f};
    static const int32_t i32_4[4] = {101, -202, 303, -404};
    static const int32_t i32_8[8] = {101, -202, 303, -404, 505, -606, 707, -808};
    static const uint32_t u32_4[4] = {1001u, 2002u, 3003u, 4004u};
    static const uint32_t u32_8[8] = {1001u, 2002u, 3003u, 4004u, 5005u, 6006u, 7007u, 8008u};
    static const double f64_4[4] = {1.125, -2.25, 3.375, -4.5};
    static const double f64_8[8] = {1.125, -2.25, 3.375, -4.5, 5.625, -6.75, 7.875, -8.5};

    r4 = check_store4_f32(f32_4);
    r8 = check_store8_f32(f32_8);
    printf("f32: %d %d\n", r4, r8);
    r4 = check_store4_i32(i32_4);
    r8 = check_store8_i32(i32_8);
    printf("i32: %d %d\n", r4, r8);
    r4 = check_store4_u32(u32_4);
    r8 = check_store8_u32(u32_8);
    printf("u32: %d %d\n", r4, r8);
    r4 = check_store4_f64(f64_4);
    r8 = check_store8_f64(f64_8);
    printf("f64: %d %d\n", r4, r8);
    return 0;
}
`,
		wantStdout: "" +
			"start: 0\n" +
			"f32: 1 1\n" +
			"i32: 1 1\n" +
			"u32: 1 1\n" +
			"f64: 1 1\n",
		wantStops: wantStops,
		wantExit:  0,
	}
}

// buildLocaleLibraryCase returns a case that prints floats from a library
// under the first of the locales whose decimal point is point.
func buildLocaleLibraryCase(name, needsLocale, point string, locales ...string) libraryCallCase {
	var candidates strings.Builder
	for _, l := range locales {
		fmt.Fprintf(&candidates, "        \"%s.UTF-8\",\n        \"%s.utf8\",\n        \"%s\",\n", l, l, l)
	}
	return libraryCallCase{
		name:        name,
		needsLocale: needsLocale,
		libs: []librarySource{
			{
				fileName:    "loc.chi",
				headerName:  "loc.h",
				wantDefined: []string{"loc_start", "loc_print"},
				chiSrc: `export "loc_start"

export "loc_print" fn print_floats(a: f32, b: f64) {
    print(a)
    print(b)
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_loc_start
#define CHIDOLI_HEADER_loc_start
#include <stdbool.h>
#include <stdint.h>
int32_t loc_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t loc_print(float a, double b);
#endif
`,
			},
		},
		cSrc: `#include "loc.h"
#include <locale.h>
#include <stdio.h>
#include <string.h>

int main(void) {
    static const char *const candidates[] = {
` + candidates.String() + `    };
    int found = 0;
    for (size_t i = 0; i < sizeof(candidates) / sizeof(candidates[0]); i++) {
        if (setlocale(LC_ALL, candidates[i]) != NULL) {
            struct lconv *lc = localeconv();
            if (lc != NULL && lc->decimal_point != NULL && strcmp(lc->decimal_point, "` + point + `") == 0) {
                found = 1;
                break;
            }
        }
    }
    if (!found) {
        printf("NO_LOCALE\n");
        return 0;
    }

    char cbuf[32];
    snprintf(cbuf, sizeof(cbuf), "%.2f", 1.25);
    int32_t rc1 = loc_start(NULL, 0, 1048576);
    printf("%s %d\n", cbuf, (int)rc1);
    fflush(stdout);
    int32_t rc2 = loc_print(1.5f, 1.25);
    int32_t rc3 = loc_print(-0.5f, -0x1p100);
    printf("%d %d\n", (int)rc2, (int)rc3);
    return 0;
}
`,
		wantStdout: "" +
			"1" + point + "25 0\n" +
			"1.5\n" +
			"1.25\n" +
			"-0.5\n" +
			"-1.2676506002282294e+30\n" +
			"0 0\n",
		wantStops: nil,
		wantExit:  0,
	}
}

// TestLibraryMoreTestProgramsCompile verifies every .chi library and C test
// program in libraryCallMoreCases without needing `build --library`.
func TestLibraryMoreTestProgramsCompile(t *testing.T) {
	runner, listed := setupLayoutSectionTest(t, "35")
	ccs := requireCCompilers(t)

	for _, tc := range libraryCallMoreCases {
		tc := tc
		t.Run("calls_"+tc.name, func(t *testing.T) {
			t.Parallel()
			checkLibraryCallCaseCompiles(t, runner, listed, ccs, tc)
		})
	}
}

// TestCompilerLibraryCallsMore runs the additional 35.12 library call cases
// against `build --library` and `check --c-header` with Clang and real GCC.
func TestCompilerLibraryCallsMore(t *testing.T) {
	runner, listed := setupLayoutSectionTest(t, "35")
	ccs := requireCCompilers(t)

	for _, tc := range libraryCallMoreCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, cc := range ccs {
				cc := cc
				t.Run(cc.name, func(t *testing.T) {
					runLibraryCallCase(t, runner, listed, cc, tc)
				})
			}
		})
	}
}

// TestCompilerLibraryCallsSanitized builds the library programs of both files
// from `--emit-c` with the flags of 35.10 in two separate sanitizer modes:
// UndefinedBehaviorSanitizer (running every case, including R0401 and the
// stack-pattern measurements) and AddressSanitizer (running on a thread with
// the 8 GiB stack of 14.7, omitting noSanitize cases and omitting R0401 via
// CHIDOLI_SANITIZED per 14.7, 35.10 and 35.12).
func TestCompilerLibraryCallsSanitized(t *testing.T) {
	runner, listed := setupLayoutSectionTest(t, "35")
	ccs := requireCCompilers(t)

	all := make([]libraryCallCase, 0, len(libraryCallCases)+len(libraryCallMoreCases))
	all = append(all, libraryCallCases...)
	all = append(all, libraryCallMoreCases...)

	for _, tc := range all {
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

// stackPatternHelperC is a shared C translation unit for measuring stack usage
// on a pattern-filled thread stack from a local anchor below a 2048-byte
// margin. The margin covers the worker's own frame, also in the build with
// UndefinedBehaviorSanitizer, so nothing live is painted.
// It distinguishes an invalid measurement setup from a valid call that stays
// within the margin, and calibrates the worker with a 4096-byte positive
// control before measuring.
const stackPatternHelperC = `#define _POSIX_C_SOURCE 200809L
#include <pthread.h>
#include <stdint.h>
#include <stdlib.h>

typedef int32_t (*stack_pattern_fn)(int kind, void *arg);

struct stack_pattern_ctx {
    void *stack_base;
    size_t stack_sz;
    stack_pattern_fn fn;
    int kind;
    void *arg;
    int32_t rc;
    size_t used;
    int valid_setup;
    int touched;
};

static int32_t stack_pattern_calibrate_fn(int kind, void *arg) {
    (void)kind;
    (void)arg;
    volatile uint8_t probe[4096];
    for (size_t i = 0; i < sizeof(probe); i++) {
        probe[i] = (uint8_t)(i ^ 0x5A);
    }
    return probe[0] == 0x5A ? 0 : -1;
}

static void *stack_pattern_worker(void *arg) {
    struct stack_pattern_ctx *c = (struct stack_pattern_ctx *)arg;
    volatile uint8_t anchor = 0;
    uintptr_t base_addr = (uintptr_t)c->stack_base;
    uintptr_t ref_addr = (uintptr_t)&anchor;
    const size_t margin = 2048;
    if (ref_addr <= base_addr + margin || ref_addr >= base_addr + c->stack_sz) {
        c->valid_setup = 0;
        c->touched = 0;
        c->used = 0;
        return NULL;
    }
    c->valid_setup = 1;
    size_t ref_off = (size_t)(ref_addr - base_addr);
    size_t fill_len = ref_off - margin;
    volatile uint8_t *p = (volatile uint8_t *)c->stack_base;
    for (size_t i = 0; i < fill_len; i++) {
        p[i] = 0xA5;
    }
    stack_pattern_fn volatile call = c->fn;
    c->rc = call(c->kind, c->arg);
    size_t low = fill_len;
    for (size_t i = 0; i < fill_len; i++) {
        if (p[i] != 0xA5) {
            low = i;
            break;
        }
    }
    if (low < fill_len) {
        c->used = ref_off - low;
        c->touched = 1;
    } else {
        c->used = margin;
        c->touched = 0;
    }
    return NULL;
}

static int run_stack_pattern_once(stack_pattern_fn fn, int kind, void *arg,
                                  int32_t *out_rc, size_t *out_used, int *out_touched) {
    const size_t stack_sz = 262144;
    void *mem = NULL;
    if (posix_memalign(&mem, 65536, stack_sz) != 0 || !mem) {
        return 0;
    }
    pthread_attr_t attr;
    if (pthread_attr_init(&attr) != 0) {
        free(mem);
        return 0;
    }
    if (pthread_attr_setstack(&attr, mem, stack_sz) != 0) {
        pthread_attr_destroy(&attr);
        free(mem);
        return 0;
    }
    struct stack_pattern_ctx ctx;
    ctx.stack_base = mem;
    ctx.stack_sz = stack_sz;
    ctx.fn = fn;
    ctx.kind = kind;
    ctx.arg = arg;
    ctx.rc = -99;
    ctx.used = 0;
    ctx.valid_setup = 0;
    ctx.touched = 0;

    pthread_t th;
    if (pthread_create(&th, &attr, stack_pattern_worker, &ctx) != 0) {
        pthread_attr_destroy(&attr);
        free(mem);
        return 0;
    }
    pthread_join(th, NULL);
    pthread_attr_destroy(&attr);
    free(mem);

    if (!ctx.valid_setup) {
        return 0;
    }
    *out_rc = ctx.rc;
    *out_used = ctx.used;
    *out_touched = ctx.touched;
    return 1;
}

int measure_stack_pattern(stack_pattern_fn fn, int kind, void *arg,
                          int32_t want_rc, size_t max_bound, size_t *out_used) {
    static int calibrated = 0;
    if (!calibrated) {
        int32_t cal_rc = -1;
        size_t cal_used = 0;
        int cal_touched = 0;
        if (!run_stack_pattern_once(stack_pattern_calibrate_fn, 0, NULL, &cal_rc, &cal_used, &cal_touched)) {
            return 0;
        }
        if (cal_rc != 0 || !cal_touched || cal_used < 4096) {
            return 0;
        }
        calibrated = 1;
    }
    int32_t rc = -99;
    size_t used = 0;
    int touched = 0;
    if (!run_stack_pattern_once(fn, kind, arg, &rc, &used, &touched)) {
        return 0;
    }
    *out_used = used;
    return rc == want_rc && used <= max_bound;
}
`
