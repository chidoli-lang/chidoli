# Parallel execution: the design

A proposal for #1341. The maintainer decides on it; nothing here is in a specification yet. It is settled before v0.6.0 is frozen and implemented in the next larger version. Exact rules, codes and help texts belong to that specification.
Where goals conflict, this order holds: memory safety, determinism, agreement with the rules that exist, then speed.

## The form

```text
fn steer(forces: mut []Vec2, birds: ref []Bird, grid: ref Grid, first: i64) {
    for i in 0..forces.len {
        forces[i] = pull(birds, grid, first + i)
    }
}

fn step(forces: mut []Vec2, birds: ref []Bird, grid: ref Grid) {
    parallel part in parts(birds.len, 1024) {
        steer(mut forces[part], birds, grid, part.start)
    }
}
```

- `parts(n, size)` divides `0..n` into consecutive **parts** of `size` numbers; the last may be shorter. The program chooses `size`, never the machine.
- The block holds **one call** of a function of the program without a result. It is made once for each part.
- `forces[part]` is the piece of an array, slice, list or column with the indices of the part. It exists only as an argument of this call, so no variable ever holds a piece. The function gets an ordinary slice and is written and checked as today. The whole must have the length `n`; otherwise the statement stops before any part runs.
- `part.start` is the first index and `part.index` the number of the part, both `i64`. An element `mut sums[part.index]` takes one answer from each part; `sums` must have one element for each part.
- **What it means:** the calls behave as if made one after the other, in the order of the parts, with the rules for stops below. Threads change only the time.

## The points to settle

### 1. Memory safety

A `mut` argument is `x[part]`, or `x[part.index]`, of an `x` from outside. Every other argument is a copy or `ref`. All arguments of the call belong to one statement, so by 8.7 nothing else in it overlaps `x`. Different parts have different indices. So what one part writes, no other part reads or writes, and there is no data race. No annotation and no check at run time is needed but that of the length.

The rows of a pool can be divided (`mut world.birds.rows[part]`); `insert` and `remove` need the whole pool as `mut`, so no part can call them. D15 changes only here: a piece may be an argument of this one call. A piece of a whole `soa` slice waits, since its layout needs the length of the whole (21.8); its columns can be divided one by one.

**What a part may not reach**, through any calls: `print`, `clock_ns`, external functions, an `arena` statement, `attempt`, and `parallel` itself. The compiler checks this along the calls, as for `@noalloc` (29.3). Resources cannot be passed.

### 2. Determinism

The same input gives the same result, output and stop, whatever the number of threads. There is **no way to give this up**, not even with a mark. A form that does could be added later without changing programs; one that exists cannot be taken back.

### 3. Stops

**Every part runs until it ends or stops, also when another has stopped.** Then, if any stopped, the statement stops with the stop of the part with the lowest number. So the message does not depend on which was first in time, and neither does the memory: after a stop in a library, C still sees what was passed as `mut` (35.8). Ending the others early would leave it to chance how far they came. The price is the time of the remaining parts. A part that never ends keeps the statement from ending, with one thread as with many.

An `attempt` around a function with a `parallel` catches this stop and puts everything back, as today (34.4).

### 4. Allocation

A part takes no memory in the first version: all arenas together have one budget (11.6), and which part got the last bytes would depend on time. Room to work in is allocated before and divided, or is a local array. A budget for each part, written in the program, can be added later.

### 5. The state of a run (#1267)

| State in the C today | Then |
| --- | --- |
| The stack counter `chd_used` | One for each thread, set at the start of each part |
| Where a stop goes, and its code and place | One for each thread; the first by number is kept for the statement |
| Open arenas, handler of an attempt, number of pools made | One for all; no part can reach them |
| Record, replay, output, work block of a library | One for all; no part can reach them |
| The guard region (14.7) | One for each thread's stack |

### 6. Save, record, C

- `save` and `restore` run between `parallel` statements; a part cannot get a pool as `mut`.
- A record has no line from a part, so its order is that of today. A record made with one number of threads replays with any other.
- **A library makes no threads** in the first version: its parts run in order on the thread of C, with the same results. Letting C lend its threads is a separate question, and changes only speed.

### 7. Checking

- The interpreter runs the parts in order, and once more in reverse. A difference is a hole in the rule of point 1.
- The compiled program runs with 1, 2, 3 and 8 threads, and with a mode for tests that mixes the order in which parts start. Output, stop and memory must be equal to those of the interpreter.
- ThreadSanitizer runs on all these programs, with Clang and GCC. The random programs of today get `parallel` statements.
- Faults put in on purpose, such as parts that overlap by one element, must be found.

### 8. The first program

The flock of Appendix B with 100,000 birds on a grid: every part reads all birds and writes its own forces, then moves its own birds. A second workload divides the rows of a picture. Both need nothing that a part may not do.

### 9. Predictable time

Threads take the next part from one counter, in order; the calling thread works too. With `W` threads that all run, a statement takes at most

    time of all parts / W + time of the longest part + cost of the statement

(memory shared by the threads can make the parts themselves slower). So the longest part, which the program controls, limits the waiting. Threads are made before `main` runs; no statement makes one or allocates. **Not promised:** the operating system can take a processor away, and then the statement waits. Fewer threads than cores leave room for that.

### 10. Limits

- **Threads:** at most 64, by default one for each core, not for each hardware thread. The environment variable `CHIDOLI_THREADS` sets another number. If the system refuses some, the program runs with fewer.
- **Stack:** each part has a budget of 1 MiB, counted from 0 as in 11.3, whatever the thread. The statement needs 1 MiB of the budget of its caller, or stops with R0401, so parts can always run on the calling thread too.
- **Memory:** by 11.8 a real stack may be four times its budget: 4 MiB for each thread, with a guard region and a small fixed reserve. That is about 32 MiB for 8 threads and 256 MiB for 64, and nothing else. A program without `parallel` has no threads for it.

### 11. Floating point

Each thread has the environment with which C starts (rounding, subnormal numbers), and the flags of 14.9 hold, so each part computes the same bits on each thread. The language adds nothing up by itself: a sum over all parts is an ordinary loop over `sums`, in the order of the parts. Its bits depend on `size`, which is in the program, and never on the number of threads. It can differ in the last bits from one loop over everything, because additions are grouped in another way.

### 12. Deadlocks

They cannot be written: there are no locks, channels or other ways for one part to wait for another, and parts start no parts. Only the calling thread waits, for parts that are running. It takes parts itself, so the statement goes on with one thread too. The few lines of the runtime that wake threads are checked with ThreadSanitizer and by repeated runs with a time limit.

### 13. When it is fast enough

A trial in C (100,000 birds, parts of 1,024, GCC 15.2, a laptop with 8 cores and 16 hardware threads on x86-64, 150 frames, two runs) gave:

| Threads | Median frame | Speed-up | 99% of frames within | Empty statement | The same after 2 ms idle |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 50.1 ms | 1.0 | 51.2 ms | 0 | 0.2 µs |
| 2 | 26.2 ms | 1.9 | 27.0 ms | 0.3 µs | 20 µs |
| 4 | 14.5 ms | 3.5 | 14.8 ms | 0.7 µs | 21 µs |
| 8 | 8.3 ms | 6.0 | 9.7 ms | 1.7 µs | 24 µs |
| 16 | 6.9 ms | 7.2 | 8.1 ms | 190–300 µs | 170–720 µs |

All birds were bit for bit the same for every number of threads and every size of the parts; the sum was the same for every number of threads and differed in its last bits between sizes. With 8 threads, sizes from 64 to 4,096 took 7.8 to 9.0 ms; two parts of 50,000 took 25 ms. The row of 16 is why the default is the number of cores.

Proposed for acceptance, on the reference machine (D26), as far as it has the cores:

1. Results are equal for 1, 2, 4 and 8 threads.
2. With one thread, a program takes at most 1.05 times that with ordinary loops in place of `parallel`.
3. With 4 threads and with all cores, it is within 1.05 times C with the same parts, checks and way of sharing work (as D19).
4. The flock is at least 3.0 times as fast with 4 threads, and 5.0 times with 8.
5. An empty statement takes at most 5 µs, and 50 µs after 2 ms idle, up to the number of cores.
6. With 4 threads, 99% of the frames are within 1.25 times the median.

### 14. Compatibility with sequential execution

- A program without `parallel` gives the same C as before, byte for byte, and is as fast.
- `parallel` becomes a keyword, so a program that uses it as a name changes the name. Nothing else that is valid today changes its meaning.
- Functions called in a part are ordinary ones; the same function can be called without `parallel`.
- **Section 37 of v0.6.0 needs no change:** the call has no result, so no `Result` can be lost in it; errors go into `mut results[part.index]`, which is data (37.1). An `attempt` around a function with `parallel` gives and puts back what 37.6 and 34.4 say.

## Alternatives not taken

| Alternative | Why not |
| --- | --- |
| The compiler makes loops parallel by itself | A small change could take the speed away without a word |
| A block with any statements in place of one call | Needs rules for each variable from outside; a call has them in its modes |
| Different calls at the same time, such as sound beside movement | Safe by the same rule, but no program needs it yet (D14); can be added |
| Tasks that are started and waited for later | Borrows would outlive a call, and waiting can go in a circle |
| Shared memory with locks or atomics | The result would depend on time, and deadlocks become possible |
| Parts by the number of threads | Sums and stops would depend on the machine |

## Questions

Each has the recommendation `A`.

1. **The form** `parallel part in parts(n, size) {` with one call. `B`: another form; say which.
2. **Determinism without a way out.** `B`: a mark gives it up in some functions.
3. **Every part runs after a stop, the first by number counts.** `B`: the others may end early, and what they wrote is not defined after a stop.
4. **No arenas in a part** in the first version. `B`: with a budget for each part from the start.
5. **Threads:** one for each core, at most 64, changed by `CHIDOLI_THREADS`. `B`: only with a number that the user gives.
6. **A library makes no threads** in the first version. `B`: C can lend its threads from the start.
7. **The first program and the six criteria** of point 13. `B`: other ones; say which.
