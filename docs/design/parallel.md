# Parallel execution: the design

The design for #1341, decided in #1349: `A` for all seven questions at the end. Nothing here is in a specification yet. It is implemented in the version after v0.6.0. Exact rules, codes and help texts belong to that specification.
Where goals conflict, this order holds: memory safety, determinism, agreement with the rules that exist, then speed.
Points 7 to 10 and 13, on checking, the first program, time, memory and speed, are in [parallel-performance.md](parallel-performance.md).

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
- `forces[part]`, as `mut` or `ref`, is the piece of an array, slice, list or column with the indices of the part. It exists only as an argument of this call, so no variable ever holds a piece. The function gets an ordinary slice and is written and checked as today.
- `part.start` is the first index, `part.len` the length and `part.index` the number of the part, all `i64`. An element `mut sums[part.index]` takes one answer from each part.
- **What it means:** the calls behave as if made one after the other, in the order of the parts, with the rules for stops below. Threads change only the time.

**Before any part**, once and in this order: `n` and `size` are evaluated; the statement stops if `n < 0` or `size <= 0`; then, from left to right, what stands before each `[part]` or `[part.index]` is found (it may not use `part`), and its length is checked: `n` for `[part]`, at least the number of parts for `[part.index]`. Last, the calling thread must have 1 MiB of its stack budget left (R0401; point 10). All this is done with no parts too. The number of parts is computed without overflow.

**In each part** its arguments are evaluated, then the call is made. An argument contains no call, no `move` and no `?`. So no argument changes anything, and none leaves the function around the statement. Inside the function that is called, all three are allowed.

## The points to settle

### 1. Memory safety

A `mut` argument is `x[part]` or `x[part.index]`. Every other argument is a copy or `ref`. The arguments of the call are places used in one statement, so by 8.7 **nothing else in it overlaps `x`**, not even a copy such as `x[0]`, which another part may be writing (E5009). For this, the path of `x[part]` and `x[part.index]` is that of `x` itself, for a column that of 21.10, so `mut ps.pos[part]` overlaps `ps[0].pos.x`. Different parts have different indices. So what one part writes, no other part reads or writes, and there is no data race. No annotation is needed, and no check at run time but those above.

The rows of a pool and the values of a map can be divided; the keys of a map are only read. `insert`, `remove` and `restore` need the whole pool or map as `mut`, so no part can call them. A piece has no elements that contain a resource, a pool, a map, a list or `Saves`. D15 changes only here: a piece may be an argument of this one call. A piece of a whole `soa` slice waits, since its layout needs the length of the whole (21.8); its columns can be divided one by one.

**What a part may not reach:** `print`, `clock_ns`, external functions, an `arena` statement, allocation, `attempt`, and `parallel` itself. The compiler follows every call, also through `defer`, generic functions and `@noalloc` functions; no mark ends the search.

### 2. Determinism

The same input gives the same output, exit code and stops, whatever the number of threads. Input is what it is today: what external functions and the clock give (12.5, 18.5). What is outside the agreement today stays outside, such as the bits of a NaN (22.1) and a refusal by the system.

There is **no way to give this up**, not even with a mark. A form that does could be added later without changing programs; one that exists cannot be taken back.

### 3. Stops

**Every part runs until it ends or stops, also when another has stopped.** A stop in a part writes nothing and ends only this part, on its own thread. When all parts have ended, the calling thread stops with the stop of the part with the lowest number, once, at the place where it happened, by the rules that exist (11, 34 or 35).

**What is written stays.** What a part wrote before its stop is not taken back, nor is what the other parts wrote, before or after it in number. Only an `attempt` takes writes back: one around a call that reaches the statement catches this one stop and puts back all that was passed to that call as `mut` (34.4). Everything that parts can write came in that way or is a variable of a function that has ended. So after a stop that is caught, no write of any part is left. Without an `attempt` the program ends, and nothing can see the writes. In a library, C sees them in what it passed as `mut`; a world that was passed so is closed (35.8).

So neither the message nor what C sees depends on which part was first in time.

**This differs from calls one after the other** in two ways, both of them the price of running at the same time:

- Later parts have written, which only C can see.
- If part 0 stops and part 1 never ends, the stop is never reported.

Parts that have not begun could be skipped after a stop, with the same message. But then it would depend on time whether an endless later part begins, and so whether the program ends. The first difference could be avoided as long as a library runs its parts in order: it could stop at once (question 3). The second could be avoided only by ending a running part from outside.

### 4. Allocation

A part takes no memory in the first version: all arenas together have one budget (11.6), and which part got the last bytes would depend on time. Room to work in is allocated before and divided, or is a local array of the function that is called. A budget for each part, written in the program, can be added later. It would count for all parts, not for all threads, and `alloc_pool` would stay forbidden, since pools are numbered in the order of time.

### 5. The state of a run (#1267)

| State in the C today | Then |
| --- | --- |
| The stack counter `chd_used` and the budget | One for each thread; 0 and 1 MiB in each part, also on the calling thread, which gets its own back afterwards |
| Where a stop goes, its code and place | One for each thread while it runs a part, the calling thread too; its own are put back before the stop is raised |
| Open arenas, handler of an attempt, number of pools made | One for all; no part can reach them |
| Record, replay, output, work block of a library | One for all; no part can reach them |
| The guard region and the stack for signals (14.7) | One for each thread; the handler knows every guard region |

What the calling thread wrote before the statement is seen by every part, and what the parts wrote is seen after it (release and acquire in C). The statement ends only when no other thread uses its data any more, and a thread that wakes late finds nothing to do.

### 6. Save, record, C

- `save` and `restore` run between `parallel` statements, never in a part.
- A record has no line from a part, so its order is that of today. A record made with one number of threads replays with any other.
- **A library makes no threads** in the first version: its parts run in order on the thread of C, with the same results. Letting C lend its threads is a separate question, and changes only speed.

### 11. Floating point

Each thread has the environment with which C starts (rounding, subnormal numbers), and the flags of 14.9 hold, so 22.1 holds in a part as elsewhere. The language adds nothing up by itself: a sum over all parts is an ordinary loop over `sums`, in the order of the parts. It depends on `size`, which is in the program, and never on the number of threads. It can differ from one loop over everything, and by much where large numbers cancel, because additions are grouped in another way.

### 12. Deadlocks

They cannot be written: there are no locks, channels or other ways for one part to wait for another, and parts start no parts. Only the calling thread waits, for parts that are running. It takes parts itself, so the statement goes on with one thread too. The few lines of the runtime that wake threads are checked with ThreadSanitizer and by repeated runs with a time limit.

### 14. Compatibility with sequential execution

- A program without `parallel` gives the same C as before, byte for byte in the same version of the compiler's formats, makes no further threads and so costs nothing more. All that this page adds to the C, one stack counter for each thread among it, is only in programs with `parallel`. A test compares the C of all samples and workloads.
- `parallel` is a keyword only where a name follows it on the same line at the start of a statement, which is an error today. `parts` is special only after its `in`. So every valid program stays valid.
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

The maintainer chose the first answer, `A`, for each.

1. **The form** `parallel part in parts(n, size) {` with one call, and no new reserved word. `B`: another form; say which.
2. **Determinism without a way out.** `B`: a mark gives it up in some functions; a replay of such a program could then differ, against D23.
3. **Every part runs after a stop, the first by number counts.** `B`: the others may end early; then which stop is reported and what C sees after it depend on time, against D23. `C`: as `A`, but a library stops at the first part that stops, so C sees exactly what calls in order leave; if C lends its threads one day, this needs copies of what the parts write.
4. **No arenas in a part** in the first version. `B`: with a budget for each part from the start.
5. **Threads and stack:** one thread for each core, at most 64, changed by `CHIDOLI_THREADS`; 1 MiB of stack budget for each part, and R0401 beyond it. `B`: one thread unless `CHIDOLI_THREADS` says more. `C`: another budget; say which.
6. **A library makes no threads** in the first version. `B`: C can lend its threads from the start.
7. **The first program and the six criteria** of point 13. `B`: other ones; say which.
