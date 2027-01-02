# The C baselines of the run-time workloads

What the checked C of [the workloads](README.md) checks, and where it differs from
Chidoli.

## Checks in the checked C

In the timed loops, the checked C follows the checks listed by
`chidoli check --checks` under 30.2 and the Differences below. Outside those
loops, a row that one sum reads several times is checked once.
`TestWorkloadChecksPinned` runs `chidoli check --checks <name>.chi` on every
workload and compares the output byte for byte against
`bench/runtime/testdata/checks/<name>.txt`. After comparing the checked C with
section 30 and updating its row below, rewrite a file by hand with
`(cd bench/runtime/workloads && chidoli check --checks <name>.chi) > bench/runtime/testdata/checks/<name>.txt`.

When a `.chi` source or section 30 changes, compare the two again:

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
| `calls_rare` | 35.6–35.8 entry checks (lock-free atomic flag, started, null/alignment, lengths, UTF-8 validation of `str`, world head, overlaps); `_setjmp` stop handler and `write` of the stop line to standard error; bounds of `a[i]` and `b[i]` in `wide_mix` and `values[idx]` in `trip_world`; pool allocation checks in `open_world` | bounds of `text[i]` in `text_hash` (7) |
| `picture` | bounds of every `load8`, `store8`, and scalar access in `paste8` and `shade8`, of `load8` in `light8` and `checksum8`, of `load4` in `mean4` and `spread4`, and of scalar accesses in `main`; overflow of `u32x8` and scalar `u32` sums in `light8`, and of row/offset arithmetic in `paste8` and `shade8` | bounds of `sums[k]` and `mixed[k]` (6); bounds of `picture[i]` and `xs[i]` in scalar rests over `full * N..len` (7); `b * 8` in `paste8`, `shade8`, `light8` and `checksum8`, `b * 4` in `mean4` and `spread4`, `full * 8` and `full * 4`, and the sums for `x`, `y`, `p` and `idx` in `main` (1); `% x_span`, `% y_span` and `% pixels` (2, 3); constant shift `>> 1` (4) |
| `lane_kinds` | bounds of every `load8`, `store8`, `load4`, `store4`, of `vel[i]`, `salt[i]`, and `dy[i]` in the scalar rests, and of scalar accesses in `main`; overflow of `i32x8` and scalar `i32` `+` and `-` in `move_clamp8` and `filter_blocks8`, of `pos[p] - 7` and `pos[p] + 7` in `main`, and of `i64` counters (`hits`, `skipped`, `full_hot`, `skipped * 3 + full_hot`, `total_hits`, `total_filter`, `t1 - t0`); conversion of `total_hits` and `total_filter` to `u64` | bounds of `pos[i]`, `noise[i]`, `dx[i]`, and `zone[i]` in scalar rests over `rest..len` (7); `b * 8`, `full * 8`, `b * 4`, `full * 4`, and index/parameter arithmetic in `main` (1); `% count`, `% 5`, `% 4`, and `% 2` in `main` (2, 3); constant shifts `wrapping_shl(a, 5)` and `t >> 7` in `mix_noise4` (4); `i32((frame + n) % 5)` in `main` (5) |
| `table_pool`, `table_list` | bounds of `text[start + k]`, `text[a + k]`, `text[b + k]`, `names.heads[...]`, `names.rows[.rows][...]`, `starts[i]`, `lengths[i]`, and `times[...]`; overflow of `start + k`, `a + k`, `b + k`, `names.lookups`, `names.hits`, `uses`, `rank`, `depth`, `row.uses + depth`, and `t1 - t0`; conversion of `h & mask` to `i64` and of `row.rank`, `row.uses + depth`, `names.lookups`, `names.hits`, and `idx` to `u64`; pool (`R0506`) or list (`R0504`) capacity, the last generation of a new slot (`R0506`), and arena budget checks | `% 17`, `% 3`, `% 13`, `% 2` (2, 3); `b + 1` in `walk_buckets` (1, 5); `i64(hash & 255)` in `score_rows` (5) |
| `transfers` | bounds of `orders[i]`, `bank.balances[...]`, `bank.seen[...]`, `bank.limits[...]` and `times[...]`; overflow of `amount - most`, `balances[i] + amount`, `sum - max_balance`, `seen[i] += 1`, `balances[order.from] -= order.amount`, `digest`, `refused`, `rng * 1103515245 + 12345` and `t1 - t0` | `i + 1`, `987654321 + bias`, `i * 613 + bias`, `i * 37 + bias`, `40 + ...`, `1 + rng % 130` and `frame - warmup_frames` (1); `% max_balance`, `% 200`, `% 8`, `% 2147483647`, `% accounts`, `% 130` and `% 2` (2, 3) |

In `table_pool` and `table_list` no two different words have the same hash, so
the comparisons of length and bytes always find them equal, and the checksum
cannot show a wrong one; `TestTablesWordComparison` checks that path with a
shorter hash. No handle of the pool in `table_pool` is ever used, so what its
slots and handles hold does not reach the checksum, which shows no fault in them
(`handles` and `spawn` read elements by handle).

## Differences between Chidoli and C baselines

The C baselines compile with `-std=c11 -O2 -fwrapv -fno-strict-aliasing
-ffp-contract=off -fno-finite-loops -pthread -lm` and run on a 64 MiB `pthread`
stack so arrays live on the thread stack as in Chidoli. Differences from
sections 14.7 and 14.9 not replicated in C:

- The flags of 14.9 for frame sizes, calls, inlining and placement are omitted.
- Chidoli installs a 256 MiB + 8 MiB guarded stack with a `SIGSEGV`/`SIGBUS`
  alt-stack handler. Checked C has the same `chd_used` stack-budget check (11.3,
  14.7) around the timed helpers of `slices`, `handles`, `particles_columns`,
  `particles_lanes`, `sprites`, `maps`, `saves`, `bytes`, `attempts`, `picture`, `lane_kinds`, `table_pool`, `table_list`, and `transfers`; in
  `calls` and `calls_rare`, Chidoli begins its stack and arena counters anew in each call (35.6, 35.10) and the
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
- In `calls` and `calls_rare`, all three versions link the same host (`calls_host.c` or `calls_rare_host.c`, including the
  header from `chidoli check --c-header`) with a separately compiled library
  object (`chidoli build --library` or `-c`), so the compiler sees no body
  across the call. Checked C does the 35.6–35.8 checks, `_setjmp`, and (in `calls_rare`)
  standard-error stop lines (the timed one with one `write` of a constant, without retrying after
  `EINTR` or a short write), and keeps each body `noinline` (35.10).
  In `calls_rare`, its UTF-8 check follows the library's: it loads 8 bytes at a
  time to step past ASCII groups, jumps to the first byte with a high bit to
  decode one multi-byte character, and tries 8 bytes again. The C compiler may
  inline it; the library's is `noinline`.
  In `calls_rare` it also tests the slots and rows of the pool in one step and writes
  the world in place; Chidoli makes two tests and builds it from temporaries (35.10).
- `spawn_checked.c` does not compare the generation of a reused slot with the
  lowest of the pool (10.10), which the generated C does, so the target is
  harder there, not easier. In `table_pool_checked.c`, `pool_insert` also omits
  the last-generation stop and the raise to `low` in that reuse branch (10.10),
  which the workload never reaches because it never removes.
- Outside the timed region, Chidoli writes via `write` (14.8); C uses `printf`.
