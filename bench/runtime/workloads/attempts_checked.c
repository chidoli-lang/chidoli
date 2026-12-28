#define _XOPEN_SOURCE 700
#define CHD_CUSTOM_STOP
#include "common.h"
#include <setjmp.h>
#include <stddef.h>

#define MAX_ITEMS 64
#define MAX_LOG 128
#define BUCKET_COUNT 32

#define COUNT 2400
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

#define CHD_BUDGET ((int64_t)67108864)
/* Rule 11.3: main = 1906 + 16*MEASURED_FRAMES */
#define COST_MAIN ((int64_t)(1906 + 16 * MEASURED_FRAMES))
/* Rule 11.3: run_batch = 1212 */
#define COST_RUN_BATCH ((int64_t)1212)
/* Rule 11.3: run_step = 1369 */
#define COST_RUN_STEP ((int64_t)1369)

#define CHD_ARENA_BUDGET ((int64_t)1073741824)
#define SLOT_FREE_BIT ((uint32_t)0x80000000u)
#define SLOT_NONE ((uint32_t)0xFFFFFFFFu)

static int64_t chd_used = 0;
static int64_t chd_open = 0;
static uint32_t chd_pool_count = 0;

typedef struct chd_attempt_frame {
    jmp_buf env;
    struct chd_attempt_frame *prev;
} chd_attempt_frame;

static chd_attempt_frame *chd_attempt = NULL;

static _Noreturn void stop_now(void) {
    fflush(stdout);
    if (chd_attempt != NULL) {
        _longjmp(chd_attempt->env, 1);
    }
    _Exit(101);
}

typedef struct {
    uint32_t id;
    uint32_t slot;
    uint32_t gen;
} chd_handle;

typedef struct {
    int64_t key;
    int64_t value;
    int64_t energy;
} Item;

typedef struct {
    int64_t step_num;
    int64_t delta;
} Entry;

typedef struct {
    uint32_t gen;
    uint32_t row;
    uint32_t owner;
} chd_slot;

typedef struct {
    Item *rows;
    chd_slot *slots;
    uint32_t len;
    uint32_t cap;
    uint32_t id;
    uint32_t free;
    uint32_t fresh;
    uint32_t low;
} ItemPool;

typedef struct {
    ItemPool items;
    int64_t total;
    int64_t step_num;
    uint32_t rng;
} State;

typedef struct {
    uint32_t tag;
    Item val;
} OptItem;

typedef struct {
    Entry *data;
    int64_t len;
    int64_t cap;
} EntryList;

typedef struct {
    int64_t *data;
    int64_t len;
} I64Slice;

enum {
    STEP_ERR = 0,
    STEP_OK = 1,
    STEP_STOP = 2,
};

typedef struct {
    uint32_t ok;
    int64_t val;
} ResI64;

typedef struct {
    uint8_t *base;
    int64_t cap;
    int64_t used;
} Arena;

static inline int64_t align_up(int64_t x, int64_t a) {
    int64_t rem = x % a;
    return rem == 0 ? x : x + (a - rem);
}

static inline int64_t chk_rem_pos(int64_t a, int64_t b) {
    if (b == 0) stop_now();
    return a % b;
}

static inline int64_t wrap_add_i64(int64_t a, int64_t b) {
    return (int64_t)((uint64_t)a + (uint64_t)b);
}

static inline int64_t wrap_mul_i64(int64_t a, int64_t b) {
    return (int64_t)((uint64_t)a * (uint64_t)b);
}

static ItemPool item_pool_alloc(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    int64_t s = align_up(a->used, 8);
    if (s > a->cap || n > (a->cap - s) / (int64_t)sizeof(chd_slot)) stop_now();
    int64_t r = align_up(s + n * (int64_t)sizeof(chd_slot), 8);
    if (r > a->cap || n > (a->cap - r) / (int64_t)sizeof(Item)) stop_now();
    if (chd_pool_count >= UINT32_MAX) stop_now();
    a->used = r + n * (int64_t)sizeof(Item);
    chd_pool_count += 1;
    ItemPool p = {(Item *)(a->base + r), (chd_slot *)(a->base + s), 0, (uint32_t)n, chd_pool_count, SLOT_NONE, 0, 1};
    return p;
}

static EntryList entry_list_alloc(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    int64_t s = align_up(a->used, 8);
    if (s > a->cap || n > (a->cap - s) / (int64_t)sizeof(Entry)) stop_now();
    a->used = s + n * (int64_t)sizeof(Entry);
    EntryList l = {(Entry *)(a->base + s), 0, n};
    return l;
}

static I64Slice i64_slice_alloc_zeroed(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    int64_t s = align_up(a->used, 8);
    if (s > a->cap || n > (a->cap - s) / (int64_t)sizeof(int64_t)) stop_now();
    a->used = s + n * (int64_t)sizeof(int64_t);
    int64_t *p = (int64_t *)(a->base + s);
    memset(p, 0, (size_t)n * sizeof(int64_t));
    I64Slice sl = {p, n};
    return sl;
}

static inline void entry_list_append(EntryList *l, Entry v) {
    if (l->len >= l->cap) stop_now();
    l->data[l->len] = v;
    l->len += 1;
}

static inline chd_handle item_insert(ItemPool *p, Item v) {
    if (p->low == UINT32_MAX) stop_now();
    uint32_t s;
    if (p->free != SLOT_NONE) {
        s = p->free;
        uint32_t next = p->slots[s].row;
        p->free = (next == SLOT_NONE) ? SLOT_NONE : (next & ~SLOT_FREE_BIT);
    } else if (p->fresh < p->cap) {
        s = p->fresh;
        p->fresh += 1;
        p->slots[s].gen = 1;
    } else {
        stop_now();
    }
    if (p->slots[s].gen < p->low) p->slots[s].gen = p->low;
    uint32_t r = p->len;
    p->rows[r] = v;
    p->slots[s].row = r;
    p->slots[r].owner = s;
    p->len = r + 1;
    chd_handle h = {p->id, s, p->slots[s].gen};
    return h;
}

static inline OptItem item_get(const ItemPool *p, chd_handle h) {
    OptItem out;
    if (h.id != p->id || h.slot >= p->fresh) {
        out.tag = 0;
        return out;
    }
    chd_slot e = p->slots[h.slot];
    if (e.gen != h.gen || (e.row & SLOT_FREE_BIT) != 0) {
        out.tag = 0;
        return out;
    }
    out.tag = 1;
    out.val = p->rows[e.row];
    return out;
}

static inline OptItem item_remove(ItemPool *p, chd_handle h) {
    OptItem out;
    if (h.id != p->id || h.slot >= p->fresh) {
        out.tag = 0;
        return out;
    }
    chd_slot e = p->slots[h.slot];
    if (e.gen != h.gen || (e.row & SLOT_FREE_BIT) != 0) {
        out.tag = 0;
        return out;
    }
    uint32_t r = e.row;
    uint32_t last = p->len - 1;
    out.tag = 1;
    out.val = p->rows[r];
    if (r != last) {
        p->rows[r] = p->rows[last];
        uint32_t moved_slot = p->slots[last].owner;
        p->slots[moved_slot].row = r;
        p->slots[r].owner = moved_slot;
    }
    p->len = last;
    uint32_t next_gen = e.gen + 1;
    p->slots[h.slot].gen = next_gen;
    if (next_gen == UINT32_MAX) {
        p->slots[h.slot].row = SLOT_NONE;
    } else {
        p->slots[h.slot].row = p->free | SLOT_FREE_BIT;
        p->free = h.slot;
    }
    return out;
}

static inline chd_handle item_handle_at(const ItemPool *p, int64_t i) {
    int64_t r = chk_idx(i, (int64_t)p->len);
    uint32_t s = p->slots[r].owner;
    chd_handle h = {p->id, s, p->slots[s].gen};
    return h;
}

static inline uint32_t pool_next_low(const chd_slot *slots, uint32_t fresh, uint32_t low) {
    for (uint32_t k = 0; k < fresh; k++) {
        uint32_t g = slots[k].gen;
        if ((slots[k].row & SLOT_FREE_BIT) == 0) {
            g += 1;
        }
        if (g > low) {
            low = g;
        }
    }
    return low;
}

static ResI64 run_step(State *state, EntryList *log, I64Slice buckets, int discard) {
    if (chd_used > CHD_BUDGET - COST_RUN_STEP) stop_now();
    chd_used += COST_RUN_STEP;

    uint32_t r = state->rng;
    r = r ^ (r << 13);
    r = r ^ (r >> 17);
    r = r ^ (r << 5);
    state->rng = r;
    state->step_num = chk_add_i64(state->step_num, 1);

    int64_t delta = 0;
    int64_t n = (int64_t)state->items.len;
    if (n > 0) {
        for (int64_t k = 0; k < 4; k++) {
            int64_t idx = chk_rem_pos((int64_t)r + k * 7, n);
            int64_t inc = 1 + (int64_t)((r >> (uint32_t)(k * 3)) & 7u);
            int64_t i0 = chk_idx(idx, (int64_t)state->items.len);
            state->items.rows[i0].value = chk_add_i64(state->items.rows[i0].value, inc);
            int64_t i1 = chk_idx(idx, (int64_t)state->items.len);
            state->items.rows[i1].energy = chk_sub_i64(state->items.rows[i1].energy, 1);
            delta = chk_add_i64(delta, inc);
        }
    }

    int64_t b0 = chk_rem_pos((int64_t)r, buckets.len);
    int64_t b1 = chk_rem_pos((int64_t)(r >> 5), buckets.len);
    int64_t bi0 = chk_idx(b0, buckets.len);
    buckets.data[bi0] = chk_add_i64(buckets.data[bi0], delta);
    int64_t bi1 = chk_idx(b1, buckets.len);
    buckets.data[bi1] = chk_sub_i64(buckets.data[bi1], 1);

    if ((int64_t)state->items.len > 40) {
        int64_t rem_idx = chk_rem_pos((int64_t)(r >> 8), (int64_t)state->items.len);
        chd_handle h = item_handle_at(&state->items, rem_idx);
        (void)item_remove(&state->items, h);
    }
    if ((int64_t)state->items.len < 52) {
        Item it = {
            state->step_num,
            (int64_t)(r & 255u),
            20 + (int64_t)((r >> 12) & 15u),
        };
        chd_handle h = item_insert(&state->items, it);
        OptItem added = item_get(&state->items, h);
        if (added.tag == 1) {
            delta = chk_add_i64(delta, added.val.value);
        }
    }

    state->total = chk_add_i64(state->total, delta);
    Entry e = {state->step_num, delta};
    entry_list_append(log, e);

    chd_used -= COST_RUN_STEP;
    ResI64 out;
    if (discard) {
        out.ok = STEP_ERR;
        out.val = delta;
        return out;
    }
    out.ok = STEP_OK;
    out.val = delta;
    return out;
}

__attribute__((noinline))
static ResI64 attempt_run_step(Arena *room, State *state, EntryList *log, I64Slice buckets, int discard) {
    int64_t saved_used = room->used;
    int64_t state_sz = align_up((int64_t)sizeof(State), 8);
    int64_t slots_sz = align_up((int64_t)state->items.cap * (int64_t)sizeof(chd_slot), 8);
    int64_t rows_sz = align_up((int64_t)state->items.cap * (int64_t)sizeof(Item), 8);
    int64_t log_hdr_sz = 24;
    int64_t log_sz = align_up(log->cap * (int64_t)sizeof(Entry), 8);
    int64_t buckets_sz = align_up(buckets.len * (int64_t)sizeof(int64_t), 8);
    int64_t total_room = state_sz + slots_sz + rows_sz + log_hdr_sz + log_sz + buckets_sz;

    int64_t start = align_up(room->used, 8);
    if (start > room->cap || total_room > room->cap - start) stop_now();
    room->used = start + total_room;

    uint8_t *p = room->base + start;
    State saved_state = *state;
    chd_slot *saved_slots = (chd_slot *)(p + state_sz);
    Item *saved_rows = (Item *)(p + state_sz + slots_sz);
    Entry *saved_log = (Entry *)(p + state_sz + slots_sz + rows_sz + log_hdr_sz);
    int64_t *saved_buckets = (int64_t *)(p + state_sz + slots_sz + rows_sz + log_hdr_sz + log_sz);

    if (state->items.fresh > 0) {
        memcpy(saved_slots, state->items.slots, (size_t)state->items.fresh * sizeof(chd_slot));
    }
    if (state->items.len > 0) {
        memcpy(saved_rows, state->items.rows, (size_t)state->items.len * sizeof(Item));
    }
    int64_t saved_log_len = log->len;
    if (saved_log_len > 0) {
        memcpy(saved_log, log->data, (size_t)saved_log_len * sizeof(Entry));
    }
    if (buckets.len > 0) {
        memcpy(saved_buckets, buckets.data, (size_t)buckets.len * sizeof(int64_t));
    }

    int64_t saved_chd_used = chd_used;
    chd_attempt_frame frame;
    frame.prev = chd_attempt;
    ResI64 res;
    if (_setjmp(frame.env) == 0) {
        chd_attempt = &frame;
        res = run_step(state, log, buckets, discard);
    } else {
        chd_used = saved_chd_used;
        res.ok = STEP_STOP;
        res.val = 0;
    }
    chd_attempt = frame.prev;

    if (res.ok != STEP_OK) {
        uint32_t next_low = pool_next_low(state->items.slots, state->items.fresh, state->items.low);
        *state = saved_state;
        state->items.low = next_low;
        if (state->items.fresh > 0) {
            memcpy(state->items.slots, saved_slots, (size_t)state->items.fresh * sizeof(chd_slot));
        }
        if (state->items.len > 0) {
            memcpy(state->items.rows, saved_rows, (size_t)state->items.len * sizeof(Item));
        }
        log->len = saved_log_len;
        if (saved_log_len > 0) {
            memcpy(log->data, saved_log, (size_t)saved_log_len * sizeof(Entry));
        }
        if (buckets.len > 0) {
            memcpy(buckets.data, saved_buckets, (size_t)buckets.len * sizeof(int64_t));
        }
    }

    room->used = saved_used;
    return res;
}

static int64_t run_batch(Arena *room, State *state, EntryList *log, I64Slice buckets, int64_t steps, int64_t *kept, int64_t *discarded) {
    if (chd_used > CHD_BUDGET - COST_RUN_BATCH) stop_now();
    chd_used += COST_RUN_BATCH;

    int64_t digest = 0;
    for (int64_t s = 0; s < steps; s++) {
        if (log->len >= 96) {
            log->len = 0;
        }
        int discard = (s & 7) == 3;
        ResI64 res = attempt_run_step(room, state, log, buckets, discard);
        if (res.ok == STEP_OK) {
            *kept = chk_add_i64(*kept, 1);
            digest = chk_add_i64(digest, res.val);
        } else if (res.ok == STEP_ERR) {
            *discarded = chk_add_i64(*discarded, 1);
            digest = chk_add_i64(digest, res.val & 1023);
        } else {
            digest = chk_add_i64(digest, res.val);
        }
    }

    chd_used -= COST_RUN_BATCH;
    return digest;
}

static inline int64_t mix(int64_t h, int64_t v) {
    return wrap_mul_i64(wrap_add_i64(h, v), 6364136223846793005LL);
}

static void *bench_main(void *arg) {
    (void)arg;
    chd_used = COST_MAIN;
    if (chd_used > CHD_BUDGET) stop_now();

    int64_t bias = clock_ns() < 0 ? 1 : 0;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));

    int64_t storage_cap = 8192;
    int64_t room_cap = 4696;
    if (chd_open > CHD_ARENA_BUDGET - storage_cap) stop_now();
    chd_open += storage_cap;
    uint8_t *storage_buf = (uint8_t *)malloc((size_t)storage_cap);
    if (storage_buf == NULL) stop_now();

    if (chd_open > CHD_ARENA_BUDGET - room_cap) stop_now();
    chd_open += room_cap;
    uint8_t *room_buf = (uint8_t *)malloc((size_t)room_cap);
    if (room_buf == NULL) stop_now();

    Arena storage = {storage_buf, storage_cap, 0};
    Arena room = {room_buf, room_cap, 0};

    State state = {
        item_pool_alloc(&storage, MAX_ITEMS),
        bias,
        0,
        (uint32_t)2463534242u ^ (uint32_t)bias,
    };
    EntryList log = entry_list_alloc(&storage, MAX_LOG);
    I64Slice buckets = i64_slice_alloc_zeroed(&storage, BUCKET_COUNT);

    for (int64_t i = 0; i < 48; i++) {
        Item it = {
            i,
            (i * 13 + 7) % 100 + bias,
            25 + (i % 10),
        };
        (void)item_insert(&state.items, it);
    }
    for (int64_t i = 0; i < BUCKET_COUNT; i++) {
        buckets.data[chk_idx(i, buckets.len)] = i * 3 + bias;
    }

    int64_t kept = 0;
    int64_t discarded = 0;
    int64_t digest = 0;

    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t t0 = clock_ns();
        int64_t d = run_batch(&room, &state, &log, buckets, COUNT, &kept, &discarded);
        int64_t t1 = clock_ns();
        digest = wrap_add_i64(digest, d);
        if (frame >= WARMUP_FRAMES) {
            times[chk_idx(frame - WARMUP_FRAMES, MEASURED_FRAMES)] = chk_sub_i64(t1, t0);
        }
    }

    int64_t h = mix(state.total, state.step_num);
    h = mix(h, (int64_t)state.rng);
    h = mix(h, kept);
    h = mix(h, discarded);
    h = mix(h, digest);
    h = mix(h, (int64_t)state.items.len);
    for (int64_t i = 0; i < (int64_t)state.items.len; i++) {
        h = mix(h, state.items.rows[chk_idx(i, (int64_t)state.items.len)].key);
        h = mix(h, state.items.rows[chk_idx(i, (int64_t)state.items.len)].value);
        h = mix(h, state.items.rows[chk_idx(i, (int64_t)state.items.len)].energy);
    }
    h = mix(h, log.len);
    for (int64_t i = 0; i < log.len; i++) {
        h = mix(h, log.data[i].step_num);
        h = mix(h, log.data[i].delta);
    }
    for (int64_t i = 0; i < buckets.len; i++) {
        h = mix(h, buckets.data[i]);
    }
    int64_t checksum = h;

    chd_open -= room_cap;
    free(room_buf);
    chd_open -= storage_cap;
    free(storage_buf);

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[frame]);
    }
    printf("%" PRId64 "\n", checksum);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
