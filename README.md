# Chidoli

Chidoli is an experimental programming language for **reproducible real-time
processing**: systems that run on a fixed tick or once per input, keep their
state in memory, and gain value from producing the same result for the same
input. Games and simulations are the first targets.

> **Status:** early and experimental. v0.6.1 is accepted: programs of several
> files, with numbers, booleans, vectors, [lanes](spec/v0.6.1/28-lanes.md) of 4
> or 8 `f32`, `f64`, `i32` or `u32` that are computed together, with masks,
> loads and stores, structs, fixed-size arrays,
> slices, structures of arrays, lists, maps, strings, bytes written as `'A'`,
> tagged unions, `Option`, `Result`, generic functions and types, and pools
> whose elements are reached through handles compile and run. A result that
> is not needed is [dropped on purpose](spec/v0.6.1/37-dropped-values-and-one-case.md)
> with `drop`, but never a `Result` or a resource, also not inside an
> `Option`, and `if e is Some(x) {` asks for one case of an `Option`. They can
> call C functions with numbers, `bool` and pointers. A resource that C opens, such as
> a file, has one owner, and the compiler checks that it is closed exactly
> once, unless the program stops with an error first. It also checks that a
> function marked `@noalloc` takes no new memory from the system or an arena;
> for a C function the mark is a promise, and [section 29](spec/v0.6.1/29-noalloc.md) names what does not count. Checks that ranges
> of integers prove needless are left out. The state of pools, or of a struct
> that holds them, can be kept in memory and put back later, and an old handle
> never finds an element that took the place of its own. Values of [byte
> types](spec/v0.6.1/33-bytes.md), which hold no handles, can be turned into
> bytes and read back, with the same bytes on every machine. An
> [attempt](spec/v0.6.1/34-attempts.md) calls a function and catches most stops
> in it. After such a stop, or if the function returns an `Err` or a `None`,
> what it was given to change is as it was before, except that pool generations
> stay spent and handles it made stay invalid for good, and the program goes on.
> A program can also be built as a library, and a [C program calls its
> functions](spec/v0.6.1/35-calls-from-c.md): C owns the loop, gives the
> memory, and a stop reaches it as a number. Lists and slices can be
> [fields of a struct](spec/v0.6.1/38-lists-and-slices-in-structs.md), so
> several tables stand together in one; column slices, maps, strings and saved
> states cannot. A function cannot return a list, a slice, a column slice, a map,
> a string, a saved state or a pool, and only a function that opens a world for C
> can return a struct that holds pools, lists or slices. Resources cannot be
> stored in other types than `Option` and `Result`. One column of a structure of arrays can be passed as a slice, but a
> whole element of it cannot be passed by reference. The
> [roadmap](docs/design/roadmap.md) says what each later version adds, and
> everything may still change.

## What it aims for

These are the goals; v0.6.1 has only some of them.

- **Memory safety without lifetime annotations and without a GC.** Borrows are
  argument modes (`ref`, `mut`) that end with the call. Temporary data lives in
  arenas. Long-lived relationships are generational handles into pools.
- **Determinism.** No undefined behavior, fixed evaluation order, defined
  integer overflow (it stops the program), restricted floating-point
  optimizations, no global mutable state.
- **Whole-state snapshots.** Data contains no pointers, only values and
  handles, so state can be copied, saved and restored as bytes.
- **Stable frame times.** No GC, fixed capacities, no reallocation while
  running.
- **One way to write it.** No synonyms in the syntax, enforced naming, and
  error messages that say how to fix the code.

The compiler is written in Go and emits C, which is built with Clang.

```text
struct Particle {
    x: f32
    y: f32
    vx: f32
    vy: f32
}

fn main() {
    var particles: [1000]Particle = zeroed()
    let dt: f32 = 0.016

    for i in 0..particles.len {
        particles[i].x += particles[i].vx * dt
        particles[i].y += particles[i].vy * dt
    }

    print(particles[0].x)
}
```

This program works today, on Linux and macOS (x86-64 and AArch64). Save it as
`particles.chi` and, with Go 1.27 or later and Clang installed, run it from the
root of this repository:

```sh
go run ./compiler/cmd/chidoli run particles.chi
```

It prints `0`, because every position and velocity starts at zero.

The other commands are `build`, which writes an executable, `check`, which
reports errors without building (with `--checks` it also lists the checks left
in the program, and with `--layout` how its structs, unions and column arrays
lie in memory, or with `--c-header` the C declarations of its external
functions), and `fmt`, which writes the one canonical layout (`fmt
--check` only says whether a file has it). `run` and `build` take C files of
external functions with `--link`; `run --record` saves what came from outside,
and `run --replay` runs the program again with it. Builds without `--link` may
reuse stored results unless `--no-cache` is given.
Longer programs are the
[flocking sample](spec/v0.0.2/appendix-b-flocking-sample.md), the
[room sample](spec/v0.0.3/appendix-c-room-sample.md), which needs a C file
that defines `draw_tile`, the
[bodies sample](spec/v0.0.4/appendix-d-bodies-sample.md), which spawns and
removes the elements of a pool, the
[columns sample](spec/v0.0.5/appendix-e-columns-sample.md), which runs one
computation over an array of structs and over a structure of arrays, the
[level sample](spec/v0.0.6/appendix-f-level-sample.md), three modules that read
a level through a C file and remove rows from two pools with one generic
function, the [lanes sample](spec/v0.0.7/appendix-g-lanes-sample.md), which
runs the same update, search, count and sum for one dot at a time and for
eight at once, and the [game sample](spec/v0.6.1/appendix-h-game-sample.md), a
small 2D game of five modules whose C file draws into memory; it goes back to
earlier frames and writes its world into bytes. The
[order book sample](spec/v0.3.0/appendix-k-order-book-sample.md) discards wrong
messages and ends with the same book as without them. The
[screen sample](spec/v0.6.1/appendix-l-screen-sample.md) is the same game,
without going back or saving, as a library, to play in a window that a C program
opens with SDL3. The newest is the
[picture sample](spec/v0.6.1/appendix-n-picture-sample.md), which pastes rings
into a small picture and sums it up, once for one number at a time and once with
lanes, with the same results.

## An AI-built language

This project is also an experiment: **how far can AI coding agents take a
language implementation with minimal human involvement?**

- Specifications are written by Claude Code.
- Conformance tests and a reference interpreter are written by Antigravity.
- The compiler is written by Codex.
- Pass/fail is decided by tests and CI, not by any AI.
- A human only fixes the syntax, accepts each version as complete, and
  approves or rejects changes to recorded decisions. Every human
  intervention is logged in [`log/interventions.md`](log/interventions.md);
  the rows of an accepted version move to [`log/archive/`](log/archive/).

See [`docs/workflow.md`](docs/workflow.md) for how this works.

## Documents

- [Specifications](spec/README.md) — the exact rules of each version
- [Design overview](docs/design/overview.md) — goals and rationale
- [Safety model](docs/design/safety.md)
- [Errors, handles and data layout](docs/design/runtime.md)
- [Syntax and style](docs/design/syntax.md)
- [Roadmap and verification plan](docs/design/roadmap.md)
- [Decisions](docs/decisions.md) — the fixed design decisions
- [Workflow](docs/workflow.md) — roles and the per-version loop

## Contributing

Issues with ideas, questions and bug reports are welcome. Pull requests from
people are not accepted, because the experiment is to see what the agents can
do on their own. See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)
