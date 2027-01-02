# 39. Parallel execution

This section goes before 3, 4.6, 6.20, 6.21, 7.4, 8.7, 11, 12.5, 13.3, 14.7, 16.2, 20.1, 21.10, 24.4, 24.6, 25.2, 27.6, 34 and 35 where they differ, and what it says of a stop in a part goes before every other rule on stops, 14.8 and section 35 included.

**39.1** The statement. `parallel` calls one function once for each part of a range of numbers, and the calls may run at the same time. Only the time shows it (39.6).

```ebnf
parallel_stmt = "parallel" ident "in" "parts" "(" expr "," expr [ "," ] ")" block ;
```

It is one more form of `stmt`. `parallel` is a word of this statement only at the start of a statement and with a name after it on the same line, and `parts` only after its `in`. Everywhere else both are ordinary names, also as the names of functions or of the part. So every program without this statement keeps its meaning. For 3.11 and 16.2, `parts` with its parentheses is a call, and `parallel` is a keyword. Its block is one for 3.4 and 3.10.

The block holds exactly one statement, and this is a `call`, without a `?`. No argument in it contains a `call` of any kind (so no `copy`, conversion, `zeroed()` or `Some(x)` either), a `move` or a `?`. Otherwise it is error **E2013**, a syntax error (phase 3):

- at the first token of the first statement, if that is no such call, otherwise at that of the second one; in an empty block, at its `{`;
- in an argument, at the first token of the call, at the `move` or at the `?`.

It is about whole statements, as E2008 is: where one of them has another syntax error, E2008 included, only that error is reported.

Accepted, prints `9`, `6`, `22` and `17`:

```text
fn fill(xs: mut []i64, first: i64) {
    for i in 0..xs.len {
        xs[i] = first + i
    }
}

fn add_up(sum: mut i64, xs: ref []i64) {
    for i in 0..xs.len {
        sum += xs[i]
    }
}

fn main() {
    var xs: [10]i64 = zeroed()
    parallel part in parts(xs.len, 4) {
        fill(mut xs[part], part.start)
    }
    var sums: [3]i64 = zeroed()
    parallel part in parts(xs.len, 4) {
        add_up(mut sums[part.index], xs[part])
    }
    print(xs[9])
    for i in 0..sums.len {
        print(sums[i])
    }
}
```

Accepted: `let parallel = 1`, `fn parts(n: i64) -> i64 {`, `parallel part in parts(parts(2), 1) {` with this function, and `parallel parts in parts(2, 1) {` without it (4.4).
Rejected, in that block: `let a = 1` at `let`, nothing at `{`, two calls at the second one, `fill(mut xs[part], i64(part.start))` at `i64`, `fill(mut xs[part], move n)` at `move` (E2013); `xs[0]` (E2008).
Rejected: `parallel part in 0..4 {` (E2001 at `0`), and `parallel for i in 0..4 {` (E2006 at `for`, 3.10).

**39.2** The part and its function. `parts(n, size)` divides the numbers from 0 to `n` - 1 into consecutive **parts** of `size` numbers each; the last one may have fewer. `n` and `size` have the expected type `i64` (6.2; **E4001**).

- **The name** is a local name (4.1, 4.3, 4.4), visible in the block only. For the part with the number `k`, counted from 0, `part.index` is `k`, `part.start` is `k` × `size`, its first number, and `part.len` is how many it has. These are values of the type `i64` and no places. Any other field is E4005.
- The name is used in no other way than these three and those of 39.3. Any other use is error **E4042**, at the name, and not E3005: a call `part(1)` in the block too.
- **The function** is one of the program, in any module, generic or not. A built-in, a conversion or an external function is error **E4041**, at its name, and not E4017. A function of the program with a result is E4017, as in 7.4.

Accepted: `parallel part in parts(1, 1) {` with `tick(part.len)` and `fn tick(n: i64)`.
Rejected, in the first block of 39.1: `fill(mut xs[part], part)` and `fill(mut xs[part], xs[part][0])` (E4042 at the last `part`), `fill(mut xs[part], part.end)` (E4005 at `end`), `print(part.start)` (E4041), `twice(part.start)` with `fn twice(n: i64) -> i64` (E4017), and `parts(xs.len, 4.0)` (E4001).

**39.3** Arguments. An argument of the call, as a whole, can have one of two new forms. Parentheses around any part of them change nothing (3.9), also in `xs[(part)]`, but 3.14 holds after `mut`.

- **A piece**, `x[part]`: the elements of `x` with the numbers of the part. `x` is a place in which the name of the part does not stand (**E4042**, at the name), of a type `[N]T`, `[]T` or `List[T]`, the rows `b.rows` of a pool, `m.keys` or `m.values` of a map, or a column `ps.f` (21.10). The parameter is `ref []T` or `mut []T`, and gets a slice of `part.len` elements; else the piece has the type `[]T` and is E4001, also for a parameter of the type `T` of a generic function, where it gives no E4020 (24.4). Where its expected type is unknown (13.3, 17.2), a piece has no E4001. For 24.4 it is a slice of `T`, a piece of a column as 21.10 says of a column. For 24.6, `ps.f[part]` looks into the struct at `f`, as `ps.f` does.
- **An element**, `x[part.index]`, where `x` is a place that 6.12, 21.3 or 28.3 lets be indexed, and in which the name of the part does not stand. It is the place, or the value, that `x[i]` is for an index `i`.

For all arguments:

- A `mut` argument is a piece or an element. Any other one is error **E5020**, at the `mut`, also an `Arena`. So each part writes only what has its own number. Where its expected type is unknown (13.3, 17.2), as with E4021 or for a function that does not exist, there is no E5020. One with E5020 has no E5003, and no E5008 of phase 5. Where the `x` of a piece or an element may not change, as in a `let`, a `ref` parameter or `m.keys`, it is E5003 (6.20, 25.2).
- Every other argument is a value or a `ref` as in any call, and may use the three values of the part anywhere, in an index too. It is evaluated in each part.
- A piece exists only here. In any other place, such as `x[part].len`, `x[part][0]` or a field of a struct literal, `part` is E4042. For a column, as in `ps.x[part].len`, this gives no E4005 at the name of the column (21.10). So is a piece of anything else that can be indexed: a `str`, lanes, and a whole `soa [N]T` or `soa []T`, whose columns are passed one by one. `n[part]` with `n: i64` is E4006, as with any index.

A piece is a slice like any other for the function that gets it, so it is never kept (5.10).

Accepted, with `world: mut World` a pool struct, `ps: mut soa []Dot` and `grid: mut [][8]i64`: `mut world.bodies.rows[part]`, `m.keys[part]`, `mut ps.x[part]`, `mut grid[2][part]`, `mut grid[part.index]` for a parameter `mut []i64`, and `limits[part.index + 1]` and `grid[part.index][part.index]`, which are ordinary indices, checked in each part (R0201).
Rejected: `mut total`, also with `let total`, and `mut xs[0]` and `mut xs[part.start]` (E5020), `mut grid[part.index][part.index]` (E5020), `mut grid[part.index][part]` (E4042 at the first `part`), `ps[part]` for `ref soa []Dot` (E4042), `xs[part]` for a parameter `ref [4]i64` (E4001), `mut m.keys[part]` (E5003).

**39.4** Exclusivity. For 8.7 and 8.8, `n` and `size` are a statement of their own, as the bounds of a `for` are, and the call in the block is another one. In the call:

- The path of a piece `x[part]` and of an element `x[part.index]` is that of `x`, without a step for the `[`. For a column it is that of 21.10.
- So while `x[part]` or `x[part.index]` is passed as `mut`, no other place in the call overlaps `x`, be it `ref`, copied or in an index: **E5009**, at the `mut`. Another part may be writing there.

Different parts have different numbers. So no part reads or writes what another one writes, and no check of this is made when the program runs.

Accepted: `parts(xs.len, 4)` with `mut xs[part]` in the call; `blend(mut ps.x[part], ps.vx[part])`.
Rejected (E5009): `fill(mut xs[part], xs[0])`, `fill(mut xs[part], xs.len)`, `blend(mut xs[part], xs[part])`, and `fill(mut ps.x[part], ps[0].x)` if the types fit.

**39.5** What a part may not reach. A part neither speaks to the world outside nor takes memory. Its **sources** are:

- a call of `print` or `clock_ns`, and of an external function, with `@noalloc` or without;
- an `arena` statement, and a call of `alloc_zeroed`, `alloc_filled`, `alloc_list`, `alloc_pool`, `alloc_map`, `alloc_saves` or `copy_string`;
- an `attempt`, and a `parallel` statement.

A function reaches a source if its body has one, or has a call of a function that reaches one. Calls count as in 29.2, those in a `defer`, in generic functions and in circles too, but here a function with `@noalloc` is searched like any other. If the function of a `parallel` statement reaches a source, that is error **E5021**, at its name in the block. It is an error of phase 6, also in a generic function without uses, and belongs to the function with the statement.

Everything else is allowed in a part, such as `assert`, recursion, `?`, `read_bytes`, and `get` of a pool or a map that is passed as `ref`. A `parallel` statement is no source for `@noalloc` (29.2).

Accepted: 39.1. Rejected (E5021 at `work`), with the same if `show` has the mark `@noalloc`:

```text
fn show(n: i64) {
    print(n)
}

fn work(n: i64) {
    show(n)
}

fn main() {
    parallel part in parts(4, 1) {
        work(part.start)
    }
}
```

**39.6** What it does. These steps come first, once and in this order, also if there are no parts:

1. `n` is evaluated, then `size`. If `n` is negative, or `size` is 0 or negative, the program stops with **R0511**, at `parts`.
2. For each piece and each element among the arguments, from left to right, `x` is evaluated as a borrowed place is (6.21), and its length, the number of its elements, bytes or lanes, is compared: for a piece it must be equal to `n`, for an element at least the number of parts. Otherwise the program stops with **R0511**, at the `[` before the part. The place is then fixed for all parts, and no part checks it again, so 12.10 lists no check at this `[`.
3. If `used` + 1,048,576 is greater than the stack budget (11.3, 35.6), the program stops with **R0401**, at `parallel`.

Then the function is called once for each part. The number of parts is `n` / `size`, rounded up, computed without overflow. In each part the arguments are evaluated from left to right, then the call is made.

- **Without a stop**, all is as if the calls were made one after the other, in the order of the parts. The statement ends when all have ended.
- **With stops.** A stop in a part ends this part alone and does nothing else yet, and every other part still runs until it ends or stops. Then the program stops once, with the stop of the part with the lowest number, with its code and its place. Only this one is written (13.2), and it goes where a stop at this statement goes: to the nearest attempt around it (34.4), to C (35.8), or to the end of the program.
- What the parts have written stays, those after the one that stopped too. An attempt puts it back as 34.5 says. In a library, C sees it in what it passed as `mut`.
- If one part runs forever, so does the statement, also when another one has stopped.

So the output, the exit code, every stop and every value that is left are the same for every number of threads (12.5), and nothing in a program changes that. What 12.5, 18.5 and 22.1 leave open stays open.

Accepted, prints `102` and `0`. One line is written to standard error, for the `/` in part 1, though part 2 stops too:

```text
fn divide(out: mut []i64, xs: ref []i64) {
    for i in 0..xs.len {
        out[i] = 100 / xs[i]
    }
}

fn step(out: mut []i64, xs: ref []i64) {
    parallel part in parts(xs.len, 2) {
        divide(mut out[part], xs[part])
    }
}

fn main() {
    let xs: [6]i64 = [1, 2, 3, 0, 0, 5]
    var out: [6]i64 = zeroed()
    arena room(48) {
        match attempt(mut room, step(mut out, xs)) {
            Ok {
                print(out[0])
            }
            Err(stop) {
                print(stop.code)
            }
        }
    }
    print(out[0])
}
```

Stops with R0511, in 39.1: with `parts(xs.len, 0)` and `parts(-1, 4)` at `parts`; with `parts(9, 4)` and `parts(11, 4)` at the `[` of `xs[part]`; with `var sums: [2]i64` at the `[` of `sums[part.index]`. With `parts(0, 4)` and a `xs` of the type `[0]i64`, the statement calls nothing.

Stops with R0401 at `parallel`, though there are no parts: in a `main` with `let a: [4194304]i32 = zeroed()`, `let b: [4063232]i32 = zeroed()` and `parallel part in parts(0, 1) {` with `tick()` and `fn tick() {}`. The cost of `main` is 66,060,288 + 528. With `[4063166]i32` for `b` it is 66,060,288, which fits exactly.

**39.7** The stack. Every part has a stack budget of its own of 1 MiB (1,048,576 bytes), on whatever thread it runs, with a `used` of its own.

- **The frame of the part** has the cost 256, 24 for the name of the part, and what 11.3 counts for the arguments of the call, where a piece counts as an argument with a mode, a piece and an element (39.3) count without their `x` and without the index after it, and `part` before a `.` adds nothing. An ordinary index, as in `grid[part.index][part.index]`, counts as always. If this alone is greater than 1 MiB, the part stops with **R0401** at `parallel`, before the frame is made and before any argument is evaluated. Otherwise `used` begins with this cost.
- Then the arguments are evaluated, and the call and all calls in it are checked as in 11.3, with this `used` and this budget.
- **The function around the statement** counts, beside `n`, `size` and the indices in the `x` of pieces and elements: 256, 16 for each piece and each element, and 8 for each time that a local name other than that of the part stands in the arguments, outside of these indices. Nothing else of the arguments counts there.

After the statement `used` is what it was before.

Accepted: in 39.1 the cost of the frame for the first statement is 256 + 24 + 16 + 8 = 304. With `down` of 11.3, whose cost is 305, `parallel part in parts(1, 1) {` with `down(3436)`: the frame is 288, and 3,437 calls fit. With `down(3437)` it stops with R0401 at `down` on line 3.

**39.8** Threads. Parts run on 1 to 64 threads, the one that reaches the statement among them. This changes only the time.

- The number is that of the cores, not of the hardware threads, at most 64, and 1 if it is not known. If the environment variable `CHIDOLI_THREADS` is a decimal number from 1 to 64, without a sign, a space or a zero before it, it is that number. Any other value is ignored, without a message.
- All threads are made before `main` is called. If the system refuses one, or the memory for one, the program runs with those that it has. No statement makes a thread or takes memory.
- A free thread takes the next part, in their order. For tests, the environment variable `CHIDOLI_PARTS` can change this: with `reverse` they are taken from the last to the first, with `mixed` in another order. The interpreter runs the parts one after the other and follows `reverse` too. Any other value, and for the interpreter `mixed`, is ignored. What 39.6 says holds in every order.
- A program without a `parallel` statement has one thread, and reads neither variable. So has a library (39.10).

**39.9** Translation to C. The C of a program without a `parallel` statement is the same as before, byte for byte, apart from the version in the first line of a record (18.2, 19.5). With one, the C is as in 14, with these changes:

- **The function for a part.** Each statement, in each use of a generic function, has one C function that runs one part. Its name begins with `chd_`. It gets the places that are fixed and what the arguments read through one pointer, so the variables of the function around stay where they are. It is `noinline`, and it is called only after the check of its cost (39.7). It counts in 11.8 as a Chidoli function whose cost is that of the frame of the part, also when functions are made `noinline` or not optimized. The function that it calls is not one to inline (11.8), and neither is a function that has a `parallel` statement in it.
- **A piece** is the slice `{p + start, len}` with the `p` of the whole, found as in 14.16 or 21.10. No part is empty, so no pointer is null.
- **For each thread** there is one `chd_used`, one budget, one stop (code, place and text) and one place to come back to. The thread of the statement gets its own back afterwards. `chd_stop` in a part keeps the stop and goes back with `_longjmp`, as in 34.9, without writing. After the last part, the stop that counts is raised on the thread of the statement. All other state of the runtime is one for all, and no part reaches it.
- **Order in memory.** What was written before the statement is visible in every part, and what the parts wrote is visible after it, by release and acquire on atomic objects. The statement ends only when no other thread will use its data again. No operation on what is passed as `ref` writes to that memory.
- **The threads.** For the thread that runs `main`, 14.7 holds as it is. Each other one has a stack of 12 MiB: four times 1 MiB for the frames (11.8), and the 8 MiB of 14.7 for the rest. It has a stack for signals of its own, and a guard region below its stack: one page on Linux, with the flag of 14.9 for large frames, and 4 MiB on macOS, which is as large as all frames of a part together. The handler of 14.7 knows all these regions. Each such other thread reserves less than 13 MiB, on macOS less than 17 MiB, and blocks every signal but those that an error in its own code can raise.
- Each thread has the floating-point environment with which C starts. Memory that the system refuses in a part ends the program as 11.7 says.

**39.10** Libraries. A library makes no threads. Its parts run one after the other on the thread of C, with the same results; after a stop the later parts still run. Step 3 of 39.6 holds with the budget of 35.6. So the statement needs `stack` to be at least `R` + 4 × (`U` + 1,048,576), and `U` at most 66,060,288, where `U` is the `used` at the statement. The check for -8 does not change.

The header (27.6, 35.5) tells C how large `U` can get. Take every chain of functions in which the first is exported, each one has a call of the next, and the last has a `parallel` statement. Calls in the block of a `parallel` statement are left out; every other call that is written counts, whether or not it can run and whatever mark a function has, and each use of a generic function is one function. If there is such a chain, one more line stands directly before the `#endif`, with the name of the start line in the place of `demo_start`:

- `#define CHIDOLI_PARALLEL_demo_start 568`, with the largest sum of the costs (11.3) of the functions of a chain;
- or, if a function can come twice in a chain, `/* CHIDOLI_PARALLEL_demo_start: no largest value, functions call each other in a circle */`.

Accepted: with `fill` of 39.1 and

```text
export "demo_start"

export "demo_fill" fn fill_all(xs: mut []i64) {
    parallel part in parts(xs.len, 1024) {
        fill(mut xs[part], part.start)
    }
}
```

the cost of `fill_all` is 256 + 16 + 8 + 8 + 256 + 16 + 8 = 568, and the header has the first line above. After a start with a `stack` of 4,262,112, `demo_fill` gives 0, also for 0 elements. With 4,262,111 the start gives 0 and `demo_fill` 401. With 67,807 the start gives -8.

**39.11** Codes and help texts, beside 11.2, 13.4 and 13.5. In 13.3, E2013 belongs to phase 3, E4041, E4042 and E5020 to phase 5, and E5021 to phase 6. The anchors are in the rules. A row of the second table goes before those of 13.5 and 37.8.

| Code | Rule | Meaning |
| --- | --- | --- |
| E2013 | 39.1 | The block of `parallel` is not one plain call |
| E4041 | 39.2 | `parallel` calls something that is no function of the program |
| E4042 | 39.2, 39.3 | The name of a part used in another way |
| E5020 | 39.3 | A `mut` argument that all parts would share |
| E5021 | 39.5 | A part reaches output, the clock, C, memory, `attempt` or `parallel` |
| R0511 | 39.6 | A range that cannot be divided so, or a length that does not fit it |

| Trigger | Code | Help |
| --- | --- | --- |
| The name `parallel` at the start of a statement, and `for` after it | E2006 | Write `parallel part in parts(n, size) {` and one call in the block. |
| A block that is not one call | E2013 | Write a function that does the work of one part, and call only that. |
| A call, `move` or `?` in an argument | E2013 | Do it before the statement, with `let`, or in the function. |
| E4041 | E4041 | Write a function of your own, and call it here. |
| The call of the block, if its function has a result | E4017 | Write a function without a result that calls it and uses the result, and call that here. |
| A piece of a whole `soa` array or slice | E4042 | Pass its columns one by one: `mut ps.x[part]`. |
| Any other E4042 | E4042 | Use `part.start`, `part.len` or `part.index`, or pass a piece as a whole argument: `xs[part]`. |
| A place with E6001 in an argument of the call in the block | E6001 | Pass it to a `ref` parameter. |
| A piece or an element with `mut` that overlaps another place in the call | E5009 | Another part may be writing there. Copy what you need before the statement, or write into a second array. |
| E5020 | E5020 | All parts run at the same time. Give each its own piece, `mut xs[part]`, or its own element, `mut sums[part.index]`, and put these together afterwards. |
| E5021 | E5021 | One way to the source, by the names of the functions, as for E5018, and: Do this before or after the statement. |

**39.12** Coverage that the tests need, in addition to 15.4 and 15.5:

- *The form:* each error of 39.1 to 39.5 at each place where it can stand; `parallel` and `parts` as ordinary names everywhere; `fmt` with the statement.
- *Pieces and elements* of each kind of `x`, `ref` and `mut`, in fields, columns, rows, values, keys and behind indices; each pair of overlapping and not overlapping places; each source of 39.5, direct, through two calls, a `defer`, a generic function, a function with `@noalloc`, a module and a circle.
- *Ranges:* no parts, one, sizes that divide `n` and that do not, a `size` above `n`, the largest `i64` for both; each length of 39.6 exact, one less and one more.
- *Stops:* each code that can come in a part, in the first, a middle and the last part, and in several; in an argument; caught, in nested attempts, and in a library, where C looks at what was written; the order of the steps of 39.6.
- *Stack:* the limits of 39.6, 39.7 and 39.10 exact and one byte beyond, with Clang and GCC, on the thread of the statement and on another one, with the stack really used measured as in 35.12; for a library on the smallest aligned stack that covers the `stack` it was told, with a guard page below it, also with `read_bytes` of the deepest type in a part; a frame of a part that alone is too large.
- *Order:* the interpreter runs each program in order and with `CHIDOLI_PARTS` as `reverse`. The compiled program runs with 1, 2, 3, 4 and 8 threads, and with both values of `CHIDOLI_PARTS`. All results must be the same, and the values that parts wrote too, where all NaNs are equal and the two zeros are not. Many runs of statements with little work, with a time limit, look for a thread that is never woken. ThreadSanitizer runs on all of them, with Clang and GCC.
- *Random programs* with such statements, and programs with faults put in on purpose, such as parts that overlap by one element, which the checks must find.
- *The same C* as before for every sample and workload without the statement.
- *Speed:* the criteria of point 13 in `docs/design/parallel-performance.md` belong to the acceptance of this version, not to its rules.
- *A search for holes:* every way to let two parts reach one place, or to keep a piece.
