
typedef struct { uint8_t *base; int64_t stride, count; uint32_t id; } chd_saves;
_Static_assert(sizeof(chd_saves) == 32 && _Alignof(chd_saves) == 8, "layout of chd_saves");

typedef struct { int64_t offset, size; } chd_saved_pool;
/* CHD_SAVED_VIEW_TYPE */
typedef struct { int64_t size, count; const chd_saved_pool *pools;/* CHD_WORLD_VIEW_MEMBERS */ } chd_world;

static inline __attribute__((always_inline)) int64_t chd_world_room(const void *, const chd_world *);
static chd_saves chd_alloc_saves(chd_arena *, const void *, int64_t, const chd_world *, int, int);
static void chd_save(chd_saves *, uint64_t, const void *, const chd_world *, int, int);
static void chd_restore(void *, const chd_saves *, uint64_t, const chd_world *, int, int);

/* CHD_SAVES_DEFINITIONS */
// Only use the common layout for offsets. The actual header has a typed
// rows pointer, so access its representation through bytes.
typedef struct { CHD_POOL_FIELDS(void); } chd_pool_layout;
#define CHD_MEMBER(field) offsetof(chd_pool_layout, field)

static uint32_t chd_pool_word(const uint8_t *p, size_t offset) {
    uint32_t word;
    memcpy(&word, p + offset, sizeof word);
    return word;
}

static int64_t chd_saved_bytes(uint32_t cap, int64_t size) {
    return chd_align_up(cap * size, 8);
}

/* CHD_SAVED_VIEW_HELPERS */
static inline __attribute__((always_inline)) int64_t chd_world_room(const void *world, const chd_world *w) {
    const uint8_t *src = world;
    int64_t stride = chd_align_up(w->size, 8);
    // Each term fits in an arena and there are at most 65536 pools.
    for (int64_t j = 0; j < w->count; ++j) {
        uint32_t cap = chd_pool_word(src + w->pools[j].offset, CHD_MEMBER(cap));
        stride += chd_saved_bytes(cap, sizeof(chd_slot)) + chd_saved_bytes(cap, w->pools[j].size);
    }
/* CHD_WORLD_VIEW_ROOM */
    return stride;
}

static chd_saves chd_alloc_saves(chd_arena *a, const void *world, int64_t n,
                                 const chd_world *w, int line, int column) {
    if (n < 0)
        chd_stop("R0501", line, column, "negative allocation count");
    int64_t stride = chd_world_room(world, w);
    uint8_t *base = chd_reserve(a, n, stride, 8, line, column).p;
    int64_t marker = w->pools[0].offset + CHD_MEMBER(id);
    for (int64_t i = 0; i < n; ++i)
        memset(base + i * stride + marker, 0, sizeof(uint32_t));
    return (chd_saves){base, stride, n, chd_pool_word(world, marker)};
}

static uint8_t *chd_place(const chd_saves *s, uint64_t i, const uint8_t *world,
                          int64_t marker, int line, int column) {
    if (i >= (uint64_t)s->count)
        chd_stop("R0201", line, column, "index out of bounds");
    if (chd_pool_word(world, marker) != s->id)
        chd_stop("R0510", line, column, "saves belong to another world");
    return s->base + (int64_t)i * s->stride;
}

static uint32_t chd_next_low(const uint8_t *pool, const chd_slot *slots) {
    uint32_t low = chd_pool_word(pool, CHD_MEMBER(low));
    uint32_t fresh = chd_pool_word(pool, CHD_MEMBER(fresh));
    for (uint32_t k = 0; k < fresh; ++k) {
        // Free and retired slots already carry their successor generation.
        uint32_t next = slots[k].gen + !(slots[k].row_or_next & CHD_POOL_UNUSED);
        if (next > low) low = next;
    }
    return low;
}

// Copies slots and rows between a world and its place. The header at from
// determines both copy lengths: the world's to save, the saved one to go back.
// Pool storage and capacity are invariant for the lifetime of a world.
static void chd_world_data(uint8_t *place, const uint8_t *from, bool back, const chd_world *w) {
    uint8_t *data = place + chd_align_up(w->size, 8);
    for (int64_t j = 0; j < w->count; ++j) {
        int64_t size = w->pools[j].size;
        const uint8_t *p = from + w->pools[j].offset;
        chd_slot *slots;
        void *rows;
        memcpy(&slots, p + CHD_MEMBER(slots), sizeof slots);
        memcpy(&rows, p + CHD_MEMBER(rows), sizeof rows);
        uint32_t cap = chd_pool_word(p, CHD_MEMBER(cap));
        size_t entries = chd_pool_word(p, CHD_MEMBER(fresh)) * sizeof(chd_slot);
        size_t values = chd_pool_word(p, CHD_MEMBER(len)) * size;
        uint8_t *elements = data + chd_saved_bytes(cap, sizeof(chd_slot));
        if (back) {
            if (entries) memcpy(slots, data, entries);
            if (values) memcpy(rows, elements, values);
        } else {
            if (entries) memcpy(data, slots, entries);
            if (values) memcpy(elements, rows, values);
        }
        data = elements + chd_saved_bytes(cap, size);
    }
/* CHD_WORLD_VIEW_DATA */
}

// The header goes last: copied first, right after the program has written
// its fields, an attempt measured about 2 % slower.
static void chd_save_world(uint8_t *place, const uint8_t *world, const chd_world *w) {
    chd_world_data(place, world, false, w);
    memcpy(place, world, w->size);
}

static void chd_save(chd_saves *s, uint64_t i, const void *world,
                     const chd_world *w, int line, int column) {
    uint8_t *place = chd_place(s, i, world, w->pools[0].offset + CHD_MEMBER(id), line, column);
    chd_save_world(place, world, w);
}

static void chd_restore(void *world, const chd_saves *s, uint64_t i,
                        const chd_world *w, int line, int column) {
    int64_t marker = w->pools[0].offset + CHD_MEMBER(id);
    uint8_t *place = chd_place(s, i, world, marker, line, column);
    if (!chd_pool_word(place, marker))
        chd_stop("R0509", line, column, "empty save place");
    int64_t start = 0;
    for (int64_t j = 0; j < w->count; ++j) {
        const uint8_t *p = (const uint8_t *)world + w->pools[j].offset;
        chd_slot *slots;
        memcpy(&slots, p + CHD_MEMBER(slots), sizeof slots);
        uint32_t low = chd_next_low(p, slots);
        int64_t end = w->pools[j].offset + CHD_MEMBER(low);
        memcpy((uint8_t *)world + start, place + start, end - start);
        memcpy((uint8_t *)world + end, &low, sizeof low);
        start = end + sizeof low;
    }
    if (start < w->size)
        memcpy((uint8_t *)world + start, place + start, w->size - start);
    chd_world_data(place, place, true, w);
}
#undef CHD_MEMBER
