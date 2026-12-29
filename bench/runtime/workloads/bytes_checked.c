#include "common.h"
#include <math.h>
#include <stdbool.h>

#define COUNT 100000
#define ROUND_TRIPS 5
#define BATCH ((COUNT + 2 * ROUND_TRIPS - 1) / (2 * ROUND_TRIPS))
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

#define CHD_BUDGET ((int64_t)67108864)
/* Rule 11.3: main = 3226 + 16*MEASURED_FRAMES */
#define COST_MAIN ((int64_t)(3226 + 16 * MEASURED_FRAMES))
/* Rule 11.3: encode_pass = 368 */
#define COST_ENCODE_PASS ((int64_t)368)
/* Rule 11.3: decode_pass = 805 */
#define COST_DECODE_PASS ((int64_t)805)

#define CHD_ARENA_BUDGET ((int64_t)1073741824)
#define RECORD_BYTES ((int64_t)36)

static int64_t chd_used = 0;
static int64_t chd_open = 0;

typedef struct {
    float x;
    float y;
    float z;
} Vec3;

typedef struct {
    int64_t id;
    uint16_t kind;
    uint8_t flags;
    bool active;
    Vec3 pos;
    float speed;
    uint8_t tag[8];
} Record;

typedef struct {
    uint32_t tag;
    Record val;
} OptRecord;

typedef struct {
    Record *p;
    int64_t len;
    int64_t cap;
} ListRecord;

typedef struct {
    uint8_t *p;
    int64_t len;
    int64_t cap;
} ListU8;

typedef struct {
    const uint8_t *p;
    int64_t len;
} SliceU8;

typedef struct {
    uint8_t *base;
    int64_t cap;
    int64_t used;
} Arena;

static inline int64_t align_up(int64_t x, int64_t a) {
    int64_t rem = x % a;
    return rem == 0 ? x : x + (a - rem);
}

static inline int64_t chk_f32_to_i64(float x) {
    float t = truncf(x);
    if (isnan(t) || t < -9223372036854775808.0f || t >= 9223372036854775808.0f) stop_now();
    return (int64_t)t;
}

static inline int64_t wrap_add_i64(int64_t a, int64_t b) {
    return (int64_t)((uint64_t)a + (uint64_t)b);
}

static inline int64_t wrap_mul_i64(int64_t a, int64_t b) {
    return (int64_t)((uint64_t)a * (uint64_t)b);
}

static ListRecord alloc_list_record(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    int64_t start = align_up(a->used, (int64_t)_Alignof(Record));
    if (start > a->cap || n > (a->cap - start) / (int64_t)sizeof(Record)) stop_now();
    a->used = start + n * (int64_t)sizeof(Record);
    ListRecord l = {(Record *)(a->base + start), 0, n};
    return l;
}

static ListU8 alloc_list_u8(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    int64_t start = a->used;
    if (start > a->cap || n > a->cap - start) stop_now();
    a->used = start + n;
    ListU8 l = {a->base + start, 0, n};
    return l;
}

static inline void list_record_append(ListRecord *l, Record v) {
    if (l->len == l->cap) stop_now();
    l->p[l->len] = v;
    l->len += 1;
}

static inline void put_u16_le(uint8_t *dst, uint16_t v) {
    dst[0] = (uint8_t)(v & 0xFFu);
    dst[1] = (uint8_t)((v >> 8) & 0xFFu);
}

static inline void put_u32_le(uint8_t *dst, uint32_t v) {
    dst[0] = (uint8_t)(v & 0xFFu);
    dst[1] = (uint8_t)((v >> 8) & 0xFFu);
    dst[2] = (uint8_t)((v >> 16) & 0xFFu);
    dst[3] = (uint8_t)((v >> 24) & 0xFFu);
}

static inline void put_u64_le(uint8_t *dst, uint64_t v) {
    dst[0] = (uint8_t)(v & 0xFFu);
    dst[1] = (uint8_t)((v >> 8) & 0xFFu);
    dst[2] = (uint8_t)((v >> 16) & 0xFFu);
    dst[3] = (uint8_t)((v >> 24) & 0xFFu);
    dst[4] = (uint8_t)((v >> 32) & 0xFFu);
    dst[5] = (uint8_t)((v >> 40) & 0xFFu);
    dst[6] = (uint8_t)((v >> 48) & 0xFFu);
    dst[7] = (uint8_t)((v >> 56) & 0xFFu);
}

static inline void put_f32_le(uint8_t *dst, float f) {
    uint32_t bits;
    memcpy(&bits, &f, 4);
    if ((bits & 0x7FFFFFFFu) > 0x7F800000u) {
        bits = 0x7FC00000u;
    }
    put_u32_le(dst, bits);
}

static inline uint16_t get_u16_le(const uint8_t *src) {
    return (uint16_t)((uint16_t)src[0] | ((uint16_t)src[1] << 8));
}

static inline uint32_t get_u32_le(const uint8_t *src) {
    return (uint32_t)src[0] |
           ((uint32_t)src[1] << 8) |
           ((uint32_t)src[2] << 16) |
           ((uint32_t)src[3] << 24);
}

static inline uint64_t get_u64_le(const uint8_t *src) {
    return (uint64_t)src[0] |
           ((uint64_t)src[1] << 8) |
           ((uint64_t)src[2] << 16) |
           ((uint64_t)src[3] << 24) |
           ((uint64_t)src[4] << 32) |
           ((uint64_t)src[5] << 40) |
           ((uint64_t)src[6] << 48) |
           ((uint64_t)src[7] << 56);
}

static inline bool get_f32_le(const uint8_t *src, float *out) {
    uint32_t bits = get_u32_le(src);
    if ((bits & 0x7FFFFFFFu) > 0x7F800000u && bits != 0x7FC00000u) {
        return false;
    }
    memcpy(out, &bits, 4);
    return true;
}

static inline void append_record_bytes(ListU8 *out, const Record *r) {
    if (out->cap - out->len < RECORD_BYTES) stop_now();
    uint8_t *dst = out->p + out->len;
    put_u64_le(dst + 0, (uint64_t)r->id);
    put_u16_le(dst + 8, r->kind);
    dst[10] = r->flags;
    dst[11] = r->active ? 1u : 0u;
    put_f32_le(dst + 12, r->pos.x);
    put_f32_le(dst + 16, r->pos.y);
    put_f32_le(dst + 20, r->pos.z);
    put_f32_le(dst + 24, r->speed);
    memcpy(dst + 28, r->tag, 8);
    out->len += RECORD_BYTES;
}

static inline OptRecord read_record_bytes(SliceU8 data, int64_t *at) {
    OptRecord out;
    out.tag = 0;
    int64_t p = *at;
    if (p < 0 || p > data.len || data.len - p < RECORD_BYTES) {
        return out;
    }
    const uint8_t *src = data.p + p;
    uint8_t b = src[11];
    if (b > 1u) {
        return out;
    }
    Record r;
    r.id = (int64_t)get_u64_le(src + 0);
    r.kind = get_u16_le(src + 8);
    r.flags = src[10];
    r.active = b != 0u;
    if (!get_f32_le(src + 12, &r.pos.x) ||
        !get_f32_le(src + 16, &r.pos.y) ||
        !get_f32_le(src + 20, &r.pos.z) ||
        !get_f32_le(src + 24, &r.speed)) {
        return out;
    }
    memcpy(r.tag, src + 28, 8);
    *at = p + RECORD_BYTES;
    out.tag = 1;
    out.val = r;
    return out;
}

static void encode_pass(const ListRecord *src, ListU8 *out) {
    out->len = 0;
    for (int64_t i = 0; i < src->len; i++) {
        append_record_bytes(out, &src->p[i]);
    }
}

static int64_t decode_pass(SliceU8 data, ListRecord *dst, int64_t n, uint8_t step) {
    dst->len = 0;
    int64_t at = 0;
    int64_t ok = 0;
    for (int64_t i = 0; i < n; i++) {
        OptRecord item = read_record_bytes(data, &at);
        if (item.tag == 1) {
            Record next = item.val;
            next.id = wrap_add_i64(next.id, (int64_t)step);
            next.tag[0] = (uint8_t)(next.tag[0] + step);
            list_record_append(dst, next);
            ok = chk_add_i64(ok, 1);
        } else {
            break;
        }
    }
    return wrap_add_i64(ok, at);
}

static void *bench_main(void *arg) {
    (void)arg;
    chd_used = COST_MAIN;
    int64_t cap_bytes = BATCH * 128 + 4096;
    if (cap_bytes < 0 || cap_bytes > CHD_ARENA_BUDGET - chd_open) stop_now();
    uint8_t *buf_mem = (uint8_t *)malloc((size_t)cap_bytes);
    if (buf_mem == NULL) _Exit(104);
    chd_open += cap_bytes;
    Arena mem = {buf_mem, cap_bytes, 0};

    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    int64_t total = 0;

    ListRecord a = alloc_list_record(&mem, BATCH);
    ListRecord b = alloc_list_record(&mem, BATCH);
    ListU8 buf = alloc_list_u8(&mem, BATCH * RECORD_BYTES);
    int64_t bias = clock_ns() < 0 ? 1 : 0;
    for (int64_t i = 0; i < BATCH; i++) {
        Record rec;
        rec.id = i * 17 + 1 + bias;
        rec.kind = (uint16_t)((i * 31 + bias) & 65535);
        rec.flags = (uint8_t)((i * 5 + bias) & 255);
        rec.active = (i & 1) == 0;
        rec.pos.x = (float)((i * 3) % 256 + bias) * 0.25f;
        rec.pos.y = (float)((i * 5) % 256 + bias) * 0.5f;
        rec.pos.z = (float)((i * 7) % 256 + bias) * 0.125f;
        rec.speed = (float)((i * 11) % 128 + 1 + bias) * 0.25f;
        for (int64_t j = 0; j < 8; j++) {
            rec.tag[j] = (uint8_t)((i * 13 + j * 7 + bias) & 255);
        }
        list_record_append(&a, rec);
    }

    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        uint8_t step = (uint8_t)((frame % 7) + 1);
        int64_t t0 = clock_ns();
        int64_t d = 0;
        for (int64_t trip = 0; trip < ROUND_TRIPS; trip++) {
            if (chd_used + COST_ENCODE_PASS > CHD_BUDGET) stop_now();
            chd_used += COST_ENCODE_PASS;
            encode_pass(&a, &buf);
            chd_used -= COST_ENCODE_PASS;
            SliceU8 view = {buf.p, buf.len};
            if (chd_used + COST_DECODE_PASS > CHD_BUDGET) stop_now();
            chd_used += COST_DECODE_PASS;
            d = wrap_add_i64(d, decode_pass(view, &b, BATCH, step));
            chd_used -= COST_DECODE_PASS;
            if (chd_used + COST_ENCODE_PASS > CHD_BUDGET) stop_now();
            chd_used += COST_ENCODE_PASS;
            encode_pass(&b, &buf);
            chd_used -= COST_ENCODE_PASS;
            view = (SliceU8){buf.p, buf.len};
            if (chd_used + COST_DECODE_PASS > CHD_BUDGET) stop_now();
            chd_used += COST_DECODE_PASS;
            d = wrap_add_i64(d, decode_pass(view, &a, BATCH, step));
            chd_used -= COST_DECODE_PASS;
        }
        int64_t t1 = clock_ns();
        total = wrap_add_i64(wrap_mul_i64(total, 131), d);
        if (frame >= WARMUP_FRAMES) {
            times[chk_idx(frame - WARMUP_FRAMES, MEASURED_FRAMES)] = chk_sub_i64(t1, t0);
        }
    }

    for (int64_t i = 0; i < a.len; i++) {
        Record r = a.p[i];
        int64_t v = r.id;
        v = wrap_add_i64(wrap_mul_i64(v, 31), (int64_t)r.kind);
        v = wrap_add_i64(wrap_mul_i64(v, 31), (int64_t)r.flags);
        v = wrap_add_i64(wrap_mul_i64(v, 31), r.active ? 1 : 0);
        v = wrap_add_i64(wrap_mul_i64(v, 31), chk_f32_to_i64(r.pos.x * 67108864.0f));
        v = wrap_add_i64(wrap_mul_i64(v, 31), chk_f32_to_i64(r.pos.y * 67108864.0f));
        v = wrap_add_i64(wrap_mul_i64(v, 31), chk_f32_to_i64(r.pos.z * 67108864.0f));
        v = wrap_add_i64(wrap_mul_i64(v, 31), chk_f32_to_i64(r.speed * 67108864.0f));
        for (int64_t j = 0; j < 8; j++) {
            v = wrap_add_i64(wrap_mul_i64(v, 31), (int64_t)r.tag[j]);
        }
        total = wrap_add_i64(wrap_mul_i64(total, 131), v);
    }
    for (int64_t i = 0; i < b.len; i++) {
        Record r = b.p[i];
        int64_t v = r.id;
        v = wrap_add_i64(wrap_mul_i64(v, 31), (int64_t)r.kind);
        v = wrap_add_i64(wrap_mul_i64(v, 31), (int64_t)r.flags);
        v = wrap_add_i64(wrap_mul_i64(v, 31), r.active ? 1 : 0);
        v = wrap_add_i64(wrap_mul_i64(v, 31), chk_f32_to_i64(r.pos.x * 67108864.0f));
        v = wrap_add_i64(wrap_mul_i64(v, 31), chk_f32_to_i64(r.pos.y * 67108864.0f));
        v = wrap_add_i64(wrap_mul_i64(v, 31), chk_f32_to_i64(r.pos.z * 67108864.0f));
        v = wrap_add_i64(wrap_mul_i64(v, 31), chk_f32_to_i64(r.speed * 67108864.0f));
        for (int64_t j = 0; j < 8; j++) {
            v = wrap_add_i64(wrap_mul_i64(v, 31), (int64_t)r.tag[j]);
        }
        total = wrap_add_i64(wrap_mul_i64(total, 131), v);
    }
    for (int64_t i = 0; i < buf.len; i++) {
        total = wrap_add_i64(wrap_mul_i64(total, 131), (int64_t)buf.p[i]);
    }

    chd_open -= cap_bytes;
    free(buf_mem);

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[frame]);
    }
    printf("%" PRId64 "\n", total);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
