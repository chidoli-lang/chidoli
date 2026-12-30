#include "common.h"

#define COUNT 1025
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

#define ROW_WIDTH ((int64_t)259)
#define SPRITE_W ((int64_t)19)
#define SPRITE_H ((int64_t)16)
#define BLANK ((uint32_t)0)
#define LOW_BITS ((uint32_t)0x7f7f7f7fu)

#define PASTE_REPS ((int64_t)2400)
#define SHADE_REPS ((int64_t)5)
#define LIGHT_REPS ((int64_t)4)
#define CHECK_REPS ((int64_t)3)
#define STATS_REPS ((int64_t)1)

#define CHD_BUDGET ((int64_t)67108864)
#define COST_MAIN ((int64_t)(2780 + 16 * MEASURED_FRAMES))
#define COST_DRAW_RING ((int64_t)579)
#define COST_PASTE8 ((int64_t)1153)
#define COST_SHADE8 ((int64_t)884)
#define COST_LIGHT8 ((int64_t)708)
#define COST_CHECKSUM8 ((int64_t)800)
#define COST_MEAN4 ((int64_t)656)
#define COST_SPREAD4 ((int64_t)976)
#define COST_MIX_U64 ((int64_t)320)

static int64_t chd_used = 0;

typedef uint32_t u32v4 __attribute__((vector_size(16)));
typedef int32_t i32v4 __attribute__((vector_size(16)));
typedef double f64v2 __attribute__((vector_size(16)));

typedef struct {
    uint32_t e[8];
} chd_u32x8;

typedef struct {
    int32_t e[8];
} chd_boolx8;

typedef struct {
    double e[4];
} chd_f64x4;

typedef struct {
    uint32_t *p;
    int64_t len;
} U32Slice;

typedef struct {
    double *p;
    int64_t len;
} F64Slice;

typedef struct {
    unsigned char *base;
    int64_t cap;
    int64_t used;
} Arena;

static inline int64_t align_up(int64_t x, int64_t a) {
    int64_t rem = x % a;
    return rem == 0 ? x : x + (a - rem);
}

static inline U32Slice alloc_zeroed_u32(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    if (n == 0) {
        U32Slice empty = {NULL, 0};
        return empty;
    }
    int64_t start = align_up(a->used, (int64_t)_Alignof(uint32_t));
    int64_t elem_size = (int64_t)sizeof(uint32_t);
    if (start > a->cap || n > (a->cap - start) / elem_size) stop_now();
    int64_t size = n * elem_size;
    a->used = start + size;
    unsigned char *p = a->base + start;
    memset(p, 0, (size_t)size);
    U32Slice s = {(uint32_t *)(void *)p, n};
    return s;
}

static inline F64Slice alloc_zeroed_f64(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    if (n == 0) {
        F64Slice empty = {NULL, 0};
        return empty;
    }
    int64_t start = align_up(a->used, (int64_t)_Alignof(double));
    int64_t elem_size = (int64_t)sizeof(double);
    if (start > a->cap || n > (a->cap - start) / elem_size) stop_now();
    int64_t size = n * elem_size;
    a->used = start + size;
    unsigned char *p = a->base + start;
    memset(p, 0, (size_t)size);
    F64Slice s = {(double *)(void *)p, n};
    return s;
}

static inline uint32_t chk_add_u32(uint32_t a, uint32_t b) {
    uint32_t r;
    if (__builtin_add_overflow(a, b, &r)) stop_now();
    return r;
}

static inline chd_u32x8 u32x8_filled(uint32_t x) {
    chd_u32x8 r = {{x, x, x, x, x, x, x, x}};
    return r;
}

static inline chd_f64x4 f64x4_filled(double x) {
    chd_f64x4 r = {{x, x, x, x}};
    return r;
}

static inline chd_u32x8 load8_u32_chk(U32Slice s, int64_t i) {
    if (i < 0 || s.len < 8 || (uint64_t)i > (uint64_t)(s.len - 8)) stop_now();
    chd_u32x8 r;
    memcpy(r.e, s.p + i, 8 * sizeof(uint32_t));
    return r;
}

static inline void store8_u32_chk(U32Slice s, int64_t i, chd_u32x8 v) {
    if (i < 0 || s.len < 8 || (uint64_t)i > (uint64_t)(s.len - 8)) stop_now();
    memcpy(s.p + i, v.e, 8 * sizeof(uint32_t));
}

static inline chd_f64x4 load4_f64_chk(F64Slice s, int64_t i) {
    if (i < 0 || s.len < 4 || (uint64_t)i > (uint64_t)(s.len - 4)) stop_now();
    chd_f64x4 r;
    memcpy(r.e, s.p + i, 4 * sizeof(double));
    return r;
}

static inline chd_boolx8 u32x8_eq(chd_u32x8 a, chd_u32x8 b) {
    u32v4 a0, a1, b0, b1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 4, 16);
    i32v4 r0 = (i32v4)(a0 == b0);
    i32v4 r1 = (i32v4)(a1 == b1);
    chd_boolx8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 4, &r1, 16);
    return r;
}

static inline chd_u32x8 u32x8_select(chd_boolx8 m, chd_u32x8 a, chd_u32x8 b) {
    u32v4 m0, m1, a0, a1, b0, b1, r0, r1;
    memcpy(&m0, m.e, 16);
    memcpy(&m1, m.e + 4, 16);
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 4, 16);
    r0 = (m0 & a0) | (~m0 & b0);
    r1 = (m1 & a1) | (~m1 & b1);
    chd_u32x8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 4, &r1, 16);
    return r;
}

static inline chd_u32x8 u32x8_shr1_and(chd_u32x8 a, chd_u32x8 mask) {
    u32v4 a0, a1, m0, m1, r0, r1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&m0, mask.e, 16);
    memcpy(&m1, mask.e + 4, 16);
    r0 = (a0 >> 1) & m0;
    r1 = (a1 >> 1) & m1;
    chd_u32x8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 4, &r1, 16);
    return r;
}

static inline chd_u32x8 u32x8_and(chd_u32x8 a, chd_u32x8 b) {
    u32v4 a0, a1, b0, b1, r0, r1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 4, 16);
    r0 = a0 & b0;
    r1 = a1 & b1;
    chd_u32x8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 4, &r1, 16);
    return r;
}

static inline chd_u32x8 u32x8_add_chk(chd_u32x8 a, chd_u32x8 b) {
    u32v4 a0, a1, b0, b1, s0, s1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 4, 16);
    s0 = a0 + b0;
    s1 = a1 + b1;
    u32v4 ov = (u32v4)(s0 < a0) | (u32v4)(s1 < a1);
    uint32_t any = ov[0] | ov[1] | ov[2] | ov[3];
    if (any != 0) stop_now();
    chd_u32x8 r;
    memcpy(r.e, &s0, 16);
    memcpy(r.e + 4, &s1, 16);
    return r;
}

static inline chd_u32x8 u32x8_xor(chd_u32x8 a, chd_u32x8 b) {
    u32v4 a0, a1, b0, b1, r0, r1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 4, 16);
    r0 = a0 ^ b0;
    r1 = a1 ^ b1;
    chd_u32x8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 4, &r1, 16);
    return r;
}

static inline chd_u32x8 u32x8_wmul(chd_u32x8 a, chd_u32x8 b) {
    u32v4 a0, a1, b0, b1, r0, r1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 4, 16);
    r0 = a0 * b0;
    r1 = a1 * b1;
    chd_u32x8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 4, &r1, 16);
    return r;
}

static inline chd_f64x4 f64x4_add(chd_f64x4 a, chd_f64x4 b) {
    f64v2 a0, a1, b0, b1, r0, r1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 2, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 2, 16);
    r0 = a0 + b0;
    r1 = a1 + b1;
    chd_f64x4 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 2, &r1, 16);
    return r;
}

static inline chd_f64x4 f64x4_sub(chd_f64x4 a, chd_f64x4 b) {
    f64v2 a0, a1, b0, b1, r0, r1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 2, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 2, 16);
    r0 = a0 - b0;
    r1 = a1 - b1;
    chd_f64x4 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 2, &r1, 16);
    return r;
}

static inline chd_f64x4 f64x4_mul(chd_f64x4 a, chd_f64x4 b) {
    f64v2 a0, a1, b0, b1, r0, r1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 2, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 2, 16);
    r0 = a0 * b0;
    r1 = a1 * b1;
    chd_f64x4 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 2, &r1, 16);
    return r;
}

static void draw_ring(U32Slice sprite, uint32_t color) {
    for (int64_t i = 0; i < sprite.len; i++) {
        int64_t x = (i % SPRITE_W) * 2 - (SPRITE_W - 1);
        int64_t y = (i / SPRITE_W) * 2 - (SPRITE_H - 1);
        int64_t far = chk_add_i64(chk_mul_i64(x, x), chk_mul_i64(y, y));
        sprite.p[i] = (far > 50 && far < 220) ? color : BLANK;
    }
}

static void paste8(U32Slice picture, U32Slice sprite, int64_t rows, int64_t x, int64_t y) {
    chd_u32x8 none = u32x8_filled(BLANK);
    int64_t full = SPRITE_W / 8;
    int64_t rest = full * 8;
    for (int64_t row = 0; row < rows; row++) {
        int64_t to = chk_add_i64(chk_mul_i64(chk_add_i64(y, row), ROW_WIDTH), x);
        int64_t from = chk_mul_i64(row, SPRITE_W);
        for (int64_t b = 0; b < full; b++) {
            int64_t off = b * 8;
            chd_u32x8 under = load8_u32_chk(picture, chk_add_i64(to, off));
            chd_u32x8 over = load8_u32_chk(sprite, chk_add_i64(from, off));
            store8_u32_chk(picture, chk_add_i64(to, off), u32x8_select(u32x8_eq(over, none), under, over));
        }
        for (int64_t i = rest; i < SPRITE_W; i++) {
            uint32_t over = sprite.p[chk_idx(chk_add_i64(from, i), sprite.len)];
            if (over != BLANK) {
                picture.p[chk_idx(chk_add_i64(to, i), picture.len)] = over;
            }
        }
    }
}

static void shade8(U32Slice picture, int64_t top, int64_t height) {
    chd_u32x8 mask = u32x8_filled(LOW_BITS);
    int64_t full = ROW_WIDTH / 8;
    int64_t rest = full * 8;
    for (int64_t row = top; row < height; row++) {
        int64_t base = chk_mul_i64(row, ROW_WIDTH);
        for (int64_t b = 0; b < full; b++) {
            int64_t off = chk_add_i64(base, b * 8);
            chd_u32x8 v = load8_u32_chk(picture, off);
            store8_u32_chk(picture, off, u32x8_shr1_and(v, mask));
        }
        for (int64_t i = rest; i < ROW_WIDTH; i++) {
            int64_t idx = chk_idx(chk_add_i64(base, i), picture.len);
            picture.p[idx] = (picture.p[idx] >> 1) & LOW_BITS;
        }
    }
}

static uint32_t light8(U32Slice picture) {
    chd_u32x8 byte = u32x8_filled(255u);
    chd_u32x8 sums = {{0, 0, 0, 0, 0, 0, 0, 0}};
    int64_t full = picture.len / 8;
    for (int64_t b = 0; b < full; b++) {
        sums = u32x8_add_chk(sums, u32x8_and(load8_u32_chk(picture, b * 8), byte));
    }
    uint32_t sum = 0;
    for (int64_t k = 0; k < 8; k++) {
        sum = chk_add_u32(sum, sums.e[k]);
    }
    for (int64_t i = full * 8; i < picture.len; i++) {
        sum = chk_add_u32(sum, picture.p[i] & 255u);
    }
    return sum;
}

static uint32_t checksum8(U32Slice picture) {
    chd_u32x8 factor = u32x8_filled(16777619u);
    chd_u32x8 mixed = u32x8_filled(2166136261u);
    int64_t full = picture.len / 8;
    for (int64_t b = 0; b < full; b++) {
        mixed = u32x8_wmul(u32x8_xor(mixed, load8_u32_chk(picture, b * 8)), factor);
    }
    uint32_t sum = 0;
    for (int64_t k = 0; k < 8; k++) {
        sum = (sum ^ mixed.e[k]) * 16777619u;
    }
    for (int64_t i = full * 8; i < picture.len; i++) {
        sum = (sum ^ picture.p[i]) * 16777619u;
    }
    return sum;
}

static double mean4(F64Slice xs) {
    chd_f64x4 sums = {{0.0, 0.0, 0.0, 0.0}};
    int64_t full = xs.len / 4;
    for (int64_t b = 0; b < full; b++) {
        sums = f64x4_add(sums, load4_f64_chk(xs, b * 4));
    }
    double sum = sums.e[0] + sums.e[1] + sums.e[2] + sums.e[3];
    for (int64_t i = full * 4; i < xs.len; i++) {
        sum += xs.p[i];
    }
    return sum / (double)xs.len;
}

static double spread4(F64Slice xs, double middle) {
    chd_f64x4 middles = f64x4_filled(middle);
    chd_f64x4 sums = {{0.0, 0.0, 0.0, 0.0}};
    int64_t full = xs.len / 4;
    for (int64_t b = 0; b < full; b++) {
        chd_f64x4 d = f64x4_sub(load4_f64_chk(xs, b * 4), middles);
        sums = f64x4_add(sums, f64x4_mul(d, d));
    }
    double sum = sums.e[0] + sums.e[1] + sums.e[2] + sums.e[3];
    for (int64_t i = full * 4; i < xs.len; i++) {
        double d = xs.p[i] - middle;
        sum += d * d;
    }
    return sum / (double)xs.len;
}

static uint64_t mix_u64(uint64_t h, uint64_t v) {
    return (h ^ v) * UINT64_C(1099511628211);
}

static inline void append_f64_le(uint8_t *dst, int64_t *len, double v) {
    uint64_t bits = 0;
    memcpy(&bits, &v, sizeof(bits));
    if ((bits & UINT64_C(0x7ff0000000000000)) == UINT64_C(0x7ff0000000000000) &&
        (bits & UINT64_C(0x000fffffffffffff)) != 0) {
        bits = UINT64_C(0x7ff8000000000000);
    }
    for (int k = 0; k < 8; k++) {
        dst[(*len)++] = (uint8_t)(bits >> (k * 8));
    }
}

static void *bench_main(void *arg) {
    (void)arg;
    chd_used = COST_MAIN;
    int64_t height = COUNT;
    int64_t pixels = height * ROW_WIDTH;
    int64_t rows = height < SPRITE_H ? height : SPRITE_H;
    int64_t x_span = ROW_WIDTH - SPRITE_W + 1;
    int64_t y_span = height - rows + 1;
    int64_t top = height / 4;
    int64_t cap_bytes = pixels * 12 + SPRITE_W * SPRITE_H * 4 + 1024;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    uint64_t final_hash = UINT64_C(14695981039346656037);

    unsigned char *buf = (unsigned char *)calloc(1u, (size_t)cap_bytes);
    if (buf == NULL) stop_now();
    Arena mem = {buf, cap_bytes, 0};

    U32Slice sprite = alloc_zeroed_u32(&mem, SPRITE_W * SPRITE_H);
    U32Slice picture = alloc_zeroed_u32(&mem, pixels);
    F64Slice xs = alloc_zeroed_f64(&mem, pixels);
    uint8_t fbytes[32];
    int64_t fbytes_len = 0;

    int64_t bias = clock_ns() < 0 ? 1 : 0;
    if (chd_used + COST_DRAW_RING > CHD_BUDGET) stop_now();
    chd_used += COST_DRAW_RING;
    draw_ring(sprite, (uint32_t)(0x60a0e0 + bias * 17));
    chd_used -= COST_DRAW_RING;

    for (int64_t i = 0; i < pixels; i++) {
        uint32_t r = (uint32_t)((i * 7 + bias * 3) % 256);
        uint32_t g = (uint32_t)((i * 13 + 31 + bias * 5) % 256);
        uint32_t b = (uint32_t)((i * 19 + 67 + bias * 7) % 256);
        picture.p[chk_idx(i, picture.len)] = (r << 16) | (g << 8) | b;
        xs.p[chk_idx(i, xs.len)] = (double)b;
    }

    uint64_t total_light = 0;
    uint64_t total_check = 0;
    double total_mean = 0.0;
    double total_spread = 0.0;

    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t t0 = clock_ns();
        for (int64_t n = 0; n < PASTE_REPS; n++) {
            int64_t x = (frame * 13 + n * 37 + bias * 5) % x_span;
            int64_t y = (frame * 7 + n * 19 + bias * 3) % y_span;
            if (chd_used + COST_PASTE8 > CHD_BUDGET) stop_now();
            chd_used += COST_PASTE8;
            paste8(picture, sprite, rows, x, y);
            chd_used -= COST_PASTE8;
        }
        for (int64_t n = 0; n < SHADE_REPS; n++) {
            if (chd_used + COST_SHADE8 > CHD_BUDGET) stop_now();
            chd_used += COST_SHADE8;
            shade8(picture, top, height);
            chd_used -= COST_SHADE8;
        }
        for (int64_t n = 0; n < LIGHT_REPS; n++) {
            int64_t p = (frame * 29 + n * 41 + bias) % pixels;
            picture.p[chk_idx(p, picture.len)] ^= 1u;
            if (chd_used + COST_LIGHT8 > CHD_BUDGET) stop_now();
            chd_used += COST_LIGHT8;
            uint32_t l = light8(picture);
            chd_used -= COST_LIGHT8;
            total_light += (uint64_t)l;
        }
        for (int64_t n = 0; n < CHECK_REPS; n++) {
            int64_t p = (frame * 31 + n * 43 + bias) % pixels;
            picture.p[chk_idx(p, picture.len)] ^= 1u;
            if (chd_used + COST_CHECKSUM8 > CHD_BUDGET) stop_now();
            chd_used += COST_CHECKSUM8;
            uint32_t c = checksum8(picture);
            chd_used -= COST_CHECKSUM8;
            if (chd_used + COST_MIX_U64 > CHD_BUDGET) stop_now();
            chd_used += COST_MIX_U64;
            total_check = mix_u64(total_check, (uint64_t)c);
            chd_used -= COST_MIX_U64;
        }
        int64_t idx = (frame * 17 + bias) % pixels;
        xs.p[chk_idx(idx, xs.len)] = (double)(picture.p[chk_idx(idx, picture.len)] & 255u);
        for (int64_t n = 0; n < STATS_REPS; n++) {
            if (chd_used + COST_MEAN4 > CHD_BUDGET) stop_now();
            chd_used += COST_MEAN4;
            double middle = mean4(xs);
            chd_used -= COST_MEAN4;
            if (chd_used + COST_SPREAD4 > CHD_BUDGET) stop_now();
            chd_used += COST_SPREAD4;
            double sp = spread4(xs, middle);
            chd_used -= COST_SPREAD4;
            total_mean += middle;
            total_spread += sp;
        }
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[chk_idx(frame - WARMUP_FRAMES, MEASURED_FRAMES)] = chk_sub_i64(t1, t0);
        }
    }

    final_hash = mix_u64(final_hash, total_light);
    final_hash = mix_u64(final_hash, total_check);
    final_hash = mix_u64(final_hash, (uint64_t)light8(picture));
    final_hash = mix_u64(final_hash, (uint64_t)checksum8(picture));
    append_f64_le(fbytes, &fbytes_len, total_mean);
    append_f64_le(fbytes, &fbytes_len, total_spread);
    for (int64_t i = 0; i < fbytes_len; i++) {
        final_hash = mix_u64(final_hash, (uint64_t)fbytes[i]);
    }
    free(buf);

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[frame]);
    }
    printf("%" PRIu64 "\n", final_hash);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
