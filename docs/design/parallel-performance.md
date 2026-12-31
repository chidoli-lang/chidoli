# Parallel execution: checking, time and memory

The second part of [parallel.md](parallel.md), with the same numbers of points.

### 7. Checking

- The interpreter runs the parts in order. In a second run of the program from the start, it runs them in reverse. A difference is a hole in the rule of point 1.
- The compiled program runs with 1, 2, 3 and 8 threads, and with a mode for tests that mixes the order in which parts start. Output, exit code and each stop up to its column (12.5) must be those of the interpreter, with `--virtual-clock` or a replay. The values that the parts wrote must be the same too; as in a record, all NaNs count as one value and the two zeros as different (18.4). The values after a stop in a library are checked from C.
- ThreadSanitizer runs on all these programs, with Clang and GCC. The random programs of today get `parallel` statements.
- Faults put in on purpose, such as parts that overlap by one element or a missing release, must be found.

- **Tests at the limits of the stack.** The size of the stack that a library is told varies by one byte around each limit of point 10. It runs on a thread of C with the smallest aligned stack that covers this size and a guard page below, and the stack really used is measured as in 35.12.
  - A start with too little for the largest exported function gives -8, also if the statement would need less.
  - After a start that succeeds: the size of the formula runs the statement, one byte less gives R0401 there; also with no parts, and with `read_bytes` for the deepest type in a part.
  - With `U` of 63 MiB it runs with the largest budget; with the next larger `U` it gives R0401 with any stack.
  - For a part, in a program and in a library: its frame and all calls open in it cost 1 MiB together and run; the next larger sum gives R0401. The frame alone being too large does too.
  - All with Clang and GCC, and in a program on the calling thread and on another.

### 8. The first program

A flock of 100,000 birds on a grid, with two statements in each frame. In the first, each part reads all birds and the grid and writes its own forces. In the second, each part reads its own forces and moves its own birds. The grid is built between frames in the ordinary way. Neighbors are used while they are found, so no list is shared. A second workload divides the rows of a picture. Neither needs anything that a part may not do. A third is there for its load on memory: `a[i] = b[i] + k * c[i]` on arrays at least four times as large as the last cache.

### 9. Predictable time

Threads take the next part from one counter, in order; the calling thread works too. If `W` threads run all the time, a statement takes at most

    time of all parts / W + time of the longest part
    + number of parts × cost of taking one
    + cost of the checks before, of waking and of joining

Memory that the threads share can make the parts themselves slower. The program controls the longest part and the number of parts by `size`. The costs in the last two lines are measured on their own. Threads are made before `main` runs; no statement makes one or allocates.

**Not promised:** the operating system can take a processor away, and then the statement waits. Fewer threads than cores leave room for that.

### 10. Limits

- **Threads:** 1 to 64 run parts, the calling thread included. The default is the number of cores, not of hardware threads, at most 64, and 1 if it is not known. The environment variable `CHIDOLI_THREADS` sets another number from 1 to 64; any other value is ignored, since this setting may change nothing but speed. If the system refuses a thread or its memory, the program runs with fewer. That is settled before `main` runs.
- **Stack:** each part has a budget of 1 MiB, counted from 0 as in 11.3, on every thread. Its arguments are not counted in the function around the statement (11.3) but in a frame of the part, which is checked before it is made. Then the arguments are evaluated, and then the cost of the called function is checked as for each call (6.17). Beyond the budget the part stops with R0401. The statement needs 1 MiB of the budget of its caller, or stops with R0401 before any part, so the calling thread can run parts within its own budget. The C function for a part is checked as in 11.8.
- **Stack of a library:** its parts run on the thread of C, with the stack that C names at the start. `R` is that of 35.6, and `U` the costs (11.3) of all calls open at the statement, the exported function included. Two conditions hold, one after the other:

  1. The start needs `stack >= R + 4 × (largest cost of an exported function)`, or gives -8, as today.
  2. If a call then reaches the statement, it needs `U <= 63 MiB` and

         stack >= R + 4 × (U + 1,048,576)

     or stops there with R0401, before any part. Calls on the way to it are checked as today.

  `R` also covers the frames of the runtime that run the parts, and counts the types that parts read or write as bytes. `check --c-header` writes into the header the largest sum of costs along the calls from an exported function to a statement, or that such calls form a cycle. This is an upper bound for `U` without a cycle, since a path may never be taken. With it C can choose the stack.
- **Memory:** each thread besides the calling one has a stack of 12 MiB: four times the budget (11.8) and the 8 MiB that 14.7 keeps for the runtime, which also hold the functions for bytes (33.6). With its guard region and stack for signals, less than 13 MiB is reserved. The guard region of these stacks is small on both systems, so their C is compiled with checks that touch each page of a large frame (14.9, today only on Linux); if macOS cannot do this, its guard region is larger and the bound is stated anew. That is at most 91 MiB more for 8 threads and 819 MiB for 64. It is address space; the system gives memory only for what is touched. The list of threads has a fixed size. A program without `parallel` has none of this.

### 13. When it is fast enough

A trial in C (100,000 birds, parts of 1,024, GCC 15.2, a laptop with 8 cores and 16 hardware threads on x86-64, 150 frames, two runs) gave the following. It computes the forces and moves the birds in one pass, from one flock into another, so it is not yet the program of point 8:

| Threads | Median frame | Speed-up | 99% of frames within | Empty statement | The same after 2 ms idle |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 50.1 ms | 1.0 | 51.2 ms | 0 | 0.2 µs |
| 2 | 26.2 ms | 1.9 | 27.0 ms | 0.3 µs | 20 µs |
| 4 | 14.5 ms | 3.5 | 14.8 ms | 0.7 µs | 21 µs |
| 8 | 8.3 ms | 6.0 | 9.7 ms | 1.7 µs | 24 µs |
| 16 | 6.9 ms | 7.2 | 8.1 ms | 190–300 µs | 170–720 µs |

All birds were bit for bit the same for every number of threads and every size of the parts; the sum was the same for every number of threads and differed between sizes. With 8 threads, sizes from 64 to 4,096 took 7.8 to 9.0 ms; two parts of 50,000 took 25 ms. The row of 16 is why the default is the number of cores.

Proposed for acceptance, for the flock and the picture unless one is named. The first holds on every machine. The others are measured on the reference machine (D26), as far as it has the cores, as the median of five runs (D19), and all must be met:

1. Results are equal for 1, 2, 3, 4 and 8 threads.
2. With one thread, a program takes at most 1.05 times that with ordinary loops in place of `parallel`.
3. With 4 threads and with all cores, it is within 1.05 times C with the same parts, checks and way of sharing work; so is the third workload.
4. The flock is at least 3.0 times as fast with 4 threads as with one, and 5.0 times with 8.
5. A statement with one part for each thread, whose function only returns, takes at most 5 µs, and 50 µs after 2 ms without work, up to the number of cores.
6. With 4 threads, the 990th of 1,000 frame times in order is at most 1.25 times the 500th.

**Also measured and reported,** for the flock with 1 and 4 threads and all cores, in the program and in C:

- **Rare delays:** the 99.9th percentile (the 9,990th of 10,000 frame times in order) and the maximum, with the number of the frame.
- **Memory bandwidth:** the third workload, in bytes for each second and as speed-up, up to all cores. Then the flock while another process writes and reads large arrays all the time.
- **A long run:** 30 minutes without a pause. Median, 99.9th percentile and maximum of each minute, the reserved and resident memory of the process, and the clock of the processor where the system tells it. After the first minute the runtime must take no more memory from the system from frame to frame; resident memory is reported, since pages reserved before may still be touched for the first time. And the state after a fixed number of frames must be the same for every number of threads.

The first measurements of these say which limits make sense; the maintainer decides on them before the version is accepted. The maximum depends on the operating system most of all, so the same program in C is measured in turn with it.

**The programs in C are in the repository**, in `bench/`, beside the workloads: for each one the same parts, checks and way of sharing work. One command builds both sides, runs them in turn and compares the results bit for bit. It writes down the commit, the compilers and their flags, the system, the numbers of cores and threads, and every frame time. Input comes from a fixed seed. CI builds both and compares the results of a small size, without judging times. The program of the trial above goes there first, so that its table can be repeated.
