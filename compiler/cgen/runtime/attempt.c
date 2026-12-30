#include <setjmp.h>
static jmp_buf *chd_handler;
static int chd_caught;

typedef struct chd_snapshot {
    chd_arena cursor;
    const chd_arena *arena;
    const void *args;
    void (*failed)(const chd_arena *, const void *);
    enum { CHD_COPY, CHD_DISCARD } phase;
} chd_snapshot;
static CHD_ATTEMPT_INLINE void chd_snapshot_part(chd_snapshot *, void *, int64_t, int64_t);
/* CHD_ATTEMPT_STOP */
    if (chd_handler && code != 601 && code != 602) {
        chd_caught = code;
        _longjmp(*chd_handler, 1);
    }
/* CHD_ATTEMPT_RUNTIME */
// Take the values, not the address of the snapshot: with the address, or
// with the call of failed in chd_room itself, every attempt is slower.
static _Noreturn __attribute__((cold)) __attribute__((noinline)) void chd_snapshot_stop(
        void (*failed)(const chd_arena *, const void *), const chd_arena *arena, const void *args) {
    failed(arena, args);
    __builtin_unreachable();
}

// Each part already fits in a live allocation or a value. Only the sum
// might exceed the arena. The cursor stays aligned. At most one part and
// the initial alignment can extend it past capacity before we stop.
static CHD_ATTEMPT_INLINE uint8_t *chd_room(chd_snapshot *s, int64_t bytes) {
    _Static_assert(2 * CHD_ARENA_BUDGET + 14 <= UINT32_MAX, "snapshot end fits");
    uint32_t start = (uint32_t)s->cursor.used;
    uint32_t end = start + (((uint32_t)bytes + 7u) & ~7u);
    if (end > (uint32_t)s->cursor.cap) {
        // Size the whole snapshot using the original arguments only on failure.
        chd_snapshot_stop(s->failed, s->arena, s->args);
    }
    s->cursor.used = end;
    return s->cursor.base + start;
}

static CHD_ATTEMPT_INLINE void chd_snapshot_part(chd_snapshot *s, void *live, int64_t bytes, int64_t room) {
    uint8_t *copy = chd_room(s, room);
    if (bytes) {
        if (s->phase == CHD_COPY) memcpy(copy, live, bytes);
        else memcpy(live, copy, bytes);
    }
}
