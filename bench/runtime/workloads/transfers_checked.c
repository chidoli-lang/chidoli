#define _DEFAULT_SOURCE
#define _DARWIN_C_SOURCE
#include "common.h"
#include <sys/mman.h>

#define ACCOUNTS 1024
#define MAX_BALANCE 1800
#define COUNT 16384
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

#define CHD_BUDGET ((int64_t)67108864)
#define COST_MAIN ((int64_t)(1956 + 16 * MEASURED_FRAMES))
#define COST_RUN_ORDERS ((int64_t)664)
#define COST_RUN_DAY ((int64_t)465)
#define COST_NOTE ((int64_t)320)
#define COST_DEPOSIT ((int64_t)441)
#define COST_LIMIT_OF ((int64_t)377)
#define COST_CHECK_AMOUNT ((int64_t)361)
#define COST_MIX ((int64_t)320)

#define CHD_ARENA_BUDGET ((int64_t)1073741824)
#define CHD_ARENA_REGION ((size_t)(1073741824ULL + 24ULL * 1024ULL * 1024ULL))

static uint8_t *chd_region = NULL;
static int64_t chd_used = 0;
static int64_t chd_open = 0;
static int64_t chd_top = 0;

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

static inline OrderSlice alloc_filled_order(Arena *a, int64_t n, Order v) {
    if (n < 0) stop_now();
    int64_t start = align_up(a->used, (int64_t)_Alignof(Order));
    if (start > a->cap || n > (a->cap - start) / (int64_t)sizeof(Order)) stop_now();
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
        Result err = {0, chk_sub_i64(amount, most)};
        return err;
    }
    Result ok = {1, 0};
    return ok;
}

static Option limit_of(const Bank *bank, int64_t i) {
    int64_t limit = bank->limits.p[chk_idx(i, bank->limits.len)];
    if (limit < 0) {
        Option none = {0, 0};
        return none;
    }
    Option some = {1, limit};
    return some;
}

static Result deposit(Bank *bank, int64_t i, int64_t amount) {
    int64_t sum = chk_add_i64(bank->balances.p[chk_idx(i, bank->balances.len)], amount);
    if (sum > MAX_BALANCE) {
        Result err = {0, chk_sub_i64(sum, MAX_BALANCE)};
        return err;
    }
    bank->balances.p[chk_idx(i, bank->balances.len)] = sum;
    Result ok = {1, sum};
    return ok;
}

static int64_t note(Bank *bank, int64_t i) {
    int64_t *p = &bank->seen.p[chk_idx(i, bank->seen.len)];
    *p = chk_add_i64(*p, 1);
    return bank->seen.p[chk_idx(i, bank->seen.len)];
}

static Result run_orders(Bank *bank, OrderSlice orders, int64_t *at) {
    for (int64_t i = *at; i < orders.len; i++) {
        *at = i + 1;
        Order order = orders.p[chk_idx(i, orders.len)];
        if (chd_used + COST_NOTE > CHD_BUDGET) stop_now();
        chd_used += COST_NOTE;
        (void)note(bank, order.from);
        chd_used -= COST_NOTE;
        int64_t balance = bank->balances.p[chk_idx(order.from, bank->balances.len)];
        Result r;
        if (chd_used + COST_CHECK_AMOUNT > CHD_BUDGET) stop_now();
        chd_used += COST_CHECK_AMOUNT;
        r = check_amount(order.amount, balance);
        chd_used -= COST_CHECK_AMOUNT;
        if (!r.ok) return r;
        Option limit;
        if (chd_used + COST_LIMIT_OF > CHD_BUDGET) stop_now();
        chd_used += COST_LIMIT_OF;
        limit = limit_of(bank, order.from);
        chd_used -= COST_LIMIT_OF;
        if (limit.some) {
            if (chd_used + COST_CHECK_AMOUNT > CHD_BUDGET) stop_now();
            chd_used += COST_CHECK_AMOUNT;
            r = check_amount(order.amount, limit.v);
            chd_used -= COST_CHECK_AMOUNT;
            if (!r.ok) return r;
        }
        if (chd_used + COST_DEPOSIT > CHD_BUDGET) stop_now();
        chd_used += COST_DEPOSIT;
        r = deposit(bank, order.to, order.amount);
        chd_used -= COST_DEPOSIT;
        if (!r.ok) return r;
        int64_t *p = &bank->balances.p[chk_idx(order.from, bank->balances.len)];
        *p = chk_sub_i64(*p, order.amount);
    }
    Result ok = {1, 0};
    return ok;
}

static int64_t run_day(Bank *bank, OrderSlice orders) {
    int64_t digest = 0;
    int64_t at = 0;
    while (at < orders.len) {
        Result r;
        if (chd_used + COST_RUN_ORDERS > CHD_BUDGET) stop_now();
        chd_used += COST_RUN_ORDERS;
        r = run_orders(bank, orders, &at);
        chd_used -= COST_RUN_ORDERS;
        if (r.ok) {
            digest = chk_add_i64(digest, 1);
        } else {
            bank->refused = chk_add_i64(bank->refused, 1);
            digest = chk_add_i64(digest, (at ^ r.v));
        }
    }
    return digest;
}

static int64_t mix(int64_t h, int64_t v) {
    return (int64_t)(((uint64_t)h + (uint64_t)v) * 6364136223846793005ULL);
}

static void *bench_main(void *arg) {
    (void)arg;
    chd_used = COST_MAIN;
    int64_t bias = clock_ns() < 0 ? 1 : 0;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));
    int64_t checksum = 0;

    int64_t cap = (int64_t)COUNT * 48 + ACCOUNTS * 24 + 1024;
    if (cap < 0 || cap > CHD_ARENA_BUDGET - chd_open) stop_now();
    ensure_region();
    int64_t saved_open = chd_open;
    int64_t saved_top = chd_top;
    Arena storage = {chd_region + align_up(chd_top, 8), cap, 0};
    chd_open = saved_open + cap;
    chd_top = align_up(chd_top, 8) + cap;

    Bank bank;
    bank.balances = alloc_filled_i64(&storage, ACCOUNTS, 1000);
    bank.limits = alloc_zeroed_i64(&storage, ACCOUNTS);
    bank.seen = alloc_zeroed_i64(&storage, ACCOUNTS);
    bank.refused = 0;
    for (int64_t i = 0; i < ACCOUNTS; i++) {
        bank.limits.p[chk_idx(i, bank.limits.len)] = 120 + (i * 37 + bias) % 200;
        if (i % 8 == 7) bank.limits.p[chk_idx(i, bank.limits.len)] = -1;
    }
    Order zero = {0, 0, 0};
    OrderSlice orders = alloc_filled_order(&storage, COUNT, zero);
    OrderSlice returns = alloc_filled_order(&storage, COUNT, zero);
    int64_t rng = 987654321 + bias;
    for (int64_t i = 0; i < COUNT; i++) {
        rng = chk_add_i64(chk_mul_i64(rng, 1103515245), 12345) % 2147483647;
        int64_t from = rng % ACCOUNTS;
        rng = chk_add_i64(chk_mul_i64(rng, 1103515245), 12345) % 2147483647;
        int64_t to = rng % ACCOUNTS;
        rng = chk_add_i64(chk_mul_i64(rng, 1103515245), 12345) % 2147483647;
        int64_t amount = 1 + rng % 130;
        Order there = {from, to, amount};
        Order back = {to, from, amount};
        orders.p[chk_idx(i, orders.len)] = there;
        returns.p[chk_idx(i, returns.len)] = back;
    }

    int64_t digest = 0;
    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t t0 = clock_ns();
        int64_t d = 0;
        if (frame % 2 == 0) {
            if (chd_used + COST_RUN_DAY > CHD_BUDGET) stop_now();
            chd_used += COST_RUN_DAY;
            d = run_day(&bank, orders);
            chd_used -= COST_RUN_DAY;
        } else {
            if (chd_used + COST_RUN_DAY > CHD_BUDGET) stop_now();
            chd_used += COST_RUN_DAY;
            d = run_day(&bank, returns);
            chd_used -= COST_RUN_DAY;
        }
        int64_t t1 = clock_ns();
        if (chd_used + COST_MIX > CHD_BUDGET) stop_now();
        chd_used += COST_MIX;
        digest = mix(digest, d);
        chd_used -= COST_MIX;
        if (frame >= WARMUP_FRAMES) {
            times[chk_idx(frame - WARMUP_FRAMES, MEASURED_FRAMES)] = chk_sub_i64(t1, t0);
        }
    }

    int64_t h;
    if (chd_used + COST_MIX > CHD_BUDGET) stop_now();
    chd_used += COST_MIX;
    h = mix(digest, bank.refused);
    chd_used -= COST_MIX;
    for (int64_t i = 0; i < ACCOUNTS; i++) {
        if (chd_used + COST_MIX > CHD_BUDGET) stop_now();
        chd_used += COST_MIX;
        h = mix(h, bank.balances.p[chk_idx(i, bank.balances.len)]);
        chd_used -= COST_MIX;
        if (chd_used + COST_MIX > CHD_BUDGET) stop_now();
        chd_used += COST_MIX;
        h = mix(h, bank.seen.p[chk_idx(i, bank.seen.len)]);
        chd_used -= COST_MIX;
    }
    checksum = h;
    chd_open = saved_open;
    chd_top = saved_top;

    for (int64_t frame = 0; frame < MEASURED_FRAMES; frame++) {
        printf("%" PRId64 "\n", times[frame]);
    }
    printf("%" PRId64 "\n", checksum);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
