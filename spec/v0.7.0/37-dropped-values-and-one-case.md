# 37. Dropped values, results without a value, one case of an `Option`

`drop` and `is` are keywords (2.4). This section goes before 3, 5.14, 7.4, 7.11, 11.3, 13.3, 26.3 and 34.2 where they differ.

**37.1** Kept types. A **kept type** is a type whose value must not disappear unseen:

- a `Result`, with one type in the brackets or two;
- a resource (26.1);
- an `Option` of a kept type.

No other type is one. A struct, a union or an array that holds a `Result` is data. A value of a kept type that is dropped (37.2), or whose loss `is None` would hide (37.5), is error **E4039**.

In a generic function the type can be a type parameter, or an `Option` of one at any depth of `Option`. Then nothing is reported in the function itself. Each use of it (24.6) is judged with its type arguments put in, in phase 7, and E4039 is at the origin of the use. Of several errors at one origin, E4039 comes after E4012 and before E4019. Every other type is judged where it stands.

Kept: `Result[i64]`, `Option[Result[i64, bool]]`, `Option[File]` of a `resource File`. Not kept: `[2]Result[i64]`, `Option[i64]`, `Handle[Enemy]`. Programs for E4039 are in 37.2 and 37.5.

**37.2** `drop f(x)` calls `f` and drops its value. It is a statement:

```ebnf
drop_stmt = "drop" call [ "?" ] ;
```

What follows `drop` is read as an expression, the longest that the grammar allows. If it is no `call`, with or without a `?` directly after it, that is error **E2011**, at its first token. This is a syntax error, about the whole expression, as E5008 in 3.14 is: where there is no expression or a syntax error in it, only that error is reported. What stands after the expression changes nothing: `drop h is None` and `drop h? x` are E2011 at the `h`. A `(` after anything but a name calls nothing (3.2), so the expression ends before it: `drop a[0](1)` and `drop (f)(1)` are E2011 at their first token after `drop`, and `drop f()(1)` is E2001 at the second `(`, since `f()` is a call. After `move` (26.2) and `mut` (3.14) the expression ends in the same way: `f(mut (a)[0](1))` is E5008 at the `(` after `mut`, and `f(mut a[0](1))` is E2001 at the last `(`, since `a[0]` is allowed there.

- The call, with its `?` if it has one, is checked and evaluated as the initializer of a `let` without a type is, in one statement (8.7). So a call that needs an expected type is E4009, and one without a value is E4017 at its name.
- What is dropped is the value that is left, after the `?`. If its type is a kept type, that is E4039, at the name of the call. If its type is unknown (13.3), there is no error.
- For the frame cost (11.3), the statement counts as this initializer does: `f(x)`, and `f(x)?` with the type of the value that is left. It declares no variable, and `drop` adds nothing.
- `defer drop f(x)` does not match the grammar: E2001 at the `drop`. `drop` is a statement-start token (3.4).

Accepted, with `p: Pool[Enemy]` a `var`, `h: Handle[Enemy]` and `fn next(at: mut i64) -> Result[i64, bool]`: `drop remove(mut p, h)`, and `drop next(mut at)?` in a function with the result `Result[i64, bool]`.
Rejected: `drop h`, `drop (remove(mut p, h))` and `drop next(mut at)? + 1` (E2011 at the first token after `drop`), `drop remove(mut p, h) is None` (E2012 at `is`, 37.5), `drop print(1)` (E4017 at `print`), `drop next(mut at)` (E4039 at `next`), `drop zeroed()` (E4009),
`drop open_file(path)` with the declarations of 26.5 (E4039 at `open_file`), `let n = drop next(mut at)` (E2001 at `drop`).
Rejected, with `fn keep[T](v: T) -> T` and `fn waste[T](v: ref T)` whose body is `drop keep(copy(v))`: `waste(r)` with `r: Result[i64]` (E4039 at `waste`, in phase 7). Accepted: `waste(n)` with `n: i64`.

**37.3** `Result[E]`. A `Result[E]`, with one type in the brackets, is `Ok` without a value, or an error of the type `E`. It is another type than each `Result[T, E]`.

- Its layout is that of a union with the cases `Ok` and `Err(E)`, in this order (5.5). What this document says of `Result[T, E]` as a type holds for it with `E` alone: where it may stand and what may stand in it (5.10), its kind (5.9), copies (5.7), limits (5.6), bytes (33.1), what C may take (27.1) and the types in C (14.3). `E` is always a value type, so `Result[File]` is E4020 at `File`.
- Its zero value is `Ok`.
- `Err(x)` with an expected `Result[E]` is one, and `x` expects `E`. For `ok_or`, a `Result[E]` is an expected type of another kind (E4001).
- **`Ok` without parentheses** is its other value. It is an expression, not a place and not a call, and is allowed in a constant expression. For what it needs of its expected type it is as `Ok(x)`: E4009 without one, E4001 with one of another kind, both at the `Ok`, and in 24.4 it is not open.
- With an expected `Result[T, E]`, `Ok` is error **E4007**. So is `Ok(x)` with an expected `Result[E]`, and there the `x` has an unknown expected type (13.3). `Ok()` and `Ok` with two or more arguments are E4007 whatever is expected. All of these are at the `Ok`, and wrong shapes.
- `move Ok` is E5008 at the `Ok`, as `move None` is (26.2).
- In a `match` (7.10), its cases are `Ok` without a payload and `Err` with one.

A function with the result `Result[E]` is one with a result type (7.8, 8.5): a bare `return` is E4016, and a body whose end can be reached is E5005.

Accepted, with `fn check(n: i64) -> Result[bool]`: `return Ok` and `return Err(true)` in it, `let r: Result[bool] = Ok`, also at top level, `match check(1) {` with the arms `Ok {` and `Err(e) {`.
Rejected: `let r = Ok` (E4009), `let r: i64 = Ok` (E4001), `let r: Result[bool] = Ok(1)`, `let r: Result[i64, bool] = Ok` and an arm `Ok(n) {` for `check(1)` (E4007 at `Ok`), `Result[]` (E2001 at `]`), `Ok` alone as a statement (E2008).

**37.4** `?` and results. For `e?`, 7.11 holds with these changes:

- `e` may be a `Result[E]` too. If it is `Err(x)`, the function returns `Err(x)`. If it is `Ok`, the function goes on, and `e?` has no value.
- For an `e` that is a `Result[T, E]` or a `Result[E]`, the function must have the result `Result[U, E]`, with any `U`, or `Result[E]`, with the same `E`. Otherwise it is E4028, as before.
- `f(x)?`, a call with a `?` directly after it, is a statement if its `?` leaves no value. If it leaves one, that is **E4017**, at the name of the call. Unlike in 7.4, all of the statement is checked as always, and after an error that makes the type of `f(x)?` unknown there is no E4017. Anything else before the `?`, as in `r?` or `(f(x))?`, is E2008 as a statement.
- A `?` that leaves no value stands nowhere else. As a value, and after `drop`, it is **E4017**, at the `?`, and its type is unknown. It is not reported beside E4028, E5010 or E7002 at the same `?`. In the frame cost (11.3) it adds 0; the `e` before it counts as always.

Accepted, prints `1`, `true` and `7`:

```text
fn check(n: i64) -> Result[bool] {
    if n < 0 {
        return Err(true)
    }
    return Ok
}

fn half(n: i64) -> Result[i64, bool] {
    check(n)?
    return Ok(n / 2)
}

fn halves(n: i64) -> Result[bool] {
    drop half(n)?
    print(n / 2)
    return Ok
}

fn show(r: Result[bool]) {
    match r {
        Ok {}
        Err(e) {
            print(e)
        }
    }
}

fn main() {
    show(halves(3))
    show(halves(-3))
    print(7)
}
```

Rejected there: `half(n)?` as a statement in `halves` (E4017 at `half`), `let x = check(n)?` and `drop check(n)?` in `half` (E4017 at the `?`), `check(1)?` in `main` (E4028), `check(1)` as a statement (E4017 at `check`), and `check(n)?` in a function with the result `Result[i64]` (E4028).

**37.5** `is` asks for one case of an `Option`. It is a form of `if`:

```ebnf
if_stmt = "if" expr block [ "else" ( if_stmt | block ) ]
        | "if" [ "move" ] bor_expr "is" pattern block ;
```

`if e is Some(x) {` runs its block if `e` is `Some`, with the payload in `x`. `if e is None {` runs its block if `e` is `None`. In the other case the program goes on after the block. `e` is evaluated once.

The shape:

- Where E2001 would be reported at a token `is`, it is error **E2012** instead, at the same token. So `is` stands only between the operand and the pattern of an `if`. Since the operand is a `bor_expr` (3), an `and`, `or`, `not` or comparison before the `is` stands in parentheses or is E2012 at the `is`. An `and` or `or` directly after the pattern is E2012 too, at that token.
- An `else` on the same line as the `}` of this block, directly after it, is E2012, at the `else`. An `else` on a later line is E2003, as always (3.3). The statement itself may stand after an `else`: `} else if e is Some(x) {`.
- After `move`, 26.2 holds as after `match`: what follows is a variable. It reads the longest expression, and what stands after it changes nothing, so `if move a and b is None {` and `if move a + b {` are E5008 at the `a`. An `if move a {` without an `is` is E2001 at the `{`.

The check:

- `e` has no expected type and is used as a value, as after `match` (7.10, 9.3): a place of an explicit-copy type needs `copy` (E6001), and one of a resource type `move` (E6004).
- If the type of `e` is no `Option`, that is error **E4040**, at the first token of `e`; after a `move`, at the variable. Then, and if the type is unknown, the pattern is not checked and the type of the payload name is unknown.
- The pattern is `Some(x)` or `None`. Any other name of a case is **E4024**, and a payload name that is missing or too much is **E4007**, both as in 7.10. A pattern with a pair, such as `m.Case(x)`, is treated as 23.4 says.
- With `None`, if the type of `e` is a kept type, that is E4039, at the `None`: the block would run without a word about the value in the other case.

The block counts as an arm of a `match` for the payload name: for its scope (4.3), for what may be done with it (8.3) and, if it is an owner, for its state (26.5). The payload is a copy, or, for a resource, the resource itself: nothing that the block does to the place in `e` changes `x`.

For 8, 26.5 and 26.6, the statement is an `if` without `else` whose condition is `e`. So `e` alone is one statement for 8.7.

Accepted, prints `gone` and `900`:

```text
struct Enemy {
    health: i64
}

fn check(enemy: Enemy) -> Result[i64] {
    if enemy.health > 100 {
        return Err(enemy.health)
    }
    return Ok
}

fn enter(enemies: mut Pool[Enemy], enemy: Enemy) -> Result[i64] {
    check(enemy)?
    drop insert(mut enemies, enemy)
    return Ok
}

fn hit(enemies: mut Pool[Enemy], h: Handle[Enemy]) {
    if get(enemies, h) is Some(enemy) {
        if enemy.health <= 1 {
            drop remove(mut enemies, h)
        } else {
            drop set(mut enemies, h, Enemy{health: enemy.health - 1})
        }
    }
}

fn main() {
    arena world(4096) {
        var enemies: Pool[Enemy] = alloc_pool(mut world, 4)
        match enter(mut enemies, Enemy{health: 2}) {
            Ok {}
            Err(health) {
                print(health)
            }
        }
        let h = handle_at(enemies, 0)
        hit(mut enemies, h)
        hit(mut enemies, h)
        if get(enemies, h) is None {
            print("gone")
        }
        match enter(mut enemies, Enemy{health: 900}) {
            Ok {}
            Err(health) {
                print(health)
            }
        }
    }
}
```

Accepted, with the declarations of 26.5:

```text
fn touch(path: ref str) {
    if open_file(path) is Some(file) {
        close_file(move file)
    }
}
```

Rejected, with `o: Option[i64]`, `ok: bool` and `r: Result[i64]`:

- `let gone = o is None`, `for o is Some(n) {`, `if ok and o is None {`, `if not o is None {` (E2012 at `is`), `if o is Some(n) and n > 0 {` (E2012 at the `and` after the pattern), `if o is None {} else {}` (E2012 at `else`);
- `if ok is None {`, `if r is Ok {` and `if (ok and ok) is None {` (E4040 at `ok`, `r` and `ok`);
- `if o is Ok {` (E4024 at `Ok`), `if o is Some {` (E4007 at `Some`), `if o is None(n) {` (E4007 at `None`), and `n = 1` in the block of `if o is Some(n) {` (E5003);
- `if open_file(path) is None {`, and `if q is None {` with `q: Option[Result[i64]]` (E4039 at `None`);
- with `let found = open_file(path)`: `if found is Some(file) {` (E6004 at `found`); and `if move found is Some(file) {}` (E5014 at the `}`).

**37.6** Attempts. In `attempt(mut a, f(...))`, `f` may be a function without a result, and the attempt then is a `Result[Stop]`. Point 8 of 34.2 has no E4017 for it. If the call of `f` itself has an error, such as a wrong number of arguments, the type of the attempt is unknown. If `f` ends without a stop, the result is `Ok` and the attempt is kept (34.4); after a stop it is discarded, with the `Err` of 34.4. All else in 34 holds as it is.

The result of an attempt is always a `Result`, so an attempt as a statement stays E4017, and one after `drop` and without a `?` is E4039, both at `attempt`. With a `?`, 37.2 and 37.4 hold as for every call: `attempt(...)?` is a statement if `f` has no result, and `drop attempt(...)?` drops the result of `f` if its type is not kept.

Accepted, prints `3`, `101` and `3`:

```text
fn add(total: mut i64, amount: i64) {
    total += amount
}

fn try_add(a: mut Arena, total: mut i64, amount: i64) -> Result[i64, Stop] {
    attempt(mut a, add(mut total, amount))?
    return Ok(total)
}

fn show(r: Result[i64, Stop]) {
    match r {
        Ok(total) {
            print(total)
        }
        Err(stop) {
            print(stop.code)
        }
    }
}

fn main() {
    arena room(8) {
        var total: i64 = 1
        show(try_add(mut room, mut total, 2))
        show(try_add(mut room, mut total, 9223372036854775807))
        print(total)
    }
}
```

Accepted there, in `try_add`, with `fn number() -> i64`: `drop attempt(mut a, number())?`.
Rejected there: `drop attempt(mut room, add(mut total, 1))` in `main` (E4039 at `attempt`); in `try_add`, `drop attempt(mut a, add(mut total, 1))?` (E4017 at the `?`) and, with the `check` of 37.4, `drop attempt(mut a, check(total))?` (E4039 at `attempt`, since a `Result[bool]` is left).

**37.7** Translation to C. `drop f(x)` is the call in a statement of its own, whose value is not used. In `drop f(x)?`, the `?` comes first, as in 14.5: an error leaves the function, and only then is the value that is left not used. `if e is …` evaluates `e` into a temporary and compares its `tag` in a C `if`; with `Some`, the C block first copies the member of the case into a `const` local, as an arm of 14.5 does. `Ok` without a value sets the `tag` alone. For `e?` of a `Result[E]`, the member of `Err` is read as always; after `Ok` there is no member, and nothing is read.

**37.8** Codes and help texts, beside 13.4 and 13.5. In 13.3, E2011 and E2012 belong to phase 3, E4039 and E4040 to phase 5, but for the E4039 of 37.1 in phase 7. The anchors are in the rules, which go before 13.3; for a pair they are those of 23.12. A row of the second table goes before those of 13.5, 26.8 and 34.10. In the rows for a call as a statement, a type parameter of the called function in its declared result type counts as one that 37.1 leaves to each use, since the arguments are not checked (7.4).

| Code | Rule | Meaning |
| --- | --- | --- |
| E2011 | 37.2 | `drop` before something that is no call |
| E2012 | 37.5 | `is` that is not the whole condition of an `if`, or an `else` after it |
| E4039 | 37.1 | A `Result` or a resource would be lost unseen |
| E4040 | 37.5 | `is` on a value that is no `Option` |

| Trigger | Code | Help |
| --- | --- | --- |
| A call as a statement, with a declared result type `Result[E]` | E4017 | It can fail. Write `f(x)?` to pass the error on, or `match f(x) {`. |
| The same with `Result[T, E]` and a `T` that is no kept type and none that 37.1 leaves to each use | E4017 | It can fail. Write `drop f(x)?` to pass the error on and drop the value, or `match f(x) {`. |
| The same with any other `Result`, or with an `Option` of a kept type, or `attempt` or `ok_or` | E4017 | Write `match f(x) {`, so that nothing is lost. |
| The same with a resource alone | E4017 | Give it a name with `let`, and end it. |
| The same with a type that 37.1 leaves to each use | E4017 | Give it a name with `let`. If no `Result` is lost by it, `drop f(x)` drops it. |
| A call after `defer` whose value is not used | E4017 | Write a function without a result that makes the call, and put `defer` before a call of that one. |
| A built-in that needs an expected type (E4009 without one), as a statement | E4017 | Give the value a name and a type: `let x: T = zeroed()`. |
| Any other call as a statement whose value is not used | E4017 | Write `drop f(x)` if the value is not needed, or give it a name with `let`. |
| `f(x)?` as a statement that leaves a value of a type that 37.1 leaves to each use (this row before the next one) | E4017 | Give the value a name with `let`. If no `Result` is lost by it, `drop f(x)?` drops it. |
| `f(x)?` as a statement that leaves a value of a type that is not kept | E4017 | Write `drop f(x)?` if the value is not needed, or give it a name with `let`. |
| `f(x)?` as a statement that leaves a value of a kept type | E4017 | Give the value a name with `let`. Then look at it with `match`, or, for a resource, end it. |
| `drop` before a call without a value, or before a `?` that leaves none | E4017 | There is nothing to drop. Leave out `drop`. |
| Any other `?` that leaves no value, used as a value, directly after a call | E4017 | On success there is no value here. Write `f(x)?` as a statement of its own. |
| The same after anything else, as in `let x = r?` | E4017 | On success there is no value here. Write `match`, with an arm for each case. |
| `drop` after `defer` | E2001 | Write a function without a result that makes the call, and put `defer` before a call of that one. |
| E2011 | E2011 | `drop` stands before one call, as in `drop f(x)` or `drop f(x)?`. |
| `else` after the block of an `is` | E2012 | Write `match`, with one arm for each case. |
| `is` in the condition of a `for` (this row before the next one) | E2012 | Write `for {` with a `match` in it, and `break` in one arm. |
| `is` with `and`, `or` or `not` in the same condition | E2012 | `e is Some(x)` is a whole condition. Write a second `if` around it or inside. |
| Any other E2012 | E2012 | `is` stands only in an `if`: `if e is Some(x) {`. |
| E4039 after `drop`, for a `Result[E]` and no `?` | E4039 | An error would be lost. If the function can pass it on (37.4), write `f(x)?` without `drop`. Otherwise write `match`. |
| E4039 after `drop`, for a resource alone, also where a `?` leaves it | E4039 | Give it a name with `let`, and end it. |
| E4039 after `drop`, for a `Result[T, E]` whose `T` is no kept type and none that 37.1 leaves to each use | E4039 | An error would be lost. If the function can pass it on (37.4), write `?` after the call. Otherwise write `match`. |
| Any other E4039 after `drop`, also where a `?` leaves a kept type | E4039 | It would be lost. Write `match`, and end the resource or look at the result. |
| E4039 at a `None` | E4039 | In the other case the value would be lost. Write `match`, with an arm for each case. |
| E4039 at an origin | E4039 | With these type arguments, a `Result` is lost: in the function that is named, with its module if that is another one than that of the origin, and in the line that is named. It is the first such place in the order of the program (23.3). |
| `is` on a `Result` or a union | E4040 | Write `match`, with an arm for each case. |
| Any other E4040 | E4040 | Only an `Option` can be asked with `is`. |
| `Ok` where a `Result[T, E]` is expected, or without a name in a pattern for one | E4007 | This `Result` has a value on success. Write `Ok(x)`. |
| `Ok(...)` where a `Result[E]` is expected, or in a pattern for one | E4007 | This `Result` has no value on success. Write `Ok`. |

**37.9** Coverage that the conformance tests need, in addition to 15.4 and 15.5:

- *Drop:* every built-in and every kind of function with a value, each once with a `?` too, which for most built-ins is an error; an effect of the call that is seen afterwards; a stop in the call; each kept type and, beside it, the nearest type that is not kept; each `Result` and each `Option` of one through a type parameter, at an origin with one and with several uses, and next to an E4012 and an E4019 at the same origin; a resource type as such an argument (E4020).
- *Results without a value:* `Ok` and `Err` in every position of a value type; `zeroed()`; the layout, the bytes and `copy`, with an `E` of each alignment; `?` for each pair of the two forms of the function and of `e`, with the same and with another `E`; each wrong form of `Ok` with each kind of expected type; both forms in patterns.
- *One case:* `Some` and `None`, each with an operand that is a variable, a call, an element and a `copy`, evaluated once; the place changed in the block; a statement after an `else`; the ways out of the block, with and without `defer`; a payload that is a resource, on every path of 26.5; definite initialization after the block; every other place for `is`; a line break before and after it.
- *Attempts* of a function without a result that ends, stops and has nothing passed as `mut`, inside others too.
- *Frame costs* at the limit: a `drop` with a `?` and without, a `?` that leaves no value, an `is` with a payload.
- *Modules:* each form with a function of another module, and a pair in the pattern of an `is`.
