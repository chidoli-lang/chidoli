# Syntax of v0.5.0: lanes of integers and of `f64`

v0.0.7 brought lanes of `f32` ([`syntax-v0.0.7.md`](syntax-v0.0.7.md)). It left out lanes of integers and of `f64`, since integer lanes
needed an answer for overflow and no sample needed them ([its rules](syntax-v0.0.7-rules.md#not-in-v007)). This page brings
both for v0.5.0, as confirmed in [#1258](https://github.com/chidoli-lang/chidoli/pull/1258). Error codes and exact rules belong to the specification.

## What the trial showed

C written by hand as Chidoli would emit it, with the flags of 14.9 and 4,096 elements. Each load, store and index
is checked where Chidoli would check it. Medians of 401 measurements, the middle one of three runs. A first look, not a measurement for D19:

| Loop | Clang, AArch64: single, lanes | Clang, x86-64: single, lanes | GCC, x86-64: single, lanes |
| --- | ---: | ---: | ---: |
| Paste `u32` pixels, but not the clear ones | 740, 230 ns | 830, 312 ns | 1,017, 461 ns |
| Find an `i32` that is not there | 900, 540 ns | 834, 207 ns | 835, 1,252 ns |
| Count the `i32` above a limit | 2,310, 260 ns | 819, 383 ns | 816, 413 ns |
| Sum of `i32`, checked | 920, 340 ns | 833, 344 ns | 833, 2,014 ns |
| Sum of `i32`, lanes that wrap | 920, 200 ns | 833, 189 ns | 833, 416 ns |
| `x * 3 + 1` for `i32`, checked | 1,420, 1,170 ns | 1,441, 1,862 ns | 1,639, 3,141 ns |
| `x * 3 + 1` for `i32`, lanes that wrap | 1,420, 230 ns | 1,441, 413 ns | 1,639, 513 ns |
| `x * 3` for `i32`, checked | 1,370, 900 ns | 1,214, 2,431 ns | 1,233, 2,601 ns |
| Sum of `i64`, checked | 930, 670 ns | 834, 818 ns | 835, 817 ns |
| Sum of `i64`, lanes that wrap | 930, 420 ns | 834, 389 ns | 835, 390 ns |
| Sum of squares, `f64` | 1,880, 580 ns | 2,401, 596 ns | 2,414, 713 ns |
| Count the `f64` below a limit | 2,330, 510 ns | 1,408, 434 ns | 1,229, 1,178 ns |

"Single" always has the checks of today. So:

- **Without arithmetic** (paste, find, count) integer lanes gain 1.7 to 8.9 times with Clang. GCC loses in the search, whose `any_of` it keeps as eight steps.
- **A checked `+` has a cheap form after all**, against what v0.0.7 expected: 2.4 to 2.7 times faster than single numbers with Clang, the C compiler that Chidoli
  uses by default. With GCC it is 2.4 times slower, also in a second form that was tried.
- **For a checked `*` no cheap form was found.** Alone it is 1.5 times faster on AArch64 and 2 times slower on x86-64. Another way to write it may do better.
- **`i64`** gains only 2% on x86-64 when checked, since a step of 16 bytes holds only two; lanes that wrap gain 2.1 to 2.2 times.
- **`f64`** gains 3 to 4 times in a sum. The masks of today, with 4 bytes for each lane, serve it too.

## The main forms in one program

It pastes a row of a sprite into a picture, adds up numbers, makes a checksum and a mean of squares. It prints `7`, `9`, `136`, `8846118` and `93.5`.

```text
let blank: u32 = 0

// Leaves the picture as it is under the clear pixels of the sprite.
@noalloc
fn paste(row: mut []u32, sprite: ref []u32) {
    let none: u32x8 = filled(blank)
    let blocks = sprite.len / 8
    for b in 0..blocks {
        let under = load8(row, b * 8)
        let over = load8(sprite, b * 8)
        store8(mut row, b * 8, select(over == none, under, over))
    }
    for i in blocks * 8..sprite.len {
        if sprite[i] != blank {
            row[i] = sprite[i]
        }
    }
}

// Stops if a lane, or the sum of the lanes, does not fit in an `i32`.
@noalloc
fn total(xs: ref []i32) -> i32 {
    var sums: i32x8 = zeroed()
    let blocks = xs.len / 8
    for b in 0..blocks {
        sums += load8(xs, b * 8)
    }
    var sum: i32 = 0
    for k in 0..8 {
        sum += sums[k]
    }
    for i in blocks * 8..xs.len {
        sum += xs[i]
    }
    return sum
}

// Reads whole blocks of eight. It is meant to wrap, and says so.
@noalloc
fn checksum(row: ref []u32) -> u32 {
    let factor: u32x8 = filled(16777619)
    var mixed: u32x8 = filled(2166136261)
    for b in 0..row.len / 8 {
        mixed = wrapping_mul(mixed ^ load8(row, b * 8), factor)
    }
    var sum: u32 = 0
    for k in 0..8 {
        sum = wrapping_mul(sum ^ mixed[k], 16777619)
    }
    return sum
}

// `xs` has at least one number.
@noalloc
fn mean_square(xs: ref []f64) -> f64 {
    var sums: f64x4 = zeroed()
    let blocks = xs.len / 4
    for b in 0..blocks {
        let v = load4(xs, b * 4)
        sums += v * v
    }
    var sum = sums[0] + sums[1] + sums[2] + sums[3]
    for i in blocks * 4..xs.len {
        sum += xs[i] * xs[i]
    }
    return sum / f64(xs.len)
}

fn main() {
    var row: [16]u32 = filled(7)
    var sprite: [16]u32 = filled(9)
    sprite[3] = blank
    paste(mut row, sprite)
    print(row[3])
    print(row[4])
    var whole: [16]i32 = zeroed()
    var real: [16]f64 = zeroed()
    for i in 0..16 {
        whole[i] = i32(i) + 1
        real[i] = f64(i) + 1.0
    }
    print(total(whole))
    print(checksum(row))
    print(mean_square(real))
}
```

## The forms

**1. Types.** `i32x4`, `i32x8`, `u32x4`, `u32x8`, `f64x4` and `f64x8` join `f32x4` and `f32x8`, with the same rules: value types, never passed to C, no conversion
from a single number but `filled`. No new masks: a comparison of any lanes gives `boolx4` or `boolx8`, so one mask can choose among lanes of any type with as many lanes.

**2. The same names.** `load4`, `load8`, `store4` and `store8` take slices of `i32`, `u32` and `f64` too, and `load8(xs, i)` has the lanes of the elements of `xs`. `filled`,
`zeroed`, `v[k]`, `select`, `any_of`, `all_of` and `count_of` stay as they are; `sqrt` takes lanes of `f64`.
An array literal in a load stays an array of `f32`, as today: `load4([1.0, 2.0, 3.0, 4.0], 0)` is an `f32x4`. For other lanes the array gets its type first: `let xs: [4]f64 = [1.0, 2.0, 3.0, 4.0]`.

**Programs of today keep their meaning, with one exception.** The six names of the types become predeclared, so a program that declares one of them, such as `struct i32x4`, becomes an
error and has to rename it, as with `f32x4` in v0.0.7.

**3. Operators.**

| Written as | Lanes of | Each lane is |
| --- | --- | --- |
| `+`, `-`, unary `-` | all; unary `-` not `u32` | As for a single number: with integers the program stops (R0101) if one lane does not fit |
| `*`, `/` | `f32`, `f64` | As for a single number |
| `==`, `!=`, `<`, `<=`, `>`, `>=` | all | The comparison, in a mask |
| `&`, `\|`, `^`, `~` | `i32`, `u32` | As for a single number |
| `v >> n` | `i32`, `u32` | As for a single number, with one `n` for all lanes |
| `wrapping_add`, `wrapping_sub`, `wrapping_mul` | `i32`, `u32` | As for a single number: never stops |
| `wrapping_shl(v, n)` | `i32`, `u32` | As for a single number, with one `n` for all lanes |

- **`+` means the same everywhere.** One rule of today stays whole: only code that is marked wraps. An operation that stops writes no part of its result, and the line of the stop names no lane. What an operand did before stays done.
- **Shifts** take an unsigned `n`, a literal is a `u32`, and both stop (R0103) if `n` is 32 or more, `wrapping_shl` too.
- **Integer `*`, `/`, `%` and `<<` on lanes are errors.** The help for `*` names `wrapping_mul` and the loop over single numbers. Lanes exist for speed only, and the checked `*` that was tried makes a program slower on x86-64 without a word.
- `saturating_` and `checked_` functions, `min`, `max` and `wrapping_neg` are not there: `select(a < b, a, b)` gives the smaller ones, and `wrapping_sub` from lanes of zero negates.

## How it is tested

As lanes of `f32` are: conformance programs for each rule, with a stop in each lane, and random programs, compared between the compiler and the interpreter, with Clang and GCC. The sample of v0.5.0 is a small picture:
sprites pasted with a clear color, a half-dark shade by `>>` and `&`, a checksum that wraps, and the mean and spread of numbers in `f64`, each with lanes and without, with the same results; its `f64` inputs are chosen so that the order of adding changes nothing. A workload of D19 measures the integers.

## The state of a run

The maintainer put the structure of the compiler first in v0.5.0 (#1250). One part of it is the lanes types, written out in many places; that is changed without waiting for this page, since no program's C changes. The other is that the C keeps the
state of a run in static variables. Lanes do not need that changed. For threads, some of it would need one copy for each thread (where a stop goes, the bytes of open arenas), some one for all (the record, the numbers of pools, the work block
of a library), and which is which follows from how threads may use memory, which the design of parallel execution in v0.6.0 decides (#1341). Moving it now could make each call slower, before anything gains.

## Alternatives not taken

| Form | Alternative | Why not |
| --- | --- | --- |
| `+` stops | `+` on integer lanes is an error, and only `wrapping_add` exists | Whoever needs a sum that must be right would have to prove its bounds or look for the overflow by hand, though Clang makes the check fast |
| `+` stops | `+` wraps | The same sign would mean two things, and one of them silently |
| `*` is an error | `*` stops too | See above; it can be added later without changing a program |
| `boolx4` for all | A mask for each size of element, such as `mask64x4` | More names, and a comparison of `f64` could not choose among `f32` in v0.5.0, which has no conversions. Whether it is faster was not tried |
| `load8` for all | `load8_i32` | The slice says it already |

## Not in v0.5.0

- **`i64` lanes**, by the figures above, and lanes of 8 and 16 bits, until a sample needs them.
- **Conversions between lanes**, such as `i32x8` to `f32x8`: no sample needs them. They would follow the ones of single numbers.
- What v0.0.7 left out: loads with a mask or from scattered places, swapping lanes, and loops that choose lanes by themselves.
