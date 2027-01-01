typedef struct { int64_t offset, size; bool list; } chd_saved_view;
/* CHD_SAVED_VIEW_DEFINITIONS */
// Match the typed list and slice headers without accessing them as another type.
typedef struct { void *p; int64_t len, cap; } chd_saved_view_layout;

static int64_t chd_view_bytes(const uint8_t *view, const chd_saved_view *field, bool capacity) {
    int64_t n;
    size_t offset = capacity && field->list ? offsetof(chd_saved_view_layout, cap)
                                           : offsetof(chd_saved_view_layout, len);
    memcpy(&n, view + offset, sizeof n);
    // Each field allocation fits in 1 GiB. Even the sum of 65,536 rounded
    // field sizes and the world header fits in int64_t.
    return n * field->size;
}

// A null packed endpoint denotes live elements. When both endpoints are
// packed (snapshotting Saves), the world the pointers refer to may be gone.
static void chd_world_views(uint8_t *dst, const uint8_t *src, const uint8_t *header, const chd_world *w) {
    int64_t at = 0;
    for (int64_t j = 0; j < w->view_count; ++j) {
        const chd_saved_view *field = &w->views[j];
        const uint8_t *view = header + field->offset;
        int64_t bytes = chd_view_bytes(view, field, false);
        if (bytes) {
            void *live = NULL;
            if (!dst || !src) memcpy(&live, view + offsetof(chd_saved_view_layout, p), sizeof live);
            memcpy(dst ? dst + at : live, src ? src + at : live, bytes);
        }
        at += chd_align_up(chd_view_bytes(view, field, true), 8);
    }
}
