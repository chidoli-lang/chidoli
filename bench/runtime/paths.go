package main

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/chidoli-lang/chidoli/bench/benchutil"
)

const numCallsRarePaths = 5

var callsRarePathNames = [numCallsRarePaths]string{
	"1: ref str",
	"2: >6-word params",
	"3: refused (-3, -6)",
	"4: stop R0201 + -7",
	"5: reopen + peek",
}

type pathRow struct {
	name        string
	chidoliNs   float64
	checkedNs   float64
	uncheckedNs float64
	vsChecked   float64
	vsUnchecked float64
	share       float64
}

func runPaths(runs int) error {
	specs, err := selectWorkloads("calls_rare")
	if err != nil {
		return err
	}
	w := specs[0]

	repoRoot, err := benchutil.FindRepoRoot()
	if err != nil {
		return err
	}
	tmpDir, err := os.MkdirTemp("", "chidoli-rt-paths-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	compilerBin, err := benchutil.BuildCompiler(repoRoot, tmpDir)
	if err != nil {
		return err
	}
	if err := writeCommonHeader(tmpDir); err != nil {
		return err
	}
	cc := benchutil.CCompiler()

	bins, plainBin, err := buildCallsRarePaths(compilerBin, cc, tmpDir, w)
	if err != nil {
		return err
	}
	rows, checksum, err := measureCallsRarePaths(bins, plainBin, w, runs)
	if err != nil {
		return err
	}
	if err := writePathsReport(os.Stdout, cc, runs, w, checksum, rows); err != nil {
		return fmt.Errorf("write paths report: %w", err)
	}
	return nil
}

func buildCallsRarePaths(compilerBin, cc, tmpDir string, w workloadSpec) ([3][numPlaces]string, string, error) {
	bins, err := buildLibraryBinsWithHostFlags(compilerBin, cc, tmpDir, w, true, []string{"-DPATH_TIMES"})
	if err != nil {
		return bins, "", err
	}
	if err := verifyWorkloadShifts(bins, w); err != nil {
		return bins, "", err
	}

	// Build one unshifted binary without PATH_TIMES so checksums can be checked
	// against the normal build at little cost.
	hostPath := filepath.Join(tmpDir, w.hostFile)
	plainHostObj := filepath.Join(tmpDir, w.name+"_plain_host.o")
	args := append([]string{"-I", tmpDir}, cCompileFlags()...)
	args = append(args, "-c", hostPath, "-o", plainHostObj)
	cmd := exec.Command(cc, args...)
	cmd.Dir = tmpDir
	if out, err := cmd.CombinedOutput(); err != nil {
		return bins, "", fmt.Errorf("compile plain %s: %v\n%s", w.hostFile, err, out)
	}

	plainBin := filepath.Join(tmpDir, w.name+"_plain")
	libObj := filepath.Join(tmpDir, fmt.Sprintf("%s_chi_lib_p%d.o", w.name, placeShifts[0]))
	linkArgs := append([]string{}, cFlags...)
	linkArgs = append(linkArgs, "-o", plainBin, plainHostObj, libObj)
	linkCmd := exec.Command(cc, linkArgs...)
	linkCmd.Dir = tmpDir
	if out, err := linkCmd.CombinedOutput(); err != nil {
		return bins, "", fmt.Errorf("link plain %s: %v\n%s", w.name, err, out)
	}
	return bins, plainBin, nil
}

func parsePathOutput(out string, wantFrames int) (string, [numCallsRarePaths]int64, error) {
	var sums [numCallsRarePaths]int64
	trimmed := strings.TrimSpace(out)
	if trimmed == "" {
		return "", sums, fmt.Errorf("empty output, want %d lines", wantFrames+1+numCallsRarePaths)
	}
	lines := strings.Split(trimmed, "\n")
	wantLines := wantFrames + 1 + numCallsRarePaths
	if len(lines) != wantLines {
		return "", sums, fmt.Errorf("got %d lines, want %d", len(lines), wantLines)
	}
	var frameSum, pathSum int64
	for i := 0; i < wantFrames; i++ {
		v, err := strconv.ParseInt(strings.TrimSpace(lines[i]), 10, 64)
		if err != nil || v < 0 {
			return "", sums, fmt.Errorf("invalid frame time line %d: %q", i+1, lines[i])
		}
		if v > math.MaxInt64-frameSum {
			return "", sums, fmt.Errorf("frame time sum overflows int64 on line %d", i+1)
		}
		frameSum += v
	}
	checksum := strings.TrimSpace(lines[wantFrames])
	if checksum == "" {
		return "", sums, fmt.Errorf("missing checksum on line %d", wantFrames+1)
	}
	for k := 0; k < numCallsRarePaths; k++ {
		lineIdx := wantFrames + 1 + k
		fields := strings.Fields(lines[lineIdx])
		if len(fields) != 3 || fields[0] != "path" || fields[1] != strconv.Itoa(k+1) {
			return "", sums, fmt.Errorf("malformed path line %d: %q", lineIdx+1, lines[lineIdx])
		}
		v, err := strconv.ParseInt(fields[2], 10, 64)
		if err != nil || v < 0 {
			return "", sums, fmt.Errorf("invalid path time on line %d: %q", lineIdx+1, lines[lineIdx])
		}
		sums[k] = v
		if v > math.MaxInt64-pathSum {
			return "", sums, fmt.Errorf("path time sum overflows int64 on line %d", lineIdx+1)
		}
		pathSum += v
	}
	// The five paths of a measured frame lie between its two clock reads, so
	// this holds on any clock that never goes back.
	if pathSum > frameSum {
		return "", sums, fmt.Errorf("the paths take %d ns, more than the %d ns of the measured frames", pathSum, frameSum)
	}
	return checksum, sums, nil
}

func runPathBinary(bin string, wantFrames int) (string, [numCallsRarePaths]int64, error) {
	cmd := exec.Command(bin)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		retry := exec.Command(bin)
		var stderr bytes.Buffer
		retry.Stderr = &stderr
		_ = retry.Run()
		return "", [numCallsRarePaths]int64{}, fmt.Errorf("run %s: %v\nstderr of a second run: %s", filepath.Base(bin), err, stderr.String())
	}
	checksum, sums, err := parsePathOutput(stdout.String(), wantFrames)
	if err != nil {
		return "", sums, fmt.Errorf("%s: %w", filepath.Base(bin), err)
	}
	return checksum, sums, nil
}

func measureCallsRarePaths(bins [3][numPlaces]string, plainBin string, w workloadSpec, runs int) ([]pathRow, string, error) {
	_, wantChecksum, _, err := runBinary(plainBin, w.measured)
	if err != nil {
		return nil, "", fmt.Errorf("plain %s: %w", w.name, err)
	}

	var byVerPlace [3][numPlaces][][numCallsRarePaths]int64
	for r := 0; r < runs; r++ {
		for p := 0; p < numPlaces; p++ {
			for _, v := range runOrder(r*numPlaces+p, 0) {
				sum, pathSums, err := runPathBinary(bins[v][p], w.measured)
				if err != nil {
					return nil, "", err
				}
				if sum != wantChecksum {
					return nil, "", fmt.Errorf("%s: checksum mismatch for %s on run %d place +%d: got %q, want %q",
						w.name, versionNames[v], r+1, placeShifts[p], sum, wantChecksum)
				}
				byVerPlace[v][p] = append(byVerPlace[v][p], pathSums)
			}
		}
	}

	rows, err := computePathRows(byVerPlace, w.measured*w.count)
	if err != nil {
		return nil, "", err
	}
	return rows, wantChecksum, nil
}

func computePathRows(byVerPlace [3][numPlaces][][numCallsRarePaths]int64, stepsPerRun int) ([]pathRow, error) {
	if stepsPerRun <= 0 {
		return nil, fmt.Errorf("stepsPerRun must be positive, got %d", stepsPerRun)
	}
	var figs [3][numCallsRarePaths]float64
	for v := 0; v < 3; v++ {
		for k := 0; k < numCallsRarePaths; k++ {
			var placeFigs [numPlaces]float64
			for p := 0; p < numPlaces; p++ {
				runs := byVerPlace[v][p]
				if len(runs) == 0 {
					return nil, fmt.Errorf("missing path runs for %s at place +%d", versionNames[v], placeShifts[p])
				}
				perRun := make([]float64, len(runs))
				for r, s := range runs {
					perRun[r] = float64(s[k]) / float64(stepsPerRun)
				}
				placeFigs[p] = medianFloat64(perRun)
			}
			figs[v][k] = meanPlaces(placeFigs)
		}
	}

	var chiTotal float64
	for k := 0; k < numCallsRarePaths; k++ {
		chiTotal += figs[0][k]
	}
	if !isValidRatio(chiTotal) {
		return nil, fmt.Errorf("non-positive Chidoli total path time: %v", chiTotal)
	}

	rows := make([]pathRow, numCallsRarePaths)
	for k := 0; k < numCallsRarePaths; k++ {
		chi, chk, unc := figs[0][k], figs[1][k], figs[2][k]
		if !isValidRatio(chi) || !isValidRatio(chk) || !isValidRatio(unc) {
			return nil, fmt.Errorf("non-positive figure for path %d (chidoli=%v, checked=%v, unchecked=%v)", k+1, chi, chk, unc)
		}
		rows[k] = pathRow{
			name:        callsRarePathNames[k],
			chidoliNs:   chi,
			checkedNs:   chk,
			uncheckedNs: unc,
			vsChecked:   chi / chk,
			vsUnchecked: chi / unc,
			share:       chi / chiTotal,
		}
	}
	return rows, nil
}

func writePathsReport(w io.Writer, cc string, runs int, spec workloadSpec, checksum string, rows []pathRow) error {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "# Chidoli calls_rare Path Times\n\n")
	writeMachineInfo(&buf, cc, runs)
	fmt.Fprintf(&buf, "- Workload: `%s` (%d steps/frame, %d warm-up frames, %d measured frames, checksum `%s`)\n",
		spec.name, spec.count, spec.warmup, spec.measured, checksum)
	fmt.Fprintln(&buf, "- Statistic: arithmetic mean of 4 code places; each place is the median across runs of the per-step mean over measured frames (recorded only, never judged). Each path includes about one clock read per step; path 4 in unchecked C is little else, so its ratio against unchecked C says nothing.")
	fmt.Fprintln(&buf)

	fmt.Fprintln(&buf, "| Path | Chidoli | Share | checked C | unchecked C | vs checked C | vs unchecked C |")
	fmt.Fprintln(&buf, "| --- | ---: | ---: | ---: | ---: | ---: | ---: |")
	for _, r := range rows {
		fmt.Fprintf(&buf, "| %s | %s | %.1f%% | %s | %s | %.3fx | %.3fx |\n",
			r.name, fmtNs(r.chidoliNs), r.share*100, fmtNs(r.checkedNs), fmtNs(r.uncheckedNs), r.vsChecked, r.vsUnchecked)
	}
	_, err := buf.WriteTo(w)
	return err
}
