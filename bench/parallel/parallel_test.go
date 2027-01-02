package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chidoli-lang/chidoli/bench/benchutil"
)

func TestFlockSmallReproducible(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	bin, err := buildFlock(benchutil.CCompiler(), tmpDir, "-Werror", "-Wpedantic")
	if err != nil {
		t.Fatalf("buildFlock: %v", err)
	}

	cfg := config{
		birds:      20000,
		frames:     3,
		spin:       1,
		emptyIters: 50,
		idleIters:  2,
		seed:       1,
		timeout:    time.Minute,
	}
	partSizes := []int{64, 512, 5000}
	threadsList := []int{1, 2, 3}

	var runs []runResult
	for _, sz := range partSizes {
		for _, w := range threadsList {
			r, err := runFlock(bin, w, sz, cfg)
			if err != nil {
				t.Fatalf("runFlock(W=%d, size=%d): %v", w, sz, err)
			}
			if len(r.FrameTimesUs) != cfg.frames {
				t.Fatalf("W=%d size=%d: got %d frame times, want %d", w, sz, len(r.FrameTimesUs), cfg.frames)
			}
			if w == 1 && r.WorkerParts != 0 {
				t.Fatalf("W=1 size=%d: got worker_parts=%d, want 0", sz, r.WorkerParts)
			}
			if w > 1 && sz == 64 {
				workerParts := r.WorkerParts
				for extraFrames := cfg.frames * 2; workerParts == 0 && extraFrames <= 48; extraFrames *= 2 {
					retryCfg := cfg
					retryCfg.frames = extraFrames
					rr, rerr := runFlock(bin, w, sz, retryCfg)
					if rerr != nil {
						t.Fatalf("retry runFlock(W=%d, size=%d, frames=%d): %v", w, sz, extraFrames, rerr)
					}
					workerParts = rr.WorkerParts
				}
				if workerParts <= 0 {
					t.Fatalf("W=%d size=%d: workers took 0 parts even after retries", w, sz)
				}
			}
			runs = append(runs, r)
		}
	}
	baseHash := runs[0].BirdHash
	sumBySize := make(map[int]string)
	for _, r := range runs {
		if r.BirdHash != baseHash {
			t.Fatalf("bird hash mismatch for W=%d size=%d: got %s, want %s", r.Threads, r.PartSize, r.BirdHash, baseHash)
		}
		if want, ok := sumBySize[r.PartSize]; ok && r.SumBits != want {
			t.Fatalf("sum mismatch for W=%d size=%d: got %s, want %s", r.Threads, r.PartSize, r.SumBits, want)
		}
		sumBySize[r.PartSize] = r.SumBits
	}

	// Confirm the sum is non-zero and the hash depends on seed and frame count.
	sumBits, err := strconv.ParseUint(runs[0].SumBits, 16, 64)
	if err != nil {
		t.Fatalf("parse sum bits %q: %v", runs[0].SumBits, err)
	}
	if math.Float64frombits(sumBits) == 0 {
		t.Fatalf("sum is 0; expected non-zero forces with %d birds", cfg.birds)
	}

	otherSeed := cfg
	otherSeed.seed = cfg.seed + 1
	rSeed, err := runFlock(bin, 1, 64, otherSeed)
	if err != nil {
		t.Fatalf("runFlock(seed=%d): %v", otherSeed.seed, err)
	}
	if rSeed.BirdHash == runs[0].BirdHash {
		t.Fatalf("different seed %d produced identical hash %s", otherSeed.seed, rSeed.BirdHash)
	}

	moreFrames := cfg
	moreFrames.frames = cfg.frames + 1
	rFrames, err := runFlock(bin, 1, 64, moreFrames)
	if err != nil {
		t.Fatalf("runFlock(frames=%d): %v", moreFrames.frames, err)
	}
	if rFrames.BirdHash == runs[0].BirdHash {
		t.Fatalf("one more frame (%d) produced identical hash %s", moreFrames.frames, rFrames.BirdHash)
	}

	// Exercise the sleep-wake path (spin=0) as well and confirm the same birds and sum.
	noSpin := cfg
	noSpin.spin = 0
	rNoSpin, err := runFlock(bin, 2, 64, noSpin)
	if err != nil {
		t.Fatalf("runFlock(spin=0): %v", err)
	}
	if rNoSpin.BirdHash != baseHash || rNoSpin.SumBits != sumBySize[64] {
		t.Fatalf("spin=0 mismatch: got (%s, %s), want (%s, %s)", rNoSpin.BirdHash, rNoSpin.SumBits, baseHash, sumBySize[64])
	}

	// Confirm C stderr is surfaced on failure.
	if _, err := runFlock(bin, 0, 64, cfg); err == nil || !strings.Contains(err.Error(), "invalid arguments") {
		t.Fatalf("runFlock(W=0): got %v, want error containing 'invalid arguments'", err)
	}
}

func TestMedianAndP99(t *testing.T) {
	tests := []struct {
		name       string
		in         []float64
		wantMedian float64
		wantP99    float64
	}{
		{name: "single", in: []float64{5}, wantMedian: 5, wantP99: 5},
		{name: "two", in: []float64{30, 10}, wantMedian: 20, wantP99: 30},
		{name: "odd", in: []float64{9, 1, 5, 3, 7}, wantMedian: 5, wantP99: 9},
		{name: "even", in: []float64{40, 10, 30, 20}, wantMedian: 25, wantP99: 40},
	}
	for _, tc := range tests {
		orig := append([]float64(nil), tc.in...)
		med, p99 := medianAndP99(tc.in)
		if med != tc.wantMedian || p99 != tc.wantP99 {
			t.Errorf("%s: got (%.2f, %.2f), want (%.2f, %.2f)", tc.name, med, p99, tc.wantMedian, tc.wantP99)
		}
		for i := range orig {
			if tc.in[i] != orig[i] {
				t.Fatalf("%s: medianAndP99 mutated input", tc.name)
			}
		}
	}

	// Check ceil(0.99 * n) counted from 1 on n = 100, 101, 200.
	for _, tc := range []struct {
		n          int
		wantMedian float64
		wantP99    float64
	}{
		{n: 100, wantMedian: 50.5, wantP99: 99},
		{n: 101, wantMedian: 51, wantP99: 100},
		{n: 200, wantMedian: 100.5, wantP99: 198},
	} {
		vals := make([]float64, tc.n)
		for i := range vals {
			vals[i] = float64(tc.n - i) // reversed to verify sorting
		}
		med, p99 := medianAndP99(vals)
		if med != tc.wantMedian || p99 != tc.wantP99 {
			t.Errorf("n=%d: got (%.2f, %.2f), want (%.2f, %.2f)", tc.n, med, p99, tc.wantMedian, tc.wantP99)
		}
	}
}

func TestParseArgsDefaultsAndBounds(t *testing.T) {
	defCfg, err := parseArgs(nil)
	if err != nil {
		t.Fatalf("parseArgs(nil): %v", err)
	}
	if !defCfg.hasDefaultSettings() {
		t.Fatalf("default config should have hasDefaultSettings() == true: %+v", defCfg)
	}
	if defCfg.rounds != 5 || defCfg.flockTailFrames != 1000 || defCfg.pictureTailFrames != 1000 {
		t.Fatalf("unexpected defaults: rounds=%d flockTail=%d picTail=%d", defCfg.rounds, defCfg.flockTailFrames, defCfg.pictureTailFrames)
	}

	// Any non-default flag disables time judging.
	changedFlags := [][]string{
		{"-small"},
		{"-rounds", "3"},
		{"-birds", "50000"},
		{"-flock-part", "512"},
		{"-frames", "100"},
		{"-width", "512"},
		{"-height", "512"},
		{"-part-rows", "32"},
		{"-picture-frames", "20"},
		{"-triad-count", "1024"},
		{"-triad-part", "256"},
		{"-triad-frames", "10"},
		{"-spin", "0"},
		{"-empty", "1000"},
		{"-idle", "50"},
		{"-seed", "2"},
	}
	for _, args := range changedFlags {
		c, err := parseArgs(args)
		if err != nil {
			t.Fatalf("parseArgs(%v): %v", args, err)
		}
		if c.hasDefaultSettings() {
			t.Errorf("parseArgs(%v): hasDefaultSettings() = true, want false", args)
		}
	}

	if _, err := parseArgs([]string{"-birds", "1000000"}); err != nil {
		t.Fatalf("parseArgs(-birds 1000000): unexpected error %v", err)
	}
	if _, err := parseArgs([]string{"-birds", "1000001"}); err == nil {
		t.Fatalf("parseArgs(-birds 1000001): expected error, got nil")
	}
	if _, err := parseArgs([]string{"-rounds", "0"}); err == nil {
		t.Fatalf("parseArgs(-rounds 0): expected error, got nil")
	}

	max32 := strconv.Itoa(math.MaxInt32)
	over32 := strconv.FormatInt(int64(math.MaxInt32)+1, 10)
	wrapped := strconv.FormatInt(1<<32+1, 10)
	for _, flagName := range []string{"-frames", "-empty", "-idle"} {
		if _, err := parseArgs([]string{flagName, max32}); err != nil {
			t.Fatalf("parseArgs(%s %s): unexpected error %v", flagName, max32, err)
		}
		for _, bad := range []string{over32, wrapped} {
			if _, err := parseArgs([]string{flagName, bad}); err == nil {
				t.Fatalf("parseArgs(%s %s): expected error, got nil", flagName, bad)
			}
		}
	}
}

func TestCheckSuiteResults(t *testing.T) {
	if err := checkSuiteResults(nil); err == nil {
		t.Fatalf("checkSuiteResults(nil) succeeded, want error")
	}
	base := []workloadRun{
		{Round: 1, Workload: "flock", Variant: "chidoli_loop", Threads: 1, Hash: "aaaa", SumBits: "1111", FrameTimesUs: []float64{1, 2}},
		{Round: 1, Workload: "flock", Variant: "c_checked", Threads: 1, Hash: "aaaa", SumBits: "1111", FrameTimesUs: []float64{1, 2}},
		{Round: 1, Workload: "flock", Variant: "chidoli_parallel", Threads: 4, Hash: "bbbb", SumBits: "2222", FrameTimesUs: []float64{1, 2, 3}},
		{Round: 1, Workload: "flock", Variant: "c_checked", Threads: 4, Hash: "bbbb", SumBits: "2222", FrameTimesUs: []float64{1, 2, 3}},
		{Round: 1, Workload: "picture", Variant: "chidoli_parallel", Threads: 1, Hash: "cccc", FrameTimesUs: []float64{1, 2}},
		{Round: 1, Workload: "picture", Variant: "c_checked", Threads: 1, Hash: "cccc", FrameTimesUs: []float64{1, 2}},
	}
	if err := checkSuiteResults(base); err != nil {
		t.Fatalf("checkSuiteResults(valid): %v", err)
	}

	wrongHash := append([]workloadRun(nil), base...)
	wrongHash[1].Hash = "dead"
	if err := checkSuiteResults(wrongHash); !errors.Is(err, errMismatch) {
		t.Fatalf("checkSuiteResults(wrongHash): got %v, want errMismatch", err)
	}

	wrongSum := append([]workloadRun(nil), base...)
	wrongSum[1].SumBits = "9999"
	if err := checkSuiteResults(wrongSum); !errors.Is(err, errMismatch) {
		t.Fatalf("checkSuiteResults(wrongSum): got %v, want errMismatch", err)
	}
}

func TestFlockCLIValidationAndLargePartSize(t *testing.T) {
	tmpDir := t.TempDir()
	bin, err := buildFlock(benchutil.CCompiler(), tmpDir, "-Werror", "-Wpedantic")
	if err != nil {
		t.Fatalf("buildFlock: %v", err)
	}

	badArgs := []struct {
		name string
		args []string
	}{
		{"threads_wrap", []string{"4294967297", "16", "10", "1", "1", "1", "1", "1"}},
		{"birds_wrap", []string{"1", "16", "4294967297", "1", "1", "1", "1", "1"}},
		{"frames_wrap", []string{"1", "16", "10", "4294967297", "1", "1", "1", "1"}},
		{"empty_wrap", []string{"1", "16", "10", "1", "1", "4294967297", "1", "1"}},
		{"idle_wrap", []string{"1", "16", "10", "1", "1", "1", "4294967297", "1"}},
		{"part_overflow", []string{"1", "9223372036854775808", "10", "1", "1", "1", "1", "1"}},
		{"trailing_rest", []string{"1", "16", "10x", "1", "1", "1", "1", "1"}},
		{"spin_out_of_range", []string{"1", "16", "10", "1", "2", "1", "1", "1"}},
		{"seed_space_minus", []string{"1", "16", "10", "1", "1", "1", "1", " -1"}},
		{"seed_trailing_rest", []string{"1", "16", "10", "1", "1", "1", "1", "1x"}},
	}
	for _, tc := range badArgs {
		t.Run(tc.name, func(t *testing.T) {
			out, err := exec.Command(bin, tc.args...).CombinedOutput()
			if err == nil {
				t.Fatalf("flock %v succeeded, want error; output:\n%s", tc.args, out)
			}
			if !strings.Contains(string(out), "invalid arguments") {
				t.Fatalf("flock %v output = %q, want 'invalid arguments'", tc.args, out)
			}
		})
	}

	cfg := config{birds: 16, frames: 2, spin: 1, emptyIters: 5, idleIters: 1, seed: 7, timeout: time.Minute}
	ref, err := runFlock(bin, 1, 16, cfg)
	if err != nil {
		t.Fatalf("runFlock(part_size=16): %v", err)
	}
	huge, err := runFlock(bin, 1, math.MaxInt64, cfg)
	if err != nil {
		t.Fatalf("runFlock(part_size=MaxInt64): %v", err)
	}
	if huge.BirdHash != ref.BirdHash || huge.SumBits != ref.SumBits {
		t.Fatalf("part_size=MaxInt64 mismatch: got (%s, %s), want (%s, %s)",
			huge.BirdHash, huge.SumBits, ref.BirdHash, ref.SumBits)
	}
}

func TestParseFlockOutputValidation(t *testing.T) {
	cfg := config{birds: 129, frames: 2, idleIters: 2}
	valid := strings.Join([]string{
		"hash aaaa",
		"sum 1111",
		"worker_parts 3",
		"empty_us 0.5",
		"seq_mean_us 1.25",
		"frames_us 10.0 12.0",
		"idle_us 2.0 3.0",
		"",
	}, "\n")
	res, err := parseFlockOutput(valid, 2, 64, cfg)
	if err != nil {
		t.Fatalf("parseFlockOutput(valid): %v", err)
	}
	if res.EmptyUs != 0.5 || res.SeqMeanUs != 1.25 {
		t.Fatalf("got empty=%v seq=%v, want 0.5, 1.25", res.EmptyUs, res.SeqMeanUs)
	}
	if _, err := parseFlockOutput(strings.Replace(valid, "worker_parts 3", "worker_parts 0", 1), 1, 64, cfg); err != nil {
		t.Fatalf("parseFlockOutput(W=1, worker_parts=0): %v", err)
	}
	if _, err := parseFlockOutput(strings.Replace(valid, "worker_parts 3", "worker_parts 12", 1), 2, 64, cfg); err != nil {
		t.Fatalf("parseFlockOutput(worker_parts=max): %v", err)
	}

	invalid := []struct {
		name    string
		threads int
		out     string
	}{
		{name: "missing_empty_us", out: strings.Replace(valid, "empty_us 0.5\n", "", 1)},
		{name: "missing_seq_mean_us", out: strings.Replace(valid, "seq_mean_us 1.25\n", "", 1)},
		{name: "neg_empty_us", out: strings.Replace(valid, "empty_us 0.5", "empty_us -0.1", 1)},
		{name: "nan_empty_us", out: strings.Replace(valid, "empty_us 0.5", "empty_us NaN", 1)},
		{name: "inf_empty_us", out: strings.Replace(valid, "empty_us 0.5", "empty_us +Inf", 1)},
		{name: "neg_seq_mean_us", out: strings.Replace(valid, "seq_mean_us 1.25", "seq_mean_us -1.0", 1)},
		{name: "nan_seq_mean_us", out: strings.Replace(valid, "seq_mean_us 1.25", "seq_mean_us NaN", 1)},
		{name: "inf_seq_mean_us", out: strings.Replace(valid, "seq_mean_us 1.25", "seq_mean_us -Inf", 1)},
		{name: "neg_frame_us", out: strings.Replace(valid, "frames_us 10.0 12.0", "frames_us 10.0 -1.0", 1)},
		{name: "nan_frame_us", out: strings.Replace(valid, "frames_us 10.0 12.0", "frames_us NaN 12.0", 1)},
		{name: "inf_frame_us", out: strings.Replace(valid, "frames_us 10.0 12.0", "frames_us 10.0 Inf", 1)},
		{name: "neg_idle_us", out: strings.Replace(valid, "idle_us 2.0 3.0", "idle_us -0.5 3.0", 1)},
		{name: "nan_idle_us", out: strings.Replace(valid, "idle_us 2.0 3.0", "idle_us 2.0 NaN", 1)},
		{name: "inf_idle_us", out: strings.Replace(valid, "idle_us 2.0 3.0", "idle_us Inf 3.0", 1)},
		{name: "neg_worker_parts", out: strings.Replace(valid, "worker_parts 3", "worker_parts -1", 1)},
		{name: "single_thread_worker_parts", threads: 1, out: strings.Replace(valid, "worker_parts 3", "worker_parts 1", 1)},
		{name: "worker_parts_above_max", out: strings.Replace(valid, "worker_parts 3", "worker_parts 13", 1)},
	}
	for _, tc := range invalid {
		threads := tc.threads
		if threads == 0 {
			threads = 2
		}
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseFlockOutput(tc.out, threads, 64, cfg); err == nil {
				t.Fatalf("parseFlockOutput(%s) succeeded, want error", tc.name)
			}
		})
	}
}

func buildInterpForTest(t *testing.T, tmpDir string) string {
	t.Helper()
	repoRoot, err := benchutil.FindRepoRoot()
	if err != nil {
		t.Fatalf("FindRepoRoot: %v", err)
	}
	bin := filepath.Join(tmpDir, "interp")
	cmd := exec.Command("go", "build", "-o", bin, "./interp/cmd/interp")
	cmd.Dir = repoRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build interp: %v\n%s", err, out)
	}
	return bin
}

func TestWorkloadsInterpLoopAndC(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	interpBin := buildInterpForTest(t, tmpDir)
	cc := benchutil.CCompiler()

	flockUncheckedBin, err := buildFlock(cc, tmpDir, "-Werror", "-Wpedantic")
	if err != nil {
		t.Fatalf("buildFlock: %v", err)
	}
	flockCheckedBin, err := buildCProgram(cc, tmpDir, "flock_checked", "-Werror", "-Wpedantic")
	if err != nil {
		t.Fatalf("buildCProgram(flock_checked): %v", err)
	}
	pictureCheckedBin, err := buildCProgram(cc, tmpDir, "picture_checked", "-Werror", "-Wpedantic")
	if err != nil {
		t.Fatalf("buildCProgram(picture_checked): %v", err)
	}
	triadCheckedBin, err := buildCProgram(cc, tmpDir, "triad_checked", "-Werror", "-Wpedantic")
	if err != nil {
		t.Fatalf("buildCProgram(triad_checked): %v", err)
	}
	emptyCheckedBin, err := buildCProgram(cc, tmpDir, "empty_checked", "-Werror", "-Wpedantic")
	if err != nil {
		t.Fatalf("buildCProgram(empty_checked): %v", err)
	}

	const (
		birds      = 256
		flockPart  = 64
		frames     = 2
		width      = 32
		height     = 32
		partRows   = 8
		picFrames  = 2
		triadCount = 512
		triadPart  = 128
		triadFrms  = 2
		emptyIters = 5
		idleIters  = 2
		idleWaitNs = 1000
		seed       = uint64(1)
	)

	flockOverrides := map[string]string{
		"num_birds": strconv.Itoa(birds),
		"part_size": strconv.Itoa(flockPart),
		"frames":    strconv.Itoa(frames),
		"seed":      strconv.FormatUint(seed, 10),
	}
	pictureOverrides := map[string]string{
		"width":     strconv.Itoa(width),
		"height":    strconv.Itoa(height),
		"part_rows": strconv.Itoa(partRows),
		"frames":    strconv.Itoa(picFrames),
		"seed":      strconv.FormatUint(seed, 10),
	}
	triadOverrides := map[string]string{
		"count":     strconv.Itoa(triadCount),
		"part_size": strconv.Itoa(triadPart),
		"frames":    strconv.Itoa(triadFrms),
		"seed":      strconv.FormatUint(seed, 10),
	}
	emptyOverrides := map[string]string{
		"parts_count":  "4",
		"empty_iters":  strconv.Itoa(emptyIters),
		"idle_iters":   strconv.Itoa(idleIters),
		"idle_wait_ns": strconv.Itoa(idleWaitNs),
	}

	runInterp := func(srcName, outName string, overrides map[string]string, env []string) string {
		chiPath, err := writeChiFile(tmpDir, srcName, outName, overrides)
		if err != nil {
			t.Fatalf("writeChiFile(%s): %v", srcName, err)
		}
		out, err := runCmdWithEnv(time.Minute, env, interpBin, chiPath)
		if err != nil {
			t.Fatalf("interp %s (%v): %v", srcName, env, err)
		}
		return out
	}

	t.Run("flock", func(t *testing.T) {
		_, wantHash, wantSum, err := parseUniformWorkloadOutput(
			runInterp("flock.chi", "flock.chi", flockOverrides, nil), frames, true)
		if err != nil {
			t.Fatalf("parse flock.chi: %v", err)
		}
		sumBits, err := strconv.ParseUint(wantSum, 16, 64)
		if err != nil || math.Float64frombits(sumBits) == 0 {
			t.Fatalf("expected non-zero flock sum, got %s (err=%v)", wantSum, err)
		}

		_, revHash, revSum, err := parseUniformWorkloadOutput(
			runInterp("flock.chi", "flock_rev.chi", flockOverrides, []string{"CHIDOLI_PARTS=reverse"}), frames, true)
		if err != nil {
			t.Fatalf("parse flock.chi reverse: %v", err)
		}
		if revHash != wantHash || revSum != wantSum {
			t.Fatalf("flock reverse = (%s, %s), want (%s, %s)", revHash, revSum, wantHash, wantSum)
		}

		_, loopHash, loopSum, err := parseUniformWorkloadOutput(
			runInterp("flock_loop.chi", "flock_loop.chi", flockOverrides, nil), frames, true)
		if err != nil {
			t.Fatalf("parse flock_loop.chi: %v", err)
		}
		if loopHash != wantHash || loopSum != wantSum {
			t.Fatalf("flock_loop = (%s, %s), want (%s, %s)", loopHash, loopSum, wantHash, wantSum)
		}

		for _, w := range []int{1, 2, 3, 4} {
			out, err := runCmdWithEnv(time.Minute, nil, flockCheckedBin,
				strconv.Itoa(w), strconv.Itoa(flockPart), strconv.Itoa(birds),
				strconv.Itoa(frames), "1", strconv.FormatUint(seed, 10))
			if err != nil {
				t.Fatalf("flock_checked W=%d: %v", w, err)
			}
			_, chHash, chSum, err := parseUniformWorkloadOutput(out, frames, true)
			if err != nil {
				t.Fatalf("parse flock_checked W=%d: %v", w, err)
			}
			if chHash != wantHash || chSum != wantSum {
				t.Fatalf("flock_checked W=%d = (%s, %s), want (%s, %s)", w, chHash, chSum, wantHash, wantSum)
			}

			uRes, err := runFlock(flockUncheckedBin, w, flockPart, config{
				birds: birds, frames: frames, spin: 1, emptyIters: 1, idleIters: 1, seed: seed, timeout: time.Minute,
			})
			if err != nil {
				t.Fatalf("flock.c W=%d: %v", w, err)
			}
			if uRes.BirdHash != wantHash || uRes.SumBits != wantSum {
				t.Fatalf("flock.c W=%d = (%s, %s), want (%s, %s)", w, uRes.BirdHash, uRes.SumBits, wantHash, wantSum)
			}
		}
	})

	t.Run("picture", func(t *testing.T) {
		_, wantHash, _, err := parseUniformWorkloadOutput(
			runInterp("picture.chi", "picture.chi", pictureOverrides, nil), picFrames, false)
		if err != nil {
			t.Fatalf("parse picture.chi: %v", err)
		}
		_, revHash, _, err := parseUniformWorkloadOutput(
			runInterp("picture.chi", "picture_rev.chi", pictureOverrides, []string{"CHIDOLI_PARTS=reverse"}), picFrames, false)
		if err != nil {
			t.Fatalf("parse picture.chi reverse: %v", err)
		}
		if revHash != wantHash {
			t.Fatalf("picture reverse = %s, want %s", revHash, wantHash)
		}
		_, loopHash, _, err := parseUniformWorkloadOutput(
			runInterp("picture_loop.chi", "picture_loop.chi", pictureOverrides, nil), picFrames, false)
		if err != nil {
			t.Fatalf("parse picture_loop.chi: %v", err)
		}
		if loopHash != wantHash {
			t.Fatalf("picture_loop = %s, want %s", loopHash, wantHash)
		}
		for _, w := range []int{1, 2, 3, 4} {
			out, err := runCmdWithEnv(time.Minute, nil, pictureCheckedBin,
				strconv.Itoa(w), strconv.Itoa(partRows), strconv.Itoa(width),
				strconv.Itoa(height), strconv.Itoa(picFrames), "1", strconv.FormatUint(seed, 10))
			if err != nil {
				t.Fatalf("picture_checked W=%d: %v", w, err)
			}
			_, chHash, _, err := parseUniformWorkloadOutput(out, picFrames, false)
			if err != nil {
				t.Fatalf("parse picture_checked W=%d: %v", w, err)
			}
			if chHash != wantHash {
				t.Fatalf("picture_checked W=%d = %s, want %s", w, chHash, wantHash)
			}
		}
		// Different frame counts must produce different hashes (frame index mixed into hash).
		out3, err := runCmdWithEnv(time.Minute, nil, pictureCheckedBin,
			"1", strconv.Itoa(partRows), strconv.Itoa(width),
			strconv.Itoa(height), strconv.Itoa(picFrames+1), "1", strconv.FormatUint(seed, 10))
		if err != nil {
			t.Fatalf("picture_checked frames+1: %v", err)
		}
		_, hash3, _, err := parseUniformWorkloadOutput(out3, picFrames+1, false)
		if err != nil {
			t.Fatalf("parse picture_checked frames+1: %v", err)
		}
		if hash3 == wantHash {
			t.Fatalf("picture hash did not change when frame count changed (%s)", hash3)
		}
	})

	t.Run("triad", func(t *testing.T) {
		_, wantHash, _, err := parseUniformWorkloadOutput(
			runInterp("triad.chi", "triad.chi", triadOverrides, nil), triadFrms, false)
		if err != nil {
			t.Fatalf("parse triad.chi: %v", err)
		}
		_, revHash, _, err := parseUniformWorkloadOutput(
			runInterp("triad.chi", "triad_rev.chi", triadOverrides, []string{"CHIDOLI_PARTS=reverse"}), triadFrms, false)
		if err != nil {
			t.Fatalf("parse triad.chi reverse: %v", err)
		}
		if revHash != wantHash {
			t.Fatalf("triad reverse = %s, want %s", revHash, wantHash)
		}
		_, loopHash, _, err := parseUniformWorkloadOutput(
			runInterp("triad_loop.chi", "triad_loop.chi", triadOverrides, nil), triadFrms, false)
		if err != nil {
			t.Fatalf("parse triad_loop.chi: %v", err)
		}
		if loopHash != wantHash {
			t.Fatalf("triad_loop = %s, want %s", loopHash, wantHash)
		}
		for _, w := range []int{1, 2, 3, 4} {
			out, err := runCmdWithEnv(time.Minute, nil, triadCheckedBin,
				strconv.Itoa(w), strconv.Itoa(triadPart), strconv.Itoa(triadCount),
				strconv.Itoa(triadFrms), "1", strconv.FormatUint(seed, 10))
			if err != nil {
				t.Fatalf("triad_checked W=%d: %v", w, err)
			}
			_, chHash, _, err := parseUniformWorkloadOutput(out, triadFrms, false)
			if err != nil {
				t.Fatalf("parse triad_checked W=%d: %v", w, err)
			}
			if chHash != wantHash {
				t.Fatalf("triad_checked W=%d = %s, want %s", w, chHash, wantHash)
			}
		}
	})

	t.Run("empty_checked", func(t *testing.T) {
		for _, w := range []int{1, 2, 3, 4} {
			out, err := runCmdWithEnv(time.Minute, nil, emptyCheckedBin,
				strconv.Itoa(w), strconv.Itoa(w), strconv.Itoa(emptyIters),
				strconv.Itoa(idleIters), strconv.Itoa(idleWaitNs), "1")
			if err != nil {
				t.Fatalf("empty_checked W=%d: %v", w, err)
			}
			if _, _, err := parseEmptyOutput(out, emptyIters, idleIters, w); err != nil {
				t.Fatalf("parse empty_checked W=%d: %v", w, err)
			}
		}
	})

	t.Run("empty_chidoli", func(t *testing.T) {
		repoRoot, err := benchutil.FindRepoRoot()
		if err != nil {
			t.Fatalf("FindRepoRoot: %v", err)
		}
		chidoliBin, err := benchutil.BuildCompiler(repoRoot, tmpDir)
		if err != nil {
			t.Fatalf("BuildCompiler: %v", err)
		}
		emptyChi, err := writeChiFile(tmpDir, "empty.chi", "empty_4.chi", emptyOverrides)
		if err != nil {
			t.Fatalf("writeChiFile: %v", err)
		}
		emptyBin := filepath.Join(tmpDir, "empty_chi_bin")
		sleepPath := filepath.Join(tmpDir, "bench_sleep.c")
		if out, err := buildChiProgram(chidoliBin, emptyChi, emptyBin, "--link", sleepPath); err != nil {
			t.Fatal(out)
		}
		out, err := runCmdWithEnv(time.Minute, []string{"CHIDOLI_THREADS=4"}, emptyBin)
		if err != nil {
			t.Fatalf("run empty.chi: %v", err)
		}
		if _, _, err := parseEmptyOutput(out, emptyIters, idleIters, 4); err != nil {
			t.Fatalf("parse empty.chi: %v", err)
		}
	})
}

func TestExecuteSuiteSmall(t *testing.T) {
	t.Parallel()
	cfg, err := parseArgs([]string{"-small"})
	if err != nil {
		t.Fatalf("parseArgs(-small): %v", err)
	}
	rep, err := executeSuite(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.ChidoliCFlags) == 0 {
		t.Errorf("expected ChidoliCFlags to be captured")
	}
	if len(rep.ChidoliParallelCFlags) == 0 {
		t.Errorf("expected ChidoliParallelCFlags to be captured")
	}
	if len(rep.ChidoliEmptyFlags) == 0 {
		t.Errorf("expected ChidoliEmptyFlags to be set")
	}
	if len(rep.Criteria) != 6 {
		t.Fatalf("got %d criteria, want 6", len(rep.Criteria))
	}
	if rep.Criteria[0].Status != statusPass {
		t.Errorf("criterion 1 = %s (%s), want pass", rep.Criteria[0].Status, rep.Criteria[0].Detail)
	}
	for i := 1; i < 6; i++ {
		if rep.Criteria[i].Status != statusSkipped || rep.Criteria[i].Detail != "skipped: sizes changed" {
			t.Errorf("criterion %d = (%s, %q), want (skipped, 'skipped: sizes changed')",
				i+1, rep.Criteria[i].Status, rep.Criteria[i].Detail)
		}
	}
	jsonPath := filepath.Join(t.TempDir(), "suite.json")
	if err := writeSuiteJSON(jsonPath, rep); err != nil {
		t.Fatalf("writeSuiteJSON: %v", err)
	}
	raw, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatalf("read JSON: %v", err)
	}
	var decoded suiteReport
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal JSON: %v", err)
	}
	var buf bytes.Buffer
	if err := printSuiteReport(&buf, rep); err != nil {
		t.Fatalf("printSuiteReport: %v", err)
	}
}

func normalizeCFlagSet(flags []string) map[string]bool {
	out := make(map[string]bool, len(flags))
	for i := 0; i < len(flags); i++ {
		if flags[i] == "-mllvm" && i+1 < len(flags) {
			out[flags[i]+" "+flags[i+1]] = true
			i++
			continue
		}
		out[flags[i]] = true
	}
	return out
}

func TestCaptureChidoliCFlags(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	repoRoot, err := benchutil.FindRepoRoot()
	if err != nil {
		t.Fatalf("FindRepoRoot: %v", err)
	}
	chidoliBin, err := benchutil.BuildCompiler(repoRoot, tmpDir)
	if err != nil {
		t.Fatalf("BuildCompiler: %v", err)
	}
	cc := benchutil.CCompiler()
	flockOverrides := map[string]string{
		"num_birds": "64", "part_size": "32", "frames": "1", "seed": "1",
	}

	// Intended differences between cCompileFlags (+ -lm) and the flags Chidoli passes to C.
	// Any flag outside these tables must match on both sides.
	intendedCOnly := map[string]string{
		"-Wall":   "warning flag for C baselines; does not affect generated machine code",
		"-Wextra": "warning flag for C baselines; does not affect generated machine code",
	}
	intendedChidoliOnly := map[string]string{
		"-fstack-usage":                          "spec 14.9: emits per-function frame sizes for compile-time stack-budget check",
		"-fno-optimize-sibling-calls":            "spec 14.9, 11.8: keeps call-frame accounting sound in generated C",
		"-mno-red-zone":                          "spec 14.9, 14.7: x86-64 stack-frame accounting",
		"-fstack-clash-protection":               "spec 14.9, 14.7: Linux guard-page probing for 256 MiB stack",
		"-mno-outline":                           "spec 14.9, 11.8: Clang AArch64 frame-size accounting",
		"-fno-partial-inlining":                  "spec 14.9, 11.8: GCC frame-size accounting",
		"-fno-ipa-icf":                           "spec 14.9, 11.8: GCC frame-size accounting",
		"-fno-devirtualize":                      "spec 14.9, 11.8: GCC frame-size accounting",
		"-mllvm -inline-threshold=25":            "spec 14.9, 11.8: Clang inlining limit for stack-usage accounting",
		"-mllvm -hotcoldsplit-threshold=1000000": "spec 14.9, 11.8: Clang cold-splitting limit for stack-usage accounting",
		"-Wl,-stack_size,0x14800000":             "spec 14.9, 14.7: macOS linker flag for 328 MiB main-thread stack",
	}
	cSet := normalizeCFlagSet(append(append([]string(nil), cCompileFlags...), "-lm"))

	for _, prog := range []struct {
		srcName string
		outBin  string
	}{
		{"flock_loop.chi", "flock_loop"},
		{"flock.chi", "flock_par"},
	} {
		chiPath, err := writeChiFile(tmpDir, prog.srcName, prog.srcName, flockOverrides)
		if err != nil {
			t.Fatalf("writeChiFile(%s): %v", prog.srcName, err)
		}
		outBin := filepath.Join(tmpDir, prog.outBin)
		out, flags, err := buildChiProgramCaptureCFlags(chidoliBin, cc, tmpDir, chiPath, outBin)
		if err != nil {
			t.Fatalf("buildChiProgramCaptureCFlags(%s): %v\n%s", prog.srcName, err, out)
		}
		chiSet := normalizeCFlagSet(flags)
		for f := range cSet {
			if chiSet[f] {
				continue
			}
			if _, ok := intendedCOnly[f]; !ok {
				t.Errorf("%s: C baseline flag %q missing from Chidoli C flags %v", prog.srcName, f, flags)
			}
		}
		for f := range chiSet {
			if cSet[f] {
				continue
			}
			if _, ok := intendedChidoliOnly[f]; !ok {
				t.Errorf("%s: unexpected Chidoli C flag %q not in cCompileFlags %v", prog.srcName, f, cCompileFlags)
			}
		}
	}
}

func TestExecuteSuiteTwoRoundsAndTailFrames(t *testing.T) {
	t.Parallel()
	cfg, err := parseArgs([]string{"-small", "-rounds", "2"})
	if err != nil {
		t.Fatalf("parseArgs: %v", err)
	}
	cfg.birds = 64
	cfg.flockPart = 32
	cfg.frames = 2
	cfg.flockTailFrames = 4
	cfg.width = 16
	cfg.height = 16
	cfg.partRows = 8
	cfg.pictureFrames = 2
	cfg.pictureTailFrames = 4
	cfg.triadCount = 128
	cfg.triadPart = 64
	cfg.triadFrames = 2
	cfg.emptyIters = 5
	cfg.idleIters = 2

	rep, err := executeSuite(cfg)
	if err != nil {
		t.Fatalf("executeSuite: %v", err)
	}
	jsonPath := filepath.Join(t.TempDir(), "suite_2rounds.json")
	if err := writeSuiteJSON(jsonPath, rep); err != nil {
		t.Fatalf("writeSuiteJSON: %v", err)
	}
	raw, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatalf("read JSON: %v", err)
	}
	var decoded suiteReport
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal JSON: %v", err)
	}

	type wlKey struct {
		round    int
		workload string
		variant  string
		threads  int
		frames   int
	}
	type empKey struct {
		round   int
		variant string
		threads int
	}

	wantWL := make(map[wlKey]int)
	wantEmp := make(map[empKey]int)
	threads := requiredEqualityThreads // 1, 2, 3, 4, 8
	for round := 1; round <= 2; round++ {
		for _, w := range threads {
			flockFrames := 2
			picFrames := 2
			if w == 4 {
				flockFrames = 4
				picFrames = 4
			}
			wantWL[wlKey{round, "flock", "c_unchecked", w, flockFrames}] = 1
			wantWL[wlKey{round, "flock", "c_checked", w, flockFrames}] = 1
			wantWL[wlKey{round, "flock", "chidoli_parallel", w, flockFrames}] = 1
			wantWL[wlKey{round, "picture", "c_checked", w, picFrames}] = 1
			wantWL[wlKey{round, "picture", "chidoli_parallel", w, picFrames}] = 1
			wantWL[wlKey{round, "triad", "c_checked", w, 2}] = 1
			wantWL[wlKey{round, "triad", "chidoli_parallel", w, 2}] = 1
			if w == 1 {
				wantWL[wlKey{round, "flock", "chidoli_loop", 1, 2}] = 1
				wantWL[wlKey{round, "picture", "chidoli_loop", 1, 2}] = 1
				wantWL[wlKey{round, "triad", "chidoli_loop", 1, 2}] = 1
			}
			if round == 1 && w == 4 {
				// Round 1 also checks bit-for-bit equality at normal frames when tail frames differ.
				wantWL[wlKey{1, "flock", "chidoli_parallel", 4, 2}] = 1
				wantWL[wlKey{1, "picture", "chidoli_parallel", 4, 2}] = 1
			}
			wantEmp[empKey{round, "c_checked", w}] = 1
			wantEmp[empKey{round, "chidoli_parallel", w}] = 1
		}
	}

	checkReport := func(label string, r suiteReport) {
		if r.Rounds != 2 || r.Frames != 2 || r.FlockTailFrames != 4 || r.PictureFrames != 2 || r.PictureTailFrames != 4 {
			t.Errorf("%s: unexpected metadata rounds=%d frames=%d/%d pic=%d/%d",
				label, r.Rounds, r.Frames, r.FlockTailFrames, r.PictureFrames, r.PictureTailFrames)
		}
		gotWL := make(map[wlKey]int)
		firstPos := make(map[wlKey]int)
		for idx, run := range r.Workloads {
			k := wlKey{run.Round, run.Workload, run.Variant, run.Threads, len(run.FrameTimesUs)}
			gotWL[k]++
			if _, seen := firstPos[k]; !seen {
				firstPos[k] = idx
			}
		}
		if len(gotWL) != len(wantWL) {
			t.Errorf("%s: got %d distinct workload keys, want %d", label, len(gotWL), len(wantWL))
		}
		for k, want := range wantWL {
			if gotWL[k] != want {
				t.Errorf("%s: workload %+v count = %d, want %d", label, k, gotWL[k], want)
			}
		}
		for k, got := range gotWL {
			if wantWL[k] != got {
				t.Errorf("%s: unexpected workload %+v count = %d", label, k, got)
			}
		}
		// Check alternating order of C and Chidoli across rounds 1 and 2.
		for round := 1; round <= 2; round++ {
			for _, w := range threads {
				for _, wl := range []string{"flock", "picture", "triad"} {
					frames := 2
					if w == 4 && wl != "triad" {
						frames = 4
					}
					cPos := firstPos[wlKey{round, wl, "c_checked", w, frames}]
					chiPos := firstPos[wlKey{round, wl, "chidoli_parallel", w, frames}]
					if round == 1 && !(cPos < chiPos) {
						t.Errorf("%s: round 1 %s W=%d: want c_checked (%d) before chidoli_parallel (%d)", label, wl, w, cPos, chiPos)
					}
					if round == 2 && !(chiPos < cPos) {
						t.Errorf("%s: round 2 %s W=%d: want chidoli_parallel (%d) before c_checked (%d)", label, wl, w, chiPos, cPos)
					}
				}
			}
		}

		gotEmp := make(map[empKey]int)
		empPos := make(map[empKey]int)
		for idx, er := range r.Empty {
			k := empKey{er.Round, er.Variant, er.Threads}
			gotEmp[k]++
			if _, seen := empPos[k]; !seen {
				empPos[k] = idx
			}
		}
		if len(gotEmp) != len(wantEmp) {
			t.Errorf("%s: got %d distinct empty keys, want %d", label, len(gotEmp), len(wantEmp))
		}
		for k, want := range wantEmp {
			if gotEmp[k] != want {
				t.Errorf("%s: empty %+v count = %d, want %d", label, k, gotEmp[k], want)
			}
		}
		for round := 1; round <= 2; round++ {
			for _, w := range threads {
				cPos := empPos[empKey{round, "c_checked", w}]
				chiPos := empPos[empKey{round, "chidoli_parallel", w}]
				if round == 1 && !(cPos < chiPos) {
					t.Errorf("%s: round 1 empty W=%d: want c_checked (%d) before chidoli_parallel (%d)", label, w, cPos, chiPos)
				}
				if round == 2 && !(chiPos < cPos) {
					t.Errorf("%s: round 2 empty W=%d: want chidoli_parallel (%d) before c_checked (%d)", label, w, chiPos, cPos)
				}
			}
		}
	}

	checkReport("direct", rep)
	checkReport("json", decoded)
}

func makeFrames(n int, base, tail float64, tailCount int) []float64 {
	out := make([]float64, n)
	for i := 0; i < n; i++ {
		if i >= n-tailCount {
			out[i] = tail
		} else {
			out[i] = base
		}
	}
	return out
}

func allEqualityThreads() map[string]map[int]bool {
	m := make(map[string]map[int]bool)
	for _, wl := range []string{"flock", "picture", "triad"} {
		m[wl] = map[int]bool{1: true, 2: true, 3: true, 4: true, 8: true}
	}
	return m
}

func goodRound(cores int) roundTimings {
	rt := newRoundTimings()
	rt.Flock.LoopMedianUs = 1000
	rt.Flock.ChidoliFramesUs[1] = makeFrames(200, 1040, 1040, 0)
	rt.Flock.ChidoliFramesUs[4] = makeFrames(1000, 300, 375, 11) // 990th=375, 500th=300 -> 1.25x; speedup=3.47x
	rt.Flock.ChidoliFramesUs[8] = makeFrames(200, 180, 180, 0)   // speedup=5.78x
	rt.Flock.CCheckedFramesUs[4] = makeFrames(1000, 290, 290, 0)
	rt.Flock.CCheckedFramesUs[8] = makeFrames(200, 175, 175, 0)

	rt.Picture.LoopMedianUs = 500
	rt.Picture.ChidoliFramesUs[1] = makeFrames(50, 520, 520, 0)
	rt.Picture.ChidoliFramesUs[4] = makeFrames(1000, 150, 187.5, 11)
	rt.Picture.ChidoliFramesUs[8] = makeFrames(50, 80, 80, 0)
	rt.Picture.CCheckedFramesUs[4] = makeFrames(1000, 145, 145, 0)
	rt.Picture.CCheckedFramesUs[8] = makeFrames(50, 78, 78, 0)

	rt.Triad.LoopMedianUs = 2000
	rt.Triad.ChidoliFramesUs[4] = makeFrames(40, 600, 600, 0)
	rt.Triad.ChidoliFramesUs[8] = makeFrames(40, 400, 400, 0)
	rt.Triad.CCheckedFramesUs[4] = makeFrames(40, 580, 580, 0)
	rt.Triad.CCheckedFramesUs[8] = makeFrames(40, 390, 390, 0)

	if cores > 0 && cores != 4 && cores != 8 {
		rt.Flock.ChidoliFramesUs[cores] = makeFrames(200, 220, 220, 0)
		rt.Flock.CCheckedFramesUs[cores] = makeFrames(200, 215, 215, 0)
		rt.Picture.ChidoliFramesUs[cores] = makeFrames(50, 100, 100, 0)
		rt.Picture.CCheckedFramesUs[cores] = makeFrames(50, 98, 98, 0)
		rt.Triad.ChidoliFramesUs[cores] = makeFrames(40, 500, 500, 0)
		rt.Triad.CCheckedFramesUs[cores] = makeFrames(40, 490, 490, 0)
	}

	for w := 1; w <= cores; w++ {
		rt.EmptyMeanUs[w] = 1.0
		rt.EmptyIdleMedianUs[w] = 20.0
	}
	return rt
}

func goodCriteriaInput(cores int) criteriaInput {
	rounds := make([]roundTimings, defaultRounds)
	for i := range rounds {
		rounds[i] = goodRound(cores)
	}
	return criteriaInput{
		JudgeTimes:     true,
		Cores:          cores,
		EqualResults:   true,
		ChidoliThreads: allEqualityThreads(),
		Rounds:         rounds,
	}
}

func TestCriteriaEvaluation(t *testing.T) {
	assertStatus := func(t *testing.T, got []criterionResult, want [6]criterionStatus) {
		t.Helper()
		if len(got) != 6 {
			t.Fatalf("got %d criteria, want 6", len(got))
		}
		for i, w := range want {
			if got[i].Number != i+1 {
				t.Errorf("criterion[%d].Number = %d, want %d", i, got[i].Number, i+1)
			}
			if got[i].Status != w {
				t.Errorf("criterion %d (%s): got %s (%s), want %s", i+1, got[i].Name, got[i].Status, got[i].Detail, w)
			}
		}
	}

	t.Run("all_pass_8cores", func(t *testing.T) {
		got := evaluateCriteria(goodCriteriaInput(8))
		assertStatus(t, got, [6]criterionStatus{
			statusPass, statusPass, statusPass, statusPass, statusPass, statusPass,
		})
		for i := 1; i < 6; i++ {
			if len(got[i].Rounds) == 0 {
				t.Errorf("criterion %d: expected per-round values in JSON Rounds map", i+1)
			}
			for k, vals := range got[i].Rounds {
				if len(vals) != 5 {
					t.Errorf("criterion %d key %q: got %d round values, want 5", i+1, k, len(vals))
				}
			}
		}
	})

	// Criterion 1: mismatch and missing thread count.
	t.Run("c1_mismatch", func(t *testing.T) {
		in := goodCriteriaInput(8)
		in.EqualResults = false
		in.MismatchDetail = "flock hash mismatch"
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusFail, statusPass, statusPass, statusPass, statusPass, statusPass,
		})
	})
	t.Run("c1_missing_thread", func(t *testing.T) {
		in := goodCriteriaInput(8)
		delete(in.ChidoliThreads["triad"], 8)
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusIncomplete, statusPass, statusPass, statusPass, statusPass, statusPass,
		})
	})

	t.Run("four_rounds", func(t *testing.T) {
		in := goodCriteriaInput(8)
		in.Rounds = in.Rounds[:4]
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusIncomplete, statusIncomplete, statusIncomplete, statusIncomplete, statusIncomplete,
		})
	})

	// Criterion 2: just inside and just outside for flock and picture.
	for _, wl := range []string{"flock", "picture"} {
		t.Run("c2_"+wl+"_inside", func(t *testing.T) {
			in := goodCriteriaInput(8)
			for i := range in.Rounds {
				if wl == "flock" {
					in.Rounds[i].Flock.LoopMedianUs = 1000
					in.Rounds[i].Flock.ChidoliFramesUs[1] = makeFrames(200, 1050, 1050, 0)
				} else {
					in.Rounds[i].Picture.LoopMedianUs = 1000
					in.Rounds[i].Picture.ChidoliFramesUs[1] = makeFrames(50, 1050, 1050, 0)
				}
			}
			assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
				statusPass, statusPass, statusPass, statusPass, statusPass, statusPass,
			})
		})
		t.Run("c2_"+wl+"_outside", func(t *testing.T) {
			in := goodCriteriaInput(8)
			for i := range in.Rounds {
				if wl == "flock" {
					in.Rounds[i].Flock.LoopMedianUs = 1000
					in.Rounds[i].Flock.ChidoliFramesUs[1] = makeFrames(200, 1051, 1051, 0)
				} else {
					in.Rounds[i].Picture.LoopMedianUs = 1000
					in.Rounds[i].Picture.ChidoliFramesUs[1] = makeFrames(50, 1051, 1051, 0)
				}
			}
			assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
				statusPass, statusFail, statusPass, statusPass, statusPass, statusPass,
			})
		})
	}

	// Criterion 3: just inside and just outside for each workload (flock, picture, triad) and thread count (4, 8).
	for _, wl := range []string{"flock", "picture", "triad"} {
		for _, w := range []int{4, 8} {
			for _, tc := range []struct {
				label string
				chVal float64
				want  criterionStatus
			}{
				{"inside", 105.0, statusPass},
				{"outside", 105.1, statusFail},
			} {
				name := "c3_" + wl + "_" + strconv.Itoa(w) + "T_" + tc.label
				t.Run(name, func(t *testing.T) {
					in := goodCriteriaInput(8)
					for i := range in.Rounds {
						n := 200
						if w == 4 && wl != "triad" {
							n = 1000
						}
						switch wl {
						case "flock":
							in.Rounds[i].Flock.CCheckedFramesUs[w] = makeFrames(n, 100, 100, 0)
							in.Rounds[i].Flock.ChidoliFramesUs[w] = makeFrames(n, tc.chVal, tc.chVal, 0)
						case "picture":
							in.Rounds[i].Picture.CCheckedFramesUs[w] = makeFrames(n, 100, 100, 0)
							in.Rounds[i].Picture.ChidoliFramesUs[w] = makeFrames(n, tc.chVal, tc.chVal, 0)
						case "triad":
							in.Rounds[i].Triad.CCheckedFramesUs[w] = makeFrames(40, 100, 100, 0)
							in.Rounds[i].Triad.ChidoliFramesUs[w] = makeFrames(40, tc.chVal, tc.chVal, 0)
						}
					}
					assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
						statusPass, statusPass, tc.want, statusPass, statusPass, statusPass,
					})
				})
			}
		}
	}

	// Criterion 4: just inside and just outside for 4T (3.0x) and 8T (5.0x).
	for _, tc := range []struct {
		name string
		w    int
		val  float64
		want criterionStatus
	}{
		{"c4_4T_inside", 4, 300.0, statusPass},  // 900/300 = 3.00x
		{"c4_4T_outside", 4, 301.0, statusFail}, // 900/301 = 2.99x
		{"c4_8T_inside", 8, 180.0, statusPass},  // 900/180 = 5.00x
		{"c4_8T_outside", 8, 181.0, statusFail}, // 900/181 = 4.97x
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := goodCriteriaInput(8)
			for i := range in.Rounds {
				in.Rounds[i].Flock.LoopMedianUs = 900
				in.Rounds[i].Flock.ChidoliFramesUs[1] = makeFrames(200, 900, 900, 0)
				if tc.w == 4 {
					in.Rounds[i].Flock.ChidoliFramesUs[4] = makeFrames(1000, tc.val, tc.val, 0)
					in.Rounds[i].Flock.CCheckedFramesUs[4] = makeFrames(1000, tc.val, tc.val, 0)
				} else {
					in.Rounds[i].Flock.ChidoliFramesUs[8] = makeFrames(200, tc.val, tc.val, 0)
					in.Rounds[i].Flock.CCheckedFramesUs[8] = makeFrames(200, tc.val, tc.val, 0)
				}
			}
			assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
				statusPass, statusPass, statusPass, tc.want, statusPass, statusPass,
			})
		})
	}

	// Criterion 4: 4T speedup compares the same frames (first len(f1) frames of 4T).
	t.Run("c4_4T_first_200_pass", func(t *testing.T) {
		in := goodCriteriaInput(8)
		for i := range in.Rounds {
			in.Rounds[i].Flock.LoopMedianUs = 900
			in.Rounds[i].Flock.ChidoliFramesUs[1] = makeFrames(200, 900, 900, 0)
			// First 200 frames give 900/300 = 3.0x; remaining 800 frames are much slower (600 us).
			f4 := make([]float64, 1000)
			for j := range f4 {
				if j < 200 {
					f4[j] = 300.0
				} else {
					f4[j] = 600.0
				}
			}
			in.Rounds[i].Flock.ChidoliFramesUs[4] = f4
			in.Rounds[i].Flock.CCheckedFramesUs[4] = makeFrames(1000, 600, 600, 0)
		}
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusPass, statusPass, statusPass, statusPass, statusPass,
		})
	})
	t.Run("c4_4T_first_200_fail", func(t *testing.T) {
		in := goodCriteriaInput(8)
		for i := range in.Rounds {
			in.Rounds[i].Flock.LoopMedianUs = 900
			in.Rounds[i].Flock.ChidoliFramesUs[1] = makeFrames(200, 900, 900, 0)
			// First 200 frames give 900/310.345 = 2.90x (fail); remaining 800 frames are much faster (100 us).
			f4 := make([]float64, 1000)
			for j := range f4 {
				if j < 200 {
					f4[j] = 900.0 / 2.9
				} else {
					f4[j] = 100.0
				}
			}
			in.Rounds[i].Flock.ChidoliFramesUs[4] = f4
			in.Rounds[i].Flock.CCheckedFramesUs[4] = makeFrames(1000, 100, 100, 0)
		}
		got := evaluateCriteria(in)
		if got[3].Status != statusFail {
			t.Errorf("c4_4T_first_200_fail: criterion 4 = %s (%s), want fail", got[3].Status, got[3].Detail)
		}
	})
	t.Run("c4_4T_fewer_frames_incomplete", func(t *testing.T) {
		in := goodCriteriaInput(8)
		for i := range in.Rounds {
			in.Rounds[i].Flock.ChidoliFramesUs[1] = makeFrames(200, 900, 900, 0)
			in.Rounds[i].Flock.ChidoliFramesUs[4] = makeFrames(199, 250, 250, 0)
			in.Rounds[i].Flock.CCheckedFramesUs[4] = makeFrames(199, 250, 250, 0)
		}
		got := evaluateCriteria(in)
		if got[3].Status != statusIncomplete {
			t.Errorf("c4_4T_fewer_frames_incomplete: criterion 4 = %s (%s), want incomplete", got[3].Status, got[3].Detail)
		}
	})

	// Criterion 5: just inside and just outside for empty (5.0 us) and idle (50.0 us) at multiple thread counts.
	for _, w := range []int{1, 3, 8} {
		for _, tc := range []struct {
			label string
			em    float64
			id    float64
			want  criterionStatus
		}{
			{"empty_inside", 5.0, 20.0, statusPass},
			{"empty_outside", 5.01, 20.0, statusFail},
			{"idle_inside", 1.0, 50.0, statusPass},
			{"idle_outside", 1.0, 50.1, statusFail},
		} {
			t.Run("c5_"+strconv.Itoa(w)+"T_"+tc.label, func(t *testing.T) {
				in := goodCriteriaInput(8)
				for i := range in.Rounds {
					in.Rounds[i].EmptyMeanUs[w] = tc.em
					in.Rounds[i].EmptyIdleMedianUs[w] = tc.id
				}
				assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
					statusPass, statusPass, statusPass, statusPass, tc.want, statusPass,
				})
			})
		}
	}

	// Criterion 6: just inside (1.250) and just outside (1.251) for flock and picture.
	for _, wl := range []string{"flock", "picture"} {
		for _, tc := range []struct {
			label string
			tail  float64
			want  criterionStatus
		}{
			{"inside", 250.0, statusPass},  // 250/200 = 1.250
			{"outside", 250.2, statusFail}, // 250.2/200 = 1.251
		} {
			t.Run("c6_"+wl+"_"+tc.label, func(t *testing.T) {
				in := goodCriteriaInput(8)
				for i := range in.Rounds {
					if wl == "flock" {
						in.Rounds[i].Flock.ChidoliFramesUs[4] = makeFrames(1000, 200, tc.tail, 11)
						in.Rounds[i].Flock.CCheckedFramesUs[4] = makeFrames(1000, 200, 200, 0)
					} else {
						in.Rounds[i].Picture.ChidoliFramesUs[4] = makeFrames(1000, 200, tc.tail, 11)
						in.Rounds[i].Picture.CCheckedFramesUs[4] = makeFrames(1000, 200, 200, 0)
					}
				}
				assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
					statusPass, statusPass, statusPass, statusPass, statusPass, tc.want,
				})
			})
		}
	}

	// Median of 5 rounds: 2 outside + 3 inside -> pass; 3 outside + 2 inside -> fail.
	t.Run("median_of_5_c2", func(t *testing.T) {
		in := goodCriteriaInput(8)
		in.Rounds[0].Flock.ChidoliFramesUs[1] = makeFrames(200, 1100, 1100, 0)
		in.Rounds[1].Flock.ChidoliFramesUs[1] = makeFrames(200, 1100, 1100, 0)
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusPass, statusPass, statusPass, statusPass, statusPass,
		})
		in.Rounds[2].Flock.ChidoliFramesUs[1] = makeFrames(200, 1100, 1100, 0)
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusFail, statusPass, statusPass, statusPass, statusPass,
		})
	})
	t.Run("median_of_5_c3", func(t *testing.T) {
		in := goodCriteriaInput(8)
		in.Rounds[0].Triad.ChidoliFramesUs[4] = makeFrames(40, 640, 640, 0)
		in.Rounds[1].Triad.ChidoliFramesUs[4] = makeFrames(40, 640, 640, 0)
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusPass, statusPass, statusPass, statusPass, statusPass,
		})
		in.Rounds[2].Triad.ChidoliFramesUs[4] = makeFrames(40, 640, 640, 0)
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusPass, statusFail, statusPass, statusPass, statusPass,
		})
	})
	t.Run("median_of_5_c4", func(t *testing.T) {
		in := goodCriteriaInput(8)
		for _, idx := range []int{0, 1} {
			in.Rounds[idx].Flock.ChidoliFramesUs[4] = makeFrames(1000, 360, 360, 0)
			in.Rounds[idx].Flock.CCheckedFramesUs[4] = makeFrames(1000, 360, 360, 0)
		}
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusPass, statusPass, statusPass, statusPass, statusPass,
		})
		in.Rounds[2].Flock.ChidoliFramesUs[4] = makeFrames(1000, 360, 360, 0)
		in.Rounds[2].Flock.CCheckedFramesUs[4] = makeFrames(1000, 360, 360, 0)
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusPass, statusPass, statusFail, statusPass, statusPass,
		})
	})
	t.Run("median_of_5_c5", func(t *testing.T) {
		in := goodCriteriaInput(8)
		in.Rounds[0].EmptyMeanUs[4] = 9.0
		in.Rounds[1].EmptyMeanUs[4] = 8.0
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusPass, statusPass, statusPass, statusPass, statusPass,
		})
		in.Rounds[2].EmptyMeanUs[4] = 6.0
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusPass, statusPass, statusPass, statusFail, statusPass,
		})
	})
	t.Run("median_of_5_c6", func(t *testing.T) {
		in := goodCriteriaInput(8)
		in.Rounds[0].Picture.ChidoliFramesUs[4] = makeFrames(1000, 150, 200, 11)
		in.Rounds[1].Picture.ChidoliFramesUs[4] = makeFrames(1000, 150, 200, 11)
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusPass, statusPass, statusPass, statusPass, statusPass,
		})
		in.Rounds[2].Picture.ChidoliFramesUs[4] = makeFrames(1000, 150, 200, 11)
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusPass, statusPass, statusPass, statusPass, statusFail,
		})
	})

	// Missing data and too few frames are never "pass".
	t.Run("missing_data", func(t *testing.T) {
		in := goodCriteriaInput(8)
		in.Rounds[0].Flock.LoopMedianUs = 0
		delete(in.Rounds[0].Triad.CCheckedFramesUs, 8)
		delete(in.Rounds[0].Flock.ChidoliFramesUs, 8)
		delete(in.Rounds[0].EmptyMeanUs, 3)
		delete(in.Rounds[0].Picture.ChidoliFramesUs, 4)
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusIncomplete, statusIncomplete, statusIncomplete, statusIncomplete, statusIncomplete,
		})
	})
	t.Run("too_few_frames_c6", func(t *testing.T) {
		in := goodCriteriaInput(8)
		for i := range in.Rounds {
			in.Rounds[i].Flock.ChidoliFramesUs[4] = makeFrames(999, 300, 300, 0)
			in.Rounds[i].Flock.CCheckedFramesUs[4] = makeFrames(999, 295, 295, 0)
		}
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusPass, statusPass, statusPass, statusPass, statusIncomplete,
		})
	})

	// 0, 2, 4, 6, 7, and 8 cores.
	t.Run("0_cores", func(t *testing.T) {
		in := goodCriteriaInput(0)
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusPass, statusIncomplete, statusIncomplete, statusIncomplete, statusIncomplete,
		})
	})
	t.Run("2_cores", func(t *testing.T) {
		in := goodCriteriaInput(2)
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusPass, statusIncomplete, statusIncomplete, statusPass, statusIncomplete,
		})
	})
	for _, cores := range []int{4, 6, 7} {
		t.Run(strconv.Itoa(cores)+"_cores", func(t *testing.T) {
			in := goodCriteriaInput(cores)
			got := evaluateCriteria(in)
			assertStatus(t, got, [6]criterionStatus{
				statusPass, statusPass, statusPass, statusPass, statusPass, statusPass,
			})
			wantDetail := "8T not measured (" + strconv.Itoa(cores) + " cores)"
			if !strings.Contains(got[3].Detail, wantDetail) {
				t.Errorf("%d cores criterion 4 detail = %q, want %q", cores, got[3].Detail, wantDetail)
			}
			if cores >= 5 {
				// Missing 5T in criterion 5 on >= 5 cores -> incomplete.
				delete(in.Rounds[0].EmptyMeanUs, 5)
				got2 := evaluateCriteria(in)
				if got2[4].Status != statusIncomplete {
					t.Errorf("%d cores missing 5T criterion 5 = %s, want incomplete", cores, got2[4].Status)
				}
			}
		})
	}
	t.Run("8_cores_8T_measured", func(t *testing.T) {
		in := goodCriteriaInput(8)
		got := evaluateCriteria(in)
		assertStatus(t, got, [6]criterionStatus{
			statusPass, statusPass, statusPass, statusPass, statusPass, statusPass,
		})
		if strings.Contains(got[3].Detail, "8T not measured") {
			t.Errorf("8 cores criterion 4 detail = %q, should measure 8T", got[3].Detail)
		}
		for i := range in.Rounds {
			in.Rounds[i].Flock.ChidoliFramesUs[8] = makeFrames(200, 220, 220, 0) // 1040/220 = 4.73x < 5.0x
			in.Rounds[i].Flock.CCheckedFramesUs[8] = makeFrames(200, 220, 220, 0)
		}
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusPass, statusPass, statusFail, statusPass, statusPass,
		})
	})

	t.Run("sizes_changed_skips_times", func(t *testing.T) {
		in := goodCriteriaInput(8)
		in.JudgeTimes = false
		got := evaluateCriteria(in)
		assertStatus(t, got, [6]criterionStatus{
			statusPass, statusSkipped, statusSkipped, statusSkipped, statusSkipped, statusSkipped,
		})
		for i := 1; i < 6; i++ {
			if got[i].Detail != "skipped: sizes changed" {
				t.Errorf("criterion %d detail = %q, want 'skipped: sizes changed'", i+1, got[i].Detail)
			}
		}
	})
}

func TestParallelCommonChecksStopWith101(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	if err := extractCCommon(tmpDir); err != nil {
		t.Fatalf("extractCCommon: %v", err)
	}
	harness := `#include "parallel_common.h"

static void noop_job(int64_t k, int64_t start, int64_t len) {
    (void)k; (void)start; (void)len;
}

int main(int argc, char **argv) {
    if (argc < 2) return 2;
    const char *c = argv[1];
    volatile int64_t v = 0;
    if (strcmp(c, "chk_idx_neg") == 0) {
        v = chk_idx(-1, 10);
    } else if (strcmp(c, "chk_idx_oob") == 0) {
        v = chk_idx(10, 10);
    } else if (strcmp(c, "chk_add_i64") == 0) {
        v = chk_add_i64(INT64_MAX, 1);
    } else if (strcmp(c, "chk_sub_i64") == 0) {
        v = chk_sub_i64(INT64_MIN, 1);
    } else if (strcmp(c, "chk_mul_i64") == 0) {
        v = chk_mul_i64(INT64_MAX, 2);
    } else if (strcmp(c, "chk_div_zero") == 0) {
        v = chk_div_i64(10, 0);
    } else if (strcmp(c, "chk_div_min") == 0) {
        v = chk_div_i64(INT64_MIN, -1);
    } else if (strcmp(c, "chk_rem_zero") == 0) {
        v = chk_rem_i64(10, 0);
    } else if (strcmp(c, "chk_rem_min") == 0) {
        v = chk_rem_i64(INT64_MIN, -1);
    } else if (strcmp(c, "chk_f32_nan") == 0) {
        v = chk_f32_to_i64(NAN);
    } else if (strcmp(c, "chk_f32_high") == 0) {
        v = chk_f32_to_i64(9223372036854775808.0f);
    } else if (strcmp(c, "chk_f32_low") == 0) {
        v = chk_f32_to_i64(-1e20f);
    } else if (strcmp(c, "chd_parts_neg_n") == 0) {
        v = chd_parts_check(-1, 4);
    } else if (strcmp(c, "chd_parts_zero_size") == 0) {
        v = chd_parts_check(10, 0);
    } else if (strcmp(c, "chd_check_piece_len") == 0) {
        chd_check_piece_len(9, 10);
    } else if (strcmp(c, "chd_check_elem_len") == 0) {
        chd_check_elem_len(3, 4);
    } else if (strcmp(c, "chd_enter_call") == 0) {
        chd_used = chd_budget;
        chd_enter_call(1);
    } else if (strcmp(c, "chd_check_parallel_stack") == 0) {
        chd_used = CHD_MAIN_BUDGET - CHD_PART_BUDGET + 1;
        chd_check_parallel_stack();
    } else if (strcmp(c, "chd_part_frame_cost") == 0) {
        chd_pool_init(1, 0);
        chd_pool_run(noop_job, 4, 4, 1, CHD_PART_BUDGET + 1);
        chd_pool_destroy();
    } else {
        return 3;
    }
    return (int)(v & 1);
}
`
	srcPath := filepath.Join(tmpDir, "check_stops.c")
	binPath := filepath.Join(tmpDir, "check_stops")
	if err := os.WriteFile(srcPath, []byte(harness), 0o644); err != nil {
		t.Fatal(err)
	}
	cc := benchutil.CCompiler()
	args := append(append([]string(nil), cCompileFlags...), "-Werror", "-o", binPath, srcPath, "-lm")
	if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile check_stops.c: %v\n%s", err, out)
	}

	cases := []string{
		"chk_idx_neg", "chk_idx_oob",
		"chk_add_i64", "chk_sub_i64", "chk_mul_i64",
		"chk_div_zero", "chk_div_min",
		"chk_rem_zero", "chk_rem_min",
		"chk_f32_nan", "chk_f32_high", "chk_f32_low",
		"chd_parts_neg_n", "chd_parts_zero_size",
		"chd_check_piece_len", "chd_check_elem_len",
		"chd_enter_call", "chd_check_parallel_stack", "chd_part_frame_cost",
	}
	for _, tc := range cases {
		t.Run(tc, func(t *testing.T) {
			err := exec.Command(binPath, tc).Run()
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != 101 {
				t.Fatalf("case %s: got err=%v, want exit code 101", tc, err)
			}
		})
	}
}

func TestPhysicalCoresHelpers(t *testing.T) {
	cpuinfo := "processor\t: 0\nphysical id\t: 0\ncore id\t\t: 0\n\nprocessor\t: 1\nphysical id\t: 0\ncore id\t\t: 1\n\nprocessor\t: 2\nphysical id\t: 0\ncore id\t\t: 0"
	if got := physicalCoresFromCPUInfo(cpuinfo); got != 2 {
		t.Errorf("physicalCoresFromCPUInfo = %d, want 2", got)
	}
	if got := physicalCoresFromCPUInfo("processor\t: 0\n"); got != 0 {
		t.Errorf("physicalCoresFromCPUInfo(no ids) = %d, want 0", got)
	}

	tmpDir := t.TempDir()
	var paths []string
	for i, content := range []string{"0,2\n", "1,3\n", "0,2\n", "1,3\n"} {
		p := filepath.Join(tmpDir, "cpu"+strconv.Itoa(i))
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	if got := physicalCoresFromSysfs(paths); got != 2 {
		t.Errorf("physicalCoresFromSysfs = %d, want 2", got)
	}
}

func TestThreadSanitizer(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	cc := benchutil.CCompiler()

	probeSrc := filepath.Join(tmpDir, "tsan_probe.c")
	probeBin := filepath.Join(tmpDir, "tsan_probe")
	if err := os.WriteFile(probeSrc, []byte("int main(void){return 0;}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "-std=c11", "-fsanitize=thread", "-pthread", "-o", probeBin, probeSrc).CombinedOutput(); err != nil {
		t.Skipf("%s does not support -fsanitize=thread: %v (%s)", cc, err, strings.TrimSpace(string(out)))
	}
	if out, err := exec.Command(probeBin).CombinedOutput(); err != nil {
		t.Skipf("ThreadSanitizer binary cannot run in this environment: %v (%s)", err, strings.TrimSpace(string(out)))
	}

	tsanFlags := []string{"-fsanitize=thread", "-g", "-Werror", "-Wpedantic"}
	flockBin, err := buildCProgram(cc, tmpDir, "flock_checked", tsanFlags...)
	if err != nil {
		t.Fatalf("build flock_checked with tsan: %v", err)
	}
	picBin, err := buildCProgram(cc, tmpDir, "picture_checked", tsanFlags...)
	if err != nil {
		t.Fatalf("build picture_checked with tsan: %v", err)
	}
	triadBin, err := buildCProgram(cc, tmpDir, "triad_checked", tsanFlags...)
	if err != nil {
		t.Fatalf("build triad_checked with tsan: %v", err)
	}
	emptyBin, err := buildCProgram(cc, tmpDir, "empty_checked", tsanFlags...)
	if err != nil {
		t.Fatalf("build empty_checked with tsan: %v", err)
	}

	for _, env := range [][]string{nil, {"CHIDOLI_PARTS=reverse"}} {
		if _, err := runCmdWithEnv(time.Minute, env, flockBin, "4", "64", "256", "2", "1", "1"); err != nil {
			t.Fatalf("tsan flock_checked (%v): %v", env, err)
		}
		if _, err := runCmdWithEnv(time.Minute, env, picBin, "4", "8", "32", "32", "2", "1", "1"); err != nil {
			t.Fatalf("tsan picture_checked (%v): %v", env, err)
		}
		if _, err := runCmdWithEnv(time.Minute, env, triadBin, "4", "128", "512", "2", "1", "1"); err != nil {
			t.Fatalf("tsan triad_checked (%v): %v", env, err)
		}
		if _, err := runCmdWithEnv(time.Minute, env, emptyBin, "4", "4", "10", "2", "1000", "1"); err != nil {
			t.Fatalf("tsan empty_checked (%v): %v", env, err)
		}
	}
}

func TestWorktreeDirtyUnknownOnError(t *testing.T) {
	if got := worktreeDirty(t.TempDir()); got != "unknown" {
		t.Fatalf("worktreeDirty(non-git dir) = %q, want %q", got, "unknown")
	}
}

func TestSmallFlagAndSuiteReport(t *testing.T) {
	cfg, err := parseArgs([]string{"-small"})
	if err != nil {
		t.Fatalf("parseArgs(-small): %v", err)
	}
	if !cfg.small || cfg.birds != 256 || cfg.width != 32 || cfg.triadCount != 512 || cfg.rounds != 1 {
		t.Fatalf("unexpected -small config: %+v", cfg)
	}
	rep := suiteReport{
		Date:                  "2027-01-01T00:00:00Z",
		Commit:                "deadbeef",
		Dirty:                 "dirty",
		CCompiler:             "clang",
		CCompilerVersion:      "clang 21",
		CFlags:                append([]string(nil), cCompileFlags...),
		ChidoliCompiler:       "chidoli",
		ChidoliFlags:          []string{"build", "--no-cache"},
		ChidoliEmptyFlags:     []string{"--link", "src/bench_sleep.c"},
		ChidoliCFlags:         []string{"-std=c11", "-O2", "-fwrapv"},
		ChidoliParallelCFlags: []string{"-std=c11", "-O2", "-fwrapv", "-pthread"},
		OS:                    "darwin",
		Arch:                  "arm64",
		System:                "Darwin",
		CPU:                   "TestCPU",
		Cores:                 8,
		HardwareThreads:       8,
		Small:                 true,
		Rounds:                1,
		Seed:                  1,
		Workloads: []workloadRun{
			{Round: 1, Workload: "triad", Variant: "c_checked", Threads: 1, MedianUs: 2000, P99Us: 2100, MaxUs: 2200, BandwidthGBs: 20, Hash: "aaaa", FrameTimesUs: []float64{2000}},
			{Round: 1, Workload: "triad", Variant: "c_checked", Threads: 4, MedianUs: 1000, P99Us: 1100, MaxUs: 1200, BandwidthGBs: 40, Hash: "aaaa", FrameTimesUs: []float64{1000}},
			{Round: 1, Workload: "flock", Variant: "chidoli_parallel", Threads: 1, MedianUs: 900, P99Us: 900, MaxUs: 900, Hash: "bbbb", FrameTimesUs: []float64{900, 900}},
			{Round: 1, Workload: "flock", Variant: "chidoli_parallel", Threads: 4, MedianUs: 300, P99Us: 300, MaxUs: 300, Hash: "cccc", FrameTimesUs: []float64{300, 300, 300, 300}},
		},
		Criteria: evaluateCriteria(criteriaInput{
			JudgeTimes:     false,
			EqualResults:   true,
			ChidoliThreads: allEqualityThreads(),
		}),
	}
	var buf bytes.Buffer
	if err := printSuiteReport(&buf, rep); err != nil {
		t.Fatalf("printSuiteReport: %v", err)
	}
	out := buf.String()
	for _, want := range []string{
		"- Commit: `deadbeef` (dirty (uncommitted changes))",
		"- C compiler:",
		"- Chidoli compiler: `chidoli` (`build --no-cache`; empty statement: `--link src/bench_sleep.c`)",
		"- Chidoli C flags (loop): `-std=c11 -O2 -fwrapv`",
		"- Chidoli C flags (parallel): `-std=c11 -O2 -fwrapv -pthread`",
		"- Cores / hardware threads:",
		"Criteria 2 to 6 count only on the reference machine (D26).",
		"## Point 13 Criteria",
		"| 1 | Equal results across threads and implementations | pass |",
		"| 2 | 1 thread within 1.05x of ordinary loops (flock, picture) | skipped | skipped: sizes changed |",
		"| triad | c_checked | 4 | 1 | 1.0 ms | 2.00x |",
		"| flock | chidoli_parallel | 4 | 4 | 300.0 µs | - |",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("suite report missing %q\n%s", want, out)
		}
	}

	// Verify unknown worktree state is rendered as "unknown" (not "clean").
	rep.Dirty = "unknown"
	buf.Reset()
	if err := printSuiteReport(&buf, rep); err != nil {
		t.Fatalf("printSuiteReport(unknown): %v", err)
	}
	if !strings.Contains(buf.String(), "- Commit: `deadbeef` (unknown)") {
		t.Errorf("expected unknown worktree state in report:\n%s", buf.String())
	}
}

func TestMissingRuns(t *testing.T) {
	t.Parallel()
	var full []workloadRun
	add := func(wl, variant string, threads, frames int) {
		full = append(full, workloadRun{Workload: wl, Variant: variant, Threads: threads, FrameTimesUs: make([]float64, frames)})
	}
	for _, wl := range []string{"flock", "picture", "triad"} {
		add(wl, "chidoli_loop", 1, 2)
		for _, w := range requiredEqualityThreads {
			add(wl, "chidoli_parallel", w, 2)
			add(wl, "c_checked", w, 2)
		}
	}
	if missing := missingRuns(full); len(missing) != 0 {
		t.Fatalf("complete runs: missing %v", missing)
	}
	for i, r := range full {
		rest := append(slices.Clone(full[:i]), full[i+1:]...)
		missing := missingRuns(rest)
		if len(missing) != 1 || !strings.HasPrefix(missing[0], r.Workload+" "+r.Variant) {
			t.Errorf("without %s %s (W=%d): missing %v", r.Workload, r.Variant, r.Threads, missing)
		}
		// Other frames than those of the loops do not show equal results.
		if r.Variant == "chidoli_parallel" {
			other := append(slices.Clone(rest), workloadRun{Workload: r.Workload, Variant: r.Variant, Threads: r.Threads, FrameTimesUs: make([]float64, 3)})
			if missing := missingRuns(other); len(missing) != 1 {
				t.Errorf("%s (W=%d) with other frames: missing %v", r.Workload, r.Threads, missing)
			}
		}
	}
}

// 39.8: a program has at most 64 threads, also with more cores.
func TestThreadCountsWithManyCores(t *testing.T) {
	t.Parallel()
	if got, want := suiteThreadCounts(96, false), []int{1, 2, 3, 4, 8, 64}; !slices.Equal(got, want) {
		t.Errorf("suiteThreadCounts(96) = %v, want %v", got, want)
	}
	if got := emptyThreadCounts(96, false); len(got) != 64 || got[63] != 64 {
		t.Errorf("emptyThreadCounts(96) = %v, want 1 to 64", got)
	}
}

func TestCaptureCFlagsWithoutCompilerCall(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	fake := filepath.Join(dir, "chidoli")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := buildChiProgramCaptureCFlags(fake, "cc", dir, "a.chi", "a"); err == nil {
		t.Error("a build that never calls the C compiler gives no error")
	}
}
