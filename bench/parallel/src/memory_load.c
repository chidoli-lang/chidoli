#define _POSIX_C_SOURCE 200809L
#include <errno.h>
#include <poll.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <time.h>
#include <unistd.h>

static int stdin_closed(void) {
    struct pollfd pfd;
    pfd.fd = STDIN_FILENO;
    pfd.events = POLLIN;
    pfd.revents = 0;
    for (;;) {
        int r = poll(&pfd, 1, 0);
        if (r < 0) {
            if (errno == EINTR) {
                continue;
            }
            return 1;
        }
        if (r == 0) {
            return 0;
        }
        if (pfd.revents & POLLIN) {
            char buf[64];
            ssize_t n = read(STDIN_FILENO, buf, sizeof(buf));
            if (n <= 0) {
                if (n < 0 && errno == EINTR) {
                    continue;
                }
                return 1;
            }
            return 0;
        }
        if (pfd.revents & (POLLHUP | POLLERR | POLLNVAL)) {
            return 1;
        }
        return 0;
    }
}

static int64_t monotonic_ns(void) {
    struct timespec ts;
    if (clock_gettime(CLOCK_MONOTONIC, &ts) != 0) {
        return 0;
    }
    return (int64_t)ts.tv_sec * 1000000000LL + (int64_t)ts.tv_nsec;
}

int main(int argc, char **argv) {
    if (argc != 2) {
        fprintf(stderr, "usage: %s <array_bytes>\n", argv[0]);
        return 2;
    }
    errno = 0;
    char *end = NULL;
    unsigned long long req_bytes = strtoull(argv[1], &end, 10);
    if (errno != 0 || end == argv[1] || *end != '\0' || req_bytes < sizeof(uint64_t)) {
        fprintf(stderr, "invalid array size: %s\n", argv[1]);
        return 2;
    }
    size_t n = (size_t)(req_bytes / sizeof(uint64_t));
    if ((unsigned long long)n != req_bytes / sizeof(uint64_t) || n == 0) {
        fprintf(stderr, "array size out of range: %s\n", argv[1]);
        return 2;
    }

    uint64_t *a = (uint64_t *)malloc(n * sizeof(uint64_t));
    uint64_t *b = (uint64_t *)malloc(n * sizeof(uint64_t));
    if (a == NULL || b == NULL) {
        fprintf(stderr, "allocation failed for %zu elements\n", n);
        free(a);
        free(b);
        return 1;
    }

    for (size_t i = 0; i < n; i++) {
        uint64_t v = (uint64_t)i * 6364136223846793005ULL + 1442695040888963407ULL;
        a[i] = v;
        b[i] = ~v;
    }

    puts("ready");
    if (fflush(stdout) != 0) {
        free(a);
        free(b);
        return 1;
    }

    int64_t start_ns = monotonic_ns();
    uint64_t bytes_moved = 0;
    volatile uint64_t sink = 0;
    uint64_t step = 1;
    const size_t chunk = 65536;
    size_t pos = 0;
    int dir = 0;

    for (;;) {
        size_t len = n - pos;
        if (len > chunk) {
            len = chunk;
        }
        uint64_t *dst = dir == 0 ? a : b;
        const uint64_t *src = dir == 0 ? b : a;
        uint64_t acc = step;
        for (size_t i = 0; i < len; i++) {
            uint64_t v = src[pos + i] + acc;
            dst[pos + i] = v;
            acc ^= v;
        }
        sink = acc;
        bytes_moved += (uint64_t)len * 2ULL * (uint64_t)sizeof(uint64_t);
        step += 0x9e3779b97f4a7c15ULL;
        pos += len;
        if (pos >= n) {
            pos = 0;
            dir ^= 1;
        }
        if (stdin_closed()) {
            break;
        }
    }

    int64_t elapsed_ns = monotonic_ns() - start_ns;
    if (elapsed_ns < 0) {
        elapsed_ns = 0;
    }
    (void)sink;
    printf("%llu %lld\n", (unsigned long long)bytes_moved, (long long)elapsed_ns);
    fflush(stdout);
    free(a);
    free(b);
    return 0;
}
