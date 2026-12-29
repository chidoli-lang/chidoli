# Syntax of v0.4.0: calls from C

A C program that exists can call functions of Chidoli, go on after a stop in one, and keep a world of Chidoli from one
call to the next (#1162, #1166). This page brings the forms, as confirmed in
[#1184](https://github.com/tkakkie/chidoli/pull/1184). Error codes, exact numbers and sizes belong to the specification. The
other parts of v0.4.0 get proposals of their own.

## What the trial showed

A small world, with a pool of shots, was stepped 1,000 times by a Chidoli program, each step in an `attempt`; a third of the
steps stops. Then the C that the compiler wrote for it was left as it is, but for its `main`, and called from a C program written by hand.

- **It works.** The C program opened two worlds in its own memory and stepped them in turn. After 333 stops
  the first one had the numbers of the Chidoli program, and the second one was not touched. The address and undefined behavior sanitizers found nothing.
- **A stop without an attempt leaves a torn world**: one step had already counted the frame and inserted a shot.
- **What a call costs**, medians of 9 runs on a laptop, a first look and not a measurement for D19:

| The call from C | Time |
| --- | --- |
| On the stack of the C program, stops only caught | 8 ns |
| The same, and the world is put back after a stop | 16 ns |
| Handed to a thread with a stack of its own | 2,636 ns |

A second trial took the examples of this page, on a thread with a stack of 512 KiB. A call with the checks below, but for those of slices and strings, took 7 ns. The
arenas opened in a call lay in a block of C, and one too small gave 502. A recursion without end gave 401, and the next call worked. A world whose pool was
full was refused afterwards, and the other world went on. Not tried: slices and strings from C, C functions called from inside, output that fails, Linux.

## The main form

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

`chidoli build --library game.chi -o game.o` writes an object file, and `chidoli check --c-header game.chi` what C needs to call it:

```text
struct World;
int32_t game_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t game_open(void *storage, int64_t storage_len_, int64_t shots, struct World **result_);
int32_t game_step(struct World *world, bool fire, int64_t *result_);
```

A C program then does this, and frees both blocks at its end:

```text
void *work = malloc(1 << 20);
void *block = malloc(1 << 16);
struct World *world;
int64_t shots;
if (game_start(work, 1 << 20, 1 << 20) != 0) return 1;
if (game_open(block, 1 << 16, 64, &world) != 0) return 1;
while (window_is_open()) {
    int32_t code = game_step(world, key_is_down(), &shots);
    if (code != 0) return code;
}
```

## The rules

- **`export "c_name" fn`** is the mirror of `extern "c_name" fn`. The function is an ordinary one too, and the program can call it,
  except one that returns a world. `export` becomes a keyword. It stands in the main module, so that one file shows all that C can call. It has no type
  parameters and, since a stop runs no `defer`, does not use resources, as 34.7 says for an attempt.
- **`export "c_name"` alone** stands exactly once in a program with exports and names the function that C calls first. Before it has succeeded, every other call is refused. Two equal names in C are an error, and
  no other name of the object file is seen outside, so one C program can link several libraries. The header's guard gets this name too.
- **Every call gives an `int32_t`**: 0 if the function returned; above 0 the number of the stop, 101 for R0101; below 0 a call
  that was **refused** and changed nothing, or, with a number of its own, output that failed. The result goes through the last pointer, and only with 0.
- **What may cross** is what crosses today in the other direction (27.1, 27.2), as seen from C: primitive types without a mode; `ref` and `mut`
  of numbers, of structs and arrays of numbers, and of slices of these; `ref str`; a primitive result or none. `bool` only without a mode, since behind a pointer
  C could have left a byte that is no `bool`. New are worlds and, to open one, an `Arena`. Not lists, maps, unions, `Result`, handles and resources.
- **What is checked at the call**, before anything else is done with it: null pointers (but a slice or `str` of length 0 may have one), alignment, lengths that are negative or too large, `ref str` that is not UTF-8, and overlaps. What is passed as `mut` and the place of the
  result overlap nothing else in the call, nor the work block; a world counts as its whole block. So exclusivity holds for C too.
- **What C promises**, since no check finds it: the memory is there, holds values (but for results) and may be used, and written if `mut`, with these types in C11 (27.3); a world was opened by this library with this type; nobody else uses
  what is `mut` and nobody changes what is `ref` during the call, and C never reads, writes or passes on a part of a block.
- **A file with exports needs no `main`** unless it is built as a program. A file with both can be built both ways, which is how it is tested (below).

### A world between two calls

A program has no global mutable state, so what a program keeps from one call to the next belongs to C (the library itself keeps only what 35.6 names). Plain numbers and structs can lie in the memory of C as they are.
A pool cannot: its bytes would be open to every mistake. So C gets a pointer to a struct that it cannot look into.

- An exported function with a pool struct as its result opens a world. This is the one place where such a struct is returned: by `return` with its literal, made in place, so D4 gets an exception.
  The function has exactly one `mut Arena`, the block that C gives. All pools come from it, as in a declaration (8.7), and the struct itself lies in it too.
- A block comes from `malloc` or is as well aligned and without a type of its own; an array of bytes will not do. It has at most 1 GiB, the limit of arenas today, and belongs to one world alone; no block in use overlaps another or a work block, of any library.
  The world lives until C frees or reuses the block, also for an opening that stopped; from then on C does not use the old pointer. Nothing has to be called, as a world holds no resource. C neither moves nor copies the block.
- As a net, not a promise: an opening that is not refused first marks a world that was in the block as closed; a refused one leaves it as it was. Each call checks that the world lies where it was opened.
- Handles stay safe over all worlds of a library: the numbers of its pools go on through all calls, openings and repeated starts within one process, and none comes twice. When they run out, that is R0507.
- A list or a map cannot be a field of a struct, so neither lasts from call to call yet. The game of v0.2.0 needs only its `World` for that; its order lists are made anew in each step.

### A stop

A stop that no `attempt` catches ends the call, not the C program: the line goes to standard error as always, and C gets the number, also if the line cannot be written. This is an exception to D7 and D36.
Then **every world that was passed as `mut` is closed**: each later call with it is refused, until C opens a new one. So nobody
goes on with half a step. Numbers and slices of C that were passed as `mut` stay as they were at that moment, and C knows that from the code.

To go on with the same world, the function says so, with what v0.3.0 has:

```text
export "game_try_step" fn try_step(world: mut World, fire: bool) -> bool {
    arena room(65536) {
        match attempt(mut room, step(mut world, fire)) {
            Ok(shots) {
                return true
            }
            Err(stop) {
                return false
            }
        }
    }
}
```

A room too small for the world is a stop outside the attempt, so it closes the world too. Failed output, which no `attempt` catches, also ends only the call, with its number below 0, and leaves worlds and other memory as a stop does. Only an internal error, a bug of the compiler, still ends the process (3).

### Memory, stack, threads and signals

- **Memory.** Chidoli takes none from the system. `game_start` gets the **work block** for all `arena` statements inside calls; it is empty again after each call.
  What does not fit, with the bytes lost to alignment, is R0502. C keeps this block too, until a new `game_start` between two calls gives another.
- **The stack** is that of the C program. `game_start` is told how many bytes are free for Chidoli at each call, on whatever thread; too few are refused. From that comes the budget of 11.3: what the runtime needs is
  set aside, and a real frame may be four times its counted cost (11.8). So R0401 comes first, as today. C functions called from inside need their stack on top of it. If C names more than there is, the program can crash. A stack of its own would need a thread: 2.6 µs for each call, and C functions that must run on the main thread, as
  those of windows often must, could not be called from Chidoli.
- **One call at a time** in a library, `game_start` included. A second one, from another thread or from a C function that Chidoli has called, is refused at once, before it touches anything. Different threads may call one after the other.
  A C function called from inside returns normally and never jumps out.
- **Signals** are left alone. If C does not ignore `SIGPIPE` and `SIGXFSZ`, a closed pipe or a file that is too long ends the process, as for output of its own. The handler of today only names bugs of the compiler and memory that the system refuses.

## How it is tested

The interpreter is not called from C. As for external functions (D23), the tests of the compiler check the border itself: a C program that calls
twice, the first call failing and the second succeeding, each refusal, each type. What the functions compute is compared as today, by a `main` in the same file that makes the world itself and then calls the same functions; opening, refusing, closing and using a block again are tested from C alone. `--record` and
`--replay` stay for programs. Programs without `export` do not change, so D19 is not touched for them; a new workload measures the call.

## Alternatives not taken

| Form | Alternative | Why not |
| --- | --- | --- |
| A world stays between calls | Only numbers and structs cross; C keeps the state | No pools and handles, which are what Chidoli has to offer a game |
| C opens the world with a function | Chidoli keeps it in a global variable | Global mutable state, and only one world |
| A stop closes the world | Every call is an attempt by itself | A copy at each call that no line shows, and room for it that nobody chose, as in [v0.3.0](syntax-v0.3.0.md#alternatives-not-taken). |
| `export "name" fn` | `pub fn` is enough | `pub` is for modules; the name in C would be a guess |
| A code from each call | A function that C calls after a stop | It must not return, so C would have to jump |

## Not in this part

Several calls at once; resources, lists, maps and unions across the border; a world in more than one struct; the text of a stop for C; shared libraries; a way to ask how many bytes a world
needs, so C gives more than enough, or tries.
