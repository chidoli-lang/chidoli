static void chd_snapshot_world(chd_snapshot *, void *, const chd_world *);
static void chd_snapshot_saves(chd_snapshot *, chd_saves *, const chd_world *);
/* CHD_ATTEMPT_POOL_RUNTIME */
// Keep the generation scan out of the copy path.
static __attribute__((noinline)) void chd_restore_snapshot_world(uint8_t *place, void *world, const chd_world *w) {
    // The copy is used once, so it can take the lowest generations. Then
    // the header goes back in one piece.
    for (int64_t j = 0; j < w->count; ++j) {
        const uint8_t *p = (const uint8_t *)world + w->pools[j].offset;
        chd_slot *slots;
        memcpy(&slots, p + offsetof(chd_pool_layout, slots), sizeof slots);
        uint32_t low = chd_next_low(p, slots);
        memcpy(place + w->pools[j].offset + offsetof(chd_pool_layout, low), &low, sizeof low);
    }
    memcpy(world, place, w->size);
    chd_world_data(place, place, true, w);
}

static void chd_snapshot_world(chd_snapshot *s, void *world, const chd_world *w) {
    uint8_t *place = chd_room(s, w->size);
    for (int64_t j = 0; j < w->count; ++j) {
        const uint8_t *p = (const uint8_t *)world + w->pools[j].offset;
        int64_t cap = chd_pool_word(p, offsetof(chd_pool_layout, cap));
        chd_room(s, cap * (int64_t)sizeof(chd_slot));
        chd_room(s, cap * w->pools[j].size);
    }
/* CHD_SNAPSHOT_WORLD_VIEWS */
    if (s->phase == CHD_COPY) {
        chd_save_world(place, world, w);
    } else {
        chd_restore_snapshot_world(place, world, w);
    }
}

// A saved world has its own packed slot and row data. Never dereference
// the pointers in its header: the original world need no longer exist.
static void chd_snapshot_saves(chd_snapshot *s, chd_saves *v, const chd_world *w) {
    chd_snapshot_part(s, v, sizeof *v, sizeof *v);
    uint8_t *copy = chd_room(s, v->count * v->stride);
    int64_t marker = w->pools[0].offset + offsetof(chd_pool_layout, id);
    for (int64_t i = 0; i < v->count; ++i) {
        uint8_t *live = v->base + i * v->stride, *saved = copy + i * v->stride;
        uint8_t *src = s->phase == CHD_COPY ? live : saved;
        uint8_t *dst = s->phase == CHD_COPY ? saved : live;
        if (!chd_pool_word(src, marker)) {
            memset(dst + marker, 0, sizeof(uint32_t));
            continue;
        }
        memcpy(dst, src, w->size);
        int64_t at = chd_align_up(w->size, 8);
        for (int64_t j = 0; j < w->count; ++j) {
            const uint8_t *p = src + w->pools[j].offset;
            uint32_t cap = chd_pool_word(p, offsetof(chd_pool_layout, cap));
            uint32_t fresh = chd_pool_word(p, offsetof(chd_pool_layout, fresh));
            uint32_t len = chd_pool_word(p, offsetof(chd_pool_layout, len));
            int64_t size = w->pools[j].size;
            if (fresh) memcpy(dst + at, src + at, fresh * sizeof(chd_slot));
            at += chd_saved_bytes(cap, sizeof(chd_slot));
            if (len) memcpy(dst + at, src + at, len * size);
            at += chd_saved_bytes(cap, size);
        }
/* CHD_SNAPSHOT_SAVED_VIEWS */
    }
}
