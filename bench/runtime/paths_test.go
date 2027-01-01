package main

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/bench/benchutil"
)

func TestParseArgsPaths(t *testing.T) {
	valid := []struct {
		name string
		args []string
		want cliConfig
	}{
		{"paths default", []string{"-paths"}, cliConfig{runs: defaultRuns, paths: true}},
		{"paths with runs", []string{"-paths", "-runs", "3"}, cliConfig{runs: 3, paths: true}},
		{"runs then paths", []string{"-runs", "1000", "-paths"}, cliConfig{runs: 1000, paths: true}},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseArgs(tc.args)
			if err != nil {
				t.Fatalf("parseArgs(%v) unexpected error: %v", tc.args, err)
			}
			if got != tc.want {
				t.Fatalf("parseArgs(%v) = %+v, want %+v", tc.args, got, tc.want)
			}
		})
	}

	invalid := []struct {
		name string
		args []string
	}{
		{"paths with accept", []string{"-paths", "-accept"}},
		{"accept with paths", []string{"-accept", "-paths"}},
		{"paths with only", []string{"-paths", "-only", "calls_rare"}},
		{"paths with empty only", []string{"-paths", "-only="}},
		{"paths with ratios-out", []string{"-paths", "-ratios-out", "/tmp/r.json"}},
		{"paths with offset", []string{"-paths", "-offset", "1"}},
		{"paths with runs zero", []string{"-paths", "-runs", "0"}},
		{"paths with runs above max", []string{"-paths", "-runs", "1001"}},
		{"paths with extra arg", []string{"-paths", "calls_rare"}},
	}
	for _, tc := range invalid {
		t.Run("reject "+tc.name, func(t *testing.T) {
			if _, err := parseArgs(tc.args); err == nil {
				t.Fatalf("parseArgs(%v) succeeded, want error", tc.args)
			}
		})
	}
}

func TestParsePathOutput(t *testing.T) {
	validOut := strings.Join([]string{
		"1000",
		"1050",
		"3914142439244200052",
		"path 1 110",
		"path 2 220",
		"path 3 330",
		"path 4 0",
		"path 5 550",
		"",
	}, "\n")
	checksum, sums, err := parsePathOutput(validOut, 2)
	if err != nil {
		t.Fatalf("parsePathOutput(valid) unexpected error: %v", err)
	}
	if checksum != "3914142439244200052" {
		t.Fatalf("checksum = %q, want 3914142439244200052", checksum)
	}
	wantSums := [numCallsRarePaths]int64{110, 220, 330, 0, 550}
	if sums != wantSums {
		t.Fatalf("sums = %v, want %v", sums, wantSums)
	}

	invalid := []struct {
		name string
		out  string
	}{
		{"empty", ""},
		{
			"missing path line",
			"1000\n1050\n42\npath 1 10\npath 2 20\npath 3 30\npath 4 40\n",
		},
		{
			"extra path line",
			"1000\n1050\n42\npath 1 10\npath 2 20\npath 3 30\npath 4 40\npath 5 50\npath 6 60\n",
		},
		{
			"negative path sum",
			"1000\n1050\n42\npath 1 10\npath 2 20\npath 3 -1\npath 4 40\npath 5 50\n",
		},
		{
			"malformed prefix",
			"1000\n1050\n42\nkind 1 10\npath 2 20\npath 3 30\npath 4 40\npath 5 50\n",
		},
		{
			"wrong path index",
			"1000\n1050\n42\npath 1 10\npath 3 20\npath 2 30\npath 4 40\npath 5 50\n",
		},
		{
			"missing value",
			"1000\n1050\n42\npath 1\npath 2 20\npath 3 30\npath 4 40\npath 5 50\n",
		},
		{
			"extra token",
			"1000\n1050\n42\npath 1 10 extra\npath 2 20\npath 3 30\npath 4 40\npath 5 50\n",
		},
		{
			"non-integer value",
			"1000\n1050\n42\npath 1 10\npath 2 nope\npath 3 30\npath 4 40\npath 5 50\n",
		},
		{
			"paths longer than the frames",
			"1000\n1050\n42\npath 1 10\npath 2 20\npath 3 30\npath 4 40\npath 5 1951\n",
		},
		{
			"negative frame time",
			"-1\n1050\n42\npath 1 10\npath 2 20\npath 3 30\npath 4 40\npath 5 50\n",
		},
		{
			"path sum overflow",
			"9223372036854775807\n0\n42\npath 1 9223372036854775807\npath 2 1\npath 3 0\npath 4 0\npath 5 0\n",
		},
	}
	for _, tc := range invalid {
		t.Run("reject "+tc.name, func(t *testing.T) {
			if _, _, err := parsePathOutput(tc.out, 2); err == nil {
				t.Fatalf("parsePathOutput(%s) succeeded, want error", tc.name)
			}
		})
	}
	// Three frames whose sum wraps int64 back to a positive value >= pathSum:
	// 2*MaxInt64 + 200 wraps to 198, which is >= 150 unless overflow is checked.
	t.Run("reject frame sum overflow wrapping positive", func(t *testing.T) {
		out := "9223372036854775807\n9223372036854775807\n200\n42\npath 1 10\npath 2 20\npath 3 30\npath 4 40\npath 5 50\n"
		if _, _, err := parsePathOutput(out, 3); err == nil {
			t.Fatal("parsePathOutput(frame sum overflow wrapping positive) succeeded, want error")
		}
	})
}

func TestComputePathRowsAndReport(t *testing.T) {
	// Distinct values for every (version, place, path) and 3 runs per place
	// with unsorted values so the per-place median is exercised.
	const stepsPerRun = 100
	var byVerPlace [3][numPlaces][][numCallsRarePaths]int64
	var wantPlaceMed [3][numCallsRarePaths][numPlaces]float64

	for v := 0; v < 3; v++ {
		for p := 0; p < numPlaces; p++ {
			var r0, r1, r2 [numCallsRarePaths]int64
			for k := 0; k < numCallsRarePaths; k++ {
				medNsPerStep := int64(1000*(k+1) + 100*(3-v) + 17*(p+1)*(p+1) + v*3 + k*7)
				// Unsorted 3 runs: median is medNsPerStep, mean differs.
				r0[k] = (medNsPerStep + 90) * stepsPerRun
				r1[k] = (medNsPerStep - 10) * stepsPerRun
				r2[k] = medNsPerStep * stepsPerRun
				wantPlaceMed[v][k][p] = float64(medNsPerStep)
			}
			byVerPlace[v][p] = [][numCallsRarePaths]int64{r0, r1, r2}
		}
	}

	rows, err := computePathRows(byVerPlace, stepsPerRun)
	if err != nil {
		t.Fatalf("computePathRows unexpected error: %v", err)
	}
	if len(rows) != numCallsRarePaths {
		t.Fatalf("got %d rows, want %d", len(rows), numCallsRarePaths)
	}

	var wantChiTotal float64
	for k := 0; k < numCallsRarePaths; k++ {
		wantChiTotal += meanPlaces(wantPlaceMed[0][k])
	}

	const tol = 1e-12
	for k, r := range rows {
		wantChi := meanPlaces(wantPlaceMed[0][k])
		wantChk := meanPlaces(wantPlaceMed[1][k])
		wantUnc := meanPlaces(wantPlaceMed[2][k])
		wantVsChk := wantChi / wantChk
		wantVsUnc := wantChi / wantUnc
		wantShare := wantChi / wantChiTotal

		if r.name != callsRarePathNames[k] {
			t.Errorf("row %d name = %q, want %q", k, r.name, callsRarePathNames[k])
		}
		if math.Abs(r.chidoliNs-wantChi) > tol {
			t.Errorf("row %d chidoliNs = %.12f, want %.12f", k, r.chidoliNs, wantChi)
		}
		if math.Abs(r.checkedNs-wantChk) > tol {
			t.Errorf("row %d checkedNs = %.12f, want %.12f", k, r.checkedNs, wantChk)
		}
		if math.Abs(r.uncheckedNs-wantUnc) > tol {
			t.Errorf("row %d uncheckedNs = %.12f, want %.12f", k, r.uncheckedNs, wantUnc)
		}
		if math.Abs(r.vsChecked-wantVsChk) > tol {
			t.Errorf("row %d vsChecked = %.12f, want %.12f", k, r.vsChecked, wantVsChk)
		}
		if math.Abs(r.vsUnchecked-wantVsUnc) > tol {
			t.Errorf("row %d vsUnchecked = %.12f, want %.12f", k, r.vsUnchecked, wantVsUnc)
		}
		if math.Abs(r.share-wantShare) > tol {
			t.Errorf("row %d share = %.12f, want %.12f", k, r.share, wantShare)
		}
	}

	spec := workloadSpec{name: "calls_rare", count: 32, warmup: 50, measured: 1000}
	var buf bytes.Buffer
	if err := writePathsReport(&buf, "cc", 3, spec, "12345", rows); err != nil {
		t.Fatalf("writePathsReport unexpected error: %v", err)
	}
	report := buf.String()
	for _, want := range []string{
		"# Chidoli calls_rare Path Times",
		"| Path | Chidoli | Share | checked C | unchecked C | vs checked C | vs unchecked C |",
		fmt.Sprintf("| %s | %s | %.1f%% | %s | %s | %.3fx | %.3fx |",
			rows[0].name, fmtNs(rows[0].chidoliNs), rows[0].share*100, fmtNs(rows[0].checkedNs), fmtNs(rows[0].uncheckedNs), rows[0].vsChecked, rows[0].vsUnchecked),
		fmt.Sprintf("| %s | %s | %.1f%% | %s | %s | %.3fx | %.3fx |",
			rows[4].name, fmtNs(rows[4].chidoliNs), rows[4].share*100, fmtNs(rows[4].checkedNs), fmtNs(rows[4].uncheckedNs), rows[4].vsChecked, rows[4].vsUnchecked),
	} {
		if !strings.Contains(report, want) {
			t.Errorf("paths report missing %q\nfull report:\n%s", want, report)
		}
	}
}

func TestCallsRarePathsSmallRun(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping calls_rare -paths integration test in -short mode")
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

	// With 20 warm-up frames for 50 measured ones, sums that included the warm-up
	// would be longer than the measured frames, which parsePathOutput refuses.
	// A path 4 in unchecked C is far shorter than a clock step of 1 us; over
	// 1,600 steps some of them still cross one, so its sum is positive.
	small := workloadSpec{
		name:      "calls_rare",
		count:     32,
		warmup:    20,
		measured:  50,
		hostFile:  "calls_rare_host.c",
		libSymbol: "calls_rare_wide",
	}

	bins, plainBin, err := buildCallsRarePaths(compilerBin, cc, tmpDir, small)
	if err != nil {
		t.Fatalf("buildCallsRarePaths: %v", err)
	}

	_, plainChecksum, _, err := runBinary(plainBin, small.measured)
	if err != nil {
		t.Fatalf("runBinary(plain): %v", err)
	}
	wantSum := fmt.Sprintf("%d", expectedCallsRareChecksum(int64(small.count), int64(small.warmup), int64(small.measured)))
	if plainChecksum != wantSum {
		t.Fatalf("plain checksum = %q, want %q", plainChecksum, wantSum)
	}

	// Verify every version and place agrees on the checksum and has 5 positive sums.
	for v := 0; v < 3; v++ {
		for p := 0; p < numPlaces; p++ {
			sum, pathSums, err := runPathBinary(bins[v][p], small.measured)
			if err != nil {
				t.Fatalf("runPathBinary(%s, +%d): %v", versionNames[v], placeShifts[p], err)
			}
			if sum != plainChecksum {
				t.Fatalf("%s place +%d checksum = %q, want %q", versionNames[v], placeShifts[p], sum, plainChecksum)
			}
			for k, ns := range pathSums {
				if ns <= 0 {
					t.Errorf("%s place +%d path %d sum = %d, want > 0", versionNames[v], placeShifts[p], k+1, ns)
				}
			}
		}
	}

	rows, checksum, err := measureCallsRarePaths(bins, plainBin, small, 1)
	if err != nil {
		t.Fatalf("measureCallsRarePaths: %v", err)
	}
	if checksum != plainChecksum {
		t.Fatalf("measureCallsRarePaths checksum = %q, want %q", checksum, plainChecksum)
	}
	if len(rows) != numCallsRarePaths {
		t.Fatalf("got %d rows, want %d", len(rows), numCallsRarePaths)
	}
}

// TestCallsRarePathsControlledClock runs calls_rare_host.c with -DPATH_TIMES
// against a test-controlled clock and stub library functions where each of the
// five paths advances the clock by a distinct amount. Swapping any two path
// labels or misaccounting warm-up frames changes the exact reported sums.
func TestCallsRarePathsControlledClock(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}

	const (
		count    = 2
		warmup   = 1
		measured = 2
	)
	hostRaw, err := workloadFS.ReadFile("workloads/calls_rare_host.c")
	if err != nil {
		t.Fatal(err)
	}
	hostPatched, err := patchSource(hostRaw, true, count, warmup, measured)
	if err != nil {
		t.Fatal(err)
	}
	hostPath := filepath.Join(dir, "calls_rare_host.c")
	if err := os.WriteFile(hostPath, hostPatched, 0o644); err != nil {
		t.Fatal(err)
	}

	// Minimal header matching the declarations calls_rare_host.c uses.
	hdr := `struct World;
int32_t calls_rare_start(void *work, int64_t work_len, int64_t stack_limit);
int32_t calls_rare_open(void *block, int64_t block_len, int64_t cap, int64_t seed, struct World **out);
int32_t calls_rare_text(const uint8_t *text, int64_t text_len, int64_t salt, int64_t *out);
int32_t calls_rare_wide(const int64_t *a, int64_t a_len, int64_t *b, int64_t b_len, int64_t k0, int64_t k1, int64_t k2, int64_t k3, int64_t *out);
int32_t calls_rare_trip(struct World *w, const int64_t *vals, int64_t vals_len, int64_t idx, int64_t *out);
int32_t calls_rare_peek(const struct World *w, int64_t *out);
`
	if err := os.WriteFile(filepath.Join(dir, "calls_rare.h"), []byte(hdr), 0o644); err != nil {
		t.Fatal(err)
	}

	driver := `#define PATH_TIMES
#define CHD_CUSTOM_CLOCK
#include <stdint.h>
#include <stddef.h>

static int64_t fake_clock_ns = 1000;
static int64_t clock_ns(void) { return fake_clock_ns; }

static int64_t cur_frame = -1;
static int64_t text_calls = 0;

/* Distinct per-frame multipliers (warm-up frame 0 -> 4, measured frames 1, 2 -> 1, 2)
 * so every subset of frames produces a different path sum. */
static int64_t frame_mult(void) {
    if (cur_frame <= 0) return 4;
    return cur_frame;
}

struct World;

int32_t calls_rare_start(void *work, int64_t work_len, int64_t stack_limit) {
    (void)work; (void)work_len; (void)stack_limit;
    return 0;
}

int32_t calls_rare_open(void *block, int64_t block_len, int64_t cap, int64_t seed, struct World **out) {
    (void)block_len; (void)cap; (void)seed;
    fake_clock_ns += 71 * frame_mult();
    *out = (struct World *)block;
    return 0;
}

int32_t calls_rare_text(const uint8_t *text, int64_t text_len, int64_t salt, int64_t *out) {
    (void)text; (void)text_len;
    if (text_calls % (2 * 64) == 0) cur_frame++;
    text_calls++;
    fake_clock_ns += 11 * frame_mult();
    *out = salt;
    return 0;
}

int32_t calls_rare_wide(const int64_t *a, int64_t a_len, int64_t *b, int64_t b_len,
                        int64_t k0, int64_t k1, int64_t k2, int64_t k3, int64_t *out) {
    (void)a_len; (void)b_len; (void)k0; (void)k1; (void)k2; (void)k3;
    uintptr_t aa = (uintptr_t)a;
    uintptr_t bb = (uintptr_t)b;
    int refused = (a == NULL || (aa & 7u) != 0 || (aa < bb + 64u && bb < aa + 64u));
    if (refused) {
        fake_clock_ns += 37 * frame_mult();
        return -3;
    }
    fake_clock_ns += 23 * frame_mult();
    *out = 1;
    return 0;
}

int32_t calls_rare_trip(struct World *w, const int64_t *vals, int64_t vals_len, int64_t idx, int64_t *out) {
    (void)w; (void)vals; (void)vals_len; (void)idx; (void)out;
    fake_clock_ns += 53 * frame_mult();
    return 201;
}

int32_t calls_rare_peek(const struct World *w, int64_t *out) {
    (void)w;
    *out = 0;
    return 0;
}

#include "calls_rare_host.c"
`
	driverPath := filepath.Join(dir, "clock_driver.c")
	binPath := filepath.Join(dir, "clock_driver")
	if err := os.WriteFile(driverPath, []byte(driver), 0o644); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"-I", dir}, cFlags...)
	args = append(args, "-o", binPath, driverPath)
	if out, err := exec.Command(benchutil.CCompiler(), args...).CombinedOutput(); err != nil {
		t.Fatalf("compile clock driver: %v\n%s", err, out)
	}

	_, gotSums, err := runPathBinary(binPath, measured)
	if err != nil {
		t.Fatalf("runPathBinary: %v", err)
	}
	// Measured frames 1 and 2 have multipliers 1 and 2 (sum 3), while warm-up
	// frame 0 has multiplier 4.
	const weightedSteps = int64(count) * (1 + 2)
	wantSums := [numCallsRarePaths]int64{
		weightedSteps * 64 * 11,      // Path 1: TEXT_REPS=64, 11 ns each
		weightedSteps * 256 * 23,     // Path 2: WIDE_REPS=256, 23 ns each
		weightedSteps * 2 * 256 * 37, // Path 3: 2 * REFUSE_REPS=512, 37 ns each
		weightedSteps * 1 * 53,       // Path 4: 1 trip, 53 ns
		weightedSteps * 256 * 71,     // Path 5: REOPEN_REPS=256, 71 ns each
	}
	if gotSums != wantSums {
		t.Fatalf("controlled clock path sums = %v, want %v", gotSums, wantSums)
	}
}
