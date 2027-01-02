#ifndef CHIDOLI_PARALLEL_COMMON_H
#define CHIDOLI_PARALLEL_COMMON_H

#ifdef __APPLE__
#define _DARWIN_C_SOURCE
#endif
#define _POSIX_C_SOURCE 200809L

#include <errno.h>
#include <inttypes.h>
#include <limits.h>
#include <math.h>
#include <pthread.h>
#include <setjmp.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

enum {
    CHD_SPIN_LIMIT = 20000,
    CHD_CACHE_LINE = 128,
    CHD_MAX_THREADS = 64
};

#define CHD_MAIN_BUDGET ((int64_t)67108864)
#define CHD_PART_BUDGET ((int64_t)1048576)

static _Thread_local int64_t chd_used = 0;
static _Thread_local int64_t chd_budget = CHD_MAIN_BUDGET;
static _Thread_local int chd_in_part = 0;
static _Thread_local sigjmp_buf chd_part_jmp;

static _Noreturn void chd_stop(void) {
    if (chd_in_part) {
        siglongjmp(chd_part_jmp, 1);
    }
    fflush(stdout);
    _Exit(101);
}

static inline int64_t chd_clock_ns(void) {
    struct timespec ts;
    if (clock_gettime(CLOCK_MONOTONIC, &ts) != 0) chd_stop();
    return (int64_t)ts.tv_sec * 1000000000LL + (int64_t)ts.tv_nsec;
}

static inline int64_t chk_idx(int64_t i, int64_t n) {
    if (i < 0 || (uint64_t)i >= (uint64_t)n) chd_stop();
    return i;
}

static inline int64_t chk_add_i64(int64_t a, int64_t b) {
    int64_t r;
    if (__builtin_add_overflow(a, b, &r)) chd_stop();
    return r;
}

static inline int64_t chk_sub_i64(int64_t a, int64_t b) {
    int64_t r;
    if (__builtin_sub_overflow(a, b, &r)) chd_stop();
    return r;
}

static inline int64_t chk_mul_i64(int64_t a, int64_t b) {
    int64_t r;
    if (__builtin_mul_overflow(a, b, &r)) chd_stop();
    return r;
}

static inline int64_t chk_div_i64(int64_t a, int64_t b) {
    if (b == 0 || (a == INT64_MIN && b == -1)) chd_stop();
    return a / b;
}

static inline int64_t chk_rem_i64(int64_t a, int64_t b) {
    if (b == 0 || (a == INT64_MIN && b == -1)) chd_stop();
    return a % b;
}

static inline int64_t chk_f32_to_i64(float x) {
    if (isnan(x) || x < -9223372036854775808.0f || x >= 9223372036854775808.0f) {
        chd_stop();
    }
    return (int64_t)x;
}

static inline void chd_enter_call(int64_t cost) {
    if (chd_used > chd_budget - cost) chd_stop();
    chd_used += cost;
}

static inline void chd_leave_call(int64_t cost) {
    chd_used -= cost;
}

static inline int64_t chd_parts_check(int64_t n, int64_t size) {
    if (n < 0 || size <= 0) chd_stop();
    if (n == 0) return 0;
    return 1 + (n - 1) / size;
}

static inline void chd_check_piece_len(int64_t len, int64_t n) {
    if (len != n) chd_stop();
}

static inline void chd_check_elem_len(int64_t len, int64_t parts) {
    if (len < parts) chd_stop();
}

static inline void chd_check_parallel_stack(void) {
    if (chd_used > chd_budget - CHD_PART_BUDGET) chd_stop();
}

static inline void chd_cpu_pause(void) {
#if defined(__x86_64__) || defined(__i386__)
    __builtin_ia32_pause();
#elif defined(__aarch64__)
    __asm__ __volatile__("yield" ::: "memory");
#else
    atomic_signal_fence(memory_order_seq_cst);
#endif
}

typedef void (*chd_job_fn)(int64_t part, int64_t start, int64_t len);

typedef struct {
    pthread_t thread;
    pthread_mutex_t mu;
    pthread_cond_t cv;
    _Atomic int asleep;
    int64_t parts_done;
    char pad[64];
} chd_worker_t;

static struct {
    int threads;
    int spin;
    int reverse;
    chd_worker_t *workers;
    chd_job_fn fn;
    int64_t n;
    int64_t part_size;
    int64_t parts;
    int64_t part_frame_cost;
    _Atomic int stop;
    _Atomic int64_t failed_part;
    _Alignas(CHD_CACHE_LINE) _Atomic uint32_t gen;
    _Alignas(CHD_CACHE_LINE) _Atomic int64_t next_part;
    _Alignas(CHD_CACHE_LINE) _Atomic int busy;
    char pad[CHD_CACHE_LINE];
} chd_pool;

static void chd_record_part_stop(int64_t part) {
    int64_t prev = atomic_load_explicit(&chd_pool.failed_part, memory_order_relaxed);
    while (part < prev &&
           !atomic_compare_exchange_weak_explicit(
               &chd_pool.failed_part, &prev, part,
               memory_order_release, memory_order_relaxed)) {
    }
}

__attribute__((noinline))
static void chd_run_one_part(chd_job_fn fn, int64_t k, int64_t start, int64_t len, int64_t frame_cost) {
    int64_t saved_used = chd_used;
    int64_t saved_budget = chd_budget;
    chd_budget = CHD_PART_BUDGET;
    chd_used = 0;
    chd_in_part = 1;
    if (sigsetjmp(chd_part_jmp, 0) == 0) {
        if (frame_cost > CHD_PART_BUDGET) {
            chd_stop();
        }
        chd_used = frame_cost;
        fn(k, start, len);
    } else {
        chd_record_part_stop(k);
    }
    chd_in_part = 0;
    chd_used = saved_used;
    chd_budget = saved_budget;
}

static int64_t chd_pool_work(void) {
    int64_t idx, done = 0;
    int64_t parts = chd_pool.parts;
    int64_t n = chd_pool.n;
    int64_t ps = chd_pool.part_size;
    int64_t fc = chd_pool.part_frame_cost;
    int rev = chd_pool.reverse;
    chd_job_fn fn = chd_pool.fn;
    while ((idx = atomic_fetch_add_explicit(&chd_pool.next_part, 1, memory_order_relaxed)) < parts) {
        int64_t k = rev ? (parts - 1 - idx) : idx;
        int64_t start = k * ps;
        int64_t len = (n - start < ps) ? (n - start) : ps;
        chd_run_one_part(fn, k, start, len, fc);
        done++;
    }
    return done;
}

static void *chd_worker_main(void *arg) {
    chd_worker_t *w = (chd_worker_t *)arg;
    uint32_t seen = 0;
    for (;;) {
        for (int spins = 0;;) {
            uint32_t g = atomic_load_explicit(&chd_pool.gen, memory_order_seq_cst);
            if (g != seen) {
                seen = g;
                break;
            }
            if (atomic_load_explicit(&chd_pool.stop, memory_order_seq_cst)) return NULL;
            if (!chd_pool.spin || ++spins > CHD_SPIN_LIMIT) {
                pthread_mutex_lock(&w->mu);
                atomic_store_explicit(&w->asleep, 1, memory_order_seq_cst);
                while (atomic_load_explicit(&chd_pool.gen, memory_order_seq_cst) == seen &&
                       !atomic_load_explicit(&chd_pool.stop, memory_order_seq_cst)) {
                    pthread_cond_wait(&w->cv, &w->mu);
                }
                atomic_store_explicit(&w->asleep, 0, memory_order_seq_cst);
                pthread_mutex_unlock(&w->mu);
                spins = 0;
            } else {
                chd_cpu_pause();
            }
        }
        w->parts_done += chd_pool_work();
        atomic_fetch_sub_explicit(&chd_pool.busy, 1, memory_order_release);
    }
}

static int chd_pool_init(int threads, int spin) {
    if (threads < 1 || threads > CHD_MAX_THREADS) return -1;
    chd_pool.threads = threads;
    chd_pool.spin = spin;
    const char *parts_env = getenv("CHIDOLI_PARTS");
    chd_pool.reverse = (parts_env != NULL && strcmp(parts_env, "reverse") == 0);
    atomic_init(&chd_pool.next_part, 0);
    atomic_init(&chd_pool.busy, 0);
    atomic_init(&chd_pool.gen, 0);
    atomic_init(&chd_pool.stop, 0);
    atomic_init(&chd_pool.failed_part, INT64_MAX);
    if (threads <= 1) return 0;
    chd_pool.workers = (chd_worker_t *)calloc((size_t)threads, sizeof(*chd_pool.workers));
    if (!chd_pool.workers) return -1;
    for (int i = 1; i < threads; i++) {
        chd_worker_t *w = &chd_pool.workers[i];
        atomic_init(&w->asleep, 0);
        if (pthread_mutex_init(&w->mu, NULL) != 0 ||
            pthread_cond_init(&w->cv, NULL) != 0 ||
            pthread_create(&w->thread, NULL, chd_worker_main, w) != 0) {
            return -1;
        }
    }
    return 0;
}

static void chd_pool_destroy(void) {
    if (chd_pool.threads <= 1 || !chd_pool.workers) return;
    atomic_store_explicit(&chd_pool.stop, 1, memory_order_seq_cst);
    for (int i = 1; i < chd_pool.threads; i++) {
        pthread_mutex_lock(&chd_pool.workers[i].mu);
        pthread_cond_signal(&chd_pool.workers[i].cv);
        pthread_mutex_unlock(&chd_pool.workers[i].mu);
    }
    for (int i = 1; i < chd_pool.threads; i++) {
        pthread_join(chd_pool.workers[i].thread, NULL);
        pthread_cond_destroy(&chd_pool.workers[i].cv);
        pthread_mutex_destroy(&chd_pool.workers[i].mu);
    }
    free(chd_pool.workers);
    chd_pool.workers = NULL;
}

static void chd_pool_run(chd_job_fn fn, int64_t n, int64_t part_size, int64_t parts, int64_t frame_cost) {
    chd_check_parallel_stack();
    if (parts == 0) return;
    atomic_store_explicit(&chd_pool.failed_part, INT64_MAX, memory_order_relaxed);
    if (chd_pool.threads == 1) {
        int rev = chd_pool.reverse;
        for (int64_t idx = 0; idx < parts; idx++) {
            int64_t k = rev ? (parts - 1 - idx) : idx;
            int64_t start = k * part_size;
            int64_t len = (n - start < part_size) ? (n - start) : part_size;
            chd_run_one_part(fn, k, start, len, frame_cost);
        }
        if (atomic_load_explicit(&chd_pool.failed_part, memory_order_acquire) != INT64_MAX) {
            chd_stop();
        }
        return;
    }
    chd_pool.fn = fn;
    chd_pool.n = n;
    chd_pool.part_size = part_size;
    chd_pool.parts = parts;
    chd_pool.part_frame_cost = frame_cost;
    atomic_store_explicit(&chd_pool.next_part, 0, memory_order_relaxed);
    atomic_store_explicit(&chd_pool.busy, chd_pool.threads - 1, memory_order_relaxed);
    atomic_fetch_add_explicit(&chd_pool.gen, 1, memory_order_seq_cst);
    for (int i = 1; i < chd_pool.threads; i++) {
        chd_worker_t *w = &chd_pool.workers[i];
        if (atomic_load_explicit(&w->asleep, memory_order_seq_cst)) {
            pthread_mutex_lock(&w->mu);
            pthread_cond_signal(&w->cv);
            pthread_mutex_unlock(&w->mu);
        }
    }
    (void)chd_pool_work();
    while (atomic_load_explicit(&chd_pool.busy, memory_order_acquire) != 0) {
        chd_cpu_pause();
    }
    if (atomic_load_explicit(&chd_pool.failed_part, memory_order_acquire) != INT64_MAX) {
        chd_stop();
    }
}

static inline uint64_t chd_fnv_u32(uint64_t h, uint32_t bits) {
    return (h ^ (uint64_t)bits) * UINT64_C(1099511628211);
}

static inline uint64_t chd_fnv_f32(uint64_t h, float v) {
    uint32_t bits = 0;
    memcpy(&bits, &v, sizeof(bits));
    return chd_fnv_u32(h, bits);
}

static inline uint64_t chd_fnv_u64(uint64_t h, uint64_t bits) {
    return (h ^ bits) * UINT64_C(1099511628211);
}

static inline uint64_t chd_f64_bits(double v) {
    uint64_t bits = 0;
    memcpy(&bits, &v, sizeof(bits));
    return bits;
}

static inline int chd_parse_i64(const char *s, int64_t lo, int64_t hi, int64_t *out) {
    if (s == NULL || s[0] == '\0') return -1;
    errno = 0;
    char *end = NULL;
    long long v = strtoll(s, &end, 10);
    if (errno == ERANGE || end == s || *end != '\0') return -1;
    if (v < (long long)lo || v > (long long)hi) return -1;
    *out = (int64_t)v;
    return 0;
}

static inline int chd_parse_u64(const char *s, uint64_t *out) {
    if (s == NULL || s[0] < '0' || s[0] > '9') return -1;
    errno = 0;
    char *end = NULL;
    unsigned long long v = strtoull(s, &end, 10);
    if (errno == ERANGE || end == s || *end != '\0') return -1;
    *out = (uint64_t)v;
    return 0;
}

#endif
