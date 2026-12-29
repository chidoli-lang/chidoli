#include "stack.h"
#include <assert.h>
#include <stddef.h>
#include <pthread.h>

static void *calls(void *ignored) {
    (void)ignored;
    int64_t n = -9;
#ifdef CHD_TEST_BYTE_RESERVE
    assert(demo_start(NULL, 0, 87395) == -8);
    assert(demo_down(0, &n) == -2 && n == -9);
    assert(demo_start(NULL, 0, 87396) == 0);
    assert(demo_down(0, &n) == 0 && n == 0);
#else
    assert(demo_start(NULL, 0, 66915) == -8);
    assert(demo_down(0, &n) == -2 && n == -9);
    assert(demo_start(NULL, 0, 66916) == 0);
    assert(demo_down(0, &n) == 0 && n == 0);
    assert(demo_down(1, &n) == 401 && n == 0);
    assert(demo_start(NULL, 0, 65536 + 4 * 690 - 1) == 0);
    assert(demo_down(1, &n) == 401 && n == 0);
    assert(demo_start(NULL, 0, 1048576) == 0);
    assert(demo_down(711, &n) == 0 && n == 711);
    assert(demo_down(712, &n) == 401 && n == 711);
    assert(demo_down(2, &n) == 0 && n == 2);
#endif
    return NULL;
}

int main(void) {
    pthread_attr_t attr;
    pthread_t thread;
    assert(pthread_attr_init(&attr) == 0);
    assert(pthread_attr_setstacksize(&attr, 1052672) == 0);
    assert(pthread_create(&thread, &attr, calls, NULL) == 0);
    assert(pthread_attr_destroy(&attr) == 0);
    assert(pthread_join(thread, NULL) == 0);
    return 0;
}
