#include "parallel_common.h"

/*
 * Checked C version of the parallel picture workload (point 8, workload 2).
 * Divides a width x height picture into groups of rows; each pixel runs a
 * deterministic escape-time shader with smooth shading, hashed per part and
 * across all pixels.
 */
#define COST_MAIN ((int64_t)1024)
#define COST_PART_RENDER ((int64_t)384)
#define COST_RENDER ((int64_t)768)

typedef struct {
    uint32_t *ptr;
    int64_t len;
} u32_slice;

typedef struct {
    uint64_t *ptr;
    int64_t len;
} u64_slice;

static u32_slice g_pixels;
static u64_slice g_part_hash;
static int64_t g_width, g_height;
static float g_cr, g_ci;

__attribute__((noinline))
static void render_rows_fn(
    u32_slice out,
    uint64_t *out_hash,
    int64_t width,
    int64_t height,
    int64_t first_pixel,
    float cr,
    float ci
) {
    float inv_w = 1.0f / (float)width;
    float inv_h = 1.0f / (float)height;
    int64_t rows = chk_div_i64(out.len, width);
    int64_t start_row = chk_div_i64(first_pixel, width);
    uint64_t h = UINT64_C(14695981039346656037);
    for (int64_t lr = 0; lr < rows; lr++) {
        int64_t y = chk_add_i64(start_row, lr);
        float y0 = ((float)y + 0.5f) * inv_h * 2.4f - 1.2f;
        int64_t row_off = chk_mul_i64(lr, width);
        for (int64_t x = 0; x < width; x++) {
            float x0 = ((float)x + 0.5f) * inv_w * 3.0f - 1.5f;
            float zr = x0;
            float zi = y0;
            int64_t iter = 0;
            float mag2 = 0.0f;
            for (int64_t k = 0; k < 64; k++) {
                float zr2 = zr * zr;
                float zi2 = zi * zi;
                mag2 = zr2 + zi2;
                if (mag2 > 4.0f) {
                    break;
                }
                zi = 2.0f * zr * zi + ci;
                zr = zr2 - zi2 + cr;
                iter = chk_add_i64(iter, 1);
            }
            float shade = sqrtf(mag2 + 0.0625f);
            int64_t r_ch = chk_mul_i64(iter, 4);
            if (r_ch > 255) r_ch = 255;
            int64_t g_ch = chk_f32_to_i64(shade * 64.0f);
            if (g_ch > 255) g_ch = 255;
            int64_t b_ch = chk_sub_i64(255, r_ch);
            uint32_t px = ((uint32_t)r_ch << 16) | ((uint32_t)g_ch << 8) | (uint32_t)b_ch;
            out.ptr[chk_idx(chk_add_i64(row_off, x), out.len)] = px;
            h = chd_fnv_u32(h, px);
        }
    }
    *out_hash = h;
}

static void render_thunk(int64_t k, int64_t start, int64_t len) {
    u32_slice out = {g_pixels.ptr + start, len};
    chd_enter_call(COST_RENDER);
    render_rows_fn(out, &g_part_hash.ptr[k], g_width, g_height, start, g_cr, g_ci);
    chd_leave_call(COST_RENDER);
}

int main(int argc, char **argv) {
    int64_t threads_v = 1, part_rows_v = 16, width_v = 1024, height_v = 1024, frames_v = 50, spin_v = 1;
    uint64_t seed = UINT64_C(1);
    if ((argc > 1 && chd_parse_i64(argv[1], 1, CHD_MAX_THREADS, &threads_v) != 0) ||
        (argc > 2 && chd_parse_i64(argv[2], 1, INT64_MAX, &part_rows_v) != 0) ||
        (argc > 3 && chd_parse_i64(argv[3], 1, 16384, &width_v) != 0) ||
        (argc > 4 && chd_parse_i64(argv[4], 1, 16384, &height_v) != 0) ||
        (argc > 5 && chd_parse_i64(argv[5], 1, INT_MAX, &frames_v) != 0) ||
        (argc > 6 && chd_parse_i64(argv[6], 0, 1, &spin_v) != 0) ||
        (argc > 7 && chd_parse_u64(argv[7], &seed) != 0)) {
        fprintf(stderr, "invalid arguments\n");
        return 2;
    }

    chd_used = COST_MAIN;
    chd_budget = CHD_MAIN_BUDGET;

    g_width = width_v;
    g_height = height_v;
    int64_t total_pixels = chk_mul_i64(g_width, g_height);
    int64_t part_pixels = chk_mul_i64(part_rows_v, g_width);
    int64_t frames = frames_v;
    int64_t parts = chd_parts_check(total_pixels, part_pixels);

    g_pixels.ptr = (uint32_t *)calloc((size_t)total_pixels, sizeof(uint32_t));
    g_part_hash.ptr = (uint64_t *)calloc((size_t)parts, sizeof(uint64_t));
    int64_t *frame_ns = (int64_t *)calloc((size_t)frames, sizeof(int64_t));
    if (!g_pixels.ptr || !g_part_hash.ptr || !frame_ns ||
        chd_pool_init((int)threads_v, (int)spin_v) != 0) {
        fprintf(stderr, "initialization failed\n");
        return 2;
    }
    g_pixels.len = total_pixels;
    g_part_hash.len = parts;

    uint64_t r = seed * UINT64_C(6364136223846793005) + UINT64_C(1442695040888963407);
    float base_cr = -0.75f + (float)(r >> 40) / 16777216.0f * 0.08f;
    r = r * UINT64_C(6364136223846793005) + UINT64_C(1);
    float base_ci = 0.12f + (float)(r >> 40) / 16777216.0f * 0.08f;

    g_cr = base_cr;
    g_ci = base_ci;
    uint64_t total_hash = UINT64_C(14695981039346656037);
    for (int64_t f = 0; f < frames; f++) {
        int64_t t0 = chd_clock_ns();
        int64_t p = chd_parts_check(total_pixels, part_pixels);
        chd_check_piece_len(g_pixels.len, total_pixels);
        chd_check_elem_len(g_part_hash.len, p);
        chd_pool_run(render_thunk, total_pixels, part_pixels, p, COST_PART_RENDER);
        total_hash = chd_fnv_u64(total_hash, (uint64_t)f);
        for (int64_t k = 0; k < p; k++) {
            total_hash = chd_fnv_u64(total_hash, g_part_hash.ptr[chk_idx(k, g_part_hash.len)]);
        }
        int64_t t1 = chd_clock_ns();
        frame_ns[f] = chk_sub_i64(t1, t0);
    }

    uint64_t pixel_hash = total_hash;
    for (int64_t i = 0; i < total_pixels; i++) {
        pixel_hash = chd_fnv_u32(pixel_hash, g_pixels.ptr[i]);
    }

    chd_pool_destroy();

    for (int64_t f = 0; f < frames; f++) {
        printf("%" PRId64 "\n", frame_ns[f]);
    }
    printf("%" PRIu64 "\n", pixel_hash);

    free(frame_ns);
    free(g_part_hash.ptr);
    free(g_pixels.ptr);
    return 0;
}
