#include "common.h"
#include "calls_rare.h"

#define COUNT 32
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

#define TEXT_REPS 64
#define WIDE_REPS 256
#define REFUSE_REPS 256
#define REOPEN_REPS 256

static int64_t mix_hash(int64_t h, int64_t v) {
    return (int64_t)(((uint64_t)h + (uint64_t)v) * 6364136223846793005ULL);
}

static void *bench_main(void *arg) {
    (void)arg;
    const int64_t bias = (clock_ns() < 0) ? 1 : 0;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));

    void *work = malloc(4096);
    void *block = malloc(4096);
    if (work == NULL || block == NULL) stop_now();

    if (calls_rare_start(work, 4096, 1048576) != 0) stop_now();

    struct World *w = NULL;
    if (calls_rare_open(block, 4096, 16, 11 + bias, &w) != 0) stop_now();

    /* Four UTF-8 texts of 39 to 43 bytes with ASCII and non-ASCII letters. */
    static const char *const base_texts[4] = {
        "alpha caf" "\xc3\xa9" " r" "\xc3\xa9" "sum" "\xc3\xa9" " na" "\xc3\xaf" "ve " "\xce\xb1\xce\xb2\xce\xb3" " zone",
        "beta " "\xc3\xbc" "ber pi" "\xc3\xb1" "ata fa" "\xc3\xa7" "ade " "\xce\xb4\xce\xb5\xce\xb6" " trail end",
        "gamma cr" "\xc3\xa8" "me d" "\xc3\xa9" "j" "\xc3\xa0" " " "\xc3\xa5" "ngstr" "\xc3\xb6" "m " "\xe1\xb8\x80\xe1\xb8\x81" " line",
        "delta gar" "\xc3\xa7" "on r" "\xc3\xb4" "le no" "\xc3\xab" "l " "\xce\xb7\xce\xb8\xce\xb9" " path mark",
    };
    uint8_t texts[4][64];
    int64_t text_lens[4];
    for (int i = 0; i < 4; i++) {
        size_t n = strlen(base_texts[i]);
        memcpy(texts[i], base_texts[i], n);
        texts[i][0] = (uint8_t)(texts[i][0] + (uint8_t)bias);
        text_lens[i] = (int64_t)n;
    }

    int64_t in_buf[8];
    int64_t out_buf[8];
    for (int64_t i = 0; i < 8; i++) {
        in_buf[i] = i * 7 + 3 + bias;
        out_buf[i] = i * 13 + 5;
    }
    int64_t trip_vals[4];
    for (int64_t i = 0; i < 4; i++) {
        trip_vals[i] = i * 19 + 1 + bias;
    }

    const int64_t *misaligned = (const int64_t *)((uintptr_t)in_buf + 4u);
    if (((uintptr_t)misaligned & 7u) == 0) stop_now();
    int64_t checksum = 0;
#ifdef PATH_TIMES
    int64_t path_ns[5] = {0, 0, 0, 0, 0};
#endif

    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t frame_sum = 0;
        int64_t t0 = clock_ns();
#ifdef PATH_TIMES
        int64_t p0 = t0;
#endif
        for (int64_t s = 0; s < COUNT; s++) {
            /* Kind 1: call with ref str (39-43 bytes, non-ASCII UTF-8). */
            for (int64_t r = 0; r < TEXT_REPS; r++) {
                int64_t idx = (s + r) & 3;
                int64_t res = 0;
                int32_t rc = calls_rare_text(texts[idx], text_lens[idx], s + r + bias, &res);
                frame_sum = mix_hash(frame_sum, (int64_t)rc);
                frame_sum = mix_hash(frame_sum, res);
            }
#ifdef PATH_TIMES
            int64_t p1 = clock_ns();
#endif

            /* Kind 2: call with >6 words of parameters (2 slices + 4 i64s = 8 words). */
            for (int64_t r = 0; r < WIDE_REPS; r++) {
                int64_t res = 0;
                int32_t rc = calls_rare_wide(
                    in_buf, 8,
                    out_buf, 8,
                    s + bias,
                    r + 1,
                    ((s + r) & 7) + 1,
                    ((s ^ r) & 15) + 3,
                    &res
                );
                frame_sum = mix_hash(frame_sum, (int64_t)rc);
                frame_sum = mix_hash(frame_sum, res);
            }
#ifdef PATH_TIMES
            int64_t p2 = clock_ns();
#endif

            /* Kind 3: refused calls (misaligned/null -> -3, overlap -> -6). */
            for (int64_t r = 0; r < REFUSE_REPS; r++) {
                int64_t res_a = 17 + s + r;
                const int64_t *bad_ptr = ((r & 1) == 0) ? misaligned : NULL;
                int32_t rc_a = calls_rare_wide(bad_ptr, 8, out_buf, 8, 1, 2, 3, 4, &res_a);
                frame_sum = mix_hash(frame_sum, (int64_t)rc_a);
                frame_sum = mix_hash(frame_sum, res_a);
                frame_sum = mix_hash(frame_sum, (int64_t)(bad_ptr == NULL));

                int64_t res_b = 29 + s + r;
                int32_t rc_b = calls_rare_wide(out_buf, 8, out_buf + 2, 6, 1, 2, 3, 4, &res_b);
                frame_sum = mix_hash(frame_sum, (int64_t)rc_b);
                frame_sum = mix_hash(frame_sum, res_b);
            }
#ifdef PATH_TIMES
            int64_t p3 = clock_ns();
#endif

            /* Kind 4: stop (R0201) closing world, then refused call (-7) on closed world. */
            {
                int64_t res_t = 41 + s;
                int32_t rc_t = calls_rare_trip(w, trip_vals, 4, 4 + (s & 1) + bias, &res_t);
                frame_sum = mix_hash(frame_sum, (int64_t)rc_t);
                frame_sum = mix_hash(frame_sum, res_t);

                int64_t res_p = 53 + s;
                int32_t rc_p = calls_rare_peek(w, &res_p);
                frame_sum = mix_hash(frame_sum, (int64_t)rc_p);
                frame_sum = mix_hash(frame_sum, res_p);
            }
#ifdef PATH_TIMES
            int64_t p4 = clock_ns();
#endif

            /* Kind 5: close world and open it again in the same block. */
            for (int64_t r = 0; r < REOPEN_REPS; r++) {
                w = NULL;
                int32_t rc_o = calls_rare_open(block, 4096, 16, s * 31 + r + bias, &w);
                frame_sum = mix_hash(frame_sum, (int64_t)rc_o);
                frame_sum = mix_hash(frame_sum, (int64_t)(w == (struct World *)block));
            }
            {
                int64_t res_k = 0;
                int32_t rc_k = calls_rare_peek(w, &res_k);
                frame_sum = mix_hash(frame_sum, (int64_t)rc_k);
                frame_sum = mix_hash(frame_sum, res_k);
            }
#ifdef PATH_TIMES
            int64_t p5 = clock_ns();
            if (frame >= WARMUP_FRAMES) {
                path_ns[0] += p1 - p0;
                path_ns[1] += p2 - p1;
                path_ns[2] += p3 - p2;
                path_ns[3] += p4 - p3;
                path_ns[4] += p5 - p4;
            }
            p0 = p5;
#endif
        }
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[frame - WARMUP_FRAMES] = t1 - t0;
        }
        checksum = mix_hash(checksum, frame_sum);
    }

    int64_t end_peek = 0;
    int32_t end_rc = calls_rare_peek(w, &end_peek);
    checksum = mix_hash(checksum, (int64_t)end_rc);
    checksum = mix_hash(checksum, end_peek);
    for (int64_t i = 0; i < 8; i++) {
        checksum = mix_hash(checksum, out_buf[i]);
    }

    for (int64_t i = 0; i < MEASURED_FRAMES; i++) {
        printf("%" PRId64 "\n", times[i]);
    }
    printf("%" PRId64 "\n", checksum);
#ifdef PATH_TIMES
    for (int i = 0; i < 5; i++) {
        printf("path %d %" PRId64 "\n", i + 1, path_ns[i]);
    }
#endif

    free(block);
    free(work);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
