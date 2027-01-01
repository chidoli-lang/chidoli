#define _DEFAULT_SOURCE
#define _DARWIN_C_SOURCE
#include "common.h"
#include <sys/mman.h>

#define ACCOUNTS 1024
#define MAX_BALANCE 1800
#define COUNT 16384
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

#define CHD_ARENA_REGION ((size_t)(1073741824ULL + 24ULL * 1024ULL * 1024ULL))

static uint8_t *arena_region = NULL;
static int64_t arena_top = 0;

typedef struct {
    int64_t from;
    int64_t to;
    int64_t amount;
} Order;

typedef struct {
    Order *p;
    int64_t len;
} OrderSlice;

typedef struct {
    int64_t *p;
    int64_t len;
} I64Slice;

typedef struct {
    I64Slice balances;
    I64Slice limits;
    I64Slice seen;
    int64_t refused;
} Bank;

/* ok 0 is Err with the error in v. */
typedef struct {
    uint32_t ok;
    int64_t v;
} Result;

typedef struct {
    uint32_t some;
    int64_t v;
} Option;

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

static inline OrderSlice alloc_filled_order(Arena *a, int64_t n, Order v) {
    int64_t start = align_up(a->used, (int64_t)_Alignof(Order));
    a->used = start + n * (int64_t)sizeof(Order);
    Order *p = (Order *)(a->base + start);
    for (int64_t i = 0; i < n; i++) {
        p[i] = v;
    }
    OrderSlice s = {p, n};
    return s;
}

static Result check_amount(int64_t amount, int64_t most) {
    if (amount > most) {
        Result err = {0, amount - most};
        return err;
    }
    Result ok = {1, 0};
    return ok;
}

static Option limit_of(const Bank *bank, int64_t i) {
    int64_t limit = bank->limits.p[i];
    if (limit < 0) {
        Option none = {0, 0};
        return none;
    }
    Option some = {1, limit};
    return some;
}

static Result deposit(Bank *bank, int64_t i, int64_t amount) {
    int64_t sum = bank->balances.p[i] + amount;
    if (sum > MAX_BALANCE) {
        Result err = {0, sum - MAX_BALANCE};
        return err;
    }
    bank->balances.p[i] = sum;
    Result ok = {1, sum};
    return ok;
}

static int64_t note(Bank *bank, int64_t i) {
    bank->seen.p[i] += 1;
    return bank->seen.p[i];
}

static Result run_orders(Bank *bank, OrderSlice orders, int64_t *at) {
    for (int64_t i = *at; i < orders.len; i++) {
        *at = i + 1;
        Order order = orders.p[i];
        (void)note(bank, order.from);
        int64_t balance = bank->balances.p[order.from];
        Result r;
        r = check_amount(order.amount, balance);
        if (!r.ok) return r;
        Option limit;
        limit = limit_of(bank, order.from);
        if (limit.some) {
            r = check_amount(order.amount, limit.v);
            if (!r.ok) return r;
        }
        r = deposit(bank, order.to, order.amount);
        if (!r.ok) return r;
        bank->balances.p[order.from] -= order.amount;
    }
    Result ok = {1, 0};
    return ok;
}

static int64_t run_day(Bank *bank, OrderSlice orders) {
    int64_t digest = 0;
    int64_t at = 0;
    while (at < orders.len) {
        Result r;
        r = run_orders(bank, orders, &at);
        if (r.ok) {
            digest = digest + 1;
        } else {
            bank->refused = bank->refused + 1;
            digest = digest + (at ^ r.v);
        }
    }
    return digest;
}

static inline int64_t mix(int64_t h, int64_t v) {
    return (int64_t)(((uint64_t)h + (uint64_t)v) * 6364136223846793005ULL);
}

static void *bench_main(void *arg) {
    (void)arg;
    int64_t bias = clock_ns() < 0 ? 1 : 0;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    int64_t checksum = 0;

    int64_t cap = (int64_t)COUNT * 48 + ACCOUNTS * 24 + 1024;
    ensure_region();
    Arena storage = {arena_region + align_up(arena_top, 8), cap, 0};

    Bank bank;
    bank.balances = alloc_filled_i64(&storage, ACCOUNTS, 1000);
    bank.limits = alloc_zeroed_i64(&storage, ACCOUNTS);
    bank.seen = alloc_zeroed_i64(&storage, ACCOUNTS);
    bank.refused = 0;
    for (int64_t i = 0; i < ACCOUNTS; i++) {
        bank.limits.p[i] = 120 + (i * 37 + bias) % 200;
        if (i % 8 == 7) bank.limits.p[i] = -1;
    }
    Order zero = {0, 0, 0};
    OrderSlice orders = alloc_filled_order(&storage, COUNT, zero);
    OrderSlice returns = alloc_filled_order(&storage, COUNT, zero);
    int64_t rng = 987654321 + bias;
    for (int64_t i = 0; i < COUNT; i++) {
        rng = (rng * 1103515245 + 12345) % 2147483647;
        int64_t from = rng % ACCOUNTS;
        rng = (rng * 1103515245 + 12345) % 2147483647;
        int64_t to = rng % ACCOUNTS;
        rng = (rng * 1103515245 + 12345) % 2147483647;
        int64_t amount = 1 + rng % 130;
        Order there = {from, to, amount};
        Order back = {to, from, amount};
        orders.p[i] = there;
        returns.p[i] = back;
    }

    int64_t digest = 0;
    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t t0 = clock_ns();
        int64_t d = 0;
        if (frame % 2 == 0) {
            d = run_day(&bank, orders);
        } else {
            d = run_day(&bank, returns);
        }
        int64_t t1 = clock_ns();
        digest = mix(digest, d);
        if (frame >= WARMUP_FRAMES) {
            times[frame - WARMUP_FRAMES] = t1 - t0;
        }
    }

    int64_t h;
    h = mix(digest, bank.refused);
    for (int64_t i = 0; i < ACCOUNTS; i++) {
        h = mix(h, bank.balances.p[i]);
        h = mix(h, bank.seen.p[i]);
    }
    checksum = h;

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[frame]);
    }
    printf("%" PRId64 "\n", checksum);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
