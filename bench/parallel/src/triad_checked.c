#include "parallel_common.h"

/*
 * Checked C version of the parallel memory-bandwidth triad workload (point 8,
 * workload 3): a[i] = b[i] + k * c[i] on three f64 arrays larger than 4x LLC.
 */
#define COST_MAIN ((int64_t)1024)
#define COST_PART_TRIAD ((int64_t)352)
#define COST_TRIAD ((int64_t)448)

typedef struct {
    double *ptr;
    int64_t len;
} f64_slice;

static f64_slice g_a, g_b, g_c;
static double g_k;

__attribute__((noinline))
static void triad_part_fn(f64_slice a, f64_slice b, f64_slice c, double k) {
    for (int64_t i = 0; i < a.len; i++) {
        a.ptr[i] = b.ptr[chk_idx(i, b.len)] + k * c.ptr[chk_idx(i, c.len)];
    }
}

static void triad_thunk(int64_t idx, int64_t start, int64_t len) {
    (void)idx;
    f64_slice ap = {g_a.ptr + start, len};
    f64_slice bp = {g_b.ptr + start, len};
    f64_slice cp = {g_c.ptr + start, len};
    chd_enter_call(COST_TRIAD);
    triad_part_fn(ap, bp, cp, g_k);
    chd_leave_call(COST_TRIAD);
}

int main(int argc, char **argv) {
    int64_t threads_v = 1, part_v = 65536, count_v = 16777216, frames_v = 40, spin_v = 1;
    uint64_t seed = UINT64_C(1);
    if ((argc > 1 && chd_parse_i64(argv[1], 1, CHD_MAX_THREADS, &threads_v) != 0) ||
        (argc > 2 && chd_parse_i64(argv[2], 1, INT64_MAX, &part_v) != 0) ||
        (argc > 3 && chd_parse_i64(argv[3], 1, 33554432, &count_v) != 0) ||
        (argc > 4 && chd_parse_i64(argv[4], 1, INT_MAX, &frames_v) != 0) ||
        (argc > 5 && chd_parse_i64(argv[5], 0, 1, &spin_v) != 0) ||
        (argc > 6 && chd_parse_u64(argv[6], &seed) != 0)) {
        fprintf(stderr, "invalid arguments\n");
        return 2;
    }

    chd_used = COST_MAIN;
    chd_budget = CHD_MAIN_BUDGET;

    int64_t count = count_v;
    int64_t part_size = part_v;
    int64_t frames = frames_v;

    g_a.ptr = (double *)calloc((size_t)count, sizeof(double));
    g_b.ptr = (double *)calloc((size_t)count, sizeof(double));
    g_c.ptr = (double *)calloc((size_t)count, sizeof(double));
    int64_t *frame_ns = (int64_t *)calloc((size_t)frames, sizeof(int64_t));
    if (!g_a.ptr || !g_b.ptr || !g_c.ptr || !frame_ns ||
        chd_pool_init((int)threads_v, (int)spin_v) != 0) {
        fprintf(stderr, "initialization failed\n");
        return 2;
    }
    g_a.len = g_b.len = g_c.len = count;

    uint64_t r = seed;
    for (int64_t i = 0; i < count; i++) {
        r = r * UINT64_C(6364136223846793005) + UINT64_C(1442695040888963407);
        g_b.ptr[i] = (double)(r >> 40) / 16777216.0;
        r = r * UINT64_C(6364136223846793005) + UINT64_C(1);
        g_c.ptr[i] = (double)(r >> 40) / 16777216.0;
    }

    uint64_t tap_hash = UINT64_C(14695981039346656037);
    for (int64_t f = 0; f < frames; f++) {
        g_k = 0.5 + (double)f * 1e-4;
        int64_t t0 = chd_clock_ns();
        int64_t p = chd_parts_check(count, part_size);
        chd_check_piece_len(g_a.len, count);
        chd_check_piece_len(g_b.len, count);
        chd_check_piece_len(g_c.len, count);
        chd_pool_run(triad_thunk, count, part_size, p, COST_PART_TRIAD);
        int64_t t1 = chd_clock_ns();
        frame_ns[f] = chk_sub_i64(t1, t0);
        int64_t tap_idx = chk_rem_i64(f, count);
        tap_hash = chd_fnv_u64(tap_hash, chd_f64_bits(g_a.ptr[chk_idx(tap_idx, g_a.len)]));
    }

    uint64_t h = tap_hash;
    for (int64_t i = 0; i < count; i++) {
        h = chd_fnv_u64(h, chd_f64_bits(g_a.ptr[i]));
    }

    chd_pool_destroy();

    for (int64_t f = 0; f < frames; f++) {
        printf("%" PRId64 "\n", frame_ns[f]);
    }
    printf("%" PRIu64 "\n", h);

    free(frame_ns);
    free(g_c.ptr);
    free(g_b.ptr);
    free(g_a.ptr);
    return 0;
}
