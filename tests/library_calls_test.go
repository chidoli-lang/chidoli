package tests

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

type librarySource struct {
	fileName   string
	chiSrc     string
	headerName string
	// handHeader is written by hand from 35.5 so TestLibraryTestProgramsCompile
	// can compile every C test program without needing `build --library` yet.
	handHeader string
	buildArgs  []string
	// wantDefined, if non-nil, checks the defined external symbols of the
	// resulting object file with `nm` (35.4).
	wantDefined []string
	// allowedExterns lists external function names declared in chiSrc that the
	// object file may leave undefined (35.4).
	allowedExterns []string
}

type libraryCallCase struct {
	name       string
	libs       []librarySource
	cSrc       string
	wantStdout string
	wantStops  []expectedError
	stopBase   string // base filename for checkStopDiagnostics when wantStops is non-empty
	wantExit   int
}

// allowedLibraryCSymbols is the list of C library names that 35.1 and 35.4
// allow a library object file to reference.
var allowedLibraryCSymbols = map[string]bool{
	"bcmp":          true,
	"bzero":         true,
	"clock_gettime": true,
	"memchr":        true,
	"memcmp":        true,
	"memcpy":        true,
	"memmove":       true,
	"memset":        true,
	"snprintf":      true,
	"sprintf":       true,
	"sqrt":          true,
	"sqrtf":         true,
	"strcpy":        true,
	"strlen":        true,
	"trunc":         true,
	"truncf":        true,
	"write":         true,
	"writev":        true,
}

func checkObjectSymbols(r testRunner, dir, objName string, wantDefined, allowedExterns []string) error {
	nmPath, err := exec.LookPath("nm")
	if err != nil {
		return fmt.Errorf("nm not found: %w", err)
	}
	res := r.execCmd(dir, nmPath, "-g", "-P", objName)
	if err := r.checkExecOK(res, 0, "nm -g -P "+objName, nil); err != nil {
		return err
	}

	externSet := make(map[string]bool, len(allowedExterns))
	for _, name := range allowedExterns {
		externSet[name] = true
	}

	var gotDefined []string
	for _, line := range strings.Split(res.stdout, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sym := fields[0]
		typ := fields[1]
		if runtime.GOOS == "darwin" {
			sym = strings.TrimPrefix(sym, "_")
		}
		if typ == "U" {
			if strings.HasPrefix(sym, "_") || allowedLibraryCSymbols[sym] || externSet[sym] {
				continue
			}
			return fmt.Errorf("%s references disallowed undefined symbol %q (35.4)", objName, sym)
		}
		gotDefined = append(gotDefined, sym)
	}

	sort.Strings(gotDefined)
	want := append([]string(nil), wantDefined...)
	sort.Strings(want)
	if strings.Join(gotDefined, ",") != strings.Join(want, ",") {
		return fmt.Errorf("%s defined external symbols = %v, want %v (35.4)", objName, gotDefined, want)
	}
	return nil
}

func runLibraryCallCase(t *testing.T, r testRunner, listed bool, cc detectedCC, tc libraryCallCase) {
	t.Helper()
	dir := t.TempDir()
	ccEnv := []string{"CC=" + cc.path}
	var objPaths []string

	for _, lib := range tc.libs {
		writeCLIFile(t, filepath.Join(dir, lib.fileName), lib.chiSrc)
		objName := strings.TrimSuffix(lib.fileName, ".chi") + ".o"
		args := append([]string{"build", "--library"}, lib.buildArgs...)
		args = append(args, lib.fileName)
		buildRes := r.execCmdEnv(dir, ccEnv, r.bin, args...)
		if err := r.checkBuildOK(buildRes, "build --library ("+cc.name+")", lib.fileName); err != nil {
			failListed(t, listed, err)
			return
		}
		if lib.wantDefined != nil {
			if err := checkObjectSymbols(r, dir, objName, lib.wantDefined, lib.allowedExterns); err != nil {
				failListed(t, listed, err)
				return
			}
		}

		hdrRes := r.execCmd(dir, r.bin, "check", "--c-header", lib.fileName)
		if err := r.checkExecOK(hdrRes, 0, "check --c-header", nil); err != nil {
			failListed(t, listed, err)
			return
		}
		if hdrRes.stderr != "" {
			failListed(t, listed, fmt.Errorf("check --c-header %s wrote stderr: %q", lib.fileName, hdrRes.stderr))
			return
		}
		writeCLIFile(t, filepath.Join(dir, lib.headerName), hdrRes.stdout)
		objPaths = append(objPaths, objName)
	}

	writeCLIFile(t, filepath.Join(dir, "main.c"), tc.cSrc)
	ccArgs := []string{"-std=c11", "-Wall", "-Wextra", "-Werror", "main.c"}
	ccArgs = append(ccArgs, objPaths...)
	ccArgs = append(ccArgs, "-lm", "-o", "prog")
	ccRes := r.execCmd(dir, cc.path, ccArgs...)
	if err := r.checkBuildOK(ccRes, cc.name+" -std=c11", "main.c"); err != nil {
		failListed(t, listed, err)
		return
	}

	runRes := r.execCmd(dir, filepath.Join(dir, "prog"))
	if err := r.checkExecOK(runRes, tc.wantExit, "prog ("+cc.name+")", nil); err != nil {
		failListed(t, listed, err)
		return
	}
	if runRes.stdout != tc.wantStdout {
		failListed(t, listed, fmt.Errorf("%s stdout mismatch:\n%s", cc.name, diffOutput(tc.wantStdout, runRes.stdout)))
		return
	}
	if len(tc.wantStops) == 0 {
		if runRes.stderr != "" {
			failListed(t, listed, fmt.Errorf("%s expected empty stderr, got %q", cc.name, runRes.stderr))
		}
		return
	}
	base := tc.stopBase
	if base == "" {
		base = tc.libs[0].fileName
	}
	failListed(t, listed, checkStopDiagnostics(runRes.stderr, base, tc.wantStops))
}

var libraryCallCases = []libraryCallCase{
	// Case 1: Rules 35.7, 35.3, 13.2.
	// Every row of the table of 35.7 with the program of 35.3, plus the block
	// sizes 1,872, 1,871, 79 and 80 of 35.3.
	{
		name: "table_35_7_and_blocks_35_3",
		libs: []librarySource{
			{
				fileName:   "game.chi",
				headerName: "game.h",
				chiSrc: `struct Shot {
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
				handHeader: `#ifndef CHIDOLI_HEADER_game_start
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
		},
		cSrc: `#include "game.h"
#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>

int main(void) {
    void *block = malloc(65536);
    void *other = malloc(65536);
    void *work = malloc(1024);
    if (!block || !other || !work) {
        return 2;
    }
    struct World *w = NULL;
    struct World *v = NULL;
    int64_t n = -99;

    // 35.7 table, row by row.
    printf("%d\n", (int)game_open(block, 65536, 1, &w));
    printf("%d\n", (int)game_start(work, 1024, 1048576));
    printf("%d %d\n", (int)game_open(block, 65536, 1, &w), (int)game_open(other, 65536, 1, &v));
    int32_t rc = game_step(w, true, &n);
    printf("%d %" PRId64 "\n", (int)rc, n);
    printf("%d %d\n", (int)game_step(NULL, true, &n), (int)game_step(w, true, (int64_t *)w));
    rc = game_step(w, true, &n);
    printf("%d %" PRId64 "\n", (int)rc, n);
    int32_t rc1 = game_step(w, false, &n);
    int32_t rc2 = game_step(v, false, &n);
    printf("%d %d %" PRId64 "\n", (int)rc1, (int)rc2, n);
    printf("%d\n", (int)game_open(block, 65536, -1, &w));
    rc1 = game_open(block, 65536, 1, &w);
    rc2 = game_step(w, false, &n);
    printf("%d %d %" PRId64 "\n", (int)rc1, (int)rc2, n);

    // 35.3 block sizes: 1872 (exact), 1871 (R0503), 79 (-4), 80 with 0 shots (0).
    printf("%d\n", (int)game_open(block, 1872, 64, &w));
    printf("%d\n", (int)game_open(block, 1871, 64, &w));
    printf("%d\n", (int)game_open(block, 79, 64, &w));
    printf("%d\n", (int)game_open(block, 80, 0, &w));

    free(other);
    free(block);
    free(work);
    return 0;
}
`,
		wantStdout: "" +
			"-2\n" +
			"0\n" +
			"0 0\n" +
			"0 1\n" +
			"-3 -6\n" +
			"506 1\n" +
			"-7 0 0\n" +
			"501\n" +
			"0 0 0\n" +
			"0\n" +
			"503\n" +
			"-4\n" +
			"0\n",
		wantStops: []expectedError{
			{code: "R0506", line: 20, column: 17},
			{code: "R0501", line: 14, column: 25},
			{code: "R0503", line: 14, column: 25},
		},
		wantExit: 0,
	},

	// Case 2: Rules 35.2, 35.7, 35.8.
	// Every type of 35.2 at numeric limits; no parameters, 127 parameters, no
	// result; a function called again after it stopped.
	{
		name: "types_limits_127_params_and_after_stop",
		libs: []librarySource{
			{
				fileName:   "types.chi",
				headerName: "types.h",
				chiSrc: `type Meters = distinct f32

struct Pair {
    a: i16
    b: u32
}

struct Bag {
    items: Pool[i64]
}

export "ty_start"

export "ty_noop" fn noop() {}

export "ty_const" fn get_const() -> i64 {
    return 42
}

export "ty_inc_mut" fn inc_mut(v: mut i64) {
    v += 5
}

export "ty_open" fn open_bag(mem: mut Arena, cap: i64) -> Bag {
    return Bag{items: alloc_pool(mut mem, cap)}
}

export "ty_i8" fn id_i8(v: i8) -> i8 {
    return v
}

export "ty_i16" fn id_i16(v: i16) -> i16 {
    return v
}

export "ty_i32" fn id_i32(v: i32) -> i32 {
    return v
}

export "ty_i64" fn id_i64(v: i64) -> i64 {
    return v
}

export "ty_u8" fn id_u8(v: u8) -> u8 {
    return v
}

export "ty_u16" fn id_u16(v: u16) -> u16 {
    return v
}

export "ty_u32" fn id_u32(v: u32) -> u32 {
    return v
}

export "ty_u64" fn id_u64(v: u64) -> u64 {
    return v
}

export "ty_f32" fn id_f32(v: f32) -> f32 {
    return v
}

export "ty_f64" fn id_f64(v: f64) -> f64 {
    return v
}

export "ty_bool" fn id_bool(v: bool) -> bool {
    return v
}

export "ty_compound" fn compound(
    v2: ref Vec2,
    v3: mut Vec3,
    v4: ref Vec4,
    m: mut Meters,
    arr: ref [4]u32,
    p: mut Pair,
    rs: ref []i32,
    ms: mut []i32,
    s: ref str,
    b_ref: ref Bag,
    b_mut: mut Bag,
) -> i64 {
    v3.x += v2.x + v4.w
    m = Meters(f32(m) + 1.5)
    p.a += 1
    p.b += arr[3]
    var total: i64 = s.len + b_ref.items.rows.len
    for i in 0..rs.len {
        total += i64(rs[i])
    }
    for i in 0..ms.len {
        ms[i] += 10
    }
    let h = insert(mut b_mut.items, total)
    return b_mut.items.rows.len + total
}

export "ty_div" fn div_it(a: i64, b: i64) -> i64 {
    return a / b
}

export "ty_sum127" fn sum127(
    p1: i64,
    p2: i64,
    p3: i64,
    p4: i64,
    p5: i64,
    p6: i64,
    p7: i64,
    p8: i64,
    p9: i64,
    p10: i64,
    p11: i64,
    p12: i64,
    p13: i64,
    p14: i64,
    p15: i64,
    p16: i64,
    p17: i64,
    p18: i64,
    p19: i64,
    p20: i64,
    p21: i64,
    p22: i64,
    p23: i64,
    p24: i64,
    p25: i64,
    p26: i64,
    p27: i64,
    p28: i64,
    p29: i64,
    p30: i64,
    p31: i64,
    p32: i64,
    p33: i64,
    p34: i64,
    p35: i64,
    p36: i64,
    p37: i64,
    p38: i64,
    p39: i64,
    p40: i64,
    p41: i64,
    p42: i64,
    p43: i64,
    p44: i64,
    p45: i64,
    p46: i64,
    p47: i64,
    p48: i64,
    p49: i64,
    p50: i64,
    p51: i64,
    p52: i64,
    p53: i64,
    p54: i64,
    p55: i64,
    p56: i64,
    p57: i64,
    p58: i64,
    p59: i64,
    p60: i64,
    p61: i64,
    p62: i64,
    p63: i64,
    p64: i64,
    p65: i64,
    p66: i64,
    p67: i64,
    p68: i64,
    p69: i64,
    p70: i64,
    p71: i64,
    p72: i64,
    p73: i64,
    p74: i64,
    p75: i64,
    p76: i64,
    p77: i64,
    p78: i64,
    p79: i64,
    p80: i64,
    p81: i64,
    p82: i64,
    p83: i64,
    p84: i64,
    p85: i64,
    p86: i64,
    p87: i64,
    p88: i64,
    p89: i64,
    p90: i64,
    p91: i64,
    p92: i64,
    p93: i64,
    p94: i64,
    p95: i64,
    p96: i64,
    p97: i64,
    p98: i64,
    p99: i64,
    p100: i64,
    p101: i64,
    p102: i64,
    p103: i64,
    p104: i64,
    p105: i64,
    p106: i64,
    p107: i64,
    p108: i64,
    p109: i64,
    p110: i64,
    p111: i64,
    p112: i64,
    p113: i64,
    p114: i64,
    p115: i64,
    p116: i64,
    p117: i64,
    p118: i64,
    p119: i64,
    p120: i64,
    p121: i64,
    p122: i64,
    p123: i64,
    p124: i64,
    p125: i64,
    p126: i64,
    p127: i64,
) -> i64 {
    let a = p1 + p2 + p3 + p4 + p5 + p6 + p7 + p8 + p9 + p10 + p11 + p12 + p13 + p14 + p15 + p16 + p17 + p18 + p19 + p20
    let b = p21 + p22 + p23 + p24 + p25 + p26 + p27 + p28 + p29 + p30 + p31 + p32 + p33 + p34 + p35 + p36 + p37 + p38 + p39 + p40
    let c = p41 + p42 + p43 + p44 + p45 + p46 + p47 + p48 + p49 + p50 + p51 + p52 + p53 + p54 + p55 + p56 + p57 + p58 + p59 + p60
    let d = p61 + p62 + p63 + p64 + p65 + p66 + p67 + p68 + p69 + p70 + p71 + p72 + p73 + p74 + p75 + p76 + p77 + p78 + p79 + p80
    let e = p81 + p82 + p83 + p84 + p85 + p86 + p87 + p88 + p89 + p90 + p91 + p92 + p93 + p94 + p95 + p96 + p97 + p98 + p99 + p100
    let f = p101 + p102 + p103 + p104 + p105 + p106 + p107 + p108 + p109 + p110 + p111 + p112 + p113 + p114 + p115 + p116 + p117 + p118 + p119 + p120
    let g = p121 + p122 + p123 + p124 + p125 + p126 + p127
    return a + b + c + d + e + f + g
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_ty_start
#define CHIDOLI_HEADER_ty_start
#include <stdbool.h>
#include <stdint.h>
struct Bag;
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
struct Pair {
    int16_t a;
    uint32_t b;
};
int32_t ty_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t ty_noop(void);
int32_t ty_const(int64_t *result_);
int32_t ty_inc_mut(int64_t *v);
int32_t ty_open(void *mem, int64_t mem_len_, int64_t cap, struct Bag **result_);
int32_t ty_i8(int8_t v, int8_t *result_);
int32_t ty_i16(int16_t v, int16_t *result_);
int32_t ty_i32(int32_t v, int32_t *result_);
int32_t ty_i64(int64_t v, int64_t *result_);
int32_t ty_u8(uint8_t v, uint8_t *result_);
int32_t ty_u16(uint16_t v, uint16_t *result_);
int32_t ty_u32(uint32_t v, uint32_t *result_);
int32_t ty_u64(uint64_t v, uint64_t *result_);
int32_t ty_f32(float v, float *result_);
int32_t ty_f64(double v, double *result_);
int32_t ty_bool(bool v, bool *result_);
int32_t ty_compound(const struct Vec2 *v2, struct Vec3 *v3, const struct Vec4 *v4, float *m, const uint32_t (*arr)[4], struct Pair *p, const int32_t *rs, int64_t rs_len_, int32_t *ms, int64_t ms_len_, const uint8_t *s, int64_t s_len_, const struct Bag *b_ref, struct Bag *b_mut, int64_t *result_);
int32_t ty_div(int64_t a, int64_t b, int64_t *result_);
int32_t ty_sum127(int64_t p1, int64_t p2, int64_t p3, int64_t p4, int64_t p5, int64_t p6, int64_t p7, int64_t p8, int64_t p9, int64_t p10, int64_t p11, int64_t p12, int64_t p13, int64_t p14, int64_t p15, int64_t p16, int64_t p17, int64_t p18, int64_t p19, int64_t p20, int64_t p21, int64_t p22, int64_t p23, int64_t p24, int64_t p25, int64_t p26, int64_t p27, int64_t p28, int64_t p29, int64_t p30, int64_t p31, int64_t p32, int64_t p33, int64_t p34, int64_t p35, int64_t p36, int64_t p37, int64_t p38, int64_t p39, int64_t p40, int64_t p41, int64_t p42, int64_t p43, int64_t p44, int64_t p45, int64_t p46, int64_t p47, int64_t p48, int64_t p49, int64_t p50, int64_t p51, int64_t p52, int64_t p53, int64_t p54, int64_t p55, int64_t p56, int64_t p57, int64_t p58, int64_t p59, int64_t p60, int64_t p61, int64_t p62, int64_t p63, int64_t p64, int64_t p65, int64_t p66, int64_t p67, int64_t p68, int64_t p69, int64_t p70, int64_t p71, int64_t p72, int64_t p73, int64_t p74, int64_t p75, int64_t p76, int64_t p77, int64_t p78, int64_t p79, int64_t p80, int64_t p81, int64_t p82, int64_t p83, int64_t p84, int64_t p85, int64_t p86, int64_t p87, int64_t p88, int64_t p89, int64_t p90, int64_t p91, int64_t p92, int64_t p93, int64_t p94, int64_t p95, int64_t p96, int64_t p97, int64_t p98, int64_t p99, int64_t p100, int64_t p101, int64_t p102, int64_t p103, int64_t p104, int64_t p105, int64_t p106, int64_t p107, int64_t p108, int64_t p109, int64_t p110, int64_t p111, int64_t p112, int64_t p113, int64_t p114, int64_t p115, int64_t p116, int64_t p117, int64_t p118, int64_t p119, int64_t p120, int64_t p121, int64_t p122, int64_t p123, int64_t p124, int64_t p125, int64_t p126, int64_t p127, int64_t *result_);
#endif
`,
			},
		},
		cSrc: `#include "types.h"
#include <inttypes.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>

int main(void) {
    void *b1 = malloc(512);
    void *b2 = malloc(512);
    if (!b1 || !b2) {
        return 2;
    }
    printf("%d\n", (int)ty_start(NULL, 0, 1048576));

    // No params / no result / mut without result.
    int64_t c = 0;
    int64_t mv = 10;
    printf("%d %d %" PRId64 " %d %" PRId64 "\n",
           (int)ty_noop(), (int)ty_const(&c), c, (int)ty_inc_mut(&mv), mv);

    // Every primitive type at min/max limits (35.2).
    int8_t i8lo = 0, i8hi = 0;
    int16_t i16lo = 0, i16hi = 0;
    int32_t i32lo = 0, i32hi = 0;
    int64_t i64lo = 0, i64hi = 0;
    uint8_t u8lo = 1, u8hi = 0;
    uint16_t u16lo = 1, u16hi = 0;
    uint32_t u32lo = 1, u32hi = 0;
    uint64_t u64lo = 1, u64hi = 0;
    float f32v = 0.0f, f32nan = 0.0f;
    double f64v = 0.0, f64inf = 0.0;
    bool bf = true, bt = false;

    int32_t ok = 0;
    ok |= ty_i8(INT8_MIN, &i8lo) | ty_i8(INT8_MAX, &i8hi);
    ok |= ty_i16(INT16_MIN, &i16lo) | ty_i16(INT16_MAX, &i16hi);
    ok |= ty_i32(INT32_MIN, &i32lo) | ty_i32(INT32_MAX, &i32hi);
    ok |= ty_i64(INT64_MIN, &i64lo) | ty_i64(INT64_MAX, &i64hi);
    ok |= ty_u8(0, &u8lo) | ty_u8(UINT8_MAX, &u8hi);
    ok |= ty_u16(0, &u16lo) | ty_u16(UINT16_MAX, &u16hi);
    ok |= ty_u32(0, &u32lo) | ty_u32(UINT32_MAX, &u32hi);
    ok |= ty_u64(0, &u64lo) | ty_u64(UINT64_MAX, &u64hi);
    ok |= ty_f32(-0.0f, &f32v) | ty_f32(NAN, &f32nan);
    ok |= ty_f64(-2.25, &f64v) | ty_f64(-INFINITY, &f64inf);
    ok |= ty_bool(false, &bf) | ty_bool(true, &bt);

    printf("%d %d %d %d %d %" PRId32 " %" PRId32 " %" PRId64 " %" PRId64 "\n",
           (int)ok, (int)i8lo, (int)i8hi, (int)i16lo, (int)i16hi,
           i32lo, i32hi, i64lo, i64hi);
    printf("%u %u %u %u %" PRIu32 " %" PRIu32 " %" PRIu64 " %" PRIu64 "\n",
           (unsigned)u8lo, (unsigned)u8hi, (unsigned)u16lo, (unsigned)u16hi,
           u32lo, u32hi, u64lo, u64hi);
    printf("%d %d %.2f %d %d %d\n",
           signbit(f32v) != 0, isnan(f32nan) != 0, f64v,
           isinf(f64inf) && f64inf < 0, (int)bf, (int)bt);

    // Compound types: Vec2/3/4, distinct, array, struct, slices (incl. empty), str with NUL, worlds.
    struct Bag *bag1 = NULL, *bag2 = NULL;
    printf("%d %d\n", (int)ty_open(b1, 512, 4, &bag1), (int)ty_open(b2, 512, 4, &bag2));
    struct Vec2 v2 = {1.0f, 2.0f};
    struct Vec3 v3 = {3.0f, 4.0f, 5.0f};
    struct Vec4 v4 = {6.0f, 7.0f, 8.0f, 9.0f};
    float meters = 2.5f;
    uint32_t arr[4] = {10, 20, 30, 40};
    struct Pair pair = {7, 100};
    int32_t rs[2] = {3, 4};
    int32_t ms[2] = {1, 2};
    uint8_t sbytes[3] = {'a', 0, 'b'};
    int64_t cres = 0;
    int32_t rc = ty_compound(&v2, &v3, &v4, &meters, &arr, &pair, rs, 2, ms, 2, sbytes, 3, bag1, bag2, &cres);
    printf("%d %.1f %.1f %d %" PRIu32 " %" PRId32 " %" PRId32 " %" PRId64 "\n",
           (int)rc, (double)v3.x, (double)meters, (int)pair.a, pair.b, ms[0], ms[1], cres);

    // Empty slices and empty str with NULL pointers.
    rc = ty_compound(&v2, &v3, &v4, &meters, &arr, &pair, NULL, 0, NULL, 0, NULL, 0, bag2, bag1, &cres);
    printf("%d %" PRId64 "\n", (int)rc, cres);

    // 127 parameters (35.2).
    int64_t sum = 0;
    rc = ty_sum127(
        1, 2, 3, 4, 5, 6, 7, 8, 9, 10,
        11, 12, 13, 14, 15, 16, 17, 18, 19, 20,
        21, 22, 23, 24, 25, 26, 27, 28, 29, 30,
        31, 32, 33, 34, 35, 36, 37, 38, 39, 40,
        41, 42, 43, 44, 45, 46, 47, 48, 49, 50,
        51, 52, 53, 54, 55, 56, 57, 58, 59, 60,
        61, 62, 63, 64, 65, 66, 67, 68, 69, 70,
        71, 72, 73, 74, 75, 76, 77, 78, 79, 80,
        81, 82, 83, 84, 85, 86, 87, 88, 89, 90,
        91, 92, 93, 94, 95, 96, 97, 98, 99, 100,
        101, 102, 103, 104, 105, 106, 107, 108, 109, 110,
        111, 112, 113, 114, 115, 116, 117, 118, 119, 120,
        121, 122, 123, 124, 125, 126, 127, &sum);
    printf("%d %" PRId64 "\n", (int)rc, sum);

    // Function called again after it stopped (35.7, 35.8).
    int64_t q = 777;
    int32_t d1 = ty_div(10, 0, &q);
    int64_t q_after_stop = q;
    int32_t d2 = ty_div(10, 2, &q);
    printf("%d %" PRId64 " %d %" PRId64 "\n", (int)d1, q_after_stop, (int)d2, q);

    free(b2);
    free(b1);
    return 0;
}
`,
		wantStdout: "" +
			"0\n" +
			"0 0 42 0 15\n" +
			"0 -128 127 -32768 32767 -2147483648 2147483647 -9223372036854775808 9223372036854775807\n" +
			"0 255 0 65535 0 4294967295 0 18446744073709551615\n" +
			"1 1 -2.25 1 0 1\n" +
			"0 0\n" +
			"0 13.0 4.0 8 140 11 12 11\n" +
			"0 2\n" +
			"0 8128\n" +
			"102 777 0 5\n",
		wantStops: []expectedError{
			{code: "R0102", line: 101, column: 14},
		},
		wantExit: 0,
	},

	// Case 3: Rules 35.6, 35.7, 35.3, 35.9, 5.5, 5.12.
	// Every refusal number for each parameter kind, just inside and just
	// outside each limit, two reasons in one call for order, nothing changed
	// (including open world of a refused opening), overlaps by 1 unit of
	// alignment and by 0, call before start, and call from an external function
	// of the same library.
	{
		name: "refusals_limits_order_overlaps_and_reentry",
		libs: []librarySource{
			{
				fileName:       "refuse.chi",
				headerName:     "refuse.h",
				allowedExterns: []string{"ext_reenter"},
				chiSrc: `struct W {
    p: Pool[i64]
}

extern "ext_reenter" fn ext_reenter(mode: i32) -> i32

export "ref_start"

export "ref_open" fn open_w(mem: mut Arena, cap: i64) -> W {
    return W{p: alloc_pool(mut mem, cap)}
}

export "ref_push" fn push_w(w: mut W, v: i64) -> i64 {
    let h = insert(mut w.p, v)
    return w.p.rows.len
}

export "ref_count" fn count_w(w: ref W) -> i64 {
    return w.p.rows.len
}

export "ref_reenter" fn do_reenter(mode: i32) -> i32 {
    return ext_reenter(mode)
}

export "ref_i64_pair" fn i64_pair(a: ref i64, b: mut i64) -> i64 {
    b += a
    return b
}

export "ref_u8_slices" fn u8_slices(a: ref []u8, b: mut []u8) -> i64 {
    if b.len > 0 {
        b[0] = 99
    }
    return a.len + b.len
}

export "ref_i32_slices" fn i32_slices(a: ref []i32, b: mut []i32) -> i64 {
    if b.len > 0 {
        b[0] = 99
    }
    return a.len + b.len
}

export "ref_two_refs" fn two_refs(a: ref []i32, b: ref []i32) -> i64 {
    return a.len + b.len
}

export "ref_str_and_mut" fn str_and_mut(s: ref str, b: mut []u8) -> i64 {
    if b.len > 0 {
        b[0] = 77
    }
    return s.len
}

export "ref_order_str_i64" fn order_str_i64(s: ref str, x: ref i64) -> i64 {
    return s.len + x
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_ref_start
#define CHIDOLI_HEADER_ref_start
#include <stdbool.h>
#include <stdint.h>
struct W;
int32_t ext_reenter(int32_t mode);
int32_t ref_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t ref_open(void *mem, int64_t mem_len_, int64_t cap, struct W **result_);
int32_t ref_push(struct W *w, int64_t v, int64_t *result_);
int32_t ref_count(const struct W *w, int64_t *result_);
int32_t ref_reenter(int32_t mode, int32_t *result_);
int32_t ref_i64_pair(const int64_t *a, int64_t *b, int64_t *result_);
int32_t ref_u8_slices(const uint8_t *a, int64_t a_len_, uint8_t *b, int64_t b_len_, int64_t *result_);
int32_t ref_i32_slices(const int32_t *a, int64_t a_len_, int32_t *b, int64_t b_len_, int64_t *result_);
int32_t ref_two_refs(const int32_t *a, int64_t a_len_, const int32_t *b, int64_t b_len_, int64_t *result_);
int32_t ref_str_and_mut(const uint8_t *s, int64_t s_len_, uint8_t *b, int64_t b_len_, int64_t *result_);
int32_t ref_order_str_i64(const uint8_t *s, int64_t s_len_, const int64_t *x, int64_t *result_);
#endif
`,
			},
		},
		cSrc: `#include "refuse.h"
#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

int32_t ext_reenter(int32_t mode) {
    if (mode == 0) {
        // 35.6: -1 before -4 and -3 and -8.
        return ref_start(NULL, -1, 0);
    }
    // 35.7: -1 before -4 and -3.
    return ref_str_and_mut(NULL, -1, NULL, -1, NULL);
}

int main(void) {
    // 16-aligned buffers.
    void *work_buf = malloc(128);
    void *blk = malloc(256);
    void *zero_blk = calloc(1, 256);
    if (!work_buf || !blk || !zero_blk) {
        return 2;
    }
    uint8_t *work = (uint8_t *)work_buf;
    int64_t r = 222;
    uint8_t ok_str[1] = {'a'};

    // Call before start: -2, and -2 before -4/-3 (35.7).
    printf("pre: %d %d\n",
           (int)ref_str_and_mut(ok_str, 1, NULL, 0, &r),
           (int)ref_str_and_mut(NULL, -1, NULL, -1, NULL));

    // Start refusals (35.6): -4, -3, -8, just inside/outside, and order.
    void *high16 = (void *)(uintptr_t)(~(uintptr_t)0 - 15);
    printf("start_ref: %d %d %d %d %d %d %d %d %d %d %d\n",
           (int)ref_start(work, -1, 1048576),
           (int)ref_start(work, 1073741825, 1048576),
           (int)ref_start(high16, 16, 1048576),
           (int)ref_start(high16, 15, 0),
           (int)ref_start(work, 1073741824, 0),
           (int)ref_start(NULL, 1, 1048576),
           (int)ref_start(work + 8, 16, 1048576),
           (int)ref_start(work + 1, 0, 1048576),
           (int)ref_start(work, 64, 100),
           (int)ref_start(work + 1, -1, 0),
           (int)ref_start(work + 1, 16, 0));

    // Still no start has succeeded -> -2, then valid start with 64-byte work block.
    printf("still_pre: %d %d\n",
           (int)ref_str_and_mut(ok_str, 1, NULL, 0, &r),
           (int)ref_start(work, 64, 1048576));

    // Re-entry from extern function of same library -> -1 (35.6, 35.7).
    int32_t cb0 = 0, cb1 = 0;
    int32_t rc0 = ref_reenter(0, &cb0);
    int32_t rc1 = ref_reenter(1, &cb1);
    printf("reenter: %d %d %d %d\n", (int)rc0, (int)cb0, (int)rc1, (int)cb1);

    // Per-parameter checks (-4, -3, -5, -7), just inside and outside.
    int64_t vals[4] = {10, 111, 20, 30};
    int32_t i32s[4] = {1, 2, 3, 4};
    uint8_t u8s[8] = {1, 2, 3, 4, 5, 6, 7, 8};

    // ref/mut i64 and result i64*.
    int64_t *bad_i64_align = (int64_t *)((char *)&vals[0] + 4);
    int64_t *high_i64 = (int64_t *)(uintptr_t)(~(uintptr_t)0 - 7);
    printf("i64_ref: %d %d %d %d %d %d\n",
           (int)ref_i64_pair(NULL, &vals[1], &r),
           (int)ref_i64_pair(bad_i64_align, &vals[1], &r),
           (int)ref_i64_pair(high_i64, &vals[1], &r),
           (int)ref_i64_pair(&vals[0], &vals[1], NULL),
           (int)ref_i64_pair(&vals[0], &vals[1], bad_i64_align),
           (int)ref_i64_pair(&vals[0], &vals[1], high_i64));
    // Nothing changed on refusal.
    printf("sentinels: %" PRId64 " %" PRId64 "\n", vals[1], r);

    // Slices []i32 (elem size 4, align 4).
    int32_t *bad_i32_align = (int32_t *)((char *)&i32s[0] + 2);
    int32_t *high_i32 = (int32_t *)(uintptr_t)(~(uintptr_t)0 - 3);
    printf("slice_ref: %d %d %d %d %d %d %d %d\n",
           (int)ref_i32_slices(i32s, -1, NULL, 0, &r),
           (int)ref_i32_slices(i32s, 268435457, NULL, 0, &r),
           (int)ref_i32_slices(i32s, 268435456, NULL, 0, NULL),
           (int)ref_i32_slices(NULL, 1, NULL, 0, &r),
           (int)ref_i32_slices(NULL, 0, NULL, 0, &r),
           (int)ref_i32_slices(bad_i32_align, 1, NULL, 0, &r),
           (int)ref_i32_slices(bad_i32_align, 0, NULL, 0, &r),
           (int)ref_i32_slices(high_i32, 1, NULL, 0, &r));

    // str (-4, -3, -5, valid boundaries).
    uint8_t bad_u1[1] = {0x80};
    uint8_t bad_u2[3] = {0xED, 0xA0, 0x80};
    uint8_t bad_u3[4] = {0xF4, 0x90, 0x80, 0x80};
    uint8_t ok_u1[3] = {0xED, 0x9F, 0xBF};
    uint8_t ok_u2[4] = {0xF4, 0x8F, 0xBF, 0xBF};
    uint8_t ok_nul[1] = {0x00};
    const uint8_t *high_u8 = (const uint8_t *)(uintptr_t)(~(uintptr_t)0);
    printf("str_ref: %d %d %d %d %d %d %d %d %d %d %d\n",
           (int)ref_str_and_mut(ok_str, -1, NULL, 0, &r),
           (int)ref_str_and_mut(ok_str, 1073741825, NULL, 0, &r),
           (int)ref_str_and_mut(NULL, 1, NULL, 0, &r),
           (int)ref_str_and_mut(NULL, 0, NULL, 0, &r),
           (int)ref_str_and_mut(high_u8, 1, NULL, 0, &r),
           (int)ref_str_and_mut(bad_u1, 1, NULL, 0, &r),
           (int)ref_str_and_mut(bad_u2, 3, NULL, 0, &r),
           (int)ref_str_and_mut(bad_u3, 4, NULL, 0, &r),
           (int)ref_str_and_mut(ok_u1, 3, NULL, 0, &r),
           (int)ref_str_and_mut(ok_u2, 4, NULL, 0, &r),
           (int)ref_str_and_mut(ok_nul, 1, NULL, 0, &r));

    // Block and World (W has size 40, so 32 + s = 72).
    struct W *w = NULL;
    struct W **bad_w_res = (struct W **)((char *)&w + 4);
    printf("blk_ref: %d %d %d %d %d %d %d %d\n",
           (int)ref_open(blk, -1, 0, &w),
           (int)ref_open(blk, 71, 0, &w),
           (int)ref_open(blk, 1073741825, 0, &w),
           (int)ref_open(NULL, 72, 0, &w),
           (int)ref_open((char *)blk + 8, 72, 0, &w),
           (int)ref_open(blk, 72, 0, NULL),
           (int)ref_open(blk, 72, 0, bad_w_res),
           (int)ref_open(blk, 72, 0, &w));

    printf("w_ref: %d %d %d %d\n",
           (int)ref_count(NULL, &r),
           (int)ref_count((const struct W *)((char *)zero_blk + 8), &r),
           (int)ref_count((const struct W *)high16, &r),
           (int)ref_count((const struct W *)zero_blk, &r));

    // Two reasons in one call (35.7 order).
    printf("order: %d %d %d %d %d %d %d %d\n",
           (int)ref_i32_slices(NULL, 1, i32s, -1, &r),
           (int)ref_order_str_i64(bad_u1, 1, NULL, &r),
           (int)ref_count((const struct W *)zero_blk, NULL),
           (int)ref_i32_slices(NULL, -1, NULL, 0, &r),
           (int)ref_str_and_mut(NULL, 1, NULL, 0, &r),
           (int)ref_count((const struct W *)((char *)zero_blk + 8), &r),
           (int)ref_str_and_mut(bad_u1, 1, bad_u1, 1, &r),
           (int)ref_count((const struct W *)zero_blk, (int64_t *)zero_blk));

    // Overlaps by 1 unit of alignment and by 0 (35.7).
    printf("ov_u8: %d %d\n",
           (int)ref_u8_slices(&u8s[0], 3, &u8s[2], 3, &r),
           (int)ref_u8_slices(&u8s[0], 3, &u8s[3], 3, &r));
    printf("ov_i32: %d %d %d\n",
           (int)ref_i32_slices(&i32s[0], 2, &i32s[1], 2, &r),
           (int)ref_i32_slices(&i32s[0], 2, &i32s[2], 2, &r),
           (int)ref_two_refs(&i32s[0], 2, &i32s[0], 2, &r));
    printf("ov_i64: %d %d %d %d\n",
           (int)ref_i64_pair(&vals[0], &vals[0], &r),
           (int)ref_i64_pair(&vals[0], &vals[1], &vals[0]),
           (int)ref_i64_pair(&vals[0], &vals[1], &vals[1]),
           (int)ref_i64_pair(&vals[0], &vals[1], &vals[2]));
    // Work block overlap by 1 byte, adjacent (0 bytes), and 0-length slice at work block.
    printf("ov_work: %d %d %d\n",
           (int)ref_u8_slices(&u8s[0], 1, &work[63], 2, &r),
           (int)ref_u8_slices(&u8s[0], 1, &work[64], 2, &r),
           (int)ref_u8_slices(&u8s[0], 1, &work[0], 0, &r));

    // World block overlaps (start and end of block) and refused opening preserves open world.
    printf("open2: %d %d\n", (int)ref_open(blk, 256, 2, &w), (int)ref_push(w, 55, &r));
    printf("ov_w: %d %d %d %d\n",
           (int)ref_count(w, (int64_t *)w),
           (int)ref_count(w, (int64_t *)((char *)w + 248)),
           (int)ref_open(blk, 256, 2, (struct W **)blk),
           (int)ref_open(work, 128, 1, &w));
    // Refused openings (-3, -4, -6) must not close or change the open world w.
    int32_t ro1 = ref_open(blk, 256, 1, NULL);
    int32_t ro2 = ref_open(blk, 71, 1, &w);
    int32_t ro3 = ref_open(blk, 256, 1, (struct W **)blk);
    int64_t cnt = -1;
    int32_t rc_cnt = ref_count(w, &cnt);
    printf("keep_w: %d %d %d %d %" PRId64 "\n", (int)ro1, (int)ro2, (int)ro3, (int)rc_cnt, cnt);

    free(zero_blk);
    free(blk);
    free(work_buf);
    return 0;
}
`,
		wantStdout: "" +
			"pre: -2 -2\n" +
			"start_ref: -4 -4 -4 -8 -8 -3 -3 -3 -8 -4 -3\n" +
			"still_pre: -2 0\n" +
			"reenter: 0 -1 0 -1\n" +
			"i64_ref: -3 -3 -4 -3 -3 -4\n" +
			"sentinels: 111 222\n" +
			"slice_ref: -4 -4 -3 -3 0 -3 -3 -4\n" +
			"str_ref: -4 -4 -3 0 -4 -5 -5 -5 0 0 0\n" +
			"blk_ref: -4 -4 -4 -3 -3 -3 -3 0\n" +
			"w_ref: -3 -3 -4 -7\n" +
			"order: -3 -5 -7 -4 -3 -3 -5 -7\n" +
			"ov_u8: -6 0\n" +
			"ov_i32: -6 0 0\n" +
			"ov_i64: -6 -6 -6 0\n" +
			"ov_work: -6 0 0\n" +
			"open2: 0 0\n" +
			"ov_w: -6 -6 -6 -6\n" +
			"keep_w: -3 -4 -6 0 1\n",
		wantStops: nil,
		wantExit:  0,
	},

	// Case 4: Rule 35.6 (exact example: 66,915 / 66,916 and depths 711 / 712).
	{
		name: "start_stack_example_35_6",
		libs: []librarySource{
			{
				fileName:   "demo.chi",
				headerName: "demo.h",
				chiSrc: `export "demo_start"

export "demo_down" fn down(n: i64) -> i64 {
    if n == 0 {
        return 0
    }
    return down(n - 1) + 1
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_demo_start
#define CHIDOLI_HEADER_demo_start
#include <stdbool.h>
#include <stdint.h>
int32_t demo_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t demo_down(int64_t n, int64_t *result_);
#endif
`,
			},
		},
		cSrc: `#include "demo.h"
#include <inttypes.h>
#include <stdio.h>

int main(void) {
    int64_t r = -1;
    // 35.6: cost(down) = 345, R = 65536, R + 4*345 = 66916.
    printf("%d\n", (int)demo_start(NULL, 0, 66915));
    printf("%d\n", (int)demo_start(NULL, 0, 66916));
    int32_t rc0 = demo_down(0, &r);
    printf("%d %" PRId64 "\n", (int)rc0, r);
    printf("%d\n", (int)demo_down(1, &r));

    // 35.6: stack = 1048576 -> budget = 245760 -> 711 fits, 712 stops with 401.
    printf("%d\n", (int)demo_start(NULL, 0, 1048576));
    int32_t rc711 = demo_down(711, &r);
    printf("%d %" PRId64 "\n", (int)rc711, r);
    printf("%d\n", (int)demo_down(712, &r));
    return 0;
}
`,
		wantStdout: "" +
			"-8\n" +
			"0\n" +
			"0 0\n" +
			"401\n" +
			"0\n" +
			"0 711\n" +
			"401\n",
		wantStops: []expectedError{
			{code: "R0401", line: 7, column: 12},
			{code: "R0401", line: 7, column: 12},
		},
		wantExit: 0,
	},

	// Case 5: Rules 35.6, 10.4, 10.10.
	// Null work block, arenas of 8 and 9 bytes (35.6), one byte too large,
	// refused start changes nothing, second start keeps worlds open, pools made
	// and virtual clock go on across starts and after stops.
	{
		name: "starts_null_block_arenas_clock_and_pools",
		libs: []librarySource{
			{
				fileName:   "arenas.chi",
				headerName: "arenas.h",
				buildArgs:  []string{"--virtual-clock"},
				chiSrc: `struct Box {
    items: Pool[i64]
    saved: Handle[i64]
}

export "ar_start"

export "ar_zero_pool" fn zero_pool() -> i64 {
    arena a(0) {
        let p: Pool[i64] = alloc_pool(mut a, 0)
        return p.rows.len
    }
}

export "ar_single" fn single(n: i64) -> i64 {
    arena a(n) {
        return n
    }
}

export "ar_nested" fn nested(outer: i64, inner: i64) -> i64 {
    arena a(outer) {
        arena b(inner) {
            return outer + inner
        }
    }
}

export "ar_seq" fn seq(first: i64, second: i64) -> i64 {
    arena a(first) {}
    arena b(second) {}
    return first + second
}

export "ar_tick" fn tick() -> i64 {
    return clock_ns()
}

export "ar_open" fn open_box(mem: mut Arena, cap: i64) -> Box {
    return Box{items: alloc_pool(mut mem, cap), saved: zeroed()}
}

export "ar_insert" fn insert_box(b: mut Box, v: i64) -> i64 {
    b.saved = insert(mut b.items, v)
    return b.items.rows.len
}

export "ar_has_other_handle" fn has_other_handle(target: ref Box, source: ref Box) -> i64 {
    match get(target.items, source.saved) {
        Some(v) {
            return v
        }
        None {
            return 0
        }
    }
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_ar_start
#define CHIDOLI_HEADER_ar_start
#include <stdbool.h>
#include <stdint.h>
struct Box;
int32_t ar_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t ar_zero_pool(int64_t *result_);
int32_t ar_single(int64_t n, int64_t *result_);
int32_t ar_nested(int64_t outer, int64_t inner, int64_t *result_);
int32_t ar_seq(int64_t first, int64_t second, int64_t *result_);
int32_t ar_tick(int64_t *result_);
int32_t ar_open(void *mem, int64_t mem_len_, int64_t cap, struct Box **result_);
int32_t ar_insert(struct Box *b, int64_t v, int64_t *result_);
int32_t ar_has_other_handle(const struct Box *target, const struct Box *source, int64_t *result_);
#endif
`,
			},
		},
		cSrc: `#include "arenas.h"
#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>

int main(void) {
    void *work1 = malloc(64);
    void *work2 = malloc(64);
    void *b1 = malloc(256);
    void *b2 = malloc(256);
    void *b3 = malloc(256);
    if (!work1 || !work2 || !b1 || !b2 || !b3) {
        return 2;
    }
    int64_t r = 0;

    // Null work block: 0-byte arena with 0-cap pool succeeds, 1-byte arena -> 502 (35.6, 35.12).
    printf("null: %d %d %d\n",
           (int)ar_start(NULL, 0, 1048576),
           (int)ar_zero_pool(&r),
           (int)ar_single(1, &r));

    // 9-byte work block: nested 1+1 fits (0), single 9 fits (0), single 10 -> 502 (35.6).
    printf("blk9: %d %d %d %d\n",
           (int)ar_start(work1, 9, 1048576),
           (int)ar_nested(1, 1, &r),
           (int)ar_single(9, &r),
           (int)ar_single(10, &r));

    // 8-byte work block: nested 1+1 -> 502, single 8 -> 0, single 9 -> 502, -1 -> 501, seq 8+8 -> 0.
    printf("blk8: %d %d %d %d %d %d\n",
           (int)ar_start(work1, 8, 1048576),
           (int)ar_nested(1, 1, &r),
           (int)ar_single(8, &r),
           (int)ar_single(9, &r),
           (int)ar_single(-1, &r),
           (int)ar_seq(8, 8, &r));

    // Virtual clock and pool id before second start.
    int64_t t0 = -1, t1 = -1, t2 = -1;
    struct Box *box1 = NULL, *box2 = NULL, *box3 = NULL;
    printf("open1: %d %d %d %" PRId64 "\n",
           (int)ar_open(b1, 256, 2, &box1),
           (int)ar_insert(box1, 42, &r),
           (int)ar_tick(&t0), t0);

    // Refused start changes nothing (work block stays 8 bytes, box1 stays open).
    printf("refused_start: %d %d %d\n",
           (int)ar_start(work2, 64, 100),
           (int)ar_single(9, &r),
           (int)ar_has_other_handle(box1, box1, &r));
    printf("box1_val: %" PRId64 "\n", r);

    // Second start replaces work block; box1 stays open; clock and pool ids go on.
    printf("start2: %d %d %d %" PRId64 "\n",
           (int)ar_start(work2, 64, 1048576),
           (int)ar_single(64, &r),
           (int)ar_tick(&t1), t1);
    int64_t match12 = -1, match13 = -1;
    printf("pool_ids: %d %d %" PRId64 "\n",
           (int)ar_open(b2, 256, 2, &box2),
           (int)ar_has_other_handle(box2, box1, &match12), match12);

    // After a stop, clock and pool ids still go on.
    printf("after_stop: %d %d %" PRId64 " %d %d %" PRId64 "\n",
           (int)ar_single(65, &r),
           (int)ar_tick(&t2), t2,
           (int)ar_open(b3, 256, 2, &box3),
           (int)ar_has_other_handle(box3, box1, &match13), match13);

    free(b3);
    free(b2);
    free(b1);
    free(work2);
    free(work1);
    return 0;
}
`,
		wantStdout: "" +
			"null: 0 0 502\n" +
			"blk9: 0 0 0 502\n" +
			"blk8: 0 502 0 502 501 0\n" +
			"open1: 0 0 0 0\n" +
			"refused_start: -8 502 0\n" +
			"box1_val: 42\n" +
			"start2: 0 0 0 1000\n" +
			"pool_ids: 0 0 0\n" +
			"after_stop: 502 0 2000 0 0 0\n",
		wantStops: []expectedError{
			{code: "R0502", line: 16, column: 5},
			{code: "R0502", line: 16, column: 5},
			{code: "R0502", line: 23, column: 9},
			{code: "R0502", line: 16, column: 5},
			{code: "R0501", line: 16, column: 5},
			{code: "R0502", line: 16, column: 5},
			{code: "R0502", line: 16, column: 5},
		},
		wantExit: 0,
	},

	// Case 6: Rules 35.3, 35.7, 35.8, 35.10.
	// Worlds closed by a stop, opened again (same type and another type), two
	// worlds closed by one stop, a world passed as ref stays open, a moved
	// world, and a world of another type.
	{
		name: "worlds_lifecycle",
		libs: []librarySource{
			{
				fileName:   "worlds.chi",
				headerName: "worlds.h",
				chiSrc: `struct WorldA {
    p: Pool[i64]
    tag: i64
}

struct WorldB {
    q: Pool[i32]
    tag: i32
}

export "w_start"

export "w_open_a" fn open_a(mem: mut Arena, cap: i64, tag: i64) -> WorldA {
    return WorldA{p: alloc_pool(mut mem, cap), tag: tag}
}

export "w_open_b" fn open_b(mem: mut Arena, cap: i64, tag: i32) -> WorldB {
    return WorldB{q: alloc_pool(mut mem, cap), tag: tag}
}

export "w_get_a" fn get_a(w: ref WorldA) -> i64 {
    return w.tag
}

export "w_get_b" fn get_b(w: ref WorldB) -> i32 {
    return w.tag
}

export "w_stop_one" fn stop_one(w: mut WorldA) -> i64 {
    w.tag = 999
    assert(false)
    return w.tag
}

export "w_stop_two" fn stop_two(a: mut WorldA, b: mut WorldA) -> i64 {
    assert(false)
    return a.tag + b.tag
}

export "w_ref_mut_stop" fn ref_mut_stop(r: ref WorldA, m: mut WorldA) -> i64 {
    assert(false)
    return r.tag + m.tag
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_w_start
#define CHIDOLI_HEADER_w_start
#include <stdbool.h>
#include <stdint.h>
struct WorldA;
struct WorldB;
int32_t w_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t w_open_a(void *mem, int64_t mem_len_, int64_t cap, int64_t tag, struct WorldA **result_);
int32_t w_open_b(void *mem, int64_t mem_len_, int64_t cap, int32_t tag, struct WorldB **result_);
int32_t w_get_a(const struct WorldA *w, int64_t *result_);
int32_t w_get_b(const struct WorldB *w, int32_t *result_);
int32_t w_stop_one(struct WorldA *w, int64_t *result_);
int32_t w_stop_two(struct WorldA *a, struct WorldA *b, int64_t *result_);
int32_t w_ref_mut_stop(const struct WorldA *r, struct WorldA *m, int64_t *result_);
#endif
`,
			},
		},
		cSrc: `#include "worlds.h"
#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

int main(void) {
    void *b1 = malloc(512);
    void *b2 = malloc(512);
    void *b3 = malloc(512);
    void *moved = malloc(512);
    if (!b1 || !b2 || !b3 || !moved) {
        return 2;
    }
    struct WorldA *a1 = NULL, *a2 = NULL, *a3 = NULL;
    struct WorldB *wb = NULL;
    int64_t v64 = 0;
    int32_t v32 = 0;

    printf("init: %d %d %d %d\n",
           (int)w_start(NULL, 0, 1048576),
           (int)w_open_a(b1, 512, 2, 10, &a1),
           (int)w_open_a(b2, 512, 2, 20, &a2),
           (int)w_open_a(b3, 512, 2, 30, &a3));

    // Closed by a stop -> -7, then opened again -> 0.
    printf("stop1: %d %d %d %d %" PRId64 "\n",
           (int)w_stop_one(a1, &v64),
           (int)w_get_a(a1, &v64),
           (int)w_open_a(b1, 512, 2, 11, &a1),
           (int)w_get_a(a1, &v64), v64);

    // Two worlds closed by one stop -> both -7.
    printf("stop2: %d %d %d\n",
           (int)w_stop_two(a1, a2, &v64),
           (int)w_get_a(a1, &v64),
           (int)w_get_a(a2, &v64));

    // World passed as ref stays open when mut world is closed by stop.
    printf("ref_stays: %d %d %d %d %" PRId64 "\n",
           (int)w_open_a(b1, 512, 2, 12, &a1),
           (int)w_ref_mut_stop(a3, a1, &v64),
           (int)w_get_a(a1, &v64),
           (int)w_get_a(a3, &v64), v64);

    // Moved world (32-byte head copied to another aligned address) -> -7.
    memcpy(moved, b3, 32);
    printf("moved: %d\n", (int)w_get_a((const struct WorldA *)moved, &v64));

    // Reopen b1 as another type WorldB, then pass WorldB as WorldA -> -7.
    printf("other_type: %d %d %" PRId32 " %d\n",
           (int)w_open_b(b1, 512, 2, 77, &wb),
           (int)w_get_b(wb, &v32), v32,
           (int)w_get_a((const struct WorldA *)wb, &v64));

    free(moved);
    free(b3);
    free(b2);
    free(b1);
    return 0;
}
`,
		wantStdout: "" +
			"init: 0 0 0 0\n" +
			"stop1: 301 -7 0 0 11\n" +
			"stop2: 301 -7 -7\n" +
			"ref_stays: 0 301 -7 0 30\n" +
			"moved: -7\n" +
			"other_type: 0 0 77 -7\n",
		wantStops: []expectedError{
			{code: "R0301", line: 31, column: 5},
			{code: "R0301", line: 36, column: 5},
			{code: "R0301", line: 41, column: 5},
		},
		wantExit: 0,
	},

	// Case 7: Rules 35.7, 35.8, 11.2, 12.4, 13.2, 34.4, 34.6.
	// Every triggerable stop code of 11.2, stop lines on stderr, attempt that
	// catches a stop, arenas free again after a stop, what mut wrote before a
	// stop stays, and output that fails (-103) directly and inside an attempt.
	{
		name: "stops_attempts_arenas_mut_and_output_fail",
		libs: []librarySource{
			{
				fileName:   "stops.chi",
				headerName: "stops.h",
				chiSrc: `struct State {
    p: Pool[i64]
}

fn recurse(n: i64) -> i64 {
    if n == 0 {
        return 0
    }
    return recurse(n - 1) + 1
}

fn fail_div(x: mut i64) -> i64 {
    x = 123
    let z: i64 = 0
    return 1 / z
}

fn do_print() -> i64 {
    print(1)
    return 1
}

export "st_start"

export "st_open" fn open_state(mem: mut Arena, cap: i64) -> State {
    return State{p: alloc_pool(mut mem, cap)}
}

export "st_ping" fn ping_state(s: ref State) -> i64 {
    return s.p.rows.len
}

export "st_trigger" fn trigger(kind: i32, out_x: mut i64, out_arr: mut []i64) -> i64 {
    if kind == 1 {
        let hi: i64 = 9223372036854775807
        return hi + 1
    }
    if kind == 2 {
        let z: i64 = 0
        return 1 / z
    }
    if kind == 3 {
        let x: i64 = 1
        let sh: u64 = 64
        return x << sh
    }
    if kind == 4 {
        let neg: i64 = -1
        return i64(u8(neg))
    }
    if kind == 5 {
        let arr: [2]i64 = [1, 2]
        let idx: i64 = 2
        return arr[idx]
    }
    if kind == 6 {
        out_x = 77
        if out_arr.len > 0 {
            out_arr[0] = 88
        }
        assert(false)
    }
    if kind == 7 {
        return recurse(100000)
    }
    if kind == 8 {
        let neg: i64 = -1
        arena a(neg) {}
    }
    if kind == 9 {
        arena a(512) {}
    }
    if kind == 10 {
        arena a(8) {
            let s: []i64 = alloc_zeroed(mut a, 10)
            return s.len
        }
    }
    if kind == 11 {
        arena a(64) {
            var l: List[i64] = alloc_list(mut a, 1)
            append(mut l, 1)
            append(mut l, 2)
        }
    }
    if kind == 12 {
        arena a(64) {
            let bad: [1]u8 = [255]
            let s = copy_string(mut a, bad)
            return s.len
        }
    }
    if kind == 13 {
        arena a(128) {
            var p: Pool[i64] = alloc_pool(mut a, 1)
            let h1 = insert(mut p, 1)
            let h2 = insert(mut p, 2)
        }
    }
    if kind == 14 {
        arena a(256) {
            var m: Map[i64, i64] = alloc_map(mut a, 1)
            let o1 = put(mut m, 1, 1)
            let o2 = put(mut m, 2, 2)
        }
    }
    if kind == 15 {
        arena a(256) {
            var p: Pool[i64] = alloc_pool(mut a, 1)
            var sv: Saves[Pool[i64]] = alloc_saves(mut a, p, 1)
            restore(mut p, sv, 0)
        }
    }
    if kind == 16 {
        arena a(256) {
            var p1: Pool[i64] = alloc_pool(mut a, 1)
            var p2: Pool[i64] = alloc_pool(mut a, 1)
            var sv: Saves[Pool[i64]] = alloc_saves(mut a, p1, 1)
            save(mut sv, 0, p2)
        }
    }
    return 0
}

export "st_caught" fn caught(x: mut i64) -> i64 {
    arena a(64) {
        match attempt(mut a, fail_div(mut x)) {
            Ok(v) {
                return v
            }
            Err(stop) {
                return stop.code
            }
        }
    }
}

export "st_arena_stop" fn arena_stop() -> i64 {
    arena a(256) {
        assert(false)
    }
    return 0
}

export "st_arena_ok" fn arena_ok() -> i64 {
    arena a(256) {
        return 1
    }
}

export "st_print_world" fn print_world(s: mut State, x: mut i64) -> i64 {
    x = 55
    print(1)
    return 1
}

export "st_print_attempt" fn print_attempt() -> i64 {
    arena a(64) {
        match attempt(mut a, do_print()) {
            Ok(v) {
                return v
            }
            Err(stop) {
                return stop.code
            }
        }
    }
}

export "st_after" fn after_fail() -> i64 {
    return 42
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_st_start
#define CHIDOLI_HEADER_st_start
#include <stdbool.h>
#include <stdint.h>
struct State;
int32_t st_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t st_open(void *mem, int64_t mem_len_, int64_t cap, struct State **result_);
int32_t st_ping(const struct State *s, int64_t *result_);
int32_t st_trigger(int32_t kind, int64_t *out_x, int64_t *out_arr, int64_t out_arr_len_, int64_t *result_);
int32_t st_caught(int64_t *x, int64_t *result_);
int32_t st_arena_stop(int64_t *result_);
int32_t st_arena_ok(int64_t *result_);
int32_t st_print_world(struct State *s, int64_t *x, int64_t *result_);
int32_t st_print_attempt(int64_t *result_);
int32_t st_after(int64_t *result_);
#endif
`,
			},
		},
		cSrc: `#define _POSIX_C_SOURCE 200809L
#include "stops.h"
#include <inttypes.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>

int main(void) {
    void *work = malloc(256);
    void *blk = malloc(256);
    if (!work || !blk) {
        return 2;
    }
    printf("start: %d\n", (int)st_start(work, 256, 1048576));

    // All 16 triggerable stop codes of 11.2.
    int64_t x = 10;
    int64_t arr[1] = {20};
    int64_t res = 999;
    printf("codes:");
    for (int32_t k = 1; k <= 16; k++) {
        printf(" %d", (int)st_trigger(k, &x, arr, 1, &res));
    }
    printf("\n");
    // What mut wrote before kind==6 stop stays; result_ is untouched (35.7, 35.8).
    printf("mut_kept: %" PRId64 " %" PRId64 " %" PRId64 "\n", x, arr[0], res);

    // Attempt catches stop -> call returns 0, x restored to 5 (35.8, 34.4).
    int64_t cx = 5;
    int64_t cres = 0;
    printf("caught: %d %" PRId64 " %" PRId64 "\n", (int)st_caught(&cx, &cres), cx, cres);

    // Arenas free again after a stop (35.8).
    int64_t ar1 = 0, ar2 = 0;
    printf("arena_free: %d %d %" PRId64 "\n",
           (int)st_arena_stop(&ar1), (int)st_arena_ok(&ar2), ar2);

    // Output failure (-103) directly and inside an attempt (35.8, 12.4).
    struct State *st = NULL;
    int32_t rc_open = st_open(blk, 256, 1, &st);
    fflush(stdout);
    int saved_out = dup(1);
    if (saved_out < 0) {
        return 2;
    }
    signal(SIGPIPE, SIG_IGN);
    int pfd[2];
    if (pipe(pfd) != 0) {
        return 2;
    }
    close(pfd[0]);
    if (dup2(pfd[1], 1) < 0) {
        return 2;
    }
    close(pfd[1]);

    int64_t px = 11, pres = 888, ares = 777;
    int32_t rc_p1 = st_print_world(st, &px, &pres);
    int32_t rc_ping = st_ping(st, &ares);
    int32_t rc_p2 = st_print_attempt(&ares);

    if (dup2(saved_out, 1) < 0) {
        return 2;
    }
    close(saved_out);

    int64_t after = 0;
    int32_t rc_after = st_after(&after);
    printf("out_fail: %d %d %" PRId64 " %" PRId64 " %d %d %" PRId64 " %d %" PRId64 "\n",
           (int)rc_open, (int)rc_p1, px, pres, (int)rc_ping,
           (int)rc_p2, ares, (int)rc_after, after);

    free(blk);
    free(work);
    return 0;
}
`,
		wantStdout: "" +
			"start: 0\n" +
			"codes: 101 102 103 104 201 301 401 501 502 503 504 505 506 508 509 510\n" +
			"mut_kept: 77 88 999\n" +
			"caught: 0 5 102\n" +
			"arena_free: 301 0 1\n" +
			"out_fail: 0 -103 55 888 -7 -103 777 0 42\n",
		wantStops: []expectedError{
			{code: "R0101", line: 36, column: 19},
			{code: "R0102", line: 40, column: 18},
			{code: "R0103", line: 45, column: 18},
			{code: "R0104", line: 49, column: 20},
			{code: "R0201", line: 54, column: 19},
			{code: "R0301", line: 61, column: 9},
			{code: "R0401", line: 9, column: 12},
			{code: "R0501", line: 68, column: 9},
			{code: "R0502", line: 71, column: 9},
			{code: "R0503", line: 75, column: 28},
			{code: "R0504", line: 83, column: 13},
			{code: "R0505", line: 89, column: 21},
			{code: "R0506", line: 97, column: 22},
			{code: "R0508", line: 104, column: 22},
			{code: "R0509", line: 111, column: 13},
			{code: "R0510", line: 119, column: 13},
			{code: "R0102", line: 15, column: 14},
			{code: "R0301", line: 140, column: 9},
		},
		wantExit: 0,
	},

	// Case 8: Rules 35.4, 35.7, 35.8, 35.9, 35.10.
	// Object file symbols checked with `nm`; two libraries linked into one C
	// program with independent starts, clocks, worlds, and cross-library calls.
	{
		name: "object_symbols_and_two_libraries",
		libs: []librarySource{
			{
				fileName:       "liba.chi",
				headerName:     "liba.h",
				buildArgs:      []string{"--virtual-clock"},
				wantDefined:    []string{"liba_start", "liba_open", "liba_tick", "liba_read", "liba_call_ext"},
				allowedExterns: []string{"bridge_cb"},
				chiSrc: `struct WorldA {
    p: Pool[i64]
    val: i64
}

extern "bridge_cb" fn bridge_cb() -> i32

fn helper(x: i64) -> i64 {
    return x + 1
}

export "liba_start"

export "liba_open" fn open_a(mem: mut Arena, cap: i64, val: i64) -> WorldA {
    return WorldA{p: alloc_pool(mut mem, cap), val: helper(val)}
}

export "liba_tick" fn tick_a() -> i64 {
    return clock_ns()
}

export "liba_read" fn read_a(w: ref WorldA) -> i64 {
    return w.val
}

export "liba_call_ext" fn call_ext() -> i32 {
    return bridge_cb()
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_liba_start
#define CHIDOLI_HEADER_liba_start
#include <stdbool.h>
#include <stdint.h>
struct WorldA;
int32_t bridge_cb(void);
int32_t liba_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t liba_open(void *mem, int64_t mem_len_, int64_t cap, int64_t val, struct WorldA **result_);
int32_t liba_tick(int64_t *result_);
int32_t liba_read(const struct WorldA *w, int64_t *result_);
int32_t liba_call_ext(int32_t *result_);
#endif
`,
			},
			{
				fileName:    "libb.chi",
				headerName:  "libb.h",
				buildArgs:   []string{"--virtual-clock"},
				wantDefined: []string{"libb_start", "libb_open", "libb_tick", "libb_read", "libb_stop"},
				chiSrc: `struct WorldB {
    p: Pool[i64]
    val: i64
}

fn helper(x: i64) -> i64 {
    return x + 2
}

export "libb_start"

export "libb_open" fn open_b(mem: mut Arena, cap: i64, val: i64) -> WorldB {
    return WorldB{p: alloc_pool(mut mem, cap), val: helper(val)}
}

export "libb_tick" fn tick_b() -> i64 {
    return clock_ns()
}

export "libb_read" fn read_b(w: ref WorldB) -> i64 {
    return w.val
}

export "libb_stop" fn stop_b(w: mut WorldB) -> i64 {
    assert(false)
    return w.val
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_libb_start
#define CHIDOLI_HEADER_libb_start
#include <stdbool.h>
#include <stdint.h>
struct WorldB;
int32_t libb_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t libb_open(void *mem, int64_t mem_len_, int64_t cap, int64_t val, struct WorldB **result_);
int32_t libb_tick(int64_t *result_);
int32_t libb_read(const struct WorldB *w, int64_t *result_);
int32_t libb_stop(struct WorldB *w, int64_t *result_);
#endif
`,
			},
		},
		cSrc: `#include "liba.h"
#include "libb.h"
#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>

static int64_t cb_b_clock = -1;

int32_t bridge_cb(void) {
    // Calling liba from inside liba's extern -> -1 (35.7);
    // calling libb from inside liba's extern -> 0 (35.9).
    int64_t dummy = 0;
    int32_t ra = liba_tick(&dummy);
    int32_t rb = libb_tick(&cb_b_clock);
    if (ra != -1 || rb != 0) {
        return -99;
    }
    return 1;
}

int main(void) {
    void *ba = malloc(256);
    void *bb = malloc(256);
    if (!ba || !bb) {
        return 2;
    }
    int64_t t = 0;

    // Starting liba does not start libb.
    printf("starts: %d %d %d\n",
           (int)liba_start(NULL, 0, 1048576),
           (int)libb_tick(&t),
           (int)libb_start(NULL, 0, 1048576));

    struct WorldA *wa = NULL;
    struct WorldB *wb = NULL;
    int64_t va = 0, vb = 0;
    printf("open: %d %d %d %" PRId64 " %d %" PRId64 "\n",
           (int)liba_open(ba, 256, 1, 10, &wa),
           (int)libb_open(bb, 256, 1, 20, &wb),
           (int)liba_read(wa, &va), va,
           (int)libb_read(wb, &vb), vb);

    // World of another library -> -7 (35.7).
    printf("cross_world: %d %d\n",
           (int)liba_read((const struct WorldA *)wb, &va),
           (int)libb_read((const struct WorldB *)wa, &vb));

    // Independent virtual clocks (35.6).
    int64_t ta0 = -1, tb0 = -1, ta1 = -1;
    printf("clocks: %d %" PRId64 " %d %" PRId64 " %d %" PRId64 "\n",
           (int)liba_tick(&ta0), ta0,
           (int)libb_tick(&tb0), tb0,
           (int)liba_tick(&ta1), ta1);

    // Extern function called by liba may call libb, but not liba (35.7, 35.9).
    int32_t ext_res = 0;
    printf("cb: %d %d %" PRId64 "\n",
           (int)liba_call_ext(&ext_res), (int)ext_res, cb_b_clock);

    // Stop in libb closes wb, leaves wa open (35.8).
    printf("stop_b: %d %d %d %" PRId64 "\n",
           (int)libb_stop(wb, &vb),
           (int)libb_read(wb, &vb),
           (int)liba_read(wa, &va), va);

    free(bb);
    free(ba);
    return 0;
}
`,
		wantStdout: "" +
			"starts: 0 -2 0\n" +
			"open: 0 0 0 11 0 22\n" +
			"cross_world: -7 -7\n" +
			"clocks: 0 0 0 0 0 1000\n" +
			"cb: 0 1 1000\n" +
			"stop_b: 301 -7 0 11\n",
		stopBase: "libb.chi",
		wantStops: []expectedError{
			{code: "R0301", line: 25, column: 5},
		},
		wantExit: 0,
	},
}

// stopAnchorPrefixes maps each stop code in 11.2 used by libraryCallCases to
// the token prefixes allowed at its reported line and column.
var stopAnchorPrefixes = map[string][]string{
	"R0101": {"+"},
	"R0102": {"/"},
	"R0103": {"<<"},
	"R0104": {"u8"},
	"R0201": {"["},
	"R0301": {"assert"},
	"R0401": {"down", "recurse"},
	"R0501": {"arena", "alloc_pool"},
	"R0502": {"arena"},
	"R0503": {"alloc_pool", "alloc_zeroed"},
	"R0504": {"append"},
	"R0505": {"copy_string"},
	"R0506": {"insert"},
	"R0508": {"put"},
	"R0509": {"restore"},
	"R0510": {"save"},
}

func checkStopAnchors(t *testing.T, tc libraryCallCase) {
	t.Helper()
	if len(tc.wantStops) == 0 {
		return
	}
	base := tc.stopBase
	if base == "" {
		base = tc.libs[0].fileName
	}
	var src string
	for _, lib := range tc.libs {
		if lib.fileName == base {
			src = lib.chiSrc
			break
		}
	}
	lines := strings.Split(src, "\n")
	for i, s := range tc.wantStops {
		if s.line < 1 || s.line > len(lines) {
			t.Errorf("stop %d (%s): line %d out of range 1..%d", i, s.code, s.line, len(lines))
			continue
		}
		line := lines[s.line-1]
		if s.column < 1 || s.column > len(line) {
			t.Errorf("stop %d (%s): col %d out of range for line %d %q", i, s.code, s.column, s.line, line)
			continue
		}
		rest := line[s.column-1:]
		matched := false
		for _, pfx := range stopAnchorPrefixes[s.code] {
			if strings.HasPrefix(rest, pfx) {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("stop %d (%s) at %s:%d:%d points to %q, want one of %v", i, s.code, base, s.line, s.column, rest, stopAnchorPrefixes[s.code])
		}
	}
}

// TestLibraryTestProgramsCompile verifies every .chi library and C test program
// in libraryHeaderCases and libraryCallCases without needing `build --library`:
// each .chi file passes `chidoli check` and `chidoli fmt --check`, every
// expected stop anchor points to the right token (11.2), and each C program
// compiles cleanly with `-std=c11 -Wall -Wextra -Werror` against a hand-written
// 35.5 header.
func TestLibraryTestProgramsCompile(t *testing.T) {
	runner, listed := setupLayoutSectionTest(t, "35")
	ccs := requireCCompilers(t)

	for _, hc := range libraryHeaderCases {
		hc := hc
		t.Run("header_"+hc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCLIFile(t, filepath.Join(dir, "lib.chi"), hc.src)
			failListed(t, listed, checkCleanSuccess(runner, runner.execCmd(dir, runner.bin, "check", "lib.chi"), "check"))
			failListed(t, listed, runner.checkBuildOK(runner.execCmd(dir, runner.bin, "fmt", "--check", "lib.chi"), "fmt --check", "lib.chi"))

			writeCLIFile(t, filepath.Join(dir, "lib.h"), hc.want)
			cPath := filepath.Join(dir, "check.c")
			writeCLIFile(t, cPath, "#include \"lib.h\"\n#include \"lib.h\"\n")
			for _, cc := range ccs {
				ccRes := runner.execCmd(dir, cc.path, "-std=c11", "-Wall", "-Wextra", "-Werror", "-pedantic", "-fsyntax-only", cPath)
				failListed(t, listed, runner.checkBuildOK(ccRes, cc.name+" -std=c11", "check.c"))
			}
		})
	}

	for _, tc := range libraryCallCases {
		tc := tc
		t.Run("calls_"+tc.name, func(t *testing.T) {
			t.Parallel()
			checkStopAnchors(t, tc)
			dir := t.TempDir()
			for _, lib := range tc.libs {
				writeCLIFile(t, filepath.Join(dir, lib.fileName), lib.chiSrc)
				failListed(t, listed, checkCleanSuccess(runner, runner.execCmd(dir, runner.bin, "check", lib.fileName), "check"))
				failListed(t, listed, runner.checkBuildOK(runner.execCmd(dir, runner.bin, "fmt", "--check", lib.fileName), "fmt --check", lib.fileName))
				writeCLIFile(t, filepath.Join(dir, lib.headerName), lib.handHeader)
			}
			cPath := filepath.Join(dir, "main.c")
			writeCLIFile(t, cPath, tc.cSrc)
			for _, cc := range ccs {
				objPath := filepath.Join(dir, cc.name+"_main.o")
				ccRes := runner.execCmd(dir, cc.path, "-std=c11", "-Wall", "-Wextra", "-Werror", "-c", cPath, "-o", objPath)
				failListed(t, listed, runner.checkBuildOK(ccRes, cc.name+" -std=c11", "main.c"))
			}
		})
	}
}

// TestCompilerLibraryCalls checks rules 35.4 to 35.10 and 35.12 by building
// libraries with `chidoli build --library`, generating headers with
// `chidoli check --c-header`, compiling and linking C programs with Clang (and
// real GCC where installed; see isRealGCC in cheader_test.go, since on macOS
// `gcc` is Clang), running them with a time limit, and checking exact stdout,
// stderr and exit code.
func TestCompilerLibraryCalls(t *testing.T) {
	runner, listed := setupLayoutSectionTest(t, "35")
	needsLibrary(t)
	ccs := requireCCompilers(t)

	for _, tc := range libraryCallCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, cc := range ccs {
				cc := cc
				t.Run(cc.name, func(t *testing.T) {
					runLibraryCallCase(t, runner, listed, cc, tc)
				})
			}
		})
	}
}
