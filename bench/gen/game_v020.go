package gen

// AppendixHToJ returns the Appendices H to J game sample of v0.2.0 in canonical
// layout. The first file is the entry module (main.chi), followed by its
// sibling modules. It needs AppendixHToJLink, given with --link, to build.
func AppendixHToJ() []File {
	return []File{
		{Name: "main.chi", Src: []byte(appendixH02MainSource)},
		{Name: "level.chi", Src: []byte(appendixH02LevelSource)},
		{Name: "game.chi", Src: []byte(appendixH02GameSource)},
		{Name: "draw.chi", Src: []byte(appendixH02DrawSource)},
		{Name: "saved.chi", Src: []byte(appendixH02SavedSource)},
	}
}

// AppendixHToJLink returns the C file of v0.2.0 Appendix I (screen.c).
func AppendixHToJLink() []byte { return []byte(appendixH02LinkSource) }

const appendixH02LevelSource = `// The room: walls, floor and the places where enemies appear.
pub union Tile {
    Floor
    Wall
    Nest
}

pub union LevelError {
    UnknownByte(u8)
    WrongSize(i64)
}

pub struct Room {
    tiles: [room_width * room_height]Tile
}

pub let room_width: i64 = 20

pub let room_height: i64 = 12

pub let tile_size: f32 = 8.0

fn tile_of(b: u8) -> Result[Tile, LevelError] {
    if b == '.' {
        return Ok(Tile.Floor)
    }
    if b == '#' {
        return Ok(Tile.Wall)
    }
    if b == 'N' {
        return Ok(Tile.Nest)
    }
    return Err(LevelError.UnknownByte(b))
}

pub fn read(text: ref str, room: mut Room) -> Result[i64, LevelError] {
    if text.len != room.tiles.len {
        return Err(LevelError.WrongSize(text.len))
    }
    var nests: i64 = 0
    for i in 0..text.len {
        let tile = tile_of(text[i])?
        room.tiles[i] = tile
        match tile {
            Tile.Floor {}
            Tile.Wall {}
            Tile.Nest {
                nests += 1
            }
        }
    }
    return Ok(nests)
}

pub fn is_wall(room: ref Room, at: Vec2) -> bool {
    if at.x < 0.0 or at.y < 0.0 {
        return true
    }
    let column = i64(at.x / tile_size)
    let row = i64(at.y / tile_size)
    if column >= room_width or row >= room_height {
        return true
    }
    match room.tiles[row * room_width + column] {
        Tile.Floor {
            return false
        }
        Tile.Wall {
            return true
        }
        Tile.Nest {
            return false
        }
    }
}

// Whether a square around ` + "`at`" + ` touches a wall.
pub fn is_blocked(room: ref Room, at: Vec2, half: f32) -> bool {
    return is_wall(room, Vec2{x: at.x - half, y: at.y - half}) or
        is_wall(room, Vec2{x: at.x + half, y: at.y - half}) or
        is_wall(room, Vec2{x: at.x - half, y: at.y + half}) or
        is_wall(room, Vec2{x: at.x + half, y: at.y + half})
}
`

const appendixH02GameSource = `import level

pub union Mood {
    Wander(Vec2)
    Hunt
    Stunned(i64)
}

pub struct Player {
    at: Vec2
    facing: Vec2
    health: i64
    cooldown: i64
}

pub struct Enemy {
    at: Vec2
    mood: Mood
    health: i64
}

pub struct Shot {
    at: Vec2
    speed: Vec2
    life: i64
    target: Option[Handle[Enemy]]
}

pub struct World {
    player: Player
    enemies: Pool[Enemy]
    shots: Pool[Shot]
    random: u32
    score: i64
    frame: i64
}

pub struct Input {
    dx: i32
    dy: i32
    fire: i32
    back: i32
}

pub union Command {
    SpawnEnemy(Enemy)
    SpawnShot(Shot)
    RemoveEnemy(Handle[Enemy])
    RemoveShot(Handle[Shot])
    Hit(Handle[Enemy])
}

pub let max_enemies: i64 = 64

pub let max_shots: i64 = 128

pub let max_commands: i64 = 512

// The number of frames that one can go back.
pub let max_back: i64 = 60

let half: f32 = 3.0

// The next random number (xorshift).
fn next_random(state: mut u32) -> u32 {
    state = state ^ wrapping_shl(state, 13)
    state = state ^ (state >> 17)
    state = state ^ wrapping_shl(state, 5)
    return state
}

fn unit(v: Vec2) -> Vec2 {
    let length = sqrt(dot(v, v))
    if length == 0.0 {
        return v
    }
    return v / length
}

fn near(a: Vec2, b: Vec2, r: f32) -> bool {
    let d = a - b
    return dot(d, d) < r * r
}

// The nearest enemy that a shot from ` + "`at`" + ` can follow.
fn aim(enemies: ref Pool[Enemy], at: Vec2) -> Option[Handle[Enemy]] {
    var best: f32 = 40.0
    var target: Option[Handle[Enemy]] = None
    for i in 0..enemies.rows.len {
        if near(enemies.rows[i].at, at, best) {
            let d = enemies.rows[i].at - at
            best = sqrt(dot(d, d))
            target = Some(handle_at(enemies, i))
        }
    }
    return target
}

// Moves along each axis on its own, so that one slides along walls.
fn slide(room: ref level.Room, at: mut Vec2, step: Vec2) {
    let across = Vec2{x: at.x + step.x, y: at.y}
    if not level.is_blocked(room, across, half) {
        at = across
    }
    let along = Vec2{x: at.x, y: at.y + step.y}
    if not level.is_blocked(room, along, half) {
        at = along
    }
}

fn move_player(player: mut Player, enemies: ref Pool[Enemy], room: ref level.Room, input: Input, commands: mut List[Command]) {
    let wish = Vec2{x: f32(input.dx), y: f32(input.dy)}
    if input.dx != 0 or input.dy != 0 {
        player.facing = unit(wish)
        slide(room, mut player.at, player.facing * 1.5)
    }
    if player.cooldown > 0 {
        player.cooldown -= 1
    } else if input.fire != 0 {
        player.cooldown = 3
        append(mut commands, Command.SpawnShot(Shot{at: player.at, speed: player.facing * 3.0, life: 40, target: aim(enemies, player.at)}))
    }
}

fn think(enemy: mut Enemy, room: ref level.Room, player: Player, random: mut u32) {
    match enemy.mood {
        Mood.Wander(step) {
            slide(room, mut enemy.at, step)
            if near(enemy.at, player.at, 48.0) {
                enemy.mood = Mood.Hunt
            } else if next_random(mut random) % 32 == 0 {
                enemy.mood = Mood.Wander(Vec2{x: step.y, y: -step.x})
            }
        }
        Mood.Hunt {
            let step = unit(player.at - enemy.at) * 0.7
            slide(room, mut enemy.at, step)
        }
        Mood.Stunned(left) {
            if left == 0 {
                enemy.mood = Mood.Hunt
            } else {
                enemy.mood = Mood.Stunned(left - 1)
            }
        }
    }
}

fn move_enemies(world: mut World, room: ref level.Room) {
    let player = world.player
    for i in 0..world.enemies.rows.len {
        think(mut world.enemies.rows[i], room, player, mut world.random)
        if near(world.enemies.rows[i].at, player.at, 5.0) and world.frame % 10 == 0 and world.player.health > 0 {
            world.player.health -= 1
        }
    }
}

fn move_shots(world: mut World, room: ref level.Room, commands: mut List[Command]) {
    for i in 0..world.shots.rows.len {
        match world.shots.rows[i].target {
            Some(h) {
                match get(world.enemies, h) {
                    Some(enemy) {
                        world.shots.rows[i].speed = unit(enemy.at - world.shots.rows[i].at) * 3.0
                    }
                    None {}
                }
            }
            None {}
        }
        world.shots.rows[i].at += world.shots.rows[i].speed
        world.shots.rows[i].life -= 1
        let shot = world.shots.rows[i]
        var done = shot.life <= 0 or level.is_wall(room, shot.at)
        for e in 0..world.enemies.rows.len {
            if not done and near(world.enemies.rows[e].at, shot.at, 5.0) {
                append(mut commands, Command.Hit(handle_at(world.enemies, e)))
                done = true
            }
        }
        if done {
            append(mut commands, Command.RemoveShot(handle_at(world.shots, i)))
        }
    }
}

fn spawn(world: mut World, room: ref level.Room, commands: mut List[Command]) {
    if world.frame % 20 != 0 or world.enemies.rows.len >= 24 {
        return
    }
    for i in 0..room.tiles.len {
        match room.tiles[i] {
            level.Tile.Floor {}
            level.Tile.Wall {}
            level.Tile.Nest {
                let x = (f32(i % level.room_width) + 0.5) * level.tile_size
                let y = (f32(i / level.room_width) + 0.5) * level.tile_size
                let step: f32 = select(next_random(mut world.random) % 2 == 0, 0.5, -0.5)
                append(mut commands, Command.SpawnEnemy(Enemy{at: Vec2{x: x, y: y}, mood: Mood.Wander(Vec2{x: step, y: 0.0}), health: 2}))
            }
        }
    }
}

fn hit(world: mut World, h: Handle[Enemy]) {
    match get(world.enemies, h) {
        Some(found) {
            var enemy = found
            enemy.health -= 1
            enemy.mood = Mood.Stunned(8)
            if enemy.health <= 0 {
                let gone = remove(mut world.enemies, h)
                world.score += 10
            } else {
                let old = set(mut world.enemies, h, enemy)
            }
        }
        None {}
    }
}

fn apply(world: mut World, commands: ref List[Command]) {
    for i in 0..commands.len {
        match commands[i] {
            Command.SpawnEnemy(enemy) {
                let h = insert(mut world.enemies, enemy)
            }
            Command.SpawnShot(shot) {
                let h = insert(mut world.shots, shot)
            }
            Command.RemoveEnemy(h) {
                let gone = remove(mut world.enemies, h)
            }
            Command.RemoveShot(h) {
                let gone = remove(mut world.shots, h)
            }
            Command.Hit(h) {
                hit(mut world, h)
            }
        }
    }
}

@noalloc
pub fn update(world: mut World, room: ref level.Room, input: Input, commands: mut List[Command]) {
    clear(mut commands)
    move_player(mut world.player, world.enemies, room, input, mut commands)
    move_enemies(mut world, room)
    move_shots(mut world, room, mut commands)
    spawn(mut world, room, mut commands)
    apply(mut world, commands)
    world.frame += 1
}
`

const appendixH02DrawSource = `import game
import level

pub struct Rect {
    x: i32
    y: i32
    width: i32
    height: i32
    color: u32
}

pub resource Screen

extern "screen_open" fn open_screen(width: i32, height: i32) -> Option[Screen]

@noalloc
extern "screen_draw" fn draw_rects(screen: mut Screen, rects: ref []Rect)

@noalloc
extern "screen_text" fn draw_text(screen: mut Screen, text: ref []u8, x: i32, y: i32)

@noalloc
extern "screen_show" fn show(screen: mut Screen) -> u32

extern "screen_input" fn read_input(screen: mut Screen, now: i64, input: mut game.Input) -> i32

extern "screen_close" fn close_screen(screen: move Screen)

pub fn open(width: i32, height: i32) -> Option[Screen] {
    return open_screen(width, height)
}

pub fn close(screen: move Screen) {
    close_screen(move screen)
}

// Reads the input of a frame; false when the player leaves the game.
pub fn poll(screen: mut Screen, now: i64, input: mut game.Input) -> bool {
    return read_input(mut screen, now, mut input) != 0
}

fn append_text(out: mut List[u8], text: ref str) {
    for i in 0..text.len {
        append(mut out, text[i])
    }
}

// ` + "`rest`" + ` is never positive, because the smallest ` + "`i64`" + ` has no positive counterpart.
fn append_number(out: mut List[u8], number: i64) {
    var digits: [20]u8 = zeroed()
    var count: i64 = 0
    var rest = number
    if rest < 0 {
        append(mut out, '-')
    } else {
        rest = -rest
    }
    for {
        digits[count] = '0' + u8(-(rest % 10))
        count += 1
        rest = rest / 10
        if rest == 0 {
            break
        }
    }
    for i in 0..count {
        append(mut out, digits[count - 1 - i])
    }
}

fn square(at: Vec2, half: f32, color: u32) -> Rect {
    let size = i32(half * 2.0)
    return Rect{x: i32(at.x - half), y: i32(at.y - half), width: size, height: size, color: color}
}

fn enemy_color(mood: game.Mood) -> u32 {
    match mood {
        game.Mood.Wander(step) {
            return 0xc08040
        }
        game.Mood.Hunt {
            return 0xe04040
        }
        game.Mood.Stunned(left) {
            return 0xffffff
        }
    }
}

@noalloc
pub fn frame(screen: mut Screen, world: ref game.World, room: ref level.Room, rects: mut List[Rect], text: mut List[u8]) -> u32 {
    clear(mut rects)
    for i in 0..room.tiles.len {
        let x = i32(i % level.room_width) * 8
        let y = i32(i / level.room_width) * 8
        match room.tiles[i] {
            level.Tile.Floor {
                append(mut rects, Rect{x: x, y: y, width: 8, height: 8, color: 0x202028})
            }
            level.Tile.Wall {
                append(mut rects, Rect{x: x, y: y, width: 8, height: 8, color: 0x606070})
            }
            level.Tile.Nest {
                append(mut rects, Rect{x: x, y: y, width: 8, height: 8, color: 0x402020})
            }
        }
    }
    for i in 0..world.enemies.rows.len {
        append(mut rects, square(world.enemies.rows[i].at, 3.0, enemy_color(world.enemies.rows[i].mood)))
    }
    for i in 0..world.shots.rows.len {
        append(mut rects, square(world.shots.rows[i].at, 1.0, 0xffff80))
    }
    append(mut rects, square(world.player.at, 3.0, 0x40c0ff))
    draw_rects(mut screen, rects)
    clear(mut text)
    append_text(mut text, "SCORE ")
    append_number(mut text, world.score)
    append_text(mut text, "  LIFE ")
    append_number(mut text, world.player.health)
    draw_text(mut screen, text, 2, 2)
    return show(mut screen)
}
`

const appendixH02SavedSource = `import game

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

// Fills a new world, and gives the number of bytes read; ` + "`None`" + ` if they do not have the form of a world.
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
`

const appendixH02MainSource = `import draw
import game
import level
import saved

// The pictures of the frames so far, and how many came again after going back.
struct Count {
    again: i64
    same: i64
}

// Plays until the player leaves or has no health, and goes back when the input asks for it.
// ` + "`kept`" + ` counts the frames that it can go back; a wish for more changes nothing.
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
`

const appendixH02LinkSource = `#ifndef CHIDOLI_HEADER
#define CHIDOLI_HEADER
#include <stdbool.h>
#include <stdint.h>
struct draw_Screen;
struct draw_Rect {
    int32_t x;
    int32_t y;
    int32_t width;
    int32_t height;
    uint32_t color;
};
struct game_Input {
    int32_t dx;
    int32_t dy;
    int32_t fire;
    int32_t back;
};
struct draw_Screen *screen_open(int32_t width, int32_t height);
void screen_draw(struct draw_Screen *screen, const struct draw_Rect *rects, int64_t rects_len_);
void screen_text(struct draw_Screen *screen, const uint8_t *text, int64_t text_len_, int32_t x, int32_t y);
uint32_t screen_show(struct draw_Screen *screen);
int32_t screen_input(struct draw_Screen *screen, int64_t now, struct game_Input *input);
void screen_close(struct draw_Screen *screen);
#endif

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

// Draws into memory. Every tenth picture goes to a file if CHIDOLI_FRAMES names a directory.
struct draw_Screen { int32_t width, height, frame, saved, backs, left; uint32_t *pixels; };

struct draw_Screen *screen_open(int32_t width, int32_t height) {
    if (width <= 0 || height <= 0 || width > INT32_MAX / height) return NULL;
    struct draw_Screen *s = malloc(sizeof *s);
    if (!s) return NULL;
    s->width = width; s->height = height; s->frame = 0; s->saved = 0; s->backs = 0; s->left = 0;
    s->pixels = calloc((size_t)width * (size_t)height, 4);
    if (!s->pixels) { free(s); return NULL; }
    return s;
}
static void put(struct draw_Screen *s, int64_t x, int64_t y, uint32_t c) {
    if (x >= 0 && y >= 0 && x < s->width && y < s->height) s->pixels[y * s->width + x] = c;
}
void screen_draw(struct draw_Screen *s, const struct draw_Rect *r, int64_t n) {
    for (int64_t i = 0; i < n; i++)
        for (int32_t y = 0; y < r[i].height; y++)
            for (int32_t x = 0; x < r[i].width; x++) put(s, (int64_t)r[i].x + x, (int64_t)r[i].y + y, r[i].color);
}
// 3 by 5 dots for each letter; a row is three bits.
static uint16_t glyph(uint8_t c) {
    static const uint16_t digits[10] = {075557, 026227, 071747, 071717, 055711, 074717, 074757, 071111, 075757, 075717};
    if (c >= '0' && c <= '9') return digits[c - '0'];
    switch (c) {
    case 'S': return 074717; case 'C': return 074447; case 'O': return 075557; case 'R': return 076565;
    case 'E': return 074747; case 'L': return 044447; case 'I': return 072227; case 'F': return 074744;
    default: return 0;
    }
}
void screen_text(struct draw_Screen *s, const uint8_t *t, int64_t n, int32_t x, int32_t y) {
    for (int64_t i = 0; i < n && x + i * 4 < s->width; i++)
        for (int b = 0; b < 15; b++)
            if (glyph(t[i]) >> (14 - b) & 1) put(s, x + i * 4 + b % 3, (int64_t)y + b / 3, 0xffffff);
}
uint32_t screen_show(struct draw_Screen *s) {
    uint32_t h = 2166136261u;
    for (int32_t i = 0; i < s->width * s->height; i++) h = (h ^ s->pixels[i]) * 16777619u;
    s->frame++;
    return h;
}
// Writes the last picture if it is a tenth one. A file takes memory, which the drawing functions promise not to do, so this waits for the next input.
static void save(struct draw_Screen *s) {
    const char *dir = getenv("CHIDOLI_FRAMES");
    if (!dir || !*dir || s->saved == s->frame || (s->frame - 1) % 10 != 0) return;
    s->saved = s->frame;
    char name[512];
    int n = snprintf(name, sizeof name, "%s/%04d.ppm", dir, (int)(s->frame - 1));
    if (n < 0 || (size_t)n >= sizeof name) return;
    FILE *f = fopen(name, "wb");
    if (!f) return;
    fprintf(f, "P6 %d %d 255\n", (int)s->width, (int)s->height);
    for (int32_t i = 0; i < s->width * s->height; i++) {
        uint32_t p = s->pixels[i];
        fputc(p >> 16 & 255, f); fputc(p >> 8 & 255, f); fputc(p & 255, f);
    }
    fclose(f);
}
// A script instead of a keyboard. It goes back twice, by 60 and by 25 frames, and leaves the game once, at frame 277.
int32_t screen_input(struct draw_Screen *s, int64_t frame, struct game_Input *in) {
    static const int8_t d[8][2] = {{1, 0}, {0, 1}, {-1, 0}, {-1, 0}, {0, -1}, {1, -1}, {1, 0}, {0, 1}};
    save(s);
    if (frame < 0 || frame >= 1200) return 0;
    if (frame == 277 && !s->left) { s->left = 1; return 0; }
    in->dx = d[frame / 15 % 8][0]; in->dy = d[frame / 15 % 8][1]; in->fire = 1; in->back = 0;
    if ((frame == 150 && s->backs == 0) || (frame == 200 && s->backs == 1)) { in->back = s->backs == 0 ? 60 : 25; s->backs++; }
    return 1;
}
void screen_close(struct draw_Screen *s) { save(s); free(s->pixels); free(s); }
`
