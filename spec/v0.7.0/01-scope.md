# 1. Scope

## 1.1 Included in v0.7.0

Everything v0.5.0 has: primitive types, functions, value structs, fixed-size
arrays, global immutable constants, `if`, `for`, `break`, `continue`,
`return`, assertions, bounds checks, initialization checks, checked integer
arithmetic, explicit `copy`, the argument modes `ref` and `mut`, arenas,
slices, lists, strings, tagged unions and `match`, `Option[T]` and
`Result[T, E]` with `?`, distinct types, `defer`, pools of elements reached
through generational handles, checked and saturating arithmetic functions, C functions that take and return numbers and
`bool`, the built-ins listed in section 10, several
errors in one report, the reuse of build results, a list of the checks that
remain, recording and replaying a run, the formatter (`chidoli fmt`),
checking without building (`chidoli check`), C output, arrays and slices of
structs that are stored as one column for each field (`soa [N]T`, `soa []T`),
the vector types `Vec2`, `Vec3` and `Vec4` with operators and swizzles, the
built-ins `dot`, `cross` and `sqrt`, a list of the layout of types
(`chidoli check --layout`), programs of several files, with imports and visibility, generic
functions, structs and unions, the map `Map[K, V]`, resource types, whose values
are ended exactly once, and the argument mode `move`, C functions that take
pointers, a list of their declarations in C (`chidoli check --c-header`), lanes of 4 or 8
`f32`, `f64`, `i32` or `u32` that are computed together, their masks, and
loads and stores between them and slices, one column of a column array as the
argument for a slice, the mark `@noalloc` for functions that take no memory,
checks that the compiler proves needless (30), byte literals, such as
`'#'` for the `u8` 35 (31), saves, which hold earlier states of pools and give them back (32),
bytes from values, for files and networks (33), attempts, which call a function, put back what it changed if it fails, and go on, also after a stop (34),
and calls from C, with which a C program calls functions of Chidoli, goes on after a stop in one, and keeps pools from one call to the next (35).

New in v0.6.0 (37): `drop f(x)`, which calls a function and drops its value; `Result[E]`, a `Result` without a value on success, also for an attempt of a function
without a result; and `if e is Some(x)`, which asks for one case of an `Option`. The words `drop` and `is` are keywords (2.4).

New in v0.6.1 (38): lists and slices as fields of a struct.

New in v0.7.0 (39): `parallel`, which calls a function once for each part of a range, on several threads, with the same results as one after the other.

## 1.2 Not included

The following do not exist in v0.7.0. Using a word reserved for them is error
**E1004** (examples in 2.5); other uses fail as ordinary syntax, name or type
errors.

| Feature | Comes in |
| --- | --- |
| Types for the index of one array, with a range that is checked once | reconsidered when a sample passes indices of fixed-size arrays between functions |
| A second pool as a copy of a first one, saving a struct without a pool, saving maps with a pool, borrowing one element of a pool for a block, growing a pool, skipping the checks of handles within a phase | not scheduled |
| An allocation that fails without a stop | reconsidered when a sample needs it |
| An attempt around a block of statements, an attempt that holds or gets a resource other than by `ref`, the place of a stop as a value | not scheduled |
| Bytes of handles, lists, maps and pools, bytes that say which type and version they are from | not scheduled |
| Pools and lists stored by column, a column in a variable, passing a whole element of such an array as `ref` or `mut` | not scheduled |
| Matrices, quaternions, vectors of other types than `f32`, sine and cosine | not scheduled |
| An alignment that the program chooses | reconsidered when a C library needs one or a measurement shows a gain |
| Lanes of `i64` and of integers with 8 or 16 bits, conversions between lanes, `*`, `/`, `%` and `<<` that are checked on lanes, loads with a mask, swapping lanes | reconsidered when a sample needs them |
| Modules in other directories, packages, the import of single names, a second name for a module | not scheduled |
| Constraints on type parameters | reconsidered when a sample needs them |
| Values as type parameters, type arguments at a call | not scheduled |
| Resources in structs, unions, arrays, slices, lists, pools and maps | not scheduled |
| Several calls from C at once; resources in functions that C calls, and lists, maps and unions as their parameters and results; the text of a stop for C; shared libraries | not scheduled |
| Structs by value, unions, callbacks and pointers inside structs in C functions | not scheduled |
| An arm of `match` for all other cases, conditions in arms, patterns inside patterns | not scheduled |
| `is` for a `Result` or a union, an `else` after it, `is` with a second condition; `drop` after `defer` | not scheduled |
| Parts of a slice (`a[1..3]`), removing one element of a list | not scheduled |
| Returning a slice, list, map, saves, string, pool or managed struct (38.1) from a function (but see 35.3); slices by column, maps, saves, strings and managed structs in struct fields; any of these, slices, lists and pools as elements of arrays, slices, lists, maps and pools (5.10) | not scheduled |
| In a `parallel` statement: different calls at the same time, arenas, attempts and output in a part, a piece of a whole `soa` slice; threads in a library | not scheduled |
| Results that depend on which thread is first; locks, channels, and memory that several threads change | not scheduled |
| Comparing or joining strings, a type for characters | not scheduled |
| Function values and function pointer types | not scheduled |
| Equality on structs, arrays and unions, multiple return values | not scheduled |
| Global mutable variables, method syntax, closures, macros | never |

## 1.3 Platforms

v0.7.0 supports Linux and macOS on x86-64 and AArch64, built with Clang or
GCC. On all four, bytes have 8 bits, `float` and `double` are IEEE 754
binary32 and binary64, and the type layout of section 5.5 holds. Other
platforms are out of scope.

## 1.4 Syntax of later versions

The direction of the syntax of later features is fixed in
[`docs/design/syntax.md`](../../docs/design/syntax.md). None of it is part of
v0.7.0, and a v0.7.0 implementation must not accept any of it.
