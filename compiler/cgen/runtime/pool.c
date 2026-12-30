
// An entry maps its slot to a row (or to the next free slot), and
// independently maps its row to a slot. The arena budget bounds all indices
// below the high bit, which marks an entry as unoccupied. Entries at or
// beyond fresh have not been initialized and must not be read.
typedef struct { uint32_t gen, row_or_next, slot_at_row; } chd_slot;
_Static_assert(sizeof(chd_slot) == 12 && _Alignof(chd_slot) == 4, "layout of chd_slot");

#define CHD_POOL_UNUSED UINT32_C(0x80000000)
#define CHD_POOL_END (CHD_POOL_UNUSED - 1)

/* CHD_POOL_DECLARATIONS */

static void *chd_pool_alloc(chd_arena *, int64_t, int64_t, chd_slot **, uint32_t *, int, int);
static inline uint32_t chd_pool_take(chd_slot *, uint32_t, uint32_t *, uint32_t *, uint32_t, uint32_t, int, int);
static inline uint32_t chd_pool_find(const chd_slot *, uint32_t, uint32_t, chd_handle);
static inline void chd_pool_release(chd_slot *, uint32_t *, uint32_t, uint32_t, uint32_t);
static _Noreturn void chd_pool_stop(const chd_arena *, uint64_t, int64_t, int, int);
/* CHD_POOL_DEFINITIONS */
static __attribute__((cold)) __attribute__((noinline)) _Noreturn void chd_pool_stop(const chd_arena *arena,
        uint64_t n, int64_t size, int line, int column) {
    uint64_t end = chd_request_end(arena->used, n, sizeof(chd_slot), CHD_MAX_ALIGNMENT);
    chd_arena_stop(arena, chd_request_end(end, n, size, CHD_MAX_ALIGNMENT), line, column);
}
static uint32_t chd_pools_made;

static void *chd_pool_alloc(chd_arena *arena, int64_t n, int64_t size,
                            chd_slot **slots, uint32_t *id, int line, int column) {
    if (n < 0)
        chd_stop("R0501", line, column, "negative allocation count");
    // No arena exceeds the budget. Bound both products before adding offsets.
    if ((uint64_t)n > CHD_ARENA_BUDGET / (sizeof(chd_slot) + (uint64_t)size))
        chd_pool_stop(arena, n, size, line, column);
    int64_t slot_start = chd_align_up(arena->used, CHD_MAX_ALIGNMENT);
    int64_t row_start = chd_align_up(slot_start + n * (int64_t)sizeof(chd_slot), CHD_MAX_ALIGNMENT);
    int64_t end = row_start + n * size;
    if (end > arena->cap)
        chd_pool_stop(arena, n, size, line, column);
    // Commit the arena offset only after both ranges fit and an ID is available.
    if (chd_pools_made == UINT32_MAX)
        chd_stop("R0507", line, column, "no pool id left");
    arena->used = end;
    *id = ++chd_pools_made;
    *slots = (void *)(arena->base + slot_start);
    return arena->base + row_start;
}

static inline uint32_t chd_pool_take(chd_slot *slots, uint32_t cap, uint32_t *free_slot,
                              uint32_t *fresh, uint32_t row, uint32_t low, int line, int column) {
    uint32_t slot;
    if (*free_slot != CHD_POOL_END) {
        slot = *free_slot;
        if (slots[slot].gen < low) {
            if (low == UINT32_MAX)
                chd_stop("R0506", line, column, "pool generations exhausted");
            slots[slot].gen = low;
        }
        *free_slot = slots[slot].row_or_next & CHD_POOL_END;
    } else {
        if (*fresh == cap)
            chd_stop("R0506", line, column, "insert into full pool");
        if (low == UINT32_MAX)
            chd_stop("R0506", line, column, "pool generations exhausted");
        slot = (*fresh)++;
        slots[slot].gen = low;
    }
    slots[slot].row_or_next = row;
    slots[row].slot_at_row = slot;
    return slot;
}

static inline uint32_t chd_pool_find(const chd_slot *slots, uint32_t fresh,
                              uint32_t id, chd_handle handle) {
    if (handle.id != id || handle.slot >= fresh)
        return CHD_POOL_END;
    const chd_slot *slot = &slots[handle.slot];
    if (slot->gen != handle.gen || (slot->row_or_next & CHD_POOL_UNUSED))
        return CHD_POOL_END;
    return slot->row_or_next;
}

static inline void chd_pool_release(chd_slot *slots, uint32_t *free_slot,
                             uint32_t slot, uint32_t row, uint32_t last) {
    if (row != last) {
        uint32_t moved = slots[last].slot_at_row;
        slots[row].slot_at_row = moved;
        slots[moved].row_or_next = row;
    }
    slots[slot].row_or_next = CHD_POOL_UNUSED;
    if (++slots[slot].gen != UINT32_MAX) {
        slots[slot].row_or_next |= *free_slot;
        *free_slot = slot;
    }
}

/* CHD_POOL_TYPED */
// Instantiate the typed header and operations. Element arguments and
// results use pointers to caller temporaries, even for large value types.
#define CHD_POOL_FIELDS(T) T *rows; chd_slot *slots; uint32_t len, cap, id, free, fresh, low
#define CHD_POOL_ASSIGN(dst, src, size) (*(dst) = *(src))
#define CHD_DEFINE_POOL(P, T, COPY) \
    typedef struct { CHD_POOL_FIELDS(T); } P; \
    static P P##_alloc(chd_arena *arena, int64_t n, int line, int column) { \
        P pool; \
        pool.rows = chd_pool_alloc(arena, n, sizeof(T), &pool.slots, &pool.id, line, column); \
        pool.len = pool.fresh = 0; \
        pool.cap = (uint32_t)n; \
        pool.low = 1; \
        pool.free = CHD_POOL_END; \
        return pool; \
    } \
    static inline chd_handle P##_insert(P *p, const T *value, int line, int column) { \
        uint32_t slot = chd_pool_take(p->slots, p->cap, &p->free, &p->fresh, p->len, p->low, line, column); \
        COPY(&p->rows[p->len++], value, sizeof(T)); \
        return (chd_handle){p->id, slot, p->slots[slot].gen}; \
    } \
    static inline chd_handle P##_handle_at(const P *p, uint64_t row, int line, int column) { \
        if (row >= p->len) chd_stop("R0201", line, column, "index out of bounds"); \
        uint32_t slot = p->slots[row].slot_at_row; \
        return (chd_handle){p->id, slot, p->slots[slot].gen}; \
    } \
    static inline uint32_t P##_get(const P *p, chd_handle h, T *out) { \
        uint32_t row = chd_pool_find(p->slots, p->fresh, p->id, h); \
        if (row == CHD_POOL_END) return 0; \
        COPY(out, &p->rows[row], sizeof(T)); \
        return 1; \
    } \
    static inline uint32_t P##_set(P *p, chd_handle h, T *out, const T *value) { \
        uint32_t row = chd_pool_find(p->slots, p->fresh, p->id, h); \
        if (row == CHD_POOL_END) return 0; \
        COPY(out, &p->rows[row], sizeof(T)); \
        COPY(&p->rows[row], value, sizeof(T)); \
        return 1; \
    } \
    static inline uint32_t P##_remove(P *p, chd_handle h, T *out) { \
        uint32_t row = chd_pool_find(p->slots, p->fresh, p->id, h); \
        if (row == CHD_POOL_END) return 0; \
        COPY(out, &p->rows[row], sizeof(T)); \
        uint32_t last = --p->len; \
        if (row != last) COPY(&p->rows[row], &p->rows[last], sizeof(T)); \
        chd_pool_release(p->slots, &p->free, h.slot, row, last); \
        return 1; \
    }
