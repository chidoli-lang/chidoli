#include <setjmp.h>
static jmp_buf *chd_handler;
static int chd_caught;

typedef struct chd_snapshot {
    chd_arena cursor;
    int line, column;
    enum { CHD_MEASURE, CHD_COPY, CHD_DISCARD } phase;
} chd_snapshot;
static inline __attribute__((always_inline)) void chd_snapshot_part(chd_snapshot *, void *, int64_t, int64_t);
/* CHD_ATTEMPT_STOP */
    if (chd_handler) {
        int code = 0;
        for (int i = 1; i <= 4; ++i)
            code = 10 * code + (chd_code[i] - '0');
        if (code != 601 && code != 602) {
            chd_caught = code;
            _longjmp(*chd_handler, 1);
        }
    }
/* CHD_ATTEMPT_RUNTIME */
// Each part already fits in a live allocation or a value. Only the sum
// might exceed the arena. Reserve one rounded part at a time, even for
// zero bytes, so no unchecked sum or out-of-range pointer is formed.
static inline __attribute__((always_inline)) uint8_t *chd_room(chd_snapshot *s, int64_t bytes) {
    return chd_reserve(&s->cursor, chd_align_up(bytes, 8), 1, 8, s->line, s->column).p;
}

static inline __attribute__((always_inline)) void chd_snapshot_part(chd_snapshot *s, void *live, int64_t bytes, int64_t room) {
    uint8_t *copy = chd_room(s, room);
    if (bytes && s->phase != CHD_MEASURE) {
        if (s->phase == CHD_COPY) memcpy(copy, live, bytes);
        else memcpy(live, copy, bytes);
    }
}
