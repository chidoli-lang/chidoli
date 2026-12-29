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
    int direct_ok = 1;
    for (int32_t k = 1; k <= 16; k++) {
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
    struct Bag *sentinel = (struct Bag *)work;
    struct Bag *bag = sentinel;
    int64_t ox = 1;
    int32_t ro1 = sm_open_stop(blk, 256, 1, &ox, &bag);
    int64_t rlen = -1;
    int32_t rr1 = sm_read_bag((const struct Bag *)blk, &rlen);
    int keep1 = (bag == sentinel);

    ox = 2;
    int32_t ro2 = sm_open_stop(blk, 256, 2, &ox, &bag);
    int32_t rr2 = sm_read_bag((const struct Bag *)blk, &rlen);
    int keep2 = (bag == sentinel);

    ox = 3;
    int32_t ro3 = sm_open_stop(blk, 256, 3, &ox, &bag);
    int32_t rr3 = sm_read_bag((const struct Bag *)blk, &rlen);
    int keep3 = (bag == sentinel);
    int64_t ox3 = ox;

    ox = 4;
    int32_t ro4 = sm_open_stop(blk, 256, 4, &ox, &bag);
    int32_t rr4 = sm_read_bag(bag, &rlen);
    printf("open_stops: %d %d %d %d %d %d %d %d %d %" PRId64 " %d %d %" PRId64 " %d %" PRId64 "\n",
           (int)ro1, (int)rr1, keep1,
           (int)ro2, (int)rr2, keep2,
           (int)ro3, (int)rr3, keep3, ox3,
           (int)ro4, (void *)bag == blk, ox, (int)rr4, rlen);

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
			"open_stops: 501 -7 1 503 -7 1 102 -7 1 23 0 1 14 0 0\n",
		wantStops: wantStops,
		wantExit:  0,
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
				wantDefined:    []string{"th_start", "th_open", "th_run", "th_read", "th_tick"},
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
static int32_t g_t2_start = -99;
static int32_t g_t3_read = -99;
static int32_t g_t3_start = -99;
static int32_t g_t4_read = -99;
static int64_t g_t4_val = -99;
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
    g_t2_start = th_start(g_work, 256, 1048576);

    pthread_mutex_lock(&g_mu);
    g_stage = 2;
    pthread_cond_broadcast(&g_cv);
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
    g_t3_start = th_start(NULL, -1, 0);

    pthread_mutex_lock(&g_mu);
    g_stage = 3;
    pthread_cond_broadcast(&g_cv);
    pthread_mutex_unlock(&g_mu);
    return NULL;
}

static void *worker4(void *arg) {
    (void)arg;
    g_t4_read = th_read(g_box, &g_t4_val);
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

    pthread_t t1, t2, t3, t4;
    if (pthread_create(&t1, NULL, worker1, NULL) != 0 ||
        pthread_create(&t2, NULL, worker2, NULL) != 0 ||
        pthread_create(&t3, NULL, worker3, NULL) != 0) {
        return 2;
    }
    pthread_join(t1, NULL);
    pthread_join(t2, NULL);
    pthread_join(t3, NULL);

    if (pthread_create(&t4, NULL, worker4, NULL) != 0) {
        return 2;
    }
    pthread_join(t4, NULL);

    printf("init: %d %d %d %" PRId64 "\n", (int)rc_s, (int)rc_o, (int)rc_t0, t0);
    printf("t1: %d %" PRId64 "\n", (int)g_t1_rc, g_t1_val);
    printf("t2: %d %d\n", (int)g_t2_read, (int)g_t2_start);
    printf("t3: %d %d\n", (int)g_t3_read, (int)g_t3_start);
    printf("t4: %d %" PRId64 " %d %" PRId64 " %d\n",
           (int)g_t4_read, g_t4_val, (int)g_t4_tick, g_t4_clk, (int)g_t4_start);

    free(blk);
    free(g_work);
    return 0;
}
`,
		wantStdout: "" +
			"init: 0 0 0 0\n" +
			"t1: 0 35\n" +
			"t2: -1 -1\n" +
			"t3: -1 -1\n" +
			"t4: 0 35 0 1000 0\n",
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
					"NAN", "INFINITY", "PRId64", "errno", "offsetof", "assert",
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

export "errno" fn f_errno(mem: mut Arena, tag: i64) -> NULL {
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
int32_t errno(void *mem, int64_t mem_len_, int64_t tag, struct struct_NULL **result_);
int32_t offsetof(const struct struct_NULL *w, int64_t *result_);
int32_t assert(int32_t atomic_n__, int32_t item_t_, int32_t *result_);
#endif
`,
			},
		},
		cSrc: `#include "names.h"

// Wrappers defined before system headers (27.6) so exported function names
// that system headers define as macros can be called cleanly.
static int32_t wrap_start(void *m, int64_t n, int64_t s) { return SEEK_SET(m, n, s); }
static int32_t wrap_bufsiz(const struct struct_EOF *e, int32_t a, int32_t b, int32_t *r) { return BUFSIZ(e, a, b, r); }
static int32_t wrap_eof(const struct struct_SIGINT *s, int32_t a, int32_t *r) { return EOF(s, a, r); }
static int32_t wrap_einval(const struct struct_EINVAL *e, int32_t a, int32_t *r) { return EINVAL(e, a, r); }
static int32_t wrap_sigint(const struct struct_PRId64 *p, int32_t a, int32_t *r) { return SIGINT(p, a, r); }
static int32_t wrap_nan(int32_t a, int32_t *r) { return NAN(a, r); }
static int32_t wrap_inf(int32_t a, int32_t *r) { return INFINITY(a, r); }
static int32_t wrap_pri(const uint8_t *a, int64_t al, const uint8_t *b, int64_t bl, int64_t *r) { return PRId64(a, al, b, bl, r); }
static int32_t wrap_open(void *m, int64_t ml, int64_t tag, struct struct_NULL **r) { return errno(m, ml, tag, r); }
static int32_t wrap_read(const struct struct_NULL *w, int64_t *r) { return offsetof(w, r); }
static int32_t wrap_assert(int32_t a, int32_t b, int32_t *r) { return assert(a, b, r); }

#include <assert.h>
#include <errno.h>
#include <inttypes.h>
#include <math.h>
#include <setjmp.h>
#include <signal.h>
#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>
#include "names.h"

int main(void) {
    void *blk = malloc(256);
    if (!blk) {
        return 2;
    }
    int32_t rc_s = wrap_start(NULL, 0, 1048576);

    struct struct_EOF e = {1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13};
    struct struct_SIGINT sg = {20};
    struct struct_EINVAL ev = {30};
    struct struct_PRId64 pr = {40};
    struct struct_NULL *w = NULL;
    uint8_t s1[2] = {'o', 'k'};
    uint8_t s2[3] = {'a', 'b', 'c'};

    int32_t r_buf = 0, r_eof = 0, r_ein = 0, r_sig = 0, r_nan = 0, r_inf = 0, r_ass = 0;
    int64_t r_pri = 0, r_tag = 0;

    int32_t c1 = wrap_bufsiz(&e, 14, 15, &r_buf);
    int32_t c2 = wrap_eof(&sg, 2, &r_eof);
    int32_t c3 = wrap_einval(&ev, 3, &r_ein);
    int32_t c4 = wrap_sigint(&pr, 4, &r_sig);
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
	// by as few bytes as their alignments allow and by none.
	{
		name: "overlaps_all_pairs_35_7",
		libs: []librarySource{
			{
				fileName:   "overlaps.chi",
				headerName: "overlaps.h",
				wantDefined: []string{
					"ov_start", "ov_open", "ov_open_with", "ov_nm_nm",
					"ov_nm_sr_sm_st", "ov_nm_cv", "ov_cv_cv", "ov_sr_st_cv",
					"ov_sm_sm_st_cv", "ov_wl_all", "ov_wl_wl", "ov_u8_res",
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

export "ov_cv_cv" fn cv_cv(a: ref Pair, b: mut Pair, c: mut Pair) -> i32 {
    b.a += a.a
    c.b += a.b
    return b.a + c.b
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

export "ov_u8_res" fn u8_res(x: u8) -> u8 {
    return x
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_ov_start
#define CHIDOLI_HEADER_ov_start
#include <stdbool.h>
#include <stdint.h>
struct Pair {
    int32_t a;
    int32_t b;
};
struct W;
int32_t ov_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t ov_open(void *mem, int64_t mem_len_, int64_t tag, struct W **result_);
int32_t ov_open_with(void *mem, int64_t mem_len_, int32_t *nm, const uint8_t *sr, int64_t sr_len_, uint8_t *sm, int64_t sm_len_, const uint8_t *st, int64_t st_len_, struct Pair *cv, const struct W *wr, struct W **result_);
int32_t ov_nm_nm(int32_t *a, int32_t *b, int32_t *result_);
int32_t ov_nm_sr_sm_st(int32_t *nm, const uint8_t *sr, int64_t sr_len_, uint8_t *sm, int64_t sm_len_, const uint8_t *st, int64_t st_len_, uint8_t *result_);
int32_t ov_nm_cv(int32_t *nm, const struct Pair *cr, struct Pair *cm, int32_t *result_);
int32_t ov_cv_cv(const struct Pair *a, struct Pair *b, struct Pair *c, int32_t *result_);
int32_t ov_sr_st_cv(const int32_t *sr, int64_t sr_len_, const uint8_t *st, int64_t st_len_, const struct Pair *cr, struct Pair *cm, int32_t *result_);
int32_t ov_sm_sm_st_cv(uint8_t *s1, int64_t s1_len_, uint8_t *s2, int64_t s2_len_, const uint8_t *st, int64_t st_len_, const struct Pair *cr, struct Pair *cm, uint8_t *result_);
int32_t ov_wl_all(const struct W *wr, struct W *wm, int32_t *nm, const uint8_t *sr, int64_t sr_len_, uint8_t *sm, int64_t sm_len_, const uint8_t *st, int64_t st_len_, const struct Pair *cr, struct Pair *cm, int64_t *result_);
int32_t ov_wl_wl(const struct W *a, const struct W *b, int64_t *result_);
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

int main(void) {
    // One 1024-byte malloc region for worlds/blocks/work so adjacent addresses
    // belong to the same allocation and obey C11 6.5.6 and 35.9.
    uint8_t *arena = (uint8_t *)calloc(1, 1024);
    uint8_t *misc = (uint8_t *)calloc(1, 256);
    if (!arena || !misc) {
        return 2;
    }
    // Layout in arena:
    //   [0..256)   w1 block
    //   [256..512) w2 block
    //   [512..768) bl block (for opening)
    //   [768..832) work block (64 bytes)
    //   [832..960) scratch for adjacent scalars/slices/pairs
    uint8_t *b_w1 = arena + 0;
    uint8_t *b_w2 = arena + 256;
    uint8_t *b_bl = arena + 512;
    uint8_t *b_wk = arena + 768;
    uint8_t *b_adj = arena + 832;
    // Initialize b_adj with ASCII 'a' so it is valid UTF-8 and defined values.
    memset(b_adj, 'a', 128);
    memset(misc, 'a', 256);

    int32_t rc0 = ov_start(b_wk, 64, 1048576);
    struct W *w1 = NULL, *w2 = NULL, *w3 = NULL;
    int32_t rc1 = ov_open(b_w1, 256, 10, &w1);
    int32_t rc2 = ov_open(b_w2, 256, 20, &w2);
    printf("init: %d %d %d\n", (int)rc0, (int)rc1, (int)rc2);

    int32_t i32a[6] = {1, 2, 3, 4, 5, 6};
    struct Pair p_arr[4] = {{1, 2}, {3, 4}, {5, 6}, {7, 8}};
    uint8_t u8a[16];
    memset(u8a, 'a', sizeof(u8a));
    int32_t r32 = 0;
    int64_t r64 = 0;
    uint8_t r8 = 0;

    // 1. NM + NM, NM + RS (4 bytes / 0 bytes).
    int32_t ov = ov_nm_nm(&i32a[0], &i32a[0], &r32);
    int32_t ad = ov_nm_nm(&i32a[0], &i32a[1], &r32);
    int ok1 = check_pair(ov, ad);
    ov = ov_nm_nm(&i32a[0], &i32a[1], &i32a[1]);
    ad = ov_nm_nm(&i32a[0], &i32a[1], &i32a[2]);
    ok1 &= check_pair(ov, ad);

    // 2. NM + SR, NM + SM, NM + ST, SR + RS, SM + RS, ST + RS (1 byte / 0 bytes).
    int32_t *m_nm = (int32_t *)(void *)(misc + 0);
    *m_nm = 10;
    ov = ov_nm_sr_sm_st(m_nm, misc + 3, 2, u8a + 0, 2, u8a + 4, 2, &r8);
    ad = ov_nm_sr_sm_st(m_nm, misc + 4, 2, u8a + 0, 2, u8a + 4, 2, &r8);
    int ok2 = check_pair(ov, ad);
    ov = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, misc + 3, 2, u8a + 4, 2, &r8);
    ad = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, misc + 4, 2, u8a + 4, 2, &r8);
    ok2 &= check_pair(ov, ad);
    ov = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, u8a + 4, 2, misc + 3, 2, &r8);
    ad = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, u8a + 4, 2, misc + 4, 2, &r8);
    ok2 &= check_pair(ov, ad);
    ov = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, u8a + 4, 2, u8a + 8, 2, u8a + 1);
    ad = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, u8a + 4, 2, u8a + 8, 2, u8a + 2);
    ok2 &= check_pair(ov, ad);
    ov = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, u8a + 4, 2, u8a + 8, 2, u8a + 5);
    ad = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, u8a + 4, 2, u8a + 8, 2, u8a + 6);
    ok2 &= check_pair(ov, ad);
    ov = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, u8a + 4, 2, u8a + 8, 2, u8a + 9);
    ad = ov_nm_sr_sm_st(m_nm, u8a + 0, 2, u8a + 4, 2, u8a + 8, 2, u8a + 10);
    ok2 &= check_pair(ov, ad);

    // 3. NM + CV (ref & mut), CV + CV (ref+mut & mut+mut by 4 bytes), CV + RS.
    ov = ov_nm_cv(&p_arr[0].b, &p_arr[0], &p_arr[2], &r32);
    ad = ov_nm_cv(&p_arr[1].a, &p_arr[0], &p_arr[2], &r32);
    int ok3 = check_pair(ov, ad);
    ov = ov_nm_cv(&p_arr[2].b, &p_arr[0], &p_arr[2], &r32);
    ad = ov_nm_cv(&p_arr[1].a, &p_arr[0], &p_arr[2], &r32);
    ok3 &= check_pair(ov, ad);
    struct Pair *p_shift = (struct Pair *)((uintptr_t)&p_arr[0] + 4);
    ov = ov_cv_cv(&p_arr[0], p_shift, &p_arr[3], &r32);
    ad = ov_cv_cv(&p_arr[0], &p_arr[1], &p_arr[3], &r32);
    ok3 &= check_pair(ov, ad);
    ov = ov_cv_cv(&p_arr[3], &p_arr[0], p_shift, &r32);
    ad = ov_cv_cv(&p_arr[3], &p_arr[0], &p_arr[1], &r32);
    ok3 &= check_pair(ov, ad);
    ov = ov_cv_cv(&p_arr[0], &p_arr[1], &p_arr[2], &p_arr[0].b);
    ad = ov_cv_cv(&p_arr[0], &p_arr[1], &p_arr[2], &p_arr[3].a);
    ok3 &= check_pair(ov, ad);
    ov = ov_cv_cv(&p_arr[0], &p_arr[1], &p_arr[2], &p_arr[1].b);
    ad = ov_cv_cv(&p_arr[0], &p_arr[1], &p_arr[2], &p_arr[3].a);
    ok3 &= check_pair(ov, ad);

    // 4. SR + ST (read-only allowed), SR + CV (ref allowed, mut -6), ST + CV(mut).
    int32_t ro_sr_st = ov_sr_st_cv(i32a, 1, (const uint8_t *)u8a, 2, &p_arr[0], &p_arr[1], &r32);
    int32_t ro_sr_cv = ov_sr_st_cv(&p_arr[0].a, 2, u8a, 2, &p_arr[0], &p_arr[1], &r32);
    ov = ov_sr_st_cv(&p_arr[1].b, 1, u8a, 2, &p_arr[0], &p_arr[1], &r32);
    ad = ov_sr_st_cv(&p_arr[2].a, 1, u8a, 2, &p_arr[0], &p_arr[1], &r32);
    int ok4 = (ro_sr_st == 0 && ro_sr_cv == 0) && check_pair(ov, ad);
    // SM + SM, SM + ST, SM + CV (ref & mut), ST + CV (mut).
    ov = ov_sm_sm_st_cv(u8a + 0, 3, u8a + 2, 3, u8a + 8, 2, &p_arr[0], &p_arr[1], &r8);
    ad = ov_sm_sm_st_cv(u8a + 0, 3, u8a + 3, 3, u8a + 8, 2, &p_arr[0], &p_arr[1], &r8);
    ok4 &= check_pair(ov, ad);
    ov = ov_sm_sm_st_cv(u8a + 0, 3, u8a + 6, 2, u8a + 2, 2, &p_arr[0], &p_arr[1], &r8);
    ad = ov_sm_sm_st_cv(u8a + 0, 3, u8a + 6, 2, u8a + 3, 2, &p_arr[0], &p_arr[1], &r8);
    ok4 &= check_pair(ov, ad);
    struct Pair *mp1 = (struct Pair *)(void *)(misc + 16);
    mp1->a = 1;
    mp1->b = 2;
    ov = ov_sm_sm_st_cv(misc + 23, 2, u8a + 0, 2, u8a + 4, 2, mp1, &p_arr[1], &r8);
    ad = ov_sm_sm_st_cv(misc + 24, 2, u8a + 0, 2, u8a + 4, 2, mp1, &p_arr[1], &r8);
    ok4 &= check_pair(ov, ad);
    ov = ov_sm_sm_st_cv(misc + 23, 2, u8a + 0, 2, u8a + 4, 2, &p_arr[0], mp1, &r8);
    ad = ov_sm_sm_st_cv(misc + 24, 2, u8a + 0, 2, u8a + 4, 2, &p_arr[0], mp1, &r8);
    ok4 &= check_pair(ov, ad);
    ov = ov_sm_sm_st_cv(u8a + 0, 2, u8a + 4, 2, misc + 23, 2, &p_arr[0], mp1, &r8);
    ad = ov_sm_sm_st_cv(u8a + 0, 2, u8a + 4, 2, misc + 24, 2, &p_arr[0], mp1, &r8);
    ok4 &= check_pair(ov, ad);

    // 5. WL + {NM, SR, SM, ST, CV, WL, RS} (end of world block vs adjacent).
    int32_t *adj_i32 = (int32_t *)(void *)(arena + 512);
    *adj_i32 = 1;
    struct Pair *adj_p = (struct Pair *)(void *)(arena + 512);
    // WL(mut) + NM
    ov = ov_wl_all(w1, w2, (int32_t *)((uintptr_t)w2 + 252), u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], &p_arr[1], &r64);
    ad = ov_wl_all(w1, w2, adj_i32, u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], &p_arr[1], &r64);
    int ok5 = check_pair(ov, ad);
    // WL(mut) + SR
    ov = ov_wl_all(w1, w2, &i32a[0], (const uint8_t *)((uintptr_t)w2 + 255), 2, u8a + 2, 1, u8a + 4, 1, &p_arr[0], &p_arr[1], &r64);
    ad = ov_wl_all(w1, w2, &i32a[0], b_bl, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], &p_arr[1], &r64);
    ok5 &= check_pair(ov, ad);
    // WL(ref) + SM and WL(mut) + SM
    ov = ov_wl_all(w1, w2, &i32a[0], u8a, 1, (uint8_t *)((uintptr_t)w1 + 255), 2, u8a + 4, 1, &p_arr[0], &p_arr[1], &r64);
    ad = ov_wl_all(w1, w2, &i32a[0], u8a, 1, b_bl, 1, u8a + 4, 1, &p_arr[0], &p_arr[1], &r64);
    ok5 &= check_pair(ov, ad);
    // WL(mut) + ST
    ov = ov_wl_all(w1, w2, &i32a[0], u8a, 1, u8a + 2, 1, (const uint8_t *)((uintptr_t)w2 + 255), 2, &p_arr[0], &p_arr[1], &r64);
    ad = ov_wl_all(w1, w2, &i32a[0], u8a, 1, u8a + 2, 1, b_adj, 1, &p_arr[0], &p_arr[1], &r64);
    ok5 &= check_pair(ov, ad);
    // WL(mut) + CV(ref) and WL(ref) + CV(mut)
    ov = ov_wl_all(w1, w2, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, (const struct Pair *)((uintptr_t)w2 + 252), &p_arr[1], &r64);
    ad = ov_wl_all(w1, w2, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, adj_p, &p_arr[1], &r64);
    ok5 &= check_pair(ov, ad);
    ov = ov_wl_all(w1, w2, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], (struct Pair *)((uintptr_t)w1 + 252), &r64);
    ad = ov_wl_all(w1, w2, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], adj_p, &r64);
    ok5 &= check_pair(ov, ad);
    // WL(ref) + WL(mut) same world -> -6; WL(ref) + WL(ref) same world -> 0.
    ov = ov_wl_all(w1, w1, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], &p_arr[1], &r64);
    ad = ov_wl_wl(w1, w1, &r64);
    ok5 &= check_pair(ov, ad);
    // WL + RS (8 bytes at end vs adjacent).
    int64_t *adj_i64 = (int64_t *)(void *)(arena + 512);
    ov = ov_wl_all(w1, w2, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], &p_arr[1], (int64_t *)((uintptr_t)w2 + 248));
    ad = ov_wl_all(w1, w2, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], &p_arr[1], adj_i64);
    ok5 &= check_pair(ov, ad);

    // 6. BL + {NM, SR, SM, ST, CV, WL, WK, RS}.
    int32_t *wk_adj_i32 = (int32_t *)(void *)(b_adj + 0);
    *wk_adj_i32 = 1;
    struct Pair *wk_adj_p = (struct Pair *)(void *)(b_adj + 16);
    wk_adj_p->a = 1;
    wk_adj_p->b = 2;
    ov = ov_open_with(b_bl, 256, (int32_t *)(void *)(b_bl + 252), u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], w1, &w3);
    ad = ov_open_with(b_bl, 256, wk_adj_i32, u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], w1, &w3);
    int ok6 = check_pair(ov, ad);
    ov = ov_open_with(b_bl, 256, &i32a[0], b_bl + 255, 2, u8a + 2, 1, u8a + 4, 1, &p_arr[0], w1, &w3);
    ad = ov_open_with(b_bl, 256, &i32a[0], b_adj, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], w1, &w3);
    ok6 &= check_pair(ov, ad);
    ov = ov_open_with(b_bl, 256, &i32a[0], u8a, 1, b_bl + 255, 2, u8a + 4, 1, &p_arr[0], w1, &w3);
    ad = ov_open_with(b_bl, 256, &i32a[0], u8a, 1, b_adj + 32, 1, u8a + 4, 1, &p_arr[0], w1, &w3);
    ok6 &= check_pair(ov, ad);
    ov = ov_open_with(b_bl, 256, &i32a[0], u8a, 1, u8a + 2, 1, b_bl + 255, 2, &p_arr[0], w1, &w3);
    ad = ov_open_with(b_bl, 256, &i32a[0], u8a, 1, u8a + 2, 1, b_adj + 48, 1, &p_arr[0], w1, &w3);
    ok6 &= check_pair(ov, ad);
    ov = ov_open_with(b_bl, 256, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, (struct Pair *)(void *)(b_bl + 252), w1, &w3);
    ad = ov_open_with(b_bl, 256, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, wk_adj_p, w1, &w3);
    ok6 &= check_pair(ov, ad);
    // BL + WL (16-byte overlap at end of w2 vs adjacent b_bl).
    ov = ov_open_with(b_w2 + 240, 256, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], w2, &w3);
    ad = ov_open_with(b_bl, 256, &i32a[0], u8a, 1, u8a + 2, 1, u8a + 4, 1, &p_arr[0], w2, &w3);
    ok6 &= check_pair(ov, ad);
    // BL + WK (16-byte overlap at start of b_wk vs adjacent b_bl).
    ov = ov_open(b_bl + 16, 256, 1, &w3);
    ad = ov_open(b_bl, 256, 1, &w3);
    ok6 &= check_pair(ov, ad);
    // BL + RS (8-byte overlap at end of b_bl vs adjacent b_adj).
    struct W **adj_res = (struct W **)(void *)(b_adj + 64);
    ov = ov_open(b_bl, 256, 1, (struct W **)(void *)(b_bl + 248));
    ad = ov_open(b_bl, 256, 1, adj_res);
    ok6 &= check_pair(ov, ad);

    // 7. WK + {NM, SR, ST, CV, WL, RS}.
    ov = ov_nm_nm((int32_t *)(void *)(b_wk + 60), &i32a[0], &r32);
    ad = ov_nm_nm(wk_adj_i32, &i32a[0], &r32);
    int ok7 = check_pair(ov, ad);
    ov = ov_nm_sr_sm_st(&i32a[0], b_wk + 63, 2, u8a + 0, 1, u8a + 4, 1, &r8);
    ad = ov_nm_sr_sm_st(&i32a[0], b_adj, 1, u8a + 0, 1, u8a + 4, 1, &r8);
    ok7 &= check_pair(ov, ad);
    ov = ov_nm_sr_sm_st(&i32a[0], u8a + 0, 1, u8a + 4, 1, b_wk + 63, 2, &r8);
    ad = ov_nm_sr_sm_st(&i32a[0], u8a + 0, 1, u8a + 4, 1, b_adj, 1, &r8);
    ok7 &= check_pair(ov, ad);
    ov = ov_nm_cv(&i32a[0], (const struct Pair *)(void *)(b_wk + 60), &p_arr[0], &r32);
    ad = ov_nm_cv(&i32a[0], wk_adj_p, &p_arr[0], &r32);
    ok7 &= check_pair(ov, ad);
    ov = ov_u8_res(7, b_wk + 63);
    ad = ov_u8_res(7, b_adj);
    ok7 &= check_pair(ov, ad);
    // WK + WL: move work block to overlap w2 by 16 bytes -> -6, then adjacent -> 0.
    int32_t rs_ov = ov_start(b_w2 + 240, 64, 1048576);
    ov = ov_wl_wl(w1, w2, &r64);
    int32_t rs_ad = ov_start(b_w2 + 256, 64, 1048576);
    ad = ov_wl_wl(w1, w2, &r64);
    ok7 &= (rs_ov == 0 && rs_ad == 0) && check_pair(ov, ad);

    printf("ok: %d %d %d %d %d %d %d\n", ok1, ok2, ok3, ok4, ok5, ok6, ok7);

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
	// runtime for each kind of print and for a stop, measured on a stack filled
	// with a pattern, against what 35.6 and 35.10 allow. Not run with ASan.
	{
		name:         "stack_arenas_example_and_runtime_pattern",
		needsPthread: true,
		noSanitize:   true,
		libs: []librarySource{
			{
				fileName:   "memstack.chi",
				headerName: "memstack.h",
				wantDefined: []string{
					"ms_start", "ms_down", "ms_round_zero", "ms_round_three",
					"ms_print_i64", "ms_print_u64", "ms_print_bool", "ms_print_str",
					"ms_print_f32", "ms_print_f64", "ms_stop",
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

export "ms_stop" fn do_stop() {
    assert(false)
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
int32_t ms_stop(void);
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

struct pat_ctx {
    int kind;
    int32_t rc;
    volatile uintptr_t sp_entry;
};

static void *pattern_worker(void *arg) {
    struct pat_ctx *c = (struct pat_ctx *)arg;
    volatile uint8_t marker = 0;
    c->sp_entry = (uintptr_t)&marker;
    static const uint8_t hello[5] = {'h', 'e', 'l', 'l', 'o'};
    switch (c->kind) {
    case 0:
        c->rc = ms_print_i64(INT64_MIN);
        break;
    case 1:
        c->rc = ms_print_u64(UINT64_MAX);
        break;
    case 2:
        c->rc = ms_print_bool(true);
        break;
    case 3:
        c->rc = ms_print_str(hello, 5);
        break;
    case 4:
        c->rc = ms_print_f32(-1.25f);
        break;
    case 5:
        c->rc = ms_print_f64(-1.2345678901234567e-100);
        break;
    case 6:
        c->rc = ms_print_f64(NAN);
        break;
    case 7:
        c->rc = ms_stop();
        break;
    default:
        c->rc = -99;
        break;
    }
    return NULL;
}

static int measure_kind(int kind, int32_t want_rc, size_t max_allowed) {
    const size_t stack_sz = 262144;
    void *mem = NULL;
    if (posix_memalign(&mem, 65536, stack_sz) != 0 || !mem) {
        return 0;
    }
    memset(mem, 0xA5, stack_sz);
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
    struct pat_ctx ctx;
    ctx.kind = kind;
    ctx.rc = -99;
    ctx.sp_entry = 0;

    pthread_t th;
    if (pthread_create(&th, &attr, pattern_worker, &ctx) != 0) {
        pthread_attr_destroy(&attr);
        free(mem);
        return 0;
    }
    pthread_join(th, NULL);
    pthread_attr_destroy(&attr);

    uintptr_t base = (uintptr_t)mem;
    int ok = 0;
    if (ctx.rc == want_rc && ctx.sp_entry > base && ctx.sp_entry < base + stack_sz) {
        size_t entry_off = (size_t)(ctx.sp_entry - base);
        uint8_t *bytes = (uint8_t *)mem;
        size_t low = entry_off;
        for (size_t i = 0; i < entry_off; i++) {
            if (bytes[i] != 0xA5) {
                low = i;
                break;
            }
        }
        size_t used = entry_off - low;
        ok = (used > 0 && used <= max_allowed);
    }
    free(mem);
    return ok;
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

    // 3. Runtime stack for each kind of print and stop, measured on a
    // pattern-filled stack, against 35.6 & 35.10 (16 KiB export + 32 KiB
    // runtime + 4 * cost(f) <= 50304 < 65536).
    int32_t sp = ms_start(NULL, 0, 1048576);
    fflush(stdout);
    int m[8];
    m[0] = measure_kind(0, 0, 49152 + 4 * 272);
    m[1] = measure_kind(1, 0, 49152 + 4 * 272);
    m[2] = measure_kind(2, 0, 49152 + 4 * 258);
    m[3] = measure_kind(3, 0, 49152 + 4 * 288);
    m[4] = measure_kind(4, 0, 49152 + 4 * 264);
    m[5] = measure_kind(5, 0, 49152 + 4 * 272);
    m[6] = measure_kind(6, 0, 49152 + 4 * 272);
    m[7] = measure_kind(7, 301, 49152 + 4 * 257);
    printf("pat: %d %d %d %d %d %d %d %d %d\n",
           (int)sp, m[0], m[1], m[2], m[3], m[4], m[5], m[6], m[7]);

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
			"-1.2345678901234567e-100\n" +
			"nan\n" +
			"pat: 0 1 1 1 1 1 1 1 1\n",
		wantStops: []expectedError{
			{code: "R0502", line: 3, column: 9},
			{code: "R0502", line: 10, column: 13},
			{code: "R0401", line: 21, column: 12},
			{code: "R0401", line: 21, column: 12},
			{code: "R0301", line: 57, column: 5},
		},
		wantExit: 0,
	},

	// Case 6b (Item 6): Rules 35.6, 33.1, 33.6, 5.6.
	buildDeepBytesLibraryCase(),

	// Case 7 (Item 7): Rules 35.8, 35.10, 12.4.
	// With a locale whose decimal point is a comma, printed f32 and f64 have a
	// point. If no such locale is installed, prints NO_COMMA_LOCALE and the Go
	// test logs with t.Log and leaves out the check.
	{
		name:               "locale_decimal_point_35_8",
		allowNoCommaLocale: true,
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
        "de_DE.UTF-8",
        "de_DE.utf8",
        "fr_FR.UTF-8",
        "fr_FR.utf8",
        "es_ES.UTF-8",
        "es_ES.utf8",
        "it_IT.UTF-8",
        "it_IT.utf8",
        "pt_BR.UTF-8",
        "nl_NL.UTF-8",
        "pl_PL.UTF-8",
        "de_DE",
        "fr_FR",
    };
    int found = 0;
    for (size_t i = 0; i < sizeof(candidates) / sizeof(candidates[0]); i++) {
        if (setlocale(LC_ALL, candidates[i]) != NULL) {
            struct lconv *lc = localeconv();
            if (lc != NULL && lc->decimal_point != NULL && lc->decimal_point[0] == ',') {
                found = 1;
                break;
            }
        }
    }
    if (!found) {
        printf("NO_COMMA_LOCALE\n");
        return 0;
    }

    char cbuf[32];
    snprintf(cbuf, sizeof(cbuf), "%.2f", 1.25);
    int32_t rc1 = loc_start(NULL, 0, 1048576);
    printf("%s %d\n", cbuf, (int)rc1);
    fflush(stdout);
    int32_t rc2 = loc_print(1.5f, 1.25);
    printf("%d\n", (int)rc2);
    return 0;
}
`,
		wantStdout: "" +
			"1,25 0\n" +
			"1.5\n" +
			"1.25\n" +
			"0\n",
		wantStops: nil,
		wantExit:  0,
	},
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
	needsLibrary(t)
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
// (except the memory/stack cases marked noSanitize) from `--emit-c` with the
// flags of 35.10 plus AddressSanitizer and UndefinedBehaviorSanitizer (35.12).
func TestCompilerLibraryCallsSanitized(t *testing.T) {
	runner, listed := setupLayoutSectionTest(t, "35")
	needsLibrary(t)
	ccs := requireCCompilers(t)

	all := make([]libraryCallCase, 0, len(libraryCallCases)+len(libraryCallMoreCases))
	all = append(all, libraryCallCases...)
	all = append(all, libraryCallMoreCases...)

	for _, tc := range all {
		if tc.noSanitize {
			continue
		}
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, cc := range ccs {
				cc := cc
				t.Run(cc.name, func(t *testing.T) {
					runLibraryCallCaseSanitized(t, runner, listed, cc, tc)
				})
			}
		})
	}
}
