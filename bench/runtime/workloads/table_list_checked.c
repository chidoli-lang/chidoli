#define _DEFAULT_SOURCE
#define _DARWIN_C_SOURCE
#include "common.h"
#include <sys/mman.h>

#define COUNT 160000
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

#define CHD_BUDGET ((int64_t)67108864)
#define COST_MAIN ((int64_t)(2327 + 16 * MEASURED_FRAMES))
#define COST_HASH_BYTES ((int64_t)409)
#define COST_BYTES_EQUAL ((int64_t)374)
#define COST_INTERN ((int64_t)949)
#define COST_SCORE_ROWS ((int64_t)544)
#define COST_ADJUST_ROWS ((int64_t)497)
#define COST_WALK_BUCKETS ((int64_t)761)

#define CHD_ARENA_BUDGET ((int64_t)1073741824)
#define CHD_ARENA_REGION ((size_t)(1073741824ULL + 24ULL * 1024ULL * 1024ULL))

static uint8_t *chd_region = NULL;
static int64_t chd_used = 0;
static int64_t chd_open = 0;
static int64_t chd_top = 0;

typedef struct {
    int64_t start;
    int64_t length;
    uint64_t hash;
    int64_t next;
    int64_t uses;
    int64_t rank;
} Name;

_Static_assert(sizeof(Name) == 48, "Name has no padding");

typedef struct {
    Name *p;
    int64_t len;
    int64_t cap;
} NameList;

typedef struct {
    int64_t *p;
    int64_t len;
} I64Slice;

typedef struct {
    uint8_t *p;
    int64_t len;
} U8Slice;

typedef struct {
    NameList rows;
    I64Slice heads;
    int64_t lookups;
    int64_t hits;
} Names;

typedef struct {
    uint8_t *base;
    int64_t cap;
    int64_t used;
} Arena;

static inline int64_t chk_u64_to_i64(uint64_t x) {
    if (x > (uint64_t)INT64_MAX) stop_now();
    return (int64_t)x;
}

static inline uint64_t chk_i64_to_u64(int64_t x) {
    if (x < 0) stop_now();
    return (uint64_t)x;
}

static inline uint8_t chk_i64_to_u8(int64_t x) {
    if (x < 0 || x > 255) stop_now();
    return (uint8_t)x;
}

static inline int64_t align_up(int64_t x, int64_t a) {
    int64_t rem = x % a;
    return rem == 0 ? x : x + (a - rem);
}

static void ensure_region(void) {
    if (chd_region != NULL) return;
    int flags = MAP_PRIVATE;
#if defined(MAP_ANONYMOUS)
    flags |= MAP_ANONYMOUS;
#elif defined(MAP_ANON)
    flags |= MAP_ANON;
#else
#error "anonymous mmap flag (MAP_ANONYMOUS or MAP_ANON) is not defined"
#endif
#ifdef MAP_NORESERVE
    flags |= MAP_NORESERVE;
#endif
    void *p = mmap(NULL, CHD_ARENA_REGION, PROT_READ | PROT_WRITE, flags, -1, 0);
    if (p == MAP_FAILED) _Exit(104);
    chd_region = (uint8_t *)p;
}

static inline U8Slice alloc_zeroed_u8(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    int64_t start = align_up(a->used, (int64_t)_Alignof(uint8_t));
    if (start > a->cap || n > (a->cap - start) / (int64_t)sizeof(uint8_t)) stop_now();
    a->used = start + n * (int64_t)sizeof(uint8_t);
    uint8_t *p = a->base + start;
    if (n > 0) memset(p, 0, (size_t)n);
    U8Slice s = {p, n};
    return s;
}

static inline I64Slice alloc_zeroed_i64(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    int64_t start = align_up(a->used, (int64_t)_Alignof(int64_t));
    if (start > a->cap || n > (a->cap - start) / (int64_t)sizeof(int64_t)) stop_now();
    a->used = start + n * (int64_t)sizeof(int64_t);
    int64_t *p = (int64_t *)(a->base + start);
    if (n > 0) memset(p, 0, (size_t)n * sizeof(int64_t));
    I64Slice s = {p, n};
    return s;
}

static inline I64Slice alloc_filled_i64(Arena *a, int64_t n, int64_t v) {
    if (n < 0) stop_now();
    int64_t start = align_up(a->used, (int64_t)_Alignof(int64_t));
    if (start > a->cap || n > (a->cap - start) / (int64_t)sizeof(int64_t)) stop_now();
    a->used = start + n * (int64_t)sizeof(int64_t);
    int64_t *p = (int64_t *)(a->base + start);
    for (int64_t i = 0; i < n; i++) {
        p[i] = v;
    }
    I64Slice s = {p, n};
    return s;
}

static inline NameList alloc_list_name(Arena *a, int64_t n) {
    if (n < 0) stop_now();
    int64_t start = align_up(a->used, (int64_t)_Alignof(Name));
    if (start > a->cap || n > (a->cap - start) / (int64_t)sizeof(Name)) stop_now();
    a->used = start + n * (int64_t)sizeof(Name);
    Name *p = (Name *)(a->base + start);
    NameList l = {p, 0, n};
    return l;
}

static inline void list_append_name(NameList *l, Name v) {
    if (l->len == l->cap) stop_now();
    l->p[l->len] = v;
    l->len += 1;
}

static uint64_t hash_bytes(U8Slice text, int64_t start, int64_t length) {
    uint64_t h = 14695981039346656037ULL;
    for (int64_t k = 0; k < length; k++) {
        int64_t idx = chk_add_i64(start, k);
        h = (h ^ (uint64_t)text.p[chk_idx(idx, text.len)]) * 1099511628211ULL;
    }
    return h;
}

static int bytes_equal(U8Slice text, int64_t a, int64_t b, int64_t length) {
    for (int64_t k = 0; k < length; k++) {
        int64_t ia = chk_add_i64(a, k);
        int64_t ib = chk_add_i64(b, k);
        if (text.p[chk_idx(ia, text.len)] != text.p[chk_idx(ib, text.len)]) {
            return 0;
        }
    }
    return 1;
}

static int64_t intern(Names *names, U8Slice text, int64_t start, int64_t length, uint64_t mask) {
    names->lookups = chk_add_i64(names->lookups, 1);
    if (chd_used + COST_HASH_BYTES > CHD_BUDGET) stop_now();
    chd_used += COST_HASH_BYTES;
    uint64_t h = hash_bytes(text, start, length);
    chd_used -= COST_HASH_BYTES;
    int64_t bucket = chk_u64_to_i64(h & mask);
    int64_t cur = names->heads.p[chk_idx(bucket, names->heads.len)];
    while (cur >= 0) {
        Name row = names->rows.p[chk_idx(cur, names->rows.len)];
        if (row.hash == h && row.length == length) {
            if (chd_used + COST_BYTES_EQUAL > CHD_BUDGET) stop_now();
            chd_used += COST_BYTES_EQUAL;
            int eq = bytes_equal(text, row.start, start, length);
            chd_used -= COST_BYTES_EQUAL;
            if (eq) {
                int64_t ci = chk_idx(cur, names->rows.len);
                names->rows.p[ci].uses = chk_add_i64(names->rows.p[ci].uses, 1);
                names->hits = chk_add_i64(names->hits, 1);
                return cur;
            }
        }
        cur = row.next;
    }
    int64_t idx = names->rows.len;
    int64_t head = names->heads.p[chk_idx(bucket, names->heads.len)];
    Name entry = {start, length, h, head, 1, 0};
    list_append_name(&names->rows, entry);
    names->heads.p[chk_idx(bucket, names->heads.len)] = idx;
    return idx;
}

static void score_rows(Names *names, int64_t salt) {
    int64_t n = names->rows.len;
    for (int64_t i = 0; i < n; i++) {
        int64_t u = names->rows.p[chk_idx(i, names->rows.len)].uses;
        int64_t l = names->rows.p[chk_idx(i, names->rows.len)].length;
        int64_t h_low = (int64_t)(names->rows.p[chk_idx(i, names->rows.len)].hash & 255ULL);
        int64_t r = chk_add_i64(chk_add_i64(chk_mul_i64(u, 3), l), chk_add_i64(h_low, salt) % 17);
        names->rows.p[chk_idx(i, names->rows.len)].rank = r;
        names->rows.p[chk_idx(i, names->rows.len)].uses = chk_add_i64(u, i % 3);
    }
}

static void adjust_rows(Names *names, int64_t salt) {
    int64_t n = names->rows.len;
    for (int64_t i = 0; i < n; i++) {
        int64_t r = names->rows.p[chk_idx(i, names->rows.len)].rank;
        int64_t u = names->rows.p[chk_idx(i, names->rows.len)].uses;
        names->rows.p[chk_idx(i, names->rows.len)].rank =
            chk_add_i64(chk_add_i64(r, chk_mul_i64(u, 2)), salt % 13);
        if (r % 2 == 0) {
            names->rows.p[chk_idx(i, names->rows.len)].uses = chk_add_i64(u, 1);
        }
    }
}

static uint64_t walk_buckets(const Names *names) {
    uint64_t digest = 0;
    int64_t nb = names->heads.len;
    for (int64_t b = 0; b < nb; b++) {
        int64_t cur = names->heads.p[chk_idx(b, names->heads.len)];
        int64_t depth = 0;
        while (cur >= 0) {
            Name row = names->rows.p[chk_idx(cur, names->rows.len)];
            depth = chk_add_i64(depth, 1);
            uint64_t term = (row.hash ^ chk_i64_to_u64(row.rank)) * chk_i64_to_u64(chk_add_i64(row.uses, depth));
            digest = digest * 131ULL + (term ^ (uint64_t)(b + 1));
            cur = row.next;
        }
    }
    digest = digest * 131ULL + chk_i64_to_u64(names->lookups);
    digest = digest * 131ULL + chk_i64_to_u64(names->hits);
    return digest;
}

static void *bench_main(void *arg) {
    (void)arg;
    chd_used = COST_MAIN;
    int64_t unique_count = (COUNT + 3) / 4;
    int64_t buckets = 8;
    while (buckets < unique_count / 2) {
        buckets = chk_mul_i64(buckets, 2);
    }
    uint64_t mask = chk_i64_to_u64(chk_sub_i64(buckets, 1));
    int64_t input_cap = COUNT * 29 + 1024;
    int64_t frame_cap = unique_count * 48 + buckets * 8 + 1024;
    int64_t bias = clock_ns() < 0 ? 1 : 0;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    uint64_t total = 0;

    if (input_cap < 0 || input_cap > CHD_ARENA_BUDGET - chd_open) stop_now();
    ensure_region();
    int64_t in_saved_open = chd_open;
    int64_t in_saved_top = chd_top;
    int64_t in_aligned_top = align_up(chd_top, 8);
    Arena input_mem = {chd_region + in_aligned_top, input_cap, 0};
    chd_open = in_saved_open + input_cap;
    chd_top = in_aligned_top + input_cap;

    U8Slice text = alloc_zeroed_u8(&input_mem, COUNT * 13);
    I64Slice starts = alloc_zeroed_i64(&input_mem, COUNT);
    I64Slice lengths = alloc_zeroed_i64(&input_mem, COUNT);
    int64_t pos = 0;
    int64_t rng = 987654321 + bias;
    for (int64_t i = 0; i < COUNT; i++) {
        int64_t id = 0;
        if (i % 4 == 0) {
            id = i / 4;
        } else {
            rng = chk_add_i64(chk_mul_i64(rng, 1103515245), 12345) % 2147483647;
            int64_t seen = i / 4 + 1;
            id = chk_rem_i64(rng, seen);
        }
        int64_t wlen = 6 + (chk_add_i64(chk_mul_i64(id, 7), bias) % 7);
        starts.p[chk_idx(i, starts.len)] = pos;
        lengths.p[chk_idx(i, lengths.len)] = wlen;
        int64_t v = id;
        for (int64_t k = 0; k < 5; k++) {
            text.p[chk_idx(chk_add_i64(pos, k), text.len)] = chk_i64_to_u8(97 + (v % 26));
            v = v / 26;
        }
        for (int64_t k = 5; k < wlen; k++) {
            text.p[chk_idx(chk_add_i64(pos, k), text.len)] =
                chk_i64_to_u8(97 + (chk_add_i64(chk_add_i64(chk_mul_i64(id, 13), chk_mul_i64(k, 7)), bias) % 26));
        }
        text.p[chk_idx(chk_add_i64(pos, wlen), text.len)] = ' ';
        pos = chk_add_i64(pos, chk_add_i64(wlen, 1));
    }

    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t salt = (frame % 97) + 1 + bias;
        int64_t t0 = clock_ns();
        if (frame_cap < 0 || frame_cap > CHD_ARENA_BUDGET - chd_open) stop_now();
        ensure_region();
        int64_t fr_saved_open = chd_open;
        int64_t fr_saved_top = chd_top;
        int64_t fr_aligned_top = align_up(chd_top, 8);
        Arena frame_mem = {chd_region + fr_aligned_top, frame_cap, 0};
        chd_open = fr_saved_open + frame_cap;
        chd_top = fr_aligned_top + frame_cap;

        Names names;
        names.rows = alloc_list_name(&frame_mem, unique_count);
        names.heads = alloc_filled_i64(&frame_mem, buckets, -1);
        names.lookups = 0;
        names.hits = 0;

        uint64_t row_sum = 0;
        for (int64_t i = 0; i < COUNT; i++) {
            int64_t st = starts.p[chk_idx(i, starts.len)];
            int64_t ln = lengths.p[chk_idx(i, lengths.len)];
            if (chd_used + COST_INTERN > CHD_BUDGET) stop_now();
            chd_used += COST_INTERN;
            int64_t idx = intern(&names, text, st, ln, mask);
            chd_used -= COST_INTERN;
            row_sum += chk_i64_to_u64(idx);
        }
        if (chd_used + COST_SCORE_ROWS > CHD_BUDGET) stop_now();
        chd_used += COST_SCORE_ROWS;
        score_rows(&names, salt);
        chd_used -= COST_SCORE_ROWS;

        if (chd_used + COST_ADJUST_ROWS > CHD_BUDGET) stop_now();
        chd_used += COST_ADJUST_ROWS;
        adjust_rows(&names, salt);
        chd_used -= COST_ADJUST_ROWS;

        if (chd_used + COST_WALK_BUCKETS > CHD_BUDGET) stop_now();
        chd_used += COST_WALK_BUCKETS;
        uint64_t digest = walk_buckets(&names);
        chd_used -= COST_WALK_BUCKETS;

        total = total * 131ULL + (digest ^ row_sum);

        chd_open = fr_saved_open;
        chd_top = fr_saved_top;
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[chk_idx(frame - WARMUP_FRAMES, MEASURED_FRAMES)] = chk_sub_i64(t1, t0);
        }
    }

    chd_open = in_saved_open;
    chd_top = in_saved_top;

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[frame]);
    }
    printf("%" PRIu64 "\n", total);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
