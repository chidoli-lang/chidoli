#ifdef __APPLE__
#include <sys/sysctl.h>
#elif defined(__linux__)
#include <dirent.h>
#endif

static atomic_flag chd_fatal = ATOMIC_FLAG_INIT;

static void chd_claim_fatal(void) {
    // The winner writes the only diagnostic and exits the whole process.
    if (atomic_flag_test_and_set_explicit(&chd_fatal, memory_order_relaxed))
        for (;;) pause();
}

/* CHD_THREAD_RUNTIME */
enum {
    CHD_MAX_THREADS = 64, CHD_IDLE_SPINS = 12000, CHD_JOIN_SPINS = 512,
    CHD_SIGNAL_STACK = 64 * 1024
};

enum {
    CHD_BOOT, CHD_UNAVAILABLE, CHD_IDLE, CHD_ASLEEP,
    CHD_OFFERED, CHD_RUNNING, CHD_WAITED, CHD_SHUTDOWN
};

typedef struct {
    const chd_parallel_site *site;
    const void *captures;
    int64_t n, size, count;
    _Atomic uint64_t next;
} chd_job;

typedef struct { int64_t index; chd_part_stop stop; } chd_part_result;

typedef struct {
    alignas(128) _Atomic int state;
    pthread_mutex_t mutex;
    pthread_cond_t cond;
    pthread_t thread;
    void *mapping;
    unsigned char *alternate;
    size_t mapping_size;
#if !CHD_ASAN
    _Atomic uintptr_t guard_low, guard_high;
#endif
    chd_run_state run;
    chd_part_result result;
} chd_worker;

static chd_worker chd_workers[CHD_MAX_THREADS - 1];
static int chd_worker_count, chd_part_order;
static chd_job *chd_active_job;
static pthread_key_t chd_run_key;
static bool chd_has_run_key;
static chd_run_state chd_main_run = {.budget = CHD_MAIN_BUDGET};

static chd_run_state *chd_current_run(void) {
    chd_run_state *run = chd_has_run_key ? pthread_getspecific(chd_run_key) : NULL;
    return run ? run : &chd_main_run;
}

static inline void chd_pause_cpu(void) {
#if defined(__x86_64__) || defined(__i386__)
    __builtin_ia32_pause();
#elif defined(__aarch64__)
    __asm__ __volatile__("yield" ::: "memory");
#else
    atomic_signal_fence(memory_order_seq_cst);
#endif
}

static void chd_sync(int error) {
    if (error) chd_fail("internal error: could not synchronize parallel threads\n");
}

static void chd_wake(chd_worker *worker) {
    chd_sync(pthread_mutex_lock(&worker->mutex));
    chd_sync(pthread_cond_signal(&worker->cond));
    chd_sync(pthread_mutex_unlock(&worker->mutex));
}

static void chd_wait(chd_worker *worker, int state) {
    while (atomic_load_explicit(&worker->state, memory_order_acquire) == state)
        chd_sync(pthread_cond_wait(&worker->cond, &worker->mutex));
}

static void chd_work(chd_job *job, bool shared, chd_part_result *result) {
    // Each participant can overshoot count only once. With count <= INT64_MAX
    // and at most 64 participants, even those unsigned increments cannot wrap.
    for (uint64_t step = 0;; ++step) {
        uint64_t ticket = shared ? atomic_fetch_add_explicit(&job->next, 1, memory_order_relaxed) : step;
        if (ticket >= (uint64_t)job->count) return;
        int64_t k = (int64_t)ticket;
        int64_t index = k;
        if (chd_part_order == 1) index = job->count - 1 - k;
        if (chd_part_order == 2) index = k % 2 ? k / 2 : job->count - 1 - k / 2;
        int64_t start = index * job->size;
        int64_t left = job->n - start;
        chd_part_args args = {job->captures, index, start, left < job->size ? left : job->size};
        chd_part_stop stop = chd_run_part(job->site, &args);
        if (stop.code && (!result->stop.code || index < result->index))
            *result = (chd_part_result){index, stop};
    }
}

static void *chd_worker_main(void *arg) {
    chd_worker *worker = arg;
    bool ready = pthread_setspecific(chd_run_key, &worker->run) == 0;
#if !CHD_ASAN
    stack_t alternate = {.ss_sp = worker->alternate, .ss_size = CHD_SIGNAL_STACK};
    ready = ready && sigaltstack(&alternate, NULL) == 0;
#endif
    chd_sync(pthread_mutex_lock(&worker->mutex));
    atomic_store_explicit(&worker->state, ready ? CHD_IDLE : CHD_UNAVAILABLE, memory_order_release);
    chd_sync(pthread_cond_signal(&worker->cond));
    chd_sync(pthread_mutex_unlock(&worker->mutex));
    if (!ready) return NULL;

    for (unsigned spins = 0;;) {
        int state = atomic_load_explicit(&worker->state, memory_order_relaxed);
        if (state == CHD_SHUTDOWN) return NULL;
        if (state == CHD_OFFERED &&
            atomic_compare_exchange_strong_explicit(&worker->state, &state, CHD_RUNNING,
                                                    memory_order_acquire, memory_order_relaxed)) {
            // Read the job only after taking the current offer. A worker delayed
            // across statements may take a newer offer, but its acquire then
            // sees the job published by that offer. The caller withdraws unclaimed
            // offers and waits for all running workers before retiring its job.
            chd_work(chd_active_job, true, &worker->result);
            if (atomic_exchange_explicit(&worker->state, CHD_IDLE, memory_order_release) == CHD_WAITED)
                chd_wake(worker);
            spins = 0;
        } else if (++spins == CHD_IDLE_SPINS) {
            chd_sync(pthread_mutex_lock(&worker->mutex));
            state = CHD_IDLE;
            // Publish sleep under the mutex, then check again in chd_wait.
            // An offer either precedes the CAS or wakes us under this mutex.
            if (atomic_compare_exchange_strong_explicit(&worker->state, &state, CHD_ASLEEP,
                                                        memory_order_release, memory_order_relaxed))
                chd_wait(worker, CHD_ASLEEP);
            chd_sync(pthread_mutex_unlock(&worker->mutex));
            spins = 0;
        } else {
            chd_pause_cpu();
        }
    }
}

static void chd_finish_work(chd_worker *worker) {
    int state = CHD_OFFERED;
    // A withdrawn offer never ran. Otherwise observe the worker's release
    // of IDLE (or its subsequent ASLEEP) before reading the part's writes.
    if (atomic_compare_exchange_strong_explicit(&worker->state, &state, CHD_IDLE,
                                                memory_order_acquire, memory_order_acquire))
        return;
    for (unsigned spins = 0; state == CHD_RUNNING && spins < CHD_JOIN_SPINS; ++spins) {
        chd_pause_cpu();
        state = atomic_load_explicit(&worker->state, memory_order_acquire);
    }
    if (state != CHD_RUNNING) return;

    chd_sync(pthread_mutex_lock(&worker->mutex));
    if (atomic_compare_exchange_strong_explicit(&worker->state, &state, CHD_WAITED,
                                                memory_order_acq_rel, memory_order_acquire))
        chd_wait(worker, CHD_WAITED);
    chd_sync(pthread_mutex_unlock(&worker->mutex));
}

static __attribute__((noinline)) void chd_parallel(const chd_parallel_site *site,
        const void *captures, int64_t n, int64_t size, int64_t count) {
    chd_run_state *run = chd_current_run();
    if (run->used[0] + CHD_PART_BUDGET > run->budget)
        chd_stop("R0401", site->line, site->column, "stack budget exceeded");
    if (count == 0) return;

    int workers = count <= chd_worker_count ? (int)(count - 1) : chd_worker_count;
    chd_job job = {site, captures, n, size, count, 0};
    if (workers != 0) {
        chd_active_job = &job;
        for (int i = 0; i < workers; ++i) {
            chd_worker *worker = &chd_workers[i];
            worker->result = (chd_part_result){0};
            if (atomic_exchange_explicit(&worker->state, CHD_OFFERED, memory_order_acq_rel) == CHD_ASLEEP)
                chd_wake(worker);
        }
    }

    chd_run_state caller = *run;
    chd_part_result first = {0};
    chd_work(&job, workers != 0, &first);
    *run = caller;
    for (int i = 0; i < workers; ++i) {
        chd_worker *worker = &chd_workers[i];
        chd_finish_work(worker);
        chd_part_result result = worker->result;
        if (result.stop.code && (!first.stop.code || result.index < first.index)) first = result;
    }
    if (workers != 0) chd_active_job = NULL;
    if (first.stop.code) chd_stop(first.stop.code, first.stop.line, first.stop.column, first.stop.text);
}

static int chd_core_count(void) {
#ifdef __APPLE__
    int cores;
    size_t size = sizeof cores;
    if (sysctlbyname("hw.physicalcpu", &cores, &size, NULL, 0) == 0 && size == sizeof cores && cores > 0)
        return cores;
#elif defined(__linux__)
    const char *root = "/sys/devices/system/cpu";
    DIR *dir = opendir(root);
    if (!dir) return 1;
    int leaders[CHD_MAX_THREADS], count = 0;
    struct dirent *entry;
    while (count < CHD_MAX_THREADS && (entry = readdir(dir)) != NULL) {
        int cpu, leader;
        char tail, path[128];
        if (sscanf(entry->d_name, "cpu%d%c", &cpu, &tail) != 1 || cpu < 0) continue;
        snprintf(path, sizeof path, "%s/cpu%d/topology/thread_siblings_list", root, cpu);
        FILE *file = fopen(path, "r");
        bool known = file && fscanf(file, "%d", &leader) == 1 && leader >= 0;
        if (file) fclose(file);
        if (!known) {
            snprintf(path, sizeof path, "%s/cpu%d/online", root, cpu);
            file = fopen(path, "r");
            int online;
            bool offline = file && fscanf(file, "%d", &online) == 1 && online == 0;
            if (file) fclose(file);
            if (offline) continue;
            count = 0;
            break;
        }
        int i = 0;
        while (i < count && leaders[i] != leader) ++i;
        if (i == count) leaders[count++] = leader;
    }
    closedir(dir);
    if (count != 0) return count;
#endif
    return 1;
}

static int chd_thread_count(void) {
    const char *text = getenv("CHIDOLI_THREADS");
    if (text && text[0] >= '1' && text[0] <= '9') {
        int n = text[0] - '0';
        if (!text[1]) return n;
        if (text[1] >= '0' && text[1] <= '9' && !text[2]) {
            n = n * 10 + (text[1] - '0');
            if (n <= CHD_MAX_THREADS) return n;
        }
    }
    int cores = chd_core_count();
    return cores < CHD_MAX_THREADS ? cores : CHD_MAX_THREADS;
}

static void chd_release_worker(chd_worker *worker) {
#if !CHD_ASAN
    atomic_store_explicit(&worker->guard_high, 0, memory_order_release);
#endif
    if (worker->mapping != MAP_FAILED) munmap(worker->mapping, worker->mapping_size);
    pthread_cond_destroy(&worker->cond);
    pthread_mutex_destroy(&worker->mutex);
}

static bool chd_start_worker(chd_worker *worker, size_t guard_size) {
    if (pthread_mutex_init(&worker->mutex, NULL) != 0) return false;
    if (pthread_cond_init(&worker->cond, NULL) != 0) {
        pthread_mutex_destroy(&worker->mutex);
        return false;
    }
#if CHD_ASAN
    size_t stack_size = (size_t)8 << 30;
#else
    size_t stack_size = (size_t)12 << 20;
#endif
    worker->mapping_size = guard_size + stack_size + (CHD_ASAN ? 0 : CHD_SIGNAL_STACK);
    worker->mapping = mmap(NULL, worker->mapping_size, PROT_NONE, MAP_PRIVATE | MAP_ANON, -1, 0);
    if (worker->mapping == MAP_FAILED) goto refused;
    unsigned char *stack = (unsigned char *)worker->mapping + guard_size;
    worker->alternate = stack + stack_size;
    if (mprotect(stack, worker->mapping_size - guard_size, PROT_READ | PROT_WRITE) != 0) goto refused;
#if !CHD_ASAN
    atomic_store_explicit(&worker->guard_low, (uintptr_t)worker->mapping, memory_order_relaxed);
    atomic_store_explicit(&worker->guard_high, (uintptr_t)stack, memory_order_release);
#endif
    pthread_attr_t attr;
    if (pthread_attr_init(&attr) != 0) goto refused;
    int error = pthread_attr_setstack(&attr, stack, stack_size);
    if (!error) error = pthread_create(&worker->thread, &attr, chd_worker_main, worker);
    pthread_attr_destroy(&attr);
    if (error) goto refused;

    chd_sync(pthread_mutex_lock(&worker->mutex));
    chd_wait(worker, CHD_BOOT);
    bool ready = atomic_load_explicit(&worker->state, memory_order_relaxed) != CHD_UNAVAILABLE;
    chd_sync(pthread_mutex_unlock(&worker->mutex));
    if (ready) return true;
    chd_sync(pthread_join(worker->thread, NULL));

refused:
    chd_release_worker(worker);
    return false;
}

static void chd_pool_start(void) {
    const char *parts = getenv("CHIDOLI_PARTS");
    if (parts && strcmp(parts, "reverse") == 0) chd_part_order = 1;
    if (parts && strcmp(parts, "mixed") == 0) chd_part_order = 2;
    int threads = chd_thread_count();
    if (threads == 1) return;
#ifdef __APPLE__
    size_t guard_size = (size_t)4 << 20;
#else
    long page = sysconf(_SC_PAGESIZE);
    if (page <= 0) return;
    size_t guard_size = (size_t)page;
#endif
    if (pthread_key_create(&chd_run_key, NULL) != 0) return;
    chd_has_run_key = true;

    sigset_t mask, original;
    sigfillset(&mask);
    sigdelset(&mask, SIGSEGV);
    sigdelset(&mask, SIGBUS);
    sigdelset(&mask, SIGFPE);
    sigdelset(&mask, SIGILL);
    sigdelset(&mask, SIGABRT);
    sigdelset(&mask, SIGTRAP);
    chd_sync(pthread_sigmask(SIG_SETMASK, &mask, &original));
    // The caller still has C's initial floating-point environment, which
    // pthread_create copies to each worker along with the signal mask.
    while (chd_worker_count < threads - 1 && chd_start_worker(&chd_workers[chd_worker_count], guard_size))
        ++chd_worker_count;
    chd_sync(pthread_sigmask(SIG_SETMASK, &original, NULL));
    if (chd_worker_count == 0) {
        pthread_key_delete(chd_run_key);
        chd_has_run_key = false;
    }
}

static void chd_pool_finish(void) {
    for (int i = 0; i < chd_worker_count; ++i) {
        chd_worker *worker = &chd_workers[i];
        if (atomic_exchange_explicit(&worker->state, CHD_SHUTDOWN, memory_order_release) == CHD_ASLEEP)
            chd_wake(worker);
    }
    for (int i = 0; i < chd_worker_count; ++i) {
        chd_worker *worker = &chd_workers[i];
        chd_sync(pthread_join(worker->thread, NULL));
        chd_release_worker(worker);
    }
    if (chd_has_run_key) pthread_key_delete(chd_run_key);
}

#if !CHD_ASAN
static bool chd_worker_guard(uintptr_t address) {
    for (int i = 0; i < CHD_MAX_THREADS - 1; ++i) {
        uintptr_t high = atomic_load_explicit(&chd_workers[i].guard_high, memory_order_acquire);
        if (address < high &&
            address >= atomic_load_explicit(&chd_workers[i].guard_low, memory_order_relaxed)) return true;
    }
    return false;
}

static void chd_check_worker_guards(void) {
    for (int i = 0; i < CHD_MAX_THREADS - 1; ++i) {
        if (!atomic_is_lock_free(&chd_workers[i].guard_low) || !atomic_is_lock_free(&chd_workers[i].guard_high))
            chd_fail("internal error: signal address atomics are not lock-free\n");
    }
}
#endif
