#include "parallel_common.h"

/*
 * Checked C version of the criterion 5 empty-statement benchmark:
 * a parallel statement with one part per thread whose function only returns,
 * both back-to-back and after 2 ms without work.
 */
#define COST_MAIN ((int64_t)768)
#define COST_PART_NOOP ((int64_t)280)
#define COST_NOOP ((int64_t)256)

__attribute__((noinline))
static void noop_fn(void) {}

static void noop_thunk(int64_t idx, int64_t start, int64_t len) {
    (void)idx;
    (void)start;
    (void)len;
    chd_enter_call(COST_NOOP);
    noop_fn();
    chd_leave_call(COST_NOOP);
}

int main(int argc, char **argv) {
    int64_t threads_v = 1, parts_v = 1, empty_v = 20000, idle_v = 200, idle_wait_v = 2000000, spin_v = 1;
    if ((argc > 1 && chd_parse_i64(argv[1], 1, CHD_MAX_THREADS, &threads_v) != 0) ||
        (argc > 2 && chd_parse_i64(argv[2], 1, CHD_MAX_THREADS, &parts_v) != 0) ||
        (argc > 3 && chd_parse_i64(argv[3], 1, INT_MAX, &empty_v) != 0) ||
        (argc > 4 && chd_parse_i64(argv[4], 1, INT_MAX, &idle_v) != 0) ||
        (argc > 5 && chd_parse_i64(argv[5], 1, 1000000000, &idle_wait_v) != 0) ||
        (argc > 6 && chd_parse_i64(argv[6], 0, 1, &spin_v) != 0)) {
        fprintf(stderr, "invalid arguments\n");
        return 2;
    }

    chd_used = COST_MAIN;
    chd_budget = CHD_MAIN_BUDGET;

    int64_t *idle_ns = (int64_t *)calloc((size_t)idle_v, sizeof(int64_t));
    if (!idle_ns || chd_pool_init((int)threads_v, (int)spin_v) != 0) {
        fprintf(stderr, "initialization failed\n");
        return 2;
    }

    int64_t e0 = chd_clock_ns();
    for (int64_t i = 0; i < empty_v; i++) {
        int64_t p = chd_parts_check(parts_v, 1);
        chd_pool_run(noop_thunk, parts_v, 1, p, COST_PART_NOOP);
    }
    int64_t empty_total_ns = chk_sub_i64(chd_clock_ns(), e0);

    struct timespec pause_ts;
    pause_ts.tv_sec = (time_t)(idle_wait_v / 1000000000LL);
    pause_ts.tv_nsec = (long)(idle_wait_v % 1000000000LL);

    for (int64_t i = 0; i < idle_v; i++) {
        nanosleep(&pause_ts, NULL);
        int64_t q0 = chd_clock_ns();
        int64_t p = chd_parts_check(parts_v, 1);
        chd_pool_run(noop_thunk, parts_v, 1, p, COST_PART_NOOP);
        idle_ns[i] = chk_sub_i64(chd_clock_ns(), q0);
    }

    chd_pool_destroy();

    printf("%" PRId64 "\n", empty_total_ns);
    for (int64_t i = 0; i < idle_v; i++) {
        printf("%" PRId64 "\n", idle_ns[i]);
    }
    printf("%" PRId64 "\n", parts_v);

    free(idle_ns);
    return 0;
}
