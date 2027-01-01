package tests

import (
	"fmt"
	"os"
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

type cSource struct {
	fileName string
	src      string
}

type libraryCallCase struct {
	name       string
	libs       []librarySource
	cSrc       string
	extraC     []cSource
	wantStdout string
	wantStops  []expectedError
	stopBase   string // base filename for checkStopDiagnostics when wantStops is non-empty
	wantExit   int
	// needsPthread adds -pthread when compiling and linking main.c.
	needsPthread bool
	// noSanitize omits the case from the AddressSanitizer build (R0401, the 35.6
	// example, and stack-pattern measurements of 14.7 and 35.12).
	noSanitize bool
	// sanWantStdout and sanWantStops, when set, replace wantStdout and
	// wantStops in the AddressSanitizer build (where CHIDOLI_SANITIZED omits
	// R0401 per 14.7).
	sanWantStdout string
	sanWantStops  []expectedError
	// needsLocale names a locale (such as de_DE) that localedef generates on
	// Linux if the program finds none with the decimal point it needs and
	// prints NO_LOCALE. The case fails on Linux CI if none can be had, and
	// logs an omission elsewhere.
	needsLocale string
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
	// Clang on macOS makes calls of it from loops that fill a slice.
	"memset_pattern16": true,
	"snprintf":         true,
	"sprintf":          true,
	"sqrt":             true,
	"sqrtf":            true,
	"strcpy":           true,
	"strlen":           true,
	"trunc":            true,
	"truncf":           true,
	"write":            true,
	"writev":           true,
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
	seenExtern := make(map[string]bool, len(allowedExterns))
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
			if externSet[sym] {
				seenExtern[sym] = true
				continue
			}
			if strings.HasPrefix(sym, "_") || allowedLibraryCSymbols[sym] {
				continue
			}
			return fmt.Errorf("%s references disallowed undefined symbol %q (35.4)", objName, sym)
		}
		gotDefined = append(gotDefined, sym)
	}

	var missingExterns []string
	for _, name := range allowedExterns {
		if !seenExtern[name] {
			missingExterns = append(missingExterns, name)
		}
	}
	if len(missingExterns) > 0 {
		sort.Strings(missingExterns)
		return fmt.Errorf("%s missing required undefined external symbols %v (19.3, 35.4)", objName, missingExterns)
	}

	sort.Strings(gotDefined)
	want := append([]string(nil), wantDefined...)
	sort.Strings(want)
	if strings.Join(gotDefined, ",") != strings.Join(want, ",") {
		return fmt.Errorf("%s defined external symbols = %v, want %v (35.4)", objName, gotDefined, want)
	}
	return nil
}

func runProgramCheckingLocale(t *testing.T, r testRunner, listed bool, label, dir string, env []string, tc libraryCallCase) (execResult, bool) {
	t.Helper()
	progPath := filepath.Join(dir, "prog")
	runRes := r.execCmdEnv(dir, env, progPath)
	if err := r.checkExecOK(runRes, tc.wantExit, label, nil); err != nil {
		failListed(t, listed, err)
		return runRes, false
	}
	if tc.needsLocale == "" || runRes.stdout != "NO_LOCALE\n" {
		return runRes, true
	}
	if runtime.GOOS == "linux" {
		if localedef, err := exec.LookPath("localedef"); err == nil {
			locDir := filepath.Join(dir, "loc")
			if err := os.MkdirAll(locDir, 0o755); err == nil {
				genRes := r.execCmd(dir, localedef, "-i", tc.needsLocale, "-f", "UTF-8", filepath.Join(locDir, tc.needsLocale+".UTF-8"))
				if genRes.startErr == nil && !genRes.timedOut && genRes.exitCode == 0 {
					locEnv := append([]string(nil), env...)
					locEnv = append(locEnv, "LOCPATH="+locDir)
					runRes = r.execCmdEnv(dir, locEnv, progPath)
					if err := r.checkExecOK(runRes, tc.wantExit, label+" (LOCPATH)", nil); err != nil {
						failListed(t, listed, err)
						return runRes, false
					}
					if runRes.stdout != "NO_LOCALE\n" {
						return runRes, true
					}
				}
			}
		}
	}
	if isLinuxCI() {
		failListed(t, listed, fmt.Errorf("%s: no locale with the decimal point of %s available on Linux CI", label, tc.needsLocale))
		return runRes, false
	}
	t.Logf("no locale with the decimal point of %s installed; leaving out the check", tc.needsLocale)
	return runRes, false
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
		if hdrRes.stdout != lib.handHeader {
			failListed(t, listed, fmt.Errorf("check --c-header %s mismatch:\n%s", lib.fileName, diffOutput(lib.handHeader, hdrRes.stdout)))
			return
		}
		writeCLIFile(t, filepath.Join(dir, lib.headerName), hdrRes.stdout)
		objPaths = append(objPaths, objName)
	}

	writeCLIFile(t, filepath.Join(dir, "main.c"), tc.cSrc)
	ccArgs := []string{"-std=c11", "-Wall", "-Wextra", "-Werror"}
	if tc.needsPthread {
		ccArgs = append(ccArgs, "-pthread")
	}
	ccArgs = append(ccArgs, "main.c")
	for _, ec := range tc.extraC {
		writeCLIFile(t, filepath.Join(dir, ec.fileName), ec.src)
		ccArgs = append(ccArgs, ec.fileName)
	}
	ccArgs = append(ccArgs, objPaths...)
	ccArgs = append(ccArgs, "-lm", "-o", "prog")
	ccRes := r.execCmd(dir, cc.path, ccArgs...)
	if err := r.checkBuildOK(ccRes, cc.name+" -std=c11", "main.c"); err != nil {
		failListed(t, listed, err)
		return
	}

	runRes, ok := runProgramCheckingLocale(t, r, listed, "prog ("+cc.name+")", dir, nil, tc)
	if !ok {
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

type librarySanitizeMode int

const (
	libSanASan librarySanitizeMode = iota
	libSanUBSan
)

func (m librarySanitizeMode) String() string {
	switch m {
	case libSanASan:
		return "asan"
	case libSanUBSan:
		return "ubsan"
	default:
		return "unknown"
	}
}

// librarySanitizeCCFlags returns the C compiler flags of rules 35.10 and 14.9
// (sharing the common flags with asanCCFlags) for either AddressSanitizer or
// UndefinedBehaviorSanitizer, plus object-file flags (-pthread -c -fPIC).
func librarySanitizeCCFlags(mode librarySanitizeMode, ccName, goos, goarch string) ([]string, error) {
	var kind ccKind
	switch ccName {
	case "clang":
		kind = ccClang
	case "gcc":
		kind = ccGCC
	default:
		return nil, fmt.Errorf("unknown C compiler %q for library sanitizer flags (35.10)", ccName)
	}
	base, err := asanCCFlags(kind, goos, goarch)
	if err != nil {
		return nil, err
	}
	flags := make([]string, 0, len(base)+5)
	for _, f := range base {
		if mode == libSanUBSan && f == "-fsanitize=address" {
			continue
		}
		flags = append(flags, f)
	}
	flags = append(flags, "-pthread", "-c", "-fPIC")
	switch mode {
	case libSanASan:
		flags = append(flags, "-fno-sanitize-recover=all")
	case libSanUBSan:
		flags = append(flags, "-fsanitize=undefined,float-cast-overflow", "-fno-sanitize-recover=all")
	default:
		return nil, fmt.Errorf("unknown library sanitizer mode %d", mode)
	}
	return flags, nil
}

// sanThreadRunnerC runs the test program's body (compiled with
// -Dmain=chidoli_test_main) on a thread with the 8 GiB stack of 14.7 (35.10).
const sanThreadRunnerC = `#include <pthread.h>
#include <stddef.h>

int chidoli_test_main(void);

struct chidoli_san_ctx {
    int rc;
};

static void *chidoli_san_entry(void *arg) {
    struct chidoli_san_ctx *ctx = (struct chidoli_san_ctx *)arg;
    ctx->rc = chidoli_test_main();
    return NULL;
}

int main(void) {
    pthread_attr_t attr;
    if (pthread_attr_init(&attr) != 0) {
        return 2;
    }
    if (pthread_attr_setstacksize(&attr, (size_t)8 * 1024 * 1024 * 1024) != 0) {
        pthread_attr_destroy(&attr);
        return 2;
    }
    struct chidoli_san_ctx ctx;
    ctx.rc = 2;
    pthread_t th;
    if (pthread_create(&th, &attr, chidoli_san_entry, &ctx) != 0) {
        pthread_attr_destroy(&attr);
        return 2;
    }
    pthread_join(th, NULL);
    pthread_attr_destroy(&attr);
    return ctx.rc;
}
`

func runLibraryCallCaseSanitized(t *testing.T, r testRunner, listed bool, cc detectedCC, mode librarySanitizeMode, tc libraryCallCase) {
	t.Helper()
	dir := t.TempDir()
	ccEnv := []string{"CC=" + cc.path}
	sanFlags, err := librarySanitizeCCFlags(mode, cc.name, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		failListed(t, listed, err)
		return
	}
	var objPaths []string

	for _, lib := range tc.libs {
		writeCLIFile(t, filepath.Join(dir, lib.fileName), lib.chiSrc)
		stem := strings.TrimSuffix(lib.fileName, ".chi")
		cName := stem + ".emit.c"
		objName := stem + ".san.o"
		args := append([]string{"build", "--library", "--emit-c", cName}, lib.buildArgs...)
		args = append(args, lib.fileName)
		buildRes := r.execCmdEnv(dir, ccEnv, r.bin, args...)
		if err := r.checkBuildOK(buildRes, "build --library --emit-c ("+cc.name+" "+mode.String()+")", lib.fileName); err != nil {
			failListed(t, listed, err)
			return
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

		cCompileArgs := append([]string(nil), sanFlags...)
		cCompileArgs = append(cCompileArgs, cName, "-o", objName)
		cRes := r.execCmd(dir, cc.path, cCompileArgs...)
		if err := r.checkBuildOK(cRes, cc.name+" "+mode.String()+" "+cName, cName); err != nil {
			failListed(t, listed, err)
			return
		}
		objPaths = append(objPaths, objName)
	}

	writeCLIFile(t, filepath.Join(dir, "main.c"), tc.cSrc)
	var hostSanFlag string
	if mode == libSanASan {
		hostSanFlag = "-fsanitize=address"
	} else {
		hostSanFlag = "-fsanitize=undefined,float-cast-overflow"
	}
	mainCompileArgs := []string{
		"-std=c11", "-Wall", "-Wextra", "-Werror",
		hostSanFlag,
		"-fno-sanitize-recover=all",
	}
	if mode == libSanASan || tc.needsPthread {
		mainCompileArgs = append(mainCompileArgs, "-pthread")
	}
	if mode == libSanASan {
		writeCLIFile(t, filepath.Join(dir, "san_runner.c"), sanThreadRunnerC)
		mainCompileArgs = append(mainCompileArgs, "-DCHIDOLI_SANITIZED=1", "-Dmain=chidoli_test_main")
	}
	mainCompileArgs = append(mainCompileArgs, "-c", "main.c", "-o", "main.san.o")
	if mainRes := r.execCmd(dir, cc.path, mainCompileArgs...); r.checkBuildOK(mainRes, cc.name+" "+mode.String()+" main.c", "main.c") != nil {
		failListed(t, listed, r.checkBuildOK(mainRes, cc.name+" "+mode.String()+" main.c", "main.c"))
		return
	}
	extraObjs := make([]string, 0, len(tc.extraC))
	for _, ec := range tc.extraC {
		writeCLIFile(t, filepath.Join(dir, ec.fileName), ec.src)
		ecObj := strings.TrimSuffix(ec.fileName, ".c") + ".san.o"
		ecArgs := []string{
			"-std=c11", "-Wall", "-Wextra", "-Werror",
			hostSanFlag,
			"-fno-sanitize-recover=all",
		}
		if mode == libSanASan || tc.needsPthread {
			ecArgs = append(ecArgs, "-pthread")
		}
		if mode == libSanASan {
			ecArgs = append(ecArgs, "-DCHIDOLI_SANITIZED=1")
		}
		ecArgs = append(ecArgs, "-c", ec.fileName, "-o", ecObj)
		if ecRes := r.execCmd(dir, cc.path, ecArgs...); r.checkBuildOK(ecRes, cc.name+" "+mode.String()+" "+ec.fileName, ec.fileName) != nil {
			failListed(t, listed, r.checkBuildOK(ecRes, cc.name+" "+mode.String()+" "+ec.fileName, ec.fileName))
			return
		}
		extraObjs = append(extraObjs, ecObj)
	}
	ccArgs := []string{
		"-std=c11", "-Wall", "-Wextra", "-Werror",
		hostSanFlag,
		"-fno-sanitize-recover=all",
	}
	if mode == libSanASan || tc.needsPthread {
		ccArgs = append(ccArgs, "-pthread")
	}
	if mode == libSanASan {
		ccArgs = append(ccArgs, "san_runner.c")
	}
	ccArgs = append(ccArgs, "main.san.o")
	ccArgs = append(ccArgs, extraObjs...)
	ccArgs = append(ccArgs, objPaths...)
	ccArgs = append(ccArgs, "-lm", "-o", "prog")
	ccRes := r.execCmd(dir, cc.path, ccArgs...)
	if err := r.checkBuildOK(ccRes, cc.name+" "+mode.String()+" link", "main.san.o"); err != nil {
		failListed(t, listed, err)
		return
	}

	var sanEnv []string
	if mode == libSanASan {
		asanOpt := "detect_leaks=0:halt_on_error=1:abort_on_error=0"
		if cur := os.Getenv("ASAN_OPTIONS"); cur != "" {
			asanOpt = cur + ":" + asanOpt
		}
		sanEnv = []string{"ASAN_OPTIONS=" + asanOpt}
	} else {
		sanEnv = []string{"UBSAN_OPTIONS=halt_on_error=1:exitcode=102:abort_on_error=0"}
	}
	runRes, ok := runProgramCheckingLocale(t, r, listed, "prog "+mode.String()+" ("+cc.name+")", dir, sanEnv, tc)
	if !ok {
		return
	}
	wantStdout := tc.wantStdout
	if mode == libSanASan && tc.sanWantStdout != "" {
		wantStdout = tc.sanWantStdout
	}
	if runRes.stdout != wantStdout {
		failListed(t, listed, fmt.Errorf("%s %s stdout mismatch:\n%s", cc.name, mode.String(), diffOutput(wantStdout, runRes.stdout)))
		return
	}
	wantStops := tc.wantStops
	if mode == libSanASan && tc.sanWantStops != nil {
		wantStops = tc.sanWantStops
	}
	if len(wantStops) == 0 {
		if runRes.stderr != "" {
			failListed(t, listed, fmt.Errorf("%s %s expected empty stderr, got %q", cc.name, mode.String(), runRes.stderr))
		}
		return
	}
	base := tc.stopBase
	if base == "" {
		base = tc.libs[0].fileName
	}
	failListed(t, listed, checkStopDiagnostics(runRes.stderr, base, wantStops))
}

var libraryCallCases = []libraryCallCase{
	// Case 1: Rules 35.7, 35.3, 13.2.
	// Every row of the table of 35.7 with the program of 35.3, plus the block
	// sizes 1,872, 1,871, 79 and 80 of 35.3.
	{
		name: "table_35_7_and_blocks_35_3",
		libs: []librarySource{
			{
				fileName:    "game.chi",
				headerName:  "game.h",
				wantDefined: []string{"game_start", "game_open", "game_step"},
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
    int32_t rc = game_open(block, 65536, 1, &w);
    printf("%d\n", (int)rc);
    rc = game_start(work, 1024, 1048576);
    printf("%d\n", (int)rc);
    int32_t rc1 = game_open(block, 65536, 1, &w);
    int32_t rc2 = game_open(other, 65536, 1, &v);
    printf("%d %d %d\n", (int)rc1, (int)rc2, (void *)w == block);
    rc = game_step(w, true, &n);
    printf("%d %" PRId64 "\n", (int)rc, n);
    rc1 = game_step(NULL, true, &n);
    rc2 = game_step(w, true, (int64_t *)w);
    printf("%d %d\n", (int)rc1, (int)rc2);
    rc = game_step(w, true, &n);
    printf("%d %" PRId64 "\n", (int)rc, n);
    rc1 = game_step(w, false, &n);
    rc2 = game_step(v, false, &n);
    printf("%d %d %" PRId64 "\n", (int)rc1, (int)rc2, n);
    rc = game_open(block, 65536, -1, &w);
    printf("%d\n", (int)rc);
    rc1 = game_open(block, 65536, 1, &w);
    rc2 = game_step(w, false, &n);
    printf("%d %d %" PRId64 "\n", (int)rc1, (int)rc2, n);

    // 35.3 block sizes: 1872 (exact), 1871 (R0503, closes old world, leaves result unchanged),
    // 79 (-4), 80 with 0 shots (0).
    rc = game_open(block, 1872, 64, &w);
    printf("%d\n", (int)rc);
    struct World *old_w = w;
    struct World *keep = v;
    rc1 = game_open(block, 1871, 64, &keep);
    rc2 = game_step(old_w, false, &n);
    printf("%d %d %d\n", (int)rc1, keep == v, (int)rc2);
    rc = game_open(block, 79, 64, &w);
    printf("%d\n", (int)rc);
    rc = game_open(block, 80, 0, &w);
    printf("%d\n", (int)rc);

    free(other);
    free(block);
    free(work);
    return 0;
}
`,
		wantStdout: "" +
			"-2\n" +
			"0\n" +
			"0 0 1\n" +
			"0 1\n" +
			"-3 -6\n" +
			"506 1\n" +
			"-7 0 0\n" +
			"501\n" +
			"0 0 0\n" +
			"0\n" +
			"503 1 -7\n" +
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
				wantDefined: []string{
					"ty_start", "ty_noop", "ty_const", "ty_inc_mut", "ty_open",
					"ty_i8", "ty_i16", "ty_i32", "ty_i64",
					"ty_u8", "ty_u16", "ty_u32", "ty_u64",
					"ty_f32", "ty_f64", "ty_bool",
					"ty_compound", "ty_div", "ty_sum127",
					"ty_print_f64", "ty_clock", "ty_fill",
				},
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
    let a = 1 * p1 + 2 * p2 + 3 * p3 + 4 * p4 + 5 * p5 + 6 * p6 + 7 * p7 + 8 * p8 + 9 * p9 + 10 * p10 + 11 * p11 + 12 * p12 + 13 * p13 + 14 * p14 + 15 * p15 + 16 * p16 + 17 * p17 + 18 * p18 + 19 * p19 + 20 * p20
    let b = 21 * p21 + 22 * p22 + 23 * p23 + 24 * p24 + 25 * p25 + 26 * p26 + 27 * p27 + 28 * p28 + 29 * p29 + 30 * p30 + 31 * p31 + 32 * p32 + 33 * p33 + 34 * p34 + 35 * p35 + 36 * p36 + 37 * p37 + 38 * p38 + 39 * p39 + 40 * p40
    let c = 41 * p41 + 42 * p42 + 43 * p43 + 44 * p44 + 45 * p45 + 46 * p46 + 47 * p47 + 48 * p48 + 49 * p49 + 50 * p50 + 51 * p51 + 52 * p52 + 53 * p53 + 54 * p54 + 55 * p55 + 56 * p56 + 57 * p57 + 58 * p58 + 59 * p59 + 60 * p60
    let d = 61 * p61 + 62 * p62 + 63 * p63 + 64 * p64 + 65 * p65 + 66 * p66 + 67 * p67 + 68 * p68 + 69 * p69 + 70 * p70 + 71 * p71 + 72 * p72 + 73 * p73 + 74 * p74 + 75 * p75 + 76 * p76 + 77 * p77 + 78 * p78 + 79 * p79 + 80 * p80
    let e = 81 * p81 + 82 * p82 + 83 * p83 + 84 * p84 + 85 * p85 + 86 * p86 + 87 * p87 + 88 * p88 + 89 * p89 + 90 * p90 + 91 * p91 + 92 * p92 + 93 * p93 + 94 * p94 + 95 * p95 + 96 * p96 + 97 * p97 + 98 * p98 + 99 * p99 + 100 * p100
    let f = 101 * p101 + 102 * p102 + 103 * p103 + 104 * p104 + 105 * p105 + 106 * p106 + 107 * p107 + 108 * p108 + 109 * p109 + 110 * p110 + 111 * p111 + 112 * p112 + 113 * p113 + 114 * p114 + 115 * p115 + 116 * p116 + 117 * p117 + 118 * p118 + 119 * p119 + 120 * p120
    let g = 121 * p121 + 122 * p122 + 123 * p123 + 124 * p124 + 125 * p125 + 126 * p126 + 127 * p127
    return a + b + c + d + e + f + g
}

export "ty_print_f64" fn print_f64(v: f64) {
    print(v)
}

export "ty_clock" fn real_clock() -> i64 {
    return clock_ns()
}

export "ty_fill" fn fill(xs: mut []i64) {
    for i in 0..xs.len {
        xs[i] = 1234567
    }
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
int32_t ty_print_f64(double v);
int32_t ty_clock(int64_t *result_);
int32_t ty_fill(int64_t *xs, int64_t xs_len_);
#endif
`,
			},
		},
		cSrc: `#define _POSIX_C_SOURCE 200809L
#include "types.h"
#include <float.h>
#include <inttypes.h>
#include <math.h>
#include <stdio.h>
#include <stdlib.h>
#include <time.h>

static int64_t monotonic_ns(void) {
    struct timespec ts;
    if (clock_gettime(CLOCK_MONOTONIC, &ts) != 0) {
        return -1;
    }
    return (int64_t)ts.tv_sec * 1000000000LL + (int64_t)ts.tv_nsec;
}

int main(void) {
    void *b1 = malloc(512);
    void *b2 = malloc(512);
    if (!b1 || !b2) {
        return 2;
    }
    int32_t rc = ty_start(NULL, 0, 1048576);
    printf("%d\n", (int)rc);

    // No params / no result / mut without result.
    int64_t c = 0;
    int64_t mv = 10;
    int32_t rc1 = ty_noop();
    int32_t rc2 = ty_const(&c);
    int32_t rc3 = ty_inc_mut(&mv);
    printf("%d %d %" PRId64 " %d %" PRId64 "\n",
           (int)rc1, (int)rc2, c, (int)rc3, mv);

    // Every primitive type at min/max limits (35.2).
    int8_t i8lo = 0, i8hi = 0;
    int16_t i16lo = 0, i16hi = 0;
    int32_t i32lo = 0, i32hi = 0;
    int64_t i64lo = 0, i64hi = 0;
    uint8_t u8lo = 1, u8hi = 0;
    uint16_t u16lo = 1, u16hi = 0;
    uint32_t u32lo = 1, u32hi = 0;
    uint64_t u64lo = 1, u64hi = 0;
    bool bf = true, bt = false;

    int32_t ok = 0;
    rc = ty_i8(INT8_MIN, &i8lo); ok |= rc;
    rc = ty_i8(INT8_MAX, &i8hi); ok |= rc;
    rc = ty_i16(INT16_MIN, &i16lo); ok |= rc;
    rc = ty_i16(INT16_MAX, &i16hi); ok |= rc;
    rc = ty_i32(INT32_MIN, &i32lo); ok |= rc;
    rc = ty_i32(INT32_MAX, &i32hi); ok |= rc;
    rc = ty_i64(INT64_MIN, &i64lo); ok |= rc;
    rc = ty_i64(INT64_MAX, &i64hi); ok |= rc;
    rc = ty_u8(0, &u8lo); ok |= rc;
    rc = ty_u8(UINT8_MAX, &u8hi); ok |= rc;
    rc = ty_u16(0, &u16lo); ok |= rc;
    rc = ty_u16(UINT16_MAX, &u16hi); ok |= rc;
    rc = ty_u32(0, &u32lo); ok |= rc;
    rc = ty_u32(UINT32_MAX, &u32hi); ok |= rc;
    rc = ty_u64(0, &u64lo); ok |= rc;
    rc = ty_u64(UINT64_MAX, &u64hi); ok |= rc;
    rc = ty_bool(false, &bf); ok |= rc;
    rc = ty_bool(true, &bt); ok |= rc;

    // Exact f32 checks: signed zeros, precision (1 + 1 ULP), extrema, normals, subnormals, infinities, NaN (35.12).
    const float f32_finite[] = {
        0.0f, -0.0f, 0x1.000002p0f, -2.25f,
        -FLT_MAX, FLT_MAX, -FLT_MIN, FLT_MIN, -FLT_TRUE_MIN, FLT_TRUE_MIN,
    };
    int f32_ok = 1;
    for (size_t i = 0; i < sizeof(f32_finite) / sizeof(f32_finite[0]); ++i) {
        float out = 1.0f;
        rc = ty_f32(f32_finite[i], &out);
        ok |= rc;
        if (!(out == f32_finite[i]) || (signbit(out) != 0) != (signbit(f32_finite[i]) != 0)) {
            f32_ok = 0;
        }
    }
    float f32_pinf = 0.0f, f32_ninf = 0.0f, f32_nan = 0.0f;
    rc = ty_f32(INFINITY, &f32_pinf); ok |= rc;
    rc = ty_f32(-INFINITY, &f32_ninf); ok |= rc;
    rc = ty_f32(NAN, &f32_nan); ok |= rc;
    f32_ok &= isinf(f32_pinf) && !signbit(f32_pinf);
    f32_ok &= isinf(f32_ninf) && signbit(f32_ninf);
    f32_ok &= isnan(f32_nan) != 0;

    // Exact f64 checks: signed zeros, precision (1 + 1 ULP), extrema, normals, subnormals, infinities, NaN (35.12).
    const double f64_finite[] = {
        0.0, -0.0, 0x1.0000000000001p0, -2.25,
        -DBL_MAX, DBL_MAX, -DBL_MIN, DBL_MIN, -DBL_TRUE_MIN, DBL_TRUE_MIN,
    };
    int f64_ok = 1;
    for (size_t i = 0; i < sizeof(f64_finite) / sizeof(f64_finite[0]); ++i) {
        double out = 1.0;
        rc = ty_f64(f64_finite[i], &out);
        ok |= rc;
        if (!(out == f64_finite[i]) || (signbit(out) != 0) != (signbit(f64_finite[i]) != 0)) {
            f64_ok = 0;
        }
    }
    double f64_pinf = 0.0, f64_ninf = 0.0, f64_nan = 0.0;
    rc = ty_f64(INFINITY, &f64_pinf); ok |= rc;
    rc = ty_f64(-INFINITY, &f64_ninf); ok |= rc;
    rc = ty_f64(NAN, &f64_nan); ok |= rc;
    f64_ok &= isinf(f64_pinf) && !signbit(f64_pinf);
    f64_ok &= isinf(f64_ninf) && signbit(f64_ninf);
    f64_ok &= isnan(f64_nan) != 0;

    printf("%d %d %d %d %d %" PRId32 " %" PRId32 " %" PRId64 " %" PRId64 "\n",
           (int)ok, (int)i8lo, (int)i8hi, (int)i16lo, (int)i16hi,
           i32lo, i32hi, i64lo, i64hi);
    printf("%u %u %u %u %" PRIu32 " %" PRIu32 " %" PRIu64 " %" PRIu64 "\n",
           (unsigned)u8lo, (unsigned)u8hi, (unsigned)u16lo, (unsigned)u16hi,
           u32lo, u32hi, u64lo, u64hi);
    printf("%d %d %d %d\n", f32_ok, f64_ok, (int)bf, (int)bt);

    // Compound types: Vec2/3/4, distinct, array, struct, slices (incl. empty), str with NUL, worlds.
    struct Bag *bag1 = NULL, *bag2 = NULL;
    rc1 = ty_open(b1, 512, 4, &bag1);
    rc2 = ty_open(b2, 512, 4, &bag2);
    printf("%d %d\n", (int)rc1, (int)rc2);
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
    rc = ty_compound(&v2, &v3, &v4, &meters, &arr, &pair, rs, 2, ms, 2, sbytes, 3, bag1, bag2, &cres);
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

    // Print f64 and real clock_ns without --virtual-clock (35.4, 35.8, 10.4, 14.5).
    fflush(stdout);
    rc1 = ty_print_f64(1.5);
    int64_t c0 = monotonic_ns();
    int64_t t1 = -1, t2 = -1;
    rc2 = ty_clock(&t1);
    rc3 = ty_clock(&t2);
    int64_t c1 = monotonic_ns();
    printf("%d %d %d %d\n", (int)rc1, (int)rc2, (int)rc3,
           c0 >= 0 && c1 >= c0 && t1 >= c0 && t1 <= t2 && t2 <= c1);

    // A loop that a C compiler can make a call of memset_pattern16 (35.1, 35.4).
    int64_t filled[40] = {0};
    rc1 = ty_fill(filled, 39);
    int64_t right = 0;
    for (int i = 0; i < 39; ++i) {
        right += filled[i] == 1234567;
    }
    printf("%d %" PRId64 " %" PRId64 "\n", (int)rc1, right, filled[39]);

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
			"1 1 0 1\n" +
			"0 0\n" +
			"0 13.0 4.0 8 140 11 12 11\n" +
			"0 2\n" +
			"0 690880\n" +
			"102 777 0 5\n" +
			"1.5\n" +
			"0 0 0 1\n" +
			"0 39 0\n",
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
				fileName:   "refuse.chi",
				headerName: "refuse.h",
				wantDefined: []string{
					"ref_start", "ref_open", "ref_push", "ref_count",
					"ref_reenter", "ref_i64_pair", "ref_pair", "ref_u8_slices",
					"ref_i32_slices", "ref_two_refs", "ref_str_and_mut",
					"ref_order_str_i64",
				},
				allowedExterns: []string{"ext_reenter"},
				chiSrc: `struct W {
    p: Pool[i64]
}

struct Pair {
    a: i32
    b: i32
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

export "ref_pair" fn pair_fn(a: ref Pair, b: mut Pair) -> i32 {
    b.a += a.a
    b.b += a.b
    return b.a + b.b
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
struct Pair {
    int32_t a;
    int32_t b;
};
int32_t ext_reenter(int32_t mode);
int32_t ref_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t ref_open(void *mem, int64_t mem_len_, int64_t cap, struct W **result_);
int32_t ref_push(struct W *w, int64_t v, int64_t *result_);
int32_t ref_count(const struct W *w, int64_t *result_);
int32_t ref_reenter(int32_t mode, int32_t *result_);
int32_t ref_i64_pair(const int64_t *a, int64_t *b, int64_t *result_);
int32_t ref_pair(const struct Pair *a, struct Pair *b, int32_t *result_);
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
        // 35.6, 35.10: -1 before -4/-3/-8, and -1 does not clear the running flag.
        int32_t r1 = ref_start(NULL, -1, 0);
        int32_t r2 = ref_start(NULL, -1, 0);
        return (r1 == -1 && r2 == -1) ? -1 : -99;
    }
    // 35.7, 35.10: -1 before -4/-3, and -1 does not clear the running flag.
    int32_t r1 = ref_str_and_mut(NULL, -1, NULL, -1, NULL);
    int32_t r2 = ref_str_and_mut(NULL, -1, NULL, -1, NULL);
    return (r1 == -1 && r2 == -1) ? -1 : -99;
}

int main(void) {
    // 16-aligned buffers.
    void *work_buf = calloc(1, 128);
    void *blk = malloc(256);
    void *zero_blk = calloc(1, 256);
    if (!work_buf || !blk || !zero_blk) {
        return 2;
    }
    uint8_t *work = (uint8_t *)work_buf;
    int64_t r = 222;
    uint8_t ok_str[1] = {'a'};
    int32_t a[12];

    // Call before start: -2, and -2 before -4/-3 (35.7); nothing changed.
    uint8_t pre_mut[2] = {11, 22};
    uint8_t pre_saved[2];
    memcpy(pre_saved, pre_mut, sizeof(pre_mut));
    int64_t r_saved = r;
    a[0] = ref_str_and_mut(ok_str, 1, pre_mut, 2, &r);
    int pre_unchanged = memcmp(pre_mut, pre_saved, sizeof(pre_mut)) == 0 && r == r_saved;
    a[1] = ref_str_and_mut(NULL, -1, NULL, -1, NULL);
    printf("pre: %d %d %d\n", (int)a[0], (int)a[1], pre_unchanged);

    // Start refusals (35.6): -4, -3, -8, just inside/outside, and order.
    void *high16 = (void *)(uintptr_t)(~(uintptr_t)0 - 15);
    a[0] = ref_start(work, -1, 1048576);
    a[1] = ref_start(work, 1073741825, 1048576);
    a[2] = ref_start(high16, 16, 1048576);
    a[3] = ref_start(high16, 15, 0);
    a[4] = ref_start(work, 1073741824, 0);
    a[5] = ref_start(NULL, 1, 1048576);
    a[6] = ref_start(work + 8, 16, 1048576);
    a[7] = ref_start(work + 1, 0, 1048576);
    a[8] = ref_start(work, 64, 100);
    a[9] = ref_start(work + 1, -1, 0);
    a[10] = ref_start(work + 1, 16, 0);
    printf("start_ref: %d %d %d %d %d %d %d %d %d %d %d\n",
           (int)a[0], (int)a[1], (int)a[2], (int)a[3], (int)a[4], (int)a[5],
           (int)a[6], (int)a[7], (int)a[8], (int)a[9], (int)a[10]);

    // Still no start has succeeded -> -2, then valid start with 64-byte work block.
    a[0] = ref_str_and_mut(ok_str, 1, NULL, 0, &r);
    a[1] = ref_start(work, 64, 1048576);
    printf("still_pre: %d %d\n", (int)a[0], (int)a[1]);

    // Re-entry from extern function of same library -> -1 (35.6, 35.7, 35.10).
    int32_t cb0 = 0, cb1 = 0;
    int32_t rc0 = ref_reenter(0, &cb0);
    int32_t rc1 = ref_reenter(1, &cb1);
    printf("reenter: %d %d %d %d\n", (int)rc0, (int)cb0, (int)rc1, (int)cb1);

    // Per-parameter checks (-4, -3, -5, -7), just inside and outside.
    int64_t vals[4] = {10, 111, 20, 30};
    int32_t i32s[4] = {1, 2, 3, 4};
    uint8_t u8s[8] = {1, 2, 3, 4, 5, 6, 7, 8};

    // ref/mut i64 and result i64*.
    int64_t *bad_i64_align = (int64_t *)((uintptr_t)&vals[0] + 4);
    int64_t *high_i64 = (int64_t *)(uintptr_t)(~(uintptr_t)0 - 7);
    int64_t *just_in_i64 = (int64_t *)(uintptr_t)(~(uintptr_t)0 - 15);
    a[0] = ref_i64_pair(NULL, &vals[1], &r);
    a[1] = ref_i64_pair(bad_i64_align, &vals[1], &r);
    a[2] = ref_i64_pair(high_i64, &vals[1], &r);
    a[3] = ref_i64_pair(just_in_i64, &vals[1], NULL);
    a[4] = ref_i64_pair(&vals[0], NULL, &r);
    a[5] = ref_i64_pair(&vals[0], bad_i64_align, &r);
    a[6] = ref_i64_pair(&vals[0], high_i64, &r);
    a[7] = ref_i64_pair(&vals[0], just_in_i64, NULL);
    a[8] = ref_i64_pair(&vals[0], &vals[1], NULL);
    a[9] = ref_i64_pair(&vals[0], &vals[1], bad_i64_align);
    a[10] = ref_i64_pair(&vals[0], &vals[1], high_i64);
    printf("i64_ref: %d %d %d %d %d %d %d %d %d %d %d\n",
           (int)a[0], (int)a[1], (int)a[2], (int)a[3], (int)a[4],
           (int)a[5], (int)a[6], (int)a[7], (int)a[8], (int)a[9], (int)a[10]);

    // ref/mut C value (struct Pair, size 8, align 4).
    struct Pair pairs[2] = {{1, 2}, {3, 4}};
    int32_t pr32 = 333;
    struct Pair *bad_pair_align = (struct Pair *)((uintptr_t)&pairs[0] + 2);
    struct Pair *high_pair = (struct Pair *)(uintptr_t)(~(uintptr_t)0 - 7);
    struct Pair *just_in_pair = (struct Pair *)(uintptr_t)(~(uintptr_t)0 - 11);
    a[0] = ref_pair(NULL, &pairs[1], &pr32);
    a[1] = ref_pair(bad_pair_align, &pairs[1], &pr32);
    a[2] = ref_pair(high_pair, &pairs[1], &pr32);
    a[3] = ref_pair(just_in_pair, &pairs[1], NULL);
    a[4] = ref_pair(&pairs[0], NULL, &pr32);
    a[5] = ref_pair(&pairs[0], bad_pair_align, &pr32);
    a[6] = ref_pair(&pairs[0], high_pair, &pr32);
    a[7] = ref_pair(&pairs[0], just_in_pair, NULL);
    printf("pair_ref: %d %d %d %d %d %d %d %d\n",
           (int)a[0], (int)a[1], (int)a[2], (int)a[3],
           (int)a[4], (int)a[5], (int)a[6], (int)a[7]);
    // Nothing changed on refusal.
    printf("sentinels: %" PRId64 " %" PRId64 " %" PRId32 " %" PRId32 " %" PRId32 "\n",
           vals[1], r, pairs[1].a, pairs[1].b, pr32);

    // Slices ref []i32 and mut []i32 (elem size 4, align 4).
    int32_t *bad_i32_align = (int32_t *)((uintptr_t)&i32s[0] + 2);
    int32_t *high_i32 = (int32_t *)(uintptr_t)(~(uintptr_t)0 - 3);
    int32_t *just_in_i32 = (int32_t *)(uintptr_t)(~(uintptr_t)0 - 7);
    a[0] = ref_i32_slices(i32s, -1, NULL, 0, &r);
    a[1] = ref_i32_slices(i32s, 268435457, NULL, 0, &r);
    a[2] = ref_i32_slices(i32s, 268435456, NULL, 0, NULL);
    a[3] = ref_i32_slices(NULL, 1, NULL, 0, &r);
    a[4] = ref_i32_slices(NULL, 0, NULL, 0, &r);
    a[5] = ref_i32_slices(bad_i32_align, 1, NULL, 0, &r);
    a[6] = ref_i32_slices(bad_i32_align, 0, NULL, 0, &r);
    a[7] = ref_i32_slices(high_i32, 1, NULL, 0, &r);
    a[8] = ref_i32_slices(just_in_i32, 1, NULL, 0, NULL);
    printf("slice_ref: %d %d %d %d %d %d %d %d %d\n",
           (int)a[0], (int)a[1], (int)a[2], (int)a[3], (int)a[4],
           (int)a[5], (int)a[6], (int)a[7], (int)a[8]);
    int32_t saved_i32s[4];
    memcpy(saved_i32s, i32s, sizeof(i32s));
    r_saved = r;
    int slice_mut_unchanged = 1;
    a[0] = ref_i32_slices(NULL, 0, i32s, -1, &r);
    slice_mut_unchanged &= memcmp(i32s, saved_i32s, sizeof(i32s)) == 0 && r == r_saved;
    a[1] = ref_i32_slices(NULL, 0, i32s, 268435457, &r);
    slice_mut_unchanged &= memcmp(i32s, saved_i32s, sizeof(i32s)) == 0 && r == r_saved;
    a[2] = ref_i32_slices(NULL, 0, i32s, 268435456, NULL);
    slice_mut_unchanged &= memcmp(i32s, saved_i32s, sizeof(i32s)) == 0;
    a[3] = ref_i32_slices(NULL, 0, NULL, 1, &r);
    slice_mut_unchanged &= r == r_saved;
    a[4] = ref_i32_slices(NULL, 0, NULL, 0, &r);
    r_saved = r;
    a[5] = ref_i32_slices(NULL, 0, bad_i32_align, 1, &r);
    slice_mut_unchanged &= memcmp(i32s, saved_i32s, sizeof(i32s)) == 0 && r == r_saved;
    a[6] = ref_i32_slices(NULL, 0, bad_i32_align, 0, &r);
    slice_mut_unchanged &= memcmp(i32s, saved_i32s, sizeof(i32s)) == 0 && r == r_saved;
    a[7] = ref_i32_slices(NULL, 0, high_i32, 1, &r);
    slice_mut_unchanged &= r == r_saved;
    a[8] = ref_i32_slices(NULL, 0, just_in_i32, 1, NULL);
    printf("slice_mut: %d %d %d %d %d %d %d %d %d %d\n",
           (int)a[0], (int)a[1], (int)a[2], (int)a[3], (int)a[4],
           (int)a[5], (int)a[6], (int)a[7], (int)a[8], slice_mut_unchanged);

    // str (-4, -3, -5, valid boundaries, including exact 1 GiB boundary).
    uint8_t bad_u1[1] = {0x80};
    uint8_t bad_u2[3] = {0xED, 0xA0, 0x80};
    uint8_t bad_u3[4] = {0xF4, 0x90, 0x80, 0x80};
    uint8_t ok_u1[3] = {0xED, 0x9F, 0xBF};
    uint8_t ok_u2[4] = {0xF4, 0x8F, 0xBF, 0xBF};
    uint8_t ok_nul[1] = {0x00};
    const uint8_t *high_u8 = (const uint8_t *)(uintptr_t)(~(uintptr_t)0);
    a[0] = ref_str_and_mut(ok_str, -1, NULL, 0, &r);
    a[1] = ref_str_and_mut(ok_str, 1073741825, NULL, 0, &r);
    a[2] = ref_str_and_mut(NULL, 1073741824, NULL, 0, &r);
    a[3] = ref_str_and_mut(NULL, 1, NULL, 0, &r);
    a[4] = ref_str_and_mut(NULL, 0, NULL, 0, &r);
    a[5] = ref_str_and_mut(high_u8, 1, NULL, 0, &r);
    a[6] = ref_str_and_mut(bad_u1, 1, NULL, 0, &r);
    a[7] = ref_str_and_mut(bad_u2, 3, NULL, 0, &r);
    a[8] = ref_str_and_mut(bad_u3, 4, NULL, 0, &r);
    a[9] = ref_str_and_mut(ok_u1, 3, NULL, 0, &r);
    a[10] = ref_str_and_mut(ok_u2, 4, NULL, 0, &r);
    a[11] = ref_str_and_mut(ok_nul, 1, NULL, 0, &r);
    printf("str_ref: %d %d %d %d %d %d %d %d %d %d %d %d\n",
           (int)a[0], (int)a[1], (int)a[2], (int)a[3], (int)a[4], (int)a[5],
           (int)a[6], (int)a[7], (int)a[8], (int)a[9], (int)a[10], (int)a[11]);

    // Block and World (W has size 40, so 32 + s = 72), including address wraparound probes.
    struct W *w = NULL;
    struct W **bad_w_res = (struct W **)((uintptr_t)&w + 4);
    const struct W *bad_w_align = (const struct W *)((uintptr_t)zero_blk + 8);
    a[0] = ref_open(blk, -1, 0, &w);
    a[1] = ref_open(blk, 71, 0, &w);
    a[2] = ref_open(blk, 1073741825, 0, &w);
    a[3] = ref_open(blk, 1073741824, 0, NULL);
    a[4] = ref_open(NULL, 72, 0, &w);
    a[5] = ref_open((char *)blk + 8, 72, 0, &w);
    a[6] = ref_open(blk, 72, 0, NULL);
    a[7] = ref_open(blk, 72, 0, bad_w_res);
    a[8] = ref_open((void *)(UINTPTR_MAX - 63), 72, 0, NULL);
    a[9] = ref_open((void *)(UINTPTR_MAX - 79), 72, 0, NULL);
    a[10] = ref_open(blk, 72, 0, (struct W **)(UINTPTR_MAX - 7));
    a[11] = ref_open(blk, 72, 0, &w);
    printf("blk_ref: %d %d %d %d %d %d %d %d %d %d %d %d %d\n",
           (int)a[0], (int)a[1], (int)a[2], (int)a[3], (int)a[4],
           (int)a[5], (int)a[6], (int)a[7], (int)a[8], (int)a[9],
           (int)a[10], (int)a[11], (void *)w == blk);

    a[0] = ref_count(NULL, &r);
    a[1] = ref_count(bad_w_align, &r);
    a[2] = ref_count((const struct W *)high16, &r);
    a[3] = ref_count((const struct W *)(UINTPTR_MAX - 63), &r);
    a[4] = ref_count((const struct W *)(UINTPTR_MAX - 63), NULL);
    a[5] = ref_count((const struct W *)zero_blk, &r);
    printf("w_ref: %d %d %d %d %d %d\n",
           (int)a[0], (int)a[1], (int)a[2], (int)a[3], (int)a[4], (int)a[5]);

    // Two reasons in one call (35.7 order).
    uint8_t saved_bad_u1 = bad_u1[0];
    r_saved = r;
    a[0] = ref_i32_slices(NULL, 1, i32s, -1, &r);
    a[1] = ref_order_str_i64(bad_u1, 1, NULL, &r);
    a[2] = ref_count((const struct W *)zero_blk, NULL);
    a[3] = ref_i32_slices(NULL, -1, NULL, 0, &r);
    a[4] = ref_str_and_mut(NULL, 1, NULL, 0, &r);
    a[5] = ref_count(bad_w_align, &r);
    a[6] = ref_str_and_mut(bad_u1, 1, bad_u1, 1, &r);
    int order_unchanged = bad_u1[0] == saved_bad_u1 && r == r_saved;
    a[7] = ref_count((const struct W *)zero_blk, (int64_t *)zero_blk);
    printf("order: %d %d %d %d %d %d %d %d %d\n",
           (int)a[0], (int)a[1], (int)a[2], (int)a[3],
           (int)a[4], (int)a[5], (int)a[6], (int)a[7], order_unchanged);

    // Overlaps by 1 unit of alignment and by 0 (35.7); check mut and result unchanged immediately after each refusal.
    uint8_t saved_u8s[8];
    memcpy(saved_u8s, u8s, sizeof(u8s));
    r_saved = r;
    a[0] = ref_u8_slices(&u8s[0], 3, &u8s[2], 3, &r);
    int ov_u8_unchanged = memcmp(u8s, saved_u8s, sizeof(u8s)) == 0 && r == r_saved;
    a[1] = ref_u8_slices(&u8s[0], 3, &u8s[3], 3, &r);
    printf("ov_u8: %d %d %d\n", (int)a[0], (int)a[1], ov_u8_unchanged);

    memcpy(saved_i32s, i32s, sizeof(i32s));
    r_saved = r;
    a[0] = ref_i32_slices(&i32s[0], 2, &i32s[1], 2, &r);
    int ov_i32_unchanged = memcmp(i32s, saved_i32s, sizeof(i32s)) == 0 && r == r_saved;
    a[1] = ref_i32_slices(&i32s[0], 2, &i32s[2], 2, &r);
    a[2] = ref_two_refs(&i32s[0], 2, &i32s[0], 2, &r);
    printf("ov_i32: %d %d %d %d\n", (int)a[0], (int)a[1], (int)a[2], ov_i32_unchanged);

    int64_t saved_vals[4];
    memcpy(saved_vals, vals, sizeof(vals));
    r_saved = r;
    int ov_i64_unchanged = 1;
    a[0] = ref_i64_pair(&vals[0], &vals[0], &r);
    ov_i64_unchanged &= memcmp(vals, saved_vals, sizeof(vals)) == 0 && r == r_saved;
    a[1] = ref_i64_pair(&vals[0], &vals[1], &vals[0]);
    ov_i64_unchanged &= memcmp(vals, saved_vals, sizeof(vals)) == 0;
    a[2] = ref_i64_pair(&vals[0], &vals[1], &vals[1]);
    ov_i64_unchanged &= memcmp(vals, saved_vals, sizeof(vals)) == 0;
    a[3] = ref_i64_pair(&vals[0], &vals[1], &vals[2]);
    printf("ov_i64: %d %d %d %d %d\n", (int)a[0], (int)a[1], (int)a[2], (int)a[3], ov_i64_unchanged);

    // Work block overlap by 1 byte, adjacent (0 bytes), and 0-length slice overlapping nothing.
    uint8_t saved_work[64]; // what follows the 64 bytes of the work block itself (35.9)
    memcpy(saved_work, work + 64, sizeof(saved_work));
    r_saved = r;
    a[0] = ref_u8_slices(&u8s[0], 1, &work[63], 2, &r);
    int ov_work_unchanged = memcmp(work + 64, saved_work, sizeof(saved_work)) == 0 && r == r_saved;
    a[1] = ref_u8_slices(&u8s[0], 1, &work[64], 2, &r);
    a[2] = ref_u8_slices(&u8s[0], 3, &u8s[1], 0, &r);
    printf("ov_work: %d %d %d %d\n", (int)a[0], (int)a[1], (int)a[2], ov_work_unchanged);

    // World block overlaps (start and end of block) and refused opening preserves open world.
    a[0] = ref_open(blk, 256, 2, &w);
    a[1] = ref_push(w, 55, &r);
    printf("open2: %d %d\n", (int)a[0], (int)a[1]);

    struct W *saved_w = w;
    memcpy(saved_work, work + 64, sizeof(saved_work));
    a[0] = ref_count(w, (int64_t *)w);
    a[1] = ref_count(w, (int64_t *)((uintptr_t)w + 248));
    a[2] = ref_open(blk, 256, 2, (struct W **)blk);
    a[3] = ref_open(work, 128, 1, &w);
    int ov_w_unchanged = w == saved_w && memcmp(work + 64, saved_work, sizeof(saved_work)) == 0;
    printf("ov_w: %d %d %d %d %d\n", (int)a[0], (int)a[1], (int)a[2], (int)a[3], ov_w_unchanged);

    // Refused openings (-3, -4, -6) must not close or change the open world w.
    int32_t ro1 = ref_open(blk, 256, 1, NULL);
    int32_t ro2 = ref_open(blk, 71, 1, &w);
    int32_t ro3 = ref_open(blk, 256, 1, (struct W **)blk);
    int64_t cnt = -1;
    int32_t rc_cnt = ref_count(w, &cnt);
    printf("keep_w: %d %d %d %d %" PRId64 " %d\n", (int)ro1, (int)ro2, (int)ro3, (int)rc_cnt, cnt, w == saved_w);

    free(zero_blk);
    free(blk);
    free(work_buf);
    return 0;
}
`,
		wantStdout: "" +
			"pre: -2 -2 1\n" +
			"start_ref: -4 -4 -4 -8 -8 -3 -3 -3 -8 -4 -3\n" +
			"still_pre: -2 0\n" +
			"reenter: 0 -1 0 -1\n" +
			"i64_ref: -3 -3 -4 -3 -3 -3 -4 -3 -3 -3 -4\n" +
			"pair_ref: -3 -3 -4 -3 -3 -3 -4 -3\n" +
			"sentinels: 111 222 3 4 333\n" +
			"slice_ref: -4 -4 -3 -3 0 -3 -3 -4 -3\n" +
			"slice_mut: -4 -4 -3 -3 0 -3 -3 -4 -3 1\n" +
			"str_ref: -4 -4 -3 -3 0 -4 -5 -5 -5 0 0 0\n" +
			"blk_ref: -4 -4 -4 -3 -3 -3 -3 -3 -4 -3 -4 0 1\n" +
			"w_ref: -3 -3 -4 -4 -4 -7\n" +
			"order: -3 -5 -7 -4 -3 -3 -5 -7 1\n" +
			"ov_u8: -6 0 1\n" +
			"ov_i32: -6 0 0 1\n" +
			"ov_i64: -6 -6 -6 0 1\n" +
			"ov_work: -6 0 0 1\n" +
			"open2: 0 0\n" +
			"ov_w: -6 -6 -6 -6 1\n" +
			"keep_w: -3 -4 -6 0 1 1\n",
		wantStops: nil,
		wantExit:  0,
	},

	// Rules 35.7, 35.12. Each refusal of kp_all, by each parameter that can give
	// it, and an opening refused with -1 leave everything that C passed as it was:
	// all of it is compared, the blocks of both worlds included, and a valid call
	// with the same places follows.
	{
		name: "refusals_change_nothing",
		libs: []librarySource{
			{
				fileName:       "keep.chi",
				headerName:     "keep.h",
				wantDefined:    []string{"kp_start", "kp_open", "kp_all", "kp_out"},
				allowedExterns: []string{"kp_inside"},
				chiSrc: `struct W {
    p: Pool[i64]
    hits: i64
}

extern "kp_inside" fn inside()

export "kp_start"

export "kp_open" fn open_w(mem: mut Arena) -> W {
    return W{p: alloc_pool(mut mem, 1), hits: 0}
}

export "kp_all" fn all(s: ref str, b: mut []i64, n: mut i64, w: mut W, v: mut W) -> i64 {
    b[0] += 1
    n += 1
    w.hits += 1
    v.hits += 1
    return s.len + b[0] + n + w.hits + v.hits
}

export "kp_out" fn out() {
    inside()
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_kp_start
#define CHIDOLI_HEADER_kp_start
#include <stdbool.h>
#include <stdint.h>
struct W;
void kp_inside(void);
int32_t kp_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t kp_open(void *mem, int64_t mem_len_, struct W **result_);
int32_t kp_all(const uint8_t *s, int64_t s_len_, int64_t *b, int64_t b_len_, int64_t *n, struct W *w, struct W *v, int64_t *result_);
int32_t kp_out(void);
#endif
`,
			},
		},
		cSrc: `#include "keep.h"
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

// All that C passes. The comparison also sees what lies between the places, and
// reads the blocks of open worlds, which C may otherwise not (35.9).
struct State {
    _Alignas(16) uint8_t block_w[256];
    _Alignas(16) uint8_t block_v[256];
    _Alignas(16) uint8_t closed[256];
    int64_t b[2];
    int64_t n;
    int64_t r;
    uint8_t s[2];
    uint8_t bad_text[1];
};

static struct State *st, *saved; // from malloc: the blocks need memory without a declared type (35.9)
static struct W *w, *v;
static int64_t calls = 0;
static int32_t inside_rc = 0, inside_open_rc = 0;

static int32_t all(void) {
    return kp_all(st->s, 2, st->b, 2, &st->n, w, v, &st->r);
}

void kp_inside(void) {
    inside_rc = all();
    inside_open_rc = kp_open(st->block_w, 256, &w);
}

// Prints the number, whether nothing was changed, and whether a valid call
// then gives 0 and the right result.
static void refused(const char *name, int32_t rc) {
    int same = memcmp(st, saved, sizeof(*st)) == 0;
    int32_t ok = all();
    calls += 1;
    printf("%s: %d %d %d\n", name, (int)rc, same, ok == 0 && st->r == 32 + 4 * calls);
    memcpy(saved, st, sizeof(*st));
}

int main(void) {
    st = malloc(sizeof(*st));
    saved = malloc(sizeof(*saved));
    if (!st || !saved) {
        return 2;
    }
    memset(st, 0, sizeof(*st));
    st->b[0] = 10;
    st->b[1] = 20;
    st->n = 20;
    st->s[0] = 'o';
    st->s[1] = 'k';
    st->bad_text[0] = 0x80;
    w = (struct W *)st->block_w;
    v = (struct W *)st->block_v;

    // Before the start no world is open.
    memcpy(saved, st, sizeof(*st));
    int32_t rc = all();
    printf("no start: %d %d\n", (int)rc, memcmp(st, saved, sizeof(*st)) == 0);

    int32_t rc0 = kp_start(NULL, 0, 1048576);
    int32_t rc1 = kp_open(st->block_w, 256, &w);
    int32_t rc2 = kp_open(st->block_v, 256, &v);
    printf("open: %d %d %d\n", (int)rc0, (int)rc1, (int)rc2);
    memcpy(saved, st, sizeof(*st));

    rc = kp_out();
    printf("out: %d, open inside: %d %d\n", (int)rc, (int)inside_open_rc, (void *)w == st->block_w);
    refused("inside", inside_rc);

    refused("-4 s", kp_all(st->s, -1, st->b, 2, &st->n, w, v, &st->r));
    refused("-4 b", kp_all(st->s, 2, st->b, -1, &st->n, w, v, &st->r));
    refused("-4 n", kp_all(st->s, 2, st->b, 2, (int64_t *)(UINTPTR_MAX - 7), w, v, &st->r));
    refused("-4 w", kp_all(st->s, 2, st->b, 2, &st->n, (struct W *)(UINTPTR_MAX - 15), v, &st->r));
    refused("-4 v", kp_all(st->s, 2, st->b, 2, &st->n, w, (struct W *)(UINTPTR_MAX - 15), &st->r));
    refused("-4 result", kp_all(st->s, 2, st->b, 2, &st->n, w, v, (int64_t *)(UINTPTR_MAX - 7)));

    refused("-3 s", kp_all(NULL, 2, st->b, 2, &st->n, w, v, &st->r));
    refused("-3 b", kp_all(st->s, 2, NULL, 2, &st->n, w, v, &st->r));
    refused("-3 n", kp_all(st->s, 2, st->b, 2, NULL, w, v, &st->r));
    refused("-3 w", kp_all(st->s, 2, st->b, 2, &st->n, NULL, v, &st->r));
    refused("-3 v", kp_all(st->s, 2, st->b, 2, &st->n, w, NULL, &st->r));
    refused("-3 result", kp_all(st->s, 2, st->b, 2, &st->n, w, v, NULL));

    refused("-5 s", kp_all(st->bad_text, 1, st->b, 2, &st->n, w, v, &st->r));

    refused("-7 w", kp_all(st->s, 2, st->b, 2, &st->n, (struct W *)st->closed, v, &st->r));
    refused("-7 v", kp_all(st->s, 2, st->b, 2, &st->n, w, (struct W *)st->closed, &st->r));

    refused("-6 s b", kp_all((const uint8_t *)st->b, 2, st->b, 2, &st->n, w, v, &st->r));
    refused("-6 b n", kp_all(st->s, 2, st->b, 2, &st->b[1], w, v, &st->r));
    refused("-6 n w", kp_all(st->s, 2, st->b, 2, (int64_t *)&st->block_w[248], w, v, &st->r));
    refused("-6 w v", kp_all(st->s, 2, st->b, 2, &st->n, w, w, &st->r));
    refused("-6 v result", kp_all(st->s, 2, st->b, 2, &st->n, w, v, (int64_t *)&st->block_v[248]));
    free(saved);
    free(st);
    return 0;
}
`,
		wantStdout: "" +
			"no start: -2 1\n" +
			"open: 0 0 0\n" +
			"out: 0, open inside: -1 1\n" +
			"inside: -1 1 1\n" +
			"-4 s: -4 1 1\n" +
			"-4 b: -4 1 1\n" +
			"-4 n: -4 1 1\n" +
			"-4 w: -4 1 1\n" +
			"-4 v: -4 1 1\n" +
			"-4 result: -4 1 1\n" +
			"-3 s: -3 1 1\n" +
			"-3 b: -3 1 1\n" +
			"-3 n: -3 1 1\n" +
			"-3 w: -3 1 1\n" +
			"-3 v: -3 1 1\n" +
			"-3 result: -3 1 1\n" +
			"-5 s: -5 1 1\n" +
			"-7 w: -7 1 1\n" +
			"-7 v: -7 1 1\n" +
			"-6 s b: -6 1 1\n" +
			"-6 b n: -6 1 1\n" +
			"-6 n w: -6 1 1\n" +
			"-6 w v: -6 1 1\n" +
			"-6 v result: -6 1 1\n",
		wantStops: nil,
		wantExit:  0,
	},

	// Case 4: Rule 35.6 (exact example: 66,915 / 66,916 and depths 711 / 712).
	// Not run with AddressSanitizer (14.7, 35.12).
	{
		name:       "start_stack_example_35_6",
		noSanitize: true,
		libs: []librarySource{
			{
				fileName:    "demo.chi",
				headerName:  "demo.h",
				wantDefined: []string{"demo_start", "demo_down"},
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
    int32_t rc = demo_start(NULL, 0, 66915);
    printf("%d\n", (int)rc);
    rc = demo_start(NULL, 0, 66916);
    printf("%d\n", (int)rc);
    int32_t rc0 = demo_down(0, &r);
    printf("%d %" PRId64 "\n", (int)rc0, r);
    rc = demo_down(1, &r);
    printf("%d\n", (int)rc);

    // 35.6: stack = 1048576 -> budget = 245760 -> 711 fits, 712 stops with 401.
    rc = demo_start(NULL, 0, 1048576);
    printf("%d\n", (int)rc);
    int32_t rc711 = demo_down(711, &r);
    printf("%d %" PRId64 "\n", (int)rc711, r);
    rc = demo_down(712, &r);
    printf("%d\n", (int)rc);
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
				wantDefined: []string{
					"ar_start", "ar_zero_pool", "ar_single", "ar_nested",
					"ar_seq", "ar_tick", "ar_open", "ar_insert",
					"ar_has_other_handle", "ar_touch",
				},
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

export "ar_touch" fn touch(buf: mut []u8) {
    if buf.len > 0 {
        buf[0] = 1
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
int32_t ar_touch(uint8_t *buf, int64_t buf_len_);
#endif
`,
			},
		},
		cSrc: `#include "arenas.h"
#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>

int main(void) {
    void *work1 = calloc(1, 64);
    void *work2 = calloc(1, 64);
    void *b1 = malloc(256);
    void *b2 = malloc(256);
    void *b3 = malloc(256);
    if (!work1 || !work2 || !b1 || !b2 || !b3) {
        return 2;
    }
    int64_t r = 0;
    int32_t a[8];

    // Null work block: 0-byte arena with 0-cap pool succeeds, 1-byte arena -> 502 (35.6, 35.12).
    a[0] = ar_start(NULL, 0, 1048576);
    a[1] = ar_zero_pool(&r);
    a[2] = ar_single(1, &r);
    printf("null: %d %d %d\n", (int)a[0], (int)a[1], (int)a[2]);

    // 9-byte work block: nested 1+1 fits (0), single 9 fits (0), single 10 -> 502 (35.6).
    a[0] = ar_start(work1, 9, 1048576);
    a[1] = ar_nested(1, 1, &r);
    a[2] = ar_single(9, &r);
    a[3] = ar_single(10, &r);
    printf("blk9: %d %d %d %d\n", (int)a[0], (int)a[1], (int)a[2], (int)a[3]);

    // 8-byte work block: nested 1+1 -> 502, single 8 -> 0, single 9 -> 502, -1 -> 501, seq 8+8 -> 0.
    a[0] = ar_start(work1, 8, 1048576);
    a[1] = ar_nested(1, 1, &r);
    a[2] = ar_single(8, &r);
    a[3] = ar_single(9, &r);
    a[4] = ar_single(-1, &r);
    a[5] = ar_seq(8, 8, &r);
    printf("blk8: %d %d %d %d %d %d\n",
           (int)a[0], (int)a[1], (int)a[2], (int)a[3], (int)a[4], (int)a[5]);

    // Virtual clock and pool id before second start.
    int64_t t0 = -1, t1 = -1, t2 = -1;
    struct Box *box1 = NULL, *box2 = NULL, *box3 = NULL;
    a[0] = ar_open(b1, 256, 2, &box1);
    a[1] = ar_insert(box1, 42, &r);
    a[2] = ar_tick(&t0);
    printf("open1: %d %d %d %d %" PRId64 "\n",
           (int)a[0], (void *)box1 == b1, (int)a[1], (int)a[2], t0);

    // Refused start changes nothing (work block stays 8 bytes, box1 stays open).
    a[0] = ar_start(work2, 64, 100);
    a[1] = ar_single(9, &r);
    a[2] = ar_has_other_handle(box1, box1, &r);
    printf("refused_start: %d %d %d\n", (int)a[0], (int)a[1], (int)a[2]);
    printf("box1_val: %" PRId64 "\n", r);

    // Second start replaces work block (address and length); box1 stays open; clock and pool ids go on.
    a[0] = ar_start(work2, 64, 1048576);
    a[1] = ar_single(64, &r);
    a[2] = ar_touch((uint8_t *)work2, 1);
    a[3] = ar_touch((uint8_t *)work1, 1);
    a[4] = ar_tick(&t1);
    printf("start2: %d %d %d %d %d %" PRId64 "\n",
           (int)a[0], (int)a[1], (int)a[2], (int)a[3], (int)a[4], t1);

    int64_t match12 = -1, own2 = -1, match13 = -1, match23 = -1, own3 = -1;
    a[0] = ar_open(b2, 256, 2, &box2);
    a[1] = ar_insert(box2, 84, &r);
    a[2] = ar_has_other_handle(box2, box1, &match12);
    a[3] = ar_has_other_handle(box2, box2, &own2);
    printf("pool_ids: %d %d %d %" PRId64 " %d %" PRId64 "\n",
           (int)a[0], (int)a[1], (int)a[2], match12, (int)a[3], own2);

    // After a stop, clock and pool ids still go on.
    a[0] = ar_single(65, &r);
    a[1] = ar_tick(&t2);
    a[2] = ar_open(b3, 256, 2, &box3);
    a[3] = ar_insert(box3, 96, &r);
    a[4] = ar_has_other_handle(box3, box1, &match13);
    a[5] = ar_has_other_handle(box3, box2, &match23);
    a[6] = ar_has_other_handle(box3, box3, &own3);
    printf("after_stop: %d %d %" PRId64 " %d %d %d %" PRId64 " %d %" PRId64 " %d %" PRId64 "\n",
           (int)a[0], (int)a[1], t2, (int)a[2], (int)a[3],
           (int)a[4], match13, (int)a[5], match23, (int)a[6], own3);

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
			"open1: 0 1 0 0 0\n" +
			"refused_start: -8 502 0\n" +
			"box1_val: 42\n" +
			"start2: 0 0 -6 0 0 1000\n" +
			"pool_ids: 0 0 0 0 0 84\n" +
			"after_stop: 502 0 2000 0 0 0 0 0 0 0 96\n",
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
				wantDefined: []string{
					"w_start", "w_open_a", "w_open_b", "w_get_a", "w_get_b",
					"w_stop_one", "w_stop_two", "w_ref_mut_stop",
				},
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
    int32_t r[4];

    r[0] = w_start(NULL, 0, 1048576);
    r[1] = w_open_a(b1, 512, 2, 10, &a1);
    r[2] = w_open_a(b2, 512, 2, 20, &a2);
    r[3] = w_open_a(b3, 512, 2, 30, &a3);
    printf("init: %d %d %d %d %d\n",
           (int)r[0], (int)r[1], (void *)a1 == b1, (int)r[2], (int)r[3]);

    // Closed by a stop -> -7, then opened again -> 0.
    r[0] = w_stop_one(a1, &v64);
    r[1] = w_get_a(a1, &v64);
    r[2] = w_open_a(b1, 512, 2, 11, &a1);
    r[3] = w_get_a(a1, &v64);
    printf("stop1: %d %d %d %d %" PRId64 "\n",
           (int)r[0], (int)r[1], (int)r[2], (int)r[3], v64);

    // Two worlds closed by one stop -> both -7.
    r[0] = w_stop_two(a1, a2, &v64);
    r[1] = w_get_a(a1, &v64);
    r[2] = w_get_a(a2, &v64);
    printf("stop2: %d %d %d\n", (int)r[0], (int)r[1], (int)r[2]);

    // World passed as ref stays open when mut world is closed by stop.
    r[0] = w_open_a(b1, 512, 2, 12, &a1);
    r[1] = w_ref_mut_stop(a3, a1, &v64);
    r[2] = w_get_a(a1, &v64);
    r[3] = w_get_a(a3, &v64);
    printf("ref_stays: %d %d %d %d %" PRId64 "\n",
           (int)r[0], (int)r[1], (int)r[2], (int)r[3], v64);

    // Reopen b1 as another type WorldB, then pass WorldB as WorldA -> -7.
    r[0] = w_open_b(b1, 512, 2, 77, &wb);
    r[1] = w_get_b(wb, &v32);
    r[2] = w_get_a((const struct WorldA *)wb, &v64);
    printf("other_type: %d %d %" PRId32 " %d\n",
           (int)r[0], (int)r[1], v32, (int)r[2]);

    // Moved world (32-byte head copied to another aligned address) -> -7.
    memcpy(moved, b3, 32);
    r[0] = w_get_a((const struct WorldA *)moved, &v64);
    printf("moved: %d\n", (int)r[0]);

    free(moved);
    free(b3);
    free(b2);
    free(b1);
    return 0;
}
`,
		wantStdout: "" +
			"init: 0 0 1 0 0\n" +
			"stop1: 301 -7 0 0 11\n" +
			"stop2: 301 -7 -7\n" +
			"ref_stays: 0 301 -7 0 30\n" +
			"other_type: 0 0 77 -7\n" +
			"moved: -7\n",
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
				wantDefined: []string{
					"st_start", "st_open", "st_ping", "st_trigger", "st_caught",
					"st_arena_stop", "st_arena_ok", "st_print_world",
					"st_open_print", "st_print_attempt", "st_print_nested",
					"st_after",
				},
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

fn do_print(x: mut i64) -> i64 {
    x = 44
    print(1)
    return 1
}

fn inner_print(x: mut i64) -> i64 {
    x = 99
    print(1)
    return 1
}

fn outer_print(a2: mut Arena, x: mut i64) -> i64 {
    x = 88
    match attempt(mut a2, inner_print(mut x)) {
        Ok(v) {
            return v
        }
        Err(stop) {
            return stop.code
        }
    }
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

export "st_open_print" fn open_print(mem: mut Arena, cap: i64, x: mut i64) -> State {
    x = 66
    print(1)
    return State{p: alloc_pool(mut mem, cap)}
}

export "st_print_attempt" fn print_attempt(x: mut i64) -> i64 {
    arena a(64) {
        match attempt(mut a, do_print(mut x)) {
            Ok(v) {
                return v
            }
            Err(stop) {
                return stop.code
            }
        }
    }
}

export "st_print_nested" fn print_nested(x: mut i64) -> i64 {
    arena a1(64) {
        arena a2(64) {
            match attempt(mut a1, outer_print(mut a2, mut x)) {
                Ok(v) {
                    return v
                }
                Err(stop) {
                    return stop.code
                }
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
int32_t st_open_print(void *mem, int64_t mem_len_, int64_t cap, int64_t *x, struct State **result_);
int32_t st_print_attempt(int64_t *x, int64_t *result_);
int32_t st_print_nested(int64_t *x, int64_t *result_);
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
    void *blk2 = malloc(256);
    if (!work || !blk || !blk2) {
        return 2;
    }
    int32_t rc_start = st_start(work, 256, 1048576);
    printf("start: %d\n", (int)rc_start);

    // All 16 triggerable stop codes of 11.2 (R0401 omitted under ASan per 14.7).
    int64_t x = 10;
    int64_t arr[1] = {20};
    int64_t res = 999;
    printf("codes:");
    for (int32_t k = 1; k <= 16; k++) {
#ifdef CHIDOLI_SANITIZED
        if (k == 7) {
            continue;
        }
#endif
        int32_t rc_k = st_trigger(k, &x, arr, 1, &res);
        printf(" %d", (int)rc_k);
    }
    printf("\n");
    // What mut wrote before kind==6 stop stays; result_ is untouched (35.7, 35.8).
    printf("mut_kept: %" PRId64 " %" PRId64 " %" PRId64 "\n", x, arr[0], res);

    // Attempt catches stop -> call returns 0, x restored to 5 (35.8, 34.4).
    int64_t cx = 5;
    int64_t cres = 0;
    int32_t rc_caught = st_caught(&cx, &cres);
    printf("caught: %d %" PRId64 " %" PRId64 "\n", (int)rc_caught, cx, cres);

    // Arenas free again after a stop (35.8).
    int64_t ar1 = 0, ar2 = 0;
    int32_t rc_ar1 = st_arena_stop(&ar1);
    int32_t rc_ar2 = st_arena_ok(&ar2);
    printf("arena_free: %d %d %" PRId64 "\n", (int)rc_ar1, (int)rc_ar2, ar2);

    // Output failure (-103) directly, in an opening (over an already open
    // world so closing its head is observable), in an attempt, and in nested
    // attempts (35.7, 35.8, 35.12, 12.4).
    struct State *st = NULL;
    int32_t rc_open = st_open(blk, 256, 1, &st);
    struct State *st2_prev = NULL;
    int32_t rc_open2 = st_open(blk2, 256, 1, &st2_prev);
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

    int64_t px = 11, pres = 888, ares1 = 771;
    int32_t rc_p1 = st_print_world(st, &px, &pres);
    int32_t rc_ping = st_ping(st, &ares1);

    struct State *sentinel = (struct State *)work;
    struct State *st2 = sentinel;
    int64_t opx = 12, ares2 = 772;
    int32_t rc_op = st_open_print(blk2, 256, 1, &opx, &st2);
    int32_t rc_op_ping = st_ping(st2_prev, &ares2);
    int op_keep = (st2 == sentinel);

    int64_t ax = 13, atres = 777;
    int32_t rc_p2 = st_print_attempt(&ax, &atres);

    int64_t nx = 14, nres = 666;
    int32_t rc_p3 = st_print_nested(&nx, &nres);

    if (dup2(saved_out, 1) < 0) {
        return 2;
    }
    close(saved_out);

    // After -103 in attempts: work block is free again, attempt pointer is
    // cleared (so st_arena_stop gives 301 and its line), then st_after works (35.8, 35.10).
    int64_t ar_ok = 0, ar_st = 0, after = 0;
    int32_t rc_ar_ok = st_arena_ok(&ar_ok);
    int32_t rc_ar_st = st_arena_stop(&ar_st);
    int32_t rc_after = st_after(&after);
    printf("out_fail: %d %d %d %" PRId64 " %" PRId64 " %d %" PRId64 " %d %" PRId64 " %d %d %" PRId64 " %d %" PRId64 " %" PRId64 " %d %" PRId64 " %" PRId64 " %d %" PRId64 " %d %d %" PRId64 "\n",
           (int)rc_open, (int)rc_open2, (int)rc_p1, px, pres, (int)rc_ping, ares1,
           (int)rc_op, opx, op_keep, (int)rc_op_ping, ares2,
           (int)rc_p2, ax, atres,
           (int)rc_p3, nx, nres,
           (int)rc_ar_ok, ar_ok, (int)rc_ar_st,
           (int)rc_after, after);

    free(blk2);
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
			"out_fail: 0 0 -103 55 888 -7 771 -103 66 1 -7 772 -103 44 777 -103 99 666 0 1 301 0 42\n",
		sanWantStdout: "" +
			"start: 0\n" +
			"codes: 101 102 103 104 201 301 501 502 503 504 505 506 508 509 510\n" +
			"mut_kept: 77 88 999\n" +
			"caught: 0 5 102\n" +
			"arena_free: 301 0 1\n" +
			"out_fail: 0 0 -103 55 888 -7 771 -103 66 1 -7 772 -103 44 777 -103 99 666 0 1 301 0 42\n",
		wantStops: []expectedError{
			{code: "R0101", line: 55, column: 19},
			{code: "R0102", line: 59, column: 18},
			{code: "R0103", line: 64, column: 18},
			{code: "R0104", line: 68, column: 20},
			{code: "R0201", line: 73, column: 19},
			{code: "R0301", line: 80, column: 9},
			{code: "R0401", line: 9, column: 12},
			{code: "R0501", line: 87, column: 9},
			{code: "R0502", line: 90, column: 9},
			{code: "R0503", line: 94, column: 28},
			{code: "R0504", line: 102, column: 13},
			{code: "R0505", line: 108, column: 21},
			{code: "R0506", line: 116, column: 22},
			{code: "R0508", line: 123, column: 22},
			{code: "R0509", line: 130, column: 13},
			{code: "R0510", line: 138, column: 13},
			{code: "R0102", line: 15, column: 14},
			{code: "R0301", line: 159, column: 9},
			{code: "R0301", line: 159, column: 9},
		},
		sanWantStops: []expectedError{
			{code: "R0101", line: 55, column: 19},
			{code: "R0102", line: 59, column: 18},
			{code: "R0103", line: 64, column: 18},
			{code: "R0104", line: 68, column: 20},
			{code: "R0201", line: 73, column: 19},
			{code: "R0301", line: 80, column: 9},
			{code: "R0501", line: 87, column: 9},
			{code: "R0502", line: 90, column: 9},
			{code: "R0503", line: 94, column: 28},
			{code: "R0504", line: 102, column: 13},
			{code: "R0505", line: 108, column: 21},
			{code: "R0506", line: 116, column: 22},
			{code: "R0508", line: 123, column: 22},
			{code: "R0509", line: 130, column: 13},
			{code: "R0510", line: 138, column: 13},
			{code: "R0102", line: 15, column: 14},
			{code: "R0301", line: 159, column: 9},
			{code: "R0301", line: 159, column: 9},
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
				chiSrc: `struct World {
    p: Pool[i64]
    val: i64
}

extern "bridge_cb" fn bridge_cb() -> i32

fn helper(x: i64) -> i64 {
    return x + 1
}

export "liba_start"

export "liba_open" fn open_a(mem: mut Arena, cap: i64, val: i64) -> World {
    return World{p: alloc_pool(mut mem, cap), val: helper(val)}
}

export "liba_tick" fn tick_a() -> i64 {
    return clock_ns()
}

export "liba_read" fn read_a(w: ref World) -> i64 {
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
struct World;
int32_t bridge_cb(void);
int32_t liba_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t liba_open(void *mem, int64_t mem_len_, int64_t cap, int64_t val, struct World **result_);
int32_t liba_tick(int64_t *result_);
int32_t liba_read(const struct World *w, int64_t *result_);
int32_t liba_call_ext(int32_t *result_);
#endif
`,
			},
			{
				fileName:    "libb.chi",
				headerName:  "libb.h",
				buildArgs:   []string{"--virtual-clock"},
				wantDefined: []string{"libb_start", "libb_open", "libb_tick", "libb_read", "libb_stop"},
				chiSrc: `struct World {
    p: Pool[i64]
    val: i64
}

fn helper(x: i64) -> i64 {
    return x + 2
}

export "libb_start"

export "libb_open" fn open_b(mem: mut Arena, cap: i64, val: i64) -> World {
    return World{p: alloc_pool(mut mem, cap), val: helper(val)}
}

export "libb_tick" fn tick_b() -> i64 {
    return clock_ns()
}

export "libb_read" fn read_b(w: ref World) -> i64 {
    return w.val
}

export "libb_stop" fn stop_b(w: mut World) -> i64 {
    assert(false)
    return w.val
}
`,
				handHeader: `#ifndef CHIDOLI_HEADER_libb_start
#define CHIDOLI_HEADER_libb_start
#include <stdbool.h>
#include <stdint.h>
struct World;
int32_t libb_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t libb_open(void *mem, int64_t mem_len_, int64_t cap, int64_t val, struct World **result_);
int32_t libb_tick(int64_t *result_);
int32_t libb_read(const struct World *w, int64_t *result_);
int32_t libb_stop(struct World *w, int64_t *result_);
#endif
`,
			},
		},
		extraC: []cSource{
			{
				fileName: "libb_wrap.c",
				src: `// Separate translation unit for libb.h so no C file includes two headers
// that both declare struct World (35.5).
#include "libb.h"
#include <stddef.h>
#include <stdint.h>

int32_t wrap_libb_start(void *memory, int64_t memory_len_, int64_t stack) {
    return libb_start(memory, memory_len_, stack);
}

int32_t wrap_libb_open(void *mem, int64_t mem_len_, int64_t cap, int64_t val, void **result_) {
    struct World *w = NULL;
    int32_t rc = libb_open(mem, mem_len_, cap, val, &w);
    if (rc == 0) {
        *result_ = w;
    }
    return rc;
}

int32_t wrap_libb_tick(int64_t *result_) {
    return libb_tick(result_);
}

int32_t wrap_libb_read(const void *w, int64_t *result_) {
    return libb_read((const struct World *)w, result_);
}

int32_t wrap_libb_stop(void *w, int64_t *result_) {
    return libb_stop((struct World *)w, result_);
}
`,
			},
		},
		cSrc: `#include "liba.h"
#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>

int32_t wrap_libb_start(void *memory, int64_t memory_len_, int64_t stack);
int32_t wrap_libb_open(void *mem, int64_t mem_len_, int64_t cap, int64_t val, void **result_);
int32_t wrap_libb_tick(int64_t *result_);
int32_t wrap_libb_read(const void *w, int64_t *result_);
int32_t wrap_libb_stop(void *w, int64_t *result_);

static int64_t cb_b_clock = -1;

int32_t bridge_cb(void) {
    // Calling liba twice from inside liba's extern -> -1 both times (35.7, 35.10);
    // calling libb from inside liba's extern -> 0 (35.9).
    int64_t dummy = 0;
    int32_t ra1 = liba_tick(&dummy);
    int32_t ra2 = liba_tick(&dummy);
    int32_t rb = wrap_libb_tick(&cb_b_clock);
    if (ra1 != -1 || ra2 != -1 || rb != 0) {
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
    int32_t r[4];

    // Starting liba does not start libb.
    r[0] = liba_start(NULL, 0, 1048576);
    r[1] = wrap_libb_tick(&t);
    r[2] = wrap_libb_start(NULL, 0, 1048576);
    printf("starts: %d %d %d\n", (int)r[0], (int)r[1], (int)r[2]);

    struct World *wa = NULL;
    void *wb = NULL;
    int64_t va = 0, vb = 0;
    r[0] = liba_open(ba, 256, 1, 10, &wa);
    r[1] = wrap_libb_open(bb, 256, 1, 20, &wb);
    r[2] = liba_read(wa, &va);
    r[3] = wrap_libb_read(wb, &vb);
    printf("open: %d %d %d %" PRId64 " %d %" PRId64 "\n",
           (int)r[0], (int)r[1], (int)r[2], va, (int)r[3], vb);

    // World of another library with the same type name and fields -> -7 (35.7, 35.10).
    r[0] = liba_read((const struct World *)wb, &va);
    r[1] = wrap_libb_read(wa, &vb);
    printf("cross_world: %d %d\n", (int)r[0], (int)r[1]);

    // Independent virtual clocks (35.6).
    int64_t ta0 = -1, tb0 = -1, ta1 = -1;
    r[0] = liba_tick(&ta0);
    r[1] = wrap_libb_tick(&tb0);
    r[2] = liba_tick(&ta1);
    printf("clocks: %d %" PRId64 " %d %" PRId64 " %d %" PRId64 "\n",
           (int)r[0], ta0, (int)r[1], tb0, (int)r[2], ta1);

    // Extern function called by liba may call libb, but not liba (35.7, 35.9, 35.10).
    int32_t ext_res = 0;
    r[0] = liba_call_ext(&ext_res);
    printf("cb: %d %d %" PRId64 "\n", (int)r[0], (int)ext_res, cb_b_clock);

    // Stop in libb closes wb, leaves wa open (35.8).
    r[0] = wrap_libb_stop(wb, &vb);
    r[1] = wrap_libb_read(wb, &vb);
    r[2] = liba_read(wa, &va);
    printf("stop_b: %d %d %d %" PRId64 "\n", (int)r[0], (int)r[1], (int)r[2], va);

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
	"R0201": {"[", "load4", "load8", "store4", "store8"},
	"R0301": {"assert"},
	"R0401": {"down", "recurse", "do_deep"},
	"R0501": {"arena", "alloc_pool"},
	"R0502": {"arena"},
	"R0503": {"alloc_pool", "alloc_zeroed", "alloc_filled", "alloc_list"},
	"R0504": {"append"},
	"R0505": {"copy_string"},
	"R0506": {"insert"},
	"R0508": {"put"},
	"R0509": {"restore"},
	"R0510": {"save"},
}

func checkStopAnchorsList(t *testing.T, tc libraryCallCase, stops []expectedError) {
	t.Helper()
	if len(stops) == 0 {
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
	for i, s := range stops {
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

func checkStopAnchors(t *testing.T, tc libraryCallCase) {
	t.Helper()
	checkStopAnchorsList(t, tc, tc.wantStops)
	checkStopAnchorsList(t, tc, tc.sanWantStops)
}

func checkLibraryCallCaseCompiles(t *testing.T, runner testRunner, listed bool, ccs []detectedCC, tc libraryCallCase) {
	t.Helper()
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
	for _, ec := range tc.extraC {
		writeCLIFile(t, filepath.Join(dir, ec.fileName), ec.src)
	}
	for _, cc := range ccs {
		objPath := filepath.Join(dir, cc.name+"_main.o")
		ccArgs := []string{"-std=c11", "-Wall", "-Wextra", "-Werror"}
		if tc.needsPthread {
			ccArgs = append(ccArgs, "-pthread")
		}
		ccArgs = append(ccArgs, "-c", cPath, "-o", objPath)
		ccRes := runner.execCmd(dir, cc.path, ccArgs...)
		failListed(t, listed, runner.checkBuildOK(ccRes, cc.name+" -std=c11", "main.c"))
		if !tc.noSanitize {
			sanObjPath := filepath.Join(dir, cc.name+"_main_san.o")
			sanArgs := []string{"-std=c11", "-Wall", "-Wextra", "-Werror", "-pthread", "-DCHIDOLI_SANITIZED=1", "-Dmain=chidoli_test_main", "-c", cPath, "-o", sanObjPath}
			sanRes := runner.execCmd(dir, cc.path, sanArgs...)
			failListed(t, listed, runner.checkBuildOK(sanRes, cc.name+" -std=c11 -DCHIDOLI_SANITIZED=1", "main.c"))
		}
		for _, ec := range tc.extraC {
			ecPath := filepath.Join(dir, ec.fileName)
			ecObjPath := filepath.Join(dir, cc.name+"_"+strings.TrimSuffix(ec.fileName, ".c")+".o")
			ecArgs := []string{"-std=c11", "-Wall", "-Wextra", "-Werror"}
			if tc.needsPthread {
				ecArgs = append(ecArgs, "-pthread")
			}
			ecArgs = append(ecArgs, "-c", ecPath, "-o", ecObjPath)
			ecRes := runner.execCmd(dir, cc.path, ecArgs...)
			failListed(t, listed, runner.checkBuildOK(ecRes, cc.name+" -std=c11", ec.fileName))
			if !tc.noSanitize {
				sanEcObjPath := filepath.Join(dir, cc.name+"_"+strings.TrimSuffix(ec.fileName, ".c")+"_san.o")
				sanEcArgs := []string{"-std=c11", "-Wall", "-Wextra", "-Werror", "-pthread", "-DCHIDOLI_SANITIZED=1", "-c", ecPath, "-o", sanEcObjPath}
				sanEcRes := runner.execCmd(dir, cc.path, sanEcArgs...)
				failListed(t, listed, runner.checkBuildOK(sanEcRes, cc.name+" -std=c11 -DCHIDOLI_SANITIZED=1", ec.fileName))
			}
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
			checkLibraryCallCaseCompiles(t, runner, listed, ccs, tc)
		})
	}

	t.Run("san_runner", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		cPath := filepath.Join(dir, "san_runner.c")
		writeCLIFile(t, cPath, sanThreadRunnerC)
		for _, cc := range ccs {
			objPath := filepath.Join(dir, cc.name+"_san_runner.o")
			ccRes := runner.execCmd(dir, cc.path, "-std=c11", "-Wall", "-Wextra", "-Werror", "-pthread", "-c", cPath, "-o", objPath)
			failListed(t, listed, runner.checkBuildOK(ccRes, cc.name+" -std=c11", "san_runner.c"))
		}
	})
}

// TestCompilerLibraryCalls checks rules 35.4 to 35.10 and 35.12 by building
// libraries with `chidoli build --library`, generating headers with
// `chidoli check --c-header`, compiling and linking C programs with Clang (and
// real GCC where installed; see isRealGCC in cheader_test.go, since on macOS
// `gcc` is Clang), running them with a time limit, and checking exact stdout,
// stderr and exit code.
func TestCompilerLibraryCalls(t *testing.T) {
	runner, listed := setupLayoutSectionTest(t, "35")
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
