#define _DEFAULT_SOURCE
#define _DARWIN_C_SOURCE
#include "common.h"
#include <sys/mman.h>

#define COUNT 160000
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

#define CHD_ARENA_REGION ((size_t)(1073741824ULL + 24ULL * 1024ULL * 1024ULL))

static uint8_t *arena_region = NULL;
static int64_t arena_top = 0;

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

static inline int64_t align_up(int64_t x, int64_t a) {
    int64_t rem = x % a;
    return rem == 0 ? x : x + (a - rem);
}

static void ensure_region(void) {
    if (arena_region != NULL) return;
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
    arena_region = (uint8_t *)p;
}

static inline U8Slice alloc_zeroed_u8(Arena *a, int64_t n) {
    int64_t start = align_up(a->used, (int64_t)_Alignof(uint8_t));
    a->used = start + n * (int64_t)sizeof(uint8_t);
    uint8_t *p = a->base + start;
    if (n > 0) memset(p, 0, (size_t)n);
    U8Slice s = {p, n};
    return s;
}

static inline I64Slice alloc_zeroed_i64(Arena *a, int64_t n) {
    int64_t start = align_up(a->used, (int64_t)_Alignof(int64_t));
    a->used = start + n * (int64_t)sizeof(int64_t);
    int64_t *p = (int64_t *)(a->base + start);
    if (n > 0) memset(p, 0, (size_t)n * sizeof(int64_t));
    I64Slice s = {p, n};
    return s;
}

static inline I64Slice alloc_filled_i64(Arena *a, int64_t n, int64_t v) {
    int64_t start = align_up(a->used, (int64_t)_Alignof(int64_t));
    a->used = start + n * (int64_t)sizeof(int64_t);
    int64_t *p = (int64_t *)(a->base + start);
    for (int64_t i = 0; i < n; i++) {
        p[i] = v;
    }
    I64Slice s = {p, n};
    return s;
}

static inline NameList alloc_list_name(Arena *a, int64_t n) {
    int64_t start = align_up(a->used, (int64_t)_Alignof(Name));
    a->used = start + n * (int64_t)sizeof(Name);
    Name *p = (Name *)(a->base + start);
    NameList l = {p, 0, n};
    return l;
}

static inline void list_append_name(NameList *l, Name v) {
    l->p[l->len] = v;
    l->len += 1;
}

static uint64_t hash_bytes(U8Slice text, int64_t start, int64_t length) {
    uint64_t h = 14695981039346656037ULL;
    for (int64_t k = 0; k < length; k++) {
        h = (h ^ (uint64_t)text.p[start + k]) * 1099511628211ULL;
    }
    return h;
}

static int bytes_equal(U8Slice text, int64_t a, int64_t b, int64_t length) {
    for (int64_t k = 0; k < length; k++) {
        if (text.p[a + k] != text.p[b + k]) {
            return 0;
        }
    }
    return 1;
}

static int64_t intern(Names *names, U8Slice text, int64_t start, int64_t length, uint64_t mask) {
    names->lookups += 1;
    uint64_t h = hash_bytes(text, start, length);
    int64_t bucket = (int64_t)(h & mask);
    int64_t cur = names->heads.p[bucket];
    while (cur >= 0) {
        Name row = names->rows.p[cur];
        if (row.hash == h && row.length == length) {
            if (bytes_equal(text, row.start, start, length)) {
                names->rows.p[cur].uses += 1;
                names->hits += 1;
                return cur;
            }
        }
        cur = row.next;
    }
    int64_t idx = names->rows.len;
    int64_t head = names->heads.p[bucket];
    Name entry = {start, length, h, head, 1, 0};
    list_append_name(&names->rows, entry);
    names->heads.p[bucket] = idx;
    return idx;
}

static void score_rows(Names *names, int64_t salt) {
    int64_t n = names->rows.len;
    for (int64_t i = 0; i < n; i++) {
        int64_t u = names->rows.p[i].uses;
        int64_t l = names->rows.p[i].length;
        int64_t h_low = (int64_t)(names->rows.p[i].hash & 255ULL);
        names->rows.p[i].rank = u * 3 + l + ((h_low + salt) % 17);
        names->rows.p[i].uses = u + (i % 3);
    }
}

static void adjust_rows(Names *names, int64_t salt) {
    int64_t n = names->rows.len;
    for (int64_t i = 0; i < n; i++) {
        int64_t r = names->rows.p[i].rank;
        int64_t u = names->rows.p[i].uses;
        names->rows.p[i].rank = r + u * 2 + (salt % 13);
        if (r % 2 == 0) {
            names->rows.p[i].uses = u + 1;
        }
    }
}

static uint64_t walk_buckets(const Names *names) {
    uint64_t digest = 0;
    int64_t nb = names->heads.len;
    for (int64_t b = 0; b < nb; b++) {
        int64_t cur = names->heads.p[b];
        int64_t depth = 0;
        while (cur >= 0) {
            Name row = names->rows.p[cur];
            depth += 1;
            uint64_t term = (row.hash ^ (uint64_t)row.rank) * (uint64_t)(row.uses + depth);
            digest = digest * 131ULL + (term ^ (uint64_t)(b + 1));
            cur = row.next;
        }
    }
    digest = digest * 131ULL + (uint64_t)names->lookups;
    digest = digest * 131ULL + (uint64_t)names->hits;
    return digest;
}

static void *bench_main(void *arg) {
    (void)arg;
    int64_t unique_count = (COUNT + 3) / 4;
    int64_t buckets = 8;
    while (buckets < unique_count / 2) {
        buckets *= 2;
    }
    uint64_t mask = (uint64_t)(buckets - 1);
    int64_t input_cap = COUNT * 29 + 1024;
    int64_t frame_cap = unique_count * 48 + buckets * 8 + 1024;
    int64_t bias = clock_ns() < 0 ? 1 : 0;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    uint64_t total = 0;

    ensure_region();
    int64_t in_saved_top = arena_top;
    int64_t in_aligned_top = align_up(arena_top, 8);
    Arena input_mem = {arena_region + in_aligned_top, input_cap, 0};
    arena_top = in_aligned_top + input_cap;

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
            rng = (rng * 1103515245 + 12345) % 2147483647;
            int64_t seen = i / 4 + 1;
            id = rng % seen;
        }
        int64_t wlen = 6 + ((id * 7 + bias) % 7);
        starts.p[i] = pos;
        lengths.p[i] = wlen;
        int64_t v = id;
        for (int64_t k = 0; k < 5; k++) {
            text.p[pos + k] = (uint8_t)(97 + (v % 26));
            v = v / 26;
        }
        for (int64_t k = 5; k < wlen; k++) {
            text.p[pos + k] = (uint8_t)(97 + ((id * 13 + k * 7 + bias) % 26));
        }
        text.p[pos + wlen] = ' ';
        pos += wlen + 1;
    }

    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t salt = (frame % 97) + 1 + bias;
        int64_t t0 = clock_ns();
        ensure_region();
        int64_t fr_saved_top = arena_top;
        int64_t fr_aligned_top = align_up(arena_top, 8);
        Arena frame_mem = {arena_region + fr_aligned_top, frame_cap, 0};
        arena_top = fr_aligned_top + frame_cap;

        Names names;
        names.rows = alloc_list_name(&frame_mem, unique_count);
        names.heads = alloc_filled_i64(&frame_mem, buckets, -1);
        names.lookups = 0;
        names.hits = 0;

        uint64_t row_sum = 0;
        for (int64_t i = 0; i < COUNT; i++) {
            int64_t idx = intern(&names, text, starts.p[i], lengths.p[i], mask);
            row_sum += (uint64_t)idx;
        }
        score_rows(&names, salt);
        adjust_rows(&names, salt);
        uint64_t digest = walk_buckets(&names);
        total = total * 131ULL + (digest ^ row_sum);

        arena_top = fr_saved_top;
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[frame - WARMUP_FRAMES] = t1 - t0;
        }
    }

    arena_top = in_saved_top;

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[frame]);
    }
    printf("%" PRIu64 "\n", total);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
