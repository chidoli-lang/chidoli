# Appendix J. Game sample: going back and saving

The last two files of the program of [Appendix H](appendix-h-game-sample.md). A handle has no bytes, so `saved.chi` writes for the target of a shot the row of the enemy, and looks up its new handle after reading. A target that is gone has
no row and is written as -1. Bytes with a wrong version, a negative frame, or a number of rows or a target that cannot be are refused; that the values make sense for the game is not checked.
Going back further than the kept frames reach changes nothing.

`saved.chi`:

```text
import game

// What stands before the enemies and the shots.
struct Header {
    version: i64
    player: game.Player
    random: u32
    score: i64
    frame: i64
    enemies: i64
    shots: i64
}

// A shot with the row of its enemy instead of the handle, or -1.
struct SavedShot {
    at: Vec2
    speed: Vec2
    life: i64
    target: i64
}

let version: i64 = 1

fn row_of(rows: ref Map[Handle[game.Enemy], i64], target: Option[Handle[game.Enemy]]) -> i64 {
    match target {
        Some(h) {
            match get(rows, h) {
                Some(row) {
                    return row
                }
                None {
                    return -1
                }
            }
        }
        None {
            return -1
        }
    }
}

pub fn write(world: ref game.World, rows: mut Map[Handle[game.Enemy], i64], out: mut List[u8]) {
    clear(mut out)
    clear(mut rows)
    let header = Header{
        version: version,
        player: world.player,
        random: world.random,
        score: world.score,
        frame: world.frame,
        enemies: world.enemies.rows.len,
        shots: world.shots.rows.len,
    }
    append_bytes(mut out, header)
    for i in 0..world.enemies.rows.len {
        append_bytes(mut out, world.enemies.rows[i])
        let old = put(mut rows, handle_at(world.enemies, i), i)
    }
    for i in 0..world.shots.rows.len {
        let shot = world.shots.rows[i]
        let target = row_of(rows, shot.target)
        append_bytes(mut out, SavedShot{at: shot.at, speed: shot.speed, life: shot.life, target: target})
    }
}

// Fills a new world, and gives the number of bytes read; `None` if they do not have the form of a world.
pub fn read(world: mut game.World, data: ref []u8) -> Option[i64] {
    var at: i64 = 0
    let first: Option[Header] = read_bytes(data, mut at)
    let header = first?
    if header.version != version or header.frame < 0 {
        return None
    }
    if header.enemies < 0 or header.enemies > game.max_enemies or header.shots < 0 or header.shots > game.max_shots {
        return None
    }
    for i in 0..header.enemies {
        let enemy: Option[game.Enemy] = read_bytes(data, mut at)
        let h = insert(mut world.enemies, enemy?)
    }
    for i in 0..header.shots {
        let next: Option[SavedShot] = read_bytes(data, mut at)
        let shot = next?
        if shot.target < -1 or shot.target >= world.enemies.rows.len {
            return None
        }
        var target: Option[Handle[game.Enemy]] = None
        if shot.target >= 0 {
            target = Some(handle_at(world.enemies, shot.target))
        }
        let h = insert(mut world.shots, game.Shot{at: shot.at, speed: shot.speed, life: shot.life, target: target})
    }
    if at != data.len {
        return None
    }
    world.player = header.player
    world.random = header.random
    world.score = header.score
    world.frame = header.frame
    return Some(at)
}
```

`main.chi`:

```text
import draw
import game
import level
import saved

// The pictures of the frames so far, and how many came again after going back.
struct Count {
    again: i64
    same: i64
}

// Plays until the player leaves or has no health, and goes back when the input asks for it.
// `kept` counts the frames that it can go back; a wish for more changes nothing.
fn play(screen: mut draw.Screen, room: ref level.Room, world: mut game.World, pictures: mut List[u32], count: mut Count) {
    arena storage(1048576) {
        var saves: Saves[game.World] = alloc_saves(mut storage, world, game.max_back)
        var commands: List[game.Command] = alloc_list(mut storage, game.max_commands)
        var rects: List[draw.Rect] = alloc_list(mut storage, 1024)
        var text: List[u8] = alloc_list(mut storage, 64)
        var input: game.Input = zeroed()
        var kept: i64 = 0
        for world.player.health > 0 and draw.poll(mut screen, world.frame, mut input) {
            if input.back > 0 {
                let back = i64(input.back)
                if back <= kept {
                    let place = (world.frame - back) % game.max_back
                    restore(mut world, saves, place)
                    kept -= back
                }
            } else {
                save(mut saves, world.frame % game.max_back, world)
                if kept < game.max_back {
                    kept += 1
                }
                let frame = world.frame
                game.update(mut world, room, input, mut commands)
                let picture = draw.frame(mut screen, world, room, mut rects, mut text)
                if frame == pictures.len {
                    append(mut pictures, picture)
                } else {
                    count.again += 1
                    count.same += select(pictures[frame] == picture, 1, 0)
                }
            }
        }
    }
}

fn run(screen: mut draw.Screen, room: ref level.Room) {
    arena storage(65536) {
        var world = game.World{
            player: game.Player{at: Vec2{x: 80.0, y: 48.0}, facing: Vec2{x: 1.0, y: 0.0}, health: 20, cooldown: 0},
            enemies: alloc_pool(mut storage, game.max_enemies),
            shots: alloc_pool(mut storage, game.max_shots),
            random: 2463534242,
            score: 0,
            frame: 0,
        }
        var pictures: List[u32] = alloc_list(mut storage, 1200)
        var count = Count{again: 0, same: 0}
        play(mut screen, room, mut world, mut pictures, mut count)
        print(world.frame)
        print(count.again)
        print(count.same)

        var rows: Map[Handle[game.Enemy], i64] = alloc_map(mut storage, game.max_enemies)
        var data: List[u8] = alloc_list(mut storage, 16384)
        saved.write(world, mut rows, mut data)
        var loaded = game.World{
            player: zeroed(),
            enemies: alloc_pool(mut storage, game.max_enemies),
            shots: alloc_pool(mut storage, game.max_shots),
            random: 0,
            score: 0,
            frame: 0,
        }
        match saved.read(mut loaded, data) {
            Some(size) {
                print(size)
            }
            None {
                print("damaged")
                return
            }
        }
        play(mut screen, room, mut loaded, mut pictures, mut count)
        print(loaded.frame)
        print(loaded.score)
        print(loaded.player.health)
        print(loaded.enemies.rows.len)
        var sum: u32 = 0
        for i in 0..pictures.len {
            sum = wrapping_mul(sum, 16777619) ^ pictures[i]
        }
        print(sum)
    }
}

fn main() {
    var room: level.Room = zeroed()
    match level.read("#####################..................##.N..............N.##..................##....####..####....##....#........#....##....#........#....##....####..####....##..................##.N..............N.##..................#####################", mut room) {
        Ok(nests) {
            print(nests)
        }
        Err(error) {
            match error {
                level.LevelError.UnknownByte(b) {
                    print(b)
                }
                level.LevelError.WrongSize(size) {
                    print(size)
                }
            }
            return
        }
    }
    match draw.open(160, 96) {
        Some(opened) {
            var screen = move opened
            defer draw.close(move screen)
            run(mut screen, room)
        }
        None {
            print("no screen")
        }
    }
}
```
