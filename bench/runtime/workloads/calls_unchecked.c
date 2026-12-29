#include "calls.h"
#include <stddef.h>
#include <stdint.h>
#include <string.h>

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

typedef struct {
    uint64_t open;
    const void *type_id;
    const void *self;
    int64_t block_len;
} chd_world_head;

_Static_assert(sizeof(chd_world_head) == 32, "world head size");
_Static_assert(sizeof(WorldData) == 568, "WorldData size");

#define WORLD_MIN_BLOCK ((int64_t)(sizeof(chd_world_head) + sizeof(WorldData)))

static uint32_t chd_pool_count = 0;

static inline WorldData *world_data(struct World *w) {
    return (WorldData *)((uint8_t *)w + sizeof(chd_world_head));
}

static inline const WorldData *world_data_const(const struct World *w) {
    return (const WorldData *)((const uint8_t *)w + sizeof(chd_world_head));
}

int32_t calls_start(void *memory, int64_t memory_len_, int64_t stack) {
    (void)memory;
    (void)memory_len_;
    (void)stack;
    return 0;
}

int32_t calls_open(void *storage, int64_t storage_len_, int64_t cap, struct World **result_) {
    (void)storage_len_;
    uint8_t *base = (uint8_t *)storage + WORLD_MIN_BLOCK;
    int64_t r = (cap * (int64_t)sizeof(chd_slot) + 7) & ~((int64_t)7);
    chd_pool_count++;
    WorldData wd;
    wd.units.rows = (Unit *)(base + r);
    wd.units.slots = (chd_slot *)base;
    wd.units.len = 0;
    wd.units.cap = (uint32_t)cap;
    wd.units.id = chd_pool_count;
    wd.units.free = SLOT_NONE;
    wd.units.fresh = 0;
    wd.units.low = 1;
    memset(wd.handles, 0, sizeof(wd.handles));
    wd.total = 0;
    wd.tick = 0;
    memcpy((uint8_t *)storage + sizeof(chd_world_head), &wd, sizeof(wd));
    *result_ = (struct World *)storage;
    return 0;
}

int32_t calls_seed(struct World *world, int64_t seed) {
    WorldData *w = world_data(world);
    for (int64_t i = 0; i < 32; i++) {
        uint32_t slot = w->units.fresh++;
        uint32_t row = w->units.len++;
        Unit u;
        u.id = i;
        u.value = (int64_t)((uint64_t)seed + (uint64_t)(i * 7 + 3));
        u.weight = (i & 7) + 1;
        w->units.rows[row] = u;
        w->units.slots[slot].gen = 1;
        w->units.slots[slot].row = row;
        w->units.slots[row].owner = slot;
        w->handles[i].tag = 1;
        w->handles[i].val.id = w->units.id;
        w->handles[i].val.slot = slot;
        w->handles[i].val.gen = 1;
    }
    w->total = seed;
    w->tick = 0;
    return 0;
}

int32_t calls_step(struct World *world, int64_t delta, int64_t idx) {
    WorldData *w = world_data(world);
    int64_t i0 = idx & 31;
    int64_t i1 = (int64_t)((uint64_t)idx + 7u) & 31;
    int64_t added = 0;
    if (w->handles[i0].tag == 1) {
        uint32_t row = w->units.slots[w->handles[i0].val.slot].row;
        int64_t nv = (int64_t)((uint64_t)w->units.rows[row].value + (uint64_t)delta);
        w->units.rows[row].value = nv;
        added = (int64_t)((uint64_t)added + (uint64_t)nv);
    }
    if (w->handles[i1].tag == 1) {
        uint32_t row = w->units.slots[w->handles[i1].val.slot].row;
        int64_t nv = (int64_t)((uint64_t)w->units.rows[row].value + (uint64_t)w->units.rows[row].weight);
        w->units.rows[row].value = nv;
        added = (int64_t)((uint64_t)added + (uint64_t)nv);
    }
    w->total = (int64_t)((uint64_t)w->total + (uint64_t)added);
    w->tick += 1;
    return 0;
}

int32_t calls_read(const struct World *world, int64_t idx, int64_t *result_) {
    const WorldData *w = world_data_const(world);
    int64_t i0 = idx & 31;
    int64_t v = w->total;
    if (w->handles[i0].tag == 1) {
        uint32_t row = w->units.slots[w->handles[i0].val.slot].row;
        v = (int64_t)((uint64_t)v + (uint64_t)w->units.rows[row].value);
    }
    *result_ = (int64_t)((uint64_t)v + (uint64_t)w->tick);
    return 0;
}

int32_t calls_mix(const int64_t *src, int64_t src_len_, int64_t *dst, int64_t dst_len_, int64_t factor, int64_t *result_) {
    int64_t n = src_len_;
    if (dst_len_ < n) n = dst_len_;
    int64_t sum = 0;
    for (int64_t i = 0; i < n; i++) {
        int64_t v = (int64_t)((uint64_t)dst[i] + (uint64_t)src[i] * (uint64_t)factor);
        dst[i] = v;
        sum = (int64_t)((uint64_t)sum + (uint64_t)v);
    }
    *result_ = sum;
    return 0;
}

int32_t calls_accum(int64_t *a, int64_t *b, int64_t delta) {
    *a = (int64_t)((uint64_t)(*a) + (uint64_t)delta);
    *b = (int64_t)((uint64_t)(*b) + (uint64_t)(*a));
    return 0;
}

int32_t calls_digest(const struct World *world, int64_t *result_) {
    const WorldData *w = world_data_const(world);
    int64_t h = (int64_t)((uint64_t)w->total + (uint64_t)w->tick);
    for (int64_t i = 0; i < 32; i++) {
        if (w->handles[i].tag == 1) {
            uint32_t row = w->units.slots[w->handles[i].val.slot].row;
            Unit u = w->units.rows[row];
            h = (int64_t)(((uint64_t)h + (uint64_t)u.id) * 6364136223846793005ULL);
            h = (int64_t)(((uint64_t)h + (uint64_t)u.value) * 6364136223846793005ULL);
            h = (int64_t)(((uint64_t)h + (uint64_t)u.weight) * 6364136223846793005ULL);
        }
    }
    *result_ = h;
    return 0;
}
