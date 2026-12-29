# Run-time workloads

How to run them, the flags and the exit codes: [`bench/README.md`](../README.md).
Targets: D19 in [`docs/design/roadmap.md`](../../docs/design/roadmap.md#performance).

Each workload has three versions doing the same computation on the same data
layout: `.chi`, `_checked.c` (hand-written C with `__builtin_*_overflow`,
division/remainder, and bounds checks), and `_unchecked.c` (hand-written C
without checks). Inputs depend on a runtime `bias` derived from the monotonic
clock so the optimizer cannot precompute the work. Each program runs 50
warm-up frames and 1,000 measured frames, and prints each frame's nanoseconds
and a checksum of every element outside the timed region.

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
not measure a call that stops, opening a world, or two threads.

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

The checksums weigh the components of a particle differently (1, 2, 4, 8), and
that of `large_structs` depends on the order in which the timed loop visits the
handles. Checksums from before v0.0.7's codebase review differ for this reason,
and the figures of `large_structs` and against checked C cannot be compared
with earlier ones. On x86-64, figures of `particles_lanes` against checked C
cannot be compared across the v0.1.0 length-0 guard change, which changed its
inlining there.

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
fails (exit `2`). For `calls`, both the host object (`calls_host.c`, `bench_main`)
and the library object (`calls_step`) get separate pads and both are checked. On ELF, the first function after the pad is checked instead
(GCC aligns loops itself so they keep the same place). `-runs N` sets
repetitions per place (default `1`, 1 to 1000; `-accept` uses `3`, so that one disturbed
run does not move a median); each visits all four places and rotates which
version starts. A version's figure is the arithmetic mean of
its four per-place frame medians, and ratios divide those figures. This covers
code placement only, not data or stack placement.

On macOS, `CLOCK_MONOTONIC` advances in 1 µs steps in all three versions. A
frame time near 200 µs (`integers`, `slices`, `particles_soa`, `saves`) is therefore
exact only to about 0.6%, one near 320 µs (`bytes` in C) to about 0.3%, and
one of `collision` (~800 µs) to about 0.12%.

## Checks in the checked C

In the timed loops, the checked C follows the checks listed by
`chidoli check --checks` under 30.2 and the Differences below. Outside those
loops, a row that one sum reads several times is checked once. When a `.chi`
source or section 30 changes, compare the two again:

| Workload | Checks kept | Left out, by item of 30.2 |
| --- | --- | --- |
| `particles_aos`, `particles_soa` | none | bounds of `[count]T` by the loop variable (6) |
| `integers` | overflow of the sum, the product and the total | bounds (6); `% 97 + 1` (1) |
| `collision` | overflow of the hit counters | bounds (6); `i + 1` (1) |
| `slices` | bounds of `xs[i]` in `axpy`, all four of `smooth3` | bounds of `ys[i]` in a loop over `ys.len` (7) |
| `handles` | overflow of `stale`; the tests of a handle | bounds of `order[i]` (7) |
| `spawn` | bounds of `perm`, `handles` and the rows; overflow of `idx + frame` and the counters | `batch - 1 - k`, `offset + k` and `base_hp + k % 17` (1); `% count` (2, 3) |
| `large_structs` | overflow of `ticks` and `score`; the tests of a handle | bounds of `handles[i]` (7) |
| `frame_arena` | bounds of the slices, `a[k]` included; growth of the list | bounds of `out[i]` (7); `i * 3 + 1` (1); `% count` (2, 3) |
| `particles_columns` | bounds of each column access | none |
| `particles_lanes` | bounds of every load, store and scalar access; overflow of `i += n` | bounds of `posts[k]` (7); `pos.len - 4` (1) |
| `sprites` | bounds of `room.tiles` and `sprites.rows`; overflow of `x + vx`, `-vx`, `y + vy`, `-vy`, `timer - 1`; growth of the list | `x / tile_size`, `y / tile_size` (2, 3); `row * room_width + col` (1) |
| `maps` | overflow of `found`, `absent`, `offset + k`, `batch - 1 - k`, `offset + rev`, `frame + k`; zero check of `% n`; bounds of `live_keys[pos]`; map capacity in `put` | bounds of `lookup_keys[i]` and `values[i]` (7); overflow of `% n` (3); `i64(key)` (5) |
| `saves` | `save` and `restore` index (R0201) and pool-id (R0510) checks, plus the empty-place check (R0509) on `restore`; `insert` generation and capacity checks (R0506); handle tests and bounds of `handle_at` and row access; zero checks of remainders by live row counts; overflow of updates to `score`, `frame`, `hp`, `mood`, `life`, `kept`, `ops`, and of `world.frame - back`; `f32` → `i64` checks in the restore digest | `% 60`, `% 3`, `% 16`, `% 35`, `/ 16` (2, 3); churn counts, bounded row index arithmetic and conversions (1, 5); constant shifts and `r >> u32(k)` (4) |
| `bytes` | `append_bytes` list capacity check (R0504) and float NaN canonicalization (33.1); `read_bytes` range/length check, `bool` validation (`<= 1`) and non-canonical NaN rejection (33.1, 33.3); `append` list capacity check (R0504); overflow of `ok += 1` | bounds of `src[i]` in `encode_pass` (7); bounds of `next.tag[0]` (6); `i64(step)` (5) |
| `attempts` | room of the attempt (R0503); zero checks of remainders by lengths; bounds; generations, capacities (R0506, R0504); handle tests; overflow of `+=`, `-=` | `k * 7`, `i64(r) + ...`, `k * 3`, `1 + ...`, `20 + ...` (1); `i64(r)`, `u32(k * 3)` (5); `r >> u32(k * 3)` (4) |
| `calls` | 35.7 entry checks (lock-free atomic flag, started, null/alignment, lengths, world head, overlap); `_setjmp` stop handler (35.10); overflow of `world.tick += 1`; bounds of `src[i]` and `dst[i]` in `calls_mix`; handle tests in `get`/`set` | bounds of `world.handles[i0]` and `world.handles[i1]` (6) |

## Differences between Chidoli and C baselines

The C baselines compile with `-std=c11 -O2 -fwrapv -fno-strict-aliasing
-ffp-contract=off -fno-finite-loops -pthread -lm` and run on a 64 MiB `pthread`
stack so arrays live on the thread stack as in Chidoli. Differences from
sections 14.7 and 14.9 not replicated in C:

- The flags of 14.9 for frame sizes, calls, inlining and placement are omitted.
- Chidoli installs a 256 MiB + 8 MiB guarded stack with a `SIGSEGV`/`SIGBUS`
  alt-stack handler. Checked C has the same `chd_used` stack-budget check (11.3,
  14.7) around the timed helpers of `slices`, `handles`, `particles_columns`,
  `particles_lanes`, `sprites`, `maps`, `saves`, `bytes` and `attempts`; in
  `calls`, Chidoli sets its stack and arena counters in each call (35.6, 35.10) and the
  checked C does not, while the remaining workloads call no user function when
  timed, and built-in helpers like `pool_get` check no budget. No C helper is
  marked `noinline` since v0.0.6 (except the attempt in `attempts`, 34.9, and
  the export bodies in `calls`, 35.10), which lets the C compiler inline Chidoli
  functions too (14.7). Clang has a lower limit for that in Chidoli's C (14.9),
  so it may inline a helper in the baselines only, which makes the targets
  harder to meet.
- The arena of each frame in `sprites` has the budget check of `arena`, but the C
  takes its memory from one buffer: a test and an addition less.
- `chidoli build` compiles the file that `sprites` links with the flags of 14.9;
  the baselines link one compiled with the flags above.
- The map of `maps` in C stores the mask of its table; the struct of 25.6 has no
  room for one, so Chidoli works it out from `cap`. The hash (one multiplication)
  and the linear search are the C's own choice (25.6). The mask makes the target harder. Compare again when the
  compiler's map changes.
- Checked C in `bytes` makes one range check for all 36 bytes of a record.
  The encoded size is constant, so rule 33.6 of specification revision 5
  lets the compiler do the same.
- In `attempts`, C copies and restores by hand. Checked C recovers as well,
  with `_setjmp` in a `noinline` function (34.9). The step opens no arena, so
  `chd_open` and `chd_top` are not kept; none stops when timed, so a caught
  stop has no number and no line.
- In `calls`, all three versions link the same `calls_host.c` (including the
  header from `chidoli check --c-header`) with a separately compiled library
  object (`chidoli build --library` or `-c`), so the compiler sees no body
  across the call. Checked C does the 35.7 checks and `_setjmp` in each export
  and keeps each body `noinline` (35.10).
- Outside the timed region, Chidoli writes via `write` (14.8); C uses `printf`.
