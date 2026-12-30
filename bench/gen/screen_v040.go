package gen

// AppendixL returns the Appendix L game-on-the-screen library sample of v0.4.0
// in canonical layout. The first file is the entry module (play.chi), followed
// by the sibling modules from Appendix H (level.chi and game.chi).
func AppendixL() []File {
	return []File{
		{Name: "play.chi", Src: []byte(appendixLPlaySource)},
		{Name: "level.chi", Src: []byte(appendixH02LevelSource)},
		{Name: "game.chi", Src: []byte(appendixH02GameSource)},
	}
}

const appendixLPlaySource = `import game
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
// ` + "`fault`" + ` stops on purpose, after the update.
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

// The same play as in ` + "`test.c`" + `, for the comparison with the interpreter.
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
`
