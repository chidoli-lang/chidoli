# Parallel Execution C Trial

Reproducible C11/pthreads trial for the table in point 13 of
[`docs/design/parallel-performance.md`](../../docs/design/parallel-performance.md).

## What it measures

`src/flock.c` simulates 100,000 birds on a 128×128 spatial grid from a fixed
PRNG seed. Each frame rebuilds the grid sequentially, then runs two parallel
passes (`steer_part` and `move_part`) over fixed-size parts claimed from one
atomic counter, with the calling thread participating. Afterward it measures
empty parallel-dispatch latency (`20,000` iterations) and empty dispatch after
`2 ms` idle (`200` iterations).

`go run ./bench/parallel` builds `src/flock.c` with `CC` (default `clang`),
runs `1, 2, 4, 8` and all hardware threads at part size `1,024` and part sizes
`64, 1,024, 4,096, 50,000` at `8` threads, verifies bit-for-bit equality of the
birds across all runs and of the force sum across thread counts at part size
`1,024` only, and prints a Markdown report.

- Speed-up in both tables is relative to 1 thread with part size `1,024`.
- The empty-statement column is a mean; the after-2-ms-idle column is a median.
- Each run may take at most 10 minutes.
- The spinning limit (`SPIN_LIMIT = 20000`) counts CPU pause iterations, not elapsed time.

## Running

```sh
go run ./bench/parallel                       # Markdown report
go run ./bench/parallel -json parallel.json   # also write every frame time as JSON
go test ./bench/parallel                      # small reproducibility test
```

Flags: `-birds` bird count (1 to 1,000,000), `-frames` frame count, `-spin` spin before sleeping (`1` or `0`), `-empty` empty-dispatch iterations, `-idle` after-2-ms-idle iterations, `-seed` PRNG seed, `-json` JSON output path.
Exit statuses (of the built program; `go run` turns every non-zero status into `1`): `0` success, `1` result mismatch (still writes `-json` if set), `2` usage or build/run/write error.
