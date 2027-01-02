/* Prints the reserved and the resident memory of a process in KiB. It takes the
   place of ps, which a sandbox may refuse since it runs as the superuser. */
#include <errno.h>
#include <limits.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#if defined(__APPLE__)
#include <libproc.h>
#else
#include <unistd.h>
#endif

static int read_memory(int pid, unsigned long long *reserved, unsigned long long *resident) {
    errno = 0;
#if defined(__APPLE__)
    struct proc_taskinfo info;
    if (proc_pidinfo(pid, PROC_PIDTASKINFO, 0, &info, (int)sizeof(info)) != (int)sizeof(info)) {
        return -1;
    }
    *reserved = (unsigned long long)info.pti_virtual_size / 1024;
    *resident = (unsigned long long)info.pti_resident_size / 1024;
    return 0;
#else
    char path[64];
    snprintf(path, sizeof(path), "/proc/%d/statm", pid);
    FILE *f = fopen(path, "r");
    if (f == NULL) {
        return -1;
    }
    unsigned long long pages = 0, resident_pages = 0;
    int n = fscanf(f, "%llu %llu", &pages, &resident_pages);
    fclose(f);
    unsigned long long page_kib = (unsigned long long)sysconf(_SC_PAGESIZE) / 1024;
    *reserved = pages * page_kib;
    *resident = resident_pages * page_kib;
    return n == 2 ? 0 : -1;
#endif
}

int main(int argc, char **argv) {
    char *end = NULL;
    long pid = argc == 2 ? strtol(argv[1], &end, 10) : 0;
    if (pid <= 0 || pid > INT_MAX || *end != '\0') {
        fprintf(stderr, "usage: memory_sample PID\n");
        return 2;
    }
    unsigned long long reserved = 0, resident = 0;
    if (read_memory((int)pid, &reserved, &resident) != 0) {
        fprintf(stderr, "memory_sample: process %ld: %s\n", pid, errno != 0 ? strerror(errno) : "no figures");
        return 1;
    }
    printf("%llu %llu\n", reserved, resident);
    return 0;
}
