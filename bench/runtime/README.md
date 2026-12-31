# Run-time workloads

How to run them, the flags and the exit codes: [`bench/README.md`](../README.md).
Targets: D19 in [`docs/design/roadmap.md`](../../docs/design/roadmap.md#performance).

Each workload has three versions doing the same computation on the same data
layout: `.chi`, `_checked.c` (hand-written C with `__builtin_*_overflow`,
division/remainder, and bounds checks), and `_unchecked.c` (hand-written C
without checks). Inputs depend on a runtime `bias` derived from the monotonic
clock so the optimizer cannot precompute the work. Each program runs 50
warm-up frames and 1,000 measured frames, and prints each frame's nanoseconds
and a checksum of every element outside the timed region. Timed runs send
standard error to `/dev/null`, and a run that fails is repeated once with
standard error captured for the error message.

The first four workloads (`particles_aos`, `particles_soa`, `integers`,
`collision`) are kept from v0.0.1 and use the stack only. `slices` measures
v0.0.2 slice parameters over arena-allocated memory; `handles`, `spawn`,
`large_structs`, and `frame_arena` measure v0.0.4 pools, handles, lists, and
per-frame arena reuse; `particles_columns` measures v0.0.5 columns;
`particles_lanes` measures v0.0.7 lanes, masks and columns as arguments;
`sprites` measures v0.1.0 drawing through a linked C file (`sprites_draw.c`)
with a pool, a frame-arena `List[Rect]` and `@noalloc` update and draw functions;
`maps` measures v0.1.0 `Map[i32, i64]` lookups, value replacements, remove/put
churn and `m.values` traversal in an arena. In `saves`, each of 60 places
reserves 9,584 bytes. A save copies the 112-byte world, 48–52 used enemy slots
and 96–104 used shot slots (12 bytes each), and 44–52 live enemy rows
(32 bytes each) and 88–104 live shot rows (40 bytes each). The default run
copies 6,912–7,808 bytes per save. A restore copies back the used slots and
live rows, and restores the world fields. `bytes` reuses two 400,000-byte lists and a
360,000-byte buffer across ten encode and decode passes per frame. `calls` measures
v0.4.0 calls from C into a library (`chidoli build --library`): a shared C host
holds two worlds (each with a 32-element pool and handles that C never sees) and
calls exported functions in turn (6 calls per step: `mut` world and numbers, `ref`
world with result, 8-element `ref` and `mut` slices, and `mut` numbers). It does
not measure a call that stops, opening a world, or two threads. `calls_rare`
complements `calls` by timing five rarer FFI paths in every step of a shared C
host (`calls_rare_host.c`): (1) `ref str` arguments of 39–43 bytes with
non-ASCII UTF-8 letters (64 calls/step), (2) an 8-word parameter list (>6 words:
two slices and four `i64`s, 256 calls/step), (3) refused calls with misaligned/null
pointers (`-3`) and overlapping slices (`-6`, 256 pairs/step), (4) a call that
stops with `R0201` (writing its stop line to standard error and closing its `mut`
world) followed by a refused call (`-7`) on the closed world (1 pair/step), and
(5) closing and reopening the world in the same block (256 calls/step plus a
verification peek). With counts (64, 256, 256, 1, 256), the five shares of Chidoli's step time on
Apple M5 (Darwin arm64, Apple Clang 21.0.0) are about 23%, 26%, 26%, 9%, and
16% (measured by `-paths`: mean of 4 places, each the median across runs of the
per-step mean over measured frames). In `calls_rare_unchecked.c`, kind 3 keeps only the minimal
null/alignment (`-3`) and slice-overlap (`-6`) guards needed to avoid undefined
behavior and return the same refusal codes, and kind 4 keeps only the index check
(`201` closing `head->open`) and open-flag check (`-7`) without writing to
standard error, using `_setjmp`, taking the atomic busy flag, validating UTF-8,
or checking work-block overlaps and full world headers; the ratio against
unchecked C therefore measures the cost of the full FFI safety boundary and stop
reporting while keeping identical host control flow and checksums. `picture`
measures v0.5.0 integer (`u32x8`) and `f64x4` lanes in `@noalloc` functions
over an arena-allocated `1,025 × 259` picture (`u32`) and `f64` slice in the
forms of Appendix N: (1) pasting a `19 × 16` ring sprite with clear color `0`
via `u32x8` mask and `select` (2,400 sprites/frame, positions depending on
`frame` and `bias`), (2) darkening the lower three quarters of the rows via
`>> 1 & 0x7f7f7f7f` (5 passes/frame), (3) summing the lowest bytes with
checked `u32x8` `+` that stops on overflow (4 passes/frame), (4) computing a
wrapping `u32x8` checksum in the manner of FNV-1a, one pixel per step in each
lane (3 passes/frame), and (5) computing `f64x4`
mean and spread (1 pass/frame). Before each pass of (3) and (4) one pixel is
changed, so that no pass can be left out. Row width (259), sprite width (19), and row
count (1,025) are not multiples of 8 or 4, so every part runs a scalar rest.
The per-frame repetitions (2,400, 5, 4, 3, 1) balance the five parts so each
takes roughly 14%–26% (at least a tenth) of Chidoli's frame time (~0.5 ms on
Apple M5, Darwin arm64, with Apple Clang 21.0.0).
The final `u64` checksum mixes the accumulated and final light sums, pixel
checksums, and the IEEE-754 bytes of the accumulated mean and spread.

| Workload | Description | Default size | vs checked C (binding) | vs unchecked C (goal) |
| --- | --- | ---: | ---: | ---: |
| `particles_aos` | Appendix A particle update over `[count]Particle` (4 `f32` fields) | 1,000,000 | 1.05x | 1.10x |
| `particles_soa` | Same particle update over four `[count]f32` arrays | 1,000,000 | 1.05x | 1.10x |
| `integers` | Integer aggregation with checked `+`, `*`, and indexing | 500,000 | 1.05x | 1.50x |
| `collision` | Pairwise float distance checks with bounce branches and hit counters | 2,000 | 1.05x | 1.50x |
| `slices` | `axpy` and 3-point `smooth3` over two arena-allocated `[]f32` slices | 1,000,000 | 1.05x | 1.10x |
| `handles` | Pseudo-random `get` lookups on a `Pool[Item]` with 25% stale handles (free and reused slots) | 400,000 | 1.05x | 1.50x |
| `spawn` | Mass `remove` and `insert` of 25% of a `Pool[Entity]` in mixed slot order, then row update | 160,000 | 1.05x | 1.50x |
| `large_structs` | `get`, field updates, and `set` of 224-byte structs by handle in shuffled order | 64,000 | 1.05x | 1.50x |
| `frame_arena` | Per-frame `arena` with three slices and a `List[f32]`, filled, appended, read, and reused | 400,000 | 1.05x | 1.50x |
| `particles_columns` | `particles_soa` on `soa []T`: by field, element, and call | 1,000,000 | 1.05x | 1.10x |
| `particles_lanes` | Update and bounce off two posts with `f32x8`, `f32x4`, masks, and a scalar rest, in `@noalloc` functions that take whole columns | 500,003 | 1.05x | 1.10x |
| `sprites` | Update integer sprites in a `Pool[Sprite]` (move, bounce off room walls, count down timer), build a `List[Rect]` in a frame arena, and draw via shared C `sprites_draw.c` | 64,000 | 1.05x | 1.50x |
| `maps` | Shuffled `get` with 25% absent keys (non-affine mixed 32-bit keys with hash collisions, absent keys from disjoint IDs), `put` value replacement, `remove`/`put` churn of 10% of keys, and `m.values` update on a `Map[i32, i64]` | 100,000 | 1.05x | 1.50x |
| `saves` | Steps over a two-pool `World` (capacity 64 enemies and 128 shots) with random insert and remove counts, a save per step, periodic restores and lookups of handles kept across them | 800 | 1.05x | 1.50x |
| `bytes` | Ten passes of `append_bytes` and `read_bytes` over 10,000 records (36 serialized bytes, 40 in memory) | 100,000 | 1.05x | 1.50x |
| `attempts` | Steps on a pool (64), a list (128) and a slice (32), each in an `attempt`, 1 in 8 discarded | 2,400 | 1.05x | 1.50x |
| `calls` | C host calling exported library functions across two worlds (32-element pools with hidden handles), mixing `mut`/`ref` worlds, 8-element `ref`/`mut` slices, and `mut` numbers (does not measure stops, opening a world, or two threads) | 32,000 | 1.05x | 1.50x |
| `calls_rare` | C host exercising rarer FFI paths each step: `ref str` with non-ASCII UTF-8, >6-word parameters (slices + numbers), refused calls (`-3`, `-6`), stop (`R0201`) closing a world + closed-world refusal (`-7`), and reopening a world in the same block | 32 | 1.05x | 1.50x |
| `picture` | Appendix N picture operations with `u32x8` and `f64x4` lanes and scalar rests in `@noalloc` functions: sprite paste (`select`), row darken (`>>`, `&`), overflow-checked `u32x8` sum, wrapping checksum, and `f64x4` mean and spread | 1,025 | 1.05x | 1.50x |

The checksums weigh the components of a particle differently (1, 2, 4, 8), and
that of `large_structs` depends on the order in which the timed loop visits the
handles. Checksums from before v0.0.7's codebase review differ for this reason,
and the figures of `large_structs` and against checked C cannot be compared
with earlier ones. On x86-64, figures of `particles_lanes` against checked C
cannot be compared across the v0.1.0 length-0 guard change, which changed its
inlining there. Figures of `calls_rare` cannot be compared with those from
before v0.5.0, when its checked-C UTF-8 scan switched to 8-byte steps and timed
runs sent standard error to `/dev/null` instead of a pipe.

Per decision D19, the `1.05x` figure against checked C is **binding** on every
workload. The figures against unchecked C (`1.10x` for float-heavy workloads,
`1.50x` for mixed and integer-heavy workloads) are **goals** and reported only:
missing a goal does not fail `-accept`, and the cause of each missed goal
belongs in the acceptance pull request. A workload meets a figure when the
unrounded median of five ratios from five separate `bench/runtime` runs is at
most the figure on the idle reference machine (D19, D26).

Hot-loop timing depends on where the loop starts within a 64-byte code block
(on `collision`, placement alone shifts either version by about 4 to 5%). Each
version is built at four shifts (+0, +16, +32, +48 bytes) via a `-include`
assembly pad (directly for C, via a `CC` wrapper for `chidoli build`). The
symbol table is checked so `chdu_main` (Chidoli) and `bench_main` (C) land at
four distinct residues mod 64, 16 bytes apart; a missing or unshifted symbol
fails (exit `2`). For `calls` and `calls_rare`, both the host object (`calls_host.c` / `calls_rare_host.c`, `bench_main`)
and the library object (`calls_step` / `calls_rare_wide`) get separate pads and both are checked. On ELF, the first function after the pad is checked instead
(GCC aligns loops itself so they keep the same place); for the library object, `calls_step` or `calls_rare_wide` as well,
so `calls` cannot be measured with GCC on ELF: in the C of `calls.chi` GCC leaves
`calls_step` at two places instead of four, and the run ends with exit `2`; `calls_rare` has not been tried there yet. In `attempts`
Chidoli may align the two functions of an attempt to 64 bytes itself, which keeps its code at one
place in all four builds. If the places are not different there, each build must have the pad of its
own size and both functions must be aligned (exit `2` otherwise); the C versions always need four
places. The calling loop is not aligned: its place depends on the attempt's code size,
so the four-place mean does not even it out. `-runs N` sets repetitions per
place (default `1`, 1–1000; `-accept` uses `3` so one disturbed run does not
move a median), visiting all four places and rotating which version starts. A
version's figure is the arithmetic mean of its four per-place frame medians,
and ratios divide those figures. This covers code placement only, not data or
stack placement.

On macOS, `CLOCK_MONOTONIC` steps by 1 µs in all three versions: a ~200 µs
frame (`integers`, `slices`, `particles_soa`, `saves`) is exact to ~0.6%,
~320 µs (`bytes` in C) to ~0.3%, and ~800 µs (`collision`) to ~0.12%.

[BASELINES.md](BASELINES.md) lists the checks of the checked C and the differences
between Chidoli and the C baselines.
