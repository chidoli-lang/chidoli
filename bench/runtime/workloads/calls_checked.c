#define _XOPEN_SOURCE 700
#include "calls.h"
#include <setjmp.h>
#include <stdatomic.h>
#include <stddef.h>
#include <stdint.h>
#include <string.h>

#define CHD_MAX_BLOCK ((int64_t)1073741824)
#define CHD_MAX_BUDGET ((int64_t)67108864)
#define CHD_STACK_RESERVE ((int64_t)65536)
/* Rule 11.3: open_world has the largest cost among exports. */
#define CHD_MAX_EXPORT_COST ((int64_t)1440)
#define SLOT_FREE_BIT ((uint32_t)0x80000000u)
#define SLOT_NONE ((uint32_t)0xFFFFFFFFu)

typedef struct {
    int64_t id;
    int64_t value;
    int64_t weight;
} Unit;

typedef struct {
    uint32_t gen;
    uint32_t row;
    uint32_t owner;
} chd_slot;

typedef struct {
    Unit *rows;
    chd_slot *slots;
    uint32_t len;
    uint32_t cap;
    uint32_t id;
    uint32_t free;
    uint32_t fresh;
    uint32_t low;
} UnitPool;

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
    UnitPool units;
    OptHandle handles[32];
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
_Static_assert(sizeof(WorldData) == 568, "WorldData size");

#define WORLD_MIN_BLOCK ((int64_t)(sizeof(chd_world_head) + sizeof(WorldData)))

typedef struct {
    uint8_t *base;
    int64_t cap;
    int64_t used;
} Arena;

static atomic_flag chd_busy = ATOMIC_FLAG_INIT;
static int chd_started = 0;
static _Alignas(16) uint8_t chd_empty_work[16];
static uintptr_t chd_work_base = 0;
static int64_t chd_work_len = 0;
static int64_t chd_budget = 0;
static uint32_t chd_pool_count = 0;
static const char chd_world_type_tag = 0;

static jmp_buf *chd_call_env = NULL;
static int32_t chd_stop_code = 0;

static _Noreturn void chd_stop(int32_t code) {
    chd_stop_code = code;
    _longjmp(*chd_call_env, 1);
}

static inline int64_t chk_add_i64(int64_t a, int64_t b) {
    int64_t r;
    if (__builtin_add_overflow(a, b, &r)) chd_stop(101);
    return r;
}

static inline int64_t chk_idx(int64_t i, int64_t n) {
    if (i < 0 || (uint64_t)i >= (uint64_t)n) chd_stop(201);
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

static UnitPool unit_pool_alloc(Arena *a, int64_t n) {
    if (n < 0) chd_stop(501);
    int64_t s = (a->used + 7) & ~((int64_t)7);
    if (s > a->cap || n > (a->cap - s) / (int64_t)sizeof(chd_slot)) chd_stop(503);
    int64_t r = (s + n * (int64_t)sizeof(chd_slot) + 7) & ~((int64_t)7);
    if (r > a->cap || n > (a->cap - r) / (int64_t)sizeof(Unit)) chd_stop(503);
    if (chd_pool_count == UINT32_MAX) chd_stop(507);
    a->used = r + n * (int64_t)sizeof(Unit);
    chd_pool_count++;
    UnitPool p;
    p.rows = (Unit *)(a->base + r);
    p.slots = (chd_slot *)(a->base + s);
    p.len = 0;
    p.cap = (uint32_t)n;
    p.id = chd_pool_count;
    p.free = SLOT_NONE;
    p.fresh = 0;
    p.low = 1;
    return p;
}

static chd_handle unit_insert(UnitPool *p, Unit v) {
    uint32_t slot;
    uint32_t gen;
    if (p->free != SLOT_NONE) {
        slot = p->free;
        p->free = p->slots[slot].row;
        gen = p->slots[slot].gen & ~SLOT_FREE_BIT;
    } else {
        if (p->fresh >= p->cap) chd_stop(506);
        slot = p->fresh++;
        gen = p->low;
    }
    uint32_t row = p->len++;
    p->rows[row] = v;
    p->slots[slot].gen = gen;
    p->slots[slot].row = row;
    p->slots[row].owner = slot;
    chd_handle h = {p->id, slot, gen};
    return h;
}

static inline int unit_get(const UnitPool *p, chd_handle h, Unit *out) {
    if (h.id != p->id || h.slot >= p->fresh) return 0;
    chd_slot s = p->slots[h.slot];
    if ((s.gen & SLOT_FREE_BIT) != 0 || s.gen != h.gen) return 0;
    *out = p->rows[s.row];
    return 1;
}

static inline int unit_set(UnitPool *p, chd_handle h, Unit v) {
    if (h.id != p->id || h.slot >= p->fresh) return 0;
    chd_slot s = p->slots[h.slot];
    if ((s.gen & SLOT_FREE_BIT) != 0 || s.gen != h.gen) return 0;
    p->rows[s.row] = v;
    return 1;
}

__attribute__((noinline))
static void body_open(void *storage, int64_t storage_len_, int64_t cap) {
    Arena a;
    a.base = (uint8_t *)storage + WORLD_MIN_BLOCK;
    a.cap = storage_len_ - WORLD_MIN_BLOCK;
    a.used = 0;
    WorldData wd;
    wd.units = unit_pool_alloc(&a, cap);
    memset(wd.handles, 0, sizeof(wd.handles));
    wd.total = 0;
    wd.tick = 0;
    memcpy((uint8_t *)storage + sizeof(chd_world_head), &wd, sizeof(wd));
}

__attribute__((noinline))
static void body_seed(WorldData *w, int64_t seed) {
    for (int64_t i = 0; i < 32; i++) {
        Unit u;
        u.id = i;
        u.value = (int64_t)((uint64_t)seed + (uint64_t)(i * 7 + 3));
        u.weight = (i & 7) + 1;
        chd_handle h = unit_insert(&w->units, u);
        w->handles[i].tag = 1;
        w->handles[i].val = h;
    }
    w->total = seed;
    w->tick = 0;
}

__attribute__((noinline))
static void body_step(WorldData *w, int64_t delta, int64_t idx) {
    int64_t i0 = idx & 31;
    int64_t i1 = (int64_t)((uint64_t)idx + 7u) & 31;
    int64_t added = 0;
    if (w->handles[i0].tag == 1) {
        chd_handle h = w->handles[i0].val;
        Unit u;
        if (unit_get(&w->units, h, &u)) {
            int64_t nv = (int64_t)((uint64_t)u.value + (uint64_t)delta);
            u.value = nv;
            (void)unit_set(&w->units, h, u);
            added = (int64_t)((uint64_t)added + (uint64_t)nv);
        }
    }
    if (w->handles[i1].tag == 1) {
        chd_handle h = w->handles[i1].val;
        Unit u;
        if (unit_get(&w->units, h, &u)) {
            int64_t nv = (int64_t)((uint64_t)u.value + (uint64_t)u.weight);
            u.value = nv;
            (void)unit_set(&w->units, h, u);
            added = (int64_t)((uint64_t)added + (uint64_t)nv);
        }
    }
    w->total = (int64_t)((uint64_t)w->total + (uint64_t)added);
    w->tick = chk_add_i64(w->tick, 1);
}

__attribute__((noinline))
static int64_t body_read(const WorldData *w, int64_t idx) {
    int64_t i0 = idx & 31;
    int64_t v = w->total;
    if (w->handles[i0].tag == 1) {
        Unit u;
        if (unit_get(&w->units, w->handles[i0].val, &u)) {
            v = (int64_t)((uint64_t)v + (uint64_t)u.value);
        }
    }
    return (int64_t)((uint64_t)v + (uint64_t)w->tick);
}

__attribute__((noinline))
static int64_t body_mix(const int64_t *src, int64_t src_len_, int64_t *dst, int64_t dst_len_, int64_t factor) {
    int64_t n = src_len_;
    if (dst_len_ < n) n = dst_len_;
    int64_t sum = 0;
    for (int64_t i = 0; i < n; i++) {
        int64_t di = chk_idx(i, dst_len_);
        int64_t si = chk_idx(i, src_len_);
        int64_t v = (int64_t)((uint64_t)dst[di] + (uint64_t)src[si] * (uint64_t)factor);
        dst[chk_idx(i, dst_len_)] = v;
        sum = (int64_t)((uint64_t)sum + (uint64_t)v);
    }
    return sum;
}

__attribute__((noinline))
static void body_accum(int64_t *a, int64_t *b, int64_t delta) {
    *a = (int64_t)((uint64_t)(*a) + (uint64_t)delta);
    *b = (int64_t)((uint64_t)(*b) + (uint64_t)(*a));
}

__attribute__((noinline))
static int64_t body_digest(const WorldData *w) {
    int64_t h = (int64_t)((uint64_t)w->total + (uint64_t)w->tick);
    for (int64_t i = 0; i < 32; i++) {
        if (w->handles[i].tag == 1) {
            Unit u;
            if (unit_get(&w->units, w->handles[i].val, &u)) {
                h = (int64_t)(((uint64_t)h + (uint64_t)u.id) * 6364136223846793005ULL);
                h = (int64_t)(((uint64_t)h + (uint64_t)u.value) * 6364136223846793005ULL);
                h = (int64_t)(((uint64_t)h + (uint64_t)u.weight) * 6364136223846793005ULL);
            }
        }
    }
    return h;
}

int32_t calls_start(void *memory, int64_t memory_len_, int64_t stack) {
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
        int64_t b = (stack - CHD_STACK_RESERVE) / 4;
        if (b > CHD_MAX_BUDGET) b = CHD_MAX_BUDGET;
        chd_budget = b;
        chd_started = 1;
    }
    atomic_flag_clear_explicit(&chd_busy, memory_order_release);
    return rc;
}

int32_t calls_open(void *storage, int64_t storage_len_, int64_t cap, struct World **result_) {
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

    jmp_buf env;
    chd_call_env = &env;
    chd_stop_code = 0;
    if (_setjmp(env) == 0) {
        body_open(storage, storage_len_, cap);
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
    chd_call_env = NULL;
    atomic_flag_clear_explicit(&chd_busy, memory_order_release);
    return rc;
}

int32_t calls_seed(struct World *world, int64_t seed) {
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
    if (range_overlaps((uintptr_t)world, (uint64_t)wlen, chd_work_base, (uint64_t)chd_work_len)) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return -6;
    }

    jmp_buf env;
    chd_call_env = &env;
    chd_stop_code = 0;
    if (_setjmp(env) == 0) {
        body_seed(world_data(world), seed);
        rc = 0;
    } else {
        ((chd_world_head *)world)->open = 0;
        rc = chd_stop_code;
    }
    chd_call_env = NULL;
    atomic_flag_clear_explicit(&chd_busy, memory_order_release);
    return rc;
}

int32_t calls_step(struct World *world, int64_t delta, int64_t idx) {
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
    if (range_overlaps((uintptr_t)world, (uint64_t)wlen, chd_work_base, (uint64_t)chd_work_len)) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return -6;
    }

    jmp_buf env;
    chd_call_env = &env;
    chd_stop_code = 0;
    if (_setjmp(env) == 0) {
        body_step(world_data(world), delta, idx);
        rc = 0;
    } else {
        ((chd_world_head *)world)->open = 0;
        rc = chd_stop_code;
    }
    chd_call_env = NULL;
    atomic_flag_clear_explicit(&chd_busy, memory_order_release);
    return rc;
}

int32_t calls_read(const struct World *world, int64_t idx, int64_t *result_) {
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

    jmp_buf env;
    chd_call_env = &env;
    chd_stop_code = 0;
    if (_setjmp(env) == 0) {
        int64_t out = body_read(world_data_const(world), idx);
        *result_ = out;
        rc = 0;
    } else {
        rc = chd_stop_code;
    }
    chd_call_env = NULL;
    atomic_flag_clear_explicit(&chd_busy, memory_order_release);
    return rc;
}

int32_t calls_mix(const int64_t *src, int64_t src_len_, int64_t *dst, int64_t dst_len_, int64_t factor, int64_t *result_) {
    if (atomic_flag_test_and_set_explicit(&chd_busy, memory_order_acquire)) return -1;
    if (!chd_started) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return -2;
    }
    int32_t rc = check_slice_i64(src, src_len_);
    if (rc != 0) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return rc;
    }
    rc = check_slice_i64(dst, dst_len_);
    if (rc != 0) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return rc;
    }
    rc = check_ptr_item(result_, sizeof(int64_t), 8);
    if (rc != 0) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return rc;
    }
    uintptr_t sa = (uintptr_t)src;
    uint64_t sb = (uint64_t)src_len_ * sizeof(int64_t);
    uintptr_t da = (uintptr_t)dst;
    uint64_t db = (uint64_t)dst_len_ * sizeof(int64_t);
    uintptr_t ra = (uintptr_t)result_;
    if (range_overlaps(sa, sb, da, db) ||
        range_overlaps(sa, sb, ra, sizeof(int64_t)) ||
        range_overlaps(sa, sb, chd_work_base, (uint64_t)chd_work_len) ||
        range_overlaps(da, db, ra, sizeof(int64_t)) ||
        range_overlaps(da, db, chd_work_base, (uint64_t)chd_work_len) ||
        range_overlaps(ra, sizeof(int64_t), chd_work_base, (uint64_t)chd_work_len)) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return -6;
    }

    jmp_buf env;
    chd_call_env = &env;
    chd_stop_code = 0;
    if (_setjmp(env) == 0) {
        int64_t out = body_mix(src, src_len_, dst, dst_len_, factor);
        *result_ = out;
        rc = 0;
    } else {
        rc = chd_stop_code;
    }
    chd_call_env = NULL;
    atomic_flag_clear_explicit(&chd_busy, memory_order_release);
    return rc;
}

int32_t calls_accum(int64_t *a, int64_t *b, int64_t delta) {
    if (atomic_flag_test_and_set_explicit(&chd_busy, memory_order_acquire)) return -1;
    if (!chd_started) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return -2;
    }
    int32_t rc = check_ptr_item(a, sizeof(int64_t), 8);
    if (rc != 0) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return rc;
    }
    rc = check_ptr_item(b, sizeof(int64_t), 8);
    if (rc != 0) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return rc;
    }
    uintptr_t aa = (uintptr_t)a;
    uintptr_t ba = (uintptr_t)b;
    if (range_overlaps(aa, sizeof(int64_t), ba, sizeof(int64_t)) ||
        range_overlaps(aa, sizeof(int64_t), chd_work_base, (uint64_t)chd_work_len) ||
        range_overlaps(ba, sizeof(int64_t), chd_work_base, (uint64_t)chd_work_len)) {
        atomic_flag_clear_explicit(&chd_busy, memory_order_release);
        return -6;
    }

    jmp_buf env;
    chd_call_env = &env;
    chd_stop_code = 0;
    if (_setjmp(env) == 0) {
        body_accum(a, b, delta);
        rc = 0;
    } else {
        rc = chd_stop_code;
    }
    chd_call_env = NULL;
    atomic_flag_clear_explicit(&chd_busy, memory_order_release);
    return rc;
}

int32_t calls_digest(const struct World *world, int64_t *result_) {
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

    jmp_buf env;
    chd_call_env = &env;
    chd_stop_code = 0;
    if (_setjmp(env) == 0) {
        int64_t out = body_digest(world_data_const(world));
        *result_ = out;
        rc = 0;
    } else {
        rc = chd_stop_code;
    }
    chd_call_env = NULL;
    atomic_flag_clear_explicit(&chd_busy, memory_order_release);
    return rc;
}
