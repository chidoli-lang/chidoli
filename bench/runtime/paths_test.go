package main

import (
	"bytes"
	"fmt"
	"math"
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
	}
	for _, tc := range invalid {
		t.Run("reject "+tc.name, func(t *testing.T) {
			if _, _, err := parsePathOutput(tc.out, 2); err == nil {
				t.Fatalf("parsePathOutput(%s) succeeded, want error", tc.name)
			}
		})
	}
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
