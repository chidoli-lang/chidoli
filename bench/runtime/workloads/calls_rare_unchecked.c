#include "calls_rare.h"
#include <stddef.h>
#include <stdint.h>
#include <string.h>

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

typedef struct {
    uint64_t open;
    const void *type_id;
    const void *self;
    int64_t block_len;
} chd_world_head;

_Static_assert(sizeof(chd_world_head) == 32, "world head size");
_Static_assert(sizeof(WorldData) == 72, "WorldData size");

#define WORLD_MIN_BLOCK ((int64_t)(sizeof(chd_world_head) + sizeof(WorldData)))

static uint32_t chd_pool_count = 0;

static inline WorldData *world_data(struct World *w) {
    return (WorldData *)((uint8_t *)w + sizeof(chd_world_head));
}

static inline const WorldData *world_data_const(const struct World *w) {
    return (const WorldData *)((const uint8_t *)w + sizeof(chd_world_head));
}

int32_t calls_rare_start(void *memory, int64_t memory_len_, int64_t stack) {
    (void)memory;
    (void)memory_len_;
    (void)stack;
    return 0;
}

int32_t calls_rare_open(void *storage, int64_t storage_len_, int64_t cap, int64_t seed, struct World **result_) {
    (void)storage_len_;
    uint8_t *base = (uint8_t *)storage + WORLD_MIN_BLOCK;
    int64_t r = (cap * (int64_t)sizeof(chd_slot) + 7) & ~((int64_t)7);
    chd_pool_count++;
    WorldData wd;
    wd.entries.rows = (Entry *)(base + r);
    wd.entries.slots = (chd_slot *)base;
    wd.entries.len = 0;
    wd.entries.cap = (uint32_t)cap;
    wd.entries.id = chd_pool_count;
    wd.entries.free = SLOT_NONE;
    wd.entries.fresh = 0;
    wd.entries.low = 1;
    memset(&wd.first, 0, sizeof(wd.first));
    wd.total = seed;
    wd.tick = 0;
    memcpy((uint8_t *)storage + sizeof(chd_world_head), &wd, sizeof(wd));
    chd_world_head *head = (chd_world_head *)storage;
    head->open = 1;
    *result_ = (struct World *)storage;
    return 0;
}

int32_t calls_rare_text(const uint8_t *text, int64_t text_len_, int64_t salt, int64_t *result_) {
    int64_t h = salt;
    for (int64_t i = 0; i < text_len_; i++) {
        h = (int64_t)(((uint64_t)h + (uint64_t)text[i]) * 6364136223846793005ULL);
    }
    *result_ = (int64_t)((uint64_t)h + (uint64_t)text_len_);
    return 0;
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
    if ((a == NULL && a_len_ != 0) || (((uintptr_t)a & 7u) != 0) ||
        (b == NULL && b_len_ != 0) || (((uintptr_t)b & 7u) != 0)) {
        return -3;
    }
    if (a_len_ > 0 && b_len_ > 0 &&
        (uintptr_t)a < (uintptr_t)b + (uint64_t)b_len_ * sizeof(int64_t) &&
        (uintptr_t)b < (uintptr_t)a + (uint64_t)a_len_ * sizeof(int64_t)) {
        return -6;
    }
    int64_t n = a_len_;
    if (b_len_ < n) n = b_len_;
    int64_t sum = (int64_t)((uint64_t)k0 + (uint64_t)k1);
    for (int64_t i = 0; i < n; i++) {
        int64_t v = (int64_t)((uint64_t)a[i] * (uint64_t)k2 + (uint64_t)b[i] + (uint64_t)k3);
        b[i] = v;
        sum = (int64_t)((uint64_t)sum + (uint64_t)v);
    }
    *result_ = sum;
    return 0;
}

int32_t calls_rare_trip(struct World *world, const int64_t *values, int64_t values_len_, int64_t idx, int64_t *result_) {
    WorldData *w = world_data(world);
    w->tick = (int64_t)((uint64_t)w->tick + 1u);
    if (idx < 0 || (uint64_t)idx >= (uint64_t)values_len_) {
        ((chd_world_head *)world)->open = 0;
        return 201;
    }
    int64_t v = values[idx];
    w->total = (int64_t)((uint64_t)w->total + (uint64_t)v);
    *result_ = w->total;
    return 0;
}

int32_t calls_rare_peek(const struct World *world, int64_t *result_) {
    if (((const chd_world_head *)world)->open != 1) {
        return -7;
    }
    const WorldData *w = world_data_const(world);
    *result_ = (int64_t)((uint64_t)w->total + (uint64_t)w->tick);
    return 0;
}
