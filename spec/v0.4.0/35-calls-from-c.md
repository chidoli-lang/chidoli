# 35. Calls from C

A C program can call functions of a Chidoli program that was built as a **library**. What this section says goes before all others.

**35.1** Declarations. `export "c_name" fn` declares an **exported** function: an ordinary function (6, 7), which C can call by the name in the string. The **start line**, `export "c_name"` alone on its line, names the function that C calls first (35.6).
An exported function has no type parameters: a `[` after its name is E2001. `pub` and `@noalloc` (29) may stand before it, but not before the start line (E2001 by 3.1).
In both, the string stands on the line of `export`; otherwise error **E2006**, at the string.
Both are top-level declarations (16, 17). The start line declares no name in the program.

- `export` in a module other than the main one is error **E3012**, at `export`. Of the rest of this section only E2001 and E2006 apply. It counts nowhere as an export.
- A main module with `export` has exactly one start line and at least one exported function. Otherwise error **E3013**: at the `export` of each start line after the first, and, if one of the two kinds is missing, at the first `export` of the other.
- The string is a name in C as in 4.8. It also does not begin with `_` or `CHIDOLI_HEADER_`, and is none of these, which the C of a library may call: `bcmp bzero clock_gettime memchr memcmp memcpy memmove memset memset_pattern16 snprintf sprintf sqrt sqrtf strcpy strlen trunc truncf write writev`. It is not the name in C of an external function, in any module, also a later one,
  nor of an earlier `export`. Otherwise error **E3007**, at the string.
- An exported function named `main` is error **E3006**, at that name (4.7).
- An exported function that uses resources (34.7) is error **E5019**, at its name.

Other names of the C library are accepted, but nothing is promised then (C11 7.1.3).

Accepted: 35.3, there also with `@noalloc` on the line before `export "game_step"`. Rejected: `export "a_load"` before the `fn load` of 34.7 (E5019 at `load`), `export "b_f" fn f() {}` in another module (E3012), `export` with `"a_start"` on the next line (E2006), `export fn f() {}` (E2001 at `fn`), `export "a_f" fn f[T](x: T) {}` (E2001 at `[`), `export "write" fn f() {}` and `export "_f" fn f() {}` (E3007), `export "a_main" fn main() {}` (E3006), and a file with `export "a_f" fn f() {}` and no start line (E3013 at that `export`).

**35.2** Types. The types of an exported function are, with the C values of 27.1:

| Position | Types allowed |
| --- | --- |
| Parameter without a mode | Primitive types |
| Parameter with `ref` | A C value, `[]T` for such a `T`, `str`, a pool struct that is not generic |
| Parameter with `mut` | A C value, `[]T` for such a `T`, a pool struct that is not generic, and in an opening function (35.3) `Arena` |
| Result | Primitive types, a pool struct that is not generic |

Any other type there, slices by column (21) included, and every type after `move`, is error **E4020**, at its first token; a resource type in brackets has only the error of 26.1, as in 27.1. `bool` stands only without a mode and as a result: behind a pointer C could have left a byte that is no `bool`. An exported function has at most 127 parameters (12.6).

Accepted: `export "game_hit" fn hit(world: mut World, at: ref Vec2, power: i32) -> bool {`.
Rejected (E4020): `at: Vec2` there, `ref []bool`, `ref soa []Vec2`, `mut List[i64]`, `ref Pool[Shot]`, `Handle[Shot]`, `ref Font` with a `resource Font`, the result `Option[i64]`, and `mut Arena` with a result `i64`.

**35.3** Worlds. A pool struct that C holds from one call to the next is a **world**. An exported function whose result is a pool struct **opens** one:

- It has exactly one parameter `mut Arena`, the **block** that C gives. If it has none, that is error **E4037** at the first token of the result type; a second one is E4037 at its type.
- Each `return` in it has a literal of the pool struct, possibly in parentheses. This is one more place where such a literal may stand (20.2), and the exception of 8.7 holds for the whole value of this `return` too. The arena of each `alloc_pool` that is the value of a field, possibly in parentheses, is the parameter itself; another one is E4037, at its first token after `mut`.
  A place as the value of the `return` is E6003 (9.6).
- The program cannot call it: error **E4038**, at the name of the function, also as a statement, after `defer` (instead of 7.4) and in an attempt that 34.2 checks so far. The arguments are still checked, and the type of the call is unknown (13.3).

The world lies in the block. A block has a length `n` of at most 1 GiB. Its first 32 bytes are the head, and the next `s` the struct itself, where `s` is its size (5.11); the arena that the function gets is the rest. Its capacity is `n` - 32 - `s`, and its `used` is 0. This arena belongs to the world and lives as long as it; it does not count for 11.6, where only `arena` statements do.

Accepted:

```text
struct Shot {
    at: Vec2
    speed: Vec2
}

struct World {
    shots: Pool[Shot]
    frame: i64
}

export "game_start"

export "game_open" fn open(storage: mut Arena, shots: i64) -> World {
    return World{shots: alloc_pool(mut storage, shots), frame: 0}
}

export "game_step" fn step(world: mut World, fire: bool) -> i64 {
    world.frame += 1
    if fire {
        let h = insert(mut world.shots, Shot{at: Vec2{x: 0.0, y: 0.0}, speed: Vec2{x: 1.0, y: 0.5}})
    }
    for i in 0..world.shots.rows.len {
        world.shots.rows[i].at += world.shots.rows[i].speed
    }
    return world.shots.rows.len
}
```

Here `s` is 48, and 64 shots take 64 × 12 + 64 × 16 = 1,792 bytes (10.10). So `game_open` with 64 shots gives 0 for a block of 1,872 bytes, 503 for one of 1,871, and -4 for one of 79.

Rejected there: `fn copy_of() -> World {` without `export` (E4020), `let w = open(mut a, 4)` in an `arena a(4096)` (E4038 at `open`), `export "game_new" fn make(shots: i64) -> World {` (E4037 at `World`), and in `open`, with `arena other(4096)` around the `return`, `alloc_pool(mut other, shots)` (E4037 at `other`).

**35.4** Building. `chidoli build --library <file.chi>` writes an object file, by default the file name without `.chi` and with `.o`, in the current directory. All that 12.2 says of the executable holds for it. A main module without `export` is error E3013 there, at line 1, column 1. It is reported besides the others, first, as a missing `main` is (17.1).
The object file names external functions; linking the C program finds them.
Seen from outside, the object file defines the names of its exports and nothing else, so one C program can link several libraries. It needs only the external functions, the names of the list in 35.1 and names that begin with `_`.

4.7 asks for a `main` only when a file is built as a program. `check` asks for one only if the main module has no `export`. A missing one that nothing asks for is a name as in 4.5 (17.2). A `main` that is there always follows 4.7; C cannot call it in a library. In a program, an exported function is one like any other, with no name in C.

Accepted: `chidoli build --library game.chi` with 35.3. Rejected: with only `fn main() {}` in the file (E3013 at line 1, column 1).

**35.5** The declarations in C. `chidoli check --c-header` (27.6) also writes those of the exports. For a main module with `export`, the first two lines have `CHIDOLI_HEADER_` and the name of the start line in the place of `CHIDOLI_HEADER`. After the external functions stand all exports in the order of the file, the start function included; structs and worlds
come before all functions, found as in 27.6 with the exports after the external functions. A world is treated as a resource is, so its fields are not looked at: `struct World;`. All rules of 27.6 for names hold.

- The start function is `int32_t game_start(void *memory, int64_t memory_len_, int64_t stack);`.
- Every exported function gives an `int32_t`. Its parameters are written as in 27.2, a world with `ref` or `mut` as `const struct World *` and `struct World *`, and the block as `void *` with an `int64_t` after it. If it has a result, the last parameter is `result_`, a pointer to its type; for a world that is `struct World **`.

After the two lines of `#include`, the text for 35.3 has:

```text
struct World;
int32_t game_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t game_open(void *storage, int64_t storage_len_, int64_t shots, struct World **result_);
int32_t game_step(struct World *world, bool fire, int64_t *result_);
```

Of two headers that declare the same struct, a C file includes only one.

**35.6** The start. The start function gives the library its **work block**, the memory for all `arena` statements in calls, and says how many bytes of the stack are free for each call, on whatever thread. It checks in this order, and gives the number of the first check that fails:

| Number | Check |
| --- | --- |
| -1 | No call of this library runs (35.7) |
| -4 | `memory_len_` is from 0 to 1 GiB, and `memory` + `memory_len_` is less than 2^64 |
| -3 | `memory` is a multiple of 16, and not null unless the length is 0 |
| -8 | `stack` is at least `R` + 4 × the largest cost (11.3) of an exported function |

Otherwise it gives 0. A refused start changes nothing. A later one that is not refused replaces the block and the stack; worlds stay open.

- **The stack.** `R` is 65,536, and if the program calls `append_bytes` or `read_bytes`, 4,096 × (`d` + 2) more, where `d` is the largest depth (5.6) of a type `T` that such a call writes or reads (33.1), also in functions that are never called, and in each use of a generic function (24.6), but not in one without uses. The stack budget of 11.3 is (`stack` - `R`) / 4, rounded down, and at most 64 MiB. In each call, `used` begins with the cost of the exported function. So R0401 comes before the stack of C ends,
  as in 11.8, and never at the exported function itself.
- **The arenas.** An `arena` statement in a library takes its memory from the work block, from its start in each call. The start of the arena is the end of the innermost open one, or 0, rounded up to a multiple of 8. If start + capacity is greater than the length of the block, that is R0502 (after R0501): an arena of 1 byte in another of 1 byte fits in a block of 9 bytes, not of 8. No exit has the code 104.
- **What goes on.** Each library has its own number of pools made (10.10) and virtual clock (10.4). Both go on through all calls and starts, also after a stop.

Accepted: with

```text
export "demo_start"

export "demo_down" fn down(n: i64) -> i64 {
    if n == 0 {
        return 0
    }
    return down(n - 1) + 1
}
```

the cost of `down` is 256 + 8 + 8 + 73 = 345. A `stack` of 66,915 gives -8. With 66,916, `demo_down` gives 0 for `n` = 0 and 401 for `n` = 1. With 1,048,576 the budget is 245,760, and it gives 0 for `n` = 711 and 401 for `n` = 712.

**35.7** A call. An exported function that C calls gives a number:

| Number | Meaning |
| --- | --- |
| 0 | The function returned. Its result is in the place of `result_` |
| Above 0 | It stopped: the number in the code (11.2), 101 for R0101 |
| -1 to -7 | The call was **refused**: no code of the function ran, and nothing was changed |
| -103 | Standard output could not be written (12.4) |

The place of `result_` is written only with 0. These checks come first, in this order; the first that fails gives the number:

1. **-1**: another call of this library runs, a start included, on any thread, or the one from which C was called.
2. **-2**: no start has succeeded.
3. For each parameter with a pointer, in order, and then for the place of the result:
   - **-4**: a number of elements or bytes that is negative, more than 1 GiB of memory, or an address that with the size of the memory gives 2^64 or more; for a block also less than 32 + `s` bytes (35.3). The memory of a world is here its first 32 + `s` bytes.
   - **-3**: a pointer that is null, unless it is to 0 elements or bytes, or that is not a multiple of the alignment (5.5) of what it leads to, also with 0 elements: 16 for a block and a world, 1 for `str`, and for the place of a world as the result 8.
   - **-5**: a `str` that is not UTF-8 (5.12).
   - **-7**: a world whose head does not say that it is open, of this type, from this library and at this address.
4. **-6**: memory of two of these that overlaps, in at least one byte, where at least one of the two is passed as `mut`, a block, the place of the result or the work block. A world counts as its whole block.

Then the function runs. If it opens a world, the head of the block is first marked as closed, whatever the block held; when the function has returned, the world is open, and the place of the result gets its address, which is that of the block. If the function stops or its output fails, no world is there.

Accepted, in C with 35.3, where `block` and `other` come from `malloc(65536)`, `work` from `malloc(1024)`, and `w` and `v` are of the type `struct World *`:

| Call, one after the other | Gives |
| --- | --- |
| `game_open(block, 65536, 1, &w)` | -2 |
| `game_start(work, 1024, 1048576)` | 0 |
| `game_open(block, 65536, 1, &w)`, `game_open(other, 65536, 1, &v)` | 0, 0 |
| `game_step(w, true, &n)` | 0, and `n` is 1 |
| `game_step(NULL, true, &n)`, `game_step(w, true, (int64_t *)w)` (35.9, at its end) | -3, -6 |
| `game_step(w, true, &n)` | 506, and `n` is still 1 |
| `game_step(w, false, &n)`, `game_step(v, false, &n)` | -7; 0, and `n` is 0 |
| `game_open(block, 65536, -1, &w)` | 501 |
| `game_open(block, 65536, 1, &w)`, `game_step(w, false, &n)` | 0; 0, and `n` is 0 |

**35.8** A stop in a call. A stop that no attempt catches writes its line to standard error (13.2) and ends the call, not the process. No further code of the call runs, and no `defer`. Its arenas are closed. A line that cannot be written changes nothing else.

- Every world that was passed as `mut` is **closed**: each later call with it fails the check for -7, until a function opens a world in its block. One passed as `ref` stays open.
- What else was passed as `mut` stays as it is at that moment.
- What an attempt (34) catches is no stop of the call.

Output that cannot be written ends the call too, also in an attempt, with -103 and all that is said here of a stop, but without a line. Only an internal error ends the process (12.3).

A library leaves the signals alone. If C ignores neither `SIGPIPE` nor `SIGXFSZ`, a closed pipe or a file that gets too long can end the process. `print` writes past the buffers of C, so C calls `fflush` first where the order matters. What it writes does not depend on the locale of C.

**35.9** What C promises. The guarantees hold in a library only while:

- the memory behind each pointer is there, different addresses are different memory, also behind different pointers and in all blocks, it holds values of the type in the header, may be used with these types (27.3), and written where the parameter is `mut`, a block or the place of the result. The work block, a block and a result need hold no value before. C11 (6.5.6) permits pointer arithmetic and access throughout each slice, `str` and block, with the slice's own element type or in bytes for the others. What the call reads has a defined value. Each of its writes preserves every value in disjoint memory that is passed, in the place of the result, or read or written by the call, also within one argument and by C11 (6.2.6.1) for padding and unions;
- the work block and the blocks come from `malloc`, or are as well aligned and have no declared type (C11 6.5). A block belongs to one world of one library at a time, the work block to one library, and none of these overlaps another that is in use. C frees the work block only after the last call, or after a start with another one;
- a pointer to a world was given by this library for this type, and its block has not been freed or used for something else since. When the block is opened again, also by an opening that stops, the old pointer is no longer used, unless it is given anew;
- C does not read, write, copy or move a block with a world, or a part of it, nor pass on its address or that of a part, but as this world or to open the whole block again; nor that of a work block, but to start its library. Between calls C may free or reuse the block of a world;
- during a call, nobody else changes what was passed, or uses what was passed as `mut`, the block, the place of the result or the work block; an external function does so only through what the call to it passes (27.3), also to what is C's own memory otherwise;
- at each call, as many bytes of the stack are free as the start was told, and what external functions and signal handlers need on top;
- an external function that a library calls keeps 27.3, returns and never leaves by a jump. It may call other libraries;
- during a call, the floating-point environment is the one with which a C program starts (C11 7.6): rounding to nearest, no traps, and subnormal numbers are kept.

A call or a start that is refused (35.6, 35.7) needs of this only what the checks read up to the first that fails, of a world the 32 bytes of its head, and 48 KiB of the stack, with what signal handlers need on top.

Calls may come from different threads, one after the other: a call sees all that earlier ones did in the library.

**35.10** Translation to C. All of 14 holds but for this. A library has no C function `main` (14.7), no thread, handler, guard region or `mmap` (14.13).

- **Names.** The start function and, for each exported function, one more C function are the only ones not `static`. Each gets its symbol by a label, as in 19.1, and the types of the header (27.5). There the struct of a world is not defined, as one of a resource; the program has that of 14.3. The function of the program is called as in 14.7, is always `noinline`, and is none to inline (11.8).
- **Few parameters.** If its parameters have at most six **words** together, they are instead C parameters of their own, in order, all in registers. A slice or `str` has two words, any other one, and so has the place for the world of an opening function, the last. Callers in the program and functions for attempts (34.9) pass them from the struct of 14.7.
- **The call.** That one call runs is an atomic flag that is lock-free. An exchange with `memory_order_acquire` sets it before anything else is read; a call that finds it set gives -1. The one that set it clears it with `memory_order_release` on every way out. All checks of 35.6 and 35.7 compare addresses as `uintptr_t` and compute without overflow.
- **The stop.** The C function of an export keeps the place to come back to with `_setjmp`, as in 34.9, `volatile` included. `chd_stop` goes there, and not to `_Exit`, if there is no attempt, and output that fails goes there past all attempts. The pointer to the innermost attempt is then none, and the counters of 14.7 and 14.13 begin anew in each call.
- **The world.** The head is one C struct for all types of worlds and the same in every library, tag and members included, since each may read that of another (C11 6.2.7). It says that the world is open, its type and library, such as by the address of a `static` object, its address and the block's length. Only when these are right is the struct of the program read, which begins at byte 32 and is built there from temporaries.
- **Null pointers.** For a null work block, a `static` object aligned to 16 takes its place, with the length 0. No C adds to a null pointer, not even 0, or gives one to `memcpy` or `memset`.
- **The frames.** 11.8 holds. The start function, and each C function of an export with all that the compiler makes only for it, is one more kind of item 2, with at most 16 KiB. Those that fill constants run only in the first successful start: its reports and theirs, counted as in item 1, have 48 KiB together on each chain of calls in the C as written, the C library has 16 KiB; nothing below runs then. The functions of 19.2 have 16 KiB, which a function for columns, never beside one, uses too. The runtime and the C library that it calls have 32 KiB.
- **Numbers.** `print` replaces what `snprintf` wrote as the decimal point of the locale by `.`.
- **Flags.** Those of 14.9 without `-lm` and `-Wl,-stack_size`, with `-c` and `-fPIC`. With them, the C of `--emit-c` compiles to such an object file. There is no `--sanitize`: the development CI compiles this C with the sanitizers, and for AddressSanitizer calls it on a thread with the stack of 14.7.

**35.11** Codes and help texts, beside 13.4 and 13.5. The anchors are in the rules. A row of the second table goes before those of 13.5 and 27.7.

| Code | Rule | Meaning |
| --- | --- | --- |
| E3012 | 35.1 | `export` outside the main module |
| E3013 | 35.1, 35.4 | The start line or the exported functions are missing, or a second start line |
| E4037 | 35.3 | A world whose memory is not the one block that C gives |
| E4038 | 35.3 | A call of a function that opens a world for C |

| Trigger | Code | Help |
| --- | --- | --- |
| No start line | E3013 | Add a line `export "name_start"`: C calls this function first, with memory and the size of the stack. |
| `--library` and no `export` at all (this row goes before the one above) | E3013 | Write `export "c_name" fn` for each function that C calls, and one start line. |
| `Arena` as a parameter of an exported function that opens no world | E4020 | Use an `arena` statement: its memory comes from the work block. |
| A parameter with a mode of an exported function that would be allowed if `bool` were a number | E4020 | C could have left a byte that is no `bool`. Pass numbers and compare them. |
| A struct that is a C value without a mode, or as the result, of an exported function | E4020 | Pass it with `ref`, or let C give a place as `mut`. |
| A list, a map, saves or a pool as a parameter or the result of an exported function | E4020 | Put pools into a struct, and let C open it as a world. Pass elements as a slice. |
| E4038 | E4038 | Write the literal in a `let` or `var` in the program: this function is for C. |
| An exported function uses resources | E5019 | A stop runs no `defer`, so a resource opened here would stay open. Let C open it. |

**35.12** Coverage that the tests need, in addition to 15.4 and 15.5. The interpreter is not called from C. What the functions compute is compared as always, by a `main` in the same file, in tests that run. The compiler's own tests call libraries from C programs, with Clang and with GCC, and with the sanitizers of 35.10:

- *Calls:* functions called twice, the first time with a stop and the second time without; every type of 35.2, at the limits of each number, mixed, no parameters and 127, no result; names in C that a header defines as a macro; the header compiled with the C program, except as in 27.6.
- *Refusals:* each number of 35.6 and 35.7 for each kind of parameter, just inside and just outside each limit; two reasons in one call, for the order; that nothing was changed, the open world of a refused opening included; overlaps of each pair of kinds, by as few bytes as their alignments allow and by none; a call before the start, from an external function and from a second thread, and then from a third while the first still runs.
- *Starts:* refused and not refused ones after others, with calls, open worlds, new pools and the virtual clock before and after them; a null work block with an `arena` of 0 bytes and an empty pool in it.
- *Worlds:* opened, stepped, closed by a stop and by output that fails, opened again in the same block with the same and with another type; two worlds at a time, and two that one stop closes; a world passed as `ref` after a stop; a world that was moved, of another type, and of another library; a handle of one world used in another, and one from before a new opening; a block that is just long enough and one byte short.
- *Stops:* every code of 11.2 but R0507, R0601 and R0602; in an attempt, in nested ones and in none; in an opening; with open arenas, after which the whole work block is free again; output that fails, in an attempt and in none, and the call after it; the place of the result and the numbers passed as `mut` after all these.
- *Memory and stack:* arenas that fill the work block and are one byte too large, also by rounding alone; a start with another block; the numbers of the example of 35.6, on a thread whose stack is hardly larger; the deepest type of 33 there; the stack that the runtime uses, for each kind of `print` and stop, measured on a stack filled with a pattern (none of these three with AddressSanitizer).
- *The object file:* the names that it defines and needs; two libraries in one program; each of the commands of 35.4 and 35.5 with and without a start line, an exported function and a `main`, and with a use of a missing `main`; a locale with another decimal point; every usage error.
