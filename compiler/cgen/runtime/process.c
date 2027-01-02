
#line 1 "<chidoli runtime>"

#if !CHD_ASAN
static _Atomic uintptr_t chd_guard_low, chd_guard_high;
static alignas(max_align_t) unsigned char chd_altstack[64 * 1024];

static void chd_signal_handler(int chd_sig, siginfo_t *chd_info, void *chd_context) {
    (void)chd_sig;
    (void)chd_context;
    /* CHD_FATAL_SIGNAL */
    uintptr_t chd_address = (uintptr_t)chd_info->si_addr;
    uintptr_t chd_region_start = atomic_load_explicit(&chd_region_low, memory_order_relaxed);
    uintptr_t chd_region_end = atomic_load_explicit(&chd_region_high, memory_order_relaxed);
    if (chd_region_start <= chd_address && chd_address < chd_region_end) _exit(104);
    uintptr_t chd_low = atomic_load_explicit(&chd_guard_low, memory_order_relaxed);
    uintptr_t chd_high = atomic_load_explicit(&chd_guard_high, memory_order_relaxed);
    ssize_t chd_written;
    if (CHD_GUARD_TEST) {
        static const char chd_message[] = "internal error: stack overflow\n";
        chd_written = write(STDERR_FILENO, chd_message, sizeof chd_message - 1);
    } else {
        static const char chd_message[] = "internal error: unexpected signal\n";
        chd_written = write(STDERR_FILENO, chd_message, sizeof chd_message - 1);
    }
    // The diagnostic is best effort. Exit even if the write fails.
    (void)chd_written;
    _exit(3);
}

static void chd_setup_handler(void) {
    stack_t chd_alternate = {.ss_sp = chd_altstack, .ss_size = sizeof chd_altstack};
    struct sigaction chd_action = {0};
    chd_action.sa_sigaction = chd_signal_handler;
    chd_action.sa_flags = SA_SIGINFO | SA_ONSTACK;
    if (CHD_HANDLER_MASK(&chd_action.sa_mask) != 0 || sigaltstack(&chd_alternate, NULL) != 0 ||
        sigaction(SIGSEGV, &chd_action, NULL) != 0 || sigaction(SIGBUS, &chd_action, NULL) != 0)
        chd_fail("internal error: could not install stack signal handler\n");
}
#endif

static void *chd_start(void *chd_unused) {
    (void)chd_unused;
#if !CHD_ASAN
    chd_setup_handler();
#endif
    chd_init_globals();
    chd_begin_run(CHD_MAIN_COST);
    /* CHD_POOL_START */
    chdu_main();
    /* CHD_REPLAY_FINISH */
    /* CHD_POOL_FINISH */
    return NULL;
}

int main(CHD_MAIN_PARAMS) {
    if (signal(SIGPIPE, SIG_IGN) == SIG_ERR || signal(SIGXFSZ, SIG_IGN) == SIG_ERR)
        chd_fail("internal error: could not ignore output signals\n");
    /* CHD_TRACE_BEGIN */
#ifdef __APPLE__
    size_t chd_guard_size = (size_t)64 << 20;
#else
    long chd_page = sysconf(_SC_PAGESIZE);
    if (chd_page <= 0) chd_fail("internal error: could not read page size\n");
    size_t chd_guard_size = (size_t)chd_page;
#endif

#if defined(__APPLE__) && !CHD_ASAN
    size_t chd_total = (size_t)328 << 20;
    if (pthread_get_stacksize_np(pthread_self()) != chd_total)
        chd_fail("internal error: unexpected main stack size\n");
    uintptr_t chd_top_address = (uintptr_t)pthread_get_stackaddr_np(pthread_self());
    char *chd_mapping = (char *)(chd_top_address - chd_total);
    if (mprotect(chd_mapping, chd_guard_size, PROT_NONE) != 0)
        chd_fail("internal error: could not protect program stack\n");
#else
#if CHD_ASAN
    size_t chd_stack_size = (size_t)8 << 30;
#else
    size_t chd_stack_size = (size_t)264 << 20;
#endif
    size_t chd_mapping_size = chd_guard_size + chd_stack_size;
    char *chd_mapping = mmap(NULL, chd_mapping_size, PROT_NONE, MAP_PRIVATE | MAP_ANON, -1, 0);
    if (chd_mapping == MAP_FAILED ||
        mprotect(chd_mapping + chd_guard_size, chd_stack_size, PROT_READ | PROT_WRITE) != 0)
        chd_fail("internal error: could not allocate program stack\n");
#endif

#if !CHD_ASAN
    /* CHD_WORKER_GUARD_CHECK */
    if (!atomic_is_lock_free(&chd_guard_low) || !atomic_is_lock_free(&chd_guard_high) ||
        !atomic_is_lock_free(&chd_region_low) || !atomic_is_lock_free(&chd_region_high))
        chd_fail("internal error: signal address atomics are not lock-free\n");
    atomic_store_explicit(&chd_guard_low, (uintptr_t)chd_mapping, memory_order_relaxed);
    atomic_store_explicit(&chd_guard_high, (uintptr_t)(chd_mapping + chd_guard_size), memory_order_relaxed);
#endif

#if defined(__APPLE__) && !CHD_ASAN
    chd_start(NULL);
#else
    pthread_t chd_thread;
    pthread_attr_t chd_attr;
    if (pthread_attr_init(&chd_attr) != 0 ||
        pthread_attr_setstack(&chd_attr, chd_mapping + chd_guard_size, chd_stack_size) != 0 ||
        pthread_create(&chd_thread, &chd_attr, chd_start, NULL) != 0)
        chd_fail("internal error: could not start program thread\n");
    int chd_destroyed = pthread_attr_destroy(&chd_attr);
    (void)chd_destroyed;
    if (pthread_join(chd_thread, NULL) != 0)
        chd_fail("internal error: could not join program thread\n");
    int chd_unmapped = munmap(chd_mapping, chd_mapping_size);
    (void)chd_unmapped;
#endif
    return 0;
}
