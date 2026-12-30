package main

import (
	"strings"
	"testing"

	"github.com/tkakkie/chidoli/bench/benchutil"
)

// The code of attempts stays at one place, so its check must still see a
// pad that is missing or of the wrong size, and a function not aligned.
func TestVerifyAlignedAttempts(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real-build alignment test in -short mode")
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
	specs, err := selectWorkloads("attempts")
	if err != nil {
		t.Fatal(err)
	}
	small := specs[0]
	small.count, small.warmup, small.measured = 8, 1, 1
	bins, err := buildWorkload(compilerBin, benchutil.CCompiler(), tmpDir, small)
	if err != nil {
		t.Fatal(err)
	}
	for v := range bins {
		broken := bins
		broken[v][1] = bins[v][0]
		if err := verifyWorkloadShifts(broken, small); err == nil || !strings.Contains(err.Error(), versionNames[v]) {
			t.Errorf("%s with +16 replaced by +0: %v", versionNames[v], err)
		}
	}
	// The C versions have no aligned function, so three places are not.
	if err := verifyAligned(bins[1], "bench_main"); err == nil || !strings.Contains(err.Error(), "is not aligned to 64 bytes") {
		t.Errorf("a function that is not aligned: %v", err)
	}
	other := small
	other.alignedSymbol = ""
	if err := verifyWorkloadShifts(bins, other); err == nil {
		t.Error("the check for four places accepted code at one place")
	}
}
