package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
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
