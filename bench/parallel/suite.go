package main

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chidoli-lang/chidoli/bench/benchutil"
)

//go:embed src/parallel_common.h src/flock_checked.c src/picture_checked.c src/triad_checked.c src/empty_checked.c src/flock.chi src/flock_loop.chi src/picture.chi src/picture_loop.chi src/triad.chi src/triad_loop.chi src/empty.chi
var suiteFS embed.FS

type criterionStatus string

const (
	statusPass    criterionStatus = "pass"
	statusFail    criterionStatus = "fail"
	statusSkipped criterionStatus = "skipped"
)

type criterionResult struct {
	Number int             `json:"number"`
	Name   string          `json:"name"`
	Status criterionStatus `json:"status"`
	Detail string          `json:"detail"`
}

type workloadRun struct {
	Workload     string    `json:"workload"`
	Variant      string    `json:"variant"` // "chidoli_parallel", "chidoli_loop", "c_checked", "c_unchecked"
	Threads      int       `json:"threads"`
	PartSize     int       `json:"part_size"`
	MedianUs     float64   `json:"median_us"`
	P99Us        float64   `json:"p99_us"`
	MaxUs        float64   `json:"max_us"`
	BandwidthGBs float64   `json:"bandwidth_gb_s,omitempty"`
	Hash         string    `json:"hash"`
	SumBits      string    `json:"sum_bits,omitempty"`
	FrameTimesUs []float64 `json:"frame_times_us"`
}

type emptyRun struct {
	Variant      string    `json:"variant"` // "chidoli_parallel", "c_checked"
	Threads      int       `json:"threads"`
	EmptyMeanUs  float64   `json:"empty_mean_us"`
	IdleMedianUs float64   `json:"idle_median_us"`
	IdleP99Us    float64   `json:"idle_p99_us"`
	IdleTimesUs  []float64 `json:"idle_times_us"`
}

type suiteReport struct {
	Date                  string            `json:"date"`
	Commit                string            `json:"commit"`
	CCompiler             string            `json:"c_compiler"`
	CCompilerVersion      string            `json:"c_compiler_version"`
	CFlags                []string          `json:"c_flags"`
	ChidoliCompiler       string            `json:"chidoli_compiler"`
	ChidoliFlags          []string          `json:"chidoli_flags"`
	ChidoliParallelStatus string            `json:"chidoli_parallel_status"`
	OS                    string            `json:"os"`
	Arch                  string            `json:"arch"`
	System                string            `json:"system"`
	CPU                   string            `json:"cpu"`
	Cores                 int               `json:"cores"`
	HardwareThreads       int               `json:"hardware_threads"`
	Small                 bool              `json:"small"`
	Seed                  uint64            `json:"seed"`
	Birds                 int               `json:"birds"`
	FlockPart             int               `json:"flock_part"`
	Frames                int               `json:"frames"`
	Width                 int               `json:"width"`
	Height                int               `json:"height"`
	PartRows              int               `json:"part_rows"`
	PictureFrames         int               `json:"picture_frames"`
	TriadCount            int               `json:"triad_count"`
	TriadPart             int               `json:"triad_part"`
	TriadFrames           int               `json:"triad_frames"`
	Spin                  int               `json:"spin"`
	EmptyIters            int               `json:"empty_iters"`
	IdleIters             int               `json:"idle_iters"`
	IdleWaitNs            int64             `json:"idle_wait_ns"`
	Mismatch              string            `json:"mismatch,omitempty"`
	Workloads             []workloadRun     `json:"workloads"`
	Empty                 []emptyRun        `json:"empty"`
	Criteria              []criterionResult `json:"criteria"`
}

type workloadTimings struct {
	LoopMedianUs     float64
	ChidoliFramesUs  map[int][]float64
	CCheckedFramesUs map[int][]float64
}

type criteriaInput struct {
	Small                    bool
	ChidoliParallelAvailable bool
	Cores                    int
	EqualResults             bool
	MismatchDetail           string
	Flock                    workloadTimings
	Picture                  workloadTimings
	Triad                    workloadTimings
	EmptyMeanUs              map[int]float64
	EmptyIdleMedianUs        map[int]float64
}

func percentile50And99(times []float64) (p50, p99 float64) {
	sorted := slices.Clone(times)
	sort.Float64s(sorted)
	n := len(sorted)
	p50 = sorted[(50*n+99)/100-1]
	p99 = sorted[(99*n+99)/100-1]
	return p50, p99
}

func evaluateCriteria(in criteriaInput) []criterionResult {
	res := make([]criterionResult, 0, 6)

	// Criterion 1: equal results across thread counts and implementations.
	if in.EqualResults {
		res = append(res, criterionResult{
			Number: 1,
			Name:   "Equal results across threads and implementations",
			Status: statusPass,
			Detail: "bit-for-bit identical",
		})
	} else {
		detail := in.MismatchDetail
		if detail == "" {
			detail = "result mismatch"
		}
		res = append(res, criterionResult{
			Number: 1,
			Name:   "Equal results across threads and implementations",
			Status: statusFail,
			Detail: detail,
		})
	}

	skipReason := ""
	if in.Small {
		skipReason = "small size; times not judged"
	} else if !in.ChidoliParallelAvailable {
		skipReason = "Chidoli compiler does not translate parallel yet"
	}

	// Criterion 2: 1 thread within 1.05x of ordinary loops (flock, picture).
	if skipReason != "" {
		res = append(res, criterionResult{
			Number: 2,
			Name:   "1 thread within 1.05x of ordinary loops (flock, picture)",
			Status: statusSkipped,
			Detail: skipReason,
		})
	} else {
		var parts []string
		ok := true
		for _, item := range []struct {
			name string
			wt   workloadTimings
		}{
			{"flock", in.Flock},
			{"picture", in.Picture},
		} {
			frames := item.wt.ChidoliFramesUs[1]
			if len(frames) == 0 || item.wt.LoopMedianUs <= 0 {
				ok = false
				parts = append(parts, fmt.Sprintf("%s: missing data", item.name))
				continue
			}
			med, _ := medianAndP99(frames)
			ratio := med / item.wt.LoopMedianUs
			if ratio > 1.05 {
				ok = false
			}
			parts = append(parts, fmt.Sprintf("%s %.3fx", item.name, ratio))
		}
		st := statusPass
		if !ok {
			st = statusFail
		}
		res = append(res, criterionResult{
			Number: 2,
			Name:   "1 thread within 1.05x of ordinary loops (flock, picture)",
			Status: st,
			Detail: strings.Join(parts, ", "),
		})
	}

	// Criterion 3: 4 threads and all cores within 1.05x of checked C (flock, picture, triad).
	if skipReason != "" {
		res = append(res, criterionResult{
			Number: 3,
			Name:   "4 threads and all cores within 1.05x of checked C (flock, picture, triad)",
			Status: statusSkipped,
			Detail: skipReason,
		})
	} else {
		var targets []int
		if in.Cores >= 4 {
			targets = append(targets, 4)
		}
		if in.Cores > 0 && !slices.Contains(targets, in.Cores) {
			targets = append(targets, in.Cores)
		}
		if len(targets) == 0 {
			res = append(res, criterionResult{
				Number: 3,
				Name:   "4 threads and all cores within 1.05x of checked C (flock, picture, triad)",
				Status: statusSkipped,
				Detail: "core count unknown",
			})
		} else {
			var parts []string
			ok := true
			for _, w := range targets {
				for _, item := range []struct {
					name string
					wt   workloadTimings
				}{
					{"flock", in.Flock},
					{"picture", in.Picture},
					{"triad", in.Triad},
				} {
					ch := item.wt.ChidoliFramesUs[w]
					cc := item.wt.CCheckedFramesUs[w]
					if len(ch) == 0 || len(cc) == 0 {
						ok = false
						parts = append(parts, fmt.Sprintf("%s@%d: missing", item.name, w))
						continue
					}
					chMed, _ := medianAndP99(ch)
					ccMed, _ := medianAndP99(cc)
					if ccMed <= 0 {
						ok = false
						parts = append(parts, fmt.Sprintf("%s@%d: invalid C time", item.name, w))
						continue
					}
					ratio := chMed / ccMed
					if ratio > 1.05 {
						ok = false
					}
					parts = append(parts, fmt.Sprintf("%s@%d %.3fx", item.name, w, ratio))
				}
			}
			st := statusPass
			if !ok {
				st = statusFail
			}
			res = append(res, criterionResult{
				Number: 3,
				Name:   "4 threads and all cores within 1.05x of checked C (flock, picture, triad)",
				Status: st,
				Detail: strings.Join(parts, ", "),
			})
		}
	}

	// Criterion 4: flock speed-up >= 3.0x at 4 threads and >= 5.0x at 8 threads.
	if skipReason != "" {
		res = append(res, criterionResult{
			Number: 4,
			Name:   "Flock speed-up (>= 3.0x at 4 threads, >= 5.0x at 8 threads)",
			Status: statusSkipped,
			Detail: skipReason,
		})
	} else if in.Cores < 4 {
		res = append(res, criterionResult{
			Number: 4,
			Name:   "Flock speed-up (>= 3.0x at 4 threads, >= 5.0x at 8 threads)",
			Status: statusSkipped,
			Detail: fmt.Sprintf("only %d cores available", in.Cores),
		})
	} else {
		f1 := in.Flock.ChidoliFramesUs[1]
		if len(f1) == 0 {
			res = append(res, criterionResult{
				Number: 4,
				Name:   "Flock speed-up (>= 3.0x at 4 threads, >= 5.0x at 8 threads)",
				Status: statusFail,
				Detail: "missing 1-thread flock data",
			})
		} else {
			med1, _ := medianAndP99(f1)
			ok := true
			var parts []string
			checkSpeedup := func(w int, minSpeedup float64) {
				fw := in.Flock.ChidoliFramesUs[w]
				if len(fw) == 0 {
					ok = false
					parts = append(parts, fmt.Sprintf("%dT: missing", w))
					return
				}
				medW, _ := medianAndP99(fw)
				if medW <= 0 {
					ok = false
					parts = append(parts, fmt.Sprintf("%dT: invalid time", w))
					return
				}
				sp := med1 / medW
				if sp < minSpeedup {
					ok = false
				}
				parts = append(parts, fmt.Sprintf("%dT %.2fx (min %.1fx)", w, sp, minSpeedup))
			}
			checkSpeedup(4, 3.0)
			if in.Cores >= 8 {
				checkSpeedup(8, 5.0)
			}
			st := statusPass
			if !ok {
				st = statusFail
			}
			res = append(res, criterionResult{
				Number: 4,
				Name:   "Flock speed-up (>= 3.0x at 4 threads, >= 5.0x at 8 threads)",
				Status: st,
				Detail: strings.Join(parts, ", "),
			})
		}
	}

	// Criterion 5: empty statement <= 5 us, after 2 ms idle <= 50 us, up to cores.
	if skipReason != "" {
		res = append(res, criterionResult{
			Number: 5,
			Name:   "Empty statement <= 5 us, after 2 ms idle <= 50 us (up to cores)",
			Status: statusSkipped,
			Detail: skipReason,
		})
	} else {
		var ws []int
		for w := range in.EmptyMeanUs {
			if in.Cores <= 0 || w <= in.Cores {
				ws = append(ws, w)
			}
		}
		sort.Ints(ws)
		if len(ws) == 0 {
			res = append(res, criterionResult{
				Number: 5,
				Name:   "Empty statement <= 5 us, after 2 ms idle <= 50 us (up to cores)",
				Status: statusFail,
				Detail: "missing empty-statement data",
			})
		} else {
			ok := true
			var parts []string
			for _, w := range ws {
				em := in.EmptyMeanUs[w]
				id, hasIdle := in.EmptyIdleMedianUs[w]
				if !hasIdle || em > 5.0 || id > 50.0 {
					ok = false
				}
				parts = append(parts, fmt.Sprintf("%dT %.2f/%.1f us", w, em, id))
			}
			st := statusPass
			if !ok {
				st = statusFail
			}
			res = append(res, criterionResult{
				Number: 5,
				Name:   "Empty statement <= 5 us, after 2 ms idle <= 50 us (up to cores)",
				Status: st,
				Detail: strings.Join(parts, ", "),
			})
		}
	}

	// Criterion 6: 4 threads 990th / 500th frame time <= 1.25 (flock, picture).
	if skipReason != "" {
		res = append(res, criterionResult{
			Number: 6,
			Name:   "4 threads tail ratio (990th / 500th <= 1.25 for flock, picture)",
			Status: statusSkipped,
			Detail: skipReason,
		})
	} else if in.Cores < 4 {
		res = append(res, criterionResult{
			Number: 6,
			Name:   "4 threads tail ratio (990th / 500th <= 1.25 for flock, picture)",
			Status: statusSkipped,
			Detail: fmt.Sprintf("only %d cores available", in.Cores),
		})
	} else {
		ok := true
		var parts []string
		for _, item := range []struct {
			name string
			wt   workloadTimings
		}{
			{"flock", in.Flock},
			{"picture", in.Picture},
		} {
			frames := item.wt.ChidoliFramesUs[4]
			if len(frames) == 0 {
				ok = false
				parts = append(parts, fmt.Sprintf("%s: missing", item.name))
				continue
			}
			p50, p99 := percentile50And99(frames)
			if p50 <= 0 {
				ok = false
				parts = append(parts, fmt.Sprintf("%s: invalid p50", item.name))
				continue
			}
			ratio := p99 / p50
			if ratio > 1.25 {
				ok = false
			}
			parts = append(parts, fmt.Sprintf("%s %.3fx (n=%d)", item.name, ratio, len(frames)))
		}
		st := statusPass
		if !ok {
			st = statusFail
		}
		res = append(res, criterionResult{
			Number: 6,
			Name:   "4 threads tail ratio (990th / 500th <= 1.25 for flock, picture)",
			Status: st,
			Detail: strings.Join(parts, ", "),
		})
	}

	return res
}

func substituteChiConstants(src string, overrides map[string]string) (string, error) {
	lines := strings.Split(src, "\n")
	applied := make(map[string]bool, len(overrides))
	for i, line := range lines {
		for name, val := range overrides {
			prefix := "let " + name + ": "
			if strings.HasPrefix(line, prefix) {
				eq := strings.Index(line, " = ")
				if eq < 0 {
					return "", fmt.Errorf("malformed constant line for %s: %q", name, line)
				}
				lines[i] = line[:eq+3] + val
				applied[name] = true
			}
		}
	}
	for name := range overrides {
		if !applied[name] {
			return "", fmt.Errorf("constant %q not found in source", name)
		}
	}
	return strings.Join(lines, "\n"), nil
}

func extractCCommon(dir string) error {
	data, err := suiteFS.ReadFile("src/parallel_common.h")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "parallel_common.h"), data, 0o644)
}

func buildCProgram(cc, tmpDir, name string, extraFlags ...string) (string, error) {
	if err := extractCCommon(tmpDir); err != nil {
		return "", err
	}
	data, err := suiteFS.ReadFile("src/" + name + ".c")
	if err != nil {
		return "", err
	}
	src := filepath.Join(tmpDir, name+".c")
	bin := filepath.Join(tmpDir, name)
	if err := os.WriteFile(src, data, 0o644); err != nil {
		return "", err
	}
	args := append(slices.Clone(cCompileFlags), extraFlags...)
	args = append(args, "-o", bin, src, "-lm")
	if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("%s %s: %v\n%s", cc, strings.Join(args, " "), err, out)
	}
	return bin, nil
}

func writeChiFile(tmpDir, srcName, outName string, overrides map[string]string) (string, error) {
	data, err := suiteFS.ReadFile("src/" + srcName)
	if err != nil {
		return "", err
	}
	text, err := substituteChiConstants(string(data), overrides)
	if err != nil {
		return "", err
	}
	outPath := filepath.Join(tmpDir, outName)
	if err := os.WriteFile(outPath, []byte(text), 0o644); err != nil {
		return "", err
	}
	return outPath, nil
}

func buildChiProgram(chidoliBin, chiPath, outBin string) (string, error) {
	out, err := exec.Command(chidoliBin, "build", "--no-cache", "-o", outBin, chiPath).CombinedOutput()
	return string(out), err
}

func parseUniformWorkloadOutput(out string, frames int, hasSum bool) (frameTimesUs []float64, hashHex string, sumHex string, err error) {
	lines := strings.Fields(strings.TrimSpace(out))
	want := frames + 1
	if hasSum {
		want++
	}
	if len(lines) != want {
		return nil, "", "", fmt.Errorf("got %d output lines, want %d", len(lines), want)
	}
	frameTimesUs = make([]float64, frames)
	for i := 0; i < frames; i++ {
		ns, perr := strconv.ParseInt(lines[i], 10, 64)
		if perr != nil || ns < 0 {
			return nil, "", "", fmt.Errorf("invalid frame time %q", lines[i])
		}
		frameTimesUs[i] = float64(ns) / 1000.0
	}
	h, perr := strconv.ParseUint(lines[frames], 10, 64)
	if perr != nil {
		return nil, "", "", fmt.Errorf("invalid hash %q: %v", lines[frames], perr)
	}
	hashHex = fmt.Sprintf("%016x", h)
	if hasSum {
		s, serr := strconv.ParseUint(lines[frames+1], 10, 64)
		if serr != nil {
			return nil, "", "", fmt.Errorf("invalid sum bits %q: %v", lines[frames+1], serr)
		}
		sumHex = fmt.Sprintf("%016x", s)
	}
	return frameTimesUs, hashHex, sumHex, nil
}

func parseEmptyOutput(out string, emptyIters, idleIters, wantParts int) (emptyMeanUs float64, idleTimesUs []float64, err error) {
	lines := strings.Fields(strings.TrimSpace(out))
	want := 1 + idleIters + 1
	if len(lines) != want {
		return 0, nil, fmt.Errorf("empty output: got %d lines, want %d", len(lines), want)
	}
	totalNs, perr := strconv.ParseInt(lines[0], 10, 64)
	if perr != nil || totalNs < 0 {
		return 0, nil, fmt.Errorf("invalid empty total ns %q", lines[0])
	}
	emptyMeanUs = (float64(totalNs) / 1000.0) / float64(emptyIters)
	idleTimesUs = make([]float64, idleIters)
	for i := 0; i < idleIters; i++ {
		ns, ierr := strconv.ParseInt(lines[1+i], 10, 64)
		if ierr != nil || ns < 0 {
			return 0, nil, fmt.Errorf("invalid idle ns %q", lines[1+i])
		}
		idleTimesUs[i] = float64(ns) / 1000.0
	}
	partsOut, perr := strconv.Atoi(lines[1+idleIters])
	if perr != nil || partsOut != wantParts {
		return 0, nil, fmt.Errorf("empty sentinel = %q, want %d", lines[1+idleIters], wantParts)
	}
	return emptyMeanUs, idleTimesUs, nil
}

func runCmdWithEnv(timeout time.Duration, env []string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return "", fmt.Errorf("%s %v: %w: %s", filepath.Base(name), args, err, msg)
		}
		return "", fmt.Errorf("%s %v: %w", filepath.Base(name), args, err)
	}
	return string(out), nil
}

func suiteThreadCounts(cores int, small bool) []int {
	if small {
		return []int{1, 2, 3, 4}
	}
	counts := []int{1, 2, 3, 4, 8}
	if cores > 0 && cores <= 64 && !slices.Contains(counts, cores) {
		counts = append(counts, cores)
	}
	sort.Ints(counts)
	return counts
}

func executeSuite(cfg config) (suiteReport, error) {
	tmpDir, err := os.MkdirTemp("", "chidoli-parallel-suite-*")
	if err != nil {
		return suiteReport{}, err
	}
	defer os.RemoveAll(tmpDir)

	cc := benchutil.CCompiler()
	cores := physicalCores()
	threadsList := suiteThreadCounts(cores, cfg.small)

	// Build all C binaries.
	flockUncheckedBin, err := buildFlock(cc, tmpDir)
	if err != nil {
		return suiteReport{}, fmt.Errorf("build flock.c: %w", err)
	}
	flockCheckedBin, err := buildCProgram(cc, tmpDir, "flock_checked")
	if err != nil {
		return suiteReport{}, fmt.Errorf("build flock_checked.c: %w", err)
	}
	pictureCheckedBin, err := buildCProgram(cc, tmpDir, "picture_checked")
	if err != nil {
		return suiteReport{}, fmt.Errorf("build picture_checked.c: %w", err)
	}
	triadCheckedBin, err := buildCProgram(cc, tmpDir, "triad_checked")
	if err != nil {
		return suiteReport{}, fmt.Errorf("build triad_checked.c: %w", err)
	}
	emptyCheckedBin, err := buildCProgram(cc, tmpDir, "empty_checked")
	if err != nil {
		return suiteReport{}, fmt.Errorf("build empty_checked.c: %w", err)
	}

	// Build the Chidoli compiler and the loop-form Chidoli binaries.
	repoRoot, err := benchutil.FindRepoRoot()
	if err != nil {
		return suiteReport{}, err
	}
	chidoliBin, err := benchutil.BuildCompiler(repoRoot, tmpDir)
	if err != nil {
		return suiteReport{}, err
	}

	flockOverrides := map[string]string{
		"num_birds": strconv.Itoa(cfg.birds),
		"part_size": strconv.Itoa(cfg.flockPart),
		"frames":    strconv.Itoa(cfg.frames),
		"seed":      strconv.FormatUint(cfg.seed, 10),
	}
	pictureOverrides := map[string]string{
		"width":     strconv.Itoa(cfg.width),
		"height":    strconv.Itoa(cfg.height),
		"part_rows": strconv.Itoa(cfg.partRows),
		"frames":    strconv.Itoa(cfg.pictureFrames),
		"seed":      strconv.FormatUint(cfg.seed, 10),
	}
	triadOverrides := map[string]string{
		"count":     strconv.Itoa(cfg.triadCount),
		"part_size": strconv.Itoa(cfg.triadPart),
		"frames":    strconv.Itoa(cfg.triadFrames),
		"seed":      strconv.FormatUint(cfg.seed, 10),
	}

	flockLoopChi, err := writeChiFile(tmpDir, "flock_loop.chi", "flock_loop.chi", flockOverrides)
	if err != nil {
		return suiteReport{}, err
	}
	pictureLoopChi, err := writeChiFile(tmpDir, "picture_loop.chi", "picture_loop.chi", pictureOverrides)
	if err != nil {
		return suiteReport{}, err
	}
	triadLoopChi, err := writeChiFile(tmpDir, "triad_loop.chi", "triad_loop.chi", triadOverrides)
	if err != nil {
		return suiteReport{}, err
	}

	flockLoopBin := filepath.Join(tmpDir, "flock_loop")
	if out, err := buildChiProgram(chidoliBin, flockLoopChi, flockLoopBin); err != nil {
		return suiteReport{}, fmt.Errorf("build flock_loop.chi: %v\n%s", err, out)
	}
	pictureLoopBin := filepath.Join(tmpDir, "picture_loop")
	if out, err := buildChiProgram(chidoliBin, pictureLoopChi, pictureLoopBin); err != nil {
		return suiteReport{}, fmt.Errorf("build picture_loop.chi: %v\n%s", err, out)
	}
	triadLoopBin := filepath.Join(tmpDir, "triad_loop")
	if out, err := buildChiProgram(chidoliBin, triadLoopChi, triadLoopBin); err != nil {
		return suiteReport{}, fmt.Errorf("build triad_loop.chi: %v\n%s", err, out)
	}

	// Probe whether the compiler translates `parallel` yet.
	flockParChi, err := writeChiFile(tmpDir, "flock.chi", "flock.chi", flockOverrides)
	if err != nil {
		return suiteReport{}, err
	}
	flockParBin := filepath.Join(tmpDir, "flock_par")
	chidoliParallelAvailable := false
	chidoliParallelStatus := "Chidoli parallel side skipped: compiler does not translate parallel yet."
	var pictureParBin, triadParBin string
	emptyParBins := make(map[int]string)

	if _, berr := buildChiProgram(chidoliBin, flockParChi, flockParBin); berr == nil {
		chidoliParallelAvailable = true
		chidoliParallelStatus = "built and measured"
		pictureParChi, err := writeChiFile(tmpDir, "picture.chi", "picture.chi", pictureOverrides)
		if err != nil {
			return suiteReport{}, err
		}
		pictureParBin = filepath.Join(tmpDir, "picture_par")
		if out, err := buildChiProgram(chidoliBin, pictureParChi, pictureParBin); err != nil {
			return suiteReport{}, fmt.Errorf("build picture.chi: %v\n%s", err, out)
		}
		triadParChi, err := writeChiFile(tmpDir, "triad.chi", "triad.chi", triadOverrides)
		if err != nil {
			return suiteReport{}, err
		}
		triadParBin = filepath.Join(tmpDir, "triad_par")
		if out, err := buildChiProgram(chidoliBin, triadParChi, triadParBin); err != nil {
			return suiteReport{}, fmt.Errorf("build triad.chi: %v\n%s", err, out)
		}
		for _, w := range threadsList {
			emptyOverrides := map[string]string{
				"parts_count":  strconv.Itoa(w),
				"empty_iters":  strconv.Itoa(cfg.emptyIters),
				"idle_iters":   strconv.Itoa(cfg.idleIters),
				"idle_wait_ns": strconv.FormatInt(cfg.idleWaitNs, 10),
			}
			emptyChi, err := writeChiFile(tmpDir, "empty.chi", fmt.Sprintf("empty_%d.chi", w), emptyOverrides)
			if err != nil {
				return suiteReport{}, err
			}
			eb := filepath.Join(tmpDir, fmt.Sprintf("empty_par_%d", w))
			if out, err := buildChiProgram(chidoliBin, emptyChi, eb); err != nil {
				return suiteReport{}, fmt.Errorf("build empty.chi (parts=%d): %v\n%s", w, err, out)
			}
			emptyParBins[w] = eb
		}
	}

	var runs []workloadRun
	var emptyRuns []emptyRun

	addWorkload := func(wl, variant string, w, partSize int, framesUs []float64, hash, sumBits string, bytesPerFrame float64) {
		med, p99 := medianAndP99(framesUs)
		bw := 0.0
		if bytesPerFrame > 0 && med > 0 {
			bw = (bytesPerFrame / (med * 1e-6)) / 1e9
		}
		runs = append(runs, workloadRun{
			Workload:     wl,
			Variant:      variant,
			Threads:      w,
			PartSize:     partSize,
			MedianUs:     med,
			P99Us:        p99,
			MaxUs:        slices.Max(framesUs),
			BandwidthGBs: bw,
			Hash:         hash,
			SumBits:      sumBits,
			FrameTimesUs: framesUs,
		})
	}

	// 1. Run loop forms (Chidoli, 1 thread).
	for _, item := range []struct {
		name     string
		bin      string
		partSize int
		frames   int
		hasSum   bool
		bpf      float64
	}{
		{"flock", flockLoopBin, cfg.flockPart, cfg.frames, true, 0},
		{"picture", pictureLoopBin, cfg.partRows * cfg.width, cfg.pictureFrames, false, 0},
		{"triad", triadLoopBin, cfg.triadPart, cfg.triadFrames, false, float64(cfg.triadCount) * 24.0},
	} {
		out, err := runCmdWithEnv(cfg.timeout, nil, item.bin)
		if err != nil {
			return suiteReport{}, fmt.Errorf("%s loop: %w", item.name, err)
		}
		ft, h, s, err := parseUniformWorkloadOutput(out, item.frames, item.hasSum)
		if err != nil {
			return suiteReport{}, fmt.Errorf("%s loop parse: %w", item.name, err)
		}
		addWorkload(item.name, "chidoli_loop", 1, item.partSize, ft, h, s, item.bpf)
	}

	// 2. Run C and Chidoli parallel in turn for each thread count.
	for _, w := range threadsList {
		// Flock unchecked C (original flock.c).
		flockCfg := cfg
		flockCfg.emptyIters = 1
		flockCfg.idleIters = 1
		uRes, err := runFlock(flockUncheckedBin, w, cfg.flockPart, flockCfg)
		if err != nil {
			return suiteReport{}, fmt.Errorf("flock unchecked (W=%d): %w", w, err)
		}
		addWorkload("flock", "c_unchecked", w, cfg.flockPart, uRes.FrameTimesUs, uRes.BirdHash, uRes.SumBits, 0)

		// Flock checked C.
		out, err := runCmdWithEnv(cfg.timeout, nil, flockCheckedBin,
			strconv.Itoa(w), strconv.Itoa(cfg.flockPart), strconv.Itoa(cfg.birds),
			strconv.Itoa(cfg.frames), strconv.Itoa(cfg.spin), strconv.FormatUint(cfg.seed, 10))
		if err != nil {
			return suiteReport{}, fmt.Errorf("flock checked C (W=%d): %w", w, err)
		}
		ft, h, s, err := parseUniformWorkloadOutput(out, cfg.frames, true)
		if err != nil {
			return suiteReport{}, fmt.Errorf("flock checked C parse (W=%d): %w", w, err)
		}
		addWorkload("flock", "c_checked", w, cfg.flockPart, ft, h, s, 0)

		if chidoliParallelAvailable {
			out, err := runCmdWithEnv(cfg.timeout, []string{"CHIDOLI_THREADS=" + strconv.Itoa(w)}, flockParBin)
			if err != nil {
				return suiteReport{}, fmt.Errorf("flock Chidoli (W=%d): %w", w, err)
			}
			ft, h, s, err := parseUniformWorkloadOutput(out, cfg.frames, true)
			if err != nil {
				return suiteReport{}, fmt.Errorf("flock Chidoli parse (W=%d): %w", w, err)
			}
			addWorkload("flock", "chidoli_parallel", w, cfg.flockPart, ft, h, s, 0)
		}

		// Picture checked C.
		out, err = runCmdWithEnv(cfg.timeout, nil, pictureCheckedBin,
			strconv.Itoa(w), strconv.Itoa(cfg.partRows), strconv.Itoa(cfg.width),
			strconv.Itoa(cfg.height), strconv.Itoa(cfg.pictureFrames), strconv.Itoa(cfg.spin),
			strconv.FormatUint(cfg.seed, 10))
		if err != nil {
			return suiteReport{}, fmt.Errorf("picture checked C (W=%d): %w", w, err)
		}
		ft, h, _, err = parseUniformWorkloadOutput(out, cfg.pictureFrames, false)
		if err != nil {
			return suiteReport{}, fmt.Errorf("picture checked C parse (W=%d): %w", w, err)
		}
		addWorkload("picture", "c_checked", w, cfg.partRows*cfg.width, ft, h, "", 0)

		if chidoliParallelAvailable {
			out, err := runCmdWithEnv(cfg.timeout, []string{"CHIDOLI_THREADS=" + strconv.Itoa(w)}, pictureParBin)
			if err != nil {
				return suiteReport{}, fmt.Errorf("picture Chidoli (W=%d): %w", w, err)
			}
			ft, h, _, err := parseUniformWorkloadOutput(out, cfg.pictureFrames, false)
			if err != nil {
				return suiteReport{}, fmt.Errorf("picture Chidoli parse (W=%d): %w", w, err)
			}
			addWorkload("picture", "chidoli_parallel", w, cfg.partRows*cfg.width, ft, h, "", 0)
		}

		// Triad checked C.
		triadBPF := float64(cfg.triadCount) * 24.0
		out, err = runCmdWithEnv(cfg.timeout, nil, triadCheckedBin,
			strconv.Itoa(w), strconv.Itoa(cfg.triadPart), strconv.Itoa(cfg.triadCount),
			strconv.Itoa(cfg.triadFrames), strconv.Itoa(cfg.spin), strconv.FormatUint(cfg.seed, 10))
		if err != nil {
			return suiteReport{}, fmt.Errorf("triad checked C (W=%d): %w", w, err)
		}
		ft, h, _, err = parseUniformWorkloadOutput(out, cfg.triadFrames, false)
		if err != nil {
			return suiteReport{}, fmt.Errorf("triad checked C parse (W=%d): %w", w, err)
		}
		addWorkload("triad", "c_checked", w, cfg.triadPart, ft, h, "", triadBPF)

		if chidoliParallelAvailable {
			out, err := runCmdWithEnv(cfg.timeout, []string{"CHIDOLI_THREADS=" + strconv.Itoa(w)}, triadParBin)
			if err != nil {
				return suiteReport{}, fmt.Errorf("triad Chidoli (W=%d): %w", w, err)
			}
			ft, h, _, err := parseUniformWorkloadOutput(out, cfg.triadFrames, false)
			if err != nil {
				return suiteReport{}, fmt.Errorf("triad Chidoli parse (W=%d): %w", w, err)
			}
			addWorkload("triad", "chidoli_parallel", w, cfg.triadPart, ft, h, "", triadBPF)
		}

		// Empty checked C.
		out, err = runCmdWithEnv(cfg.timeout, nil, emptyCheckedBin,
			strconv.Itoa(w), strconv.Itoa(w), strconv.Itoa(cfg.emptyIters),
			strconv.Itoa(cfg.idleIters), strconv.FormatInt(cfg.idleWaitNs, 10), strconv.Itoa(cfg.spin))
		if err != nil {
			return suiteReport{}, fmt.Errorf("empty checked C (W=%d): %w", w, err)
		}
		emUs, idUs, err := parseEmptyOutput(out, cfg.emptyIters, cfg.idleIters, w)
		if err != nil {
			return suiteReport{}, fmt.Errorf("empty checked C parse (W=%d): %w", w, err)
		}
		idMed, idP99 := medianAndP99(idUs)
		emptyRuns = append(emptyRuns, emptyRun{
			Variant:      "c_checked",
			Threads:      w,
			EmptyMeanUs:  emUs,
			IdleMedianUs: idMed,
			IdleP99Us:    idP99,
			IdleTimesUs:  idUs,
		})

		if chidoliParallelAvailable {
			out, err := runCmdWithEnv(cfg.timeout, []string{"CHIDOLI_THREADS=" + strconv.Itoa(w)}, emptyParBins[w])
			if err != nil {
				return suiteReport{}, fmt.Errorf("empty Chidoli (W=%d): %w", w, err)
			}
			emUs, idUs, err := parseEmptyOutput(out, cfg.emptyIters, cfg.idleIters, w)
			if err != nil {
				return suiteReport{}, fmt.Errorf("empty Chidoli parse (W=%d): %w", w, err)
			}
			idMed, idP99 := medianAndP99(idUs)
			emptyRuns = append(emptyRuns, emptyRun{
				Variant:      "chidoli_parallel",
				Threads:      w,
				EmptyMeanUs:  emUs,
				IdleMedianUs: idMed,
				IdleP99Us:    idP99,
				IdleTimesUs:  idUs,
			})
		}
	}

	// Verify bit-for-bit equality per workload across all variants and thread counts.
	mismatchErr := checkSuiteResults(runs)
	equalResults := mismatchErr == nil
	mismatchDetail := ""
	if mismatchErr != nil {
		mismatchDetail = mismatchErr.Error()
	}

	// Assemble criteria input.
	ci := criteriaInput{
		Small:                    cfg.small,
		ChidoliParallelAvailable: chidoliParallelAvailable,
		Cores:                    cores,
		EqualResults:             equalResults,
		MismatchDetail:           mismatchDetail,
		Flock: workloadTimings{
			ChidoliFramesUs:  make(map[int][]float64),
			CCheckedFramesUs: make(map[int][]float64),
		},
		Picture: workloadTimings{
			ChidoliFramesUs:  make(map[int][]float64),
			CCheckedFramesUs: make(map[int][]float64),
		},
		Triad: workloadTimings{
			ChidoliFramesUs:  make(map[int][]float64),
			CCheckedFramesUs: make(map[int][]float64),
		},
		EmptyMeanUs:       make(map[int]float64),
		EmptyIdleMedianUs: make(map[int]float64),
	}
	for _, r := range runs {
		var dst *workloadTimings
		switch r.Workload {
		case "flock":
			dst = &ci.Flock
		case "picture":
			dst = &ci.Picture
		case "triad":
			dst = &ci.Triad
		default:
			continue
		}
		switch r.Variant {
		case "chidoli_loop":
			dst.LoopMedianUs = r.MedianUs
		case "chidoli_parallel":
			dst.ChidoliFramesUs[r.Threads] = r.FrameTimesUs
		case "c_checked":
			dst.CCheckedFramesUs[r.Threads] = r.FrameTimesUs
		}
	}
	for _, er := range emptyRuns {
		if er.Variant == "chidoli_parallel" {
			ci.EmptyMeanUs[er.Threads] = er.EmptyMeanUs
			ci.EmptyIdleMedianUs[er.Threads] = er.IdleMedianUs
		}
	}

	criteria := evaluateCriteria(ci)

	commit := benchutil.CmdFirstLine("git", "-C", repoRoot, "rev-parse", "HEAD")
	rep := suiteReport{
		Date:                  time.Now().Format(time.RFC3339),
		Commit:                commit,
		CCompiler:             cc,
		CCompilerVersion:      benchutil.CmdFirstLine(cc, "--version"),
		CFlags:                append(slices.Clone(cCompileFlags), "-lm"),
		ChidoliCompiler:       "chidoli (./compiler/cmd/chidoli)",
		ChidoliFlags:          []string{"build", "--no-cache"},
		ChidoliParallelStatus: chidoliParallelStatus,
		OS:                    runtime.GOOS,
		Arch:                  runtime.GOARCH,
		System:                benchutil.CmdFirstLine("uname", "-sr"),
		CPU:                   benchutil.CPUModel(),
		Cores:                 cores,
		HardwareThreads:       runtime.NumCPU(),
		Small:                 cfg.small,
		Seed:                  cfg.seed,
		Birds:                 cfg.birds,
		FlockPart:             cfg.flockPart,
		Frames:                cfg.frames,
		Width:                 cfg.width,
		Height:                cfg.height,
		PartRows:              cfg.partRows,
		PictureFrames:         cfg.pictureFrames,
		TriadCount:            cfg.triadCount,
		TriadPart:             cfg.triadPart,
		TriadFrames:           cfg.triadFrames,
		Spin:                  cfg.spin,
		EmptyIters:            cfg.emptyIters,
		IdleIters:             cfg.idleIters,
		IdleWaitNs:            cfg.idleWaitNs,
		Mismatch:              mismatchDetail,
		Workloads:             runs,
		Empty:                 emptyRuns,
		Criteria:              criteria,
	}
	return rep, mismatchErr
}

func checkSuiteResults(runs []workloadRun) error {
	if len(runs) == 0 {
		return errors.New("no workload runs to check")
	}
	baseHash := make(map[string]string)
	baseSum := make(map[string]string)
	for _, r := range runs {
		if want, ok := baseHash[r.Workload]; ok {
			if r.Hash != want {
				return fmt.Errorf("%w: %s %s (W=%d) hash %s, want %s",
					errMismatch, r.Workload, r.Variant, r.Threads, r.Hash, want)
			}
		} else {
			baseHash[r.Workload] = r.Hash
		}
		if r.SumBits != "" {
			if want, ok := baseSum[r.Workload]; ok {
				if r.SumBits != want {
					return fmt.Errorf("%w: %s %s (W=%d) sum %s, want %s",
						errMismatch, r.Workload, r.Variant, r.Threads, r.SumBits, want)
				}
			} else {
				baseSum[r.Workload] = r.SumBits
			}
		}
	}
	return nil
}

func fmtBandwidth(gb float64) string {
	if gb <= 0 || math.IsNaN(gb) || math.IsInf(gb, 0) {
		return "n/a"
	}
	return fmt.Sprintf("%.1f GB/s", gb)
}
