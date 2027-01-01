#ifdef __APPLE__
#define _DARWIN_C_SOURCE
#endif
#define _POSIX_C_SOURCE 200809L

#include <errno.h>
#include <inttypes.h>
#include <limits.h>
#include <math.h>
#include <pthread.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

/*
 * Parallel flock trial (issue 1352): fixed-size parts claimed from one atomic
 * counter; the calling thread works alongside the worker threads.
 */
enum { GRID_SIZE = 128, SPIN_LIMIT = 20000, CACHE_LINE = 128 };

typedef void (*job_fn)(int64_t part);

typedef struct {
    pthread_t thread;
    pthread_mutex_t mu;
    pthread_cond_t cv;
    _Atomic int asleep;
    int64_t parts_done;
    char pad[64];
} worker_t;

static struct {
    int threads, spin;
    worker_t *workers;
    job_fn fn;
    int64_t parts;
    _Atomic int stop;
    _Alignas(CACHE_LINE) _Atomic uint32_t gen;
    _Alignas(CACHE_LINE) _Atomic int64_t next_part;
    _Alignas(CACHE_LINE) _Atomic int busy;
    char pad[CACHE_LINE];
} pool;

static int num_birds;
static int64_t part_size;
static float *px, *py, *vx, *vy, *fx, *fy;
static int grid_start[GRID_SIZE * GRID_SIZE + 1], grid_pos[GRID_SIZE * GRID_SIZE];
static int *grid_item;
static double *part_sum;

static inline void cpu_pause(void) {
#if defined(__x86_64__) || defined(__i386__)
    __builtin_ia32_pause();
#elif defined(__aarch64__)
    __asm__ __volatile__("yield" ::: "memory");
#else
    atomic_signal_fence(memory_order_seq_cst);
#endif
}

static double now_us(void) {
    struct timespec ts;
#if defined(__APPLE__) && defined(CLOCK_MONOTONIC_RAW)
    clock_gettime(CLOCK_MONOTONIC_RAW, &ts);
#else
    clock_gettime(CLOCK_MONOTONIC, &ts);
#endif
    return (double)ts.tv_sec * 1e6 + (double)ts.tv_nsec * 1e-3;
}

static int64_t pool_work(void) {
    int64_t k, done = 0, parts = pool.parts;
    job_fn fn = pool.fn;
    while ((k = atomic_fetch_add_explicit(&pool.next_part, 1, memory_order_relaxed)) < parts) {
        fn(k);
        done++;
    }
    return done;
}

static void *worker_main(void *arg) {
    worker_t *w = (worker_t *)arg;
    uint32_t seen = 0;
    for (;;) {
        for (int spins = 0;;) {
            uint32_t g = atomic_load_explicit(&pool.gen, memory_order_seq_cst);
            if (g != seen) { seen = g; break; }
            if (atomic_load_explicit(&pool.stop, memory_order_seq_cst)) return NULL;
            if (!pool.spin || ++spins > SPIN_LIMIT) {
                pthread_mutex_lock(&w->mu);
                atomic_store_explicit(&w->asleep, 1, memory_order_seq_cst);
                while (atomic_load_explicit(&pool.gen, memory_order_seq_cst) == seen &&
                       !atomic_load_explicit(&pool.stop, memory_order_seq_cst))
                    pthread_cond_wait(&w->cv, &w->mu);
                atomic_store_explicit(&w->asleep, 0, memory_order_seq_cst);
                pthread_mutex_unlock(&w->mu);
                spins = 0;
            } else {
                cpu_pause();
            }
        }
        w->parts_done += pool_work();
        atomic_fetch_sub_explicit(&pool.busy, 1, memory_order_release);
    }
}

static int pool_init(int threads, int spin) {
    pool.threads = threads;
    pool.spin = spin;
    atomic_init(&pool.next_part, 0);
    atomic_init(&pool.busy, 0);
    atomic_init(&pool.gen, 0);
    atomic_init(&pool.stop, 0);
    if (threads <= 1) return 0;
    pool.workers = calloc((size_t)threads, sizeof(*pool.workers));
    if (!pool.workers) return -1;
    for (int i = 1; i < threads; i++) {
        worker_t *w = &pool.workers[i];
        atomic_init(&w->asleep, 0);
        if (pthread_mutex_init(&w->mu, NULL) != 0 ||
            pthread_cond_init(&w->cv, NULL) != 0 ||
            pthread_create(&w->thread, NULL, worker_main, w) != 0)
            return -1;
    }
    return 0;
}

/* Parts taken by the workers so far. Call it only between two runs. */
static int64_t pool_worker_parts(void) {
    int64_t sum = 0;
    for (int i = 1; i < pool.threads; i++) sum += pool.workers[i].parts_done;
    return sum;
}

static void pool_destroy(void) {
    if (pool.threads <= 1 || !pool.workers) return;
    atomic_store_explicit(&pool.stop, 1, memory_order_seq_cst);
    for (int i = 1; i < pool.threads; i++) {
        pthread_mutex_lock(&pool.workers[i].mu);
        pthread_cond_signal(&pool.workers[i].cv);
        pthread_mutex_unlock(&pool.workers[i].mu);
    }
    for (int i = 1; i < pool.threads; i++) {
        pthread_join(pool.workers[i].thread, NULL);
        pthread_cond_destroy(&pool.workers[i].cv);
        pthread_mutex_destroy(&pool.workers[i].mu);
    }
    free(pool.workers);
}

static void pool_run(job_fn fn, int64_t parts) {
    if (pool.threads == 1) {
        for (int64_t k = 0; k < parts; k++) fn(k);
        return;
    }
    pool.fn = fn;
    pool.parts = parts;
    atomic_store_explicit(&pool.next_part, 0, memory_order_relaxed);
    atomic_store_explicit(&pool.busy, pool.threads - 1, memory_order_relaxed);
    atomic_fetch_add_explicit(&pool.gen, 1, memory_order_seq_cst);
    for (int i = 1; i < pool.threads; i++) {
        worker_t *w = &pool.workers[i];
        if (atomic_load_explicit(&w->asleep, memory_order_seq_cst)) {
            pthread_mutex_lock(&w->mu);
            pthread_cond_signal(&w->cv);
            pthread_mutex_unlock(&w->mu);
        }
    }
    (void)pool_work();
    while (atomic_load_explicit(&pool.busy, memory_order_acquire) != 0) cpu_pause();
}

static int bird_cell(int i) {
    int x = (int)(px[i] * (float)GRID_SIZE);
    int y = (int)(py[i] * (float)GRID_SIZE);
    x = (x < 0) ? 0 : (x >= GRID_SIZE ? GRID_SIZE - 1 : x);
    y = (y < 0) ? 0 : (y >= GRID_SIZE ? GRID_SIZE - 1 : y);
    return y * GRID_SIZE + x;
}

static void steer_part(int64_t k) {
    int64_t a = k * part_size;
    int64_t b = (num_birds - a < part_size) ? num_birds : a + part_size;
    double sum = 0.0;
    for (int64_t i = a; i < b; i++) {
        int c = bird_cell((int)i), cx = c % GRID_SIZE, cy = c / GRID_SIZE;
        float ax = 0.0f, ay = 0.0f;
        for (int y = cy - 1; y <= cy + 1; y++) {
            if (y < 0 || y >= GRID_SIZE) continue;
            for (int x = cx - 1; x <= cx + 1; x++) {
                if (x < 0 || x >= GRID_SIZE) continue;
                int cell_idx = y * GRID_SIZE + x;
                for (int j = grid_start[cell_idx]; j < grid_start[cell_idx + 1]; j++) {
                    int o = grid_item[j];
                    float dx = px[i] - px[o], dy = py[i] - py[o], d = dx * dx + dy * dy;
                    if (d < 6e-5f && d > 0.0f) {
                        float w = 1e-10f / (d + 1e-5f);
                        ax += dx * w + (vx[o] - vx[i]) * 0.001f;
                        ay += dy * w + (vy[o] - vy[i]) * 0.001f;
                    }
                }
            }
        }
        fx[i] = ax; fy[i] = ay;
        sum += sqrt((double)ax * (double)ax + (double)ay * (double)ay);
    }
    part_sum[k] = sum;
}

static void move_part(int64_t k) {
    int64_t a = k * part_size;
    int64_t b = (num_birds - a < part_size) ? num_birds : a + part_size;
    for (int64_t i = a; i < b; i++) {
        vx[i] += fx[i]; vy[i] += fy[i];
        px[i] += vx[i]; py[i] += vy[i];
        px[i] -= floorf(px[i]); py[i] -= floorf(py[i]);
    }
}

static void empty_part(int64_t k) { (void)k; }

static uint64_t fnv_float(uint64_t h, float v) {
    uint32_t bits = 0;
    memcpy(&bits, &v, sizeof(bits));
    return (h ^ (uint64_t)bits) * UINT64_C(1099511628211);
}

/* An int count times the size of a double always fits in size_t. */
_Static_assert(SIZE_MAX / sizeof(double) >= INT_MAX, "64-bit targets only");

static int parse_i64(const char *s, int64_t lo, int64_t hi, int64_t *out) {
    if (s == NULL || s[0] == '\0') return -1;
    errno = 0;
    char *end = NULL;
    long long v = strtoll(s, &end, 10);
    if (errno == ERANGE || end == s || *end != '\0') return -1;
    if (v < (long long)lo || v > (long long)hi) return -1;
    *out = (int64_t)v;
    return 0;
}

int main(int argc, char **argv) {
    int64_t threads_v = 1, part_v = 1024, birds_v = 100000, frames_v = 200;
    int64_t spin_v = 1, empty_v = 20000, idle_v = 200;
    if ((argc > 1 && parse_i64(argv[1], 1, INT_MAX, &threads_v) != 0) ||
        (argc > 2 && parse_i64(argv[2], 1, INT64_MAX, &part_v) != 0) ||
        (argc > 3 && parse_i64(argv[3], 1, INT_MAX, &birds_v) != 0) ||
        (argc > 4 && parse_i64(argv[4], 1, INT_MAX, &frames_v) != 0) ||
        (argc > 5 && parse_i64(argv[5], 0, 1, &spin_v) != 0) ||
        (argc > 6 && parse_i64(argv[6], 1, INT_MAX, &empty_v) != 0) ||
        (argc > 7 && parse_i64(argv[7], 1, INT_MAX, &idle_v) != 0)) {
        fprintf(stderr, "invalid arguments\n");
        return 2;
    }
    int threads = (int)threads_v;
    part_size = part_v;
    num_birds = (int)birds_v;
    int frames = (int)frames_v;
    int spin = (int)spin_v;
    int empty_iters = (int)empty_v;
    int idle_iters = (int)idle_v;
    uint64_t seed = UINT64_C(1);
    if (argc > 8) {
        if (argv[8][0] < '0' || argv[8][0] > '9') {
            fprintf(stderr, "invalid arguments\n");
            return 2;
        }
        errno = 0;
        char *end = NULL;
        unsigned long long sv = strtoull(argv[8], &end, 10);
        if (errno == ERANGE || end == argv[8] || *end != '\0') {
            fprintf(stderr, "invalid arguments\n");
            return 2;
        }
        seed = (uint64_t)sv;
    }

    int64_t parts = 1 + ((int64_t)num_birds - 1) / part_size;
    px = malloc((size_t)num_birds * sizeof(*px));
    py = malloc((size_t)num_birds * sizeof(*py));
    vx = malloc((size_t)num_birds * sizeof(*vx));
    vy = malloc((size_t)num_birds * sizeof(*vy));
    fx = malloc((size_t)num_birds * sizeof(*fx));
    fy = malloc((size_t)num_birds * sizeof(*fy));
    grid_item = malloc((size_t)num_birds * sizeof(*grid_item));
    part_sum = malloc((size_t)parts * sizeof(*part_sum));
    double *frame_us = malloc((size_t)frames * sizeof(*frame_us));
    double *idle_us = malloc((size_t)idle_iters * sizeof(*idle_us));
    if (!px || !py || !vx || !vy || !fx || !fy || !grid_item || !part_sum ||
        !frame_us || !idle_us || pool_init(threads, spin) != 0) {
        fprintf(stderr, "initialization failed\n");
        return 2;
    }

    uint64_t r = seed;
    for (int i = 0; i < num_birds; i++) {
        r = r * UINT64_C(6364136223846793005) + UINT64_C(1442695040888963407);
        px[i] = (float)(r >> 40) / 16777216.0f;
        r = r * UINT64_C(6364136223846793005) + 1;
        py[i] = (float)(r >> 40) / 16777216.0f;
        vx[i] = (float)((int)((r >> 20) & 1023u) - 512) * 1e-7f;
        vy[i] = (float)((int)((r >> 10) & 1023u) - 512) * 1e-7f;
    }

    double seq_total = 0.0, sum = 0.0;
    for (int f = 0; f < frames; f++) {
        double t0 = now_us();
        memset(grid_start, 0, sizeof(grid_start));
        for (int i = 0; i < num_birds; i++) grid_start[bird_cell(i) + 1]++;
        for (int i = 0; i < GRID_SIZE * GRID_SIZE; i++) grid_start[i + 1] += grid_start[i];
        memcpy(grid_pos, grid_start, sizeof(grid_pos));
        for (int i = 0; i < num_birds; i++) grid_item[grid_pos[bird_cell(i)]++] = i;
        double t1 = now_us();
        pool_run(steer_part, parts);
        for (int64_t k = 0; k < parts; k++) sum += part_sum[k];
        pool_run(move_part, parts);
        frame_us[f] = now_us() - t0;
        seq_total += t1 - t0;
    }

    /* Before the empty statements, so that only parts with birds count. */
    int64_t worker_parts = pool_worker_parts();

    uint64_t h = UINT64_C(14695981039346656037);
    for (int i = 0; i < num_birds; i++)
        h = fnv_float(fnv_float(fnv_float(fnv_float(h, px[i]), py[i]), vx[i]), vy[i]);
    uint64_t sum_bits = 0;
    memcpy(&sum_bits, &sum, sizeof(sum_bits));

    double e0 = now_us();
    for (int i = 0; i < empty_iters; i++) pool_run(empty_part, threads);
    double empty_us = (now_us() - e0) / (double)empty_iters;

    struct timespec pause_2ms = {0, 2000000};
    for (int i = 0; i < idle_iters; i++) {
        nanosleep(&pause_2ms, NULL);
        double q0 = now_us();
        pool_run(empty_part, threads);
        idle_us[i] = now_us() - q0;
    }
    pool_destroy();

    printf("hash %016" PRIx64 "\nsum %016" PRIx64 "\nworker_parts %" PRId64 "\n"
           "empty_us %.6f\nseq_mean_us %.6f\nframes_us",
           h, sum_bits, worker_parts, empty_us, seq_total / (double)frames);
    for (int f = 0; f < frames; f++) printf(" %.3f", frame_us[f]);
    printf("\nidle_us");
    for (int i = 0; i < idle_iters; i++) printf(" %.3f", idle_us[i]);
    printf("\n");

    free(idle_us); free(frame_us); free(part_sum); free(grid_item);
    free(fy); free(fx); free(vy); free(vx); free(py); free(px);
    return 0;
}
