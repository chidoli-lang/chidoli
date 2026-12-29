#include <pthread.h>
#include <signal.h>
#include <sys/mman.h>
#ifndef __has_feature
#define __has_feature(x) 0
#endif
#if defined(__SANITIZE_ADDRESS__) || __has_feature(address_sanitizer)
#define CHD_ASAN 1
#else
#define CHD_ASAN 0
#endif

#define CHD_REGION_SIZE (CHD_ARENA_BUDGET + (INT64_C(24) << 20))
static uint8_t *chd_region;
#if !CHD_ASAN
static _Atomic uintptr_t chd_region_low, chd_region_high;
#endif

/* CHD_PROCESS_ARENA */
    if (chd_cap > CHD_ARENA_BUDGET - chd_open)
        chd_stop("R0502", chd_line, chd_column, "arena budget exceeded");
    if (chd_region == NULL) {
        int chd_flags = MAP_PRIVATE | MAP_ANON;
#ifdef __linux__
        chd_flags |= MAP_NORESERVE;
#endif
        void *chd_mapping = mmap(NULL, CHD_REGION_SIZE, PROT_READ | PROT_WRITE, chd_flags, -1, 0);
        if (chd_mapping == MAP_FAILED) _Exit(104);
        chd_region = chd_mapping;
#if !CHD_ASAN
        atomic_store_explicit(&chd_region_low, (uintptr_t)chd_region, memory_order_relaxed);
        atomic_store_explicit(&chd_region_high, (uintptr_t)(chd_region + CHD_REGION_SIZE), memory_order_relaxed);
#endif
    }
/* CHD_PROCESS_OPTIONS */
// On macOS UBSan otherwise aborts instead of using its configured exit code.
const char *__ubsan_default_options(void) { return "halt_on_error=1:exitcode=102:abort_on_error=0"; }
