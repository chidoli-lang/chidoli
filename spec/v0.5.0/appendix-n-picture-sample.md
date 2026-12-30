# Appendix N. Picture sample

The v0.5.0 sample. It must compile and run, and `chidoli fmt --check` must accept it. Five rings are pasted into a small picture of 64 by 32 pixels, each a `u32` with a byte for red, green and blue; the color 0 is clear. Then the lower rows get half as bright. The program adds up
the lowest bytes, makes a checksum that is meant to wrap, and takes the mean and the spread of the lowest bytes as `f64`. Each of these is written once for one number at a time and once with lanes (28), in two pictures.

- Both versions give the same results here, also the sums of `f64`: every number added is a multiple of 1/4096 and every partial sum is less than 2^28, so each addition is exact in any order (36.1).
- Every function but `main` takes no memory.
- It prints `158880` twice, `3978275672` twice, `77.578125` twice, `4004.259521484375` twice and `true`.

```text
let width = 64
let height = 32
let side = 16
let blank: u32 = 0
let low_bits: u32 = 0x7f7f7f7f

// Puts the sprite, `side` by `side`, into the picture with its corner at
// (x, y). Where the sprite is clear, the picture stays.
@noalloc
fn paste(picture: mut []u32, sprite: ref []u32, x: i64, y: i64) {
    for row in 0..side {
        let to = (y + row) * width + x
        for i in 0..side {
            let over = sprite[row * side + i]
            if over != blank {
                picture[to + i] = over
            }
        }
    }
}

// The same, eight pixels at once. `side` is a multiple of 8.
@noalloc
fn paste8(picture: mut []u32, sprite: ref []u32, x: i64, y: i64) {
    let none: u32x8 = filled(blank)
    for row in 0..side {
        let to = (y + row) * width + x
        for b in 0..side / 8 {
            let under = load8(picture, to + b * 8)
            let over = load8(sprite, row * side + b * 8)
            store8(mut picture, to + b * 8, select(over == none, under, over))
        }
    }
}

// Halves the four bytes of each pixel from the row `top` on. The mask takes
// away the bit that the shift moves from one byte into the next.
@noalloc
fn shade(picture: mut []u32, top: i64) {
    for i in top * width..picture.len {
        picture[i] = picture[i] >> 1 & low_bits
    }
}

@noalloc
fn shade8(picture: mut []u32, top: i64) {
    let mask: u32x8 = filled(low_bits)
    for b in top * width / 8..picture.len / 8 {
        let v = load8(picture, b * 8)
        store8(mut picture, b * 8, v >> 1 & mask)
    }
}

// The sum of the lowest bytes. It stops if the sum does not fit.
@noalloc
fn light(picture: ref []u32) -> u32 {
    var sum: u32 = 0
    for i in 0..picture.len {
        sum += picture[i] & 255
    }
    return sum
}

@noalloc
fn light8(picture: ref []u32) -> u32 {
    let byte: u32x8 = filled(255)
    var sums: u32x8 = zeroed()
    for b in 0..picture.len / 8 {
        sums += load8(picture, b * 8) & byte
    }
    var sum: u32 = 0
    for k in 0..8 {
        sum += sums[k]
    }
    return sum
}

// Eight numbers go through the picture side by side, so that both versions
// mix the pixels in the same way. Each step is meant to wrap.
@noalloc
fn checksum(picture: ref []u32) -> u32 {
    var mixed: [8]u32 = filled(2166136261)
    for i in 0..picture.len {
        mixed[i % 8] = wrapping_mul(mixed[i % 8] ^ picture[i], 16777619)
    }
    var sum: u32 = 0
    for k in 0..8 {
        sum = wrapping_mul(sum ^ mixed[k], 16777619)
    }
    return sum
}

@noalloc
fn checksum8(picture: ref []u32) -> u32 {
    let factor: u32x8 = filled(16777619)
    var mixed: u32x8 = filled(2166136261)
    for b in 0..picture.len / 8 {
        mixed = wrapping_mul(mixed ^ load8(picture, b * 8), factor)
    }
    var sum: u32 = 0
    for k in 0..8 {
        sum = wrapping_mul(sum ^ mixed[k], 16777619)
    }
    return sum
}

// The mean of the numbers.
@noalloc
fn mean(xs: ref []f64) -> f64 {
    var sum = 0.0
    for i in 0..xs.len {
        sum += xs[i]
    }
    return sum / f64(xs.len)
}

@noalloc
fn mean4(xs: ref []f64) -> f64 {
    var sums: f64x4 = zeroed()
    for b in 0..xs.len / 4 {
        sums += load4(xs, b * 4)
    }
    return (sums[0] + sums[1] + sums[2] + sums[3]) / f64(xs.len)
}

// The mean of the squares of the distances from `middle`.
@noalloc
fn spread(xs: ref []f64, middle: f64) -> f64 {
    var sum = 0.0
    for i in 0..xs.len {
        let d = xs[i] - middle
        sum += d * d
    }
    return sum / f64(xs.len)
}

@noalloc
fn spread4(xs: ref []f64, middle: f64) -> f64 {
    let middles: f64x4 = filled(middle)
    var sums: f64x4 = zeroed()
    for b in 0..xs.len / 4 {
        let d = load4(xs, b * 4) - middles
        sums += d * d
    }
    return (sums[0] + sums[1] + sums[2] + sums[3]) / f64(xs.len)
}

// A ring of one color. Around it and in its middle the sprite is clear.
@noalloc
fn draw_ring(sprite: mut []u32, color: u32) {
    for i in 0..sprite.len {
        let x = i % side * 2 - (side - 1)
        let y = i / side * 2 - (side - 1)
        let far = x * x + y * y
        sprite[i] = select(far > 60 and far < 230, color, blank)
    }
}

fn main() {
    var sprite: [side * side]u32 = zeroed()
    draw_ring(mut sprite, 0x4080c0)
    arena storage(65536) {
        var a: []u32 = alloc_filled(mut storage, width * height, 0x102030)
        var b: []u32 = alloc_filled(mut storage, width * height, 0x102030)
        for n in 0..5 {
            paste(mut a, sprite, n * 11 + 1, n * 4)
            paste8(mut b, sprite, n * 11 + 1, n * 4)
        }
        shade(mut a, 24)
        shade8(mut b, 24)
        print(light(a))
        print(light8(b))
        print(checksum(a))
        print(checksum8(b))
        var xs: []f64 = alloc_zeroed(mut storage, a.len)
        for i in 0..a.len {
            xs[i] = f64(a[i] & 255)
        }
        let middle = mean(xs)
        print(middle)
        print(mean4(xs))
        print(spread(xs, middle))
        print(spread4(xs, middle))
        var same = true
        for i in 0..a.len {
            same = same and a[i] == b[i]
        }
        print(same)
    }
}
```
