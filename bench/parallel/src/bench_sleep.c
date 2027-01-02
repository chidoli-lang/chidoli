#define _POSIX_C_SOURCE 200809L
#include <stdint.h>
#include <time.h>

void chd_bench_sleep_ns(int64_t ns) {
    if (ns <= 0) {
        return;
    }
    struct timespec ts;
    ts.tv_sec = (time_t)(ns / 1000000000LL);
    ts.tv_nsec = (long)(ns % 1000000000LL);
    nanosleep(&ts, NULL);
}
