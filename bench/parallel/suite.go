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

//go:embed src/parallel_common.h src/bench_sleep.c src/memory_load.c src/memory_sample.c src/flock_checked.c src/picture_checked.c src/triad_checked.c src/empty_checked.c src/flock.chi src/flock_loop.chi src/picture.chi src/picture_loop.chi src/triad.chi src/triad_loop.chi src/empty.chi
var suiteFS embed.FS

type criterionStatus string

const (
	statusPass       criterionStatus = "pass"
	statusFail       criterionStatus = "fail"
	statusIncomplete criterionStatus = "incomplete"
	statusSkipped    criterionStatus = "skipped"
)

var requiredEqualityThreads = []int{1, 2, 3, 4, 8}

type criterionResult struct {
	Number int                  `json:"number"`
	Name   string               `json:"name"`
	Status criterionStatus      `json:"status"`
	Detail string               `json:"detail"`
	Rounds map[string][]float64 `json:"rounds,omitempty"`
}

type workloadRun struct {
	Round        int       `json:"round"`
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
	Round        int       `json:"round"`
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
	Dirty                 string            `json:"dirty"`
	CCompiler             string            `json:"c_compiler"`
	CCompilerVersion      string            `json:"c_compiler_version"`
	CFlags                []string          `json:"c_flags"`
	ChidoliCompiler       string            `json:"chidoli_compiler"`
	ChidoliFlags          []string          `json:"chidoli_flags"`
	ChidoliEmptyFlags     []string          `json:"chidoli_empty_flags,omitempty"`
	ChidoliCFlags         []string          `json:"chidoli_c_flags,omitempty"`
	ChidoliParallelCFlags []string          `json:"chidoli_parallel_c_flags,omitempty"`
	OS                    string            `json:"os"`
	Arch                  string            `json:"arch"`
	System                string            `json:"system"`
	CPU                   string            `json:"cpu"`
	Cores                 int               `json:"cores"`
	HardwareThreads       int               `json:"hardware_threads"`
	Small                 bool              `json:"small"`
	Rounds                int               `json:"rounds"`
	Seed                  uint64            `json:"seed"`
	Birds                 int               `json:"birds"`
	FlockPart             int               `json:"flock_part"`
	Frames                int               `json:"frames"`
	FlockTailFrames       int               `json:"flock_tail_frames"`
	Width                 int               `json:"width"`
	Height                int               `json:"height"`
	PartRows              int               `json:"part_rows"`
	PictureFrames         int               `json:"picture_frames"`
	PictureTailFrames     int               `json:"picture_tail_frames"`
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

type workloadRoundTimings struct {
	LoopMedianUs     float64
	ChidoliFramesUs  map[int][]float64
	CCheckedFramesUs map[int][]float64
}

type roundTimings struct {
	Flock             workloadRoundTimings
	Picture           workloadRoundTimings
	Triad             workloadRoundTimings
	EmptyMeanUs       map[int]float64
	EmptyIdleMedianUs map[int]float64
}

type criteriaInput struct {
	JudgeTimes     bool
	Cores          int
	EqualResults   bool
	MismatchDetail string
	ChidoliThreads map[string]map[int]bool // workload -> set of threads run with chidoli_parallel
	Rounds         []roundTimings
}

func newRoundTimings() roundTimings {
	return roundTimings{
		Flock: workloadRoundTimings{
			ChidoliFramesUs:  make(map[int][]float64),
			CCheckedFramesUs: make(map[int][]float64),
		},
		Picture: workloadRoundTimings{
			ChidoliFramesUs:  make(map[int][]float64),
			CCheckedFramesUs: make(map[int][]float64),
		},
		Triad: workloadRoundTimings{
			ChidoliFramesUs:  make(map[int][]float64),
			CCheckedFramesUs: make(map[int][]float64),
		},
		EmptyMeanUs:       make(map[int]float64),
		EmptyIdleMedianUs: make(map[int]float64),
	}
}

func formatRoundVals(vals []float64, prec int) string {
	parts := make([]string, len(vals))
	fmtStr := fmt.Sprintf("%%.%df", prec)
	for i, v := range vals {
		parts[i] = fmt.Sprintf(fmtStr, v)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func statusFromFlags(failed, incomplete bool) criterionStatus {
	if failed {
		return statusFail
	}
	if incomplete {
		return statusIncomplete
	}
	return statusPass
}

func evaluateCriteria(in criteriaInput) []criterionResult {
	res := make([]criterionResult, 0, 6)

	// Criterion 1: equal results for 1, 2, 3, 4, and 8 threads for each workload.
	if !in.EqualResults {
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
	} else {
		var missing []string
		for _, wl := range []string{"flock", "picture", "triad"} {
			seen := in.ChidoliThreads[wl]
			for _, w := range requiredEqualityThreads {
				if !seen[w] {
					missing = append(missing, fmt.Sprintf("%s@%d", wl, w))
				}
			}
		}
		if len(missing) > 0 {
			res = append(res, criterionResult{
				Number: 1,
				Name:   "Equal results across threads and implementations",
				Status: statusIncomplete,
				Detail: "missing Chidoli parallel runs: " + strings.Join(missing, ", "),
			})
		} else {
			res = append(res, criterionResult{
				Number: 1,
				Name:   "Equal results across threads and implementations",
				Status: statusPass,
				Detail: "bit-for-bit identical (1, 2, 3, 4, 8 threads)",
			})
		}
	}

	if !in.JudgeTimes {
		for _, spec := range []struct {
			num  int
			name string
		}{
			{2, "1 thread within 1.05x of ordinary loops (flock, picture)"},
			{3, "4 threads and all cores within 1.05x of checked C (flock, picture, triad)"},
			{4, "Flock speed-up (>= 3.0x at 4 threads, >= 5.0x at 8 threads)"},
			{5, "Empty statement <= 5 us, after 2 ms idle <= 50 us (up to cores)"},
			{6, "4 threads tail ratio (990th / 500th <= 1.25 for flock, picture)"},
		} {
			res = append(res, criterionResult{
				Number: spec.num,
				Name:   spec.name,
				Status: statusSkipped,
				Detail: "skipped: sizes changed",
			})
		}
		return res
	}

	if len(in.Rounds) != defaultRounds {
		detail := fmt.Sprintf("expected %d rounds, got %d", defaultRounds, len(in.Rounds))
		for _, spec := range []struct {
			num  int
			name string
		}{
			{2, "1 thread within 1.05x of ordinary loops (flock, picture)"},
			{3, "4 threads and all cores within 1.05x of checked C (flock, picture, triad)"},
			{4, "Flock speed-up (>= 3.0x at 4 threads, >= 5.0x at 8 threads)"},
			{5, "Empty statement <= 5 us, after 2 ms idle <= 50 us (up to cores)"},
			{6, "4 threads tail ratio (990th / 500th <= 1.25 for flock, picture)"},
		} {
			res = append(res, criterionResult{
				Number: spec.num,
				Name:   spec.name,
				Status: statusIncomplete,
				Detail: detail,
			})
		}
		return res
	}

	getWL := func(rt roundTimings, name string) workloadRoundTimings {
		switch name {
		case "flock":
			return rt.Flock
		case "picture":
			return rt.Picture
		default:
			return rt.Triad
		}
	}

	// Criterion 2: 1 thread within 1.05x of ordinary loops (flock, picture).
	{
		var parts []string
		roundsMap := make(map[string][]float64)
		failed := false
		incomplete := false
		for _, wl := range []string{"flock", "picture"} {
			ratios := make([]float64, 0, len(in.Rounds))
			missing := false
			for _, rt := range in.Rounds {
				wt := getWL(rt, wl)
				frames := wt.ChidoliFramesUs[1]
				if len(frames) == 0 || wt.LoopMedianUs <= 0 {
					missing = true
					break
				}
				med := medianOf(frames)
				ratios = append(ratios, med/wt.LoopMedianUs)
			}
			if missing {
				incomplete = true
				parts = append(parts, fmt.Sprintf("%s: missing data", wl))
				continue
			}
			roundsMap[wl] = ratios
			med := medianOf(ratios)
			if med > 1.05 {
				failed = true
			}
			parts = append(parts, fmt.Sprintf("%s %.3fx %s", wl, med, formatRoundVals(ratios, 3)))
		}
		res = append(res, criterionResult{
			Number: 2,
			Name:   "1 thread within 1.05x of ordinary loops (flock, picture)",
			Status: statusFromFlags(failed, incomplete),
			Detail: strings.Join(parts, ", "),
			Rounds: roundsMap,
		})
	}

	// Criterion 3: 4 threads and all cores within 1.05x of checked C (flock, picture, triad).
	{
		if in.Cores <= 0 {
			res = append(res, criterionResult{
				Number: 3,
				Name:   "4 threads and all cores within 1.05x of checked C (flock, picture, triad)",
				Status: statusIncomplete,
				Detail: "core count unknown",
			})
		} else {
			var targets []int
			incomplete := false
			var parts []string
			if in.Cores >= 4 {
				targets = append(targets, 4)
			} else {
				incomplete = true
				parts = append(parts, fmt.Sprintf("4T not measured (%d cores)", in.Cores))
			}
			if !slices.Contains(targets, in.Cores) {
				targets = append(targets, in.Cores)
			}
			roundsMap := make(map[string][]float64)
			failed := false
			for _, w := range targets {
				for _, wl := range []string{"flock", "picture", "triad"} {
					ratios := make([]float64, 0, len(in.Rounds))
					missing := false
					for _, rt := range in.Rounds {
						wt := getWL(rt, wl)
						ch := wt.ChidoliFramesUs[w]
						cc := wt.CCheckedFramesUs[w]
						if len(ch) == 0 || len(cc) == 0 {
							missing = true
							break
						}
						chMed := medianOf(ch)
						ccMed := medianOf(cc)
						if ccMed <= 0 {
							missing = true
							break
						}
						ratios = append(ratios, chMed/ccMed)
					}
					key := fmt.Sprintf("%s@%d", wl, w)
					if missing {
						incomplete = true
						parts = append(parts, fmt.Sprintf("%s: missing", key))
						continue
					}
					roundsMap[key] = ratios
					med := medianOf(ratios)
					if med > 1.05 {
						failed = true
					}
					parts = append(parts, fmt.Sprintf("%s %.3fx %s", key, med, formatRoundVals(ratios, 3)))
				}
			}
			res = append(res, criterionResult{
				Number: 3,
				Name:   "4 threads and all cores within 1.05x of checked C (flock, picture, triad)",
				Status: statusFromFlags(failed, incomplete),
				Detail: strings.Join(parts, ", "),
				Rounds: roundsMap,
			})
		}
	}

	// Criterion 4: flock speed-up >= 3.0x at 4 threads and >= 5.0x at 8 threads.
	{
		if in.Cores <= 0 {
			res = append(res, criterionResult{
				Number: 4,
				Name:   "Flock speed-up (>= 3.0x at 4 threads, >= 5.0x at 8 threads)",
				Status: statusIncomplete,
				Detail: "core count unknown",
			})
		} else if in.Cores < 4 {
			res = append(res, criterionResult{
				Number: 4,
				Name:   "Flock speed-up (>= 3.0x at 4 threads, >= 5.0x at 8 threads)",
				Status: statusIncomplete,
				Detail: fmt.Sprintf("only %d cores; 4 and 8 threads not measured", in.Cores),
			})
		} else {
			roundsMap := make(map[string][]float64)
			var parts []string
			failed := false
			incomplete := false
			checkSpeedup := func(w int, minSpeedup float64) {
				sps := make([]float64, 0, len(in.Rounds))
				for _, rt := range in.Rounds {
					f1 := rt.Flock.ChidoliFramesUs[1]
					fw := rt.Flock.ChidoliFramesUs[w]
					if len(f1) == 0 || len(fw) == 0 {
						incomplete = true
						parts = append(parts, fmt.Sprintf("%dT: missing", w))
						return
					}
					if len(fw) < len(f1) {
						incomplete = true
						parts = append(parts, fmt.Sprintf("%dT: fewer frames (%d) than 1T (%d)", w, len(fw), len(f1)))
						return
					}
					med1 := medianOf(f1)
					medW := medianOf(fw[:len(f1)])
					if medW <= 0 {
						incomplete = true
						parts = append(parts, fmt.Sprintf("%dT: invalid time", w))
						return
					}
					sps = append(sps, med1/medW)
				}
				key := fmt.Sprintf("%dT", w)
				roundsMap[key] = sps
				med := medianOf(sps)
				if med < minSpeedup {
					failed = true
				}
				parts = append(parts, fmt.Sprintf("%dT %.2fx %s (min %.1fx)", w, med, formatRoundVals(sps, 2), minSpeedup))
			}
			checkSpeedup(4, 3.0)
			if in.Cores >= 8 {
				checkSpeedup(8, 5.0)
			} else {
				parts = append(parts, fmt.Sprintf("8T not measured (%d cores)", in.Cores))
			}
			res = append(res, criterionResult{
				Number: 4,
				Name:   "Flock speed-up (>= 3.0x at 4 threads, >= 5.0x at 8 threads)",
				Status: statusFromFlags(failed, incomplete),
				Detail: strings.Join(parts, ", "),
				Rounds: roundsMap,
			})
		}
	}

	// Criterion 5: empty statement <= 5 us, after 2 ms idle <= 50 us, for every thread count 1..cores.
	{
		if in.Cores <= 0 {
			res = append(res, criterionResult{
				Number: 5,
				Name:   "Empty statement <= 5 us, after 2 ms idle <= 50 us (up to cores)",
				Status: statusIncomplete,
				Detail: "core count unknown",
			})
		} else {
			roundsMap := make(map[string][]float64)
			var parts []string
			failed := false
			incomplete := false
			for w := 1; w <= in.Cores; w++ {
				ems := make([]float64, 0, len(in.Rounds))
				ids := make([]float64, 0, len(in.Rounds))
				missing := false
				for _, rt := range in.Rounds {
					em, okE := rt.EmptyMeanUs[w]
					id, okI := rt.EmptyIdleMedianUs[w]
					if !okE || !okI {
						missing = true
						break
					}
					ems = append(ems, em)
					ids = append(ids, id)
				}
				if missing {
					incomplete = true
					parts = append(parts, fmt.Sprintf("%dT: missing", w))
					continue
				}
				roundsMap[fmt.Sprintf("%dT_empty_us", w)] = ems
				roundsMap[fmt.Sprintf("%dT_idle_us", w)] = ids
				emMed := medianOf(ems)
				idMed := medianOf(ids)
				if emMed > 5.0 || idMed > 50.0 {
					failed = true
				}
				parts = append(parts, fmt.Sprintf("%dT %.2f %s / %.1f %s us",
					w, emMed, formatRoundVals(ems, 2), idMed, formatRoundVals(ids, 1)))
			}
			res = append(res, criterionResult{
				Number: 5,
				Name:   "Empty statement <= 5 us, after 2 ms idle <= 50 us (up to cores)",
				Status: statusFromFlags(failed, incomplete),
				Detail: strings.Join(parts, ", "),
				Rounds: roundsMap,
			})
		}
	}

	// Criterion 6: 4 threads 990th / 500th frame time <= 1.25 (flock, picture), with exactly 1,000 frames.
	{
		if in.Cores <= 0 {
			res = append(res, criterionResult{
				Number: 6,
				Name:   "4 threads tail ratio (990th / 500th <= 1.25 for flock, picture)",
				Status: statusIncomplete,
				Detail: "core count unknown",
			})
		} else if in.Cores < 4 {
			res = append(res, criterionResult{
				Number: 6,
				Name:   "4 threads tail ratio (990th / 500th <= 1.25 for flock, picture)",
				Status: statusIncomplete,
				Detail: fmt.Sprintf("only %d cores; 4 threads not measured", in.Cores),
			})
		} else {
			roundsMap := make(map[string][]float64)
			var parts []string
			failed := false
			incomplete := false
			for _, wl := range []string{"flock", "picture"} {
				ratios := make([]float64, 0, len(in.Rounds))
				badMsg := ""
				for _, rt := range in.Rounds {
					frames := getWL(rt, wl).ChidoliFramesUs[4]
					if len(frames) == 0 {
						badMsg = fmt.Sprintf("%s: missing", wl)
						break
					}
					if len(frames) != tailFrames4T {
						badMsg = fmt.Sprintf("%s: got %d frames, need %d", wl, len(frames), tailFrames4T)
						break
					}
					sorted := slices.Clone(frames)
					sort.Float64s(sorted)
					p500 := sorted[499]
					p990 := sorted[989]
					if p500 <= 0 {
						badMsg = fmt.Sprintf("%s: invalid p500", wl)
						break
					}
					ratios = append(ratios, p990/p500)
				}
				if badMsg != "" {
					incomplete = true
					parts = append(parts, badMsg)
					continue
				}
				roundsMap[wl] = ratios
				med := medianOf(ratios)
				if med > 1.25 {
					failed = true
				}
				parts = append(parts, fmt.Sprintf("%s %.3fx %s", wl, med, formatRoundVals(ratios, 3)))
			}
			res = append(res, criterionResult{
				Number: 6,
				Name:   "4 threads tail ratio (990th / 500th <= 1.25 for flock, picture)",
				Status: statusFromFlags(failed, incomplete),
				Detail: strings.Join(parts, ", "),
				Rounds: roundsMap,
			})
		}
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
	for _, name := range []string{"parallel_common.h", "bench_sleep.c"} {
		data, err := suiteFS.ReadFile("src/" + name)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			return err
		}
	}
	return nil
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
	args = append(args, "-o", bin, src)
	if name == "empty_checked" {
		args = append(args, filepath.Join(tmpDir, "bench_sleep.c"))
	}
	args = append(args, "-lm")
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

func buildChiProgram(chidoliBin, chiPath, outBin string, extraArgs ...string) (string, error) {
	args := []string{"build", "--no-cache", "-o", outBin}
	args = append(args, extraArgs...)
	args = append(args, chiPath)
	out, err := exec.Command(chidoliBin, args...).CombinedOutput()
	return string(out), err
}

func parseLoggedCFlags(logText string) []string {
	// Choose the logged compiler invocation with the most flags (skipping probes such as --version).
	var chosen []string
	for _, block := range strings.Split(logText, "---\n") {
		var raw []string
		for _, line := range strings.Split(block, "\n") {
			if line != "" {
				raw = append(raw, line)
			}
		}
		if len(raw) == 0 {
			continue
		}
		var flags []string
		for i := 0; i < len(raw); i++ {
			a := raw[i]
			if a == "-o" || a == "-MF" || a == "-MT" {
				i++
				continue
			}
			if a == "-mllvm" && i+1 < len(raw) {
				flags = append(flags, a, raw[i+1])
				i++
				continue
			}
			if strings.HasPrefix(a, "-") {
				flags = append(flags, a)
			}
		}
		if len(flags) > len(chosen) {
			chosen = flags
		}
	}
	return chosen
}

func buildChiProgramCaptureCFlags(chidoliBin, realCC, tmpDir, chiPath, outBin string, extraArgs ...string) (string, []string, error) {
	wrapPath := filepath.Join(tmpDir, "cc_wrap.sh")
	logPath := filepath.Join(tmpDir, "cc_args.log")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" >> \"$CHD_CC_LOG\"\nprintf '%s\\n' '---' >> \"$CHD_CC_LOG\"\nexec \"$CHD_REAL_CC\" \"$@\"\n"
	if err := os.WriteFile(wrapPath, []byte(script), 0o755); err != nil {
		return "", nil, err
	}
	_ = os.Remove(logPath)
	args := []string{"build", "--no-cache", "-o", outBin}
	args = append(args, extraArgs...)
	args = append(args, chiPath)
	cmd := exec.Command(chidoliBin, args...)
	cmd.Env = append(os.Environ(),
		"CC="+wrapPath,
		"CHD_REAL_CC="+realCC,
		"CHD_CC_LOG="+logPath,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), nil, err
	}
	raw, rerr := os.ReadFile(logPath)
	if rerr != nil {
		return string(out), nil, fmt.Errorf("the C compiler was not called through the wrapper: %w", rerr)
	}
	return string(out), parseLoggedCFlags(string(raw)), nil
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

// runContext ends what runs when the command is told to stop; only -measure
// replaces it.
var runContext = context.Background()

func runCmdWithEnv(timeout time.Duration, env []string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(runContext, timeout)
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

// maxThreads is the largest number of threads of a program (39.8): with more
// cores than that, "all cores" means this many threads.
const maxThreads = 64

func suiteThreadCounts(cores int, small bool) []int {
	counts := slices.Clone(requiredEqualityThreads) // 1, 2, 3, 4, 8
	if all := min(cores, maxThreads); !small && all > 0 && !slices.Contains(counts, all) {
		counts = append(counts, all)
	}
	sort.Ints(counts)
	return counts
}

func emptyThreadCounts(cores int, small bool) []int {
	if small {
		return slices.Clone(requiredEqualityThreads)
	}
	limit := min(cores, maxThreads)
	counts := make([]int, 0, limit)
	for w := 1; w <= limit; w++ {
		counts = append(counts, w)
	}
	return counts
}

func worktreeDirty(repoRoot string) string {
	out, err := exec.Command("git", "-C", repoRoot, "status", "--porcelain").Output()
	if err != nil {
		return "unknown"
	}
	if len(bytes.TrimSpace(out)) > 0 {
		return "dirty"
	}
	return "clean"
}

func executeSuite(cfg config) (suiteReport, error) {
	cores := physicalCores()
	if !cfg.small && cores <= 0 {
		return suiteReport{}, errors.New("physical core count is unknown")
	}

	repoRoot, err := benchutil.FindRepoRoot()
	if err != nil {
		return suiteReport{}, err
	}
	commit := benchutil.CmdFirstLine("git", "-C", repoRoot, "rev-parse", "HEAD")
	dirty := worktreeDirty(repoRoot)

	tmpDir, err := os.MkdirTemp("", "chidoli-parallel-suite-*")
	if err != nil {
		return suiteReport{}, err
	}
	defer os.RemoveAll(tmpDir)

	cc := benchutil.CCompiler()
	threadsList := suiteThreadCounts(cores, cfg.small)
	emptyThreads := emptyThreadCounts(cores, cfg.small)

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
	sleepCPath := filepath.Join(tmpDir, "bench_sleep.c")

	// Build the Chidoli compiler and all Chidoli binaries.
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
	out, chidoliCFlags, err := buildChiProgramCaptureCFlags(chidoliBin, cc, tmpDir, flockLoopChi, flockLoopBin)
	if err != nil {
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

	flockParChi, err := writeChiFile(tmpDir, "flock.chi", "flock.chi", flockOverrides)
	if err != nil {
		return suiteReport{}, err
	}
	flockParBin := filepath.Join(tmpDir, "flock_par")
	out, chidoliParallelCFlags, err := buildChiProgramCaptureCFlags(chidoliBin, cc, tmpDir, flockParChi, flockParBin)
	if err != nil {
		return suiteReport{}, fmt.Errorf("build flock.chi: %v\n%s", err, out)
	}
	flockPar4Bin := flockParBin
	if cfg.flockTailFrames != cfg.frames {
		ov4 := make(map[string]string, len(flockOverrides))
		for k, v := range flockOverrides {
			ov4[k] = v
		}
		ov4["frames"] = strconv.Itoa(cfg.flockTailFrames)
		flockPar4Chi, err := writeChiFile(tmpDir, "flock.chi", "flock_4t.chi", ov4)
		if err != nil {
			return suiteReport{}, err
		}
		flockPar4Bin = filepath.Join(tmpDir, "flock_par_4t")
		if out, err := buildChiProgram(chidoliBin, flockPar4Chi, flockPar4Bin); err != nil {
			return suiteReport{}, fmt.Errorf("build flock.chi (4T %d frames): %v\n%s", cfg.flockTailFrames, err, out)
		}
	}

	pictureParChi, err := writeChiFile(tmpDir, "picture.chi", "picture.chi", pictureOverrides)
	if err != nil {
		return suiteReport{}, err
	}
	pictureParBin := filepath.Join(tmpDir, "picture_par")
	if out, err := buildChiProgram(chidoliBin, pictureParChi, pictureParBin); err != nil {
		return suiteReport{}, fmt.Errorf("build picture.chi: %v\n%s", err, out)
	}
	picturePar4Bin := pictureParBin
	if cfg.pictureTailFrames != cfg.pictureFrames {
		ov4 := make(map[string]string, len(pictureOverrides))
		for k, v := range pictureOverrides {
			ov4[k] = v
		}
		ov4["frames"] = strconv.Itoa(cfg.pictureTailFrames)
		picturePar4Chi, err := writeChiFile(tmpDir, "picture.chi", "picture_4t.chi", ov4)
		if err != nil {
			return suiteReport{}, err
		}
		picturePar4Bin = filepath.Join(tmpDir, "picture_par_4t")
		if out, err := buildChiProgram(chidoliBin, picturePar4Chi, picturePar4Bin); err != nil {
			return suiteReport{}, fmt.Errorf("build picture.chi (4T %d frames): %v\n%s", cfg.pictureTailFrames, err, out)
		}
	}

	triadParChi, err := writeChiFile(tmpDir, "triad.chi", "triad.chi", triadOverrides)
	if err != nil {
		return suiteReport{}, err
	}
	triadParBin := filepath.Join(tmpDir, "triad_par")
	if out, err := buildChiProgram(chidoliBin, triadParChi, triadParBin); err != nil {
		return suiteReport{}, fmt.Errorf("build triad.chi: %v\n%s", err, out)
	}

	emptyParBins := make(map[int]string, len(emptyThreads))
	for _, w := range emptyThreads {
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
		if out, err := buildChiProgram(chidoliBin, emptyChi, eb, "--link", sleepCPath); err != nil {
			return suiteReport{}, fmt.Errorf("build empty.chi (parts=%d): %v\n%s", w, err, out)
		}
		emptyParBins[w] = eb
	}

	var runs []workloadRun
	var emptyRuns []emptyRun
	roundsData := make([]roundTimings, cfg.rounds)
	chidoliThreads := map[string]map[int]bool{
		"flock":   make(map[int]bool),
		"picture": make(map[int]bool),
		"triad":   make(map[int]bool),
	}

	addWorkload := func(roundNum int, wl, variant string, w, partSize int, framesUs []float64, hash, sumBits string, bytesPerFrame float64) float64 {
		med, p99 := medianAndP99(framesUs)
		bw := 0.0
		if bytesPerFrame > 0 && med > 0 {
			bw = (bytesPerFrame / (med * 1e-6)) / 1e9
		}
		runs = append(runs, workloadRun{
			Round:        roundNum,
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
		return med
	}

	triadBPF := float64(cfg.triadCount) * 24.0

	for r := 0; r < cfg.rounds; r++ {
		roundNum := r + 1
		rt := newRoundTimings()
		chidoliFirst := r%2 == 1

		for _, w := range threadsList {
			// --- Flock ---
			flockFrames := cfg.frames
			flockBin := flockParBin
			if w == 4 && cfg.flockTailFrames != cfg.frames {
				flockFrames = cfg.flockTailFrames
				flockBin = flockPar4Bin
			}
			runFlockLoop := func() error {
				out, err := runCmdWithEnv(cfg.timeout, nil, flockLoopBin)
				if err != nil {
					return fmt.Errorf("round %d flock loop: %w", roundNum, err)
				}
				ft, h, s, err := parseUniformWorkloadOutput(out, cfg.frames, true)
				if err != nil {
					return fmt.Errorf("round %d flock loop parse: %w", roundNum, err)
				}
				rt.Flock.LoopMedianUs = addWorkload(roundNum, "flock", "chidoli_loop", 1, cfg.flockPart, ft, h, s, 0)
				return nil
			}
			runFlockC := func() error {
				flockCfg := cfg
				flockCfg.frames = flockFrames
				flockCfg.emptyIters = 1
				flockCfg.idleIters = 1
				uRes, err := runFlock(flockUncheckedBin, w, cfg.flockPart, flockCfg)
				if err != nil {
					return fmt.Errorf("round %d flock unchecked (W=%d): %w", roundNum, w, err)
				}
				addWorkload(roundNum, "flock", "c_unchecked", w, cfg.flockPart, uRes.FrameTimesUs, uRes.BirdHash, uRes.SumBits, 0)

				out, err := runCmdWithEnv(cfg.timeout, nil, flockCheckedBin,
					strconv.Itoa(w), strconv.Itoa(cfg.flockPart), strconv.Itoa(cfg.birds),
					strconv.Itoa(flockFrames), strconv.Itoa(cfg.spin), strconv.FormatUint(cfg.seed, 10))
				if err != nil {
					return fmt.Errorf("round %d flock checked C (W=%d): %w", roundNum, w, err)
				}
				ft, h, s, err := parseUniformWorkloadOutput(out, flockFrames, true)
				if err != nil {
					return fmt.Errorf("round %d flock checked C parse (W=%d): %w", roundNum, w, err)
				}
				addWorkload(roundNum, "flock", "c_checked", w, cfg.flockPart, ft, h, s, 0)
				rt.Flock.CCheckedFramesUs[w] = ft
				return nil
			}
			runFlockChidoli := func() error {
				out, err := runCmdWithEnv(cfg.timeout, []string{"CHIDOLI_THREADS=" + strconv.Itoa(w)}, flockBin)
				if err != nil {
					return fmt.Errorf("round %d flock Chidoli (W=%d): %w", roundNum, w, err)
				}
				ft, h, s, err := parseUniformWorkloadOutput(out, flockFrames, true)
				if err != nil {
					return fmt.Errorf("round %d flock Chidoli parse (W=%d): %w", roundNum, w, err)
				}
				addWorkload(roundNum, "flock", "chidoli_parallel", w, cfg.flockPart, ft, h, s, 0)
				rt.Flock.ChidoliFramesUs[w] = ft
				chidoliThreads["flock"][w] = true
				return nil
			}
			if chidoliFirst {
				if err := runFlockChidoli(); err != nil {
					return suiteReport{}, err
				}
				if err := runFlockC(); err != nil {
					return suiteReport{}, err
				}
				if w == 1 {
					if err := runFlockLoop(); err != nil {
						return suiteReport{}, err
					}
				}
			} else {
				if w == 1 {
					if err := runFlockLoop(); err != nil {
						return suiteReport{}, err
					}
				}
				if err := runFlockC(); err != nil {
					return suiteReport{}, err
				}
				if err := runFlockChidoli(); err != nil {
					return suiteReport{}, err
				}
			}
			// When 4T ran 1,000 frames, also verify bit-for-bit equality at cfg.frames in round 1.
			if r == 0 && w == 4 && flockFrames != cfg.frames {
				out, err := runCmdWithEnv(cfg.timeout, []string{"CHIDOLI_THREADS=4"}, flockParBin)
				if err != nil {
					return suiteReport{}, fmt.Errorf("round %d flock Chidoli (W=4, %d frames): %w", roundNum, cfg.frames, err)
				}
				ft, h, s, err := parseUniformWorkloadOutput(out, cfg.frames, true)
				if err != nil {
					return suiteReport{}, fmt.Errorf("round %d flock Chidoli parse (W=4, %d frames): %w", roundNum, cfg.frames, err)
				}
				addWorkload(roundNum, "flock", "chidoli_parallel", 4, cfg.flockPart, ft, h, s, 0)
			}

			// --- Picture ---
			picFrames := cfg.pictureFrames
			picBin := pictureParBin
			if w == 4 && cfg.pictureTailFrames != cfg.pictureFrames {
				picFrames = cfg.pictureTailFrames
				picBin = picturePar4Bin
			}
			runPicLoop := func() error {
				out, err := runCmdWithEnv(cfg.timeout, nil, pictureLoopBin)
				if err != nil {
					return fmt.Errorf("round %d picture loop: %w", roundNum, err)
				}
				ft, h, _, err := parseUniformWorkloadOutput(out, cfg.pictureFrames, false)
				if err != nil {
					return fmt.Errorf("round %d picture loop parse: %w", roundNum, err)
				}
				rt.Picture.LoopMedianUs = addWorkload(roundNum, "picture", "chidoli_loop", 1, cfg.partRows*cfg.width, ft, h, "", 0)
				return nil
			}
			runPicC := func() error {
				out, err := runCmdWithEnv(cfg.timeout, nil, pictureCheckedBin,
					strconv.Itoa(w), strconv.Itoa(cfg.partRows), strconv.Itoa(cfg.width),
					strconv.Itoa(cfg.height), strconv.Itoa(picFrames), strconv.Itoa(cfg.spin),
					strconv.FormatUint(cfg.seed, 10))
				if err != nil {
					return fmt.Errorf("round %d picture checked C (W=%d): %w", roundNum, w, err)
				}
				ft, h, _, err := parseUniformWorkloadOutput(out, picFrames, false)
				if err != nil {
					return fmt.Errorf("round %d picture checked C parse (W=%d): %w", roundNum, w, err)
				}
				addWorkload(roundNum, "picture", "c_checked", w, cfg.partRows*cfg.width, ft, h, "", 0)
				rt.Picture.CCheckedFramesUs[w] = ft
				return nil
			}
			runPicChidoli := func() error {
				out, err := runCmdWithEnv(cfg.timeout, []string{"CHIDOLI_THREADS=" + strconv.Itoa(w)}, picBin)
				if err != nil {
					return fmt.Errorf("round %d picture Chidoli (W=%d): %w", roundNum, w, err)
				}
				ft, h, _, err := parseUniformWorkloadOutput(out, picFrames, false)
				if err != nil {
					return fmt.Errorf("round %d picture Chidoli parse (W=%d): %w", roundNum, w, err)
				}
				addWorkload(roundNum, "picture", "chidoli_parallel", w, cfg.partRows*cfg.width, ft, h, "", 0)
				rt.Picture.ChidoliFramesUs[w] = ft
				chidoliThreads["picture"][w] = true
				return nil
			}
			if chidoliFirst {
				if err := runPicChidoli(); err != nil {
					return suiteReport{}, err
				}
				if err := runPicC(); err != nil {
					return suiteReport{}, err
				}
				if w == 1 {
					if err := runPicLoop(); err != nil {
						return suiteReport{}, err
					}
				}
			} else {
				if w == 1 {
					if err := runPicLoop(); err != nil {
						return suiteReport{}, err
					}
				}
				if err := runPicC(); err != nil {
					return suiteReport{}, err
				}
				if err := runPicChidoli(); err != nil {
					return suiteReport{}, err
				}
			}
			if r == 0 && w == 4 && picFrames != cfg.pictureFrames {
				out, err := runCmdWithEnv(cfg.timeout, []string{"CHIDOLI_THREADS=4"}, pictureParBin)
				if err != nil {
					return suiteReport{}, fmt.Errorf("round %d picture Chidoli (W=4, %d frames): %w", roundNum, cfg.pictureFrames, err)
				}
				ft, h, _, err := parseUniformWorkloadOutput(out, cfg.pictureFrames, false)
				if err != nil {
					return suiteReport{}, fmt.Errorf("round %d picture Chidoli parse (W=4, %d frames): %w", roundNum, cfg.pictureFrames, err)
				}
				addWorkload(roundNum, "picture", "chidoli_parallel", 4, cfg.partRows*cfg.width, ft, h, "", 0)
			}

			// --- Triad ---
			runTriadLoop := func() error {
				out, err := runCmdWithEnv(cfg.timeout, nil, triadLoopBin)
				if err != nil {
					return fmt.Errorf("round %d triad loop: %w", roundNum, err)
				}
				ft, h, _, err := parseUniformWorkloadOutput(out, cfg.triadFrames, false)
				if err != nil {
					return fmt.Errorf("round %d triad loop parse: %w", roundNum, err)
				}
				rt.Triad.LoopMedianUs = addWorkload(roundNum, "triad", "chidoli_loop", 1, cfg.triadPart, ft, h, "", triadBPF)
				return nil
			}
			runTriadC := func() error {
				out, err := runCmdWithEnv(cfg.timeout, nil, triadCheckedBin,
					strconv.Itoa(w), strconv.Itoa(cfg.triadPart), strconv.Itoa(cfg.triadCount),
					strconv.Itoa(cfg.triadFrames), strconv.Itoa(cfg.spin), strconv.FormatUint(cfg.seed, 10))
				if err != nil {
					return fmt.Errorf("round %d triad checked C (W=%d): %w", roundNum, w, err)
				}
				ft, h, _, err := parseUniformWorkloadOutput(out, cfg.triadFrames, false)
				if err != nil {
					return fmt.Errorf("round %d triad checked C parse (W=%d): %w", roundNum, w, err)
				}
				addWorkload(roundNum, "triad", "c_checked", w, cfg.triadPart, ft, h, "", triadBPF)
				rt.Triad.CCheckedFramesUs[w] = ft
				return nil
			}
			runTriadChidoli := func() error {
				out, err := runCmdWithEnv(cfg.timeout, []string{"CHIDOLI_THREADS=" + strconv.Itoa(w)}, triadParBin)
				if err != nil {
					return fmt.Errorf("round %d triad Chidoli (W=%d): %w", roundNum, w, err)
				}
				ft, h, _, err := parseUniformWorkloadOutput(out, cfg.triadFrames, false)
				if err != nil {
					return fmt.Errorf("round %d triad Chidoli parse (W=%d): %w", roundNum, w, err)
				}
				addWorkload(roundNum, "triad", "chidoli_parallel", w, cfg.triadPart, ft, h, "", triadBPF)
				rt.Triad.ChidoliFramesUs[w] = ft
				chidoliThreads["triad"][w] = true
				return nil
			}
			if chidoliFirst {
				if err := runTriadChidoli(); err != nil {
					return suiteReport{}, err
				}
				if err := runTriadC(); err != nil {
					return suiteReport{}, err
				}
				if w == 1 {
					if err := runTriadLoop(); err != nil {
						return suiteReport{}, err
					}
				}
			} else {
				if w == 1 {
					if err := runTriadLoop(); err != nil {
						return suiteReport{}, err
					}
				}
				if err := runTriadC(); err != nil {
					return suiteReport{}, err
				}
				if err := runTriadChidoli(); err != nil {
					return suiteReport{}, err
				}
			}
		}

		// --- Empty statement (criterion 5) ---
		for _, w := range emptyThreads {
			runEmptyC := func() error {
				out, err := runCmdWithEnv(cfg.timeout, nil, emptyCheckedBin,
					strconv.Itoa(w), strconv.Itoa(w), strconv.Itoa(cfg.emptyIters),
					strconv.Itoa(cfg.idleIters), strconv.FormatInt(cfg.idleWaitNs, 10), strconv.Itoa(cfg.spin))
				if err != nil {
					return fmt.Errorf("round %d empty checked C (W=%d): %w", roundNum, w, err)
				}
				emUs, idUs, err := parseEmptyOutput(out, cfg.emptyIters, cfg.idleIters, w)
				if err != nil {
					return fmt.Errorf("round %d empty checked C parse (W=%d): %w", roundNum, w, err)
				}
				idMed, idP99 := medianAndP99(idUs)
				emptyRuns = append(emptyRuns, emptyRun{
					Round:        roundNum,
					Variant:      "c_checked",
					Threads:      w,
					EmptyMeanUs:  emUs,
					IdleMedianUs: idMed,
					IdleP99Us:    idP99,
					IdleTimesUs:  idUs,
				})
				return nil
			}
			runEmptyChidoli := func() error {
				out, err := runCmdWithEnv(cfg.timeout, []string{"CHIDOLI_THREADS=" + strconv.Itoa(w)}, emptyParBins[w])
				if err != nil {
					return fmt.Errorf("round %d empty Chidoli (W=%d): %w", roundNum, w, err)
				}
				emUs, idUs, err := parseEmptyOutput(out, cfg.emptyIters, cfg.idleIters, w)
				if err != nil {
					return fmt.Errorf("round %d empty Chidoli parse (W=%d): %w", roundNum, w, err)
				}
				idMed, idP99 := medianAndP99(idUs)
				emptyRuns = append(emptyRuns, emptyRun{
					Round:        roundNum,
					Variant:      "chidoli_parallel",
					Threads:      w,
					EmptyMeanUs:  emUs,
					IdleMedianUs: idMed,
					IdleP99Us:    idP99,
					IdleTimesUs:  idUs,
				})
				rt.EmptyMeanUs[w] = emUs
				rt.EmptyIdleMedianUs[w] = idMed
				return nil
			}
			if chidoliFirst {
				if err := runEmptyChidoli(); err != nil {
					return suiteReport{}, err
				}
				if err := runEmptyC(); err != nil {
					return suiteReport{}, err
				}
			} else {
				if err := runEmptyC(); err != nil {
					return suiteReport{}, err
				}
				if err := runEmptyChidoli(); err != nil {
					return suiteReport{}, err
				}
			}
		}

		roundsData[r] = rt
	}

	// Verify bit-for-bit equality per (workload, frame count) across all variants, threads, and rounds.
	if missing := missingRuns(runs); len(missing) > 0 {
		return suiteReport{}, fmt.Errorf("runs to compare are missing: %s", strings.Join(missing, ", "))
	}
	mismatchErr := checkSuiteResults(runs)
	equalResults := mismatchErr == nil
	mismatchDetail := ""
	if mismatchErr != nil {
		mismatchDetail = mismatchErr.Error()
	}

	criteria := evaluateCriteria(criteriaInput{
		JudgeTimes:     cfg.hasDefaultSettings(),
		Cores:          min(cores, maxThreads),
		EqualResults:   equalResults,
		MismatchDetail: mismatchDetail,
		ChidoliThreads: chidoliThreads,
		Rounds:         roundsData,
	})

	rep := suiteReport{
		Date:                  time.Now().Format(time.RFC3339),
		Commit:                commit,
		Dirty:                 dirty,
		CCompiler:             cc,
		CCompilerVersion:      benchutil.CmdFirstLine(cc, "--version"),
		CFlags:                append(slices.Clone(cCompileFlags), "-lm"),
		ChidoliCompiler:       "chidoli (./compiler/cmd/chidoli)",
		ChidoliFlags:          []string{"build", "--no-cache"},
		ChidoliEmptyFlags:     []string{"--link", "src/bench_sleep.c"},
		ChidoliCFlags:         chidoliCFlags,
		ChidoliParallelCFlags: chidoliParallelCFlags,
		OS:                    runtime.GOOS,
		Arch:                  runtime.GOARCH,
		System:                benchutil.CmdFirstLine("uname", "-sr"),
		CPU:                   benchutil.CPUModel(),
		Cores:                 cores,
		HardwareThreads:       runtime.NumCPU(),
		Small:                 cfg.small,
		Rounds:                cfg.rounds,
		Seed:                  cfg.seed,
		Birds:                 cfg.birds,
		FlockPart:             cfg.flockPart,
		Frames:                cfg.frames,
		FlockTailFrames:       cfg.flockTailFrames,
		Width:                 cfg.width,
		Height:                cfg.height,
		PartRows:              cfg.partRows,
		PictureFrames:         cfg.pictureFrames,
		PictureTailFrames:     cfg.pictureTailFrames,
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

// missingRuns names each run without which equal results would not show
// criterion 1: for every workload the ordinary loops, and for every number of
// threads the program over the same frames as the loops, and the checked C.
func missingRuns(runs []workloadRun) []string {
	type key struct {
		workload, variant string
		threads           int
	}
	frames := make(map[key]map[int]bool)
	for _, r := range runs {
		k := key{r.Workload, r.Variant, r.Threads}
		if frames[k] == nil {
			frames[k] = make(map[int]bool)
		}
		frames[k][len(r.FrameTimesUs)] = true
	}
	var missing []string
	for _, wl := range []string{"flock", "picture", "triad"} {
		loop := frames[key{wl, "chidoli_loop", 1}]
		if len(loop) == 0 {
			missing = append(missing, wl+" chidoli_loop")
		}
		for _, w := range requiredEqualityThreads {
			par := frames[key{wl, "chidoli_parallel", w}]
			same := len(par) > 0
			for n := range loop {
				same = same && par[n]
			}
			if !same {
				missing = append(missing, fmt.Sprintf("%s chidoli_parallel (W=%d)", wl, w))
			}
			if len(frames[key{wl, "c_checked", w}]) == 0 {
				missing = append(missing, fmt.Sprintf("%s c_checked (W=%d)", wl, w))
			}
		}
	}
	return missing
}

func checkSuiteResults(runs []workloadRun) error {
	if len(runs) == 0 {
		return errors.New("no workload runs to check")
	}
	type resultKey struct {
		workload string
		frames   int
	}
	baseHash := make(map[resultKey]string)
	baseSum := make(map[resultKey]string)
	for _, r := range runs {
		k := resultKey{r.Workload, len(r.FrameTimesUs)}
		if want, ok := baseHash[k]; ok {
			if r.Hash != want {
				return fmt.Errorf("%w: %s %s (W=%d, frames=%d) hash %s, want %s",
					errMismatch, r.Workload, r.Variant, r.Threads, k.frames, r.Hash, want)
			}
		} else {
			baseHash[k] = r.Hash
		}
		if r.SumBits != "" {
			if want, ok := baseSum[k]; ok {
				if r.SumBits != want {
					return fmt.Errorf("%w: %s %s (W=%d, frames=%d) sum %s, want %s",
						errMismatch, r.Workload, r.Variant, r.Threads, k.frames, r.SumBits, want)
				}
			} else {
				baseSum[k] = r.SumBits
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
