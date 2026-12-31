package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/bench/benchutil"
)

func TestFlockSmallReproducible(t *testing.T) {
	tmpDir := t.TempDir()
	bin, err := buildFlock(benchutil.CCompiler(), tmpDir)
	if err != nil {
		t.Fatalf("buildFlock: %v", err)
	}

	cfg := config{
		birds:      500,
		frames:     5,
		spin:       1,
		emptyIters: 50,
		idleIters:  2,
		seed:       1,
	}
	partSizes := []int{16, 64, 250}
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
			runs = append(runs, r)
		}
	}
	if err := checkResults(runs); err != nil {
		t.Fatalf("checkResults: %v", err)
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
	if len(decoded.Runs) != len(rep.Runs) {
		t.Fatalf("JSON runs = %d, want %d", len(decoded.Runs), len(rep.Runs))
	}
	for _, r := range decoded.Runs {
		if len(r.FrameTimesUs) != cfg.frames {
			t.Fatalf("JSON run W=%d size=%d has %d frame times, want %d",
				r.Threads, r.PartSize, len(r.FrameTimesUs), cfg.frames)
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
		"| Threads | Median frame | Speed-up | 99% of frames within | Empty statement | The same after 2 ms idle |",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report missing %q\n%s", want, out)
		}
	}
}
