# 38. Lists and slices as fields of a struct

This section goes before 5.6, 5.9 to 5.11, 7.3, 8.7, 9.6, 12.11, 20.2, 32, 34.3, 34.5, 35.2 and 35.3 where they differ.

**38.1** Managed structs. `List[T]` and `[]T` may be the type of a struct field, as `Pool[T]` may. A struct with at least one field of a pool, list or slice type is a **managed struct**. It is a managed type (5.9), and a struct without one is a value type.

What this document says of a pool struct holds for every managed struct, with or without a pool, and what it says of the pool fields of one holds for its list and slice fields too, except where this section says otherwise. So a managed struct is never copied or assigned, and returned only by 35.3. It is passed with `ref` or `mut`, and it is no element, no payload and no field of another struct.

- `T` is a value type (5.10), so never a managed struct, also not the one that has the field.
- `soa []T`, `str`, `Map[K, V]` and `Saves[T]` are no types of a field: error **E4020**, as before.
- In 5.6, 5.11 and 12.11 a field of a list type counts with the size 24 and one of a slice type with the size 16, each with the alignment 8 and the depth 0.

Accepted, prints `0`, `1`, `0`, `2` and `3`:

```text
struct Name {
    start: i64
    length: i64
}

struct Names {
    list: List[Name]
    heads: []i64
    lookups: i64
}

fn find(names: mut Names, source: ref []u8, start: i64, length: i64) -> i64 {
    names.lookups += 1
    let head = i64(source[start]) % names.heads.len
    let known = names.heads[head]
    if known >= 0 {
        return known
    }
    let row = names.list.len
    append(mut names.list, Name{start: start, length: length})
    names.heads[head] = row
    return row
}

fn main() {
    let source: [6]u8 = ['a', 'b', ' ', 'c', ' ', 'a']
    arena work(320) {
        var names = Names{list: alloc_list(mut work, 16), heads: alloc_filled(mut work, 8, -1), lookups: 0}
        print(find(mut names, source, 0, 2))
        print(find(mut names, source, 3, 1))
        print(find(mut names, source, 5, 1))
        print(names.list.len)
        print(names.lookups)
    }
}
```

The list takes the bytes 0 to 255 and the slice the bytes 256 to 319. Stops with R0503 at `alloc_filled`: the same with `arena work(319) {`. `Names` has the size 48.

Rejected (E4020): the fields `tiles: soa []Name` at `soa`, `text: str`, `index: Map[i64, i64]` at `Map`, `inner: Names` at `Names`, `rows: [4][]i64` at the second `[`, `maybe: Option[List[i64]]` at `List`, and in `struct Node {` the field `next: List[Node]` at `Node`; `fn make() -> Names {` at `Names`, and `var all: List[Names] = alloc_list(mut work, 4)` at `Names`.

**38.2** Literals. A literal of a managed struct stands only where 20.2 and 35.3 allow one (**E4030**). The value of a field of a list type is a call of `alloc_list`, and of one of a slice type a call of `alloc_zeroed` or `alloc_filled`, since nothing else has such a type without being a place (9.6). The type of the field is the expected type of the call.

In the exception of 8.7 stand, beside the `alloc_pool` calls, all `alloc_list`, `alloc_zeroed` and `alloc_filled` calls that are the value of a field: their arena arguments may overlap each other. The calls take space one after another, in field order. Any other place of the statement that overlaps one of these arguments is still **E5009**: in a length, in a value to fill with, in another field, or outside the literal.

Accepted, in 38.1: `let empty = Names{list: alloc_list(mut work, 0), heads: alloc_zeroed(mut work, 0), lookups: 0}`.
Rejected, with `var rows: List[Name] = alloc_list(mut work, 4)`, `var numbers: [8]i64 = zeroed()` and `fn pick(a: mut Arena) -> i64`, in a literal of `Names` that is otherwise that of 38.1: `list: rows` (E6003 at `rows`), `heads: numbers` (E4001 at `numbers`), `heads: alloc_list(mut work, 8)` (E4001 at `alloc_list`), `heads: alloc_filled(mut work, 8, 0.5)` (E4001 at `0.5`), `heads: alloc_zeroed(mut work, pick(mut work))` (E5009 at the first `mut`).
Rejected: `var names: Names` (E4022), and `print(Names{list: alloc_list(mut work, 4), heads: alloc_zeroed(mut work, 4), lookups: 0}.lookups)` (E4030).

**38.3** Use. A field of a list or slice type is a place of this type, and everything that may be done with a local of the type may be done with it: an element, `.len`, `append`, `clear`, and passing it with `ref` or `mut` (6.20). Whether it may change is decided by what it is rooted in (8.3).

- The field as a whole is never assigned (**E5003**). So a list or slice cannot be replaced, also not by a larger one; its capacity or length is that of the literal.
- It is never used as a value (**E6003**). A field of a managed struct may be read as a value only if its type is a value type.
- For 8.7 each field is a step of its own, so two different fields of one struct do not overlap, and a field overlaps the whole struct.
- 8.8 is about rows, not about lists and slices. So a loop whose end reads `names.list.len` may `append` to `names.list`; the end is evaluated once. An index is checked against the length at that time (R0201), also after a `clear` or a `restore` in the loop.
- For 30.2, such a field is no name of a slice or list, so R0201 of `names.list[i]` is never left out by its point 7.

Accepted, with `names: mut Names` and `fn add(rows: mut List[Name], heads: ref []i64)`: `names.list[0].start = 3`, `names.heads[1] += 1`, `clear(mut names.list)`, `add(mut names.list, names.heads)`, and `for i in 0..names.list.len {` with `append(mut names.list, Name{start: i, length: 0})` in its body.
Rejected there: `let l = names.list` and `let h = copy(names.heads)` (E6003 at `names`), `names.heads = alloc_zeroed(mut a, 16)` with `a: mut Arena` (E5003), `append(mut names.list, names.list[0])` (E5009), and `fn both(names: mut Names, heads: ref []i64)` called as `both(mut names, names.heads)` (E5009). With `names: ref Names`: `names.heads[0] = 1` and `clear(mut names.list)` (E5003).

**38.4** Lifetime. The elements live as long as the arena they were taken from (or less, 34.5). No place refers to them longer: each arena that a literal names was opened outside the scope of the variable that the literal starts, or is a parameter, so it closes only after the variable has ended. The struct can go only into calls, as an argument, and no field is given other memory later. In 35.3 the arena is the block, which lives as long as the struct. No two lists, slices or pools share elements, since each has a call of its own.

**38.5** Saves. In `Saves[T]` a managed struct `T` has at least one field of a pool type. One without is error **E4020**, at its first token; for the first argument of `restore`, it is E4001, as another type without a pool is (32.2).

- **Size of a place** (32.3), in step 2: beside what each pool takes, for each list field the capacity × the size of `E`, and for each slice field the length × the size of `E`, each rounded up to a multiple of 8, with `E` the type of its elements.
- **State** (32.4): beside the pools and the values of the other fields, of each list field its length and its elements, and of each slice field its elements. `restore` gives all of them back. Capacities and lengths of slices never change.
- **The check for R0510** stays one of the pool ids. The fields of a managed struct are made together, so a struct with the same pools has the same lists and slices.

Accepted, prints `1`, `5` and `0`:

```text
struct Enemy {
    health: i64
}

struct World {
    enemies: Pool[Enemy]
    log: List[i64]
    marks: []i32
    frame: i64
}

fn main() {
    arena storage(248) {
        var world = World{
            enemies: alloc_pool(mut storage, 2),
            log: alloc_list(mut storage, 3),
            marks: alloc_zeroed(mut storage, 3),
            frame: 0,
        }
        var saves: Saves[World] = alloc_saves(mut storage, world, 1)
        append(mut world.log, 5)
        save(mut saves, 0, world)
        append(mut world.log, 6)
        world.log[0] = 9
        world.marks[2] = 7
        restore(mut world, saves, 0)
        print(world.log.len)
        print(world.log[0])
        print(world.marks[2])
    }
}
```

The pool takes the bytes 0 to 39, the list 40 to 63 and the slice 64 to 75. A place takes 88 + 24 + 16 + 24 + 16 = 168 bytes and starts at 80, so it ends at 248. Stops with R0503 at `alloc_saves`: the same with `arena storage(247) {`.

Rejected, with `Names` of 38.1: `var s: Saves[Names] = alloc_saves(mut work, names, 1)` (E4020 at `Names`).

**38.6** Attempts. For a parameter `mut` of a managed struct type, the room (34.3) is the size of one place by 38.5, computed in this way also if it has no pool. If the attempt is discarded (34.5), each list field has the length and the elements, and each slice field the elements, that it had.

Accepted: with `fn fill(names: mut Names) -> bool`, `attempt(mut a, fill(mut names))` with the `names` of 38.1 takes 48 + 256 + 64 = 368 bytes of `a`.

**38.7** Calls from C. A managed struct that is not generic may stand where 35.2 allows a pool struct, and an exported function may open one (35.3) whether it has a pool or not. The arena of every `alloc_` call that is the value of a field is the parameter itself; another one is **E4037**, at its first token after `mut`.

Accepted, with `Names` of 38.1:

```text
export "names_start"

export "names_open" fn open(storage: mut Arena, rows: i64) -> Names {
    return Names{list: alloc_list(mut storage, rows), heads: alloc_filled(mut storage, 8, -1), lookups: 0}
}
```

Here `s` is 48. So `names_open` with 4 rows gives 0 for a block of 208 bytes, 503 for one of 207, and -4 for one of 79.
Rejected there, with `arena other(4096)` around the `return`: `heads: alloc_filled(mut other, 8, -1)` (E4037 at `other`).

**38.8** Translation to C. The struct has for such a field the member that a local of the type is (14.3), with the same `_Static_assert` for the size of the struct. All else is as for a pool struct and for a local.

- `save`, `restore` and the copy of an attempt copy the elements of each list and slice field with `memcpy`, beside the pools. Of a list they may leave out those after its length. The addresses and capacities in the struct do not change. None of them copies only the member, which would keep an address and no elements.
- The size of a place cannot overflow (32.7): each list or slice, like each pool, stands in an arena of at most 1 GiB.
- The C of a program without such fields is the same as before.

**38.9** Help texts, beside 13.5. A row here goes before those of 13.5, 32.8 and 35.11.

| Trigger | Code | Help |
| --- | --- | --- |
| A managed struct without a pool copied, or such a list or slice field | E6003 | Pass it with `ref` or `mut`. Read its elements and its other fields one at a time. |
| A managed struct without a pool, without an initializer | E4022 | Write its literal in the declaration, with an `alloc_` call for each list and slice. |
| Another type as a struct field that is a view type, `Arena` or a managed struct | E4020 | A field is a value, a pool, a list or a slice `[]T`. Keep this one beside the struct, and pass both. |
| A managed struct without a pool in `Saves[T]` | E4020 | Saves need a struct with a pool. Write a function that copies the elements into a second list. |
| A list as a parameter or the result of an exported function | E4020 | Put it into a struct, and let C open it as a world. Pass elements as a slice. |

**38.10** Coverage that the conformance tests need, in addition to 15.4 and 15.5:

- *Fields:* a list and a slice of each kind of element, first, last and alone in the struct; generic structs with such a field; every type that is no field; the layout.
- *Literals:* each place where one may not stand; capacities of 0, exact ones and one byte less; the order of the calls; each way to use an arena a second time in the statement.
- *Use:* every operation of a local through a field, with `var`, `let`, `ref` and `mut`, and through two levels of calls; each pair of overlapping and not overlapping places; a loop that appends, clears and restores.
- *Saves and attempts:* full, empty and cleared lists, slices of 0 elements, each alignment; a struct with a pool and without one; discarded, kept and nested attempts; a size that is exact and one byte less.
- *Calls from C:* worlds without a pool, opened, changed, closed by a stop and opened again; blocks that are just long enough and one byte short.
- *A search for holes:* every way to let a field outlive its arena, or to reach one field through two names.
