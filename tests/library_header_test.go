package tests

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// needsLibraryHeader skips header tests while the compiler is still one of
// v0.3.0 and `check --c-header` runs without an error but its header lacks the
// start line's name (35.5). Any failure, time limit, or missing name from
// v0.4.0 on fails the test.
func needsLibraryHeader(t *testing.T, r testRunner) {
	t.Helper()
	dir := t.TempDir()
	const probe = `export "probe_start"

export "probe_f" fn f() {}
`
	writeCLIFile(t, filepath.Join(dir, "probe.chi"), probe)
	res := r.execCmd(dir, r.bin, "check", "--c-header", "probe.chi")
	if err := r.checkExecOK(res, 0, "check --c-header", nil); err != nil {
		t.Fatalf("library header probe failed: %v", err)
	}
	if res.stderr != "" {
		t.Fatalf("library header probe wrote stderr: %q", res.stderr)
	}
	if !strings.Contains(res.stdout, "probe_start") {
		if v := compilerVersion(t); v == "v0.3.0" {
			t.Skipf("compiler (%s) `check --c-header` does not emit exports yet", v)
		}
		t.Fatalf("library header probe stdout missing probe_start:\n%s", res.stdout)
	}
}

type libraryHeaderCase struct {
	name string
	src  string
	want string
}

var libraryHeaderCases = []libraryHeaderCase{
	{
		// Rules 35.5, 35.3: the example of 35.5 word for word.
		name: "section_35_5_example",
		src: `struct Shot {
    at: Vec2
    speed: Vec2
}

struct World {
    shots: Pool[Shot]
    frame: i64
}

export "game_start"

export "game_open" fn open(storage: mut Arena, shots: i64) -> World {
    return World{shots: alloc_pool(mut storage, shots), frame: 0}
}

export "game_step" fn step(world: mut World, fire: bool) -> i64 {
    world.frame += 1
    if fire {
        let h = insert(mut world.shots, Shot{at: Vec2{x: 0.0, y: 0.0}, speed: Vec2{x: 1.0, y: 0.5}})
    }
    for i in 0..world.shots.rows.len {
        world.shots.rows[i].at += world.shots.rows[i].speed
    }
    return world.shots.rows.len
}
`,
		want: `#ifndef CHIDOLI_HEADER_game_start
#define CHIDOLI_HEADER_game_start
#include <stdbool.h>
#include <stdint.h>
struct World;
int32_t game_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t game_open(void *storage, int64_t storage_len_, int64_t shots, struct World **result_);
int32_t game_step(struct World *world, bool fire, int64_t *result_);
#endif
`,
	},
	{
		// Rules 35.5, 35.2, 35.3, 27.2, 27.6: every type of 35.2 in every
		// position, worlds, blocks, results, C-reserved names and no-parameter
		// functions.
		name: "all_types_35_2_worlds_blocks_results",
		src: `type Meters = distinct f32

struct Inner {
    tag: u8
    vals: [2]i16
}

struct Outer {
    inner: Inner
    int: [2][3]f32
    dist: Meters
}

struct EOF {
    items: Pool[i64]
}

export "all_start"

export "all_noop" fn noop() {}

export "all_no_params_res" fn no_params_res() -> i64 {
    return 1
}

export "all_open" fn open(long: mut Arena, cap: i64) -> EOF {
    return EOF{items: alloc_pool(mut long, cap)}
}

export "all_prims" fn prims(
    a: i8,
    b: i16,
    c: i32,
    d: i64,
    e: u8,
    f: u16,
    g: u32,
    h: u64,
    x: f32,
    y: f64,
    ok: bool,
) -> bool {
    return ok
}

export "all_refs" fn refs(
    o: ref Outer,
    v2: ref Vec2,
    v3: ref Vec3,
    v4: ref Vec4,
    m: ref Meters,
    arr: ref [4]u32,
    sl: ref []i32,
    mat: ref [][3]f32,
    s: ref str,
    w: ref EOF,
) -> f32 {
    return f32(m)
}

export "all_muts" fn muts(
    o: mut Outer,
    v2: mut Vec2,
    m: mut Meters,
    arr: mut [2][3]f32,
    sl: mut []u8,
    mat: mut [][3]f32,
    w: mut EOF,
) {
    o.inner.tag = 0
}

export "all_res_i8" fn res_i8(v: i8) -> i8 {
    return v
}

export "all_res_i16" fn res_i16(v: i16) -> i16 {
    return v
}

export "all_res_i32" fn res_i32(v: i32) -> i32 {
    return v
}

export "all_res_u8" fn res_u8(v: u8) -> u8 {
    return v
}

export "all_res_u16" fn res_u16(v: u16) -> u16 {
    return v
}

export "all_res_u32" fn res_u32(v: u32) -> u32 {
    return v
}

export "all_res_u64" fn res_u64(v: u64) -> u64 {
    return v
}

export "all_res_f64" fn res_f64(v: f64) -> f64 {
    return v
}
`,
		want: `#ifndef CHIDOLI_HEADER_all_start
#define CHIDOLI_HEADER_all_start
#include <stdbool.h>
#include <stdint.h>
struct struct_EOF;
struct Inner {
    uint8_t tag;
    int16_t vals[2];
};
struct Outer {
    struct Inner inner;
    float int_[2][3];
    float dist;
};
struct Vec2 {
    float x;
    float y;
};
struct Vec3 {
    float x;
    float y;
    float z;
};
struct Vec4 {
    float x;
    float y;
    float z;
    float w;
};
int32_t all_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t all_noop(void);
int32_t all_no_params_res(int64_t *result_);
int32_t all_open(void *long_, int64_t long_len_, int64_t cap, struct struct_EOF **result_);
int32_t all_prims(int8_t a, int16_t b, int32_t c, int64_t d, uint8_t e, uint16_t f, uint32_t g, uint64_t h, float x, double y, bool ok, bool *result_);
int32_t all_refs(const struct Outer *o, const struct Vec2 *v2, const struct Vec3 *v3, const struct Vec4 *v4, const float *m, const uint32_t (*arr)[4], const int32_t *sl, int64_t sl_len_, const float (*mat)[3], int64_t mat_len_, const uint8_t *s, int64_t s_len_, const struct struct_EOF *w, float *result_);
int32_t all_muts(struct Outer *o, struct Vec2 *v2, float *m, float (*arr)[2][3], uint8_t *sl, int64_t sl_len_, float (*mat)[3], int64_t mat_len_, struct struct_EOF *w);
int32_t all_res_i8(int8_t v, int8_t *result_);
int32_t all_res_i16(int16_t v, int16_t *result_);
int32_t all_res_i32(int32_t v, int32_t *result_);
int32_t all_res_u8(uint8_t v, uint8_t *result_);
int32_t all_res_u16(uint16_t v, uint16_t *result_);
int32_t all_res_u32(uint32_t v, uint32_t *result_);
int32_t all_res_u64(uint64_t v, uint64_t *result_);
int32_t all_res_f64(double v, double *result_);
#endif
`,
	},
	{
		// Rules 35.5, 27.6: exports stand after external functions even when
		// declared earlier in the file; a struct used by both appears once, in
		// the order found from external functions first, then exports.
		name: "exports_after_externs_and_shared_struct",
		src: `struct OnlyExp {
    a: i32
}

struct Shared {
    b: i64
}

struct OnlyExt {
    c: f32
}

export "mix_start"

export "mix_exp" fn exp_fn(e: ref OnlyExp, s: ref Shared) -> i32 {
    return e.a + i32(s.b)
}

extern "mix_ext" fn ext_fn(x: ref OnlyExt, s: ref Shared) -> i32
`,
		want: `#ifndef CHIDOLI_HEADER_mix_start
#define CHIDOLI_HEADER_mix_start
#include <stdbool.h>
#include <stdint.h>
struct OnlyExt {
    float c;
};
struct Shared {
    int64_t b;
};
struct OnlyExp {
    int32_t a;
};
int32_t mix_ext(const struct OnlyExt *x, const struct Shared *s);
int32_t mix_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t mix_exp(const struct OnlyExp *e, const struct Shared *s, int32_t *result_);
#endif
`,
	},
	{
		// Rule 35.5: the start line in the middle of the file; its name is in
		// the first two lines and its declaration stands in file order.
		name: "start_line_in_middle",
		src: `export "mid_first" fn first() -> i32 {
    return 1
}

export "mid_start"

export "mid_second" fn second(x: i32) {
    print(x)
}
`,
		want: `#ifndef CHIDOLI_HEADER_mid_start
#define CHIDOLI_HEADER_mid_start
#include <stdbool.h>
#include <stdint.h>
int32_t mid_first(int32_t *result_);
int32_t mid_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t mid_second(int32_t x);
#endif
`,
	},
	{
		// Rule 35.5: the start line at the end of the file; its name is in the
		// first two lines and its declaration stands last.
		name: "start_line_at_end",
		src: `export "end_first" fn first() -> i32 {
    return 1
}

export "end_second" fn second(x: i32) {
    print(x)
}

export "end_start"
`,
		want: `#ifndef CHIDOLI_HEADER_end_start
#define CHIDOLI_HEADER_end_start
#include <stdbool.h>
#include <stdint.h>
int32_t end_first(int32_t *result_);
int32_t end_second(int32_t x);
int32_t end_start(void *memory, int64_t memory_len_, int64_t stack);
#endif
`,
	},
}

// TestCompilerLibraryHeader checks rule 35.5 (and 27.2, 27.6, 35.2, 35.3) for
// `chidoli check --c-header` on libraries. It runs as soon as `check --c-header`
// emits exports (before `build --library` is implemented).
func TestCompilerLibraryHeader(t *testing.T) {
	runner, listed := setupLayoutSectionTest(t, "35")
	needsLibraryHeader(t, runner)
	ccs := requireCCompilers(t)

	for _, tc := range libraryHeaderCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCLIFile(t, filepath.Join(dir, "lib.chi"), tc.src)

			fmtRes := runner.execCmd(dir, runner.bin, "fmt", "--check", "lib.chi")
			failListed(t, listed, runner.checkBuildOK(fmtRes, "fmt --check", "lib.chi"))

			res := runner.execCmd(dir, runner.bin, "check", "--c-header", "lib.chi")
			if err := runner.checkExecOK(res, 0, "check --c-header", nil); err != nil {
				failListed(t, listed, err)
				return
			}
			if res.stderr != "" {
				failListed(t, listed, fmt.Errorf("expected empty stderr, got %q", res.stderr))
				return
			}
			if res.stdout != tc.want {
				failListed(t, listed, fmt.Errorf("check --c-header mismatch:\n%s", diffOutput(tc.want, res.stdout)))
				return
			}

			hdrPath := filepath.Join(dir, "lib.h")
			writeCLIFile(t, hdrPath, res.stdout)
			cPath := filepath.Join(dir, "check.c")
			writeCLIFile(t, cPath, "#include \"lib.h\"\n#include \"lib.h\"\n")
			for _, cc := range ccs {
				ccRes := runner.execCmd(dir, cc.path, "-std=c11", "-Wall", "-Wextra", "-Werror", "-pedantic", "-fsyntax-only", cPath)
				failListed(t, listed, runner.checkBuildOK(ccRes, cc.name+" -std=c11", "check.c"))
			}
		})
	}
}
