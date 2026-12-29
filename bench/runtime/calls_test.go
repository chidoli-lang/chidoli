package main

import (
	"debug/elf"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/bench/benchutil"
)

// TestCallsCheckedRefusals checks rules 35.6, 35.7, and 35.8 in calls_checked.c:
// refusal codes (-1 to -4, -6 to -8; no -5 since no function takes a str) in
// rule order, null/alignment/length/overlap/world checks, and stop recovery
// closing only mut worlds.
func TestCallsCheckedRefusals(t *testing.T) {
	checkedSrc, err := workloadFS.ReadFile("workloads/calls_checked.c")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	repoRoot, err := benchutil.FindRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	compilerBin, err := benchutil.BuildCompiler(repoRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	chiPath := filepath.Join(repoRoot, "bench", "runtime", "workloads", "calls.chi")
	if _, err := writeLibraryHeader(compilerBin, dir, chiPath, "calls.h"); err != nil {
		t.Fatal(err)
	}
	incPath := filepath.Join(dir, "calls_checked_inc.c")
	if err := os.WriteFile(incPath, checkedSrc, 0o644); err != nil {
		t.Fatal(err)
	}

	driver := fmt.Sprintf(`#include %q
#include <limits.h>
#include <stdlib.h>

int main(void) {
    void *work = malloc(4096);
    void *block0 = malloc(4096);
    void *block1 = malloc(4096);
    void *moved = malloc(4096);
    if (!work || !block0 || !block1 || !moved) return 2;
    memset(work, 0, 4096);

    struct World *w0 = NULL;
    struct World *w1 = NULL;
    int64_t out = 777;

    /* 1. Before start: -2 beats pointer checks (-3, -4). */
    if (calls_open(NULL, -1, 32, NULL) != -2) return 10;
    if (calls_step(NULL, 1, 0) != -2) return 11;

    /* 2. Busy (-1) beats -2 and does not clear the flag. */
    (void)atomic_flag_test_and_set_explicit(&chd_busy, memory_order_acquire);
    if (calls_start(NULL, -1, 0) != -1) return 12;
    if (calls_open(NULL, -1, 32, NULL) != -1) return 13;
    if (!atomic_flag_test_and_set_explicit(&chd_busy, memory_order_acquire)) return 14;
    atomic_flag_clear_explicit(&chd_busy, memory_order_release);

    /* 3. calls_start checks in order: -4 before -3 before -8. */
    if (calls_start((char *)work + 1, -1, 0) != -4) return 15;
    if (calls_start(work, (int64_t)1073741825, 0) != -4) return 16;
    if (calls_start((void *)(UINTPTR_MAX - 7u), 8, 1048576) != -4) return 17;
    if (calls_start((char *)work + 8, 64, 0) != -3) return 18;
    if (calls_start(NULL, 64, 0) != -3) return 19;
    if (calls_start(work, 4096, 73631) != -8) return 20;
    /* Refused starts must leave the library unstarted. */
    if (calls_open(block0, 4096, 32, &w0) != -2) return 21;

    /* Exact minimum stack (65536 + 4*2024 = 73632) succeeds (11.3, 35.6). */
    if (calls_start(work, 4096, 73632) != 0) return 57;
    /* Null work block with length 0 is accepted (35.6). */
    if (calls_start(NULL, 0, 1048576) != 0) return 22;
    /* Replace with real work block for overlap checks. */
    if (calls_start(work, 4096, 1048576) != 0) return 23;

    /* 4. calls_open checks: -4 (len < 32+s, wrap), -3 (null, align, result_), -6 (overlap). */
    if (calls_open(NULL, 599, 32, NULL) != -4) return 24;
    if (calls_open((char *)block0 + 8, 600, 32, NULL) != -3) return 25;
    if (calls_open(NULL, 600, 32, &w0) != -3) return 26;
    if (calls_open(block0, 4096, 32, NULL) != -3) return 27;
    if (calls_open(block0, 4096, 32, (struct World **)((char *)block0 + 16)) != -6) return 28;
    if (calls_open(work, 4096, 32, &w0) != -6) return 29;

    /* Open two valid worlds. */
    if (calls_open(block0, 4096, 32, &w0) != 0 || w0 != (struct World *)block0) return 30;
    if (calls_open(block1, 4096, 32, &w1) != 0 || w1 != (struct World *)block1) return 31;
    if (calls_seed(w0, 5) != 0) return 32;
    if (calls_seed(w1, 9) != 0) return 33;

    /* 5. World checks: -4 (wrap), -3 (null, align), -7 (moved, wrong type, closed), -6 (overlap). */
    if (calls_step((struct World *)(UINTPTR_MAX - 7u), 1, 0) != -4) return 61;
    if (calls_step(NULL, 1, 0) != -3) return 34;
    if (calls_step((struct World *)((char *)block0 + 8), 1, 0) != -3) return 35;
    memcpy(moved, block0, 4096);
    if (calls_step((struct World *)moved, 1, 0) != -7) return 36;
    ((chd_world_head *)moved)->self = moved;
    ((chd_world_head *)moved)->type_id = work;
    if (calls_step((struct World *)moved, 1, 0) != -7) return 37;
    /* -7 on world comes before -3 on result_ and before -6. */
    if (calls_read((const struct World *)moved, 0, NULL) != -7) return 38;
    /* Overlap between ref world and result_ gives -6. */
    if (calls_read(w0, 0, (int64_t *)w0) != -6) return 39;

    /* 6. Slice and mut-number checks in order. */
    int64_t a[8] = {1, 2, 3, 4, 5, 6, 7, 8};
    int64_t b[8] = {0};
    /* -4 on src before -3 on dst; 1 GiB limit and 2^64 wrap on slice; misaligned 0-length slice still gives -3. */
    if (calls_mix(a, -1, NULL, 1, 1, &out) != -4) return 40;
    if (calls_mix(a, (int64_t)134217729, b, 8, 1, &out) != -4) return 58;
    if (calls_mix((const int64_t *)(UINTPTR_MAX - 7u), 1, b, 8, 1, NULL) != -4) return 59;
    if (calls_mix((const int64_t *)((char *)a + 4), 0, b, -1, 1, &out) != -3) return 41;
    if (calls_mix(NULL, 0, b, 8, 1, &out) != 0 || out != 0) return 42;
    /* Overlap between src and dst, src/dst/result_ and work, and between mut numbers a and b. */
    if (calls_mix(a, 8, a + 4, 4, 1, &out) != -6) return 43;
    if (calls_mix(a, 8, b, 8, 1, &b[3]) != -6) return 44;
    if (calls_mix((const int64_t *)work, 8, b, 8, 1, &out) != -6) return 62;
    if (calls_mix(a, 8, (int64_t *)work, 8, 1, &out) != -6) return 45;
    int64_t x = 1, y = 2;
    if (calls_accum((int64_t *)(UINTPTR_MAX - 7u), NULL, 1) != -4) return 60;
    if (calls_accum(&x, &x, 3) != -6) return 46;
    if (calls_accum(&x, (int64_t *)work, 3) != -6) return 47;
    if (calls_accum(&x, &y, 3) != 0 || x != 4 || y != 6) return 48;

    /* Each other pair of ranges that a call can see overlap (35.7). */
    if (calls_mix(a, 8, b, 8, 1, (int64_t *)work) != -6) return 63;
    if (calls_mix(a, 8, b, 8, 1, &a[3]) != -6) return 64;
    if (calls_accum((int64_t *)work, &y, 3) != -6) return 65;
    if (calls_open(moved, 4096, 32, (struct World **)work) != -6) return 66;
    if (calls_read(w0, 0, (int64_t *)work) != -6) return 67;
    /* A world counts as its whole block. */
    if (calls_read(w0, 0, (int64_t *)((char *)block0 + 2048)) != -6) return 68;
    if (calls_start(block0, 4096, 1048576) != 0) return 69;
    if (calls_step(w0, 1, 0) != -6) return 70;
    if (calls_read(w0, 0, &out) != -6) return 71;
    if (calls_start(work, 4096, 1048576) != 0) return 72;

    /* The length in a head: too short and over 1 GiB. Its wrap at 2^64 would
       need a block within 1 GiB of the end of the addresses. */
    memcpy(moved, block0, 4096);
    ((chd_world_head *)moved)->self = moved;
    ((chd_world_head *)moved)->block_len = 599;
    if (calls_step((struct World *)moved, 1, 0) != -7) return 73;
    ((chd_world_head *)moved)->block_len = 1073741825;
    if (calls_step((struct World *)moved, 1, 0) != -7) return 74;

    /* 7. Stops (35.8): open stops leave result_ unchanged; mut world closes on stop. */
    struct World *saved = w0;
    if (calls_open(moved, 4096, -1, &saved) != 501) return 49;
    if (saved != w0) return 50;
    if (calls_open(moved, 600, 32, &saved) != 503) return 51;
    if (saved != w0) return 52;

    /* Force tick overflow (R0101) in w0: w0 closes, w1 stays open. */
    world_data(w0)->tick = INT64_MAX;
    if (calls_step(w0, 1, 0) != 101) return 53;
    if (calls_step(w0, 1, 0) != -7) return 54;
    if (calls_read(w0, 0, &out) != -7) return 55;
    if (calls_read(w1, 0, &out) != 0) return 56;

    free(moved);
    free(block1);
    free(block0);
    free(work);
    return 0;
}
`, incPath)

	for _, tc := range []struct {
		name  string
		flags []string
	}{
		{"plain", nil},
		{"asan_ubsan", []string{"-fsanitize=address,undefined"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := compileCWithFlags(t, dir, "calls_refusals_"+tc.name, []byte(driver), tc.flags...)
			if got := runCExitCodeArgs(t, bin); got != 0 {
				t.Fatalf("refusal driver exited %d, want 0", got)
			}
		})
	}
}

// TestCallsLibraryStartStack checks rules 11.3 and 35.6 on the Chidoli library
// of calls.chi: open_world has cost 2024, so calls_start refuses 73,631 (-8)
// and accepts 73,632 (0).
func TestCallsLibraryStartStack(t *testing.T) {
	dir := t.TempDir()
	repoRoot, err := benchutil.FindRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	compilerBin, err := benchutil.BuildCompiler(repoRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	chiPath := filepath.Join(repoRoot, "bench", "runtime", "workloads", "calls.chi")
	if _, err := writeLibraryHeader(compilerBin, dir, chiPath, "calls.h"); err != nil {
		t.Fatal(err)
	}
	libObj := filepath.Join(dir, "calls_lib.o")
	buildCmd := exec.Command(compilerBin, chidoliLibraryArgs(chiPath, libObj)...)
	buildCmd.Dir = dir
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build library calls.chi: %v\n%s", err, out)
	}

	driver := `#include "calls.h"
#include <stdlib.h>

int main(void) {
    void *work = malloc(4096);
    if (!work) return 2;
    if (calls_start(work, 4096, 73631) != -8) return 10;
    if (calls_start(work, 4096, 73632) != 0) return 11;
    free(work);
    return 0;
}
`
	driverPath := filepath.Join(dir, "calls_stack_driver.c")
	if err := os.WriteFile(driverPath, []byte(driver), 0o644); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(dir, "calls_stack_driver")
	args := append([]string{"-I", dir}, cFlags...)
	args = append(args, "-o", binPath, driverPath, libObj)
	ccCmd := exec.Command(benchutil.CCompiler(), args...)
	ccCmd.Dir = dir
	if out, err := ccCmd.CombinedOutput(); err != nil {
		t.Fatalf("compile stack driver: %v\n%s", err, out)
	}
	if got := runCExitCodeArgs(t, binPath); got != 0 {
		t.Fatalf("Chidoli library stack driver exited %d, want 0", got)
	}
}

func TestCallsLibraryShifts(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping library shift verification test in -short mode")
	}

	repoRoot, err := benchutil.FindRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	tmpDir := t.TempDir()
	compilerBin, err := benchutil.BuildCompiler(repoRoot, tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeCommonHeader(tmpDir); err != nil {
		t.Fatal(err)
	}
	cc := benchutil.CCompiler()
	small := workloadSpec{
		name:      "calls",
		count:     16,
		warmup:    1,
		measured:  1,
		hostFile:  "calls_host.c",
		libSymbol: "calls_step",
	}

	bins, err := buildWorkload(compilerBin, cc, tmpDir, small)
	if err != nil {
		t.Fatalf("buildWorkload(calls): %v", err)
	}
	if _, err := measureWorkload(bins, small, 1, 0); err != nil {
		t.Fatalf("measureWorkload(calls): %v", err)
	}

	// Replacing +16 with +0 must fail shift verification for every version.
	for v := 0; v < 3; v++ {
		t.Run("duplicate +0 at +16 for "+versionNames[v], func(t *testing.T) {
			data, err := os.ReadFile(bins[v][0])
			if err != nil {
				t.Fatal(err)
			}
			dupPath := filepath.Join(t.TempDir(), filepath.Base(bins[v][1]))
			if err := os.WriteFile(dupPath, data, 0o755); err != nil {
				t.Fatal(err)
			}
			broken := bins
			broken[v][1] = dupPath
			err = verifyWorkloadShifts(broken, small)
			if err == nil {
				t.Fatalf("verifyWorkloadShifts succeeded with %s +16 replaced by +0", versionNames[v])
			}
			if !strings.Contains(err.Error(), versionNames[v]) {
				t.Fatalf("error = %q, want mention of %q", err.Error(), versionNames[v])
			}
		})
	}

	// Drop -include for only the host or only the library pad header and verify
	// that buildWorkload catches each missing shift.
	for _, tc := range []struct {
		name     string
		dropPat  string
		wantPart string
		padStart string
		padEnd   string
	}{
		{"drop host pad", "*/pad_*.h", "host", padStartSymbol, padEndSymbol},
		{"drop library pad", "*/lib_pad_*.h", "library", libPadStartSymbol, libPadEndSymbol},
	} {
		t.Run(tc.name, func(t *testing.T) {
			noPadDir := t.TempDir()
			if err := writeCommonHeader(noPadDir); err != nil {
				t.Fatal(err)
			}
			dropCC := filepath.Join(t.TempDir(), "cc_drop.sh")
			script := fmt.Sprintf(`#!/bin/sh
n=$#
i=0
skip=0
while [ "$i" -lt "$n" ]; do
    arg=$1
    shift
    i=$((i + 1))
    if [ "$skip" -eq 1 ]; then
        skip=0
        continue
    fi
    if [ "$arg" = "-include" ]; then
        next=$1
        case "$next" in
            %s)
                skip=1
                continue
                ;;
        esac
    fi
    set -- "$@" "$arg"
done
exec %s "$@"
`, tc.dropPat, shQuote(cc))
			if err := os.WriteFile(dropCC, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			_, err := buildWorkload(compilerBin, dropCC, noPadDir, small)
			if err == nil {
				t.Fatalf("buildWorkload succeeded when %s was dropped", tc.name)
			}
			msg := err.Error()
			if !strings.Contains(msg, tc.wantPart) ||
				(!strings.Contains(msg, tc.padStart) && !strings.Contains(msg, tc.padEnd)) ||
				!strings.Contains(msg, "not found") {
				t.Fatalf("error = %q, want %q and missing pad symbol (%q or %q)",
					msg, tc.wantPart, tc.padStart, tc.padEnd)
			}
		})
	}
}

func TestELFShiftTargetLibraryPad(t *testing.T) {
	const textSect = elf.SectionIndex(1)

	t.Run("accepts shifted host and library pads", func(t *testing.T) {
		var hostNames, libNames [numPlaces]string
		var hostAddrs, libAddrs [numPlaces]uint64
		for p, shift := range placeShifts {
			hostEnd := uint64(0x1080 + shift)
			libEnd := uint64(0x2080 + shift)
			syms := []elf.Symbol{
				elfLabelSym(padStartSymbol, textSect, 0x1040),
				elfLabelSym(padEndSymbol, textSect, hostEnd),
				elfFuncSym("bench_main", textSect, hostEnd),
				elfLabelSym(libPadStartSymbol, textSect, 0x2040),
				elfLabelSym(libPadEndSymbol, textSect, libEnd),
				elfFuncSym("calls_step", textSect, libEnd),
			}
			var err error
			if hostNames[p], hostAddrs[p], err = elfShiftTargetWithPad(syms, "bench_main", padStartSymbol, padEndSymbol); err != nil {
				t.Fatalf("host shift +%d: %v", shift, err)
			}
			if libNames[p], libAddrs[p], err = elfShiftTargetWithPad(syms, "calls_step", libPadStartSymbol, libPadEndSymbol); err != nil {
				t.Fatalf("lib shift +%d: %v", shift, err)
			}
		}
		if err := checkShiftTargets(hostNames, hostAddrs); err != nil {
			t.Fatalf("host checkShiftTargets: %v", err)
		}
		if err := checkShiftTargets(libNames, libAddrs); err != nil {
			t.Fatalf("lib checkShiftTargets: %v", err)
		}
	})

	t.Run("fails when library pad end symbol is missing", func(t *testing.T) {
		syms := []elf.Symbol{
			elfLabelSym(padStartSymbol, textSect, 0x1040),
			elfLabelSym(padEndSymbol, textSect, 0x1080),
			elfFuncSym("bench_main", textSect, 0x1080),
			elfFuncSym("calls_step", textSect, 0x2080),
		}
		_, _, err := elfShiftTargetWithPad(syms, "calls_step", libPadStartSymbol, libPadEndSymbol)
		if err == nil {
			t.Fatal("expected error when library pad end symbol is missing")
		}
		if !strings.Contains(err.Error(), libPadEndSymbol) {
			t.Fatalf("error = %q, want mention of %q", err.Error(), libPadEndSymbol)
		}
	})
}

func TestCallsOnlyCLI(t *testing.T) {
	cfg, err := parseArgs([]string{"-only", "calls"})
	if err != nil {
		t.Fatalf("parseArgs(-only calls): %v", err)
	}
	if cfg.only != "calls" {
		t.Fatalf("cfg.only = %q, want calls", cfg.only)
	}
	specs, err := selectWorkloads(cfg.only)
	if err != nil {
		t.Fatalf("selectWorkloads(calls): %v", err)
	}
	if len(specs) != 1 || specs[0].name != "calls" {
		t.Fatalf("selectWorkloads(calls) = %+v, want [calls]", specs)
	}
}
