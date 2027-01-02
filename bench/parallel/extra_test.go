package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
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

func TestP999ExactIndices(t *testing.T) {
	t.Parallel()
	cases := []struct {
		n    int
		want float64 // 1-based rank ceil(0.999 * n) when values are 1..n
	}{
		{1, 1},
		{999, 999},
		{1000, 999},
		{1001, 1000},
		{10000, 9990},
	}
	for _, tc := range cases {
		vals := make([]float64, tc.n)
		// Fill in reverse order so sorting is also tested.
		for i := 0; i < tc.n; i++ {
			vals[i] = float64(tc.n - i)
		}
		got := p999(vals)
		if got != tc.want {
			t.Errorf("p999(n=%d) = %v, want %v", tc.n, got, tc.want)
		}
		// Ensure input slice was not mutated.
		if vals[0] != float64(tc.n) {
			t.Errorf("p999(n=%d) mutated input slice", tc.n)
		}
	}
}

func TestMaxWithFrame(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		vals      []float64
		wantMax   float64
		wantFrame int
	}{
		{"single", []float64{42.5}, 42.5, 1},
		{"distinct", []float64{10, 50, 30, 20}, 50, 2},
		{"last", []float64{1, 2, 3, 9.5}, 9.5, 4},
		{"tie_first_wins", []float64{5, 25, 10, 25, 25}, 25, 2},
		{"all_equal", []float64{7, 7, 7}, 7, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotMax, gotFrame := maxWithFrame(tc.vals)
			if gotMax != tc.wantMax || gotFrame != tc.wantFrame {
				t.Fatalf("maxWithFrame(%v) = (%v, %d), want (%v, %d)", tc.vals, gotMax, gotFrame, tc.wantMax, tc.wantFrame)
			}
		})
	}
}

func TestBucketLongMinutes(t *testing.T) {
	t.Parallel()
	// Minute = 100 us.
	// Frame 1: 40 (starts 0 -> min 1)
	// Frame 2: 60 (starts 40 -> min 1; ends at 100 exact border!)
	// Frame 3: 50 (starts 100 exact border -> min 2!)
	// Frame 4: 50 (starts 150 -> min 2; ends at 200)
	// Frame 5: 30 (starts 200 -> incomplete rest; total = 230 -> 2 complete minutes)
	// Frame 6: 30 (starts 230 -> incomplete rest; total = 260)
	times := []float64{40, 60, 50, 50, 30, 30}
	samples := []longSample{
		{ElapsedNs: 50_000, EndNs: 51_000, VSZKB: 2200, RSSKB: 400, ClockMaxKHz: 900},
		{ElapsedNs: 80_000, EndNs: 81_000, VSZKB: 2100, RSSKB: 550, ClockMaxKHz: 800},
		{ElapsedNs: 120_000, EndNs: 121_000, VSZKB: 2300, RSSKB: 600, ClockMaxKHz: 500},
		{ElapsedNs: 180_000, EndNs: 181_000, VSZKB: 2400, RSSKB: 700, ClockMaxKHz: 700},
		{ElapsedNs: 190_000, Failed: true, Error: "no figures"},
	}
	mins, inc := bucketLongMinutes(times, 100*time.Microsecond, samples)
	if len(mins) != 2 {
		t.Fatalf("got %d complete minutes, want 2", len(mins))
	}
	if mins[0].Minute != 1 || mins[0].Frames != 2 || mins[0].MedianUs != 50 || mins[0].P999Us != 60 || mins[0].MaxUs != 60 || mins[0].MaxFrame != 2 || mins[0].RSSMaxKB != 550 {
		t.Errorf("minute 1 = %+v, want Minute=1 Frames=2 Median=50 P999=60 Max=60 MaxFrame=2 RSSMax=550", mins[0])
	}
	// Frame 3 and 4 are tied at 50; first frame in minute 2 is global frame 3.
	if mins[1].Minute != 2 || mins[1].Frames != 2 || mins[1].MedianUs != 50 || mins[1].P999Us != 50 || mins[1].MaxUs != 50 || mins[1].MaxFrame != 3 || mins[1].RSSMaxKB != 700 {
		t.Errorf("minute 2 = %+v, want Minute=2 Frames=2 Median=50 P999=50 Max=50 MaxFrame=3 RSSMax=700", mins[1])
	}
	if mins[0].VSZMaxKB != 2200 || mins[1].VSZMaxKB != 2400 {
		t.Errorf("reserved %d and %d KiB, want 2200 and 2400", mins[0].VSZMaxKB, mins[1].VSZMaxKB)
	}
	if mins[0].ClockMaxKHz != 900 || mins[1].ClockMaxKHz != 700 {
		t.Errorf("clocks %d and %d kHz, want 900 and 700", mins[0].ClockMaxKHz, mins[1].ClockMaxKHz)
	}
	if inc == nil {
		t.Fatalf("expected incomplete rest, got nil")
	}
	if inc.Minute != 0 || inc.Frames != 2 || inc.MedianUs != 30 || inc.P999Us != 30 || inc.MaxUs != 30 || inc.MaxFrame != 5 {
		t.Errorf("incomplete = %+v, want Minute=0 Frames=2 Median=30 P999=30 Max=30 MaxFrame=5", *inc)
	}

	// Exact multiple of minute duration -> no incomplete rest.
	mins2, inc2 := bucketLongMinutes([]float64{50, 50, 100}, 100*time.Microsecond, nil)
	if len(mins2) != 2 || inc2 != nil {
		t.Fatalf("exact multiple: got %d minutes and inc=%v, want 2 and nil", len(mins2), inc2)
	}
}

func TestCheckMemGrowth(t *testing.T) {
	t.Parallel()
	minDur := 60 * time.Second
	totDur := 180 * time.Second
	s := func(sec int, vsz int64) longSample {
		ns := int64(sec) * int64(time.Second)
		return longSample{ElapsedNs: ns, EndNs: ns + 1000, VSZKB: vsz, RSSKB: 100}
	}

	t.Run("no_growth", func(t *testing.T) {
		g := checkMemGrowth([]longSample{s(10, 100), s(60, 200), s(90, 200), s(120, 180)}, minDur, totDur)
		if !g.Checked || g.Grew || g.FirstAfterMinVSZKB != 200 || g.MaxLaterVSZKB != 200 || g.GrowthKB != 0 {
			t.Fatalf("got %+v, want Checked=true Grew=false First=200 MaxLater=200 Growth=0", g)
		}
	})

	t.Run("growth_only_in_first_minute", func(t *testing.T) {
		g := checkMemGrowth([]longSample{s(10, 100), s(30, 300), s(59, 500), s(60, 500), s(100, 500), s(150, 500)}, minDur, totDur)
		if !g.Checked || g.Grew || g.FirstAfterMinVSZKB != 500 || g.MaxLaterVSZKB != 500 {
			t.Fatalf("got %+v, want no growth after first minute", g)
		}
	})

	t.Run("growth_after_first_minute", func(t *testing.T) {
		g := checkMemGrowth([]longSample{s(20, 100), s(65, 200), s(100, 264), s(140, 240)}, minDur, totDur)
		if !g.Checked || !g.Grew || g.FirstAfterMinVSZKB != 200 || g.MaxLaterVSZKB != 264 || g.GrowthKB != 64 {
			t.Fatalf("got %+v, want Checked=true Grew=true First=200 MaxLater=264 Growth=64", g)
		}
		if !strings.Contains(g.Detail, "64 KiB") {
			t.Errorf("detail %q does not mention growth amount", g.Detail)
		}
	})

	t.Run("growth_only_while_printing", func(t *testing.T) {
		// Samples at 180s and 190s are at/after totalFrameDur (printing phase) and must be ignored.
		g := checkMemGrowth([]longSample{s(60, 200), s(120, 200), s(180, 999), s(190, 2000)}, minDur, totDur)
		if !g.Checked || g.Grew || g.FirstAfterMinVSZKB != 200 || g.MaxLaterVSZKB != 200 {
			t.Fatalf("got %+v, want printing-phase growth ignored", g)
		}
	})

	t.Run("read_until_printing_began", func(t *testing.T) {
		late := s(179, 999)
		late.EndNs = int64(181 * time.Second)
		g := checkMemGrowth([]longSample{s(60, 200), s(120, 200), late}, minDur, totDur)
		if !g.Checked || g.Grew || g.MaxLaterVSZKB != 200 {
			t.Fatalf("got %+v, want a sample that ended while printing ignored", g)
		}
	})

	t.Run("too_few_samples", func(t *testing.T) {
		// Only 1 valid sample after first minute before totalFrameDur (one failed, one while printing).
		samples := []longSample{
			s(30, 100),
			s(70, 200),
			{ElapsedNs: int64(100 * time.Second), Failed: true, Error: "no figures"},
			s(185, 200),
		}
		g := checkMemGrowth(samples, minDur, totDur)
		if g.Checked || g.Grew {
			t.Fatalf("got %+v, want Checked=false", g)
		}
		if !strings.Contains(g.Detail, "not checked") {
			t.Errorf("detail %q does not say growth was not checked", g.Detail)
		}
	})
}

func TestExtraFlagsRefusedCombinations(t *testing.T) {
	t.Parallel()
	bad := [][]string{
		{"-measure", "bogus"},
		{"-threads", "1,4"},
		{"-minutes", "10"},
		{"-sides", "c"},
		{"-measure", "delays", "-sides", ""},
		{"-measure", "delays", "-sides", "c,c"},
		{"-measure", "delays", "-sides", "c,other"},
		{"-measure", "long", "-minutes", "1441"},
		{"-measure", "delays", "-minutes", "10"},
		{"-measure", "load", "-minutes", "10"},
		{"-measure", "delays", "-rounds", "2"},
		{"-measure", "delays", "-frames", "100"},
		{"-measure", "delays", "-width", "64"},
		{"-measure", "delays", "-height", "64"},
		{"-measure", "delays", "-part-rows", "8"},
		{"-measure", "delays", "-picture-frames", "10"},
		{"-measure", "delays", "-triad-count", "100"},
		{"-measure", "delays", "-triad-part", "16"},
		{"-measure", "delays", "-triad-frames", "10"},
		{"-measure", "delays", "-empty", "10"},
		{"-measure", "delays", "-idle", "10"},
		{"-measure", "load", "-frames", "50"},
		{"-measure", "long", "-rounds", "1"},
		{"-measure", "long", "-minutes", "0"},
		{"-measure", "long", "-minutes", "-5"},
		{"-measure", "delays", "-threads", ""},
		{"-measure", "delays", "-threads", "0"},
		{"-measure", "delays", "-threads", "65"},
		{"-measure", "delays", "-threads", "1,"},
		{"-measure", "delays", "-threads", "1,abc"},
	}
	for _, args := range bad {
		if _, err := parseArgs(args); err == nil {
			t.Errorf("parseArgs(%v) succeeded, want usage error", args)
		}
	}

	// Valid combinations.
	cfg, err := parseArgs([]string{"-measure", "long", "-threads", "4,1,4", "-minutes", "15", "-birds", "500", "-seed", "7", "-sides", "chidoli,c"})
	if err != nil {
		t.Fatalf("parseArgs valid long: %v", err)
	}
	if cfg.measure != "long" || !slices.Equal(cfg.threads, []int{1, 4}) || cfg.minutes != 15 || !slices.Equal(cfg.sides, []string{"chidoli_parallel", "c_checked"}) || cfg.birds != 500 || cfg.seed != 7 {
		t.Fatalf("unexpected parsed config: %+v", cfg)
	}

	// Default thread resolution.
	th, err := resolveExtraThreads(nil, 8, false)
	if err != nil || !slices.Equal(th, []int{1, 4, 8}) {
		t.Fatalf("resolveExtraThreads(8) = %v, %v; want [1 4 8]", th, err)
	}
	th, err = resolveExtraThreads(nil, 4, false)
	if err != nil || !slices.Equal(th, []int{1, 4}) {
		t.Fatalf("resolveExtraThreads(4) = %v, %v; want [1 4]", th, err)
	}
	th, err = resolveExtraThreads(nil, 2, false)
	if err != nil || !slices.Equal(th, []int{1, 2, 4}) {
		t.Fatalf("resolveExtraThreads(2) = %v, %v; want [1 2 4]", th, err)
	}
	th, err = resolveExtraThreads(nil, 128, false)
	if err != nil || !slices.Equal(th, []int{1, 4, 64}) {
		t.Fatalf("resolveExtraThreads(128) = %v, %v; want [1 4 64]", th, err)
	}
	if _, err := resolveExtraThreads(nil, 0, false); err == nil {
		t.Errorf("resolveExtraThreads(0, small=false) succeeded, want error")
	}
}

func TestCheckExtraResultsMismatch(t *testing.T) {
	t.Parallel()
	okEntries := []extraResultEntry{
		{Label: "c@1T", Frames: 50, Hash: "aaaa", SumBits: "1111"},
		{Label: "chi@1T", Frames: 50, Hash: "aaaa", SumBits: "1111"},
		{Label: "c@4T", Frames: 50, Hash: "aaaa", SumBits: "1111"},
		{Label: "chi@4T", Frames: 100, Hash: "bbbb", SumBits: "2222"},
		{Label: "c@4T", Frames: 100, Hash: "bbbb", SumBits: "2222"},
	}
	if err := checkExtraResults(okEntries); err != nil {
		t.Fatalf("checkExtraResults(matching): %v", err)
	}

	hashMismatch := []extraResultEntry{
		{Label: "c@1T", Frames: 50, Hash: "aaaa", SumBits: "1111"},
		{Label: "chi@1T", Frames: 50, Hash: "bbbb", SumBits: "1111"},
	}
	if err := checkExtraResults(hashMismatch); !errors.Is(err, errMismatch) {
		t.Fatalf("hash mismatch: got %v, want errMismatch", err)
	}

	sumMismatch := []extraResultEntry{
		{Label: "c@1T", Frames: 50, Hash: "aaaa", SumBits: "1111"},
		{Label: "chi@4T", Frames: 50, Hash: "aaaa", SumBits: "2222"},
	}
	if err := checkExtraResults(sumMismatch); !errors.Is(err, errMismatch) {
		t.Fatalf("sum mismatch: got %v, want errMismatch", err)
	}
}

func TestMemoryLoadProgram(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	bin, err := buildCProgram(benchutil.CCompiler(), tmpDir, "memory_load", "-Werror", "-Wpedantic")
	if err != nil {
		t.Fatalf("build memory_load.c: %v", err)
	}

	cmd := exec.Command(bin, strconv.Itoa(1<<20))
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start memory_load: %v", err)
	}
	sc := bufio.NewScanner(stdout)
	if !sc.Scan() || strings.TrimSpace(sc.Text()) != "ready" {
		_ = cmd.Process.Kill()
		t.Fatalf("expected 'ready', got %q (stderr: %s)", sc.Text(), stderr.String())
	}
	time.Sleep(20 * time.Millisecond)
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if !sc.Scan() {
		t.Fatalf("expected stats line after stdin EOF (stderr: %s)", stderr.String())
	}
	statsLine := strings.TrimSpace(sc.Text())
	if err := cmd.Wait(); err != nil {
		t.Fatalf("memory_load exited with %v (stderr: %s)", err, stderr.String())
	}
	fields := strings.Fields(statsLine)
	if len(fields) != 2 {
		t.Fatalf("stats line %q: got %d fields, want 2", statsLine, len(fields))
	}
	moved, err := strconv.ParseUint(fields[0], 10, 64)
	if err != nil || moved == 0 {
		t.Fatalf("invalid bytes moved %q (err=%v)", fields[0], err)
	}
	ns, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || ns <= 0 {
		t.Fatalf("invalid elapsed ns %q (err=%v)", fields[1], err)
	}
}

// Not parallel: on Linux a script cannot be started while a process that
// another test forked still has it open for writing.
func TestMemoryLoadEarlyExitFails(t *testing.T) {
	tmpDir := t.TempDir()
	early := filepath.Join(tmpDir, "early.sh")
	// Ends at once, without a result: an error whether that is seen at once or
	// only after the end of the input.
	if err := os.WriteFile(early, []byte("#!/bin/sh\necho ready\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, _, _, err := runMemoryLoad(early, 1024, func() (string, error) { return "ok", nil })
	if err == nil || !strings.Contains(err.Error(), "ended early") {
		t.Fatalf("load without a result: got %v, want an error that it ended early", err)
	}

	// Ends at once with a result that looks right: only the time of its end
	// shows that the flock ran without a load. The file appears right before.
	gone := filepath.Join(tmpDir, "gone")
	script := "#!/bin/sh\necho ready\necho 5 5\n: > '" + gone + "'\n"
	if err := os.WriteFile(early, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	_, _, _, err = runMemoryLoad(early, 1024, func() (string, error) {
		for i := 0; i < 1000; i++ {
			if _, err := os.Stat(gone); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(time.Second) // for the shell to end and be waited for
		return "ok", nil
	})
	if err == nil || !strings.Contains(err.Error(), "ended early") {
		t.Fatalf("load that ended before the flock: got %v, want an error that it ended early", err)
	}
}

func TestLongFailedSamplesCounted(t *testing.T) {
	t.Parallel()
	opts := extraOpts{
		sampleInterval: 15 * time.Millisecond,
		sampleMem:      func(int) (int64, int64, error) { return 0, 0, errors.New("unavailable") },
		sampleClock:    func() (int64, int64, bool) { return 0, 0, false },
	}
	_, samples, failed, clkAvail, err := runLongProcess(context.Background(), 30*time.Second, nil, "sh", []string{"-c", "sleep 0.5"}, opts)
	if err != nil {
		t.Fatalf("runLongProcess: %v", err)
	}
	if failed == 0 || failed != len(samples) {
		t.Fatalf("failed=%d len(samples)=%d, want failed == len(samples) > 0", failed, len(samples))
	}
	if clkAvail {
		t.Errorf("clockAvail = true, want false")
	}
}

func TestFullSizes(t *testing.T) {
	t.Parallel()
	o := defaultExtraOpts(false)
	if o.minuteDur != time.Minute || o.sampleInterval != 10*time.Second || o.calibFrames != 200 ||
		o.delaysFrames != 10000 || o.loadFrames != 1000 || o.loadArrayBytes != 256*1024*1024 || o.frameMargin != 1.25 {
		t.Fatalf("unexpected full sizes: %+v", o)
	}
	cfg, err := parseArgs([]string{"-measure", "long"})
	if err != nil || cfg.minutes != 30 || cfg.birds != 100000 || cfg.flockPart != 1024 {
		t.Fatalf("parseArgs(-measure long) = %+v, %v", cfg, err)
	}
}

func TestMemorySampleProgram(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	bin, err := buildCProgram(benchutil.CCompiler(), dir, "memory_sample", "-Werror", "-Wpedantic")
	if err != nil {
		t.Fatalf("build memory_sample.c: %v", err)
	}
	sample := memSampler(bin)

	// A program that reserves and touches 64 MiB more must show that much more.
	src := filepath.Join(dir, "hold.c")
	if err := os.WriteFile(src, []byte(`#include <stdio.h>
#include <stdlib.h>
#include <string.h>
int main(void) {
    size_t n = 64u << 20;
    puts("before"); fflush(stdout); getchar();
    volatile char *p = malloc(n);
    if (p == NULL) return 1;
    for (size_t i = 0; i < n; i += 1024) p[i] = 1;
    puts("after"); fflush(stdout); getchar();
    return p[n - 1024] - 1;
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	hold := filepath.Join(dir, "hold")
	if out, err := exec.Command(benchutil.CCompiler(), "-O1", "-o", hold, src).CombinedOutput(); err != nil {
		t.Fatalf("build hold.c: %v\n%s", err, out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, hold)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewReader(out)
	var vsz, rss [2]int64
	for i, want := range []string{"before\n", "after\n"} {
		if got, err := lines.ReadString('\n'); got != want {
			t.Fatalf("hold printed %q (%v), want %q", got, err, want)
		}
		if vsz[i], rss[i], err = sample(cmd.Process.Pid); err != nil {
			t.Fatalf("sample %d: %v", i, err)
		}
		if _, err := io.WriteString(in, "\n"); err != nil {
			t.Fatal(err)
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	const more = 64 << 10
	for _, c := range []struct {
		name string
		v    [2]int64
	}{{"reserved", vsz}, {"resident", rss}} {
		if d := c.v[1] - c.v[0]; c.v[0] <= 0 || d < more*3/4 || d > more*5/4 {
			t.Errorf("%s memory went from %d to %d KiB, want about %d more", c.name, c.v[0], c.v[1], more)
		}
	}
	if rss[0] >= vsz[0] || rss[1] >= vsz[1] {
		t.Errorf("resident memory %v KiB is not below the reserved %v", rss, vsz)
	}
	if _, _, err := sample(1 << 30); err == nil {
		t.Error("the memory of no process was read")
	}
}

// The command itself must be able to read the memory, also in a sandbox.
func TestLongReadsMemory(t *testing.T) {
	cfg, err := parseArgs([]string{"-measure", "long", "-small", "-threads", "1", "-sides", "chidoli"})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := executeExtra(cfg, defaultExtraOpts(true))
	if err != nil && !errors.Is(err, errCheckFailed) { // short minutes may lack samples
		t.Fatal(err)
	}
	if len(rep.Long) != 1 || len(rep.Long[0].Samples) == 0 {
		t.Fatalf("no samples: %d runs", len(rep.Long))
	}
	read := 0
	for _, s := range rep.Long[0].Samples {
		if !s.Failed && s.VSZKB > 0 && s.RSSKB > 0 {
			read++
		}
	}
	if read == 0 {
		t.Errorf("none of %d samples has the memory: %+v", len(rep.Long[0].Samples), rep.Long[0].Samples[0])
	}
}

func TestLongFailures(t *testing.T) {
	t.Parallel()
	ok := longMemGrowth{Checked: true, Detail: "no growth"}
	if got := longFailures("x", 2, 2, ok); len(got) != 0 {
		t.Errorf("good run: %v", got)
	}
	for _, tc := range []struct {
		complete int
		growth   longMemGrowth
		want     string
	}{
		{1, ok, "x: got 1 complete minutes, want 2"},
		{2, longMemGrowth{Checked: true, Grew: true, Detail: "grew"}, "x: grew"},
		{2, longMemGrowth{Detail: "not checked"}, "x: not checked"},
	} {
		if got := longFailures("x", tc.complete, 2, tc.growth); !slices.Equal(got, []string{tc.want}) {
			t.Errorf("longFailures(%d, %+v) = %v, want %q", tc.complete, tc.growth, got, tc.want)
		}
	}
}

func TestExtraStatusAndPartialResults(t *testing.T) {
	t.Parallel()
	rep := extraReport{Measure: "delays", Delays: []delaysRun{{Variant: "c_checked", Threads: 3, Started: "2027-01-03T04:00:00+09:00"}}}
	for _, tc := range []struct {
		err  error
		want int
	}{
		{nil, 0}, {errMismatch, 1}, {errCheckFailed, 1}, {errors.New("the flock crashed"), 2},
	} {
		cfg := config{jsonOut: filepath.Join(t.TempDir(), "out.json")}
		var out bytes.Buffer
		if got := writeExtraResults(cfg, &out, rep, tc.err); got != tc.want {
			t.Errorf("error %v: status %d, want %d", tc.err, got, tc.want)
		}
		raw, err := os.ReadFile(cfg.jsonOut)
		if err != nil {
			t.Errorf("error %v: no JSON: %v", tc.err, err)
			continue
		}
		var got extraReport
		if err := json.Unmarshal(raw, &got); err != nil || len(got.Delays) != 1 || got.Delays[0].Threads != 3 {
			t.Errorf("error %v: JSON has %+v, %v", tc.err, got.Delays, err)
		}
		if !strings.Contains(out.String(), "| c_checked | 3 |") || !strings.Contains(out.String(), "| 2027-01-03T04:00:00+09:00 |") {
			t.Errorf("error %v: the report lacks the run or its start:\n%s", tc.err, out.String())
		}
	}
	noDir := config{jsonOut: filepath.Join(t.TempDir(), "missing", "out.json")}
	for _, tc := range []struct {
		err  error
		want int
	}{{nil, 2}, {errMismatch, 1}} {
		if got := writeExtraResults(noDir, io.Discard, rep, tc.err); got != tc.want {
			t.Errorf("error %v and no JSON: status %d, want %d", tc.err, got, tc.want)
		}
	}
}

func TestLongGrowthFailsAndStopKeepsRuns(t *testing.T) {
	cfg, err := parseArgs([]string{"-measure", "long", "-small", "-threads", "1", "-sides", "chidoli,c"})
	if err != nil {
		t.Fatal(err)
	}
	opts := defaultExtraOpts(true)
	vsz := int64(1000)
	opts.sampleMem = func(int) (int64, int64, error) { vsz++; return vsz, 10, nil }
	rep, err := executeExtra(cfg, opts)
	if !errors.Is(err, errCheckFailed) || len(rep.Failures) != 2 || !strings.Contains(rep.Failures[0], "grew by") {
		t.Fatalf("growing memory: %v, failures %q; want errCheckFailed for both sides", err, rep.Failures)
	}

	// Told to stop during the second run: that run ends, the first is kept.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runContext = ctx
	defer func() { runContext = context.Background() }()
	first := 0
	opts.sampleMem = func(pid int) (int64, int64, error) {
		if first == 0 {
			first = pid
		}
		if pid != first {
			cancel()
		}
		return 1000, 10, nil
	}
	rep, err = executeExtra(cfg, opts)
	if err == nil || errors.Is(err, errCheckFailed) || rep.Aborted == "" {
		t.Fatalf("stopped run: error %v, aborted %q", err, rep.Aborted)
	}
	if len(rep.Long) != 1 || rep.Long[0].Variant != "chidoli_parallel" || len(rep.Long[0].FrameTimesUs) != rep.Long[0].Frames {
		t.Fatalf("stopped run kept %d runs, want the first, by chidoli_parallel", len(rep.Long))
	}
}

func TestExtraEndToEndSmall(t *testing.T) {
	tmpDir := t.TempDir()

	t.Run("delays", func(t *testing.T) {
		cfg, err := parseArgs([]string{"-measure", "delays", "-small", "-threads", "1,2"})
		if err != nil {
			t.Fatal(err)
		}
		rep, err := executeExtra(cfg, defaultExtraOpts(true))
		if err != nil {
			t.Fatalf("executeExtra(delays): %v", err)
		}
		jsonPath := filepath.Join(tmpDir, "delays.json")
		if err := writeExtraJSON(jsonPath, rep); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(jsonPath)
		if err != nil {
			t.Fatal(err)
		}
		var got extraReport
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("unmarshal delays.json: %v", err)
		}
		if got.Measure != "delays" || got.TimesJudged || !slices.Equal(got.Threads, []int{1, 2}) || len(got.Delays) != 4 {
			t.Fatalf("unexpected delays report header: measure=%q judged=%t threads=%v runs=%d", got.Measure, got.TimesJudged, got.Threads, len(got.Delays))
		}
		// Check alternating side order across thread counts.
		if got.Delays[0].Variant != "c_checked" || got.Delays[1].Variant != "chidoli_parallel" ||
			got.Delays[2].Variant != "chidoli_parallel" || got.Delays[3].Variant != "c_checked" {
			t.Errorf("unexpected side alternation: %s, %s, %s, %s",
				got.Delays[0].Variant, got.Delays[1].Variant, got.Delays[2].Variant, got.Delays[3].Variant)
		}
		baseH, baseS := got.Delays[0].Hash, got.Delays[0].SumBits
		for _, r := range got.Delays {
			if r.Frames != 50 || len(r.FrameTimesUs) != 50 {
				t.Errorf("%s@%dT: frames=%d len=%d, want 50", r.Variant, r.Threads, r.Frames, len(r.FrameTimesUs))
			}
			if r.Hash != baseH || r.SumBits != baseS {
				t.Errorf("%s@%dT: hash/sum %s/%s != %s/%s", r.Variant, r.Threads, r.Hash, r.SumBits, baseH, baseS)
			}
			if r.MaxFrame < 1 || r.MaxFrame > 50 || r.FrameTimesUs[r.MaxFrame-1] != r.MaxUs {
				t.Errorf("%s@%dT: max_frame=%d max_us=%v frame=%v", r.Variant, r.Threads, r.MaxFrame, r.MaxUs, r.FrameTimesUs[r.MaxFrame-1])
			}
		}
		var out bytes.Buffer
		if err := printExtraReport(&out, got); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "not judged") {
			t.Errorf("report does not say times are not judged:\n%s", out.String())
		}
	})

	t.Run("load", func(t *testing.T) {
		cfg, err := parseArgs([]string{"-measure", "load", "-small", "-threads", "1,2"})
		if err != nil {
			t.Fatal(err)
		}
		rep, err := executeExtra(cfg, defaultExtraOpts(true))
		if err != nil {
			t.Fatalf("executeExtra(load): %v", err)
		}
		jsonPath := filepath.Join(tmpDir, "load.json")
		if err := writeExtraJSON(jsonPath, rep); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(jsonPath)
		if err != nil {
			t.Fatal(err)
		}
		var got extraReport
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("unmarshal load.json: %v", err)
		}
		if got.Measure != "load" || len(got.Load) != 4 {
			t.Fatalf("unexpected load report: measure=%q pairs=%d", got.Measure, len(got.Load))
		}
		baseH, baseS := got.Load[0].Alone.Hash, got.Load[0].Alone.SumBits
		for _, p := range got.Load {
			if p.Alone.Frames != 50 || p.Loaded.Frames != 50 || len(p.Alone.FrameTimesUs) != 50 || len(p.Loaded.FrameTimesUs) != 50 {
				t.Errorf("%s@%dT: unexpected frame counts", p.Variant, p.Threads)
			}
			if p.Alone.Hash != baseH || p.Loaded.Hash != baseH || p.Alone.SumBits != baseS || p.Loaded.SumBits != baseS {
				t.Errorf("%s@%dT: hash/sum mismatch", p.Variant, p.Threads)
			}
			if p.LoadBytesMoved == 0 || p.LoadElapsedNs <= 0 || p.LoadGBs <= 0 || p.MedianRatio <= 0 {
				t.Errorf("%s@%dT: invalid load stats moved=%d ns=%d gbs=%v ratio=%v", p.Variant, p.Threads, p.LoadBytesMoved, p.LoadElapsedNs, p.LoadGBs, p.MedianRatio)
			}
		}
	})

	t.Run("long", func(t *testing.T) {
		cfg, err := parseArgs([]string{"-measure", "long", "-small", "-threads", "1,2", "-minutes", "2"})
		if err != nil {
			t.Fatal(err)
		}
		opts := defaultExtraOpts(true)
		opts.minuteDur = 250 * time.Millisecond
		opts.sampleInterval = 40 * time.Millisecond
		opts.sampleMem = func(int) (int64, int64, error) { return 20480, 8192, nil }
		rep, err := executeExtra(cfg, opts)
		if err != nil {
			t.Fatalf("executeExtra(long): %v", err)
		}
		jsonPath := filepath.Join(tmpDir, "long.json")
		if err := writeExtraJSON(jsonPath, rep); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(jsonPath)
		if err != nil {
			t.Fatal(err)
		}
		var got extraReport
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("unmarshal long.json: %v", err)
		}
		if got.Measure != "long" || got.Minutes != 2 || len(got.Long) != 4 {
			t.Fatalf("unexpected long report: measure=%q minutes=%d runs=%d", got.Measure, got.Minutes, len(got.Long))
		}
		calibH, calibS := got.Long[0].CalibHash, got.Long[0].CalibSumBits
		for _, r := range got.Long {
			if r.CalibFrames != opts.calibFrames || r.CalibHash != calibH || r.CalibSumBits != calibS {
				t.Errorf("%s@%dT: calib mismatch", r.Variant, r.Threads)
			}
			if len(r.Minutes) < 2 {
				t.Errorf("%s@%dT: got %d complete minutes, want >= 2", r.Variant, r.Threads, len(r.Minutes))
			}
			if len(r.FrameTimesUs) != r.Frames || r.Frames < 1 {
				t.Errorf("%s@%dT: frames=%d len=%d", r.Variant, r.Threads, r.Frames, len(r.FrameTimesUs))
			}
			if !r.MemGrowth.Checked || r.MemGrowth.Grew {
				t.Errorf("%s@%dT: unexpected mem growth %+v", r.Variant, r.Threads, r.MemGrowth)
			}
			if len(r.Samples) < 2 {
				t.Errorf("%s@%dT: got %d samples, want >= 2", r.Variant, r.Threads, len(r.Samples))
			}
		}
		var out bytes.Buffer
		if err := printExtraReport(&out, got); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "| 20480 KiB | 8192 KiB |") {
			t.Errorf("long report lacks the reserved and resident memory of a minute:\n%s", out.String())
		}
		if !strings.Contains(out.String(), "not judged") {
			t.Errorf("long report missing 'not judged':\n%s", out.String())
		}
	})
}
