#define _XOPEN_SOURCE 700
#include "calls_rare.h"
#include <inttypes.h>
#include <setjmp.h>
#include <stdatomic.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <unistd.h>

#define CHD_MAX_BLOCK ((int64_t)1073741824)
#define CHD_STACK_RESERVE ((int64_t)65536)
/* Rule 11.3: wide_mix has the largest cost among exports (553). */
#define CHD_MAX_EXPORT_COST ((int64_t)553)
#define SLOT_NONE ((uint32_t)0xFFFFFFFFu)

typedef struct {
    int64_t id;
    int64_t value;
} Entry;

typedef struct {
    uint32_t gen;
    uint32_t row;
    uint32_t owner;
} chd_slot;

typedef struct {
    Entry *rows;
    chd_slot *slots;
    uint32_t len;
    uint32_t cap;
    uint32_t id;
    uint32_t free;
    uint32_t fresh;
    uint32_t low;
} EntryPool;

typedef struct {
    uint32_t id;
    uint32_t slot;
    uint32_t gen;
} chd_handle;

typedef struct {
    uint32_t tag;
    chd_handle val;
} OptHandle;

typedef struct {
    EntryPool entries;
    OptHandle first;
    int64_t total;
    int64_t tick;
} WorldData;

typedef struct chd_world_head {
    uint64_t open;
    const void *type_id;
    const void *self;
    int64_t block_len;
} chd_world_head;

_Static_assert(sizeof(chd_world_head) == 32, "world head size");
_Static_assert(sizeof(WorldData) == 72, "WorldData size");

#define WORLD_MIN_BLOCK ((int64_t)(sizeof(chd_world_head) + sizeof(WorldData)))

static atomic_flag chd_busy = ATOMIC_FLAG_INIT;
static int chd_started = 0;
static _Alignas(16) uint8_t chd_empty_work[16];
static uintptr_t chd_work_base = 0;
static int64_t chd_work_len = 0;
static uint32_t chd_pool_count = 0;
static const char chd_world_type_tag = 0;

static _Alignas(128) jmp_buf chd_call_env;
static int32_t chd_stop_code = 0;

static _Noreturn void chd_stop(int32_t code, const char *line, size_t len) {
    if (line != NULL && len > 0) {
        ssize_t ignored = write(STDERR_FILENO, line, len);
        (void)ignored;
    }
    chd_stop_code = code;
    _longjmp(chd_call_env, 1);
}

#define CHD_STOP(code, msg) chd_stop((code), (msg), sizeof(msg) - 1u)

static _Noreturn void stop_r0503(int64_t need, int64_t rem) {
    char buf[128];
    int n = snprintf(
        buf,
        sizeof(buf),
        "stop[R0503] calls_rare.chi:17:18: allocation needs %" PRId64 " bytes, %" PRId64 " bytes remain\n",
        need,
        rem
    );
    chd_stop(503, buf, (n > 0 && (size_t)n < sizeof(buf)) ? (size_t)n : 0u);
}

static inline int64_t chk_idx(int64_t i, int64_t n, const char *msg, size_t len) {
    if (i < 0 || (uint64_t)i >= (uint64_t)n) chd_stop(201, msg, len);
    return i;
}

static inline int range_overlaps(uintptr_t a, uint64_t alen, uintptr_t b, uint64_t blen) {
    if (alen == 0 || blen == 0) return 0;
    return a < b + (uintptr_t)blen && b < a + (uintptr_t)alen;
}

static inline int32_t check_ptr_item(const void *p, uint64_t size, uintptr_t align) {
    uintptr_t a = (uintptr_t)p;
    if (a > UINTPTR_MAX - (uintptr_t)size) return -4;
    if (p == NULL || (a & (align - 1u)) != 0) return -3;
    return 0;
}

static inline int32_t check_slice_i64(const int64_t *p, int64_t len) {
    if (len < 0 || (uint64_t)len > (uint64_t)CHD_MAX_BLOCK / sizeof(int64_t)) return -4;
    uint64_t bytes = (uint64_t)len * sizeof(int64_t);
    uintptr_t a = (uintptr_t)p;
    if (a > UINTPTR_MAX - (uintptr_t)bytes) return -4;
    if ((p == NULL && len != 0) || (a & 7u) != 0) return -3;
    return 0;
}

static inline int is_valid_utf8(const uint8_t *p, int64_t n) {
    int64_t i = 0;
    while (i < n) {
        if (i <= n - 8) {
            uint64_t word;
            memcpy(&word, p + i, sizeof(word));
            uint64_t high = word & UINT64_C(0x8080808080808080);
            if (high == 0) {
                i += 8;
                continue;
            }
#if defined(__BYTE_ORDER__) && defined(__ORDER_BIG_ENDIAN__) && __BYTE_ORDER__ == __ORDER_BIG_ENDIAN__
            i += __builtin_clzll(high) / 8;
#else
            i += __builtin_ctzll(high) / 8;
#endif
        } else if (p[i] <= 0x7Fu) {
            i += 1;
            continue;
        }
        uint8_t b0 = p[i];
        if (b0 >= 0xC2u && b0 <= 0xDFu) {
            if (i + 1 >= n) return 0;
            uint8_t b1 = p[i + 1];
            if ((b1 & 0xC0u) != 0x80u) return 0;
            i += 2;
        } else if (b0 == 0xE0u) {
            if (i + 2 >= n) return 0;
            uint8_t b1 = p[i + 1];
            uint8_t b2 = p[i + 2];
            if (b1 < 0xA0u || b1 > 0xBFu || (b2 & 0xC0u) != 0x80u) return 0;
            i += 3;
        } else if ((b0 >= 0xE1u && b0 <= 0xECu) || (b0 >= 0xEEu && b0 <= 0xEFu)) {
            if (i + 2 >= n) return 0;
            uint8_t b1 = p[i + 1];
            uint8_t b2 = p[i + 2];
            if ((b1 & 0xC0u) != 0x80u || (b2 & 0xC0u) != 0x80u) return 0;
            i += 3;
        } else if (b0 == 0xEDu) {
            if (i + 2 >= n) return 0;
            uint8_t b1 = p[i + 1];
            uint8_t b2 = p[i + 2];
            if (b1 < 0x80u || b1 > 0x9Fu || (b2 & 0xC0u) != 0x80u) return 0;
            i += 3;
        } else if (b0 == 0xF0u) {
            if (i + 3 >= n) return 0;
            uint8_t b1 = p[i + 1];
            uint8_t b2 = p[i + 2];
            uint8_t b3 = p[i + 3];
            if (b1 < 0x90u || b1 > 0xBFu || (b2 & 0xC0u) != 0x80u || (b3 & 0xC0u) != 0x80u) return 0;
            i += 4;
        } else if (b0 >= 0xF1u && b0 <= 0xF3u) {
            if (i + 3 >= n) return 0;
            uint8_t b1 = p[i + 1];
            uint8_t b2 = p[i + 2];
            uint8_t b3 = p[i + 3];
            if ((b1 & 0xC0u) != 0x80u || (b2 & 0xC0u) != 0x80u || (b3 & 0xC0u) != 0x80u) return 0;
            i += 4;
        } else if (b0 == 0xF4u) {
            if (i + 3 >= n) return 0;
            uint8_t b1 = p[i + 1];
            uint8_t b2 = p[i + 2];
            uint8_t b3 = p[i + 3];
            if (b1 < 0x80u || b1 > 0x8Fu || (b2 & 0xC0u) != 0x80u || (b3 & 0xC0u) != 0x80u) return 0;
            i += 4;
        } else {
            return 0;
        }
    }
    return 1;
}

static inline int32_t check_str(const uint8_t *p, int64_t len) {
    if (len < 0 || len > CHD_MAX_BLOCK) return -4;
    uintptr_t a = (uintptr_t)p;
    if (a > UINTPTR_MAX - (uintptr_t)len) return -4;
    if (p == NULL && len != 0) return -3;
    if (len > 0 && !is_valid_utf8(p, len)) return -5;
    return 0;
}

static inline int32_t check_world(const struct World *w, int64_t *out_len) {
    uintptr_t a = (uintptr_t)w;
    if (a > UINTPTR_MAX - (uintptr_t)WORLD_MIN_BLOCK) return -4;
    if (w == NULL || (a & 15u) != 0) return -3;
    const chd_world_head *h = (const chd_world_head *)w;
    if (h->open != 1 || h->type_id != &chd_world_type_tag || h->self != w ||
        h->block_len < WORLD_MIN_BLOCK || h->block_len > CHD_MAX_BLOCK ||
        a > UINTPTR_MAX - (uintptr_t)h->block_len) {
        return -7;
    }
    *out_len = h->block_len;
    return 0;
}

static inline WorldData *world_data(struct World *w) {
    return (WorldData *)((uint8_t *)w + sizeof(chd_world_head));
}

static inline const WorldData *world_data_const(const struct World *w) {
    return (const WorldData *)((const uint8_t *)w + sizeof(chd_world_head));
}

__attribute__((noinline))
static void body_open(void *storage, int64_t storage_len_, int64_t cap, int64_t seed) {
    if (cap < 0) {
        CHD_STOP(501, "stop[R0501] calls_rare.chi:17:18: negative allocation count\n");
    }
    int64_t rem = storage_len_ - WORLD_MIN_BLOCK;
    if (cap > (INT64_MAX - 7) / (int64_t)sizeof(chd_slot)) {
        CHD_STOP(503, "stop[R0503] calls_rare.chi:17:18: allocation request does not fit in i64\n");
    }
    int64_t r = (cap * (int64_t)sizeof(chd_slot) + 7) & ~((int64_t)7);
    if (cap > INT64_MAX / (int64_t)sizeof(Entry)) {
        CHD_STOP(503, "stop[R0503] calls_rare.chi:17:18: allocation request does not fit in i64\n");
    }
    int64_t rows = cap * (int64_t)sizeof(Entry);
    if (rows > INT64_MAX - r) {
        CHD_STOP(503, "stop[R0503] calls_rare.chi:17:18: allocation request does not fit in i64\n");
    }
    int64_t need = r + rows;
    if (need > rem) {
        stop_r0503(need, rem);
    }
    if (chd_pool_count == UINT32_MAX) {
        CHD_STOP(507, "stop[R0507] calls_rare.chi:17:18: no pool id left\n");
    }
    chd_pool_count++;
    uint8_t *base = (uint8_t *)storage + WORLD_MIN_BLOCK;
    WorldData *wd = world_data((struct World *)storage);
    wd->entries.rows = (Entry *)(base + r);
    wd->entries.slots = (chd_slot *)base;
    wd->entries.len = 0;
    wd->entries.cap = (uint32_t)cap;
    wd->entries.id = chd_pool_count;
    wd->entries.free = SLOT_NONE;
    wd->entries.fresh = 0;
    wd->entries.low = 1;
    wd->first.tag = 0;
    wd->total = seed;
    wd->tick = 0;
}

__attribute__((noinline))
static int64_t body_text(const uint8_t *text, int64_t text_len_, int64_t salt) {
    int64_t h = salt;
    for (int64_t i = 0; i < text_len_; i++) {
        h = (int64_t)(((uint64_t)h + (uint64_t)text[i]) * 6364136223846793005ULL);
    }
    return (int64_t)((uint64_t)h + (uint64_t)text_len_);
}

__attribute__((noinline))
static int64_t body_wide(
    const int64_t *a,
    int64_t a_len_,
    int64_t *b,
    int64_t b_len_,
    int64_t k0,
    int64_t k1,
    int64_t k2,
    int64_t k3
) {
    static const char msg_a[] = "stop[R0201] calls_rare.chi:46:44: index out of bounds\n";
    static const char msg_b[] = "stop[R0201] calls_rare.chi:46:68: index out of bounds\n";
    static const char msg_s[] = "stop[R0201] calls_rare.chi:47:10: index out of bounds\n";
    int64_t n = a_len_;
    if (b_len_ < n) n = b_len_;
    int64_t sum = (int64_t)((uint64_t)k0 + (uint64_t)k1);
    for (int64_t i = 0; i < n; i++) {
        int64_t ai = chk_idx(i, a_len_, msg_a, sizeof(msg_a) - 1u);
        int64_t bi = chk_idx(i, b_len_, msg_b, sizeof(msg_b) - 1u);
        int64_t v = (int64_t)((uint64_t)a[ai] * (uint64_t)k2 + (uint64_t)b[bi] + (uint64_t)k3);
        b[chk_idx(i, b_len_, msg_s, sizeof(msg_s) - 1u)] = v;
        sum = (int64_t)((uint64_t)sum + (uint64_t)v);
    }
    return sum;
}

__attribute__((noinline))
static int64_t body_trip(WorldData *w, const int64_t *values, int64_t values_len_, int64_t idx) {
    static const char msg[] = "stop[R0201] calls_rare.chi:55:19: index out of bounds\n";
    w->tick = (int64_t)((uint64_t)w->tick + 1u);
    int64_t vi = chk_idx(idx, values_len_, msg, sizeof(msg) - 1u);
    int64_t v = values[vi];
    w->total = (int64_t)((uint64_t)w->total + (uint64_t)v);
    return w->total;
}

__attribute__((noinline))
static int64_t body_peek(const WorldData *w) {
    return (int64_t)((uint64_t)w->total + (uint64_t)w->tick);
}

int32_t calls_rare_start(void *memory, int64_t memory_len_, int64_t stack) {
    if (atomic_flag_test_and_set_explicit(&chd_busy, memory_order_acquire)) return -1;
    int32_t rc = 0;
    uintptr_t a = (uintptr_t)memory;
    if (memory_len_ < 0 || memory_len_ > CHD_MAX_BLOCK || a > UINTPTR_MAX - (uintptr_t)memory_len_) {
        rc = -4;
    } else if ((a & 15u) != 0 || (memory == NULL && memory_len_ != 0)) {
        rc = -3;
    } else if (stack < CHD_STACK_RESERVE + 4 * CHD_MAX_EXPORT_COST) {
        rc = -8;
    } else {
        chd_work_base = (memory == NULL) ? (uintptr_t)chd_empty_work : a;
        chd_work_len = memory_len_;
        chd_started = 1;
    }
    atomic_flag_clear_explicit(&chd_busy, memory_order_release);
    return rc;
}

int32_t calls_rare_open(void *storage, int64_t storage_len_, int64_t cap, int64_t seed, struct World **result_) {
    if (atomic_flag_test_and_set_explicit(&chd_busy, memory_order_acquire)) return -1;
    if (!chd_started) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return -2;
    }
    uintptr_t sa = (uintptr_t)storage;
    if (storage_len_ < WORLD_MIN_BLOCK || storage_len_ > CHD_MAX_BLOCK ||
        sa > UINTPTR_MAX - (uintptr_t)storage_len_) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return -4;
    }
    if (storage == NULL || (sa & 15u) != 0) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return -3;
    }
    int32_t rc = check_ptr_item(result_, sizeof(struct World *), 8);
    if (rc != 0) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return rc;
    }
    uintptr_t ra = (uintptr_t)result_;
    if (range_overlaps(sa, (uint64_t)storage_len_, ra, sizeof(struct World *)) ||
        range_overlaps(sa, (uint64_t)storage_len_, chd_work_base, (uint64_t)chd_work_len) ||
        range_overlaps(ra, sizeof(struct World *), chd_work_base, (uint64_t)chd_work_len)) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return -6;
    }

    chd_world_head *head = (chd_world_head *)storage;
    head->open = 0;

    if (_setjmp(chd_call_env) == 0) {
        body_open(storage, storage_len_, cap, seed);
        head->open = 1;
        head->type_id = &chd_world_type_tag;
        head->self = storage;
        head->block_len = storage_len_;
        *result_ = (struct World *)storage;
        rc = 0;
    } else {
        head->open = 0;
        rc = chd_stop_code;
    }
    atomic_flag_clear_explicit(&chd_busy, memory_order_release);
    return rc;
}

int32_t calls_rare_text(const uint8_t *text, int64_t text_len_, int64_t salt, int64_t *result_) {
    if (atomic_flag_test_and_set_explicit(&chd_busy, memory_order_acquire)) return -1;
    if (!chd_started) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return -2;
    }
    int32_t rc = check_str(text, text_len_);
    if (rc != 0) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return rc;
    }
    rc = check_ptr_item(result_, sizeof(int64_t), 8);
    if (rc != 0) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return rc;
    }
    uintptr_t ta = (uintptr_t)text;
    uint64_t tb = (uint64_t)text_len_;
    uintptr_t ra = (uintptr_t)result_;
    if (range_overlaps(ta, tb, ra, sizeof(int64_t)) ||
        range_overlaps(ta, tb, chd_work_base, (uint64_t)chd_work_len) ||
        range_overlaps(ra, sizeof(int64_t), chd_work_base, (uint64_t)chd_work_len)) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return -6;
    }

    if (_setjmp(chd_call_env) == 0) {
        int64_t out = body_text(text, text_len_, salt);
        *result_ = out;
        rc = 0;
    } else {
        rc = chd_stop_code;
    }
    atomic_flag_clear_explicit(&chd_busy, memory_order_release);
    return rc;
}

int32_t calls_rare_wide(
    const int64_t *a,
    int64_t a_len_,
    int64_t *b,
    int64_t b_len_,
    int64_t k0,
    int64_t k1,
    int64_t k2,
    int64_t k3,
    int64_t *result_
) {
    if (atomic_flag_test_and_set_explicit(&chd_busy, memory_order_acquire)) return -1;
    if (!chd_started) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return -2;
    }
    int32_t rc = check_slice_i64(a, a_len_);
    if (rc != 0) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return rc;
    }
    rc = check_slice_i64(b, b_len_);
    if (rc != 0) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return rc;
    }
    rc = check_ptr_item(result_, sizeof(int64_t), 8);
    if (rc != 0) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return rc;
    }
    uintptr_t aa = (uintptr_t)a;
    uint64_t ab = (uint64_t)a_len_ * sizeof(int64_t);
    uintptr_t ba = (uintptr_t)b;
    uint64_t bb = (uint64_t)b_len_ * sizeof(int64_t);
    uintptr_t ra = (uintptr_t)result_;
    if (range_overlaps(aa, ab, ba, bb) ||
        range_overlaps(aa, ab, ra, sizeof(int64_t)) ||
        range_overlaps(aa, ab, chd_work_base, (uint64_t)chd_work_len) ||
        range_overlaps(ba, bb, ra, sizeof(int64_t)) ||
        range_overlaps(ba, bb, chd_work_base, (uint64_t)chd_work_len) ||
        range_overlaps(ra, sizeof(int64_t), chd_work_base, (uint64_t)chd_work_len)) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return -6;
    }

    if (_setjmp(chd_call_env) == 0) {
        int64_t out = body_wide(a, a_len_, b, b_len_, k0, k1, k2, k3);
        *result_ = out;
        rc = 0;
    } else {
        rc = chd_stop_code;
    }
    atomic_flag_clear_explicit(&chd_busy, memory_order_release);
    return rc;
}

int32_t calls_rare_trip(struct World *world, const int64_t *values, int64_t values_len_, int64_t idx, int64_t *result_) {
    if (atomic_flag_test_and_set_explicit(&chd_busy, memory_order_acquire)) return -1;
    if (!chd_started) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return -2;
    }
    int64_t wlen = 0;
    int32_t rc = check_world(world, &wlen);
    if (rc != 0) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return rc;
    }
    rc = check_slice_i64(values, values_len_);
    if (rc != 0) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return rc;
    }
    rc = check_ptr_item(result_, sizeof(int64_t), 8);
    if (rc != 0) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return rc;
    }
    uintptr_t wa = (uintptr_t)world;
    uintptr_t va = (uintptr_t)values;
    uint64_t vb = (uint64_t)values_len_ * sizeof(int64_t);
    uintptr_t ra = (uintptr_t)result_;
    if (range_overlaps(wa, (uint64_t)wlen, va, vb) ||
        range_overlaps(wa, (uint64_t)wlen, ra, sizeof(int64_t)) ||
        range_overlaps(wa, (uint64_t)wlen, chd_work_base, (uint64_t)chd_work_len) ||
        range_overlaps(va, vb, ra, sizeof(int64_t)) ||
        range_overlaps(va, vb, chd_work_base, (uint64_t)chd_work_len) ||
        range_overlaps(ra, sizeof(int64_t), chd_work_base, (uint64_t)chd_work_len)) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return -6;
    }

    if (_setjmp(chd_call_env) == 0) {
        int64_t out = body_trip(world_data(world), values, values_len_, idx);
        *result_ = out;
        rc = 0;
    } else {
        ((chd_world_head *)world)->open = 0;
        rc = chd_stop_code;
    }
    atomic_flag_clear_explicit(&chd_busy, memory_order_release);
    return rc;
}

int32_t calls_rare_peek(const struct World *world, int64_t *result_) {
    if (atomic_flag_test_and_set_explicit(&chd_busy, memory_order_acquire)) return -1;
    if (!chd_started) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return -2;
    }
    int64_t wlen = 0;
    int32_t rc = check_world(world, &wlen);
    if (rc != 0) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return rc;
    }
    rc = check_ptr_item(result_, sizeof(int64_t), 8);
    if (rc != 0) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return rc;
    }
    uintptr_t wa = (uintptr_t)world;
    uintptr_t ra = (uintptr_t)result_;
    if (range_overlaps(wa, (uint64_t)wlen, ra, sizeof(int64_t)) ||
        range_overlaps(wa, (uint64_t)wlen, chd_work_base, (uint64_t)chd_work_len) ||
        range_overlaps(ra, sizeof(int64_t), chd_work_base, (uint64_t)chd_work_len)) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return -6;
    }

    if (_setjmp(chd_call_env) == 0) {
        int64_t out = body_peek(world_data_const(world));
        *result_ = out;
        rc = 0;
    } else {
        rc = chd_stop_code;
    }
    atomic_flag_clear_explicit(&chd_busy, memory_order_release);
    return rc;
}
