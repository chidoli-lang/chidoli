# Syntax of v0.3.0

v0.3.0 lets a program go on after a stop (D7): a phase that fails is discarded, as if it had never
run. This page brings one addition, `attempt`, as confirmed in
[#1112](https://github.com/tkakkie/chidoli/pull/1112). Error codes and exact sizes belong to the specification.

## What the trial showed

Recovery is planned since D7, so it does not rest on counting repeated code (D14). The game of v0.2.0
was used in two ways, to see what is needed.

**By hand, in the language as it is.** The C of the game's update has 60 checks that can stop: 36 for sums,
conversions, indices, full lists and pools, each of which would need a test before it, and 24 for the stack budget, which no
test can foresee. `Saves` can put the world back after an `Err`, but nothing can after a stop, and it does not
cover the list of commands. The function of that sample that reads a saved world inserts rows and may then
leave by `?` with `None`: its caller has half a world.

**With the C of the game changed by hand**, so that a stop jumps back to the call of `game.update`.
At each frame the update was stopped at 200 checks chosen at random, put back each time, and then run
in full: 257,000 stops with six different codes.

- **After a stop the state is torn**: after 253,090 of them the world or the list differed from before.
- **Putting back what was passed as `mut` is enough**, together with what the runtime counts for itself: the
  stack budget and the open arenas. All was the same as before, and the game printed what the unchanged game
  prints. A second run with 25,700 stops under the address and undefined behavior sanitizers found nothing.
- **A stop that can jump back did not slow other code.** Twelve of the run-time workloads with only that
  change took 0.995 (`bytes`) to 1.007 (`slices`) times as long as without: ratios of medians of 5 runs, a
  first look and not a measurement for D19. No copy was made in them.

The second point holds because of rules that exist already: there is no global mutable state, so **all
that a function can change in memory stands with `mut` in its call**, and no view leaves a function.

## The main form in one program

Three payments: one succeeds, one is refused after the account was changed, and one stops, since the
receiver's balance overflows. It prints `95`, `-405`, `101`, `95` and `1`: the last two are the payer's
balance and the length of `paid`, which only the first payment changed. (C changed by hand
gave these numbers; it ended after the caught stop and printed the last two itself.) The third
payment also writes the line of its stop to standard error.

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
is the result type of `f`. `Ok(v)` has what `f` returned. `Err(stop)` says that a stop happened in `f`, in
anything it called, or because the call of `f` itself went over the stack budget (R0401); `stop.code` is the number of the stop as an `i64`, 101 for R0101.

- **When it is discarded.** After a stop, and also when `f` fails in the way that `?` passes on: its result type, with its type arguments
  put in, is `Result` and it returns an `Err`, or it is `Option` and it returns `None`. Then everything passed to `f` as `mut` is as it
  was before the call, but for the generations below. Everything else keeps the changes, `Ok(Err(e))` too.
- **What is put back.** Values, slices (of columns too), lists, maps, pools and structs of pools, saves with all their places, and
  how much of an arena is used: every kind that `mut` allows, except resources. Arenas that the phase
  opened are closed. The program names nothing twice, so nothing can be forgotten.
- **Handles** follow D35: a handle finds the element of its own `insert` or nothing. One
  of an element inserted in a discarded phase, carried out by an `Err`, finds nothing, and no later `insert` gives it again.
  So a pool is put back as by `restore` (32.4 of v0.2.0): the generations given out stay used up, also when
  an outer attempt is discarded. A pool whose generations a discarded phase used up takes no new element (R0506).
- **Where the copy is kept.** In the arena `a`, from the call until it ends; then the arena is as full
  as before. The room follows from the types, the capacities of lists, maps, pools and saves, and the length of
  slices. How full a list, map or pool is does not matter, unless its elements are passed as a slice. If it does not fit, `attempt` itself stops
  (R0503), before `f` runs; only an attempt around it catches that. Because it takes from an arena, a function marked `@noalloc` cannot use it; `f` can be marked.
- **The order.** The arguments are evaluated, then the copy is made, and only then does the attempt begin, with the
  check of the stack budget for `f`. So a wrong index in an argument stops as usual. A caught stop also gives back the stack budget.
  `a` cannot also be passed to `f` (exclusivity).
- **Attempts can stand inside attempts.** A stop goes to the nearest one around it.
- **`f`** is a function of the program, generic or not, and the call stands without parentheses around it. It must have a result, so that there is one form; a phase with nothing
  to say returns, for example, how many rows it changed.
- **`Stop`** is a struct with the one field `code`. `attempt` and `Stop` are predeclared names, not keywords. `attempt(...)?` takes off
  only the outer `Result`, in a function whose own error type is `Stop`.

### What is not taken back

- **`print` and external functions.** What was printed stays printed, and what C did stays done. The
  numbers of pools and the values of `clock_ns` are used up, and a record keeps its entries, so a replay
  meets the same calls and the same stops. So a program computes in the phase and
  sends or writes after it has succeeded.
- **Resources.** A stop runs no `defer`, so a file opened inside would stay open. Therefore neither `f` nor
  anything it calls may have a variable, a result or a `mut` or `move` parameter of a resource type (`Option` and `Result` of
  one included): a compile error. A resource from outside can be lent with `ref`.
- **What is not caught**: memory that the system refuses (exit code 104), failed output (103), a crash in C, a
  loop without end, and a replay that differs from its record (R0601, R0602). They end the program.

### A stop is still a mistake to be seen

The line on standard error (13.2) is written also for a stop that is caught, so that nobody loses the
file and the line of a bug. Compiler and interpreter
agree on each of these lines, in their order, up to the column (D23 asks this of the first line today). The program itself gets the code only: with line numbers in values, a new layout
of the source would change what a program does.

### What it costs

One copy of what is passed as `mut`, at each call, and one more if it is discarded. Of a list only
the rows in use have to be copied, of a pool also every slot that was ever used; a map has a table that is copied whole. A `memcpy` of the size of the game's world took 0.25 µs, and one of 100,000 elements of 32 bytes 53 µs
([v0.2.0](syntax-v0.2.0.md#what-it-costs)). `runtime.md` says that large arrays are not passed around by copy, and that stays the advice:
a phase over a large state takes it as `ref`, puts its changes into a list, and a second, small phase
applies them; or one attempt covers a whole batch. An implementation may keep only what changes. A new workload measures all this. The limit of 1.05x of D19
holds for it as for the others, against checked C that is prepared to go on after a failed check, as an `attempt` does when it catches a stop (#1151).

## Allocation that can fail

D7 also asks for this, and the roadmap says "without a stop". **`attempt` gives less than that**: an allocation that does
not fit is still a stop (502 or 503) with its line on standard error, but the phase is discarded and the
program goes on. That is enough for a phase that allocates while it works and writes its results into what
it was lent. (No list or slice allocated in a function can be reached after it, but in an arena that it was lent the room stays taken if it succeeds.) It is clumsy for "a list of 1,000, else one of 100": a
trial phase must first find out whether the first one fits.

A question asked before the allocation, whether so many elements fit into an arena, would close that gap without new
rules for views. The proposal is to wait for a sample that needs it.

## Alternatives not taken

| Form | Alternative | Why not |
| --- | --- | --- |
| `attempt(mut a, f(...))` | A block, `attempt { ... } else { ... }` | What it changes would be spread over its lines, and jumps out of it need rules. A call shows it with `mut` |
| Everything is put back | The program calls `save` and `restore` | Lists, maps and plain values are left out, and a forgotten `restore` goes on with a torn state |
| Everything is put back | Only allow `ref`, and give the new state as the result | Pools and lists cannot be returned |
| The copy is made before | Each write is noted, to be undone | Cheaper for a large state with few changes, but functions would be compiled a second time or every write would cost more. It can come later behind the same form |
| Room in a named arena | Room from the runtime | Memory that no line shows, and a limit nobody chose |
| `Err` and `None` discard too | Only a stop discards | A phase left half-way by `?` is torn in the same way |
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
