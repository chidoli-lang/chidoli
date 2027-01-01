package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

const (
	testHelperEnv = "CHIDOLI_RT_TEST_HELPER"
	acceptModeEnv = "CHIDOLI_RT_ACCEPT_MODE"
	touchMiBEnv   = "CHIDOLI_RT_TOUCH_MIB"
	framesEnv     = "CHIDOLI_RT_FRAMES"
)

func TestMain(m *testing.M) {
	switch os.Getenv(testHelperEnv) {
	case "":
		os.Exit(m.Run())
	case "accept-child":
		runAcceptChildHelper()
	case "main-accept":
		if err := os.Setenv(testHelperEnv, "accept-child"); err != nil {
			fmt.Fprintf(os.Stderr, "helper setenv: %v\n", err)
			os.Exit(3)
		}
		main()
		os.Exit(0)
	case "touch-mem":
		runTouchMemHelper()
	default:
		fmt.Fprintf(os.Stderr, "unknown %s=%q\n", testHelperEnv, os.Getenv(testHelperEnv))
		os.Exit(2)
	}
}

func runAcceptChildHelper() {
	cfg, err := parseArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "helper parseArgs: %v\n", err)
		os.Exit(2)
	}
	if cfg.runs != acceptPlaceRuns || cfg.ratiosOut == "" {
		fmt.Fprintf(os.Stderr, "helper unexpected args: %+v\n", cfg)
		os.Exit(2)
	}

	mode := os.Getenv(acceptModeEnv)
	switch mode {
	case "no-file-run-2":
		if cfg.offset == 1 {
			os.Exit(0)
		}
	case "bad-json-run-4":
		if cfg.offset == 3 {
			if err := os.WriteFile(cfg.ratiosOut, []byte("{not json"), 0o600); err != nil {
				fmt.Fprintf(os.Stderr, "helper write bad json: %v\n", err)
				os.Exit(2)
			}
			os.Exit(0)
		}
	case "pass", "miss-binding", "miss-goal", "omit-workload-run-4", "checksum-mismatch-run-4", "missing-checksum-run-4", "fail-run-3", "fail-silent-run-3":
	default:
		fmt.Fprintf(os.Stderr, "unknown %s=%q\n", acceptModeEnv, mode)
		os.Exit(2)
	}

	wrs := make([]workloadRatio, 0, len(defaultWorkloads))
	for j, w := range defaultWorkloads {
		if mode == "omit-workload-run-4" && cfg.offset == 3 && j == 0 {
			continue
		}
		chk := 1.01
		unc := 1.02
		if mode == "miss-binding" && j == 0 && cfg.offset >= 2 {
			chk = w.targetChecked + 0.05
		}
		if mode == "miss-goal" && j == 0 {
			unc = w.targetUnchecked + 0.05
		}
		wr := makeWorkloadRatio(w.name, chk, unc)
		if mode == "checksum-mismatch-run-4" && cfg.offset == 3 && j == 0 {
			wr.Checksum = "999"
		}
		if mode == "missing-checksum-run-4" && cfg.offset == 3 && j == 0 {
			wr.Checksum = ""
		}
		wrs = append(wrs, wr)
	}
	if err := writeRatiosFile(cfg.ratiosOut, runRatios{Workloads: wrs}); err != nil {
		fmt.Fprintf(os.Stderr, "helper writeRatiosFile: %v\n", err)
		os.Exit(2)
	}
	if cfg.offset == 2 {
		switch mode {
		case "fail-run-3":
			fmt.Fprintln(os.Stderr, "simulated child failure on run 3")
			os.Exit(1)
		case "fail-silent-run-3":
			os.Exit(1)
		}
	}
	os.Exit(0)
}

func runTouchMemHelper() {
	mib, err := strconv.Atoi(os.Getenv(touchMiBEnv))
	if err != nil || mib <= 0 {
		fmt.Fprintf(os.Stderr, "invalid %s=%q\n", touchMiBEnv, os.Getenv(touchMiBEnv))
		os.Exit(2)
	}
	frames := 1
	if s := os.Getenv(framesEnv); s != "" {
		frames, err = strconv.Atoi(s)
		if err != nil || frames <= 0 {
			fmt.Fprintf(os.Stderr, "invalid %s=%q\n", framesEnv, s)
			os.Exit(2)
		}
	}

	buf := make([]byte, mib<<20)
	var sum byte
	for i := 0; i < len(buf); i += 4096 {
		buf[i] = byte(i/4096 + 1)
		sum ^= buf[i]
	}
	runtime.KeepAlive(buf)
	if sum == 0 && buf[0] == 0 {
		os.Exit(3)
	}

	for i := 0; i < frames; i++ {
		fmt.Println(1000)
	}
	fmt.Println(42)
	os.Exit(0)
}

func TestRunBinaryPeakRSS(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const wantMiB = 64
	t.Setenv(testHelperEnv, "touch-mem")
	t.Setenv(touchMiBEnv, strconv.Itoa(wantMiB))
	t.Setenv(framesEnv, "2")

	frames, sum, rss, err := runBinary(exe, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 2 || sum != "42" {
		t.Fatalf("frames=%v sum=%q, want 2 frames and checksum 42", frames, sum)
	}
	const minBytes = int64(wantMiB) << 20
	const maxBytes = int64(1) << 30
	if rss < minBytes || rss >= maxBytes {
		t.Fatalf("peakRSS = %d bytes, want in [%d, %d)", rss, minBytes, maxBytes)
	}
}

func TestMeasureWorkloadPeakRSSMax(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bins, _ := fakeVersions(t, 2)
	countFile := filepath.Join(t.TempDir(), "count")

	// Replace only one middle place (place +32) of checked C (version 1) so
	// that it touches 256 MiB only on its middle repetition (run 2 of 3).
	const spikeMiB = 256
	script := fmt.Sprintf(`#!/bin/sh
n=$(cat %s 2>/dev/null || echo 0)
n=$((n + 1))
echo "$n" > %s
if [ "$n" -eq 2 ]; then
    exec env %s=touch-mem %s=%d %s=2 %s
fi
echo 1000
echo 1000
echo 42
`, shQuote(countFile), shQuote(countFile), testHelperEnv, touchMiBEnv, spikeMiB, framesEnv, shQuote(exe))
	if err := os.WriteFile(bins[1][2], []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	w := workloadSpec{name: "fake", measured: 2}
	res, err := measureWorkload(bins, w, 3, 0)
	if err != nil {
		t.Fatal(err)
	}

	const minSpike = int64(spikeMiB) << 20
	const maxSpike = int64(16) << 30 // only a wrong unit exceeds it

	gotSpike := res.stats[1].peakRSS
	if gotSpike < minSpike || gotSpike >= maxSpike {
		t.Fatalf("checked C peakRSS = %d bytes, want in [%d, %d)", gotSpike, minSpike, maxSpike)
	}
	for _, v := range []int{0, 2} {
		got := res.stats[v].peakRSS
		if got <= 0 {
			t.Fatalf("%s peakRSS = %d bytes, want > 0", versionNames[v], got)
		}
		if gotSpike < 2*got {
			t.Fatalf("checked C peakRSS (%d) not at least twice %s (%d)", gotSpike, versionNames[v], got)
		}
	}
}

func TestFmtPlaceSpread(t *testing.T) {
	cases := []struct {
		name string
		in   [numPlaces]float64
		want string
	}{
		{"all equal", [numPlaces]float64{100, 100, 100, 100}, "1.000x"},
		{"fastest first slowest last", [numPlaces]float64{100, 120, 150, 200}, "2.000x"},
		{"slowest first fastest last", [numPlaces]float64{250, 180, 150, 100}, "2.500x"},
		{"fastest middle slowest middle", [numPlaces]float64{120, 80, 200, 150}, "2.500x"},
		{"fastest first slowest middle", [numPlaces]float64{100, 150, 120, 130}, "1.500x"},
		{"fastest middle slowest last", [numPlaces]float64{120, 110, 80, 160}, "2.000x"},
		{"zero at first", [numPlaces]float64{0, 100, 120, 150}, "n/a"},
		{"zero at middle", [numPlaces]float64{100, 0, 120, 150}, "n/a"},
		{"zero at last", [numPlaces]float64{100, 120, 150, 0}, "n/a"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := fmtPlaceSpread(tc.in); got != tc.want {
				t.Fatalf("fmtPlaceSpread(%v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestRunBinaryFrameTimes(t *testing.T) {
	writeScript := func(t *testing.T, name, body string) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("zero accepted", func(t *testing.T) {
		bin := writeScript(t, "zero.sh", "echo 0\necho 1000\necho 42\n")
		frames, sum, _, err := runBinary(bin, 2)
		if err != nil {
			t.Fatalf("runBinary unexpected error: %v", err)
		}
		if len(frames) != 2 || frames[0] != 0 || frames[1] != 1000 || sum != "42" {
			t.Fatalf("got frames=%v sum=%q, want [0 1000] and \"42\"", frames, sum)
		}
	})

	t.Run("negative rejected", func(t *testing.T) {
		bin := writeScript(t, "neg.sh", "echo 1000\necho -1\necho 42\n")
		if _, _, _, err := runBinary(bin, 2); err == nil {
			t.Fatal("runBinary with negative frame time succeeded, want error")
		} else if !strings.Contains(err.Error(), "invalid frame time") {
			t.Fatalf("error %q missing \"invalid frame time\"", err.Error())
		}
	})
}

func TestRunBinaryStderrDevNull(t *testing.T) {
	binDir := t.TempDir()
	childSrc := `#define _POSIX_C_SOURCE 200809L
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>

int main(void) {
    const char *count_path = getenv("CHIDOLI_TEST_COUNT_FILE");
    int count = 0;
    if (count_path != NULL && count_path[0] != '\0') {
        FILE *cf = fopen(count_path, "r");
        if (cf != NULL) {
            if (fscanf(cf, "%d", &count) != 1) count = 0;
            fclose(cf);
        }
        count += 1;
        cf = fopen(count_path, "w");
        if (cf == NULL) return 2;
        fprintf(cf, "%d\n", count);
        fclose(cf);
    }

    struct stat st, null_st;
    if (fstat(STDERR_FILENO, &st) != 0 || stat("/dev/null", &null_st) != 0) {
        return 2;
    }
    int is_devnull = S_ISCHR(st.st_mode) && st.st_dev == null_st.st_dev && st.st_rdev == null_st.st_rdev;
    if (count <= 1 && !is_devnull) {
        return 3;
    }

    const char *fail = getenv("CHIDOLI_TEST_STDERR_FAIL");
    if (fail != NULL && fail[0] != '\0') {
        printf("stdout before failure\n");
        fflush(stdout);
        size_t n = strlen(fail);
        ssize_t ignored = write(STDERR_FILENO, fail, n);
        (void)ignored;
        return count <= 1 ? 4 : 5;
    }
    const char note[] = "stop[R0201] timed stop line\n";
    ssize_t ignored = write(STDERR_FILENO, note, sizeof(note) - 1u);
    (void)ignored;
    printf("1000\n2000\n42\n");
    return 0;
}
`
	bin := compileC(t, binDir, "stderr_check", []byte(childSrc))

	readCount := func(t *testing.T, path string) int {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", path, err)
		}
		n, err := strconv.Atoi(strings.TrimSpace(string(raw)))
		if err != nil {
			t.Fatalf("parse count %q: %v", string(raw), err)
		}
		return n
	}

	t.Run("devnull on timed run", func(t *testing.T) {
		countPath := filepath.Join(t.TempDir(), "count")
		t.Setenv("CHIDOLI_TEST_COUNT_FILE", countPath)
		t.Setenv("CHIDOLI_TEST_STDERR_FAIL", "")
		frames, sum, _, err := runBinary(bin, 2)
		if err != nil {
			t.Fatalf("runBinary failed: %v", err)
		}
		if len(frames) != 2 || frames[0] != 1000 || frames[1] != 2000 || sum != "42" {
			t.Fatalf("got frames=%v sum=%q, want [1000 2000] and \"42\"", frames, sum)
		}
		if got := readCount(t, countPath); got != 1 {
			t.Fatalf("run count = %d, want 1", got)
		}
	})

	t.Run("rerun captures stderr on failure", func(t *testing.T) {
		countPath := filepath.Join(t.TempDir(), "count")
		t.Setenv("CHIDOLI_TEST_COUNT_FILE", countPath)
		const wantMsg = "stop[R9999] child error detail\n"
		const wantSub = "stderr of a second run: " + wantMsg
		t.Setenv("CHIDOLI_TEST_STDERR_FAIL", wantMsg)
		_, _, _, err := runBinary(bin, 2)
		if err == nil {
			t.Fatal("runBinary succeeded, want error")
		}
		if !strings.Contains(err.Error(), "exit status 4") || !strings.HasSuffix(err.Error(), wantSub) {
			t.Fatalf("error = %q, want exit status 4 and suffix %q", err.Error(), wantSub)
		}
		if got := readCount(t, countPath); got != 2 {
			t.Fatalf("run count = %d, want 2", got)
		}
	})

	t.Run("no rerun on parse error", func(t *testing.T) {
		countPath := filepath.Join(t.TempDir(), "count")
		t.Setenv("CHIDOLI_TEST_COUNT_FILE", countPath)
		t.Setenv("CHIDOLI_TEST_STDERR_FAIL", "")
		_, _, _, err := runBinary(bin, 3)
		if err == nil {
			t.Fatal("runBinary succeeded with wrong frame count, want error")
		}
		if !strings.Contains(err.Error(), "got 3 lines, want 4") {
			t.Fatalf("error = %q, want line-count mismatch", err.Error())
		}
		if got := readCount(t, countPath); got != 1 {
			t.Fatalf("run count = %d, want 1", got)
		}
	})
}

func TestRatioStatus(t *testing.T) {
	cases := []struct {
		name   string
		ratio  float64
		target float64
		want   string
	}{
		{"below target", 1.04, 1.05, "met"},
		{"exact target", 1.05, 1.05, "met"},
		{"just above target (ulp)", math.Nextafter(1.05, 2.0), 1.05, "missed"},
		{"just above target (0.0004)", 1.0504, 1.05, "missed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ratioStatus(tc.ratio, tc.target); got != tc.want {
				t.Fatalf("ratioStatus(%.17g, %.17g) = %q, want %q", tc.ratio, tc.target, got, tc.want)
			}
		})
	}
}

func TestParticlesColumnsWorkloadSpec(t *testing.T) {
	var found *workloadSpec
	for i := range defaultWorkloads {
		if defaultWorkloads[i].name == "particles_columns" {
			found = &defaultWorkloads[i]
			break
		}
	}
	if found == nil {
		t.Fatal("particles_columns missing from defaultWorkloads")
	}
	if found.targetChecked != 1.05 || found.targetUnchecked != 1.10 {
		t.Fatalf("particles_columns targets = (%v, %v), want (1.05, 1.10)", found.targetChecked, found.targetUnchecked)
	}
	for _, f := range []struct {
		name string
		isC  bool
	}{
		{"workloads/particles_columns.chi", false},
		{"workloads/particles_columns_checked.c", true},
		{"workloads/particles_columns_unchecked.c", true},
	} {
		raw, err := workloadFS.ReadFile(f.name)
		if err != nil {
			t.Fatalf("read %s: %v", f.name, err)
		}
		if _, err := patchSource(raw, f.isC, 64, 2, 5); err != nil {
			t.Fatalf("patchSource(%s): %v", f.name, err)
		}
	}
}

func TestParticlesLanesWorkloadSpec(t *testing.T) {
	var found *workloadSpec
	for i := range defaultWorkloads {
		if defaultWorkloads[i].name == "particles_lanes" {
			found = &defaultWorkloads[i]
			break
		}
	}
	if found == nil {
		t.Fatal("particles_lanes missing from defaultWorkloads")
	}
	if found.targetChecked != 1.05 || found.targetUnchecked != 1.10 {
		t.Fatalf("particles_lanes targets = (%v, %v), want (1.05, 1.10)", found.targetChecked, found.targetUnchecked)
	}
	if found.count%8 == 0 || found.count%4 == 0 {
		t.Fatalf("particles_lanes count = %d, want no multiple of 8 or 4", found.count)
	}
	for _, f := range []struct {
		name string
		isC  bool
	}{
		{"workloads/particles_lanes.chi", false},
		{"workloads/particles_lanes_checked.c", true},
		{"workloads/particles_lanes_unchecked.c", true},
	} {
		raw, err := workloadFS.ReadFile(f.name)
		if err != nil {
			t.Fatalf("read %s: %v", f.name, err)
		}
		if _, err := patchSource(raw, f.isC, 85, 2, 5); err != nil {
			t.Fatalf("patchSource(%s): %v", f.name, err)
		}
	}
}

func TestSpritesWorkloadSpec(t *testing.T) {
	var found *workloadSpec
	for i := range defaultWorkloads {
		if defaultWorkloads[i].name == "sprites" {
			found = &defaultWorkloads[i]
			break
		}
	}
	if found == nil {
		t.Fatal("sprites missing from defaultWorkloads")
	}
	if found.targetChecked != 1.05 || found.targetUnchecked != 1.50 {
		t.Fatalf("sprites targets = (%v, %v), want (1.05, 1.50)", found.targetChecked, found.targetUnchecked)
	}
	if found.linkFile != "sprites_draw.c" {
		t.Fatalf("sprites linkFile = %q, want %q", found.linkFile, "sprites_draw.c")
	}
	if _, err := workloadFS.ReadFile("workloads/" + found.linkFile); err != nil {
		t.Fatalf("read %s: %v", found.linkFile, err)
	}
	for _, f := range []struct {
		name string
		isC  bool
	}{
		{"workloads/sprites.chi", false},
		{"workloads/sprites_checked.c", true},
		{"workloads/sprites_unchecked.c", true},
	} {
		raw, err := workloadFS.ReadFile(f.name)
		if err != nil {
			t.Fatalf("read %s: %v", f.name, err)
		}
		if _, err := patchSource(raw, f.isC, 64, 2, 5); err != nil {
			t.Fatalf("patchSource(%s): %v", f.name, err)
		}
	}
}

func TestMapsWorkloadSpec(t *testing.T) {
	var found *workloadSpec
	for i := range defaultWorkloads {
		if defaultWorkloads[i].name == "maps" {
			found = &defaultWorkloads[i]
			break
		}
	}
	if found == nil {
		t.Fatal("maps missing from defaultWorkloads")
	}
	if found.targetChecked != 1.05 || found.targetUnchecked != 1.50 {
		t.Fatalf("maps targets = (%v, %v), want (1.05, 1.50)", found.targetChecked, found.targetUnchecked)
	}
	for _, f := range []struct {
		name string
		isC  bool
	}{
		{"workloads/maps.chi", false},
		{"workloads/maps_checked.c", true},
		{"workloads/maps_unchecked.c", true},
	} {
		raw, err := workloadFS.ReadFile(f.name)
		if err != nil {
			t.Fatalf("read %s: %v", f.name, err)
		}
		if _, err := patchSource(raw, f.isC, 64, 2, 5); err != nil {
			t.Fatalf("patchSource(%s): %v", f.name, err)
		}
	}
}

func TestPictureWorkloadSpec(t *testing.T) {
	var found *workloadSpec
	for i := range defaultWorkloads {
		if defaultWorkloads[i].name == "picture" {
			found = &defaultWorkloads[i]
			break
		}
	}
	if found == nil {
		t.Fatal("picture missing from defaultWorkloads")
	}
	if found.targetChecked != 1.05 || found.targetUnchecked != 1.50 {
		t.Fatalf("picture targets = (%v, %v), want (1.05, 1.50)", found.targetChecked, found.targetUnchecked)
	}
	if found.count%8 == 0 || found.count%4 == 0 {
		t.Fatalf("picture count = %d, want no multiple of 8 or 4", found.count)
	}
	for _, f := range []struct {
		name string
		isC  bool
	}{
		{"workloads/picture.chi", false},
		{"workloads/picture_checked.c", true},
		{"workloads/picture_unchecked.c", true},
	} {
		raw, err := workloadFS.ReadFile(f.name)
		if err != nil {
			t.Fatalf("read %s: %v", f.name, err)
		}
		if _, err := patchSource(raw, f.isC, 85, 2, 5); err != nil {
			t.Fatalf("patchSource(%s): %v", f.name, err)
		}
	}
}

func TestLaneKindsWorkloadSpec(t *testing.T) {
	var found *workloadSpec
	for i := range defaultWorkloads {
		if defaultWorkloads[i].name == "lane_kinds" {
			found = &defaultWorkloads[i]
			break
		}
	}
	if found == nil {
		t.Fatal("lane_kinds missing from defaultWorkloads")
	}
	if found.targetChecked != 1.05 || found.targetUnchecked != 1.50 {
		t.Fatalf("lane_kinds targets = (%v, %v), want (1.05, 1.50)", found.targetChecked, found.targetUnchecked)
	}
	if found.count%8 == 0 || found.count%4 == 0 {
		t.Fatalf("lane_kinds count = %d, want no multiple of 8 or 4", found.count)
	}
	for _, f := range []struct {
		name string
		isC  bool
	}{
		{"workloads/lane_kinds.chi", false},
		{"workloads/lane_kinds_checked.c", true},
		{"workloads/lane_kinds_unchecked.c", true},
	} {
		raw, err := workloadFS.ReadFile(f.name)
		if err != nil {
			t.Fatalf("read %s: %v", f.name, err)
		}
		if _, err := patchSource(raw, f.isC, 85, 2, 5); err != nil {
			t.Fatalf("patchSource(%s): %v", f.name, err)
		}
	}
}

func TestDefaultWorkloadsTable(t *testing.T) {
	want := []workloadSpec{
		{name: "particles_aos", count: 1000000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.10},
		{name: "particles_soa", count: 1000000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.10},
		{name: "integers", count: 500000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
		{name: "collision", count: 2000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
		{name: "slices", count: 1000000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.10},
		{name: "handles", count: 400000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
		{name: "spawn", count: 160000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
		{name: "large_structs", count: 64000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
		{name: "frame_arena", count: 400000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
		{name: "particles_columns", count: 1000000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.10},
		{name: "particles_lanes", count: 500003, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.10},
		{name: "sprites", count: 64000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50, linkFile: "sprites_draw.c"},
		{name: "maps", count: 100000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
		{name: "saves", count: 800, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
		{name: "bytes", count: 100000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
		{name: "attempts", count: 2400, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50, alignedSymbols: [2]string{"chdu_run_step", "chd_attempt_0_chdu_run_batch"}},
		{name: "calls", count: 32000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50, hostFile: "calls_host.c", libSymbol: "calls_step"},
		{name: "calls_rare", count: 32, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50, hostFile: "calls_rare_host.c", libSymbol: "calls_rare_wide"},
		{name: "picture", count: 1025, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
		{name: "lane_kinds", count: 65539, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
		{name: "table_pool", count: 160000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
		{name: "table_list", count: 160000, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
		{name: "transfers", count: 65536, warmup: 50, measured: 1000, targetChecked: 1.05, targetUnchecked: 1.50},
	}
	if len(defaultWorkloads) != len(want) {
		t.Fatalf("len(defaultWorkloads) = %d, want %d", len(defaultWorkloads), len(want))
	}
	for i, w := range want {
		if defaultWorkloads[i] != w {
			t.Errorf("defaultWorkloads[%d] = %+v, want %+v", i, defaultWorkloads[i], w)
		}
		if w.linkFile != "" {
			if _, err := workloadFS.ReadFile("workloads/" + w.linkFile); err != nil {
				t.Errorf("%s: read linkFile %s: %v", w.name, w.linkFile, err)
			}
		}
		if w.hostFile != "" {
			raw, err := workloadFS.ReadFile("workloads/" + w.hostFile)
			if err != nil {
				t.Errorf("%s: read hostFile %s: %v", w.name, w.hostFile, err)
			} else if _, err := patchSource(raw, true, 64, 2, 5); err != nil {
				t.Errorf("patchSource(%s): %v", w.hostFile, err)
			}
			for _, suffix := range []string{".chi", "_checked.c", "_unchecked.c"} {
				path := "workloads/" + w.name + suffix
				if _, err := workloadFS.ReadFile(path); err != nil {
					t.Errorf("read %s: %v", path, err)
				}
			}
			continue
		}
		for _, f := range []struct {
			suffix string
			isC    bool
		}{
			{".chi", false},
			{"_checked.c", true},
			{"_unchecked.c", true},
		} {
			path := "workloads/" + w.name + f.suffix
			raw, err := workloadFS.ReadFile(path)
			if err != nil {
				t.Errorf("read %s: %v", path, err)
				continue
			}
			if _, err := patchSource(raw, f.isC, 64, 2, 5); err != nil {
				t.Errorf("patchSource(%s): %v", path, err)
			}
		}
	}
}
