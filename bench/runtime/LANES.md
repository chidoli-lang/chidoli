# The workloads `picture` and `lane_kinds`

Both measure the lanes of v0.5.0. The other workloads, the table with all of
them and what holds for each: [README.md](README.md).

`picture` measures v0.5.0 integer (`u32x8`) and `f64x4` lanes in `@noalloc` functions
over an arena-allocated `1,025 × 259` picture (`u32`) and `f64` slice in the
forms of Appendix N: (1) pasting a `19 × 16` ring sprite with clear color `0`
via `u32x8` mask and `select` (2,400 sprites/frame, positions depending on
`frame` and `bias`), (2) darkening the lower three quarters of the rows via
`>> 1 & 0x7f7f7f7f` (5 passes/frame), (3) summing the lowest bytes with
checked `u32x8` `+` that stops on overflow (4 passes/frame), (4) computing a
wrapping `u32x8` checksum in the manner of FNV-1a, one pixel per step in each
lane (3 passes/frame), and (5) computing `f64x4`
mean and spread (1 pass/frame). Before each pass of (3) and (4) one pixel is
changed, so that no pass can be left out. Row width (259), sprite width (19), and row
count (1,025) are not multiples of 8 or 4, so every part runs a scalar rest.
The per-frame repetitions (2,400, 5, 4, 3, 1) balance the five parts so each
takes roughly 14%–26% (at least a tenth) of Chidoli's frame time (~0.5 ms on
Apple M5, Darwin arm64, with Apple Clang 21.0.0).
The final `u64` checksum mixes the accumulated and final light sums, pixel
checksums, and the IEEE-754 bytes of the accumulated mean and spread.

`lane_kinds` measures `i32x8`, `u32x4` and `f64x8`, which `picture` does not
have, and with them checked `-`, division, `sqrt`, ordered comparisons,
`any_of`, `all_of` and `count_of`, in `@noalloc` functions
over arena-allocated slices of length `65,539` (not a multiple of 8 or 4, so
every part runs a scalar rest): (1) moving and clamping `i32x8` positions with
checked `-`, checked `+`, `<`, `>`, and `select` (14 passes/frame), (2) mixing
noise in `u32x4` with `wrapping_add`, `wrapping_sub`, `wrapping_mul`,
`wrapping_shl`, `^`, and `>>` (24 passes/frame), (3) normalizing 2D `f64x8`
vectors with `*`, `+`, `/`, `sqrt`, `>=`, and `select` (6 passes/frame), (4) counting hits in
a band with `f64x8` `>=`, `<=`, mask `&`, and `count_of` (13 passes/frame),
and (5) block-level early skip and fast-path updates on `i32x8` with `any_of`
and `all_of` (19 passes/frame; one third of blocks are cold so `any_of` is
`false`, one third are all-hot so `all_of` is `true`, and one third are mixed,
with at most one hot lane of eight, so `any_of` is `true` and `all_of` is `false`). Before each pass of every part,
one element whose index depends on `frame`, the pass, and `bias` is changed so
no pass can be elided or hoisted. The per-frame repetitions (14, 24, 6, 13, 19)
balance the five parts so each takes about 19%–22% (at least a tenth) of
Chidoli's frame time (~1.1 ms on Apple M5, Darwin arm64, with Apple Clang
21.0.0). The final `u64` checksum mixes the accumulated hit and block counts,
every element of `pos`, `noise`, and `zone`, and the IEEE-754 bytes of every
element of `dx` and `dy`.
