# 34. Attempts

**34.1** The type `Stop`. `Stop` is a predeclared struct with the one field `code: i64`. It follows every rule for a struct with this field, as 22.2 says of the vectors: the size 8, the literal `Stop{code: 101}`, copies without `copy`, no `==` and no `print`. It is a byte type (33.1), but no C value (27.1), so an external function cannot take it and no name in C is promised.
Its `code` is the number in the code of a stop (11.2) without its zeros in front: 101 for R0101, 503 for R0503. A value that a program writes itself may hold any number.

Accepted: `let s = Stop{code: 7}`, `fn f(n: i64) -> Result[i64, Stop]`, `print(stop.code)`.
Rejected: `struct Stop {` and `let attempt = 1` (E3002), `print(stop)` (E4001), `stop.line` (E4005), `extern "log" fn log(stop: ref Stop)` (E4020 at `Stop`).

**34.2** The call. `attempt(mut a, f(...))` calls the function `f` and gives a `Result[T, Stop]`, where `T` is the result type of `f` in this call, with its type arguments in it. `a` is a `mut Arena`.

An attempt is an expression like the call of a function with a result. It is checked in this order:

1. As a statement and after `defer` it is E4017 at `attempt`, and nothing in it is checked (7.4).
2. With a number of arguments other than two it is E4007 at `attempt`. The arguments are then checked as 10.2 says for every built-in, and none of the errors of the next points is reported.
3. The first argument without `mut` is E4021, and one of another type E4001, as for `alloc_list`.
4. The second argument with a `mut` or `move` in front is E4021 at that word, and nothing else in it is checked.
5. It is a call `f(...)` or `m.f(...)`, without parentheses around it and with nothing after it. Anything else, such as a literal, a name, `f(1) + 1`, `f(1)?` or `(f(1))`, is error **E4036** at the first token of the argument, which is here the `(` if it begins with one, and nothing in it is checked, its names neither.
6. The name before the `(` is looked up as in every other call, with the same errors. If it is that of a built-in, of a type, as in the conversion `i64(1)`, of an external function or of anything else that is not a function declared with `fn` and that a call can name, the argument is E4036 too, at its first token, and nothing else in it is checked. 17.2 goes before this: a name with an error, or a doubtful one, has no E4036, and the arguments are checked in point 7 as for every unknown function.
7. The call is checked as every other one, with no expected type.
8. If `f` has no result, that is **E4017**, at the name of `f`. If its result type is a resource type, it is **E4020** there.

After an error of points 4 to 6 or 8, or if the type of the call of `f` is unknown, the type of the attempt is unknown (13.3). Otherwise it is checked for 5.6: a `Result[T, Stop]` that is too large or too deep is **E4012** at `attempt`, or, if a type parameter stands in it, at the origin in phase 7 (24.6).

All arguments, also those of `f`, belong to one statement (8.7). So `f` cannot get `a` or anything else that is passed as `mut` twice (E5009).

Accepted, prints `40`, `-110`, `101`, `90`, `504`, `90` and `2`:

```text
fn pay(total: mut i32, amounts: mut List[i32], amount: i32) -> Result[i32, i32] {
    append(mut amounts, amount)
    total += amount
    if total > 100 {
        return Err(total)
    }
    return Ok(total)
}

fn show(paid: Result[Result[i32, i32], Stop]) {
    match paid {
        Ok(done) {
            match done {
                Ok(total) {
                    print(total)
                }
                Err(total) {
                    print(-total)
                }
            }
        }
        Err(stop) {
            print(stop.code)
        }
    }
}

fn main() {
    arena storage(48) {
        var amounts: List[i32] = alloc_list(mut storage, 2)
        var total: i32 = 0
        show(attempt(mut storage, pay(mut total, mut amounts, 40)))
        show(attempt(mut storage, pay(mut total, mut amounts, 70)))
        show(attempt(mut storage, pay(mut total, mut amounts, 2147483647)))
        show(attempt(mut storage, pay(mut total, mut amounts, 50)))
        show(attempt(mut storage, pay(mut total, mut amounts, 1)))
        print(total)
        print(amounts.len)
    }
}
```

The second attempt is discarded because `pay` returns an `Err`, the third by a stop at `+=` and the fifth by one at `append`. These two write their lines to standard error (34.6). The program ends with exit code 0.
Rejected there, each after `let x = `: `attempt(mut storage, 1)`, `attempt(mut storage, missing)` and `attempt(mut storage, print(missing))` (E4036), `attempt(mut storage, missing(1))` (E3001), `attempt(mut storage, print(1), 0)` (E4007 at `attempt`, and E4017 at `print`), `attempt(mut storage, (pay(mut total, mut amounts, 1)))` (E4036 at `(`), `attempt(storage, pay(mut total, mut amounts, 1))` (E4021), `attempt(mut storage, show(Err(Stop{code: 1})))` (E4017 at `show`),
 `attempt(mut storage, pay(mut total, mut amounts, total))` (E5009 at the `mut` before `total`), and `attempt(mut storage, fill(mut storage))` with `fn fill(a: mut Arena) -> i64` (E5009 at the first `mut`).
Rejected as statements: `attempt(mut storage, missing(1))` and `defer attempt(mut storage, 1)` (E4017 at `attempt` alone).
Rejected (E4020 at `open_it`): `let x = attempt(mut storage, open_it(path))` with `fn open_it(path: ref str) -> Option[File]` of a `resource File`.
Rejected (E4012 at `attempt`): `let x = attempt(mut storage, large())` with `fn large() -> [16777216]u8`, since the `Result` takes 16,777,224 bytes.

**34.3** What happens before `f` runs, in this order. A stop in one of these steps is outside this attempt.

1. The place `a` is evaluated, then the arguments of `f`, from left to right, as in any call (6.17).
2. The **room** for a copy of what `f` gets as `mut` is computed, and with it the start, `used` of `a` rounded up to a multiple of 8, and the end, start + room. The numbers are exact, as in 10.5.
3. If the end is greater than the capacity of `a`, the program stops with **R0503**, at the name `attempt`.
4. `used` becomes the end, and the copy is made.

Then the attempt begins. Its first step is the check of the stack budget for the call of `f` (11.3), so an R0401 for `f` itself is inside. When the attempt ends, in whatever way, `used` of `a` becomes what it was before step 2.

The room is the sum of these parts for each argument that `f` takes as `mut`, each part rounded up to a multiple of 8:

| Type of the parameter | Parts |
| --- | --- |
| A value type | Its size |
| `[]E`, `soa []E` | The size of its elements: length × the size of `E`; for `soa []E` of the length `n` that of `soa [n]E` (21.2), without the limits of 5.6 as in 21.6, and 0 if `n` is 0 |
| `List[E]` | 24, and capacity × the size of `E` |
| `Pool[E]`, a pool struct | The size of one place of a `Saves` of this type (32.3) |
| `Map[K, V]` | The size of the map (5.11), 4 × the `b` of 25.4, capacity × the size of `K`, and capacity × the size of `V` |
| `Saves[U]` | 32, and the number of its places × the size of one place (32.3) |
| `Arena` | 8 |

So it does not depend on how full a list, a pool, a map or a `Saves` is. Whatever is passed to a slice parameter, such as a list, an array, a column or the rows of a pool, counts as the slice that `f` gets. If `f` takes nothing as `mut`, the room is 0, but the start is computed all the same, as in 10.5.

Accepted: the program of 34.2. The list takes the bytes 0 to 7. The room is 8 for `total`, and 24 + 8 for `amounts`, so the end is 48 for each attempt. Stops with R0503 at the first `attempt`: the same with `arena storage(47) {`.

**34.4** How an attempt ends.

- If a stop happens in `f` or in anything that it calls, for which no attempt inside is nearer, `f` ends at once. The attempt is **discarded**, and its result is `Err(Stop{code: c})` with the number `c` of the stop. No further code of `f` or of what it called runs, no `defer` either.
- If `f` returns `v`, the result is `Ok(v)`. If `T` is a `Result` and `v` is an `Err`, or if `T` is an `Option` and `v` is `None`, the attempt is discarded too. `T` is meant with its type arguments in it: a generic function whose result type is a type parameter counts by the type that it has in this use. A `union` of the program with a case `Err` or `None` never counts, and neither does
  an `Err` or a `None` deeper in `v`, as in `Ok(Err(1))` or `Some(None)`.
- Otherwise the attempt is **kept**: all that `f` changed stays.

A stop belongs to the innermost attempt that has begun and not ended. So an attempt in `f` that is discarded puts back only what was passed in it, and `f` goes on. If the outer attempt is discarded later, all that `f` got is put back, also what an inner attempt kept or put back.

Accepted, prints `502`, `2`, `101` and `0`:

```text
fn grow(n: mut i64, bytes: i64) -> i64 {
    n += 1
    arena work(bytes) {
        n += 1
    }
    return n
}

fn twice(a: mut Arena, n: mut i64, step: i64) -> i64 {
    match attempt(mut a, grow(mut n, 1073741824)) {
        Ok(now) {
            print(now)
        }
        Err(stop) {
            print(stop.code)
        }
    }
    match attempt(mut a, grow(mut n, 16)) {
        Ok(now) {
            print(now)
        }
        Err(stop) {
            print(stop.code)
        }
    }
    return n + step
}

fn main() {
    var n: i64 = 0
    arena outer(64) {
        arena inner(64) {
            match attempt(mut outer, twice(mut inner, mut n, 9223372036854775807)) {
                Ok(now) {
                    print(now)
                }
                Err(stop) {
                    print(stop.code)
                }
            }
        }
    }
    print(n)
}
```

The first `grow` stops at `arena`, since two arenas are open already (11.6), and `n` is 0 again. The second one is kept. The stop at `+` in `twice` then discards it with all the rest.

**34.5** What is put back when an attempt is discarded. Everything that `f` got as `mut` is as it was when the copy was made:

1. A value, the elements of a slice, the length and the elements of a list, the entries of a map and their order: exactly. A map also gives later calls the same results and the same order as if the attempt had not been.
2. A pool, and each pool of a pool struct, has the state (32.4) that it had, and its lowest generation is set as `restore` sets it (32.4). The other fields of a pool struct are exactly as before. So the first and third point of 32.4 hold for discarded attempts as for restores: a handle that `insert` gave in the attempt, and that `f` returned in an `Err`,
   finds nothing and is equal to no handle that a later `insert` gives, and a pool whose generations were used up in the attempt stops every later `insert` with R0506. No later step lowers a lowest generation, also not an outer attempt that is discarded.
3. Each place of a `Saves` is empty or has the state that it had.
4. `used` of an arena.

And of what the program does not pass:

5. Every arena that was opened in the attempt and is still open is closed, and no longer counts for 11.6.
6. The `used` of 11.3 is as it was before the call of `f`.

What was taken from an arena in a discarded attempt, and the copy of 34.3 at the end of every attempt, lives no longer than that attempt: later requests get its bytes. No view of it is left, since views cannot leave the function that took them (5.10). For everything else, what 10.5, 10.10 and 32.3 say of the life of memory from an arena holds as it is.

Nothing else is put back. What `print` wrote and what an external function did stay. The next pool id is not one that was given in the attempt (10.10), the next call of `clock_ns` takes the next value (10.4), and the next call that a record holds is the next line of it (18).

Accepted, prints `false`, `1` and `gone`:

```text
fn add(p: mut Pool[i64], n: i64) -> Result[i64, Handle[i64]] {
    let h = insert(mut p, n)
    return Err(h)
}

fn main() {
    arena storage(120) {
        var p: Pool[i64] = alloc_pool(mut storage, 2)
        match attempt(mut storage, add(mut p, 5)) {
            Ok(done) {
                match done {
                    Ok(n) {
                        print(n)
                    }
                    Err(old) {
                        let h = insert(mut p, 6)
                        print(h == old)
                        print(p.rows.len)
                        match get(p, old) {
                            Some(n) {
                                print(n)
                            }
                            None {
                                print("gone")
                            }
                        }
                    }
                }
            }
            Err(stop) {
                print(stop.code)
            }
        }
    }
}
```

`old` and `h` have the same slot, `old` with the generation 1 and `h` with 2. The pool takes 40 bytes, and the room is 40 + 24 + 16 = 80. With `arena storage(119) {` it stops with R0503 at `attempt`.

**34.6** What a discarded attempt writes, and what is not caught. A stop inside an attempt does what 11.1 says up to its line: everything written to standard output before it is flushed, and the line of 13.2 is written to standard error. Then the program goes on instead of ending. An attempt that is discarded because of an `Err` or a `None` writes no such line. What `print` wrote stays in every case (34.5).

These end the program as if no attempt were there: **R0601** and **R0602**, and the exits with the codes 103 (12.4) and 104 (11.7).

Accepted, prints `3` with `--record a.rec`, and again with `--replay a.rec`:

```text
extern "abs" fn absolute(x: i32) -> i32

fn size(n: i32) -> i32 {
    return absolute(n)
}

fn main() {
    arena room(0) {
        match attempt(mut room, size(-3)) {
            Ok(n) {
                print(n)
            }
            Err(stop) {
                print(stop.code)
            }
        }
    }
}
```

With this record, the program with `size(-4)` stops with R0601 at `absolute` in line 4, prints nothing and exits with code 101. With a further line `call abs -3 = 3` in the record, the program as it is prints `3` and stops with R0602 at `main`.

**34.7** Resources. A function **uses resources** if one of these holds:

- its result type or the type of a `mut` or `move` parameter is a resource type (26.1);
- a variable, a payload name or an expression in its body has a resource type, other than a parameter with `ref`, with or without parentheses around it;
- its body has a call of a function, also of an external one, that uses resources.

Every call that is written counts, as in 29.2, and for functions that call each other in a circle this is the smallest set for which it holds. An attempt whose `f` uses resources is error **E5019**, at the name of `f`; one with the E4020 of 34.2 has no E5019 beside it. It is an error of phase 6 (13.3), also in a generic function without uses.
So nothing in an attempt can hold a resource that its end would leave open. The function around the attempt may use resources.

Accepted, with `resource File` and `extern "file_size" fn file_size(file: ref File) -> i64`: `attempt(mut a, measure(file))` with

```text
fn measure(file: ref File) -> i64 {
    return file_size(file) + 1
}
```

Rejected (E5019 at `load`): `attempt(mut a, load(path))` with

```text
fn load(path: ref str) -> i64 {
    match open_file(path) {
        Some(file) {
            close_file(move file)
            return 1
        }
        None {
            return 0
        }
    }
}
```

**34.8** Memory. An attempt is a source of memory for `@noalloc` (29.2), at the name `attempt`, also if its room is 0. `f` may have the mark.

**34.9** Translation to C. `Stop` is a struct with one `int64_t`, in the C of every program that uses the type. A program that has no attempt has nothing else of this rule in its C.

- **The function for an attempt.** The attempts in one function, in each use of a generic function (24.9), that call the same `f`, in the same use, share one C function; no other attempt has it. It is marked `noinline` in every compilation of 11.8. It has up to four parameters: pointers to the arena, to the parameter struct of `f` that the function around it has built as 14.7 says (none if `f` has no parameters), and to the place for the `Result` in the frame of that function, and, if several attempts share it, a pointer to constants with the places of the attempt and of the call of `f`, for R0503 and R0401. It hands the same struct on to `f`. So no argument is copied again or passed in the C argument area, and the only thing in its own frame whose size depends on the program is one result of `f`.
  It makes the copy, keeps the place to come back to, does the check of R0401 and the call of 14.7, and puts back if needed. It comes back from a stop with
  `_setjmp` and `_longjmp`, which leave the signal mask alone. No variable of it that is set between the two is read after coming back, unless it is `volatile`. The variables of the function around it are reached through their addresses, so what they hold at the stop is defined in C.
- **The stop.** The runtime has one pointer to the innermost attempt, or none. After writing its line, `chd_stop` (14.8) goes to this attempt with `_longjmp` if there is one and the code is neither R0601 nor R0602, and calls `_Exit(101)` otherwise. The functions that stop keep `noreturn`, and get no attribute that lets the C compiler assume that they neither read nor write memory or that they do not come back elsewhere.
- **The copy.** Only what counts has to be copied: of a list the elements up to its length, of a pool the rows and the entries of all slots that were ever used, of a `Saves` which places are empty, and the state in each other one. An implementation may keep and put back in any other way that has the results of 34.3 to 34.5, the exact room and R0503 included.
- **The lowest generation.** It is kept out of what is put back, and the new one is found as in 32.7, in the state that ends.
- **The arenas and the stack budget.** The function for the attempt keeps `chd_open`, `chd_top` (14.13) and `chd_used` (14.7) before the call of `f`, and sets them back after a stop. That closes the arenas opened inside. It reads nothing of the frames that the stop left, whose objects no longer exist.
- **The frames.** Each attempt adds 512 to the cost of the function that it stands in (11.3). The reports of the function for the attempt belong to that function: in item 1 of 11.8 they are added to its own, once if several attempts share it. They are those with the name in C of the function for the attempt, and those with this name followed by a `.` and more. If item 3 has that function not optimized, the functions for its attempts are marked in the same way. A function that an attempt calls, and one that has an attempt in it, is none to inline.

The examples of 34.1 to 34.7 apply to this translation.

**34.10** Codes and help texts, beside 13.4 and 13.5. The anchors are in the rules, which go before 13.3. A row of the second table goes before those of 13.5.

| Code | Rule | Meaning |
| --- | --- | --- |
| E4036 | 34.2 | The second argument of `attempt` is not a call of a function of the program |
| E5019 | 34.7 | A function called by `attempt` uses resources |

| Trigger | Code | Help |
| --- | --- | --- |
| The first argument of `attempt` is a place of another type than `Arena` | E4001 | The first argument is the arena that keeps the copy: `attempt(mut mem, f(...))`. |
| The argument is a call in one or more pairs of parentheses, with nothing else in any of them | E4036 | Leave out the parentheses. |
| Any other argument with E4036 | E4036 | Write a function that does the whole phase, and call it: `attempt(mut a, step(mut world))`. |
| `f` has no result | E4017 | Give the function a result, such as the number of rows that it changed. |
| `f` uses resources | E5019 | A stop runs no `defer`, so a resource opened here would stay open. Open it outside and lend it with `ref`. If only the third point of 34.7 holds for `f`, one way follows by the names of the functions, as for E5018, with the module of a function in another module than the attempt; it ends with the first function for which one of the first two points holds. |
| `a` is also an argument of `f` | E5009 | The attempt keeps its copy in this arena. Use another arena for one of the two. |

**34.11** Coverage that the conformance tests need, in addition to 15.4 and 15.5:

- *Nested:* a stop in the inner and in the outer attempt, before, between and after the inner one; an inner attempt that is kept, or discarded by a stop, an `Err` or a `None`, inside an outer one that is kept or discarded in each of these ways; three levels; the R0503 of an inner attempt, caught by the outer one; attempts in a recursion and in a loop; a stop in an argument.
- *Handles:* those from before the attempt, those given in it and returned in an `Err`, and those given after it, for a slot that was free, used, freed in the attempt or never used, after one and after several discarded attempts, nested ones too, and together with `save` and `restore` inside, outside and across an attempt.
  The end of the generations as for saves.
- *Allocations that fail:* each stop that each allocation can have: R0501 and R0502 of `arena`, R0501 and R0503 of the `alloc_` functions, R0503 of `copy_string`, R0507 as 15.5 allows; the room of the attempt itself for every type of 34.3, exact and, where the end is above 0, one byte short, for empty and full lists, pools, maps and saves and for slices of the length 0; no room at all with a `used` that is and is not a multiple of 8, also where the rounding alone does not fit; the same arena used again after a kept and a discarded attempt; arenas left open at different depths, and the arena budget after them.
- *What is put back:* every type of 34.3 changed in every way that the language has, then compared as a whole, also by what later calls give; two arguments that are fields or columns of one variable; what is not put back (34.5).
- *Every stop code* of 11.2, caught where it can be, with its line on standard error, several in one run in their order; R0601 and R0602 not caught; R0401 of `f` itself and deep inside, and the same depth reached again after it; the results of 34.4 with type parameters, `Ok(Err(e))`, `Some(None)` and a `union` with a case `Err`.
- The same run once with the failing attempts and once without them, compared by a checksum.
