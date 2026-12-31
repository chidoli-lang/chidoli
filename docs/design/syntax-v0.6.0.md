# Syntax of v0.6.0: dropped values, errors without a value, one case of an `Option`

Three small additions, proposed here for confirmation. The maintainer decided that they come (#1306, #1307); their form is open until this page is merged.
Error codes and exact rules belong to the specification.

## What the programs showed

Found in the samples of the specification of v0.5.0 and in the parser of the [formatter written in Chidoli](https://github.com/chidoli-lang/selfhost) (1,452 lines). The names were counted with a script that looks for a `let` with a call whose name does not occur again in its block:

| Shape | Samples | Parser |
| --- | --- | --- |
| `let gone = remove(...)`: a name that nothing reads, for a call made for its effect | 21, in Appendices D, F, H, J and K | 42, 38 of them with a `?` |
| `return Ok(0)`: a value without a meaning | 1, in Appendix K | not counted |
| `None {}`: an empty arm | 6, in Appendices C, D, H and K | not counted; it used -1 for "no row" instead, which the compiler cannot check |

A reader has to look through the rest of the block to learn that `gone` is not used. A value that was forgotten looks the same as one that was dropped.
D33 kept both shapes in v0.1.0, when one sample had them; the decisions on the two issues change that part of it.

## The main forms in one program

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

It prints `gone` and `900`.

## `drop`: a call whose value is not needed

`drop f(x)` calls `f` and drops its value. It is a statement, and `drop` a new keyword.

- After `drop` stands a call that has a value and may be used as one, with a `?` or without: `drop insert(mut p, x)`, `drop next(mut tokens)?`. A call without a value needs no `drop`, so there it is an error, and so is anything that is no call.
- **A `Result` and a resource are never dropped**, nor an `Option` of one, at any depth of `Option`: an error stays visible, and a resource is closed as today. Below, these are the **kept types**. A struct, a union or an array with a `Result` in it is data and can be dropped.
- What counts is the type that is left to drop: after the `?`, and with the type arguments of each use of a generic function. So `drop f(x)?` drops the value of `Ok`, while the error leaves the function; and `drop attempt(mut a, load())?` is an error if `load` gives a `Result`, since that is what is left.
- A bare `f(x)` whose value is not used stays an error. Its help names `drop f(x)` beside `let`, or, for a `Result`, `?` and `match`.
- `let gone = f(x)` stays valid.
- `defer drop f(x)` is not there; no program needed it.

## `Result[E]`: nothing or an error

`Result[E]`, with one type in the brackets, is `Ok` without a value or `Err` with an `E`. For a function that can fail and has nothing to give.

- `Ok` without `(` is its value and its pattern, as `None` is for an `Option`: `return Ok`, `Ok {}`. `Ok(x)` stays the one of `Result[T, E]`. The expected type decides, and the wrong one of the two is an error.
- `check(x)?` is a statement for a `Result[E]`. It has no value, so it stands nowhere else. For a `Result[T, E]` the bare statement stays an error, whose help names `drop f(x)?`.
- `?` works between both types when `E` is the same: on a `Result[E]` in a function with `Result[T, E]`, and the other way round.
- As in every function with a result, control must not reach the end of the body: that would not mean success. The rules for it stay (7.8).
- Where the rules speak of a value type, `Result[E]` is one if `E` is. Its zero value is `Ok`.
- `attempt(mut a, f(x))` takes a function without a result too and gives `Result[Stop]`. Today that is an error, and its help proposes a result, such as the number of changed rows; a function that has none to give must invent one.

## `is`: one case of an `Option`

`if e is Some(x) {` runs the block if `e` is `Some`, with the payload in `x`. `if e is None {` runs it if `e` is `None`. `is` is a new keyword.

- The pattern is that of `match`: `x` is a new local that cannot be assigned, visible only in the block. `e` is evaluated once.
- **`e` is used as a value, as in `match`.** Where `match` needs `copy` today, `is` does: `if copy(value) is Some(items) {` for a large `value` behind `ref`. The payload is a copy: what happens to the place later does not change it, and it does not change the place. That goes through the place, or `set`.
- **Only for an `Option`.** A union may get a new case, and `match` then makes the compiler ask about it. Asking a `Result` only for `Ok` would drop its error.
- **It is the whole condition of an `if`**: not joined with `and`, `or` or `not`, not in `for`, not a value. Where `x` would be visible after `or` or `not` has no simple answer. A second condition is an `if` inside.
- **No `else` follows it.** With something to do in both cases, `match` is the form. So each has one use: one case, `is`; both cases, `match`. An `if … is` may itself come last after an `else`: `} else if e is Some(x) {`.
- **A resource moves as in `match`**: `if move file is Some(f) {` for a variable, `if open_file(path) is Some(f) {` for a call. The block then owns `f`, and every path has to move it on: to the function that closes it, also with `defer`, to another function, or out with `return`.
- **`e is None` is an error for an `Option` of a kept type**, whether `e` is a variable or a call: the resource or the error of the other case would be lost without a word. `match` shows both. In a generic function each use is judged.
- A `match` with an empty `None {}` stays valid. The samples of the specification use `is`.

## What changes for programs of today

`drop` and `is` can no longer be names. One pair of conformance programs has an external function called `drop`; no sample and no program of the benchmarks uses either. Every other program keeps its meaning: all the other forms are errors today.

## How it is tested

Conformance programs for each rule: the rejected ones with the compiler, the accepted ones with the compiler and the interpreter (D23). The random programs of the tests get the three forms. The samples of the specification that have the shapes above are rewritten with them, and must print what they print today. In C, `drop` gives the call alone and `is` the test of the tag that `match` has, so no change in speed is expected. The workloads of D19 are measured with their present targets.

## Alternatives not taken

| Form | Alternative | Why not |
| --- | --- | --- |
| `drop f(x)` | `let _ = f(x)` | No new keyword, so no program breaks. But it looks like a binding, `_` is no name today, and it invites `_` in patterns and parameters |
| `drop f(x)` | `f(x)` alone, as an exception for some functions | Decided against in #1306: it hides a stale handle |
| `Result[E]` | `Result[void, E]` | The value keeps its place in the brackets, but `void` would be a type that only stands there |
| `Result[E]` | `Option[E]`, with `None` for success | `?` would leave the function on success |
| `Ok` | `Ok()` | `None` has no brackets either |
| `e is Some(x)` | `if Some(x) = e {` | No new keyword, but it reads against the order of evaluation, and `=` would be a question |
| `e is Some(x)` | `if let x = e {` | Shortest, but it does not name the case, there is none for `None`, and `let` would have two meanings |
| `e is Some(x)` | A `match` on an `Option` may leave out one arm | No new form and no keyword, but a forgotten case looks the same as one left out on purpose, and it saves only one empty arm. `Some` could not be left out for a kept type |
| No `else` | `else` for the other case | Two forms for the same thing (D14); it can be added later without changing a program |

## Not in v0.6.0

- **`is` for unions and `Result`**, by the decision on #1307.
- **An arm for all other cases**, and `_` in a pattern.
- **Leaving early with the payload kept**, as in "if there is none, return; from here on it is there". `ok_or(...)?` does it where the function has a `Result`.
