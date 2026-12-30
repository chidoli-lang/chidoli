# 36. Order of operations and memory of lanes

This section completes 28. It holds for both widths; the examples use four lanes.

**36.1** The order of integer operations decides where a program stops. The check of 28.2 is on the result of **each operation**, never on what comes out in the end. The operations are those that the program writes, in the order of 3.8 and 6.17, for each lane by itself. An implementation
adds nothing up in another order, not even where the sum would then fit or the machine would be faster. So a loop over lanes and a loop over single numbers that are meant to compute the same have other partial results, and other stops:

- **A sum.** With lanes, the partial results are the sum of each lane, then those of adding the lanes up. Either loop can stop with R0101 where the other one ends, also if the sum of all numbers fits.
- If both end, both have the same sum, since each step was exact.
- If no number is negative, or none is positive, both end when the sum of all fits, and both stop when it does not, though not always at the same place in the program.
- With `wrapping_add` for each `+`, neither stops, and both have the same sum, in every order.
- With `f32` and `f64` neither stops, but the sums can differ, since each step rounds (22.1).

These two functions show it, for slices whose length is a multiple of 4:

```text
fn single(xs: ref []i32) -> i32 {
    var sum: i32 = 0
    for i in 0..xs.len {
        sum += xs[i]
    }
    return sum
}

fn in_lanes(xs: ref []i32) -> i32 {
    var sums: i32x4 = zeroed()
    for b in 0..xs.len / 4 {
        sums += load4(xs, b * 4)
    }
    var sum: i32 = 0
    for k in 0..4 {
        sum += sums[k]
    }
    return sum
}
```

| `xs` | `single(xs)` | `in_lanes(xs)` |
| --- | --- | --- |
| `[2147483647, 1, 0, 0, -1, 0, 0, 0]` | Stops with R0101 at its `+=`: 2147483647 + 1 | 2147483647: the lanes are 2147483646, 1, 0 and 0 |
| `[2147483647, -1, 0, 0, 1, 0, 0, 0]` | 2147483647 | Stops with R0101 at the `+=` of `sums`: the lane 0 is 2147483647 + 1 |
| `[2147483647, 0, 0, 0, 0, 1, 0, 0]` | Stops with R0101 at its `+=` | Stops with R0101 at the `+=` of `sum`, after the last load |

The order also decides what happens before a stop:

- **All lanes are one step.** A loop over single numbers does everything for one element, then for the next one. With lanes, the first operation is done for all of them, then the second. So if several operations or elements would stop, another one can be the first, with another place and another code: a `load4` stops with
  R0201 for an element that is missing, before an overflow in an earlier element is computed.
- **What was written.** With `ys[i] = xs[i] + 1` in a loop over `xs` = `[1, 2, 2147483647, 4]`, `ys[0]` and `ys[1]` are written before the stop. With `store4(mut ys, 0, load4(xs, 0) + one)`, where `one` has 1 in every lane, nothing is.
- **A lane that is not wanted stops too.** `select(m, a + b, a)` computes `a + b` in every lane (10.3), and stops if one does not fit that `m` would not choose. `select(m, wrapping_add(a, b), a)` does not.

**36.2** Memory. The sizes and alignments of 28.1 hold everywhere: in 5.5, for elements, fields, columns and payloads, in an arena, and in the C (28.6).

- **Lanes.** The lane `k` lies `k` times the size of the lane type after the start of the value, in a mask `4 * k` bytes, so the lane 0 is first. There is nothing between the lanes and nothing after them.
- **`f64x4` has 32 bytes and `f64x8` has 64, both with the alignment 8**, which is that of one `f64` and not the size of the value. So a load or a store may start at every element of a slice of `f64` from which on all `N` elements are there (28.4), and `f64x4` in a struct takes no more padding than an `f64` does. All other lanes types and the masks have the alignment 4.
- **The masks are shared.** `boolx4` has 16 bytes and `boolx8` has 32, with 4 bytes for each lane, whatever was compared. There is no wider mask for `f64`: `boolx4` from two `f64x4` is half as large as these. In each lane all 32 bits are 1 for `true` and 0 for `false`. A mask is the same value, in the same form, whether it comes from `f32`, `i32`, `u32`,
  `f64`, `filled` or `read_bytes`, so it may choose among lanes of every type that it belongs to.
- **Bytes from values** (33.1) are another form, with nothing of this alignment: a lane of a mask is **one** byte there, 0 or 1. `append_bytes` writes 32 bytes for an `f64x4`, 32 for an `i32x8`, 4 for a `boolx4` and 8 for a `boolx8`.

| Type | Size | Alignment | Where the parts lie |
| --- | --- | --- | --- |
| `struct Cell {` with `hit: boolx4`, `at: f64x4`, `n: i32x4` | 64 | 8 | 0, 16, 48 |
| `struct Mark {` with `on: bool`, `at: f64x4` | 40 | 8 | 0, 8 |
| `struct Both {` with `n: i32`, `at: f64x8`, `hit: boolx8` | 104 | 8 | 0, 8, 72 |
| `Option[f64x4]` | 40 | 8 | The tag at 0, the lanes at 8 |
| `Option[boolx4]` | 20 | 4 | The tag at 0, the lanes at 4 |
| `[3]f64x8` | 192 | 8 | 0, 64, 128 |
