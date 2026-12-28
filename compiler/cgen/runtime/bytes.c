// Contiguous integer arrays already have the wire representation (33.1).
_Static_assert(__BYTE_ORDER__ == __ORDER_LITTLE_ENDIAN__, "integer bytes require little endian");

// A null output counts bytes. On input, pos is private until the entire
// value has been checked. Both cursors use indices even for empty views.
typedef struct chd_bytes {
    const uint8_t *input;
    uint8_t *output;
    int64_t pos, len;
} chd_bytes;

static inline __attribute__((always_inline)) bool chd_take_bytes(chd_bytes *b, int n, uint64_t *word) {
    if (n > b->len - b->pos) return false;
    *word = 0;
    for (int i = 0; i < n; ++i)
        *word |= (uint64_t)b->input[b->pos++] << (8 * i);
    return true;
}

static inline __attribute__((always_inline)) void chd_put_bytes(chd_bytes *b, int n, uint64_t word) {
    if (!b->output) {
        b->pos += n;
        return;
    }
    for (int i = 0; i < n; ++i)
        b->output[b->pos++] = (uint8_t)(word >> (8 * i));
}
