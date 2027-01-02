
#define _POSIX_C_SOURCE 200809L
#define _DEFAULT_SOURCE 1
#define _DARWIN_C_SOURCE 1
/* CHD_FEATURE_MACROS_END */
#include <errno.h>
#include <float.h>
#include <inttypes.h>
#include <math.h>
#include <stdalign.h>
#include <stdatomic.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/uio.h>
#include <time.h>
#include <unistd.h>

/* CHD_ENVIRONMENT */
_Static_assert(FLT_EVAL_METHOD == 0, "floating-point expressions use their own precision");

static void chd_write(int chd_fd, const char *chd_text, size_t chd_size) {
    while (chd_size != 0) {
        ssize_t chd_n = write(chd_fd, chd_text, chd_size);
        if (chd_n > 0) {
            chd_text += chd_n;
            chd_size -= (size_t)chd_n;
        } else if (chd_n == 0 || errno != EINTR) {
            if (CHD_WRITE_FAILS) CHD_OUTPUT_FAILURE;
            return;
        }
    }
}

// Prepend a decimal number to the text at end.
static char *chd_stop_decimal(char *end, uint64_t n) {
    do {
        *--end = '0' + n % 10;
        n /= 10;
    } while (n != 0);
    return end;
}

static _Noreturn __attribute__((noinline)) void chd_stop(const char *chd_code,
        int chd_line, int chd_column, const char *chd_message) {
    CHD_STOP_PATH
    char chd_prefix[] = "stop[     ] ";
    memcpy(chd_prefix + 5, chd_code, 5); // All stop codes are R plus four digits.
    char chd_position[2 * 20 + 4]; // Up to 20 characters per number.
    char *chd_end = chd_position + sizeof chd_position;
    char *chd_at = chd_end;
    *--chd_at = ' ';
    *--chd_at = ':';
    chd_at = chd_stop_decimal(chd_at, (uint64_t)chd_column);
    *--chd_at = ':';
    chd_at = chd_stop_decimal(chd_at, (uint64_t)chd_line);
    *--chd_at = ':';
    struct iovec chd_parts[] = {
        {chd_prefix, sizeof chd_prefix - 1},
        {(void *)chd_source, chd_source_size},
        {chd_at, (size_t)(chd_end - chd_at)},
        {(void *)chd_message, strlen(chd_message)},
        {(void *)"\n", 1}
    };
    struct iovec *chd_part = chd_parts;
    struct iovec *chd_last = chd_parts + sizeof chd_parts / sizeof chd_parts[0];
    for (;;) {
        ssize_t chd_n = writev(STDERR_FILENO, chd_part, (int)(chd_last - chd_part));
        if (chd_n < 0 && errno == EINTR) continue;
        if (chd_n <= 0) break;
        size_t chd_written = (size_t)chd_n;
        while (chd_part != chd_last && chd_written >= chd_part->iov_len) {
            chd_written -= chd_part->iov_len;
            ++chd_part;
        }
        if (chd_part == chd_last) break;
        chd_part->iov_base = (char *)chd_part->iov_base + chd_written;
        chd_part->iov_len -= chd_written;
    }
    _Exit(101);
}

static _Noreturn void chd_fail(const char *chd_message) {
    /* CHD_FATAL_FAIL */
    chd_write(STDERR_FILENO, chd_message, strlen(chd_message));
    _Exit(3);
}

_Static_assert(CHD_ARENA_BUDGET <= INT32_MAX, "arena counts fit in int32_t");

static __attribute__((noinline)) chd_arena chd_begin_arena(int64_t chd_cap, int chd_line, int chd_column) {
    if (chd_cap < 0)
        chd_stop("R0501", chd_line, chd_column, "negative arena capacity");
    int64_t chd_start = (chd_top + CHD_ALIGNMENT_MASK) & ~INT64_C(CHD_ALIGNMENT_MASK);
    /* CHD_ARENA_CHECK */
    chd_open += chd_cap;
    chd_top = chd_start + chd_cap;
    return (chd_arena){CHD_ARENA_BASE + chd_start, chd_cap, 0};
}

typedef struct { void *p; uint32_t bytes; } chd_allocation;

// The caller checks the count and supplies a positive size and a type alignment.
// On failure, both the arena and the result are unchanged.
static inline __attribute__((always_inline)) bool chd_try_reserve(chd_arena *a, uint64_t n,
        int64_t size, int64_t align, chd_allocation *block) {
    int64_t start = chd_align_up(a->used, align);
    if (start > a->cap || n > (uint64_t)(a->cap - start) / (uint64_t)size)
        return false;
    // The arena budget bounds the checked byte count.
    int64_t bytes = (int64_t)n * size;
    a->used = start + bytes;
    *block = (chd_allocation){a->base + start, (uint32_t)bytes};
    return true;
}

// Saturate the end on overflow. Subtracting the initial arena offset
// from UINT64_MAX still leaves more than INT64_MAX bytes.
static uint64_t chd_request_end(uint64_t used, uint64_t count, uint64_t size, uint64_t align) {
    if (used > UINT64_MAX - (align - 1))
        return UINT64_MAX;
    uint64_t start = (used + align - 1) & ~(align - 1);
    if (count > (UINT64_MAX - start) / size)
        return UINT64_MAX;
    return start + count * size;
}

static _Noreturn __attribute__((cold)) __attribute__((noinline)) void chd_arena_stop(const chd_arena *a,
        uint64_t end, int line, int column) {
    uint64_t needed = end - (uint64_t)a->used;
    if (needed > INT64_MAX)
        chd_stop("R0503", line, column, "allocation request does not fit in i64");
    static const char prefix[] = "allocation needs ";
    static const char middle[] = " bytes, ";
    static const char suffix[] = " bytes remain";
    char text[sizeof prefix - 1 + 20 + sizeof middle - 1 + 20 + sizeof suffix];
    char *at = text + sizeof text - sizeof suffix;
    memcpy(at, suffix, sizeof suffix);
    at = chd_stop_decimal(at, (uint64_t)(a->cap - a->used));
    at -= sizeof middle - 1;
    memcpy(at, middle, sizeof middle - 1);
    at = chd_stop_decimal(at, needed);
    at -= sizeof prefix - 1;
    memcpy(at, prefix, sizeof prefix - 1);
    chd_stop("R0503", line, column, at);
}

static _Noreturn __attribute__((cold)) __attribute__((noinline)) void chd_reserve_stop(const chd_arena *a,
        uint64_t n, int64_t size, int64_t align, int line, int column) {
    chd_arena_stop(a, chd_request_end(a->used, n, size, align), line, column);
}

static inline __attribute__((always_inline)) chd_allocation chd_reserve(chd_arena *a, uint64_t n,
        int64_t size, int64_t align, int line, int column) {
    chd_allocation block;
    if (!chd_try_reserve(a, n, size, align, &block))
        chd_reserve_stop(a, n, size, align, line, column);
    return block;
}

static __attribute__((noinline)) void *chd_alloc(chd_arena *chd_a, int64_t chd_n,
        int64_t chd_size, int64_t chd_align, int chd_line, int chd_column) {
    if (chd_n < 0)
        chd_stop("R0501", chd_line, chd_column, "negative allocation count");
    return chd_reserve(chd_a, chd_n, chd_size, chd_align, chd_line, chd_column).p;
}

static __attribute__((noinline)) void *chd_alloc_zeroed(chd_arena *chd_a, int64_t chd_n,
        int64_t chd_size, int64_t chd_align, int chd_line, int chd_column) {
    if (chd_n < 0)
        chd_stop("R0501", chd_line, chd_column, "negative allocation count");
    chd_allocation chd_block = chd_reserve(chd_a, chd_n, chd_size, chd_align, chd_line, chd_column);
    if (chd_block.bytes != 0)
        memset(chd_block.p, 0, chd_block.bytes);
    return chd_block.p;
}

#define CHD_PRINT_INT(chd_type, chd_suffix, chd_wide, chd_format) \
    static void chd_print_##chd_suffix(chd_type chd_value) { \
        char chd_buffer[32]; \
        int chd_n = snprintf(chd_buffer, sizeof chd_buffer, chd_format "\n", (chd_wide)chd_value); \
        chd_write(STDOUT_FILENO, chd_buffer, (size_t)chd_n); \
    }

CHD_PRINT_INT(int8_t, i8, int64_t, "%" PRId64)
CHD_PRINT_INT(int16_t, i16, int64_t, "%" PRId64)
CHD_PRINT_INT(int32_t, i32, int64_t, "%" PRId64)
CHD_PRINT_INT(int64_t, i64, int64_t, "%" PRId64)
CHD_PRINT_INT(uint8_t, u8, uint64_t, "%" PRIu64)
CHD_PRINT_INT(uint16_t, u16, uint64_t, "%" PRIu64)
CHD_PRINT_INT(uint32_t, u32, uint64_t, "%" PRIu64)
CHD_PRINT_INT(uint64_t, u64, uint64_t, "%" PRIu64)
#undef CHD_PRINT_INT

static void chd_print_bool(bool chd_value) {
    if (chd_value) chd_write(STDOUT_FILENO, "true\n", 5);
    else chd_write(STDOUT_FILENO, "false\n", 6);
}

static __attribute__((noinline)) void chd_print_str(chd_str chd_value) {
    uint8_t chd_lf = '\n';
    struct iovec chd_parts[2] = {
        {(void *)chd_value.p, (size_t)chd_value.len},
        {&chd_lf, 1}
    };
    struct iovec *chd_part = chd_parts + (chd_value.len == 0);
    while (chd_part != chd_parts + 2) {
        ssize_t chd_n = writev(STDOUT_FILENO, chd_part, (int)(chd_parts + 2 - chd_part));
        if (chd_n < 0 && errno == EINTR) continue;
        if (chd_n <= 0) CHD_OUTPUT_FAILURE;
        if ((size_t)chd_n > chd_part->iov_len) return; // Also wrote the line feed.
        if ((size_t)chd_n == chd_part->iov_len) {
            ++chd_part;
        } else {
            chd_part->iov_base = (uint8_t *)chd_part->iov_base + chd_n;
            chd_part->iov_len -= (size_t)chd_n;
        }
    }
}

static __attribute__((noinline)) bool chd_is_utf8(const uint8_t *chd_bytes, int64_t chd_len) {
    while (chd_len > 0) {
        if (chd_len >= 8) {
            uint64_t word;
            memcpy(&word, chd_bytes, sizeof word);
            uint64_t high = word & UINT64_C(0x8080808080808080);
            if (high == 0) {
                chd_bytes += 8;
                chd_len -= 8;
                continue;
            }
            // Count complete ASCII bytes before the first high bit in memory order.
#if __BYTE_ORDER__ == __ORDER_LITTLE_ENDIAN__
            unsigned ascii = (unsigned)__builtin_ctzll(high) / 8;
#else
            unsigned ascii = (unsigned)__builtin_clzll(high) / 8;
#endif
            chd_bytes += ascii;
            chd_len -= ascii;
        } else if (chd_bytes[0] < 0x80) {
            ++chd_bytes;
            --chd_len;
            continue;
        }
        unsigned first = chd_bytes[0];
        if (first < 0xc2 || first > 0xf4 || chd_len < 2) return false;
        unsigned second = chd_bytes[1];
        if ((second & 0xc0) != 0x80) return false;
        int width = 2;
        if (first >= 0xe0) {
            width = 3;
            if (chd_len < 3 || (chd_bytes[2] & 0xc0) != 0x80) return false;
            // Rule 5.12 narrows the second byte at these four boundaries.
            if (first >= 0xf0) {
                width = 4;
                if (chd_len < 4 || (chd_bytes[3] & 0xc0) != 0x80 ||
                    (first == 0xf0 && second < 0x90) ||
                    (first == 0xf4 && second > 0x8f)) return false;
            } else if ((first == 0xe0 && second < 0xa0) ||
                       (first == 0xed && second > 0x9f)) return false;
        }
        chd_bytes += width;
        chd_len -= width;
    }
    return true;
}

static __attribute__((noinline)) uint8_t *chd_copy_string(chd_arena *chd_a, const uint8_t *chd_bytes,
        int64_t chd_len, int chd_line, int chd_column) {
    if (!chd_is_utf8(chd_bytes, chd_len))
        chd_stop("R0505", chd_line, chd_column, "invalid UTF-8");
    // The input slice length is nonnegative.
    chd_allocation chd_block = chd_reserve(chd_a, chd_len, 1, 1, chd_line, chd_column);
    if (chd_len != 0)
        memcpy(chd_block.p, chd_bytes, chd_block.bytes);
    return chd_block.p;
}

static void chd_print_float(double chd_value, const char *chd_format) {
    if (isnan(chd_value)) chd_write(STDOUT_FILENO, "nan\n", 4);
    else if (isinf(chd_value)) {
        if (signbit(chd_value)) chd_write(STDOUT_FILENO, "-inf\n", 5);
        else chd_write(STDOUT_FILENO, "inf\n", 4);
    } else if (chd_value == 0.0 && signbit(chd_value)) {
        chd_write(STDOUT_FILENO, "-0\n", 3);
    } else {
        char chd_buffer[64];
        int chd_n = snprintf(chd_buffer, sizeof chd_buffer, chd_format, chd_value);
        /* CHD_DECIMAL_POINT */
        chd_write(STDOUT_FILENO, chd_buffer, (size_t)chd_n);
    }
}

static void chd_print_f32(float chd_value) { chd_print_float((double)chd_value, "%.9g\n"); }
static void chd_print_f64(double chd_value) { chd_print_float(chd_value, "%.17g\n"); }

// Clang's low inlining threshold (14.9) would leave this as a call without inline.
static inline int64_t chd_clock_ns(void) {
#if CHD_VIRTUAL_CLOCK
    static uint64_t chd_time;
    uint64_t chd_now = chd_time;
    chd_time += 1000;
    return (int64_t)chd_now;
#else
    struct timespec chd_time;
    if (clock_gettime(CLOCK_MONOTONIC, &chd_time) != 0)
        chd_fail("internal error: could not read monotonic clock\n");
    return (int64_t)((uint64_t)chd_time.tv_sec * UINT64_C(1000000000) +
                     (uint64_t)chd_time.tv_nsec);
#endif
}

/* CHD_PROCESS_OPTIONS */
