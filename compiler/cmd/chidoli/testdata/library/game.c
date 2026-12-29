#define _POSIX_C_SOURCE 200809L
#include "game.h"
#include "other.h"
#include <assert.h>
#include <locale.h>
#include <pthread.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

#undef EOF

static pthread_mutex_t lock = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t changed = PTHREAD_COND_INITIALIZER;
static int phase;

int64_t host_call(void) {
    int64_t n = -123;
    assert(game_clock(&n) == -1 && n == -123);
    assert(game_start(NULL, -1, 0) == -1);
    assert(EOF(&n) == 0 && n == 1000); // Another library can run.
    assert(pthread_mutex_lock(&lock) == 0);
    phase = 1;
    assert(pthread_cond_signal(&changed) == 0);
    while (phase != 2)
        assert(pthread_cond_wait(&changed, &lock) == 0);
    assert(pthread_mutex_unlock(&lock) == 0);
    return 23;
}

void host_empty(const uint8_t *text, int64_t text_len, int64_t *numbers, int64_t numbers_len) {
    assert(text != NULL && text_len == 0);
    assert(numbers != NULL && numbers_len == 0);
}

static void *call_host(void *unused) {
    (void)unused;
    int64_t n = -1;
    assert(game_host(&n) == 0 && n == 23);
    return NULL;
}

static void busy(void) {
    pthread_t thread;
    assert(pthread_create(&thread, NULL, call_host, NULL) == 0);
    assert(pthread_mutex_lock(&lock) == 0);
    while (phase != 1)
        assert(pthread_cond_wait(&changed, &lock) == 0);
    // Neither a refused start nor a refused export can unlock the active call.
    assert(game_start(NULL, 0, 1048576) == -1);
    assert(game_clock(NULL) == -1);
    assert(game_clock(NULL) == -1);
    phase = 2;
    assert(pthread_cond_signal(&changed) == 0);
    assert(pthread_mutex_unlock(&lock) == 0);
    assert(pthread_join(thread, NULL) == 0);
}

static void *calls(void *unused) {
    (void)unused;
    void *block = malloc(65536), *other = malloc(65536), *third = malloc(65536);
    void *moved = malloc(65536), *foreign = malloc(65536), *work = malloc(1024);
    assert(block && other && third && moved && foreign && work);
    struct World *w = NULL, *v = NULL, *z = NULL;
    struct Other *different = NULL;
    struct Foreign *from_elsewhere = NULL;
    int64_t n = -123;
    const int64_t stack = 1048576;

    // 35.6 and 35.7, including the consecutive calls in the specification.
    assert(game_open(block, 65536, 1, &w) == -2 && w == NULL);
    assert(game_step(NULL, true, NULL) == -2);
    assert(game_start((void *)1, -1, 0) == -4);
    assert(game_start((void *)(UINTPTR_MAX - 15), 16, stack) == -4);
    assert(game_start(work, 1073741825, stack) == -4);
    assert(game_start(NULL, 1, stack) == -3);
    assert(game_start((unsigned char *)work + 1, 0, 0) == -3);
    assert(game_start(work, 1024, stack) == 0);
    assert(game_open(block, 65536, 1, &w) == 0 && (void *)w == block);
    assert(game_open(other, 65536, 1, &v) == 0 && (void *)v == other);
    assert(game_step(w, true, &n) == 0 && n == 1);
    assert(game_step(NULL, true, &n) == -3);
    assert(game_step(w, true, (int64_t *)w) == -6);
    assert(game_step(w, true, &n) == 506 && n == 1);
    assert(game_step(w, false, &n) == -7);
    assert(game_step(v, false, &n) == 0 && n == 0);
    assert(game_open(block, 65536, -1, &w) == 501 && (void *)w == block);
    assert(game_open(block, 65536, 1, &w) == 0);
    assert(game_step(w, false, &n) == 0 && n == 0);

    // A refused opening preserves the previous world and its result slot.
    assert(game_open(block, 79, 64, &w) == -4 && (void *)w == block);
    assert(game_open(block, 65536, 1, (struct World **)((char *)block + 65528)) == -6);
    assert(game_open(work, 1024, 1, &w) == -6 && (void *)w == block);
    assert(game_frame(w, &n) == 0 && n == 1);
    assert(game_open(third, 1871, 64, &z) == 503 && z == NULL);
    assert(game_open(third, 1872, 64, &z) == 0 && (void *)z == third);
    assert(game_frame(z, (int64_t *)((char *)third + 1864)) == -6);
    assert(game_oops(v) == 301);
    assert(game_frame(v, &n) == 0 && n == 1);

    // Only the head is inspected for these refusals.
    memcpy(moved, block, 32);
    assert(game_frame(moved, NULL) == -7);
    struct Big *big = NULL;
    assert(game_big(moved, 65536, &big) == 0 && (void *)big == moved);
    assert(game_big_check(big, &n) == 0 && n == 20);
    assert(game_other(block, 65536, &different) == 0 && (void *)different == block);
    assert(game_frame((struct World *)different, &n) == -7);
    assert(game_inspect(different, &n) == 0 && n == 17);
    assert(other_start(NULL, 0, stack) == 0);
    assert(EOF(&n) == 0 && n == 0);
    assert(other_open(foreign, 65536, &from_elsewhere) == 0);
    assert(game_frame((struct World *)from_elsewhere, &n) == -7);
    assert(game_open(block, 65536, 1, &w) == 0);

    uint8_t invalid[] = {0xed, 0xa0, 0x80};
    uint8_t valid[] = {0xc2, 0xb1};
    int64_t pair[2] = {4, 7};
    int64_t one = 3;
    assert(game_border((void *)1, -1, NULL, -1, NULL, NULL) == -4);
    assert(game_border(NULL, 1, NULL, -1, NULL, NULL) == -3);
    assert(game_border(invalid, 3, NULL, -1, NULL, NULL) == -5);
    assert(game_border((void *)(UINTPTR_MAX - 1), 2, NULL, 0, &pair, &n) == -4);
    assert(game_border(NULL, 0, NULL, 134217729, NULL, NULL) == -4);
    assert(game_border(NULL, 0, (void *)1, 0, NULL, NULL) == -3);
    assert(game_border(NULL, 0, &pair[1], 1, &pair, NULL) == -3);
    assert(game_border(NULL, 0, &pair[1], 1, &pair, &n) == -6 && pair[1] == 7);
    assert(game_border(NULL, 0, &one, 1, &pair, &one) == -6 && one == 3);
    assert(game_border(NULL, 0, NULL, 0, &pair, work) == -6);
    assert(game_border(valid, 2, &one, 1, &pair, &n) == 0 && n == 10 && one == 4);
    assert(game_border(NULL, 0, NULL, 0, &pair, &n) == 0 && n == 7);
    assert(game_empty(NULL, 0, NULL, 0) == 0);
    assert(game_twice(&one, &one, &n) == 0 && n == 8);

    assert(game_room(-1, -1, &n) == 501 && n == 8);
    assert(game_room(1024, 1, &n) == 502 && n == 8);
    assert(game_room(1024, 0, &n) == 0 && n == 0);
    assert(game_try(&one, &n) == 0 && n == 502 && one == 4);
    assert(game_clock(&n) == 0 && n == 0);
    assert(game_start(work, 8, stack) == 0);
    assert(game_room(1, 1, &n) == 502);
    assert(game_start(work, 9, -1) == -8);
    assert(game_room(1, 1, &n) == 502);
    assert(game_start(work, 9, stack) == 0);
    assert(game_room(1, 1, &n) == 0 && n == 0);
    assert(game_start(NULL, 0, stack) == 0);
    assert(game_room(0, 0, &n) == 0 && n == 0);
    assert(game_room(0, 1, &n) == 502 && n == 0);
    assert(game_clock(&n) == 0 && n == 1000);
    assert(game_frame(v, &n) == 0 && n == 1);
    busy();
    assert(game_clock(&n) == 0 && n == 2000);

    // Output failure in either print path bypasses the attempt.
    assert(game_start(work, 1024, stack) == 0);
    struct sigaction old, ignore = {.sa_handler = SIG_IGN};
    assert(sigemptyset(&ignore.sa_mask) == 0);
    assert(sigaction(SIGPIPE, &ignore, &old) == 0 && old.sa_handler != SIG_IGN);
    int broken[2];
    assert(pipe(broken) == 0 && close(broken[0]) == 0);
    int saved = dup(STDOUT_FILENO);
    assert(saved >= 0 && dup2(broken[1], STDOUT_FILENO) == STDOUT_FILENO);
    assert(close(broken[1]) == 0);
    n = -123;
    assert(game_output(w, v, z, &one, true, true, &n) == -103 && n == -123 && one == 5);
    assert(game_frame(w, &n) == -7 && game_frame(v, &n) == -7);
    assert(game_frame(z, &n) == 0 && n == 0);
    assert(game_room(1024, 0, &n) == 0 && n == 0);
    assert(game_oops(z) == 301); // The abandoned attempt's jump target is dead.
    assert(game_open(block, 65536, 1, &w) == 0);
    assert(game_open(other, 65536, 1, &v) == 0);
    assert(game_output(w, v, z, &one, false, false, &n) == -103 && n == 0 && one == 6);
    assert(game_frame(w, &n) == -7 && game_frame(v, &n) == -7);
    assert(dup2(saved, STDOUT_FILENO) == STDOUT_FILENO && close(saved) == 0);
    assert(sigaction(SIGPIPE, &old, NULL) == 0);
    assert(game_try(&one, &n) == 0 && n == 502 && one == 6);

    // Exercise a decimal-comma locale when one is installed.
    const char *locales[] = {"de_DE.UTF-8", "fr_FR.UTF-8", "de_DE.utf8", "fr_FR.utf8"};
    bool comma = false;
    for (size_t i = 0; i < sizeof locales / sizeof locales[0]; ++i) {
        if (setlocale(LC_NUMERIC, locales[i]) && strcmp(localeconv()->decimal_point, ",") == 0) {
            comma = true;
            break;
        }
    }
    if (comma) fputs("decimal comma tested\n", stderr);
    assert(game_print() == 0);

    free(block);
    free(other);
    free(third);
    free(moved);
    free(foreign);
    free(work);
    return NULL;
}

int main(void) {
    // Force a known initial disposition despite the test runner's environment.
    assert(signal(SIGPIPE, SIG_DFL) != SIG_ERR);
#ifdef CHD_TEST_ASAN
    pthread_attr_t attr;
    pthread_t thread;
    assert(pthread_attr_init(&attr) == 0);
    assert(pthread_attr_setstacksize(&attr, (size_t)8 << 30) == 0);
    assert(pthread_create(&thread, &attr, calls, NULL) == 0);
    assert(pthread_attr_destroy(&attr) == 0);
    assert(pthread_join(thread, NULL) == 0);
#else
    calls(NULL);
#endif
    return 0;
}
