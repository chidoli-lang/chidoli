# 32. Saves

**32.1** The type. `Saves[T]` is a view type (5.9) that holds earlier states of pools: a fixed number of **places**, numbered from 0 and taken from an arena, each **empty** or with one
**state** of a `T`. `T` is a pool type or a pool struct; any other type is error **E4020**, at its first token. `Saves[T]` may stand where a map may (5.10), and like a map it is never
copied, assigned or returned. It is lent as `ref Saves[T]` or `mut Saves[T]`. It has the size 32 for 5.11. It has no fields, so any `.name` on it is E4005, and it cannot be indexed (E4006).

`Saves` is followed by `[`, one type and `]`, as `Pool` is (3.15).

Accepted, with `World` a pool struct: `var saves: Saves[World] = alloc_saves(mut a, world, 60)`, `fn keep(saves: mut Saves[World], world: ref World)`,
`fn back[E](pool: mut Pool[E], saves: ref Saves[Pool[E]])`.
Rejected: `Saves[i64]` and `Saves[List[i64]]` (E4020 at the type in the brackets), a struct field `saves: Saves[World]`, `fn make() -> Saves[World] {` and `fn f(saves: Saves[World])` (E4020 at `Saves`),
`var saves: Saves[World]` (E4022), `let other = saves` (E6003), `saves.len` (E4005), `saves[0]` (E4006), `var saves: Saves = x` (E2001 at `=`).

**32.2** Functions, with `T` a pool type or a pool struct, `a: mut Arena`, `n: i64`, `i` of any integer type, and `world` and `saves` with the mode and type of the second column.

| Function | Its arguments | Meaning |
| --- | --- | --- |
| `alloc_saves(mut a, world, n)` | `world: ref T`; the result is a `Saves[T]` | `n` empty places for states of `world` (32.3) |
| `save(mut saves, i, world)` | `saves: mut Saves[T]`, `world: ref T` | Puts the state of `world` into place `i`, in place of what was there |
| `restore(mut world, saves, i)` | `world: mut T`, `saves: ref Saves[T]` | Gives `world` the state in place `i` (32.4). The place keeps it |

- The type of `alloc_saves` is the expected one, as for `alloc_list` (10.2): E4009 without one, E4001 if it is not a `Saves`, both at the name; `world` then has an unknown expected type (13.3), otherwise the expected type `T`.
  `n` expects `i64`.
- The first argument of `save` has no expected type; if it is not a `Saves[T]`, that is E4001 at it, and `world` has an unknown expected type, otherwise `T`. The first argument of `restore` has none either;
  if its type `T` is neither a pool nor a pool struct, that is E4001 at it, and `saves` has an unknown expected type, otherwise `Saves[T]`.
- For `i`, `i64` is only a default, as for the `i` of `handle_at` (6.2): `i + 1` with `i: u8` is accepted. If its type is no integer type, that is E4001 at it, as for `load4` (28.4).
- `save` and `restore` have no result. They are call statements, also after `defer`, and E4017 as a value (7.4). `alloc_saves` as a statement is E4017.

The arguments are evaluated from left to right. Then `save` and `restore` check, in this order, and change nothing if they stop:

1. **R0201** if `i < 0` or `i >= n`, for the `n` places of `saves`;
2. **R0510** if the pools of `world` are not those of the `world` that `alloc_saves` was given: if a pool of the one and the pool in the same field of the other have different pool ids. This holds
   for every place, also for an empty one;
3. only `restore`: **R0509** if place `i` is empty.

All three are reported at the name `save` or `restore`. Two pools never have the same id (10.10), so R0510 stops a program that takes the saves of one world for another one of the same type and size, and one that makes its world anew,
also in the same arena.

Accepted, prints `9`, `gone`, `7`, `gone` and `0`:

```text
struct Enemy {
    health: i64
}

struct World {
    enemies: Pool[Enemy]
    frame: i64
}

fn show(world: ref World, h: Handle[Enemy]) {
    match get(world.enemies, h) {
        Some(enemy) {
            print(enemy.health)
        }
        None {
            print("gone")
        }
    }
}

fn main() {
    arena storage(576) {
        var world = World{enemies: alloc_pool(mut storage, 8), frame: 0}
        var saves: Saves[World] = alloc_saves(mut storage, world, 2)
        let first = insert(mut world.enemies, Enemy{health: 7})
        save(mut saves, world.frame % 2, world)

        world.frame += 1
        let dead = remove(mut world.enemies, first)
        let second = insert(mut world.enemies, Enemy{health: 9})
        show(world, second)
        show(world, first)

        restore(mut world, saves, 0)
        show(world, first)
        let again = remove(mut world.enemies, first)
        let third = insert(mut world.enemies, Enemy{health: 5})
        show(world, second)
        print(world.frame)
    }
}
```

`third` takes the same slot as `second` did, but not the same generation (32.4), so `second` finds nothing.

Put at the end of the `arena` block, each of these stops the program: `restore(mut world, saves, 1)` (R0509), `restore(mut world, saves, 2)` and `save(mut saves, -1, world)` (R0201), and, with
`arena storage(736) {` and `var other = World{enemies: alloc_pool(mut storage, 8), frame: 0}` before it, `restore(mut other, saves, 0)`, `restore(mut other, saves, 1)` and `save(mut saves, 0, other)` (R0510).
Rejected there: `save(saves, 0, world)` and `restore(world, saves, 0)` (E4021), `save(mut n, 0, world)` with `var n: i64 = 0` (E4001 at `n`), `save(mut saves, 0, world.enemies)` (E4001 at `world`),
`restore(mut n, saves, 0)` (E4001 at `n`), `save(mut saves, 0.5, world)` (E4001 at `0.5`), `save(mut saves, true, world)` (E4001 at `true`), `let x = save(mut saves, 0, world)` (E4017), `let s = alloc_saves(mut storage, world, 2)` (E4009),
and `restore(mut world, saves, 0)` after `let world = World{...}` (E5003).

**32.3** Allocation. `alloc_saves(mut a, world, n)` evaluates its arguments and then, in this order:

1. stops with **R0501** if `n` is negative;
2. computes the size of one place: the size of `T` (5.11), rounded up to a multiple of 8; and for each pool in `T`, or for `T` itself if it is a pool, with the capacity `c` and elements of the type `E`:
   `c` × 12 rounded up to a multiple of 8, and `c` × the size of `E` rounded up to a multiple of 8. The start is `used` rounded up to a multiple of 8, and the end is that start + `n` × the size of one place;
3. stops with **R0503** if the end is greater than the capacity of the arena;
4. sets `used` to the end. All places are empty.

The numbers of step 2 are exact, as in 10.5. The room is that for full pools, so `save` and `restore` never take memory, whatever the pools hold. A `Saves` lives as long as the arena it was taken from (or less, 34.5), whether its world still exists or not.

Accepted: the program of 32.2. Its pool takes the bytes 0 to 159 (10.10); a place takes 48 + 96 + 64 = 208 bytes, so two places end at 576. Stops with R0503 at `alloc_saves`: the same with `arena storage(575) {`.
With `p: Pool[u8]` of the capacity 3, a place of a `Saves[Pool[u8]]` takes 40 + 40 + 8 = 88 bytes. Stops with R0501: `alloc_saves(mut storage, world, -1)`. With `n` = 0 no place exists, so
every `save` and `restore` stops with R0201.

**32.4** What is saved, and what a restore gives back. The state of a pool is its rows in their order, the slot of each, and of each of its slots the generation, whether it is free, was never used or is retired, and the order in which the free ones were
freed (10.10). The state of a pool struct is the state of each of its pools and the value of each other field. Nothing else is saved: not a list or slice outside the fields of the struct, a map, an arena, a local or another pool, and nothing that `print`, `clock_ns` or an external function did.

Each pool also has a **lowest generation**, 1 when it is made. It is no part of the state.

- `insert` stops with R0506 if the lowest generation is 4,294,967,295, also if a slot is free. Otherwise, if the generation of the slot that it takes is less than the lowest generation, it first becomes the lowest generation (10.10).
- `restore` gives `world` the saved state, and sets the lowest generation of each of its pools to one more than the highest generation that a handle given by `insert` for this pool has had until then in this run; if there was
  no such `insert`, it stays 1. So it never becomes less, and it stays the same if nothing was inserted into the pool since it was last set.
- An attempt that is discarded sets the lowest generation of each pool that it puts back in the same way (34.5).
- Nothing else changes a lowest generation.

It follows, for every program and any order of calls:

1. **Handles.** No two calls of `insert` give equal handles. A handle finds the element of its own `insert` whenever the present state of the pool holds that element, and never another one. So an element that was there at the `save` is there after the `restore` with the value it had, and its
   handles find it, also those kept outside `world`, and also if it was removed in between. The handle of an element inserted after the `save` finds nothing after the `restore`, until another `restore` brings back a state that holds its element.
2. **The same again.** After a `restore`, the same calls with the same values give the same rows in the same order, and give the same results as they did after the `save`, except that each `insert` gives a new handle, which then stands wherever the handle of the same `insert` stood the first time, in rows, values and results. A program can tell
   the two apart only by a handle from the first time that it kept outside `world`, by what is not saved, or, close to the end of the generations, by an R0506 that did not come the first time: the generations are higher now, so slots may be retired earlier (10.10), or point 3 applies. Generations cannot be seen otherwise: a handle has no fields (5.17).
3. **The end of the generations.** The highest generation that `insert` gives is 4,294,967,294, as without saves (10.10). When a pool has given it and is after that restored, or put back by a discarded attempt, its lowest generation is 4,294,967,295, and from then on every `insert` into this pool stops with R0506; no `restore`
   changes that. Everything else goes on: `save`, `restore`, `get`, `set`, `remove`, `handle_at` and the rows work as before, and so do other pools, also those of the same world. With neither after it, only the one slot is retired, when its element is removed (10.10).

Accepted: in 32.2, `first` has the generation 1 and `second` the generation 2 of the slot 0. `restore` sets the slot back to the generation 1 and the lowest generation to 3. `remove` then gives the slot the generation 2, and `insert` the generation 3, so
`third == second` is `false`. A second `restore(mut world, saves, 0)` directly after the first one leaves the lowest generation at 3.
After `var p: Pool[u8] = alloc_pool(mut a, 2)`, `var s: Saves[Pool[u8]] = alloc_saves(mut a, p, 1)` and `save(mut s, 0, p)`, the loop `for i in 0..n {` with `restore(mut p, s, 0)` and `let h = insert(mut p, 1)` in its body gives the generations 1, 2, 3 and so on.
With `n` = 4,294,967,294 it ends. Stops with R0506 at `insert`: the same with `n` = 4,294,967,295, although both slots are free.

**32.5** Borrows. `save` and `restore` are calls with `mut` arguments, so 8.7 holds for them: nothing else in the statement may use what is passed as `mut`. In `save` the world is only read, so its fields may give the index.

In a loop that holds the rows of a pool `b` (8.8), a `restore` whose first argument has the path of `b`, or the name of `b` followed by some or none of the steps of that path, is error **E5011**, at the `mut`, as for a function declared in the program.
A `restore` of another pool, and every `save`, are allowed there. As 8.8 says of `insert` and `remove`, only the direct shape is caught: after a `restore` in a function that such a loop calls with other names, or in a loop of another shape, `rows[i]` is still checked against the number of rows at that time (R0201), and a handle finds only its own element.

Accepted, with the names of 32.2: `save(mut saves, world.frame % 2, world)`, and in `for i in 0..world.enemies.rows.len {`: `save(mut saves, 0, world)`. In the same loop, with `shots: Pool[Shot]` a second pool of `World` and `old: Saves[Pool[Shot]]`:
`restore(mut world.shots, old, 0)`.
Rejected: `restore(mut world, saves, world.frame % 2)` (E5009 at the `mut`; write `let i = world.frame % 2` before it), `save(mut saves, 0, world)` in a function with `saves: ref Saves[World]` (E5003), and in that loop
`restore(mut world, saves, 0)` (E5011), also as `defer restore(mut world, saves, 0)`; and `restore(mut world.enemies, one, 0)` there with `one: Saves[Pool[Enemy]]` (E5011).

A pool of a pool struct may be saved alone, in a `Saves[Pool[Enemy]]` made with `alloc_saves(mut a, world.enemies, n)`. Its lowest generation belongs to the pool, so 32.4 holds however saves of a pool and of the struct that holds it are mixed.

**32.6** `alloc_saves` is a source of memory for `@noalloc` (29.2); `save` and `restore` are not.

**32.7** Translation to C. Every `Saves[T]` is `chd_saves`, one struct of the runtime with the address of its first byte, the size of a place and the number of places as `int64_t`, and the pool id of the first pool of `T` as `uint32_t`, with the
`_Static_assert` of 14.3 for the size 32 and the alignment 8. The pools of a pool struct are always made together (20.2), so comparing the first id is the check of R0510.

- `alloc_saves` computes 32.3 in `int64_t` and divides before it multiplies, as 20.4 does: with `s` the start and `p` the size of a place, which is at least 40, it stops with R0503 if `s > a->cap` or `n > (a->cap - s) / p`. `p` cannot overflow, since every pool of `T` stands in an arena of at most 1 GiB (11.6)
  and a struct has at most 65,536 fields (12.6). It marks each place as empty, for example with the pool id 0, which no pool has, and writes nothing else.
- `save` copies the value of `T` and, of each pool, the rows and the entries of the slot table with `memcpy`. It may leave out only the room after the last row and the entries of slots that were never used: which slots are free, in what order, their generations and which are retired are part of the state (32.4), also if the pool is empty. `restore` copies them back. The addresses, the capacity and the id of a pool do not change.
- The lowest generation is the member `low` of a pool (14.3). `restore` keeps it out of what it copies. It can find the new one before it copies, without a count in `insert`: it is the largest of `low` and, for each slot that has been used in the state that ends, its generation, plus 1 if it holds an element.
- `alloc_saves`, `save` and `restore` evaluate their arguments in order: the arena, the `Saves` and `world` to pointers as in 14.14, so that no `T` is copied to the stack, and `n` or `i` into a temporary. They call functions of the runtime (11.8), the same ones for every `T`, which are given where in a `T` its pools are and how large their elements. A `Saves` with a mode is a parameter as a list is (14.14).

The examples of 32.2 to 32.5 apply to this translation.

**32.8** Stops, beside 11.2:

| Code | Cause | Location reported |
| --- | --- | --- |
| R0201 | A place outside of a `Saves` (32.2) | The name `save` or `restore` |
| R0501 | Negative number of places (32.3) | The name `alloc_saves` |
| R0503 | The places do not fit in the arena (32.3) | The name `alloc_saves` |
| R0506 | `insert` into a pool whose lowest generation has reached its end (32.4) | The name `insert` |
| R0509 | `restore` from an empty place (32.2) | The name `restore` |
| R0510 | `save` or `restore` with another world than that of `alloc_saves` (32.2) | The name `save` or `restore` |

Help texts, beside 13.5:

| Trigger | Code | Help |
| --- | --- | --- |
| `Saves` without `[` in a type | E2001 | Write the type in square brackets: `Saves[World]`. |
| A type in `Saves[T]` that is no pool and no struct with a pool | E4020 | Saves hold the states of a pool or of a struct that has a pool. Copy any other value into a variable. |
| A `Saves` copied | E6003 | Pass it with `ref` or `mut`. |
| A `Saves` without an initializer | E4022 | Write `var saves: Saves[T] = alloc_saves(mut a, world, n)`. |
| The world of a `restore` used in its own index | E5009 | Bind the index with `let` first. |
| `restore` in a loop that holds the rows | E5011 | Restore before or after the loop. |
