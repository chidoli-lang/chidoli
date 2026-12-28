# Syntax of v0.3.0 (proposed)

v0.3.0 lets a program go on after a stop (D7): a phase that fails is discarded, as if it had never
run. This page proposes one addition, `attempt`. Nothing here is confirmed yet. Error codes and exact
sizes belong to the specification.

## What the trial showed

The game of v0.2.0 was used in two ways (D14).

**By hand, in the language as it is.** The update of the game has over 60 places that can stop: sums
that overflow, conversions, indices, full lists and pools. Each would need a test before it and a way
out, and one forgotten test ends the program. `Saves` can put the world back when a function gives an
`Err`, but nothing can after a stop, and it does not cover the list of commands.

**With the C of the game changed by hand**, so that a stop jumps back to the call of `game.update`.
At each frame the update was stopped at 200 checks chosen at random, put back each time, and then run
in full: 257,000 stops with six different codes.

- **After a stop the state is torn**: in 256,880 of them the world or the list had changed already.
- **Putting back what was passed as `mut` is enough.** World, list and runtime counters were the same
  bytes as before, and the game printed what the unchanged game prints. A second run with 25,700
  stops under the address and undefined behavior sanitizers found nothing.
- **It costs nothing elsewhere.** Twelve of the run-time workloads, built with a stop that can jump
  back, took 0.995 to 1.007 times as long as without (medians of 5 runs, a first look and not a
  measurement for D19).

The second point holds because of rules that exist already: there is no global mutable state, so **all
that a function can change in memory stands with `mut` in its call**, and no view leaves a function.

## The main form in one program

Three payments: one succeeds, one is refused after the account was changed, and one stops, since the
receiver's balance overflows. It prints `95`, `-405`, `101`, `95` and `1`: the last two are the payer's
balance and the length of `paid`, which only the first payment changed. (The C prototype gave these numbers.)

```text
struct Account {
    balance: i64
}

union Refused {
    NoAccount
    TooLittle(i64)
}

fn pay(accounts: mut Pool[Account], paid: mut List[i64], from: Handle[Account], to: Handle[Account], amount: i64) -> Result[i64, Refused] {
    append(mut paid, amount)
    var payer = ok_or(get(accounts, from), Refused.NoAccount)?
    payer.balance -= amount
    let before = set(mut accounts, from, payer)
    if payer.balance < 0 {
        return Err(Refused.TooLittle(payer.balance))
    }
    var receiver = ok_or(get(accounts, to), Refused.NoAccount)?
    receiver.balance += amount
    let old = set(mut accounts, to, receiver)
    return Ok(payer.balance)
}

fn show(result: Result[i64, Refused]) {
    match result {
        Ok(left) {
            print(left)
        }
        Err(why) {
            match why {
                Refused.NoAccount {
                    print("no account")
                }
                Refused.TooLittle(missing) {
                    print(missing)
                }
            }
        }
    }
}

fn main() {
    arena storage(4096) {
        var accounts: Pool[Account] = alloc_pool(mut storage, 8)
        var paid: List[i64] = alloc_list(mut storage, 100)
        let a = insert(mut accounts, Account{balance: 100})
        let b = insert(mut accounts, Account{balance: 9223372036854775800})
        let amounts = [5, 500, 50]
        for i in 0..amounts.len {
            match attempt(mut storage, pay(mut accounts, mut paid, a, b, amounts[i])) {
                Ok(result) {
                    show(result)
                }
                Err(stop) {
                    print(stop.code)
                }
            }
        }
        print(accounts.rows[0].balance)
        print(paid.len)
    }
}
```

## `attempt`

`attempt(mut a, f(...))` calls the function `f` of the program and gives a `Result[T, Stop]`, where `T`
is the result type of `f`. `Ok(v)` has what `f` returned. `Err(stop)` says that a stop happened in `f` or in
anything it called; `stop.code` is the number of the stop as an `i64`, 101 for R0101.

- **When it is discarded.** After a stop, and also when `f` returns an `Err`. Then everything passed as
  `mut` is as it was before the call. An `Ok` or any other result keeps the changes.
- **What is put back.** Values, slices, lists, maps, pools and structs of pools, saves, and how much of an arena is
  used: every kind that `mut` allows, except resources. The program names nothing twice, so nothing
  can be forgotten.
- **Handles** follow D35: a handle finds the element of its own `insert` or nothing. One
  made in a discarded phase and carried out of it by an `Err` finds nothing, and no later `insert` gives it again.
- **Where the copy is kept.** In the arena `a`, from the call until it ends; then the arena is as full
  as before. The room depends on capacities and types, not on contents. If it does not fit, `attempt` itself stops
  (R0503), before `f` runs. Because it takes from an arena, a function marked `@noalloc` cannot use it; `f` can be marked.
- **Arguments** are evaluated first, outside the attempt, so a wrong index in them stops as usual.
  `a` cannot also be passed to `f` (exclusivity).
- **Attempts can stand inside attempts.** A stop goes to the nearest one around it.
- **`f` must have a result**, so that there is one form. A phase with nothing to say returns, for example, how many rows it changed.

### What is not taken back

- **`print` and external functions.** What was printed stays printed, and what C did stays done. The
  numbers of pools and the values of `clock_ns` are used up. So a program computes in the phase and
  sends or writes after it has succeeded.
- **Resources.** A stop runs no `defer`, so a file opened inside would stay open. Therefore neither `f` nor
  anything it calls may take over or get a resource of its own, and `f` has no `mut` or `move` parameter
  of a resource type: compile errors. A resource from outside can be lent with `ref`.
- **What is no stop of the program**: memory that the system refuses (exit code 104), a crash in C, a
  loop without end, and a replay that differs from its record (R0601, R0602). They end the program.

### A stop is still a mistake to be seen

The line on standard error (13.2) is written also for a stop that is caught, so that nobody loses the
file and the line of a bug. The program itself gets the code only: with line numbers in values, a new layout
of the source would change what a program does.

### What it costs

One copy of what is passed as `mut`, at each call, and one more if it is discarded. Of a list, a map or a pool only the used part is
copied. A `memcpy` of the size of the game's world took 0.25 µs, and one of 100,000 elements of 32 bytes 53 µs
([v0.2.0](syntax-v0.2.0.md#what-it-costs)). `runtime.md` says that large arrays are not passed around by copy, and that stays the advice:
a phase over a large state takes it as `ref`, puts its changes into a list, and a second, small phase
applies them; or one attempt covers a whole batch. The meaning leaves room for an implementation that keeps only
what changes. A new workload measures all this, and D19 holds for the others.

## Allocation that can fail

D7 also asks for this. The proposal is that `attempt` covers it, with no second form. A phase that
loads data whose size comes from outside allocates in its own arena or in one that it is lent. If the
data does not fit, that is the stop 502 or 503, the phase is discarded, and the arena is as full as before.

What this does not give is a view that lives on where the allocation failed or not, such as "a list of 1,000, else
one of 100". That needs lists and slices inside `Option`, which 5.10 forbids: a large change to the
rules for views. No sample has needed it.

## Alternatives not taken

| Form | Alternative | Why not |
| --- | --- | --- |
| `attempt(mut a, f(...))` | A block, `attempt { ... } else { ... }` | What it changes would be spread over its lines, and jumps out of it need rules. A call shows it with `mut` |
| Everything is put back | The program calls `save` and `restore` | Lists, maps and plain values are left out, and a forgotten `restore` goes on with a torn state |
| Everything is put back | Only allow `ref`, and give the new state as the result | Pools and lists cannot be returned |
| The copy is made before | Each write is noted, to be undone | Every write in every function would cost more, or each function would be there twice |
| Room in a named arena | Room from the runtime | Memory that no line shows, and a limit nobody chose |
| `Err` discards too | Only a stop discards | A phase left half-way by `?` is torn in the same way |
| No resources inside | `defer` runs after a stop | It would run on a torn state, and could stop again |
| A result is required | `Option[Stop]` for a function without one | A `?` after it would leave the function on success |

## Not in v0.3.0

Going on after a stop inside a C library that calls Chidoli, which comes with calls from C and can use
`attempt`; time limits; undoing what C did.

## The sample

A small order book in place of the game, as the [roadmap](roadmap.md) plans after recovery: orders in a
pool, a map from their numbers to handles, and a list of trades. It reads a scripted row of messages, some
of them wrong: unknown orders, too large amounts, more orders than there is room. Each message is one attempt. At the
end the checksum of the book equals that of a run without the wrong messages.
