#include "parallel_common.h"

/*
 * Checked C version of the parallel flock workload (point 8, workload 1).
 * Matches flock.chi: bounds checks, integer overflow checks, float-to-int
 * checks, per-thread stack budget (11.3, 39.6, 39.7), and parallel piece/element
 * length checks.
 */
enum { GRID_SIZE = 128, GRID_CELLS = 16384 };

/* Representative 11.3 / 39.7 frame costs for flock.chi functions. */
#define COST_MAIN ((int64_t)2048)
#define COST_PART_STEER ((int64_t)448)
#define COST_STEER ((int64_t)1024)
#define COST_BIRD_CELL ((int64_t)384)
#define COST_PART_MOVE ((int64_t)384)
#define COST_MOVE ((int64_t)512)
#define COST_FLOOR_F32 ((int64_t)320)

typedef struct {
    float *ptr;
    int64_t len;
} f32_slice;

typedef struct {
    int64_t *ptr;
    int64_t len;
} i64_slice;

typedef struct {
    double *ptr;
    int64_t len;
} f64_slice;

static f32_slice g_px, g_py, g_vx, g_vy, g_fx, g_fy;
static i64_slice g_grid_start, g_grid_item;
static f64_slice g_part_sum;

static int64_t bird_cell(f32_slice px, f32_slice py, int64_t i) {
    int64_t x = chk_f32_to_i64(px.ptr[chk_idx(i, px.len)] * (float)GRID_SIZE);
    int64_t y = chk_f32_to_i64(py.ptr[chk_idx(i, py.len)] * (float)GRID_SIZE);
    if (x < 0) {
        x = 0;
    } else if (x >= GRID_SIZE) {
        x = GRID_SIZE - 1;
    }
    if (y < 0) {
        y = 0;
    } else if (y >= GRID_SIZE) {
        y = GRID_SIZE - 1;
    }
    return chk_add_i64(chk_mul_i64(y, GRID_SIZE), x);
}

static float floor_f32_checked(float x) {
    float t = (float)chk_f32_to_i64(x);
    return x < t ? t - 1.0f : t;
}

__attribute__((noinline))
static void steer_part_fn(
    f32_slice fx_part,
    f32_slice fy_part,
    double *out_sum,
    f32_slice px,
    f32_slice py,
    f32_slice vx,
    f32_slice vy,
    i64_slice grid_start,
    i64_slice grid_item,
    int64_t first
) {
    double sum = 0.0;
    for (int64_t local = 0; local < fx_part.len; local++) {
        int64_t i = chk_add_i64(first, local);
        chd_enter_call(COST_BIRD_CELL);
        int64_t c = bird_cell(px, py, i);
        chd_leave_call(COST_BIRD_CELL);
        int64_t cx = chk_rem_i64(c, GRID_SIZE);
        int64_t cy = chk_div_i64(c, GRID_SIZE);
        float ax = 0.0f;
        float ay = 0.0f;
        float pxi = px.ptr[chk_idx(i, px.len)];
        float pyi = py.ptr[chk_idx(i, py.len)];
        float vxi = vx.ptr[chk_idx(i, vx.len)];
        float vyi = vy.ptr[chk_idx(i, vy.len)];
        for (int64_t y = chk_sub_i64(cy, 1); y < chk_add_i64(cy, 2); y++) {
            if (y < 0 || y >= GRID_SIZE) continue;
            for (int64_t x = chk_sub_i64(cx, 1); x < chk_add_i64(cx, 2); x++) {
                if (x < 0 || x >= GRID_SIZE) continue;
                int64_t cell_idx = chk_add_i64(chk_mul_i64(y, GRID_SIZE), x);
                int64_t j0 = grid_start.ptr[chk_idx(cell_idx, grid_start.len)];
                int64_t j1 = grid_start.ptr[chk_idx(chk_add_i64(cell_idx, 1), grid_start.len)];
                for (int64_t j = j0; j < j1; j++) {
                    int64_t o = grid_item.ptr[chk_idx(j, grid_item.len)];
                    float dx = pxi - px.ptr[chk_idx(o, px.len)];
                    float dy = pyi - py.ptr[chk_idx(o, py.len)];
                    float d = dx * dx + dy * dy;
                    if (d < 6e-5f && d > 0.0f) {
                        float w = 1e-10f / (d + 1e-5f);
                        ax += dx * w + (vx.ptr[chk_idx(o, vx.len)] - vxi) * 0.001f;
                        ay += dy * w + (vy.ptr[chk_idx(o, vy.len)] - vyi) * 0.001f;
                    }
                }
            }
        }
        fx_part.ptr[local] = ax;
        fy_part.ptr[chk_idx(local, fy_part.len)] = ay;
        sum += sqrt((double)ax * (double)ax + (double)ay * (double)ay);
    }
    *out_sum = sum;
}

__attribute__((noinline))
static void move_part_fn(
    f32_slice px_part,
    f32_slice py_part,
    f32_slice vx_part,
    f32_slice vy_part,
    f32_slice fx_part,
    f32_slice fy_part
) {
    for (int64_t i = 0; i < px_part.len; i++) {
        vx_part.ptr[chk_idx(i, vx_part.len)] += fx_part.ptr[chk_idx(i, fx_part.len)];
        vy_part.ptr[chk_idx(i, vy_part.len)] += fy_part.ptr[chk_idx(i, fy_part.len)];
        px_part.ptr[i] += vx_part.ptr[chk_idx(i, vx_part.len)];
        py_part.ptr[chk_idx(i, py_part.len)] += vy_part.ptr[chk_idx(i, vy_part.len)];
        chd_enter_call(COST_FLOOR_F32);
        float flx = floor_f32_checked(px_part.ptr[i]);
        chd_leave_call(COST_FLOOR_F32);
        px_part.ptr[i] -= flx;
        chd_enter_call(COST_FLOOR_F32);
        float fly = floor_f32_checked(py_part.ptr[chk_idx(i, py_part.len)]);
        chd_leave_call(COST_FLOOR_F32);
        py_part.ptr[chk_idx(i, py_part.len)] -= fly;
    }
}

static void steer_thunk(int64_t k, int64_t start, int64_t len) {
    f32_slice fxp = {g_fx.ptr + start, len};
    f32_slice fyp = {g_fy.ptr + start, len};
    chd_enter_call(COST_STEER);
    steer_part_fn(fxp, fyp, &g_part_sum.ptr[k], g_px, g_py, g_vx, g_vy, g_grid_start, g_grid_item, start);
    chd_leave_call(COST_STEER);
}

static void move_thunk(int64_t k, int64_t start, int64_t len) {
    (void)k;
    f32_slice pxp = {g_px.ptr + start, len};
    f32_slice pyp = {g_py.ptr + start, len};
    f32_slice vxp = {g_vx.ptr + start, len};
    f32_slice vyp = {g_vy.ptr + start, len};
    f32_slice fxp = {g_fx.ptr + start, len};
    f32_slice fyp = {g_fy.ptr + start, len};
    chd_enter_call(COST_MOVE);
    move_part_fn(pxp, pyp, vxp, vyp, fxp, fyp);
    chd_leave_call(COST_MOVE);
}

int main(int argc, char **argv) {
    int64_t threads_v = 1, part_v = 1024, birds_v = 100000, frames_v = 200, spin_v = 1;
    uint64_t seed = UINT64_C(1);
    if ((argc > 1 && chd_parse_i64(argv[1], 1, CHD_MAX_THREADS, &threads_v) != 0) ||
        (argc > 2 && chd_parse_i64(argv[2], 1, INT64_MAX, &part_v) != 0) ||
        (argc > 3 && chd_parse_i64(argv[3], 1, 1000000, &birds_v) != 0) ||
        (argc > 4 && chd_parse_i64(argv[4], 1, INT_MAX, &frames_v) != 0) ||
        (argc > 5 && chd_parse_i64(argv[5], 0, 1, &spin_v) != 0) ||
        (argc > 6 && chd_parse_u64(argv[6], &seed) != 0)) {
        fprintf(stderr, "invalid arguments\n");
        return 2;
    }

    chd_used = COST_MAIN;
    chd_budget = CHD_MAIN_BUDGET;

    int64_t num_birds = birds_v;
    int64_t part_size = part_v;
    int64_t frames = frames_v;
    int64_t parts = chd_parts_check(num_birds, part_size);

    g_px.ptr = (float *)calloc((size_t)num_birds, sizeof(float));
    g_py.ptr = (float *)calloc((size_t)num_birds, sizeof(float));
    g_vx.ptr = (float *)calloc((size_t)num_birds, sizeof(float));
    g_vy.ptr = (float *)calloc((size_t)num_birds, sizeof(float));
    g_fx.ptr = (float *)calloc((size_t)num_birds, sizeof(float));
    g_fy.ptr = (float *)calloc((size_t)num_birds, sizeof(float));
    g_grid_start.ptr = (int64_t *)calloc((size_t)(GRID_CELLS + 1), sizeof(int64_t));
    int64_t *grid_pos = (int64_t *)calloc((size_t)GRID_CELLS, sizeof(int64_t));
    g_grid_item.ptr = (int64_t *)calloc((size_t)num_birds, sizeof(int64_t));
    g_part_sum.ptr = (double *)calloc((size_t)parts, sizeof(double));
    int64_t *frame_ns = (int64_t *)calloc((size_t)frames, sizeof(int64_t));
    if (!g_px.ptr || !g_py.ptr || !g_vx.ptr || !g_vy.ptr || !g_fx.ptr || !g_fy.ptr ||
        !g_grid_start.ptr || !grid_pos || !g_grid_item.ptr || !g_part_sum.ptr || !frame_ns ||
        chd_pool_init((int)threads_v, (int)spin_v) != 0) {
        fprintf(stderr, "initialization failed\n");
        return 2;
    }
    g_px.len = g_py.len = g_vx.len = g_vy.len = g_fx.len = g_fy.len = num_birds;
    g_grid_start.len = GRID_CELLS + 1;
    g_grid_item.len = num_birds;
    g_part_sum.len = parts;

    uint64_t r = seed;
    for (int64_t i = 0; i < num_birds; i++) {
        r = r * UINT64_C(6364136223846793005) + UINT64_C(1442695040888963407);
        g_px.ptr[i] = (float)(r >> 40) / 16777216.0f;
        r = r * UINT64_C(6364136223846793005) + UINT64_C(1);
        g_py.ptr[i] = (float)(r >> 40) / 16777216.0f;
        g_vx.ptr[i] = (float)((int64_t)((r >> 20) & UINT64_C(1023)) - 512) * 1e-7f;
        g_vy.ptr[i] = (float)((int64_t)((r >> 10) & UINT64_C(1023)) - 512) * 1e-7f;
    }

    double sum = 0.0;
    for (int64_t f = 0; f < frames; f++) {
        int64_t t0 = chd_clock_ns();
        for (int64_t i = 0; i < GRID_CELLS + 1; i++) {
            g_grid_start.ptr[i] = 0;
        }
        for (int64_t i = 0; i < num_birds; i++) {
            chd_enter_call(COST_BIRD_CELL);
            int64_t cell = bird_cell(g_px, g_py, i);
            chd_leave_call(COST_BIRD_CELL);
            int64_t slot = chk_add_i64(cell, 1);
            g_grid_start.ptr[chk_idx(slot, g_grid_start.len)] =
                chk_add_i64(g_grid_start.ptr[chk_idx(slot, g_grid_start.len)], 1);
        }
        for (int64_t i = 0; i < GRID_CELLS; i++) {
            g_grid_start.ptr[chk_idx(i + 1, g_grid_start.len)] =
                chk_add_i64(g_grid_start.ptr[chk_idx(i + 1, g_grid_start.len)],
                            g_grid_start.ptr[chk_idx(i, g_grid_start.len)]);
        }
        for (int64_t i = 0; i < GRID_CELLS; i++) {
            grid_pos[i] = g_grid_start.ptr[chk_idx(i, g_grid_start.len)];
        }
        for (int64_t i = 0; i < num_birds; i++) {
            chd_enter_call(COST_BIRD_CELL);
            int64_t cell = bird_cell(g_px, g_py, i);
            chd_leave_call(COST_BIRD_CELL);
            int64_t pos = grid_pos[chk_idx(cell, GRID_CELLS)];
            g_grid_item.ptr[chk_idx(pos, g_grid_item.len)] = i;
            grid_pos[chk_idx(cell, GRID_CELLS)] = chk_add_i64(pos, 1);
        }

        int64_t p1 = chd_parts_check(num_birds, part_size);
        chd_check_piece_len(g_fx.len, num_birds);
        chd_check_piece_len(g_fy.len, num_birds);
        chd_check_elem_len(g_part_sum.len, p1);
        chd_pool_run(steer_thunk, num_birds, part_size, p1, COST_PART_STEER);

        for (int64_t k = 0; k < p1; k++) {
            sum += g_part_sum.ptr[chk_idx(k, g_part_sum.len)];
        }

        int64_t p2 = chd_parts_check(num_birds, part_size);
        chd_check_piece_len(g_px.len, num_birds);
        chd_check_piece_len(g_py.len, num_birds);
        chd_check_piece_len(g_vx.len, num_birds);
        chd_check_piece_len(g_vy.len, num_birds);
        chd_check_piece_len(g_fx.len, num_birds);
        chd_check_piece_len(g_fy.len, num_birds);
        chd_pool_run(move_thunk, num_birds, part_size, p2, COST_PART_MOVE);

        int64_t t1 = chd_clock_ns();
        frame_ns[f] = chk_sub_i64(t1, t0);
    }

    uint64_t h = UINT64_C(14695981039346656037);
    for (int64_t i = 0; i < num_birds; i++) {
        h = chd_fnv_f32(h, g_px.ptr[i]);
        h = chd_fnv_f32(h, g_py.ptr[i]);
        h = chd_fnv_f32(h, g_vx.ptr[i]);
        h = chd_fnv_f32(h, g_vy.ptr[i]);
    }
    uint64_t sum_bits = chd_f64_bits(sum);

    chd_pool_destroy();

    for (int64_t f = 0; f < frames; f++) {
        printf("%" PRId64 "\n", frame_ns[f]);
    }
    printf("%" PRIu64 "\n", h);
    printf("%" PRIu64 "\n", sum_bits);

    free(frame_ns);
    free(g_part_sum.ptr);
    free(g_grid_item.ptr);
    free(grid_pos);
    free(g_grid_start.ptr);
    free(g_fy.ptr);
    free(g_fx.ptr);
    free(g_vy.ptr);
    free(g_vx.ptr);
    free(g_py.ptr);
    free(g_px.ptr);
    return 0;
}
