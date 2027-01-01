# Very long functions

Programs whose C takes the C compiler much longer than their size suggests.
None of the targets of [D26](../decisions.md) has such a shape. For most of the
programs here, splitting the function helps. How the targets are measured is in
[`compile-time.md`](compile-time.md).

## Many loops and long expressions

Clang's time grows faster than the source when
one function has very many loops over a slice. SliceLoops, built with
`--no-cache` on the reference machine (Clang 21, 2026-12-27, processor
time, the median of three runs):

| Loops | Source | C, whole file | Build |
| --- | --- | --- | --- |
| 125 in one function | 21 kB | 105 kB | 0.14 s |
| 250 in one function | 42 kB | 193 kB | 0.48 s |
| 500 in one function | 84 kB | 368 kB | 3.8 s |
| 500 in four functions, with the same output | 84 kB | 371 kB | 0.46 s |

At 500 loops Clang takes 3.7 s, and 0.5 s without its pass
`ConstraintEliminationPass`, which removes conditions that follow from
earlier ones. The machine code of these programs is the same without it;
of 127 other programs (the run-time benchmarks and tests) only the
benchmark `maps` changes, by one branch. The pass stays on all the same:
only an internal option of Clang turns it off, and a function of this
length is rare and can be split (#985).

Build time also grows faster than the source for loops over no slice.
`fn f(n: i64) -> i64` adds up `k` in many loops `for k in 0..n { s += k }`,
and `main` prints `f(3)`, or the sum of the four functions' results,
measured the same way:

| Loops | Source | Build |
| --- | --- | --- |
| 125 in one function | 5 kB | 0.21 s |
| 250 in one function | 10 kB | 0.69 s |
| 500 in one function | 21 kB | 4.5 s |
| 125 in each of four functions | 21 kB | 0.72 s |

With `0..10` in place of `0..n`, 500 loops take 2.2 s in one function and
0.59 s in four. There the time is not in `ConstraintEliminationPass` but
mostly in the passes that unroll loops, remove repeated values and thread
jumps (#1018).

Four more shapes, measured the same way (2026-12-31, at d3792e4a, #1291):

1. `fn work(a: f64x8, k: f64x8) -> f64x8` begins with `var x: f64x8 = a`,
   repeats `x = select(x < k, x * k, x + k)` and returns `x`. `main` passes
   `filled(1.5)` and `filled(1.25)` and prints one lane.
2. `fn h0(k: i64) -> i64` returns `k`, `h1` returns `h0(k) + h0(k + 1)`,
   `h2` returns `h1(k) + h1(k + 1)`, and so on. The table counts `h1` to
   the last one, and `main` prints `h3(1)`.
3. `fn work(ps: mut soa []P)`, where `P` has the `f32` fields `x` and `y`,
   repeats the loop `for i in 0..ps.len { ps[i].x += ps[i].y }`. `main`
   passes a `soa [8]P` of zeros.
4. `fn work(xs: mut []i32)` repeats a loop `for i in 0..xs.len / 8` that
   has the statements `let v: i32x8 = load8(xs, i * 8)` and
   `store8(mut xs, i * 8, v + one)`, where `one` is `filled(1)`. `main`
   passes a `[16]i32` of zeros.

| Shape | Build | Slowest pass of Clang, and its share |
| --- | --- | --- |
| 1, until #1339 | 125 statements: 0.35 s, 250: 1.4 s, 500: 4.3 s | `SROAPass`, 5.9 of 6.8 s |
| 1 with `f64x4`, until #1339 | 500: 1.2 s, 1,000: 4.3 s | not looked at |
| 1 with `f32x8` | 500: 0.24 s | not looked at |
| 2, at d3792e4a | 1,000 functions: 0.74 s, 2,000: 2.1 s, 4,000: 6.4 s | `IPSCCPPass`, 5.6 of 11.0 s |
| 3 | 125 loops: 0.29 s, 250: 0.82 s, 500: 4.8 s | `ConstraintEliminationPass`, 3.6 of 5.3 s |
| 4 | 125 loops: 0.26 s, 250: 0.84 s, 500: 5.2 s | `ConstraintEliminationPass`, 3.6 of 5.5 s |

The builds are processor time. The shares are elapsed time, of the largest
size, from one run of Clang with `-ftime-report` while the other three
files were compiled too; compare them only with each other.
Since #1339, the C for `select` on lanes of `f64` chooses two values at a
time, with the two 32-bit lanes of the mask made wider first. Shape 1 takes
0.27 s, 0.41 s, 0.90 s and about 2.3 s for 125, 250, 500 and 1,000
statements (median of three, one day, busy machine; the last 1.5 to 2.4 s). With `f64x4`, 500 take 0.32 s and 1,000 take 0.64 s; with `f32x8`,
unchanged, 0.27 s and 0.49 s then. In pairs, GCC compiled comparisons
of `f64` lanes faster but the program ran slower, so they still write lane
by lane.
Since #1357, the C declares the stack counter `chd_used` as an array of
one element: `IPSCCPPass` tracks scalars through long chains of calls and
skips arrays. For shape 2, the median user time of three builds fell from
0.77 to 0.54 s for 1,000 functions, from 2.11 to 1.08 s for 2,000 and from
7.83 to 2.06 s for 4,000. The machine code of 18 workloads (not `calls` and
`calls_rare`) and of the first two chains did not change, with Clang or GCC.
With the 500 loops of shape 4 in four functions, 125 in each, which `main`
calls in turn with the same array, the build takes 0.88 s.

## Many exits from inner blocks

A function that leaves many inner blocks with a `?` wrote one C `return` of
the whole result for each. With Clang the build time grew 4 to 11 times for
each doubling. Since #1452, a function with 256 or more such returns has one
`return` before its body, and the others jump backward to it. `chidoli build
--no-cache`, Clang 21 on arm64, best of three, elapsed time, a busy machine,
before and after:

| Block, repeated in one function | 500 | 1,000 | 2,000 |
| --- | --- | --- | --- |
| `if find(i) is Some(g) { drop check(0 - g)? }` | 2.05 s, 0.37 s | 16.2 s, 0.86 s | 111 s, 2.05 s |
| the same with `match` | 1.43 s, 0.38 s | 15.2 s, 0.94 s | 116 s, 2.09 s |
| `arena a(8) { drop check(0 - i)? }` | 1.94 s, 0.27 s | 8.24 s, 0.55 s | 65.7 s, 1.14 s |

Above about 3,200 the time grows faster than the number again. Making the
shared result `volatile` avoids most of that, but a call that returns 512 bytes
then took three times as long, so it is not used. GCC 15.2 on
x86-64 took about twice as long for each doubling from 500 to 2,000 blocks
already before; it takes 13 to 37% less time for the new C.

Two more shapes stay as they are (codebase review of v0.6.0, #1406):

- **Pool operations.** 1,000 repeats of `insert`, `remove` and `get` with `set`
  in one function take 11 to 15 s, in functions of 20 repeats 3.6 s.
- **Resources.** A function with 2,000 resources open at once takes 5.8 to
  8.7 s.

## Many instances of generic functions

The ceiling of 12.6 on time and
memory leaves out the C compiler. In this program `f0` returns 1, each of
`f1` to `f13` adds the results of two calls of the function before it, with
an array of one and an array of two copies of its argument, and `main`
prints `f13(1)`. Its 1 kB of source becomes 21 MB of C. `check` takes 0.06 s,
the build 49 s of processor time (one run, with the machine, Clang and
options of the loops at the top of this file), and its largest process has a maximum resident set of 0.7 GB. Up
to `f12` the build takes 9.7 s, up to `f11` 2.8 s. `check` still accepts
`f14`, and `f15` exceeds a limit of 24.6 (E9001) (#1018).
