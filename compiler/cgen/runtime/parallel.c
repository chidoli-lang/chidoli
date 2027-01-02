#include <setjmp.h>
#define CHD_PART_BUDGET CHD_PART_BYTES

typedef struct { const char *code, *text; int line, column; } chd_part_stop;
typedef struct {
    uint64_t used[1];
    chd_part_stop stop;
    jmp_buf *jump;
    // Separate used and budget so Clang on arm64 avoids a paired load
    // that cannot forward from a store to used alone.
    uint64_t budget;
} chd_run_state;

/*
 * Static objects                                 Scope and access in a part
 * chd_run (chd_used, budget, stop, jump)           Per thread; replaced for each part.
 * CHD_THREAD_OBJECTS
 * chd_main_run                                    Only the thread of main reads or writes it.
 * chd_current_run                                 Per thread; starts at chd_main_run, set once on worker entry.
 * chd_workers                                     Main sets up and joins; worker and main synchronize on state and result.
 *                                                 Handler reads only the lock-free guard bounds.
 * chd_worker_count                                Only the thread of main reads or writes it.
 * chd_part_order                                  Set before workers start; read only during dispatch.
 * chd_active_job                                  Main publishes before offering work and clears after every worker is done.
 *                                                 A worker reads only after acquiring the offer.
 * chd_fatal                                       Shared lock-free flag; claimed by fatal exit paths and the signal handler.
 * CHD_THREAD_OBJECTS_END
 * chd_guard_low/high, chd_altstack                 Per thread; setup and signal handler only.
 * chd_open, chd_top, chd_region, chd_region_low/high
 *                                                 Shared; arena setup or signal handler only.
 * chd_pools_made                                  Shared; only pool allocation uses it.
 * chd_handler, chd_caught                          Shared; no attempt or stop delivery in a part.
 * chd_time                                        Shared; no clock calls in a part.
 * chd_record, chd_changed, chd_line, chd_column,
 * chd_text, chd_len, chd_more, chd_outputs,
 * chd_number, chd_table, chd_slots, chd_count       Shared; no recorded operation in a part.
 * chd_busy, chd_started, chd_empty, chd_work,
 * chd_work_size, chd_export_jump, chd_export_status Shared; only the library boundary uses them.
 * Constant data (including paths, messages, tables and generated descriptors)
 *                                                 Shared; any reads by a part are immutable.
 */
static chd_run_state chd_run = { .budget = CHD_INITIAL_BUDGET };
#define chd_used (chd_run.used)
#define chd_budget (chd_run.budget)
#define CHD_BUDGET chd_budget

typedef struct {
    const void *captures;
    int64_t index, start, len;
} chd_part_args;
typedef struct {
    void (*run)(const chd_part_args *);
    uint64_t cost;
    int line, column;
} chd_parallel_site;
static int64_t chd_part_count(int64_t, int64_t, int, int);
static void chd_parallel(const chd_parallel_site *, const void *, int64_t, int64_t, int64_t);
/* CHD_PARALLEL_CAPTURE */
    if (chd_run.jump) {
        // The text is constant: no part reaches an arena or a recorded call (39.5).
        chd_run.stop = (chd_part_stop){chd_code, chd_message, chd_line, chd_column};
        _longjmp(*chd_run.jump, 1);
    }
/* CHD_PARALLEL_RUN */

static int64_t chd_part_count(int64_t n, int64_t size, int line, int column) {
    if (n < 0 || size <= 0) chd_stop("R0511", line, column, "invalid part range");
    return n / size + (n % size != 0);
}

static __attribute__((noinline)) chd_part_stop chd_run_part(
        const chd_parallel_site *site, const chd_part_args *args) {
    jmp_buf here;
    chd_run = (chd_run_state){.budget = CHD_PART_BUDGET, .jump = &here};
    if (_setjmp(here) == 0) {
        if (site->cost > CHD_BUDGET)
            chd_stop("R0401", site->line, site->column, "stack budget exceeded");
        chd_used[0] = site->cost;
        site->run(args);
    }
    chd_run.jump = NULL;
    return chd_run.stop;
}

/* CHD_PARALLEL_SEQUENTIAL */
static __attribute__((noinline)) void chd_parallel(const chd_parallel_site *site,
        const void *captures, int64_t n, int64_t size, int64_t count) {
    if (chd_used[0] + CHD_PART_BUDGET > CHD_BUDGET)
        chd_stop("R0401", site->line, site->column, "stack budget exceeded");
    if (count == 0) return;

    chd_run_state caller = chd_run;
    chd_part_stop first = {0};
    for (int64_t index = 0; index < count; ++index) {
        int64_t start = index * size;
        int64_t left = n - start;
        chd_part_args args = {captures, index, start, left < size ? left : size};
        chd_part_stop stop = chd_run_part(site, &args);
        if (stop.code && !first.code) first = stop;
    }
    chd_run = caller;
    if (first.code) chd_stop(first.code, first.line, first.column, first.text);
}
