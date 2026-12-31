# 28. Lanes and masks

**28.1** Types. These ten types are predeclared:

| Type | A value is | Size | Alignment |
| --- | --- | --- | --- |
| `f32x4`, `f32x8` | 4 or 8 `f32` | 16, 32 | 4 |
| `i32x4`, `i32x8` | 4 or 8 `i32` | 16, 32 | 4 |
| `u32x4`, `u32x8` | 4 or 8 `u32` | 16, 32 | 4 |
| `f64x4`, `f64x8` | 4 or 8 `f64` | 32, 64 | 8 |
| `boolx4`, `boolx8` | 4 or 8 `bool` | 16, 32 | 4 |

The last two are the **mask types**, the others the **lanes types**. The values that a value of one holds are its
**lanes**, numbered from 0. The type of a lane is the **lane type**: `f64` for `f64x4`. `i32x4`, `i32x8`, `u32x4` and `u32x8` are the **integer lanes types**, the other lanes types
the **float lanes types**. A lanes type and the mask type with as many lanes **belong together**: `boolx4` belongs to `f32x4`, `i32x4`, `u32x4` and `f64x4`. 36.2 says how they lie in memory.

They are value types (5.9) of the depth 0 (5.6), no explicit-copy types (5.7), and may stand wherever a value type may
(5.10). None of them is a primitive type, a struct or an array. So none stands after `distinct`, as a key of a map (25.1),
as the element of a column array or slice (21.1) or, at any depth, in the type of an external function (27.1): all E4020. They have
no fields, `len` included (E4005), no conversion (E4014 for `f32(v)` and `i32(v)`, E3005 for `f32x8(x)`) and no `print` (E4001).

`zeroed()` gives lanes that are all `0.0`, `0` or `false`. `filled(x)` with an expected lanes or mask type is accepted too: `x`
expects the lane type or `bool`, is evaluated once, and is the value of every lane; such an expected type is no wrong shape (13.3). Both are allowed in constant expressions (6.9).
There is no literal of lanes, and a single number becomes one only by `filled`.

Accepted: `let step: f32x8 = filled(dt)` with `dt: f32`, `var sums: f32x4 = zeroed()`, `let none: boolx8 = zeroed()`,
`let ones: u32x8 = filled(1)`, `sums = other` with `other: f32x4`, the types `[4]f32x8`, `List[f32x4]` and `Option[boolx4]`, a struct field `speed: f32x8`,
`fn blend(a: f32x4, b: f32x4) -> f32x4 {`, and `let half: f32x8 = filled(0.5)` at top level.
Rejected: `let v = filled(1.0)` (E4009), `let v: f32x8 = 1.0` (E4001 at `1.0`), `let v: f32x8 = filled(1)` (E4001 at `1`),
`let v: f32x4 = w` with `w: f32x8`, `w: i32x4` or `w: f64x4` (E4001 at `w`), `let v: u32x4 = filled(-1)` (E4002), `v.x` and `v.len` (E4005), `copy(v)` (E6002), `print(v)` (E4001),
`type Speed = distinct f32x4` and `Map[f32x4, i64]` (E4020 at `f32x4`), `struct f32x4 {` and `struct i32x4 {` (E3002).

**28.2** Operators. With `a` and `b` of one lanes type `L`, `m` and `n` of one mask type `M`, and `K` the mask type that belongs
to `L`, these operators are defined in addition to those of 6.4 and 22.3:

| Written as | Result | Each lane is |
| --- | --- | --- |
| `a + b`, `a - b`; `-a`, but not for lanes of `u32` | `L` | The operation on the lanes with the same number |
| `a * b`, `a / b`, for float lanes only | `L` | The operation on the lanes with the same number |
| `a & b`, `a \| b`, `a ^ b`, `~a`, for integer lanes only | `L` | The operation on the lanes with the same number |
| `a >> c`, for integer lanes only, `c` of any unsigned integer type | `L` | The lane of `a`, shifted by `c` as 6.6 says |
| `a == b`, `a != b`, `a < b`, `a <= b`, `a > b`, `a >= b` | `K` | The comparison of the lanes with the same number |
| `m & n`, `m \| n` | `M` | `true` if both lanes, or at least one, are `true` |
| `~m` | `M` | `true` if the lane of `m` is `false` |

A lane of a float lanes type is one operation of 22.1, so none stops, and a comparison with a NaN gives what it gives for one `f32` or `f64`.
A lane of an integer lanes type is what 6.4 to 6.6 say for one `i32` or `u32`, and so are the stops:

- `a + b`, `a - b` and `-a` stop with **R0101**, at the operator, if the mathematical result of at least one lane is not representable in the lane type.
- `a >> c` stops with **R0103**, at the operator, if `c` is 32 or more. `c` is evaluated once, after `a`, and is the amount for every lane.

An operation that stops has no result: no lane of it is written, stored or seen, also none that fits, and the line of the stop (13.2) does not say which lane it was. It stops once, however many lanes do not fit.

The result and the stop are the same on every platform, however many lanes its machine computes at once. An implementation never fuses the operations
of a lane, and never regroups them (36.1).

For each binary operator of the table that gives an `L` or an `M`, its `op=` follows 7.3 and 6.18. The place is evaluated once, its old
value is read as a whole before any lane is written, and if the operation stops, the place keeps it whole. The operators are allowed in constant expressions, where a stop is E7001 (6.9).

The operands are typed as 6.2 says, or 22.4 beside a vector, with no exception for a single number: the two operands of `+`, `-`, `*`, `/`, `&`, `|`, `^` and of a comparison are a pair, and the expected type of the whole
is expected for both operands of such a pair, but not in a comparison. Every other operator follows 6.4 as it stands: two operands of a pair with different types are E4001. Its table has no lanes and no
masks, so what the table above does not have is **E4002**: `%`, `<<`, `and`, `or` and `not` on either, `*` and `/` on integer lanes, unary `-` on lanes of `u32`, `&`, `|`, `^`, `~` and `>>` on float lanes,
arithmetic, comparisons, `^` and `>>` on masks, and each `op=` of these. The amount of a shift is typed as 6.2 and 6.6 say, with the default `u32`: a signed one, lanes or a mask is E4015. A mask is no condition (E4003, 7.5).

Accepted, prints `5`, `-1.5` and `inf`:

```text
fn main() {
    let a: f32x4 = filled(2.0)
    var b: f32x4 = filled(1.5)
    print((a * b + a)[0])
    b *= filled(-1.0)
    print(b[3])
    b = a / zeroed()
    print(b[1])
}
```

Rejected, with `v, w: f32x8`, `u: f32x4`, `x: f32` and `m: boolx8`: `v * 2.0` and `2.0 * v` (E4001 at `2.0`), `v * x` (E4001 at `x`),
`x * v` (E4001 at `v`), `v + u` (E4001 at `u`), `v < filled(1.0)` (E4009 at `filled`), `v += 1.0` (E4001 at `1.0`),
`v % w`, `v << 1`, `v >> 1`, `v & w`, `m == m`, `m + m` and `m ^ m` (E4002 at the operator), `m and m` (E4002), `if v < w {` (E4003).

Accepted, prints `-4`, `15` and `2`:

```text
fn main() {
    let a: i32x4 = filled(-7)
    let b: u32x4 = filled(240)
    let low: u32x4 = filled(31)
    print((a >> 1)[3])
    print((b >> 4 & low)[0])
    var n: i32x4 = filled(5)
    n -= filled(3)
    print(n[2])
}
```

Stops, with `let top: i32x4 = filled(2147483647)`, `let low: i32x4 = filled(-2147483648)` and `let none: u32x4 = zeroed()`: `let a: i32x4 = top + filled(1)` (R0101 at `+`), `let b: u32x4 = none - filled(1)` (R0101 at `-`),
`print((-low)[0])` (R0101 at `-`), `print((top >> 32)[0])` (R0103 at `>>`).
Rejected, with `v, w: i32x8`, `p: u32x8` and `x: i32`: `v * w`, `v / w`, `v % w` and `v << 1` (E4002 at the operator), `v *= w` (E4002), `v + 1` (E4001 at `1`), `v + x` (E4001 at `x`), `v + p` (E4001 at `p`), `-p` (E4002),
`v >> w` (E4015), `v >> x` (E4015), and at top level `let over: i32x4 = filled(2147483647) + filled(1)` (E7001).

**28.3** One lane. `v[k]` with `v` of a lanes or mask type is the value of the lane `k`, of the lane type or a `bool`. What 6.12 and 6.2 say of an
array with as many elements as `v` has lanes holds for it: any integer type may be the index, `i64` is the default, another type is
E4006 at the `[`, and an index out of bounds stops with **R0201** at the `[`. 30.2 holds for it too.

A lane is a value and not a place, also when `v` is a place:

- An assignment target or a `mut` argument whose chain contains the index of a lane is error **E5008**, at its first token.
  It is found and treated like one that contains a swizzle (22.6).
- As an argument for a `ref` parameter it is a value that is kept until the call returns (6.20).
- The place that it uses (8.7) is `v`, as for a swizzle, and `v` must be initialized (8.1).
- In a constant expression it is E7002 at the `[`, like any index (6.9).

Accepted, prints `10`: the loop adds the lanes in the order that it shows, and its index needs no check.

```text
fn main() {
    let xs: [4]f32 = [1.0, 2.0, 3.0, 4.0]
    let v = load4(xs, 0)
    var sum: f32 = 0.0
    for k in 0..4 {
        sum += v[k]
    }
    print(sum)
}
```

Stops with R0201 at the `[`: `print(v[4])` in that `main`.
Rejected, with `var v: f32x4`, `s` a struct with a field `v: f32x4` and `fn raise(x: mut f32)`: `v[0] = 1.0` and `raise(mut v[0])` (E5008 at `v`),
`s.v[0] += 1.0` (E5008 at `s`), `v[1.0]` (E4001 at `1.0`), `v[true]` (E4006), `v[0].x` (E4005).

**28.4** Loads and stores. These built-ins (10.1) join those of sections 10, 22 and 25. `N` is 4 for `load4` and `store4`, and 8 for
`load8` and `store8`:

| Built-in | Signature | Meaning |
| --- | --- | --- |
| `load4(xs, i)`, `load8(xs, i)` | `xs`: `ref []E`, `i`: any integer type → the lanes type of `E` with 4 or 8 lanes | The lane `k` is `xs[i + k]`, for each `k` from 0 to `N - 1` |
| `store4(mut xs, i, v)`, `store8(mut xs, i, v)` | `xs`: `mut []E`, `i`: any integer type, `v`: the lanes type of `E` with 4 or 8 lanes | Writes the lane `k` of `v` to `xs[i + k]`, for each `k` from 0 to `N - 1` |

- **`E` is `f32`, `i32`, `u32` or `f64`, and `xs` chooses it.** 6.20 comes first: a `mut` that is missing, or that a load does not take, is E4021, and then no rule of this section adds an error at `xs`. If `xs`, without its `mut`, is a place of a slice type or one that 6.20 or 21.10 allows for a slice parameter,
  the type of its elements chooses, and an expected type of the call has no part in this: one of the four is `E`; with any other, `E` is unknown, which is E4001 at the first token of `xs` after `mut`. Every other `xs` without an E4021 is typed as an argument for `ref []f32` in a load and for `mut []f32` in a store, with `f32` as `E`, so `load4([1.0, 2.0, 3.0, 4.0], 0)` is an `f32x4` everywhere.
  `E` is also unknown if `xs` has an E4021 and is no such place, has another error, or has an unknown type (13.3). The expected type of `v` is the lanes type of `E`, unknown if `E` is. The type of a load is unknown if `xs` has any error or an unknown type.
- The arguments are evaluated in order (6.17). Then there is **one check** for all lanes: if `i < 0` or `i + N > xs.len`, as mathematical
  numbers, so that no `i` of any type overflows, the program stops with **R0201**, reported at the name of the built-in,
  before any element is read or written. `i` need not be a multiple of `N`.
- `xs` is an argument for a slice parameter (6.20): an array, a list, the rows of a pool or map, or a column (21.10) may be
  given too, and for a load an array literal. `i` is an index as the one of `handle_at` is (6.2), with the default `i64`; one that is not of an integer
  type is E4001. `v` expects the lanes type of `E`.
- An element of a distinct type or a struct does not fit: `xs` of the type `[]Meters` or `[]Vec4` is E4001, and so is `[]i64`, `[]u8` or `[]bool`.
- A store has no result. It is used as `append` is: as a call statement (7.4, 7.12), and E4017 as a value. A load as a statement is
  E4017.
- `xs` of a store is passed as `mut`, so 8.7 holds: `store8(mut xs, i, load8(xs, i) + v)` is E5009. The program binds the new value with
  `let` first.
- The check is a `bounds check` in the list of 12.10, at the name. The compiler never leaves it out.

Accepted, prints `2`, `6` and `0.5`:

```text
fn main() {
    var xs: [6]f32 = [1.0, 2.0, 3.0, 4.0, 5.0, 6.0]
    let v = load4(xs, 1)
    print(v[0])
    let twice = v + v
    store4(mut xs, 2, twice)
    print(xs[3])
    store4(mut xs, 0, filled(0.5))
    print(xs[3])
}
```

Stops with R0201 at the name, in that `main`: `let w = load4(xs, 3)`, the same with `load8(xs, 0)` and `load4(xs, -1)`, and `store4(mut xs, 9223372036854775807, v)`,
which writes nothing.
Rejected, in that `main`, the loads after `let w =`: `load4(xs)` (E4007), `load4(xs, 0.5)` (E4001 at `0.5`), `load4(xs, true)` (E4001 at `true`), `load4(mut xs, 0)` (only E4021), `load4(1.0, 0)` (E4001 at `1.0`),
`store8(mut xs, 0, v)` (E4001 at `v`), `store4(xs, 0, v)` and `store4([1, 2, 3, 4], 0, filled(1))` (only E4021), `let s = store4(mut xs, 0, v)` and `load4(xs, 0)` alone as a statement (E4017).

Accepted, with `ns: ref []i32`, `ps: mut []u32`, `ds: ref []f64` and `a: mut Arena`: `let v = load8(ns, 0)` (an `i32x8`), `store4(mut ps, 0, filled(7))`, `let d = load4(ds, 0)` (an `f64x4`), `let z = load4(alloc_zeroed(mut a, 4), 0)` (an `f32x4`).
Rejected, with the same names: `let v: f32x8 = load8(ns, 0)` (E4001 at `load8`), `store4(mut ps, 0, load4(ns, 0))` (E4001 at `load4`), `store4(mut ps, 0, filled(0.5))` (E4001 at `0.5`), `let v: f64x4 = load4([1.0, 2.0, 3.0, 4.0], 0)` (E4001 at `load4`),
`load4([1, 2.0, 3.0, 4.0], 0)` (E4001 at the `1`), with `xs: mut []i64` `load4(xs, 0)` (E4001 at `xs`) and `store4(xs, 0, filled(1))` (only E4021), and with `var x: f32 = 1.0` `store4(mut x, 0, filled(1.0))` (E4001 at `x`).

**28.5** Functions of lanes and masks.

| Built-in | Signature | Meaning |
| --- | --- | --- |
| `sqrt(v)` | `v`: a float lanes type; the result has the type of `v` | The square root of each lane, as 22.5 says for one `f32` or `f64` |
| `wrapping_add(a, b)`, `wrapping_sub(a, b)`, `wrapping_mul(a, b)` | `a`, `b`: the same integer lanes type `L` → `L` | Each lane is what 10.1 says for the lanes with the same number; never stops |
| `wrapping_shl(a, n)` | `a`: an integer lanes type `L`, `n`: any unsigned integer type → `L` | Each lane is what 10.1 says for the lane of `a` and `n`; stops with **R0103**, at the name, if `n` is 32 or more |
| `any_of(m)`, `all_of(m)` | `m`: a mask type → `bool` | Whether at least one lane is `true`; whether every lane is `true` |
| `count_of(m)` | `m`: a mask type → `i64` | How many lanes are `true` |
| `select(m, a, b)` | `m`: a mask type; `a`, `b`: the same type, a lanes or mask type with as many lanes as `m`; the result has that type | Evaluates `m`, `a`, `b` in order. Each lane is the one of `a` where the lane of `m` is `true`, otherwise the one of `b` |

- The argument of `any_of`, `all_of` and `count_of` has no expected type; one that is not a mask is E4001 at it.
- The argument of `sqrt` is typed as in 22.5; only a type that is neither `f32`, `f64` nor a float lanes type is E4001.
- The `wrapping_` functions are typed as 6.2 and 10.2 say for single numbers: `a` and `b` are a pair with the expected type of the whole, and so is a single number beside lanes E4001. Lanes that are no integer lanes, and masks, are E4001 at the operand on the left;
  the amount of `wrapping_shl` is E4015 if its type is no unsigned integer type.
- Of the integer functions of 10.1 and 10.8, only these four take lanes. Lanes for `wrapping_neg`, a `checked_` or a `saturating_` one are E4001 at the operand on the left. `wrapping_sub(zero, v)` with `let zero: i32x8 = zeroed()` negates, and `select(a < b, a, b)` gives the smaller numbers.
- **The first argument chooses the form of `select`.** It expects `bool`, as 6.2 says, and where 6.2 checks that an operand has this
  expected type, an operand whose own type is a mask type passes too. So `select(m & n, a, b)` and `select(~m, a, b)` are accepted, and
  `select(zeroed(), 1, 2)` still has a `bool`. If the first argument is then a `bool`, the call is that of 10.1, which takes lanes and masks as
  any other value type. If it is a mask, the call is that of the table.
- `a` and `b` are a pair with the expected type of the whole (6.2), and 10.2 holds for them, in both forms and also if the first argument has an error or an unknown type. The type of the call is that of the pair, also if that of the first argument is unknown; only an error in an argument makes it unknown, as 13.3 says. With a mask, if they are a pair without an error and
  their type is no lanes or mask type with as many lanes as `m`, that is E4001 at the operand typed first.
- Both `a` and `b` are always evaluated (10.3), so a `select` does not guard a load that is out of bounds.
- As for the other built-ins, a wrong number of arguments is E4007, an unused result E4017 (7.4), and a call in a constant expression
  E7002 (6.9).

With float lanes, `select(a < b, a, b)` gives the one of `b` where the two are equal or one of them is NaN. One mask chooses among lanes of any type that it belongs to: `select(ds < limit, a, b)` with `ds, limit: f64x4` and `a, b: u32x4`.

Accepted, prints `true`, `false`, `2`, `3` and `-4`:

```text
fn main() {
    let xs: [4]f32 = [1.0, -2.0, 3.0, -4.0]
    let v = load4(xs, 0)
    let zero: f32x4 = zeroed()
    let below = v < zero
    print(any_of(below))
    print(all_of(below))
    print(count_of(below))
    print(select(below, -v, v)[2])
    print(select(true, v, -v)[3])
}
```

Rejected, with `v: f32x8`, `u: f32x4`, `m: boolx8` and `n: boolx4`: `select(m, v, u)` (E4001 at `u`), `select(n, v, v)` (E4001 at the first `v`),
`select(m, 1.0, 2.0)` (E4001 at `1.0`), `select(v, v, v)` (E4001 at the first `v`), `select(m & n, v, v)` (E4001 at `n`), `select(m, v, filled(0.0))` without an
expected type (E4009 at `filled`), `any_of(v)` and `any_of(true)` (E4001 at the argument), `assert(m)` (E4001 at `m`), `count_of(m)` as a statement (E4017).

Accepted, with `a, b: u32x4` and `n: u8`: `wrapping_add(a, b)`, `wrapping_mul(a, filled(3))` with the expected type `u32x4`, `wrapping_shl(a, n)`, `wrapping_shl(a, 31)`. Stops: `let c = wrapping_shl(a, 32)` (R0103 at `wrapping_shl`).
Rejected, with `v: f32x4`, `k: i32x4` and `m: boolx4` too: `wrapping_mul(a, 3)` (E4001 at `3`), `wrapping_add(a, k)` (E4001 at `k`), `wrapping_add(v, v)` and `wrapping_add(m, m)` (E4001 at the first operand), `wrapping_shl(a, b)` (E4015), `sqrt(a)`, `wrapping_neg(k)` and `checked_add(a, b)` (E4001 at the first operand).

**28.6** Translation to C. This continues 14.

| Chidoli | C |
| --- | --- |
| `f32x4`, `f32x8` | `typedef struct { float e[4]; } chd_f32x4;` and the same with `e[8]` as `chd_f32x8` |
| `i32x4`, `u32x4`, `f64x4` and those with 8 lanes | The same with `int32_t`, `uint32_t` and `double`, as `chd_i32x4`, `chd_u32x4`, `chd_f64x4` and so on |
| `boolx4`, `boolx8` | `typedef struct { int32_t e[4]; } chd_boolx4;` and the same with `e[8]` as `chd_boolx8`. A lane is 0 for `false` and -1 for `true`, and never another number |

- The C asserts the sizes and the alignments of 28.1, as 14.3 says, for each of these types that it uses. Each is stored in this form everywhere: in variables, elements, fields, parameters and results. A parameter without a mode is read through the pointer at each use, as a struct is (14.7).
- An operator, `sqrt`, `select` and `filled` evaluate their operands into temporaries (14.6) and then compute every lane into a temporary that holds the
  result. For `op=` the result is stored after all its lanes are computed, or a part of the lanes at a time if the operands are
  in temporaries, each part is computed from the same lanes of the target, and nothing can stop after the first store: then no program sees a difference. The C may compute four lanes at once, in a local type
  `float`, `int32_t` or `uint32_t` with `__attribute__((vector_size(16)))`, or two in one of `double` or `int64_t`, which Clang and GCC define on every platform of 1.3 and whose operators work lane by
  lane. A value is then one, two or four of these, and the values go between this form and the stored one through `memcpy`. For lanes of `double`, two lanes of a mask may also be a local pair of `int32_t` with `vector_size(8)`, stored and read in the same way;
  `__builtin_convertvector` makes the two `int64_t` from it, or it from them, so that each lane stays 0 or -1. No address of a value of such a type is
  made from another address. So only the local variables of such a type have a larger alignment than that of 28.1, which the C compiler gives them; what is stored, loaded or written needs no more than 28.1. No other form of vectors, no option for a certain processor and
  no function of a processor's own header is used.
- `select` with a mask is not `c ? a : b` (14.5): each lane of the result is `m.e[k] != 0 ? a.e[k] : b.e[k]`, computed from the temporaries, or the same through `&`, `|` and `~` on the bits.
- `sqrt` is `sqrtf` or `sqrt` of each lane. A comparison of two numbers or a `bool` gives 0 or 1 in C, so a lane that is made from one, `c`, is `-(int32_t)c`, also for `filled`; a comparison of
  the local vectors gives 0 or -1 itself, for `double` as an `int64_t`, which is converted to `int32_t` before it is stored. On the lanes of masks, `~`, `&` and `|` are the operators of C on `int32_t`.
- `+`, `-` and unary `-` on integer lanes compute every lane as an unsigned number modulo 2^32 and, for every lane, whether its mathematical result fits, by the bits or with `__builtin_add_overflow` and `__builtin_sub_overflow`. The answers of all lanes are joined, and one test of them, after the last lane
  and before the result is stored or used, calls `chd_stop(R0101, ...)`. No C operator overflows a signed type here.
- `&`, `|`, `^` and `~` on integer lanes and the `wrapping_` functions compute in `uint32_t`. `>>` and `wrapping_shl` test the amount once as an unsigned 64-bit number (R0103, unless 30 leaves it out), before any lane is shifted; `>>` then is the C `>>` on the lane type, so it keeps the sign of an `i32`.
- `v[k]` is checked as 14.5 says for an array with as many elements, then `e[k]`, for a mask compared with 0.
- A load or a store evaluates its arguments into temporaries. Then it stops with R0201 if `i` is negative, `len < N`, or `i > len - N`, compared as
  unsigned 64-bit numbers after the sign check, as 14.5 does; so nothing overflows, and the address is made only after the check. Then it copies `N` times the size of `E` in bytes with one or more calls of
  `memcpy` between the elements from `i` on and the lanes.
- `any_of`, `all_of` and `count_of` read every lane. `zeroed()` sets all bytes to zero.
- Helpers of the C for this section are functions of the runtime (11.8), marked `static inline __attribute__((always_inline))`.

With the flags of 14.9, C does what 22.1 asks for these types too. The accepted and stopping examples of 28.1 to 28.5 apply to this translation.

**28.7** Help texts, beside 13.5. A row of this table goes before those of 13.5.

| Trigger | Code | Help |
| --- | --- | --- |
| An operator that 28.2 defines for a lanes type, or its `op=`, other than `>>`, has that type on one side and its lane type or a number literal on the other (`v * 2.0`, `x < v`, `v += 2.0`) | E4001 | Spread the number first: `let all: f32x8 = filled(x)`, with the type of the other operand. With float lanes, an integer literal needs a fraction there: `2.0` for `2`. |
| `*` or `*=` has an integer lanes type on one side (`v * w`, `v * 2`) | E4002, E4001 | Integer lanes have no `*` that is checked. Write `wrapping_mul(a, b)` if it may wrap, or multiply single numbers in a loop. Spread a single number first: `let b: i32x8 = filled(x)`, with the type of the lanes. |
| `/`, `/=`, `%` or `%=` has an integer lanes type on one side | E4002, E4001 | Integer lanes have no division. Divide single numbers in a loop. `v >> n` divides by 2 to the power `n`, but rounds down: -7 gives -4 for `n` = 1. |
| `<<` or `<<=` with an integer lanes type on the left | E4002 | Integer lanes have no `<<` that is checked. Write `wrapping_shl(v, n)` if bits may be lost, or shift single numbers in a loop. |
| `>>`, `>>=` or `wrapping_shl` with integer lanes on the left and an amount that has an integer lanes type | E4015 | One amount serves all lanes. Give a single `u32`. |
| `wrapping_neg` with integer lanes | E4001 | Declare `let zero: i32x8 = zeroed()`, with the type of the lanes, and write `wrapping_sub(zero, v)`. |
| `f32x8(...)`, `f32x4(...)` or the same with another lanes type | E3005 | Write `let v: f32x8 = filled(x)`, with the type that was written, or load the lanes with `load8(xs, i)`. |
| `boolx8(...)` or `boolx4(...)` | E3005 | Write `let m: boolx8 = filled(x)`, or compare lanes. |
| `filled` or `zeroed` beside lanes in a comparison | E4009 | A comparison does not give its operands a type. Bind the value first: `let limit: f32x8 = filled(x)`. |
| A mask as a condition or as the argument of `assert`, or as an operand of `and`, `or` or `not` | E4003, E4001, E4002 | A mask has a `bool` for each lane. Ask `any_of(m)` or `all_of(m)`; join masks with `&`, `\|` and `~`. |
| A target or `mut` argument whose chain contains the index of a lane (28.3) | E5008 | A lane is a value. Write the numbers into an array and load it, or choose lanes with `select`. |
