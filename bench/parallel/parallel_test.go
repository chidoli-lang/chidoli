package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chidoli-lang/chidoli/bench/benchutil"
)

func TestFlockSmallReproducible(t *testing.T) {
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
	if err := checkResults(runs); err != nil {
		t.Fatalf("checkResults: %v", err)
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
	if err := checkResults(append(runs, rNoSpin)); err != nil {
		t.Fatalf("checkResults with spin=0: %v", err)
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

func TestParseArgsBirdsLimit(t *testing.T) {
	if _, err := parseArgs([]string{"-birds", "1000000"}); err != nil {
		t.Fatalf("parseArgs(-birds 1000000): unexpected error %v", err)
	}
	if _, err := parseArgs([]string{"-birds", "1000001"}); err == nil {
		t.Fatalf("parseArgs(-birds 1000001): expected error, got nil")
	}
}

func TestCheckResultsDetectsMismatch(t *testing.T) {
	base := []runResult{
		{Threads: 1, PartSize: 64, BirdHash: "aaaa", SumBits: "1111"},
		{Threads: 2, PartSize: 64, BirdHash: "aaaa", SumBits: "1111"},
		{Threads: 2, PartSize: 256, BirdHash: "aaaa", SumBits: "2222"},
	}
	if err := checkResults(base); err != nil {
		t.Fatalf("expected valid results, got %v", err)
	}

	badBird := []runResult{
		{Threads: 1, PartSize: 64, BirdHash: "aaaa", SumBits: "1111"},
		{Threads: 2, PartSize: 256, BirdHash: "bbbb", SumBits: "2222"},
	}
	if err := checkResults(badBird); !errors.Is(err, errMismatch) {
		t.Fatalf("bird mismatch: got %v, want errMismatch", err)
	}

	badSum := []runResult{
		{Threads: 1, PartSize: 64, BirdHash: "aaaa", SumBits: "1111"},
		{Threads: 2, PartSize: 64, BirdHash: "aaaa", SumBits: "2222"},
	}
	if err := checkResults(badSum); !errors.Is(err, errMismatch) {
		t.Fatalf("sum mismatch: got %v, want errMismatch", err)
	}
}

func TestReportAndJSON(t *testing.T) {
	cfg := config{
		birds:      400,
		frames:     4,
		spin:       1,
		emptyIters: 20,
		idleIters:  2,
		seed:       1,
		timeout:    time.Minute,
	}
	rep, err := execute(cfg, []int{1, 2, 3}, []int{64, 200})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}

	jsonPath := filepath.Join(t.TempDir(), "frames.json")
	if err := writeJSON(jsonPath, rep); err != nil {
		t.Fatalf("writeJSON: %v", err)
	}
	raw, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatalf("read JSON: %v", err)
	}
	var decoded reportData
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal JSON: %v", err)
	}
	if decoded.Commit == "" || decoded.Compiler == "" || len(decoded.Flags) == 0 || decoded.HardwareThreads < 1 {
		t.Fatalf("missing metadata in JSON: %+v", decoded)
	}
	if decoded.Spin != cfg.spin || decoded.EmptyIters != cfg.emptyIters || decoded.IdleIters != cfg.idleIters {
		t.Fatalf("JSON workload settings = (spin=%d, empty=%d, idle=%d), want (%d, %d, %d)",
			decoded.Spin, decoded.EmptyIters, decoded.IdleIters, cfg.spin, cfg.emptyIters, cfg.idleIters)
	}
	if len(decoded.Runs) != len(rep.Runs) {
		t.Fatalf("JSON runs = %d, want %d", len(decoded.Runs), len(rep.Runs))
	}
	for _, r := range decoded.Runs {
		if len(r.FrameTimesUs) != cfg.frames {
			t.Fatalf("JSON run W=%d size=%d has %d frame times, want %d",
				r.Threads, r.PartSize, len(r.FrameTimesUs), cfg.frames)
		}
		if r.Threads == 1 && r.WorkerParts != 0 {
			t.Fatalf("JSON run W=1 size=%d has worker_parts=%d, want 0", r.PartSize, r.WorkerParts)
		}
	}

	var buf bytes.Buffer
	if err := printReport(&buf, rep); err != nil {
		t.Fatalf("printReport: %v", err)
	}
	out := buf.String()
	for _, want := range []string{
		"- Commit:",
		"- Compiler:",
		"- Flags:",
		"- System:",
		"- Cores / hardware threads:",
		"spin 1, empty 20, idle 2",
		"| Threads | Median frame | Speed-up | 99% of frames within | Empty statement | The same after 2 ms idle |",
		"Speed-up is relative to 1 thread with part size 1024.",
		"Empty statement is a mean; after-2-ms-idle is a median.",
		"Force sum is compared across thread counts at part size 1024 only.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q\n%s", want, out)
		}
	}
}

func TestParseArgsInt32Bounds(t *testing.T) {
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

func TestFlockCLIValidationAndLargePartSize(t *testing.T) {
	tmpDir := t.TempDir()
	bin, err := buildFlock(benchutil.CCompiler(), tmpDir, "-Werror", "-Wpedantic")
	if err != nil {
		t.Fatalf("buildFlock: %v", err)
	}

	// Overflowing 32-bit values and trailing garbage must be rejected in C.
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

	// part_size = INT64_MAX must not overflow parts calculation and must match part_size = num_birds.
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

	// Small sizes matching -small.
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

	// 1. Flock: interp (in order + reverse), loop, checked C (1..4T), unchecked C (1..4T).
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

	// 2. Picture: interp (in order + reverse), loop, checked C (1..4T).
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
	})

	// 3. Triad: interp (in order + reverse), loop, checked C (1..4T).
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

	// 4. Empty: interp (in order + reverse) and checked C (1..4T).
	t.Run("empty", func(t *testing.T) {
		if _, _, err := parseEmptyOutput(
			runInterp("empty.chi", "empty.chi", emptyOverrides, nil), emptyIters, idleIters, 4); err != nil {
			t.Fatalf("parse empty.chi: %v", err)
		}
		if _, _, err := parseEmptyOutput(
			runInterp("empty.chi", "empty_rev.chi", emptyOverrides, []string{"CHIDOLI_PARTS=reverse"}), emptyIters, idleIters, 4); err != nil {
			t.Fatalf("parse empty.chi reverse: %v", err)
		}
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

func TestCriteriaEvaluation(t *testing.T) {
	good := func() criteriaInput {
		return criteriaInput{
			Small:                    false,
			ChidoliParallelAvailable: true,
			Cores:                    8,
			EqualResults:             true,
			Flock: workloadTimings{
				LoopMedianUs: 1000,
				ChidoliFramesUs: map[int][]float64{
					1: makeFrames(1000, 1040, 1040, 0),
					4: makeFrames(1000, 300, 375, 11), // 990th = 375, 500th = 300 -> 1.25x; speedup = 1040/300 = 3.47x
					8: makeFrames(1000, 180, 180, 0),  // speedup = 1040/180 = 5.78x
				},
				CCheckedFramesUs: map[int][]float64{
					4: makeFrames(1000, 290, 290, 0), // 300/290 = 1.034x
					8: makeFrames(1000, 175, 175, 0), // 180/175 = 1.029x
				},
			},
			Picture: workloadTimings{
				LoopMedianUs: 500,
				ChidoliFramesUs: map[int][]float64{
					1: makeFrames(1000, 525, 525, 0), // 525/500 = 1.05x
					4: makeFrames(1000, 150, 187.5, 11),
					8: makeFrames(1000, 80, 80, 0),
				},
				CCheckedFramesUs: map[int][]float64{
					4: makeFrames(1000, 145, 145, 0),
					8: makeFrames(1000, 78, 78, 0),
				},
			},
			Triad: workloadTimings{
				LoopMedianUs: 2000,
				ChidoliFramesUs: map[int][]float64{
					4: makeFrames(1000, 600, 600, 0),
					8: makeFrames(1000, 420, 420, 0),
				},
				CCheckedFramesUs: map[int][]float64{
					4: makeFrames(1000, 580, 580, 0),
					8: makeFrames(1000, 400, 400, 0), // 420/400 = 1.05x
				},
			},
			EmptyMeanUs:       map[int]float64{1: 0.1, 2: 0.5, 4: 1.5, 8: 5.0, 16: 99.0},
			EmptyIdleMedianUs: map[int]float64{1: 0.5, 2: 15.0, 4: 25.0, 8: 50.0, 16: 999.0},
		}
	}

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

	t.Run("all_pass", func(t *testing.T) {
		assertStatus(t, evaluateCriteria(good()), [6]criterionStatus{
			statusPass, statusPass, statusPass, statusPass, statusPass, statusPass,
		})
	})

	t.Run("criterion1_fail", func(t *testing.T) {
		in := good()
		in.EqualResults = false
		in.MismatchDetail = "flock hash mismatch"
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusFail, statusPass, statusPass, statusPass, statusPass, statusPass,
		})
	})

	t.Run("criterion2_fail", func(t *testing.T) {
		in := good()
		in.Picture.ChidoliFramesUs[1] = makeFrames(1000, 526, 526, 0) // 1.052x
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusFail, statusPass, statusPass, statusPass, statusPass,
		})
	})

	t.Run("criterion3_fail", func(t *testing.T) {
		in := good()
		in.Triad.ChidoliFramesUs[8] = makeFrames(1000, 421, 421, 0) // 1.0525x
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusPass, statusFail, statusPass, statusPass, statusPass,
		})
	})

	t.Run("criterion4_fail_8t", func(t *testing.T) {
		in := good()
		in.Flock.ChidoliFramesUs[8] = makeFrames(1000, 210, 210, 0) // 1040/210 = 4.95x < 5.0
		in.Flock.CCheckedFramesUs[8] = makeFrames(1000, 205, 205, 0)
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusPass, statusPass, statusFail, statusPass, statusPass,
		})
	})

	t.Run("criterion5_fail_idle", func(t *testing.T) {
		in := good()
		in.EmptyIdleMedianUs[4] = 50.1
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusPass, statusPass, statusPass, statusFail, statusPass,
		})
	})

	t.Run("criterion6_fail_tail", func(t *testing.T) {
		in := good()
		// 990th of 1000 frames is 376 vs 500th 300 -> 1.253x > 1.25
		in.Flock.ChidoliFramesUs[4] = makeFrames(1000, 300, 376, 11)
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusPass, statusPass, statusPass, statusPass, statusFail,
		})
	})

	t.Run("small_skips_times", func(t *testing.T) {
		in := good()
		in.Small = true
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusSkipped, statusSkipped, statusSkipped, statusSkipped, statusSkipped,
		})
	})

	t.Run("no_compiler_parallel_skips_times", func(t *testing.T) {
		in := good()
		in.ChidoliParallelAvailable = false
		assertStatus(t, evaluateCriteria(in), [6]criterionStatus{
			statusPass, statusSkipped, statusSkipped, statusSkipped, statusSkipped, statusSkipped,
		})
	})
}

func TestThreadSanitizer(t *testing.T) {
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

func TestSmallFlagAndSuiteReport(t *testing.T) {
	cfg, err := parseArgs([]string{"-small"})
	if err != nil {
		t.Fatalf("parseArgs(-small): %v", err)
	}
	if !cfg.small || cfg.birds != 256 || cfg.width != 32 || cfg.triadCount != 512 {
		t.Fatalf("unexpected -small config: %+v", cfg)
	}
	rep := suiteReport{
		Date:                  "2027-01-01T00:00:00Z",
		Commit:                "deadbeef",
		CCompiler:             "clang",
		CCompilerVersion:      "clang 21",
		CFlags:                []string{"-std=c11"},
		ChidoliCompiler:       "chidoli",
		ChidoliFlags:          []string{"build", "--no-cache"},
		ChidoliParallelStatus: "Chidoli parallel side skipped: compiler does not translate parallel yet.",
		OS:                    "darwin",
		Arch:                  "arm64",
		System:                "Darwin",
		CPU:                   "TestCPU",
		Cores:                 8,
		HardwareThreads:       8,
		Small:                 true,
		Seed:                  1,
		Criteria:              evaluateCriteria(criteriaInput{Small: true, EqualResults: true}),
	}
	var buf bytes.Buffer
	if err := printSuiteReport(&buf, rep); err != nil {
		t.Fatalf("printSuiteReport: %v", err)
	}
	out := buf.String()
	for _, want := range []string{
		"- Commit:",
		"- C compiler:",
		"- Chidoli compiler:",
		"- Chidoli parallel:",
		"- Cores / hardware threads:",
		"## Point 13 Criteria",
		"| 1 | Equal results across threads and implementations | pass |",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("suite report missing %q\n%s", want, out)
		}
	}
}
