# Syntax of v0.2.0

v0.2.0 saves and restores the state of a program
([`runtime.md`](runtime.md#saving-and-converting-state), levels 1 and 2). This
page brings two additions, as confirmed in [#1038](https://github.com/tkakkie/chidoli/pull/1038): **saves**, which hold earlier states of the pools
in memory, and **bytes from values**, for files and networks. Error codes belong
to the specification.

## What the trial showed

Features come only from code that real samples need (D14), so rewinding was
first written by hand, in v0.1.0, for the game of its Appendix H: a struct with
arrays for the rows, a function that saves and one that restores by removing
and inserting every element. From frame 200 the game was played to its end at
frame 321, taken back to 200 and played again.

- **It plays on in the same way**: the same frames, score, enemies and random
  numbers.
- **Every handle is lost.** The handle of an enemy taken before the save is
  stale after the restore, since each element was inserted anew. A shot that
  follows an enemy would lose it (in this game none does yet). The program would
  have to find and replace every handle it holds.
- **Every field is written three times**: in the struct, in the save and in the
  restore, 45 lines in all. A field added later and forgotten there gives a game that is
  almost right.

Writing values into bytes by hand was looked at too. An integer can be taken apart with shifts,
but nothing gives the bits of an `f32`, so the place of the player cannot be saved exactly.

## The main forms in one program

It saves a pool, changes it, goes back, and puts a result into bytes and back.
It prints `9`, `gone`, `7`, `gone`, `12` and `250`.

```text
struct Enemy {
    health: i64
}

struct World {
    enemies: Pool[Enemy]
    frame: i64
}

struct Best {
    score: i64
    seconds: f32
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
    arena storage(65536) {
        var world = World{enemies: alloc_pool(mut storage, 8), frame: 0}
        var saves: Saves[World] = alloc_saves(mut storage, world, 60)
        let first = insert(mut world.enemies, Enemy{health: 7})
        save(mut saves, world.frame % 60, world)

        let dead = remove(mut world.enemies, first)
        let second = insert(mut world.enemies, Enemy{health: 9})
        show(world, second)
        show(world, first)

        restore(mut world, saves, 0)
        show(world, first)
        let again = remove(mut world.enemies, first)
        let third = insert(mut world.enemies, Enemy{health: 5})
        show(world, second)

        var data: List[u8] = alloc_list(mut storage, 64)
        append_bytes(mut data, Best{score: 250, seconds: 1.5})
        print(data.len)
        var at: i64 = 0
        let loaded: Option[Best] = read_bytes(data, mut at)
        match loaded {
            Some(best) {
                print(best.score)
            }
            None {
                print("damaged")
            }
        }
    }
}
```

## Saves

| Written as | Meaning |
| --- | --- |
| `Saves[T]` | A fixed number of places, each empty or with one state of a `T`. `T` is a pool or a struct that holds pools |
| `alloc_saves(mut a, world, n)` | Room for `n` states of `world`, taken from the arena at once; all empty |
| `save(mut saves, i, world)` | Puts the state of `world` into place `i`, over what was there |
| `restore(mut world, saves, i)` | Makes `world` what it was at that `save`; the place keeps its state |

- **The whole struct is saved**, every field, also one added later. Saves are not
  a pool and nobody reads an element in them.
- **Places are numbered.** Going back by up to 60 frames is `save(mut saves,
  world.frame % 60, world)`; the program knows which frame a place holds. One
  saved state is `n` = 1.
- **What stops the program:** an index outside `0..n`; `restore` from an empty
  place; `save` or `restore` with another `world` than the one given to
  `alloc_saves`, since its handles name other pools.
- `Saves` follows the rules of a map: made where it is declared, lent as `ref`
  or `mut`, never copied, assigned, returned or stored in a field.
- `restore` in a loop over the rows of a pool of `world` is an error, as
  `insert` is (8.8 of v0.1.0).
- `save` and `restore` take no memory, so `@noalloc` allows them.
- Not saved: what stands outside `world`, such as lists, maps, a file, and what C keeps.
  The game clears its list of commands at the start of each update, so nothing is lost there. A
  program can copy a list or a map itself, since that makes no new handles.

### What a handle finds after a restore

This is the point that kept the feature out of v0.0.4. Each `insert` gives a handle
of its own, and the rule is: **a handle finds the element of its own `insert` whenever the present
state of the pool holds it, and never another one.** So after a restore

- an element that was there at the `save` is there again, as it was then, and its
  handles find it, also those kept outside `world` and also if it was removed after the `save`;
- the handle of an element inserted after the `save` finds nothing, unless a
  later `restore` brings back a state that holds that element.

D34 says that an old handle never becomes valid again. Here the handle of a
removed element does, together with the element itself. D35 confirms that exception.

If the old slots were simply copied back, a slot would give out the same
generation a second time: in the program above, `third` would be the same handle
as `second`, which would find the new enemy with the health 5. So each pool gets a
**lowest generation**, 1 at first. `restore` raises it above every generation the
pool has given out, and never lowers it; `insert` gives a slot at least that generation and otherwise
counts for each slot alone, as today. This takes one number for each pool, no more room
in the slots and one comparison in `insert`.

A random model of this rule (up to 6 slots, 80 steps, 20,000 runs, some with very few
generations) found no handle that breaks the rule in bold; with slots simply copied back, 19,595
of 20,000 runs had one that found another element. In 20,000 more runs the same steps after a restore gave
the same rows, and the k-th handle of the second play found what the k-th of the
first had found. A program can tell two plays apart only by keeping a handle from
the first one outside `world`, or by reaching the limit below in the second.

The limit: when the lowest generation reaches the last one, 4,294,967,295, no slot of the pool can
be used again, also an empty one, and `insert` stops the program as in a full pool. Each `restore` moves the
lowest generation just past the highest one given out since the last `restore`, in whatever slot,
and does not move it if nothing was inserted. With 60 inserts a second into the same slot, or 60 restores a second with one insert after each, the limit
is over two years away.

### What it costs

A state of the game (64 enemies, 128 shots) takes about 9.5 kB, 60 of them
570 kB. Copying one took 0.25 µs, one of 10,000 elements of 32 bytes 7 µs and one of
100,000 elements 53 µs (medians of 201, `memcpy` of that size on the reference machine).
A program without saves pays only for the comparison above; the workloads for
pools show whether it can be measured.

## Bytes from values

| Written as | Meaning |
| --- | --- |
| `append_bytes(mut list, v)` | Appends the bytes of `v` to a `List[u8]`; stops if they do not fit, as `append` does. `v` is only read, as for a `ref` parameter, so an array needs no `copy` |
| `read_bytes(data, mut at)` | Reads a value from a `ref []u8`, beginning at `at`; the type is the expected one, an `Option[T]`. `Some` moves `at` past it, `None` leaves it |

- **One value, one row of bytes.** Fields and elements in order, without padding,
  the lowest byte of a number first, `bool` as 0 or 1, every NaN as the same one: as records
  already do (27.4 of v0.1.0). A union, `Option` or `Result` is the number of its case in 4 bytes
  and then the payload of that case. Lanes and masks are their 4 or 8 numbers or `bool`s, and a `soa [N]T` is
  written element by element, as a `[N]T` is. So `Best` above has 12 bytes on every machine.
- **Reading checks everything**: too few bytes, a `bool` that is neither 0 nor 1, a
  case that does not exist or another NaN give `None`. What was read is always a
  valid value, whoever wrote the file.
- **No handles.** `T` is any value type without a handle at any depth; with one it is a compile error. Pool ids and generations mean
  something in one run only, and a file could otherwise make up a handle that
  finds a wrong element. A program that saves a pool to a file writes the rows, and for a
  handle the number of the row, which a `Map[Handle[Enemy], i64]` gives; a handle that is stale by
  then has no row, and the program decides what it writes.
- **The same version of the program.** The bytes do not say which type they are.
  A program puts a number of its own in front if it may change; functions that
  read older versions are level 3 and not part of this.

## Alternatives not taken

| Form | Alternative | Why not |
| --- | --- | --- |
| `Saves[World]` | Save each pool alone, the other fields by hand | The forgotten field of the trial stays possible |
| `Saves[World]` | A second `World` as the copy, `copy_world(mut old, world)` | It could be changed and read as a world, though its handles find nothing in it, as it has other pool ids |
| Numbered places | One state for each variable | Rewinding needs many, and managed types are not elements of arrays |
| Numbered places | Copy the whole arena | Lists and pools keep their length outside of it, in variables that a copy would miss |
| Generations go on | A new pool id at each restore, handles inside rewritten | Handles kept outside `world` would all be lost |
| `restore` stops on an empty place | It gives a `bool` | The program knows what it saved, as with an index |
| `read_bytes` gives an `Option` | A `Result`, as `runtime.md` first said | There is one answer, "not a `T`"; `ok_or` turns it into the program's own error |
| No handles in bytes | Write them, and check at reading | No check can tell whether a handle from a file means this element |

## Not in v0.2.0

Reading files of older versions (level 3); growing a pool; saving lists and maps
with the world; going on after a stop, which comes next and can use saves.

## The sample

The game of v0.1.0 goes on. Its script now also asks to rewind: the world goes back
up to 60 frames and is played again, and the checksums of the pictures show that it is the same
game. At the end the world is written into bytes, read into a new world and
played on. Some shots now follow an enemy; one whose enemy is gone flies straight on, and is
written without a target.
