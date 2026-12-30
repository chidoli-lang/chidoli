# Appendix L. Game on the screen

The v0.4.0 sample: the game of [Appendix H](appendix-h-game-sample.md) as a library, and two C programs that own the loop and call it for each frame (35). `level.chi` and `game.chi` are those of Appendix H, unchanged; `play.chi`, `play.h` and
`test.c` stand here, and `window.c` in [Appendix M](appendix-m-screen-sample-window.md), all in one directory. `chidoli fmt --check` must accept `play.chi`. Going back and saving (Appendix J) are not part of it, so `back` in the input is always 0.

- `play_open` opens the world in a block. `play_step` plays one frame, writes the rectangles to draw into an array of the C program and gives their number; `fault` makes it stop on purpose, after the update.
- C cannot keep the room, since its tiles are a union (27.1), and the world of Appendix H has no place for it. So each step reads it from its text.
- Both C programs call from a thread with at least 1 MiB of the stack free, besides what signal handlers need, and with the floating-point environment of 35.9.
- A stop closes the world. The C program goes on, and opens a new world in the same block.

**Without a window.** `chidoli build play.chi` makes a program whose `main` plays 1,200 frames with a fixed input, so that the compiler and the interpreter can be compared. It prints `1200` (the frames), `960` (the score), `11` (the health), `24` (the enemies) and `3664240265`, a number made from all rectangles of all frames.
`chidoli build --library play.chi` makes `play.o`. A C compiler must compile `test.c` with it and `-lm`. That program prints the same five lines from the same input, and then `301` (the stop), `1` (status and result are as before it), `-7` (the world is closed), `0` (a new one is open), `0` and `1` (its first frame).
It ends with exit code 0, and writes a line that begins with `stop[R0301] play.chi:107:5: ` to standard error.

`play.chi`:

```text
import game
import level

pub struct Rect {
    x: i32
    y: i32
    width: i32
    height: i32
    color: u32
}

pub struct Status {
    frame: i64
    score: i64
    health: i64
    enemies: i64
}

// 240 tiles, 64 enemies, 128 shots and the player.
let max_rects: i64 = 433

fn read_room(room: mut level.Room) {
    match level.read("#####################..................##.N..............N.##..................##....####..####....##....#........#....##....#........#....##....####..####....##..................##.N..............N.##..................#####################", mut room) {
        Ok(nests) {
            assert(nests == 4)
        }
        Err(error) {
            assert(false)
        }
    }
}

fn first_player() -> game.Player {
    return game.Player{at: Vec2{x: 80.0, y: 48.0}, facing: Vec2{x: 1.0, y: 0.0}, health: 20, cooldown: 0}
}

fn square(at: Vec2, half: f32, color: u32) -> Rect {
    let size = i32(half * 2.0)
    return Rect{x: i32(at.x - half), y: i32(at.y - half), width: size, height: size, color: color}
}

fn enemy_color(mood: game.Mood) -> u32 {
    match mood {
        game.Mood.Wander(goal) {
            return 0x40c040
        }
        game.Mood.Hunt {
            return 0xe04040
        }
        game.Mood.Stunned(left) {
            return 0x8080ff
        }
    }
}

fn draw(world: ref game.World, room: ref level.Room, rects: mut []Rect) -> i64 {
    for i in 0..room.tiles.len {
        let x = i32(i % level.room_width) * 8
        let y = i32(i / level.room_width) * 8
        var color: u32 = 0x202028
        match room.tiles[i] {
            level.Tile.Floor {}
            level.Tile.Wall {
                color = 0x606070
            }
            level.Tile.Nest {
                color = 0x402020
            }
        }
        rects[i] = Rect{x: x, y: y, width: 8, height: 8, color: color}
    }
    var count = room.tiles.len
    for i in 0..world.enemies.rows.len {
        rects[count] = square(world.enemies.rows[i].at, 3.0, enemy_color(world.enemies.rows[i].mood))
        count += 1
    }
    for i in 0..world.shots.rows.len {
        rects[count] = square(world.shots.rows[i].at, 1.0, 0xffff80)
        count += 1
    }
    rects[count] = square(world.player.at, 3.0, 0x40c0ff)
    return count + 1
}

export "play_start"

export "play_open" fn open(storage: mut Arena) -> game.World {
    return game.World{
        player: first_player(),
        enemies: alloc_pool(mut storage, game.max_enemies),
        shots: alloc_pool(mut storage, game.max_shots),
        random: 2463534242,
        score: 0,
        frame: 0,
    }
}

// Plays one frame, writes what is to be drawn and gives the number of rectangles.
// `fault` stops on purpose, after the update.
export "play_step" fn step(world: mut game.World, input: ref game.Input, fault: bool, rects: mut []Rect, status: mut Status) -> i64 {
    var room: level.Room = zeroed()
    read_room(mut room)
    arena storage(65536) {
        var commands: List[game.Command] = alloc_list(mut storage, game.max_commands)
        game.update(mut world, room, input, mut commands)
    }
    assert(not fault)
    status = Status{frame: world.frame, score: world.score, health: world.player.health, enemies: world.enemies.rows.len}
    return draw(world, room, mut rects)
}

// The same play as in `test.c`, for the comparison with the interpreter.
fn main() {
    let dx: [8]i32 = [1, 0, -1, -1, 0, 1, 1, 0]
    let dy: [8]i32 = [0, 1, 0, 0, -1, -1, 0, 1]
    arena storage(131072) {
        var world = game.World{
            player: first_player(),
            enemies: alloc_pool(mut storage, game.max_enemies),
            shots: alloc_pool(mut storage, game.max_shots),
            random: 2463534242,
            score: 0,
            frame: 0,
        }
        var rects: []Rect = alloc_zeroed(mut storage, max_rects)
        var status: Status = zeroed()
        var sum: u32 = 2166136261
        for frame in 0..1200 {
            let turn = frame / 15 % 8
            let input = game.Input{dx: dx[turn], dy: dy[turn], fire: 1, back: 0}
            let count = step(mut world, input, false, mut rects, mut status)
            for i in 0..count {
                let r = rects[i]
                sum = wrapping_mul(sum ^ u32(r.x), 16777619)
                sum = wrapping_mul(sum ^ u32(r.y), 16777619)
                sum = wrapping_mul(sum ^ u32(r.width), 16777619)
                sum = wrapping_mul(sum ^ u32(r.height), 16777619)
                sum = wrapping_mul(sum ^ r.color, 16777619)
            }
        }
        print(status.frame)
        print(status.score)
        print(status.health)
        print(status.enemies)
        print(sum)
    }
}
```

`play.h` is the text that `chidoli check --c-header play.chi` writes:

```c
#ifndef CHIDOLI_HEADER_play_start
#define CHIDOLI_HEADER_play_start
#include <stdbool.h>
#include <stdint.h>
struct game_World;
struct game_Input {
    int32_t dx;
    int32_t dy;
    int32_t fire;
    int32_t back;
};
struct Rect {
    int32_t x;
    int32_t y;
    int32_t width;
    int32_t height;
    uint32_t color;
};
struct Status {
    int64_t frame;
    int64_t score;
    int64_t health;
    int64_t enemies;
};
int32_t play_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t play_open(void *storage, int64_t storage_len_, struct game_World **result_);
int32_t play_step(struct game_World *world, const struct game_Input *input, bool fault, struct Rect *rects, int64_t rects_len_, struct Status *status, int64_t *result_);
#endif
```

`test.c`:

```c
// Plays without a window, and prints what `main` of play.chi prints, then what the calls around a stop give.
#include "play.h"
#include <stdio.h>
#include <stdlib.h>

enum { WORK = 65536, BLOCK = 65536, RECTS = 433 };

int main(void) {
    static const int8_t d[8][2] = {{1, 0}, {0, 1}, {-1, 0}, {-1, 0}, {0, -1}, {1, -1}, {1, 0}, {0, 1}};
    static struct Rect rects[RECTS];
    struct Status status = {0};
    struct game_World *world = NULL;
    int64_t count = 0;
    void *work = malloc(WORK), *block = malloc(BLOCK);
    if (!work || !block) return 1;
    if (play_start(work, WORK, 1 << 20) || play_open(block, BLOCK, &world)) return 1;

    uint32_t sum = 2166136261u;
    for (int frame = 0; frame < 1200; frame++) {
        struct game_Input input = {d[frame / 15 % 8][0], d[frame / 15 % 8][1], 1, 0};
        int32_t code = play_step(world, &input, false, rects, RECTS, &status, &count);
        if (code) { printf("step failed %d\n", (int)code); return 1; }
        for (int64_t i = 0; i < count; i++) {
            const uint32_t part[5] = {(uint32_t)rects[i].x, (uint32_t)rects[i].y, (uint32_t)rects[i].width, (uint32_t)rects[i].height, rects[i].color};
            for (int k = 0; k < 5; k++) sum = (sum ^ part[k]) * 16777619u;
        }
    }
    printf("%lld\n%lld\n%lld\n%lld\n%lu\n", (long long)status.frame, (long long)status.score, (long long)status.health, (long long)status.enemies, (unsigned long)sum);

    // A stop closes the world. The status and the result stay as they were, and the block can be opened again.
    const struct game_Input still = {0, 0, 0, 0};
    const struct Status old = status;
    const int64_t before = count;
    printf("%d\n", (int)play_step(world, &still, true, rects, RECTS, &status, &count));
    printf("%d\n", status.frame == old.frame && status.score == old.score && status.health == old.health && status.enemies == old.enemies && count == before);
    printf("%d\n", (int)play_step(world, &still, false, rects, RECTS, &status, &count));
    world = NULL;
    int32_t code = play_open(block, BLOCK, &world);
    printf("%d\n", (int)code);
    if (code) return 1;
    code = play_step(world, &still, false, rects, RECTS, &status, &count);
    printf("%d\n", (int)code);
    if (code) return 1;
    printf("%lld\n", (long long)status.frame);
    free(block);
    free(work);
    return 0;
}
```
