#include "common.h"
#include "calls.h"

#define COUNT 32000
#define WARMUP_FRAMES 50
#define MEASURED_FRAMES 1000

static int64_t mix_hash(int64_t h, int64_t v) {
    return (int64_t)(((uint64_t)h + (uint64_t)v) * 6364136223846793005ULL);
}

static void *bench_main(void *arg) {
    (void)arg;
    const int64_t bias = (clock_ns() < 0) ? 1 : 0;
    int64_t times[MEASURED_FRAMES];
    memset(times, 0, sizeof(times));

    void *work = malloc(4096);
    void *block0 = malloc(4096);
    void *block1 = malloc(4096);
    if (work == NULL || block0 == NULL || block1 == NULL) stop_now();

    if (calls_start(work, 4096, 1048576) != 0) stop_now();

    struct World *w0 = NULL;
    struct World *w1 = NULL;
    if (calls_open(block0, 4096, 32, &w0) != 0) stop_now();
    if (calls_open(block1, 4096, 32, &w1) != 0) stop_now();
    if (calls_seed(w0, 11 + bias) != 0) stop_now();
    if (calls_seed(w1, 29 + bias) != 0) stop_now();

    int64_t in_buf[8];
    int64_t out_buf[8];
    for (int64_t i = 0; i < 8; i++) {
        in_buf[i] = i * 5 + 3 + bias;
        out_buf[i] = i * 11 + 7;
    }

    int64_t acc_a = 1 + bias;
    int64_t acc_b = 2 + bias;
    int64_t checksum = 0;

    for (int64_t frame = 0; frame < WARMUP_FRAMES + MEASURED_FRAMES; frame++) {
        int64_t frame_sum = 0;
        int64_t t0 = clock_ns();
        for (int64_t s = 0; s < COUNT; s++) {
            int64_t r0 = 0;
            int64_t r1 = 0;
            int64_t r2 = 0;
            if (calls_step(w0, (s & 15) + 1 + bias, s) != 0) stop_now();
            if (calls_read(w0, s, &r0) != 0) stop_now();
            if (calls_step(w1, (r0 & 15) + 1, s + 1) != 0) stop_now();
            if (calls_read(w1, s + 1, &r1) != 0) stop_now();
            if (calls_mix(in_buf, 8, out_buf, 8, (r1 & 7) + 1, &r2) != 0) stop_now();
            if (calls_accum(&acc_a, &acc_b, (int64_t)((uint64_t)(r0 ^ r1) + (uint64_t)r2)) != 0) stop_now();
            uint64_t m = (uint64_t)frame_sum + (uint64_t)r0 + (uint64_t)r1 +
                         (uint64_t)r2 + (uint64_t)acc_a + (uint64_t)acc_b;
            frame_sum = (int64_t)(m * 6364136223846793005ULL);
        }
        int64_t t1 = clock_ns();
        if (frame >= WARMUP_FRAMES) {
            times[frame - WARMUP_FRAMES] = t1 - t0;
        }
        checksum = mix_hash(checksum, frame_sum);
    }

    int64_t r0_end = 0;
    int64_t r1_end = 0;
    if (calls_read(w0, 0, &r0_end) != 0) stop_now();
    if (calls_read(w1, 1, &r1_end) != 0) stop_now();
    checksum = mix_hash(checksum, r0_end);
    checksum = mix_hash(checksum, (int64_t)((uint64_t)r0_end >> 32));
    checksum = mix_hash(checksum, r1_end);
    checksum = mix_hash(checksum, (int64_t)((uint64_t)r1_end >> 32));

    int64_t d0 = 0;
    int64_t d1 = 0;
    if (calls_digest(w0, &d0) != 0) stop_now();
    if (calls_digest(w1, &d1) != 0) stop_now();
    checksum = mix_hash(checksum, d0);
    checksum = mix_hash(checksum, d1);
    checksum = mix_hash(checksum, acc_a);
    checksum = mix_hash(checksum, acc_b);
    for (int64_t i = 0; i < 8; i++) {
        checksum = mix_hash(checksum, out_buf[i]);
    }

    for (int64_t i = 0; i < MEASURED_FRAMES; i++) {
        printf("%" PRId64 "\n", times[i]);
    }
    printf("%" PRId64 "\n", checksum);

    free(block1);
    free(block0);
    free(work);
    return NULL;
}

int main(void) { return run_on_stack(bench_main); }
