#include "common.h"
#include <math.h>

#define COUNT 65539
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000
_Static_assert(COUNT >= 1, "COUNT must be at least 1");

#define POS_LO ((int32_t)-10000)
#define POS_HI ((int32_t)10000)
#define HOT_LIMIT ((int32_t)100)

#define MOVE_REPS ((int64_t)14)
#define NOISE_REPS ((int64_t)24)
#define NORM_REPS ((int64_t)6)
#define HITS_REPS ((int64_t)13)
#define FILTER_REPS ((int64_t)19)

#define CHD_BUDGET ((int64_t)67108864)
#define COST_MAIN ((int64_t)(4057 + 16 * MEASURED_FRAMES))
#define COST_MOVE_CLAMP8 ((int64_t)1486)
#define COST_MIX_NOISE4 ((int64_t)988)
#define COST_NORMALIZE8 ((int64_t)3593)
#define COST_COUNT_HITS8 ((int64_t)2131)
#define COST_FILTER_BLOCKS8 ((int64_t)1541)
#define COST_MIX_U64 ((int64_t)320)

static int64_t chd_used = 0;

typedef int32_t i32v4 __attribute__((vector_size(16)));
typedef uint32_t u32v4 __attribute__((vector_size(16)));
typedef double f64v2 __attribute__((vector_size(16)));
typedef int64_t i64v2 __attribute__((vector_size(16)));
typedef uint64_t u64v2 __attribute__((vector_size(16)));

typedef struct {
    int32_t e[8];
} chd_i32x8;

typedef struct {
    uint32_t e[4];
} chd_u32x4;

typedef struct {
    double e[8];
} chd_f64x8;

typedef struct {
    int32_t e[8];
} chd_boolx8;

typedef struct {
    int32_t *p;
    int64_t len;
} I32Slice;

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

static inline I32Slice alloc_zeroed_i32(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    if (n == 0) {
        I32Slice empty = {NULL, 0};
        return empty;
    }
    int64_t start = align_up(a->used, (int64_t)_Alignof(int32_t));
    int64_t elem_size = (int64_t)sizeof(int32_t);
    if (start > a->cap || n > (a->cap - start) / elem_size) stop_now();
    int64_t size = n * elem_size;
    a->used = start + size;
    unsigned char *p = a->base + start;
    memset(p, 0, (size_t)size);
    I32Slice s = {(int32_t *)(void *)p, n};
    return s;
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

static inline int32_t chk_add_i32(int32_t a, int32_t b) {
    int32_t r;
    if (__builtin_add_overflow(a, b, &r)) stop_now();
    return r;
}

static inline int32_t chk_sub_i32(int32_t a, int32_t b) {
    int32_t r;
    if (__builtin_sub_overflow(a, b, &r)) stop_now();
    return r;
}

static inline chd_i32x8 i32x8_filled(int32_t x) {
    chd_i32x8 r = {{x, x, x, x, x, x, x, x}};
    return r;
}

static inline chd_u32x4 u32x4_filled(uint32_t x) {
    chd_u32x4 r = {{x, x, x, x}};
    return r;
}

static inline chd_f64x8 f64x8_filled(double x) {
    chd_f64x8 r = {{x, x, x, x, x, x, x, x}};
    return r;
}

static inline chd_i32x8 load8_i32_chk(I32Slice s, int64_t i) {
    if (i < 0 || s.len < 8 || (uint64_t)i > (uint64_t)(s.len - 8)) stop_now();
    chd_i32x8 r;
    memcpy(r.e, s.p + i, 8 * sizeof(int32_t));
    return r;
}

static inline void store8_i32_chk(I32Slice s, int64_t i, chd_i32x8 v) {
    if (i < 0 || s.len < 8 || (uint64_t)i > (uint64_t)(s.len - 8)) stop_now();
    memcpy(s.p + i, v.e, 8 * sizeof(int32_t));
}

static inline chd_u32x4 load4_u32_chk(U32Slice s, int64_t i) {
    if (i < 0 || s.len < 4 || (uint64_t)i > (uint64_t)(s.len - 4)) stop_now();
    chd_u32x4 r;
    memcpy(r.e, s.p + i, 4 * sizeof(uint32_t));
    return r;
}

static inline void store4_u32_chk(U32Slice s, int64_t i, chd_u32x4 v) {
    if (i < 0 || s.len < 4 || (uint64_t)i > (uint64_t)(s.len - 4)) stop_now();
    memcpy(s.p + i, v.e, 4 * sizeof(uint32_t));
}

static inline chd_f64x8 load8_f64_chk(F64Slice s, int64_t i) {
    if (i < 0 || s.len < 8 || (uint64_t)i > (uint64_t)(s.len - 8)) stop_now();
    chd_f64x8 r;
    memcpy(r.e, s.p + i, 8 * sizeof(double));
    return r;
}

static inline void store8_f64_chk(F64Slice s, int64_t i, chd_f64x8 v) {
    if (i < 0 || s.len < 8 || (uint64_t)i > (uint64_t)(s.len - 8)) stop_now();
    memcpy(s.p + i, v.e, 8 * sizeof(double));
}

static inline chd_i32x8 i32x8_add_chk(chd_i32x8 a, chd_i32x8 b) {
    u32v4 a0, a1, b0, b1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 4, 16);
    u32v4 s0 = a0 + b0;
    u32v4 s1 = a1 + b1;
    u32v4 ov = ((s0 ^ a0) & (s0 ^ b0)) | ((s1 ^ a1) & (s1 ^ b1));
    if (((ov[0] | ov[1] | ov[2] | ov[3]) & 0x80000000u) != 0) stop_now();
    chd_i32x8 r;
    memcpy(r.e, &s0, 16);
    memcpy(r.e + 4, &s1, 16);
    return r;
}

static inline chd_i32x8 i32x8_sub_chk(chd_i32x8 a, chd_i32x8 b) {
    u32v4 a0, a1, b0, b1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 4, 16);
    u32v4 d0 = a0 - b0;
    u32v4 d1 = a1 - b1;
    u32v4 ov = ((a0 ^ b0) & (a0 ^ d0)) | ((a1 ^ b1) & (a1 ^ d1));
    if (((ov[0] | ov[1] | ov[2] | ov[3]) & 0x80000000u) != 0) stop_now();
    chd_i32x8 r;
    memcpy(r.e, &d0, 16);
    memcpy(r.e + 4, &d1, 16);
    return r;
}

static inline chd_boolx8 i32x8_lt(chd_i32x8 a, chd_i32x8 b) {
    i32v4 a0, a1, b0, b1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 4, 16);
    i32v4 r0 = a0 < b0;
    i32v4 r1 = a1 < b1;
    chd_boolx8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 4, &r1, 16);
    return r;
}

static inline chd_boolx8 i32x8_gt(chd_i32x8 a, chd_i32x8 b) {
    i32v4 a0, a1, b0, b1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 4, 16);
    i32v4 r0 = a0 > b0;
    i32v4 r1 = a1 > b1;
    chd_boolx8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 4, &r1, 16);
    return r;
}

static inline chd_boolx8 i32x8_ge(chd_i32x8 a, chd_i32x8 b) {
    i32v4 a0, a1, b0, b1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 4, 16);
    i32v4 r0 = a0 >= b0;
    i32v4 r1 = a1 >= b1;
    chd_boolx8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 4, &r1, 16);
    return r;
}

static inline chd_i32x8 i32x8_select(chd_boolx8 m, chd_i32x8 a, chd_i32x8 b) {
    u32v4 m0, m1, a0, a1, b0, b1, r0, r1;
    memcpy(&m0, m.e, 16);
    memcpy(&m1, m.e + 4, 16);
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 4, 16);
    r0 = (m0 & a0) | (~m0 & b0);
    r1 = (m1 & a1) | (~m1 & b1);
    chd_i32x8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 4, &r1, 16);
    return r;
}

static inline chd_u32x4 u32x4_wadd(chd_u32x4 a, chd_u32x4 b) {
    u32v4 av, bv, rv;
    memcpy(&av, a.e, 16);
    memcpy(&bv, b.e, 16);
    rv = av + bv;
    chd_u32x4 r;
    memcpy(r.e, &rv, 16);
    return r;
}

static inline chd_u32x4 u32x4_wsub(chd_u32x4 a, chd_u32x4 b) {
    u32v4 av, bv, rv;
    memcpy(&av, a.e, 16);
    memcpy(&bv, b.e, 16);
    rv = av - bv;
    chd_u32x4 r;
    memcpy(r.e, &rv, 16);
    return r;
}

static inline chd_u32x4 u32x4_wmul(chd_u32x4 a, chd_u32x4 b) {
    u32v4 av, bv, rv;
    memcpy(&av, a.e, 16);
    memcpy(&bv, b.e, 16);
    rv = av * bv;
    chd_u32x4 r;
    memcpy(r.e, &rv, 16);
    return r;
}

static inline chd_u32x4 u32x4_xor(chd_u32x4 a, chd_u32x4 b) {
    u32v4 av, bv, rv;
    memcpy(&av, a.e, 16);
    memcpy(&bv, b.e, 16);
    rv = av ^ bv;
    chd_u32x4 r;
    memcpy(r.e, &rv, 16);
    return r;
}

static inline chd_u32x4 u32x4_wshl(chd_u32x4 a, uint32_t n) {
    u32v4 av, rv;
    memcpy(&av, a.e, 16);
    rv = av << n;
    chd_u32x4 r;
    memcpy(r.e, &rv, 16);
    return r;
}

static inline chd_u32x4 u32x4_shr(chd_u32x4 a, uint32_t n) {
    u32v4 av, rv;
    memcpy(&av, a.e, 16);
    rv = av >> n;
    chd_u32x4 r;
    memcpy(r.e, &rv, 16);
    return r;
}

static inline chd_f64x8 f64x8_add(chd_f64x8 a, chd_f64x8 b) {
    f64v2 a0, a1, a2, a3, b0, b1, b2, b3;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 2, 16);
    memcpy(&a2, a.e + 4, 16);
    memcpy(&a3, a.e + 6, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 2, 16);
    memcpy(&b2, b.e + 4, 16);
    memcpy(&b3, b.e + 6, 16);
    f64v2 r0 = a0 + b0, r1 = a1 + b1, r2 = a2 + b2, r3 = a3 + b3;
    chd_f64x8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 2, &r1, 16);
    memcpy(r.e + 4, &r2, 16);
    memcpy(r.e + 6, &r3, 16);
    return r;
}

static inline chd_f64x8 f64x8_sub(chd_f64x8 a, chd_f64x8 b) {
    f64v2 a0, a1, a2, a3, b0, b1, b2, b3;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 2, 16);
    memcpy(&a2, a.e + 4, 16);
    memcpy(&a3, a.e + 6, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 2, 16);
    memcpy(&b2, b.e + 4, 16);
    memcpy(&b3, b.e + 6, 16);
    f64v2 r0 = a0 - b0, r1 = a1 - b1, r2 = a2 - b2, r3 = a3 - b3;
    chd_f64x8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 2, &r1, 16);
    memcpy(r.e + 4, &r2, 16);
    memcpy(r.e + 6, &r3, 16);
    return r;
}

static inline chd_f64x8 f64x8_mul(chd_f64x8 a, chd_f64x8 b) {
    f64v2 a0, a1, a2, a3, b0, b1, b2, b3;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 2, 16);
    memcpy(&a2, a.e + 4, 16);
    memcpy(&a3, a.e + 6, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 2, 16);
    memcpy(&b2, b.e + 4, 16);
    memcpy(&b3, b.e + 6, 16);
    f64v2 r0 = a0 * b0, r1 = a1 * b1, r2 = a2 * b2, r3 = a3 * b3;
    chd_f64x8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 2, &r1, 16);
    memcpy(r.e + 4, &r2, 16);
    memcpy(r.e + 6, &r3, 16);
    return r;
}

static inline chd_f64x8 f64x8_div(chd_f64x8 a, chd_f64x8 b) {
    f64v2 a0, a1, a2, a3, b0, b1, b2, b3;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 2, 16);
    memcpy(&a2, a.e + 4, 16);
    memcpy(&a3, a.e + 6, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 2, 16);
    memcpy(&b2, b.e + 4, 16);
    memcpy(&b3, b.e + 6, 16);
    f64v2 r0 = a0 / b0, r1 = a1 / b1, r2 = a2 / b2, r3 = a3 / b3;
    chd_f64x8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 2, &r1, 16);
    memcpy(r.e + 4, &r2, 16);
    memcpy(r.e + 6, &r3, 16);
    return r;
}

static inline chd_f64x8 f64x8_neg(chd_f64x8 a) {
    f64v2 a0, a1, a2, a3;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 2, 16);
    memcpy(&a2, a.e + 4, 16);
    memcpy(&a3, a.e + 6, 16);
    f64v2 r0 = -a0, r1 = -a1, r2 = -a2, r3 = -a3;
    chd_f64x8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 2, &r1, 16);
    memcpy(r.e + 4, &r2, 16);
    memcpy(r.e + 6, &r3, 16);
    return r;
}

static inline chd_f64x8 f64x8_select(chd_boolx8 m, chd_f64x8 a, chd_f64x8 b) {
    u64v2 a0, a1, a2, a3, b0, b1, b2, b3;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 2, 16);
    memcpy(&a2, a.e + 4, 16);
    memcpy(&a3, a.e + 6, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 2, 16);
    memcpy(&b2, b.e + 4, 16);
    memcpy(&b3, b.e + 6, 16);
    u64v2 m0 = {(uint64_t)(int64_t)m.e[0], (uint64_t)(int64_t)m.e[1]};
    u64v2 m1 = {(uint64_t)(int64_t)m.e[2], (uint64_t)(int64_t)m.e[3]};
    u64v2 m2 = {(uint64_t)(int64_t)m.e[4], (uint64_t)(int64_t)m.e[5]};
    u64v2 m3 = {(uint64_t)(int64_t)m.e[6], (uint64_t)(int64_t)m.e[7]};
    u64v2 r0 = (m0 & a0) | (~m0 & b0);
    u64v2 r1 = (m1 & a1) | (~m1 & b1);
    u64v2 r2 = (m2 & a2) | (~m2 & b2);
    u64v2 r3 = (m3 & a3) | (~m3 & b3);
    chd_f64x8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 2, &r1, 16);
    memcpy(r.e + 4, &r2, 16);
    memcpy(r.e + 6, &r3, 16);
    return r;
}

static inline chd_f64x8 f64x8_sqrt(chd_f64x8 a) {
    chd_f64x8 r;
    for (int k = 0; k < 8; k++) {
        r.e[k] = sqrt(a.e[k]);
    }
    return r;
}

static inline chd_boolx8 f64x8_ge(chd_f64x8 a, chd_f64x8 b) {
    f64v2 a0, a1, a2, a3, b0, b1, b2, b3;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 2, 16);
    memcpy(&a2, a.e + 4, 16);
    memcpy(&a3, a.e + 6, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 2, 16);
    memcpy(&b2, b.e + 4, 16);
    memcpy(&b3, b.e + 6, 16);
    i64v2 c0 = a0 >= b0, c1 = a1 >= b1, c2 = a2 >= b2, c3 = a3 >= b3;
    chd_boolx8 r = {{
        (int32_t)c0[0], (int32_t)c0[1], (int32_t)c1[0], (int32_t)c1[1],
        (int32_t)c2[0], (int32_t)c2[1], (int32_t)c3[0], (int32_t)c3[1],
    }};
    return r;
}

static inline chd_boolx8 f64x8_le(chd_f64x8 a, chd_f64x8 b) {
    f64v2 a0, a1, a2, a3, b0, b1, b2, b3;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 2, 16);
    memcpy(&a2, a.e + 4, 16);
    memcpy(&a3, a.e + 6, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 2, 16);
    memcpy(&b2, b.e + 4, 16);
    memcpy(&b3, b.e + 6, 16);
    i64v2 c0 = a0 <= b0, c1 = a1 <= b1, c2 = a2 <= b2, c3 = a3 <= b3;
    chd_boolx8 r = {{
        (int32_t)c0[0], (int32_t)c0[1], (int32_t)c1[0], (int32_t)c1[1],
        (int32_t)c2[0], (int32_t)c2[1], (int32_t)c3[0], (int32_t)c3[1],
    }};
    return r;
}

static inline chd_boolx8 boolx8_and(chd_boolx8 a, chd_boolx8 b) {
    u32v4 a0, a1, b0, b1, r0, r1;
    memcpy(&a0, a.e, 16);
    memcpy(&a1, a.e + 4, 16);
    memcpy(&b0, b.e, 16);
    memcpy(&b1, b.e + 4, 16);
    r0 = a0 & b0;
    r1 = a1 & b1;
    chd_boolx8 r;
    memcpy(r.e, &r0, 16);
    memcpy(r.e + 4, &r1, 16);
    return r;
}

static inline int boolx8_any(chd_boolx8 m) {
    u32v4 m0, m1;
    memcpy(&m0, m.e, 16);
    memcpy(&m1, m.e + 4, 16);
    u32v4 o = m0 | m1;
    return (o[0] | o[1] | o[2] | o[3]) != 0;
}

static inline int boolx8_all(chd_boolx8 m) {
    u32v4 m0, m1;
    memcpy(&m0, m.e, 16);
    memcpy(&m1, m.e + 4, 16);
    u32v4 a = m0 & m1;
    return (a[0] & a[1] & a[2] & a[3]) != 0;
}

static inline int64_t boolx8_count(chd_boolx8 m) {
    int32_t s = m.e[0] + m.e[1] + m.e[2] + m.e[3] + m.e[4] + m.e[5] + m.e[6] + m.e[7];
    return -(int64_t)s;
}

static void move_clamp8(I32Slice pos, I32Slice vel, int32_t drag, int32_t lo, int32_t hi) {
    chd_i32x8 drag_v = i32x8_filled(drag);
    chd_i32x8 lo_v = i32x8_filled(lo);
    chd_i32x8 hi_v = i32x8_filled(hi);
    int64_t full = pos.len / 8;
    int64_t rest = full * 8;
    for (int64_t b = 0; b < full; b++) {
        int64_t off = b * 8;
        chd_i32x8 moved = i32x8_add_chk(load8_i32_chk(pos, off), i32x8_sub_chk(load8_i32_chk(vel, off), drag_v));
        chd_i32x8 low = i32x8_select(i32x8_lt(moved, lo_v), lo_v, moved);
        chd_i32x8 clamped = i32x8_select(i32x8_gt(low, hi_v), hi_v, low);
        store8_i32_chk(pos, off, clamped);
    }
    for (int64_t i = rest; i < pos.len; i++) {
        int32_t moved = chk_add_i32(pos.p[i], chk_sub_i32(vel.p[chk_idx(i, vel.len)], drag));
        int32_t low = moved < lo ? lo : moved;
        pos.p[i] = low > hi ? hi : low;
    }
}

static void mix_noise4(U32Slice noise, U32Slice salt) {
    chd_u32x4 k1 = u32x4_filled(0x9e3779b9u);
    chd_u32x4 k2 = u32x4_filled(0x85ebca6bu);
    int64_t full = noise.len / 4;
    int64_t rest = full * 4;
    for (int64_t b = 0; b < full; b++) {
        int64_t off = b * 4;
        chd_u32x4 a = u32x4_wadd(load4_u32_chk(noise, off), load4_u32_chk(salt, off));
        chd_u32x4 t = u32x4_wsub(u32x4_xor(a, u32x4_wshl(a, 5u)), k1);
        chd_u32x4 c = u32x4_wmul(u32x4_xor(t, u32x4_shr(t, 7u)), k2);
        store4_u32_chk(noise, off, c);
    }
    for (int64_t i = rest; i < noise.len; i++) {
        uint32_t a = noise.p[i] + salt.p[chk_idx(i, salt.len)];
        uint32_t t = (a ^ (a << 5u)) - 0x9e3779b9u;
        noise.p[i] = (t ^ (t >> 7u)) * 0x85ebca6bu;
    }
}

static void normalize8(F64Slice dx, F64Slice dy, double kick_x, double kick_y) {
    chd_f64x8 kx = f64x8_filled(kick_x);
    chd_f64x8 ky = f64x8_filled(kick_y);
    chd_f64x8 eps = f64x8_filled(0.000000001);
    chd_f64x8 zero_v = {{0.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0, 0.0}};
    int64_t full = dx.len / 8;
    int64_t rest = full * 8;
    for (int64_t b = 0; b < full; b++) {
        int64_t off = b * 8;
        chd_f64x8 x = f64x8_add(load8_f64_chk(dx, off), kx);
        chd_f64x8 y = f64x8_add(load8_f64_chk(dy, off), ky);
        chd_f64x8 len = f64x8_sqrt(f64x8_add(f64x8_add(f64x8_mul(x, x), f64x8_mul(y, y)), eps));
        chd_f64x8 nx = f64x8_div(x, len);
        chd_f64x8 ny = f64x8_div(y, len);
        store8_f64_chk(dx, off, f64x8_select(f64x8_ge(y, zero_v), nx, f64x8_neg(nx)));
        store8_f64_chk(dy, off, ny);
    }
    for (int64_t i = rest; i < dx.len; i++) {
        double x = dx.p[i] + kick_x;
        double y = dy.p[chk_idx(i, dy.len)] + kick_y;
        double len = sqrt(x * x + y * y + 0.000000001);
        double nx = x / len;
        double ny = y / len;
        dx.p[i] = y >= 0.0 ? nx : -nx;
        dy.p[chk_idx(i, dy.len)] = ny;
    }
}

static int64_t count_hits8(F64Slice dx, F64Slice dy, double lo, double hi) {
    chd_f64x8 lo_v = f64x8_filled(lo);
    chd_f64x8 hi_v = f64x8_filled(hi);
    int64_t hits = 0;
    int64_t full = dx.len / 8;
    int64_t rest = full * 8;
    for (int64_t b = 0; b < full; b++) {
        int64_t off = b * 8;
        chd_f64x8 x = load8_f64_chk(dx, off);
        chd_f64x8 y = load8_f64_chk(dy, off);
        chd_f64x8 d = f64x8_sub(f64x8_mul(x, x), f64x8_mul(y, y));
        chd_boolx8 m = boolx8_and(f64x8_ge(d, lo_v), f64x8_le(d, hi_v));
        hits = chk_add_i64(hits, boolx8_count(m));
    }
    for (int64_t i = rest; i < dx.len; i++) {
        double xv = dx.p[i];
        double yv = dy.p[chk_idx(i, dy.len)];
        double d = xv * xv - yv * yv;
        if (d >= lo && d <= hi) {
            hits = chk_add_i64(hits, 1);
        }
    }
    return hits;
}

static int64_t filter_blocks8(I32Slice zone, int32_t delta, int32_t hi) {
    chd_i32x8 zero_v = {{0, 0, 0, 0, 0, 0, 0, 0}};
    chd_i32x8 hi_v = i32x8_filled(hi);
    chd_i32x8 delta_v = i32x8_filled(delta);
    int64_t skipped = 0;
    int64_t full_hot = 0;
    int64_t full = zone.len / 8;
    int64_t rest = full * 8;
    for (int64_t b = 0; b < full; b++) {
        int64_t off = b * 8;
        chd_i32x8 v = load8_i32_chk(zone, off);
        chd_boolx8 active = i32x8_gt(v, zero_v);
        if (!boolx8_any(active)) {
            skipped = chk_add_i64(skipped, 1);
        } else {
            chd_boolx8 hot = i32x8_ge(v, hi_v);
            if (boolx8_all(hot)) {
                store8_i32_chk(zone, off, i32x8_add_chk(v, delta_v));
                full_hot = chk_add_i64(full_hot, 1);
            } else {
                store8_i32_chk(zone, off, i32x8_select(active, i32x8_sub_chk(v, delta_v), v));
            }
        }
    }
    for (int64_t i = rest; i < zone.len; i++) {
        int32_t v = zone.p[i];
        if (v > 0) {
            if (v >= hi) {
                zone.p[i] = chk_add_i32(v, delta);
            } else {
                zone.p[i] = chk_sub_i32(v, delta);
            }
        }
    }
    return chk_add_i64(chk_mul_i64(skipped, 3), full_hot);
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
    int64_t cap_bytes = (int64_t)COUNT * 36 + 1024;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    uint64_t final_hash = UINT64_C(14695981039346656037);

    unsigned char *buf = (unsigned char *)calloc(1u, (size_t)cap_bytes);
    if (buf == NULL) stop_now();
    Arena mem = {buf, cap_bytes, 0};

    I32Slice pos = alloc_zeroed_i32(&mem, COUNT);
    I32Slice vel = alloc_zeroed_i32(&mem, COUNT);
    U32Slice noise = alloc_zeroed_u32(&mem, COUNT);
    U32Slice salt = alloc_zeroed_u32(&mem, COUNT);
    F64Slice dx = alloc_zeroed_f64(&mem, COUNT);
    F64Slice dy = alloc_zeroed_f64(&mem, COUNT);
    I32Slice zone = alloc_zeroed_i32(&mem, COUNT);
    uint8_t fbytes[32];

    int64_t bias = clock_ns() < 0 ? 1 : 0;
    int64_t full_blocks = (COUNT / 8) * 8;
    for (int64_t i = 0; i < COUNT; i++) {
        pos.p[chk_idx(i, pos.len)] = (int32_t)((i * 4177 + bias * 3) % 19001) - 9500;
        vel.p[chk_idx(i, vel.len)] = (int32_t)((i * 13 + 7 + bias * 5) % 81) - 40;
        noise.p[chk_idx(i, noise.len)] = (uint32_t)((i * INT64_C(2654435761) + 17 + bias * 11) % INT64_C(4294967296));
        salt.p[chk_idx(i, salt.len)] = (uint32_t)((i * INT64_C(2246822519) + 31 + bias * 13) % INT64_C(4294967296));
        dx.p[chk_idx(i, dx.len)] = (double)((i * 19 + 5 + bias * 7) % 200 - 100) * 0.01 + 0.005;
        dy.p[chk_idx(i, dy.len)] = (double)((i * 23 + 11 + bias * 9) % 200 - 100) * 0.01 - 0.005;
        if (i >= full_blocks) {
            zone.p[chk_idx(i, zone.len)] = (i % 2 == 0) ? (40 + (int32_t)((i + bias) % 30)) : 100;
        } else {
            int64_t blk = i / 8;
            int64_t kind = blk % 3;
            if (kind == 0) {
                zone.p[chk_idx(i, zone.len)] = 140 + (int32_t)((i + bias) % 40);
            } else if (kind == 1) {
                zone.p[chk_idx(i, zone.len)] = -30 + (int32_t)((i + bias) % 20);
            } else {
                zone.p[chk_idx(i, zone.len)] = (i % 2 == 0) ? (-20 + (int32_t)((i + bias) % 10)) : ((i % 8 == 1 ? 100 : 30) + (int32_t)((i + bias) % 40));
            }
        }
    }

    int64_t total_hits = 0;
    int64_t total_filter = 0;
    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t t0 = clock_ns();
        for (int64_t n = 0; n < MOVE_REPS; n++) {
            int64_t p = (frame * 29 + n * 41 + bias) % COUNT;
            int32_t cur = pos.p[chk_idx(p, pos.len)];
            int32_t sub7 = chk_sub_i32(cur, 7);
            int32_t add7 = chk_add_i32(cur, 7);
            pos.p[chk_idx(p, pos.len)] = cur > 0 ? sub7 : add7;
            int32_t drag = (int32_t)((frame + n) % 5) - 2;
            if (chd_used + COST_MOVE_CLAMP8 > CHD_BUDGET) stop_now();
            chd_used += COST_MOVE_CLAMP8;
            move_clamp8(pos, vel, drag, POS_LO, POS_HI);
            chd_used -= COST_MOVE_CLAMP8;
        }
        for (int64_t n = 0; n < NOISE_REPS; n++) {
            int64_t p = (frame * 31 + n * 43 + bias) % COUNT;
            noise.p[chk_idx(p, noise.len)] ^= 1u;
            if (chd_used + COST_MIX_NOISE4 > CHD_BUDGET) stop_now();
            chd_used += COST_MIX_NOISE4;
            mix_noise4(noise, salt);
            chd_used -= COST_MIX_NOISE4;
        }
        for (int64_t n = 0; n < NORM_REPS; n++) {
            int64_t p = (frame * 37 + n * 47 + bias) % COUNT;
            dx.p[chk_idx(p, dx.len)] += 0.25;
            double kx = ((frame + n) % 2 == 0) ? 0.03 : -0.03;
            double ky = ((frame + n) % 2 == 0) ? -0.02 : 0.02;
            if (chd_used + COST_NORMALIZE8 > CHD_BUDGET) stop_now();
            chd_used += COST_NORMALIZE8;
            normalize8(dx, dy, kx, ky);
            chd_used -= COST_NORMALIZE8;
        }
        for (int64_t n = 0; n < HITS_REPS; n++) {
            int64_t p = (frame * 41 + n * 53 + bias) % COUNT;
            int64_t pidx = chk_idx(p, dx.len);
            dx.p[pidx] = 1.0 - dx.p[pidx] * 0.5;
            if (chd_used + COST_COUNT_HITS8 > CHD_BUDGET) stop_now();
            chd_used += COST_COUNT_HITS8;
            int64_t h = count_hits8(dx, dy, -0.35, 0.45);
            chd_used -= COST_COUNT_HITS8;
            total_hits = chk_add_i64(total_hits, h);
        }
        for (int64_t n = 0; n < FILTER_REPS; n++) {
            int64_t p = (frame * 43 + n * 59 + bias) % COUNT;
            zone.p[chk_idx(p, zone.len)] ^= 1;
            int32_t delta = ((frame * FILTER_REPS + n) % 4 < 2) ? 1 : -1;
            if (chd_used + COST_FILTER_BLOCKS8 > CHD_BUDGET) stop_now();
            chd_used += COST_FILTER_BLOCKS8;
            int64_t f = filter_blocks8(zone, delta, HOT_LIMIT);
            chd_used -= COST_FILTER_BLOCKS8;
            total_filter = chk_add_i64(total_filter, f);
        }
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[chk_idx(frame - WARMUP_FRAMES, MEASURED_FRAMES)] = chk_sub_i64(t1, t0);
        }
    }

    if (total_hits < 0 || total_filter < 0) stop_now();
    final_hash = mix_u64(final_hash, (uint64_t)total_hits);
    final_hash = mix_u64(final_hash, (uint64_t)total_filter);
    for (int64_t i = 0; i < COUNT; i++) {
        final_hash = mix_u64(final_hash, (uint64_t)((int64_t)pos.p[chk_idx(i, pos.len)] + INT64_C(2147483648)));
        final_hash = mix_u64(final_hash, (uint64_t)noise.p[chk_idx(i, noise.len)]);
        final_hash = mix_u64(final_hash, (uint64_t)((int64_t)zone.p[chk_idx(i, zone.len)] + INT64_C(2147483648)));
        int64_t fbytes_len = 0;
        append_f64_le(fbytes, &fbytes_len, dx.p[chk_idx(i, dx.len)]);
        append_f64_le(fbytes, &fbytes_len, dy.p[chk_idx(i, dy.len)]);
        for (int64_t k = 0; k < fbytes_len; k++) {
            final_hash = mix_u64(final_hash, (uint64_t)fbytes[k]);
        }
    }
    free(buf);

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[frame]);
    }
    printf("%" PRIu64 "\n", final_hash);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
