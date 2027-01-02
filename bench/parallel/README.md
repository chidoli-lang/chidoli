# Parallel Execution Benchmarks

Workloads and runner for points 8 and 13 of
[`docs/design/parallel-performance.md`](../../docs/design/parallel-performance.md).

## Workloads (`src/`)

Each workload comes as a Chidoli `parallel` program, a Chidoli program with
ordinary loops in place of `parallel` (criterion 2), and a checked C11/pthreads
program sharing `src/parallel_common.h` with the same parts, bounds/overflow/stack-budget
checks, and atomic work counter:

1. **Flock** (`flock.chi`, `flock_loop.chi`, `flock_checked.c`, and the original
   unchecked `flock.c`): 100,000 birds on a 128×128 spatial grid, rebuilt
   sequentially each frame, followed by two `parallel` passes (`steer_part` and
   `move_part`) over parts of 1,024 birds.
2. **Picture** (`picture.chi`, `picture_loop.chi`, `picture_checked.c`): a
   1024×1024 image divided into 16-row parts; each pixel runs a 64-iteration
   escape-time shader with smooth shading, hashed per part and across all pixels.
3. **Triad** (`triad.chi`, `triad_loop.chi`, `triad_checked.c`):
   `a[i] = b[i] + k * c[i]` over three `f64` arrays of 16,777,216 elements
   (384 MiB total, > 4× last-level cache), reporting memory bandwidth in GB/s.
4. **Empty statement** (`empty.chi`, `empty_checked.c`): criterion 5 latency of
   a `parallel` statement with one part per thread whose function only returns,
   both back-to-back and after 2 ms without work.

## Running

```sh
go run ./bench/parallel                       # full suite and point 13 criteria
go run ./bench/parallel -small                # small sizes for CI (no time judging)
go run ./bench/parallel -json parallel.json   # also write metadata and every frame time
go test ./bench/parallel                      # interp (in-order & reverse) vs loop vs C (1..4T), criteria, TSan
```

While the Chidoli compiler does not translate `parallel` yet, the runner notes
this in one line for the Chidoli `parallel` side and still builds and runs all C
programs and the Chidoli loop-form programs.

Flags: `-small` small CI sizes without judging times, `-birds`, `-flock-part`,
`-frames`, `-width`, `-height`, `-part-rows`, `-picture-frames`, `-triad-count`,
`-triad-part`, `-triad-frames`, `-spin` (`1` or `0`), `-empty`, `-idle`, `-seed`,
`-json`.

Exit statuses (of the built binary; `go run` turns every non-zero status into `1`):
`0` all judged criteria met and all results equal bit for bit, `1` result mismatch
or a judged criterion not met (still writes `-json` if set), `2` usage or
build/run/write error.
