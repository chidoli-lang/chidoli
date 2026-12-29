# Syntax of v0.4.0: calls from C

A C program that exists can call functions of Chidoli, go on after a stop in one, and keep a world of Chidoli from one
call to the next (#1162, #1166). This page proposes the forms. Error codes, exact numbers and sizes belong to the specification. The
other parts of v0.4.0 get their own proposals.

## What the trial showed

A small world, with a pool of shots, was stepped 1,000 times by a Chidoli program, each step in an `attempt`; a third of the
steps stops. Then the C that the compiler wrote for it was left as it is, but for its `main`, and called from a C program written by hand.

- **It works, and little stands in the way.** The C program opened two worlds in its own memory and stepped them in turn. After 333 stops
  the first one had the numbers that the Chidoli program prints, and the second one was not touched. An
  opening with too little memory gave 503, and one with a negative size 501; the program went on. The address and undefined behavior sanitizers found nothing.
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

A C program then does this, and frees both blocks when it likes:

```text
struct World *world;
int64_t shots;
if (game_start(work, sizeof work, 1 << 20) != 0) return 1;
if (game_open(block, sizeof block, 64, &world) != 0) return 1;
while (window_is_open()) {
    int32_t code = game_step(world, key_is_down(), &shots);
    if (code != 0) return code;
}
```

## The rules

- **`export "c_name" fn`** is the mirror of `extern "c_name" fn`. The function is an ordinary one too, and the program can call it,
  except one that returns a world. `export` becomes a keyword. It stands in the main module, so that one file shows all that C can call. No type parameters.
- **Every call gives an `int32_t`**: 0 if the function returned, otherwise the number of the stop, 101 for R0101, or one
  of a few new numbers for a call that was refused before it began. The result goes through the last pointer, and only with 0.
- **What may cross** is what crosses today in the other direction (27.1, 27.2), as seen from C: primitive types without a mode; `ref` and `mut`
  of numbers, of structs and arrays of numbers, and of slices of these; `ref str`; a primitive result or none. `bool` only without a mode, since behind a pointer
  C could have left a byte that is no `bool`. New are worlds and, to open one, an `Arena`. Not lists, maps, unions, `Result`, handles and resources.
- **What is checked at the call**, for a refusal and not a stop: null pointers, alignment, negative lengths, `ref str` that is not UTF-8, and memory of a `mut` parameter
  that overlaps anything else in the call. So exclusivity holds for C too. What cannot be checked, C promises: the memory is there and holds values, and nobody else
  changes it during the call.
- **A file without `main`** is accepted with `--library`. A file with both can be built both ways, which is how it is tested (below).

### A world between two calls

There is no global mutable state, so what lasts from one call to the next belongs to C. Plain numbers and structs can lie in the memory of C as they are.
A pool cannot: its bytes would be open to every mistake. So C gets a pointer to a struct that it cannot look into.

- An exported function with a pool struct as its result opens a world. This is the one place where such a struct is returned: by `return` with its literal, so D4 gets an exception. It has
  exactly one `mut Arena`, which is the block that C gives, and all pools come from it. The struct itself lies in that block too.
- The world lives until C frees or reuses the block. Nothing has to be called for that, as a world holds no resource. C does not move the block.
- A world that was not opened, or of another type, is a mistake of C that is not always found.
- A list or a map cannot be a field of a struct, so neither lasts from call to call yet. The game of v0.2.0 needs only its `World` for that; its order lists are made anew in each step.

### A stop

A stop that no `attempt` catches ends the call, not the C program: the line goes to standard error as always, and C gets the number.
Then **every world that was passed as `mut` is closed**: each later call with it is refused, until C opens a new one. So nobody
goes on with half a step. Numbers and slices of C that were passed as `mut` stay as they were at the stop, and C knows that from the code.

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

Failed output (103) also ends only the call, and closes the worlds. Only an internal error, a bug of the compiler, still ends the process (3).

### Memory, stack, threads and signals

- **Memory.** Chidoli takes none from the system. `game_start`, whose name comes from that of the file, gets one block for all `arena` statements inside calls; it is empty again after each call.
  If it is too small, that is R0502. A world has the block that it was opened with.
- **The stack** is that of the C program. `game_start` is told how many bytes a call may use, and R0401 comes before that, as today, with what the runtime and C functions need set aside. If C
  names more than it has, that is its broken promise. A stack of its own would need a thread: 2.6 µs for each call, and C functions that must run on the main thread, as
  those of windows often must, could not be called from Chidoli.
- **One call at a time.** A second one, from another thread or from a C function that Chidoli has called, is refused. Different threads may call one after the other.
- **Signals** are left alone, also `SIGPIPE`. The handler of today only names bugs of the compiler and memory that the system refuses.

## How it is tested

The interpreter is not called from C. As for external functions (D23), the tests of the compiler check the border itself: a C program that calls
twice, the first call failing and the second succeeding, each refusal, each type. What the functions compute is compared as today, by a `main` in the same file that makes the same calls. `--record` and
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

Several calls at once; resources, lists, maps and unions across the border; a world in more than one struct; the text of a stop for C; shared libraries.
