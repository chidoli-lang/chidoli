#include <setjmp.h>
static atomic_flag chd_busy = ATOMIC_FLAG_INIT;
static bool chd_started;
static alignas(16) unsigned char chd_empty[16];
static uint8_t *chd_work;
static int64_t chd_work_size;
// Keep _setjmp performance independent of the surrounding globals' layout.
static alignas(128) jmp_buf chd_export_jump;
static int32_t chd_export_status;

static _Noreturn void chd_abort_export(int32_t status) {
    /* CHD_ABANDON_ATTEMPT */
    chd_export_status = status;
    _longjmp(chd_export_jump, 1);
}

static bool chd_lock(void) {
    return !atomic_flag_test_and_set_explicit(&chd_busy, memory_order_acquire);
}

static int32_t chd_unlock(int32_t status) {
    atomic_flag_clear_explicit(&chd_busy, memory_order_release);
    return status;
}

// A type's private token identifies its library as well as its type.
// The head is compatible across translation units, even of other libraries.
struct chd_world_head {
    uintptr_t type, address;
    uint64_t bytes, open;
};
_Static_assert(sizeof(struct chd_world_head) == 32, "world head layout");

typedef struct { uintptr_t start, end; bool writable; } chd_range;

// Inline even at the low library threshold so the checks see constant bounds.
static inline __attribute__((always_inline)) int32_t chd_check_range(
        chd_range *out, const void *p, int64_t count,
        uintptr_t size, uintptr_t minimum, uintptr_t alignment, bool writable) {
    uintptr_t start = (uintptr_t)p;
    if (count < 0 || (uint64_t)count > CHD_ARENA_BUDGET / size)
        return -4;
    uintptr_t bytes = (uintptr_t)count * size;
    if (bytes < minimum || bytes > UINTPTR_MAX - start)
        return -4;
    if ((start == 0 && bytes != 0) || start % alignment != 0)
        return -3;
    *out = (chd_range){start, start + bytes, writable};
    return 0;
}

__attribute__((unused))
static inline __attribute__((always_inline)) bool chd_check_world(
        chd_range *range, const struct chd_world_head *head,
        const void *type) {
    if (head->open != 1 || head->type != (uintptr_t)type || head->address != range->start)
        return false;
    uint64_t bytes = head->bytes;
    if (bytes < range->end - range->start || bytes > CHD_ARENA_BUDGET ||
        bytes > UINTPTR_MAX - range->start)
        return false;
    range->end = range->start + bytes;
    return true;
}

__attribute__((unused))
static inline __attribute__((always_inline)) bool chd_disjoint(const chd_range *ranges, size_t count) {
    for (size_t i = 0; i < count; ++i) {
        chd_range a = ranges[i];
        if (a.start == a.end) continue;
        for (size_t j = 0; j < i; ++j) {
            chd_range b = ranges[j];
            if ((a.writable || b.writable) && b.start < b.end &&
                a.start < b.end && b.start < a.end)
                return false;
        }
    }
    return true;
}

static int chd_decimal_point(char *text, int length) {
    // %g has ASCII digits, an optional sign and exponent, and a locale
    // separator between digits. The separator can occupy several bytes.
    char *point = text + (text[0] == '-');
    while (*point >= '0' && *point <= '9') ++point;
    if (*point == '\n' || (*point == 'e' && (point[1] == '+' || point[1] == '-')))
        return length;
    char *digits = point;
    while (digits != text + length && (*digits < '0' || *digits > '9')) ++digits;
    if (*point == '.' && digits == point + 1) return length;
    *point++ = '.';
    memmove(point, digits, (size_t)(text + length - digits));
    return length - (int)(digits - point);
}
/* CHD_LIBRARY_START */

int32_t chd_library_start(void *memory, int64_t length, int64_t stack) {
    if (!chd_lock()) return -1;
    chd_range range;
    int32_t status = chd_check_range(&range, memory, length, 1, 0, 16, true);
    if (status != 0) return chd_unlock(status);
    if (stack < CHD_LIBRARY_RESERVE + 4 * CHD_EXPORT_COST) return chd_unlock(-8);
    if (!chd_started) chd_init_globals();
    chd_work = memory != NULL ? memory : chd_empty;
    chd_work_size = length;
    chd_budget = (uint64_t)(stack - CHD_LIBRARY_RESERVE) / 4;
    if (chd_budget > CHD_STACK_LIMIT) chd_budget = CHD_STACK_LIMIT;
    chd_started = true;
    return chd_unlock(0);
}
