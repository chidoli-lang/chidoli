# Syntax of v0.6.1: lists and slices as fields of a struct

A proposal for #1355 and #1354. Nothing here is confirmed or in a specification yet; the questions are at the end.
Error codes and exact rules belong to the specification.

## What the programs showed

A list or a slice cannot be a field of a struct today; a pool can (5.10). The [compiler written in Chidoli](https://github.com/chidoli-lang/selfhost) (commit 200aec5) keeps its tables in structs, so all of them are pools:

| In that program | Count |
| --- | --- |
| Fields of a pool type | 19 |
| Of these, tables that only grow at their end | 14 |
| Of these, tables of a fixed size, filled in a loop at their start | 5 |
| Calls of `insert`, each with a name for a handle that nothing reads | 24 |
| Calls of `get`, `set`, `remove` or `handle_at`; places that write the type `Handle` | 0 |

Each row of a pool has 12 bytes more, so that a handle can find it. A table of bytes takes 13 bytes for each, one of `i32` 16. In a trial with the C changed by hand (#1354), that compiler took 86 MB, not 187, and 5% less time for a source file of 2.2 MB once these bytes were no longer written. After two tables got better sizes, the 12 bytes are still 17 of 62 MB.

The other way, lists and slices as parameters, leads to functions with seven to ten of them.

## The form

No new type and no new word. The types `List[T]` and `[]T` may stand where `Pool[T]` may: as a field of a struct.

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
    arena work(4096) {
        var names = Names{list: alloc_list(mut work, 16), heads: alloc_filled(mut work, 8, -1), lookups: 0}
        print(find(mut names, source, 0, 2))
        print(find(mut names, source, 3, 1))
        print(find(mut names, source, 5, 1))
        print(names.list.len)
        print(names.lookups)
    }
}
```

It prints `0`, `1`, `0`, `2` and `3`. (The same program with pools, as it has to be written today, prints this.)

Everything that a list or a slice can do as a variable, it can do as a field: `names.list[i]`, `names.list[i].start = 3`, `names.list.len`, `append(mut names.list, x)`, `clear(mut names.list)`, `total(names.heads)` for a parameter `ref []i64`.

## The rules

**A struct with such a field is treated as a struct with a pool is.** Below, both are called *a world*:

- It is never copied, assigned or returned (but see "Calls from C"). It is passed as `ref` or `mut`.
- Its literal is the whole initializer of a `let` or `var`. The value of such a field is a call of `alloc_list`, `alloc_zeroed` or `alloc_filled`, as that of a pool is one of `alloc_pool`. Nothing else has such a type without being a place, and a place cannot be copied.
- It is no field of another struct, and no element or payload.

### Why it cannot outlive its memory

A world is a variable of a block, and can go only downward, as an argument. Each arena that its literal names was opened outside that variable's scope or comes from the caller, so it closes later than the variable ends. No field can be given other memory afterwards, since a list and a slice cannot be assigned. This is the reason that holds for pools today (5.9); it does not use that the elements are in a pool. No two fields share memory, since each has an `alloc_` call of its own.

### Borrows while the table grows

- 8.7 stays, with one exception wider: in the literal of a world, the arena arguments of all `alloc_` calls that are values of its fields may overlap, as those of `alloc_pool` may today, also in a `return` (35.3). The calls take space in the order of the fields. A capacity or a value to fill with still may not use the arena.
- A field is a path of its own, so `add(mut facts.types, facts.names)` is accepted, and `append(mut names.list, names.list[0])` is E5009, as for a list that is a variable.
- Nothing can hold a row while the table grows: there is no variable that refers to an element, and a `mut` or `ref` argument ends with its statement. Besides, elements never move (10.5).
- 8.8 does not apply. It forbids `insert` and `remove` while a loop walks the rows of a pool, since `remove` moves rows. `append` moves none, and `for i in 0..names.list.len {` reads its end once. So the loop may append, as with a list today. After a `clear` in the loop, the check of the index stops the program (R0201).
- An index into a field keeps its check: 30.2 leaves out that of `x[i]` only for a name `x`. The rows of a pool have the same check today, so nothing gets slower.

### Copies, saves and attempts

- `let l = names.list` is E6003, as for a list that is a variable. Today 9.6 lets every field of such a struct be read whose type is no pool, which was right while these were all values. It becomes: every field of a value type. Otherwise two names could change the same elements.
- **Saves:** `Saves[T]` takes a world with at least one pool, as today. A state then has each list with its length and its elements, and each slice with its elements; a place has room for full lists. `restore` gives them back. R0510 finds the wrong world by the numbers of its pools, and the fields of a world are made together, so this is right for its lists and slices too. A world without a pool has no number, and its addresses are no replacement: whether two of them are equal depends on the system. So it cannot be saved in this version (question 3).
- **Attempts:** a world passed as `mut` into an `attempt` is put back whole. The room is the size of the struct, which has the 24 or 16 bytes of each list or slice in it already, and for each such field the room of its elements: the full capacity of a list, the length of a slice. Pools count as today, slots and rounding included. A place of a `Saves` counts the same way. An attempt needs no pool in the world.

### A larger table

**A table cannot be replaced by a larger one.** `names.list = alloc_list(mut other, n)` would need a proof that `other` closes no earlier than the arena of `names`. A function that gets both as parameters cannot know that, so types would have to carry their arena. The old memory would stay taken until its arena closes, so growing by doubling would leave about as much unused memory behind as the last table has.

What it is wanted for is had more simply. The capacity is only the most that a table can hold. The runtime of today maps the memory of an arena without touching it, so on the systems it supports, rows that are never written take no physical memory. A large capacity still has a price: all of it counts in its arena, in the 1 GiB of all `arena` statements (11.6; the block of a world that C holds has a limit of its own, 35.3), and in the room of each save and each attempt. A pool has the same property today, but a pool or a slice that is filled at its start touches everything.

### Calls from C

A world that C holds (35.3) may have such fields. In the literal of the function that opens it, each `alloc_` call takes its memory from the block, else E4037, as for pools.

### Parallel execution

It fits [the design](parallel.md) without a change there:

- `mut facts.kinds[part]` divides a list or a slice in a field, as `mut world.enemies.rows[part]` does for a pool, and `ref facts.names` beside it is another path. `facts` as a whole beside it overlaps, so a function that runs in parts gets the tables that it needs one by one.
- A part cannot call `append` on a shared list, since that needs the whole list as `mut`. The order of rows never depends on time.
- A list needs no number in the order of time, as a pool does.

### In C

The struct has the member that a variable of the type has: 24 bytes for a list, 16 for a slice. `names->list.p[i]` is the load that the row of a pool is today. The C of programs without such fields does not change.

## #1354: pools whose handles are never used

**The slots stay, and #1354 is closed**, if this comes (question 1). The programs that it was made for want no handles, and with a list they say so. To leave the slots out behind the scenes, the compiler would have to prove for the whole program that no handle is used, with `remove`, saves, attempts, recording and calls from C. The capacity of an arena would still have to count them, since R0503 must not depend on the proof, so arenas would not get smaller. And one new `get` far away could double the memory of a program without a word.

## What changes for programs of today

Nothing. A list or a slice in a field is E4020 today, so no valid program changes its meaning.

## How it is tested

- Conformance programs for each rule, the rejected ones with the compiler, the accepted ones with the compiler and the interpreter (D23): every operation through a field, with `ref` and `mut`; exact capacities and one byte less; saves and attempts with full, empty and cleared lists; worlds opened by C.
- The random programs get structs with these fields.
- A search for holes: every way to let a field outlive its arena, or to reach one field through two names.
- A workload with one table as a pool and as a list, for time and memory. The targets of D19 stay.

## Alternatives not taken

| Alternative | Why not |
| --- | --- |
| A new type `Table[T]` | It would be a list with another name: grows at its end, read by position, no handles. Two types for one thing (D14) |
| A pool without handles, such as `Pool[T, no_handles]` | The same, and `insert` and `remove` would need a second meaning |
| Fields `ref []T` that borrow a table for a time | Shorter parameter lists, but a borrow would live in a variable, longer than its statement. This is the question of D2 and D15, not of this page |
| A growing table that takes new memory by itself | Its elements would move, and when is hidden. See "A larger table" |

## Not in v0.6.1

- **A world as a field of another world.** The compiler written in Chidoli has two hash tables that each belong into a larger struct (its log of step 6 names this as what it misses most). It is a rule of its own, for literals in literals and for 8.8 with longer paths. It gets its own issue if this page is confirmed.
- **Strings in fields**, and tables of strings: a string can come from a literal or an arena, so other rules decide how long it lives.
- **Leaving out the check of an index into a field** (30.2), until a measurement asks for it.

## Questions

The recommended answer is `A` for each. Questions 2 to 4 need an answer only after `A` or `B` in the first.

1. **What comes.** `A`: `List[T]` and perhaps others as fields, no new type; the slots of pools stay, and #1354 is closed. `B`: the same fields, and #1354 stays open: the compiler also leaves slots out where it can prove that no handle is used. `C`: only that proof, no such fields. `D`: a new type for tables; it then gets a page of its own.
2. **Which types may be fields.** `A`: `List[T]` and `[]T`; the 5 tables of a fixed size need the second. `B`: only `List[T]`. `C`: also `Map[K, V]` and `soa []T`; the same idea holds, but the room of a map and the layout of columns need rules of their own, and no program needs them yet (D14).
3. **Saves.** `A`: a world can be saved if it has a pool, and its lists and slices are saved with it. `B`: any world; one without a pool then gets a hidden number of 8 bytes, for R0510.
4. **Replacing a table by a larger one.** `A`: no. The capacity is chosen once; a generous one takes no physical memory until it is used, but room in the arena and in each save and attempt. `B`: a way to do it is designed first, and v0.6.1 waits for it.
