# 33. Bytes from values

**33.1** Types with bytes. A **byte type** is a value type (5.9) in which, at any depth, no handle type and no type parameter (24.2) stands: not as a field, a payload, an element or a type in `Option` and `Result`.
A generic struct or union is looked at with its type arguments in the place of its type parameters (24.2), so an argument of which it holds nothing does not count: with `struct Tag[T] {` and only the field `number: i64`, `Tag[Handle[Enemy]]` is a byte type.
Every value of a byte type has one row of **bytes**, the same on every machine:

| Type | Bytes |
| --- | --- |
| An integer type | Its 1, 2, 4 or 8 bytes in two's complement, the lowest one first |
| `f32`, `f64` | The 4 or 8 bytes of its IEEE 754 bits, the lowest one first. Every NaN is written as `00 00 c0 7f` or `00 00 00 00 00 00 f8 7f` |
| `bool` | One byte, 0 for `false` and 1 for `true` |
| A distinct type | Those of its base type |
| A struct, `Vec2`, `Vec3` and `Vec4` included | Those of its fields in the order of the declaration |
| `[N]T` | Those of its elements in order; none if `N` is 0 |
| `soa [N]T` | Those of a `[N]T` with the same elements: element by element, not column by column |
| A union, `Option[T]`, `Result[T, E]` | The number of its case (5.5) as a `u32`, then those of the payload of that case, if it has one |
| A lanes or a mask type (28.1) | Those of its lanes in order, each as one value of the lane type or as a `bool` |

There is nothing between them and nothing around them: no padding, no length, no name of the type. The number of bytes can depend on the value, since the cases of a union can differ. It is never more than the size of the type (5.5).
Two values of the same byte type have the same bytes only if they are the same value, where `-0.0` and `0.0` differ and every NaN counts as the same one.

Accepted as byte types: `i64`, `[3][2]f32`, `Option[Vec3]`, a union with a case that has no payload. Not byte types: `Handle[Enemy]`, `Option[Handle[Enemy]]`, `[0]Handle[Enemy]`, a struct with such a field, and `T` and `[4]T` in a function with the type parameter `T`.

**33.2** Writing. `append_bytes(mut l, v)`, with `l: mut List[u8]`, adds the bytes of `v` after the last element of `l`, in order.

- `v` is taken as an argument for a parameter with `ref` (6.20, 21.4) of its own type: a place is not copied, so it is never E6001, and any other expression is evaluated and kept until the call returns. It has no expected type, so `1` is an `i64` and has 8 bytes.
- If `l` is not a `List[u8]`, that is E4001 at it. If the type of `v` is no value type, that is E4001 at `v`, and nothing else is wrong with it then (no E6003 and no E6006). If it is a value type but no byte type, that is error **E4020**, at the name `append_bytes`.
- The place `l` is evaluated, then `v`. Last comes the check: if the list has less room than `v` has bytes, it stops with **R0504** (example in 33.3), at the name `append_bytes`, and the list is as it was, with none of the bytes. A value without bytes always fits.
- It has no result. It is a call statement, also after `defer`, and E4017 as a value (7.4).

Accepted, with `var out: List[u8] = alloc_list(mut a, 64)`: `append_bytes(mut out, 'x')` (1 byte), `append_bytes(mut out, u16(258))` (the bytes 2 and 1), `append_bytes(mut out, true)`, `append_bytes(mut out, table)` with `table: [4]i32` (16 bytes, without `copy`).
With `var o: Option[u8] = None`, `append_bytes(mut out, o)` writes 4 bytes, all 0; with `o = Some(7)` it writes 5: 1, 0, 0, 0 and 7.
Rejected: `append_bytes(out, 1)` (E4021), `append_bytes(mut out, None)` (E4009), `append_bytes(mut numbers, 1)` with `numbers: List[i32]` (E4001 at `numbers`), `append_bytes(mut out, "x")` and `append_bytes(mut out, xs)` with `xs: ref []u8` (E4001 at the second
argument), `append_bytes(mut out, h)` with `h: Handle[Enemy]` (E4020 at `append_bytes`), `append_bytes(mut out, out[0])` (E5009), `append_bytes(mut out, ps[0])` with `ps: soa [2]Dot` (E5012 at `ps`; a whole column array has bytes, and so has `ps[0].x`).

**33.3** Reading. `read_bytes(data, mut at)`, with `data: ref []u8` and `at: mut i64`, reads one value of a byte type `T` from the elements of `data` that begin at the index `at`. Its result is an `Option[T]`, which is the expected type:

- Without an expected type it is E4009, and with one that is no `Option` E4001, both at the name `read_bytes`. These are wrong shapes, and where 13.3 names the `alloc_` functions, it holds for `read_bytes` too: `let b: bool = read_bytes("ab", at)` has E4001 at `read_bytes` alone, and
  `let b = filled(read_bytes(data, mut at))` E4009 at `filled` alone. If `T` is no byte type, that is error **E4020**, at the name, also for the `Option` of a resource type.
- `data` is what 6.20 allows for `ref []u8`: an array or a list of `u8` too, for example. If `at` has another type than `i64`, that is E4001 at it.

`data` and the place `at` are evaluated in this order, and the value `p` of `at` is read last. The result is `Some(v)`, and `at` becomes `p` plus the number of bytes of `v`, if all of this holds:

1. `p` lies from 0 to `data.len`, both included;
2. the elements of `data` from the index `p` on begin with the bytes of a value `v` of the type `T`.

There is at most one such `v`, since no bytes of one value begin with those of another one of the same type. Otherwise the result is `None`, and `at` keeps the value `p`. So it is `None`

- for a negative `p` and one greater than `data.len`, also if `T` has no bytes;
- if `data` ends before the value does; for `p` = `data.len` that is so for every `T` that has bytes;
- for a `bool` that is neither 0 nor 1, the number of a case that the type does not have, and a NaN with other bytes than those of 33.1.

`read_bytes` never stops the program, whatever `data` and `at` hold. It reads no element before `p`, and none from `data.len` on. What comes after the value is not looked at, so a program that wants nothing to be left compares `at` with `data.len`.
Nothing tells which type or which version of a program the bytes are from: other bytes that happen to be those of a `T` are read as one.

Accepted, prints `12`, `250`, `12`, `none`, `12`, `none`, `-1` and `none`:

```text
struct Best {
    score: i64
    seconds: f32
}

fn show(data: ref []u8, at: mut i64) {
    let loaded: Option[Best] = read_bytes(data, mut at)
    match loaded {
        Some(best) {
            print(best.score)
        }
        None {
            print("none")
        }
    }
}

fn main() {
    arena a(16) {
        var data: List[u8] = alloc_list(mut a, 16)
        append_bytes(mut data, Best{score: 250, seconds: 1.5})
        print(data.len)
        var at: i64 = 0
        show(data, mut at)
        print(at)
        show(data, mut at)
        print(at)
        at = -1
        show(data, mut at)
        print(at)
        at = 9223372036854775807
        show(data, mut at)
    }
}
```

The bytes are 250 and seven 0 for `score`, then 0, 0, 192 and 63 for `seconds`. Stops with R0504 at the second `append_bytes`: the same with a second line `append_bytes(mut data, Best{score: 1, seconds: 1.5})` after the first one (4 places are left for 12 bytes).

With `let data: [6]u8 = [2, 1, 0, 0, 0, 1]` and `var at: i64 = 0` before each: `let b: Option[bool] = read_bytes(data, mut at)` is `None`, and `at` stays 0; `let n: Option[u16] = read_bytes(data, mut at)` is `Some(258)`, and `at` is 2; and with `at = 1`,
`let o: Option[Option[bool]] = read_bytes(data, mut at)` is `Some(Some(true))`, and `at` is 6. With `at = 6`, `let e: Option[[0]u8] = read_bytes(data, mut at)` is `Some([])`, and with `at = 7` it is `None`.
Rejected: `let b = read_bytes(data, mut at)` (E4009), `let b: bool = read_bytes(data, mut at)` (E4001 at `read_bytes`), `read_bytes(data, at)` (E4021) and `read_bytes("ab", mut at)` (E4001 at `"ab"`) after `let b: Option[bool] = `, `let h: Option[Handle[Enemy]] = read_bytes(data, mut at)` (E4020 at
`read_bytes`), `read_bytes(data, mut at)` as a statement (E4017), and `let b: Option[bool] = read_bytes(data, mut i)` in the body of `for i in 0..6 {` (E5003).

**33.4** Together. For every value `v` of a byte type `T`, what `append_bytes` writes for `v` is read back by `read_bytes` as a `T`, with every NaN as that of 33.1. This needs a type `Option[T]` within the limits of 5.6: a `[16777216]u8` can be written, but `Option[[16777216]u8]` is E4012, so it is read in parts. And whatever `read_bytes` reads as `Some(v)`, `append_bytes(mut l, v)` writes with exactly the bytes that were read.

Handles have no bytes, since what they hold means something in one run only (5.17): one from a file could name an element that it was never given for. A program that writes the elements of a pool writes its rows, and for a handle the number of a row.

**33.5** `append_bytes` and `read_bytes` take no memory for `@noalloc` (29.2). The list of `append_bytes` is a `mut` argument, so item 7 of 30.2 keeps the checks for it.

**33.6** Translation to C. Both evaluate their arguments in order: the list and `at` to pointers, `v` as an argument for a parameter with `ref`, so to a pointer to its place or to the temporary that holds a value that is in no place, and `data` to a slice, all as in 14.14. So no `T` that is in a place is copied to the stack.

- `append_bytes` finds the number of bytes first, compares it with `l->cap - l->len` (R0504), and only then writes. It takes numbers apart with shifts of unsigned types, or copies them with `memcpy`, and tests for a NaN before it writes the bits of a float.
- `read_bytes` first tests `p < 0 || p > len`, and before it reads `k` bytes whether `k` is at most the number that is left, so that nothing overflows. It builds the value in the temporary for its result, where a `bool` and a tag are written only after their bytes have been checked, so that no C object ever holds a value that its type does not have, and writes to `at`
  only for `Some`. The padding of the value has no meaning, as everywhere.
- The functions that the compiler makes for a type are **functions for bytes** (11.8). None calls itself, and each calls only functions of the runtime and, but for column arrays, those for the types of its own fields, payloads and elements (a function for a part, below, calls only the one for its own type, and an array of integers, below, needs none); it may instead do itself what one of these would do for a type of a **fixed form**, within the limit below. An element of a column array is not in memory as a whole (21.8), so no function makes a `T` there: the function for a `soa [N]T` calls those for the types of the fields of `T` itself, or a second function for its rows does, which it calls for each row. Each is marked `__attribute__((noinline))` in the C of `--emit-c` and in every compilation of 11.8, so that no frame holds those of others, with one exception: in the compilation with functions to inline (11.8, item 3), those for a type of a fixed form are marked `inline __attribute__((always_inline))`, but not the functions for a part, below. A type is at most 1,000 deep (5.6), and a `soa [N]T` and its `T` are two levels of it; before the last of them there can be a function for a part, below. So at most 1,002 of them run at a time.
- A type has a fixed form if it has no union, `Option`, `Result` or column array in it, a depth of at most 16 (5.6) and at most 16 parts. An integer, a float, a `bool` and an array of integers with at least one element are one part each, a lanes type and a mask type have one for each lane, a struct has those of its fields, and another array those of its element once for each element. A distinct type counts as its base type, also as the element of an array. So the number of its bytes is known, and so is where each part stands in them.
  The function for such a type, but not one for a part, calls no other function for bytes. The one that reads tests once whether all these bytes are left; what it gives is the same, since `at` keeps its value and nothing of the value is seen whenever the result is `None`. The bytes of an array of integers are copied as a whole or in a loop, and there is no C for a field or an element that has no bytes, so the C does not grow with the length of an array.
- The C for an element of an array without a fixed form, also of a column array, stands once, in a loop. Two arrays need no such C: one with no elements, and an array of integers or of such arrays, whose bytes may be copied as a whole. The parts of a function for any type without a fixed form, or of the second one for the rows of a column array, are those of the fields, payloads and elements with a fixed form that it reads or writes, each field and payload counted and an element once, and each part once although the function can both read and write it. If they are at most 128, it calls the functions of these types or does the same itself. If they are more, it does neither, but calls for each of these fields, payloads and elements a **function for a part**. This is a second function for a type of a fixed form, one for each such type in the whole program. It does the same with one value, for which it calls the first one, and it is marked `__attribute__((noinline))` in the C of `--emit-c` and in every compilation.
  The C of a Chidoli function counts too, that of each use of a generic function (24.9) for itself. It starts at zero and goes through the calls in the order in which they stand in the C, each as often as it stands there, so in both copies of a loop (21.9), and not again for another iteration or another way to it: a call of `append_bytes` or `read_bytes` for a type with a fixed form counts its parts, and calls the function of the type if the sum is then at most 128. Otherwise it calls the function for a part, and does not count.
  These are the **parts of a Chidoli function**, and 11.8 counts them with those of the functions to inline. So the marks of 11.8 bring at most 128 parts for reading and 128 for writing into one function for bytes, and at most 128 together into one Chidoli function, also from the functions that are inlined into it: the time of a C compiler can grow with the square of their number. What a C compiler inlines without a mark is its own choice and is not counted.
- A struct or a union without a fixed form can have more than 128 fields or cases, and the rows of a column array more than 128 fields, whether the type of a row has a fixed form or not. Then the C may have several functions for bytes in the place of the one for this type, or of the second one for the rows. Each does what the one would do for at most 128 fields or cases that follow one another; for a union, one more reads or writes the tag, and checks it. What would call the one function calls these instead: one after the other in the order of the fields, or for a union the one for the tag and then only the one that has the case, by name or through a constant table of them. When one finds that there is no value, no other is called. None of them calls another of them, so one of them runs at a time, and the 1,002 above stay true. Their parts are counted together, as those of the one function. Bytes, results and stops stay the same.

The examples of 33.2 and 33.3 apply to this translation.

**33.7** Help texts, beside 13.5:

| Trigger | Code | Help |
| --- | --- | --- |
| `append_bytes` or `read_bytes` with a type that has a handle in it | E4020 | A handle means something in this run only. Write the number of its row, and look the handle up again after reading. |
| `append_bytes` or `read_bytes` with a type that has a type parameter in it, and no handle | E4020 | Bytes need a type that is known. Write a function for each type. |
| A string, slice or list as the value of `append_bytes` | E4001 | Write its length first, then its elements in a loop. |
| `read_bytes` without an expected type | E4009 | Write the type: `let x: Option[T] = read_bytes(data, mut at)`. |
