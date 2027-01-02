// Command parallel builds and runs the C11 parallel flock trial across thread
// counts and part sizes, checks bit-for-bit reproducibility, prints a Markdown
// report, and optionally writes every frame time to a JSON file.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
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

//go:embed src/flock.c
var flockSource []byte

var cCompileFlags = []string{"-std=c11", "-O2", "-Wall", "-Wextra", "-ffp-contract=off", "-pthread"}
var defaultPartSizes = []int{64, 1024, 4096, 50000}

const (
	defaultPartSize = 1024
	partSizeThreads = 8
	maxBirds        = 1000000
)

type config struct {
	birds, flockPart, frames, spin, emptyIters, idleIters int
	width, height, partRows, pictureFrames                int
	triadCount, triadPart, triadFrames                    int
	idleWaitNs                                            int64
	small                                                 bool
	seed                                                  uint64
	jsonOut                                               string
	timeout                                               time.Duration // of each run
}

type runResult struct {
	Threads      int       `json:"threads"`
	PartSize     int       `json:"part_size"`
	MedianUs     float64   `json:"median_us"`
	P99Us        float64   `json:"p99_us"`
	MaxUs        float64   `json:"max_us"`
	SeqMeanUs    float64   `json:"seq_mean_us"`
	EmptyUs      float64   `json:"empty_us"`
	IdleMedianUs float64   `json:"idle_median_us"`
	IdleP99Us    float64   `json:"idle_p99_us"`
	BirdHash     string    `json:"bird_hash"`
	SumBits      string    `json:"sum_bits"`
	WorkerParts  int64     `json:"worker_parts"`
	FrameTimesUs []float64 `json:"frame_times_us"`
}

type reportData struct {
	Date            string      `json:"date"`
	Commit          string      `json:"commit"`
	Compiler        string      `json:"compiler"`
	CompilerVersion string      `json:"compiler_version"`
	Flags           []string    `json:"flags"`
	OS              string      `json:"os"`
	Arch            string      `json:"arch"`
	System          string      `json:"system"`
	CPU             string      `json:"cpu"`
	Cores           int         `json:"cores"`
	HardwareThreads int         `json:"hardware_threads"`
	Birds           int         `json:"birds"`
	Frames          int         `json:"frames"`
	Spin            int         `json:"spin"`
	EmptyIters      int         `json:"empty"`
	IdleIters       int         `json:"idle"`
	Seed            uint64      `json:"seed"`
	Mismatch        string      `json:"mismatch,omitempty"`
	Runs            []runResult `json:"runs"`
}

var errMismatch = errors.New("result mismatch")

func main() {
	cfg, err := parseArgs(os.Args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "parallel: %v\n", err)
		os.Exit(2)
	}
	rep, err := executeSuite(cfg)
	if err != nil && !errors.Is(err, errMismatch) {
		fmt.Fprintf(os.Stderr, "parallel: %v\n", err)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "parallel: %v\n", err)
	}
	if cfg.jsonOut != "" {
		if jerr := writeSuiteJSON(cfg.jsonOut, rep); jerr != nil {
			fmt.Fprintf(os.Stderr, "parallel: write json: %v\n", jerr)
			if err == nil {
				os.Exit(2)
			}
		}
	}
	if perr := printSuiteReport(os.Stdout, rep); perr != nil {
		fmt.Fprintf(os.Stderr, "parallel: write report: %v\n", perr)
		os.Exit(2)
	}
	if err != nil {
		os.Exit(1)
	}
	for _, c := range rep.Criteria {
		if c.Status == statusFail {
			os.Exit(1)
		}
	}
}

func parseArgs(args []string) (config, error) {
	fs := flag.NewFlagSet("parallel", flag.ContinueOnError)
	cfg := config{
		idleWaitNs: 2000000,
		timeout:    10 * time.Minute,
	}
	fs.BoolVar(&cfg.small, "small", false, "use small sizes for CI without judging times")
	fs.IntVar(&cfg.birds, "birds", 100000, "number of birds")
	fs.IntVar(&cfg.flockPart, "flock-part", defaultPartSize, "flock part size")
	fs.IntVar(&cfg.frames, "frames", 200, "number of flock frames")
	fs.IntVar(&cfg.width, "width", 1024, "picture width")
	fs.IntVar(&cfg.height, "height", 1024, "picture height")
	fs.IntVar(&cfg.partRows, "part-rows", 16, "picture rows per part")
	fs.IntVar(&cfg.pictureFrames, "picture-frames", 50, "number of picture frames")
	fs.IntVar(&cfg.triadCount, "triad-count", 16777216, "triad array length")
	fs.IntVar(&cfg.triadPart, "triad-part", 65536, "triad part size")
	fs.IntVar(&cfg.triadFrames, "triad-frames", 40, "number of triad frames")
	fs.IntVar(&cfg.spin, "spin", 1, "spin before sleeping (1 or 0)")
	fs.IntVar(&cfg.emptyIters, "empty", 20000, "empty statement iterations")
	fs.IntVar(&cfg.idleIters, "idle", 200, "after-2ms-idle iterations")
	fs.Uint64Var(&cfg.seed, "seed", 1, "PRNG seed")
	fs.StringVar(&cfg.jsonOut, "json", "", "write metadata and all frame times as JSON")
	if err := fs.Parse(args); err != nil {
		return cfg, err
	}
	if fs.NArg() != 0 {
		return cfg, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if cfg.small {
		setFlags := make(map[string]bool)
		fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
		if !setFlags["birds"] {
			cfg.birds = 256
		}
		if !setFlags["flock-part"] {
			cfg.flockPart = 64
		}
		if !setFlags["frames"] {
			cfg.frames = 2
		}
		if !setFlags["width"] {
			cfg.width = 32
		}
		if !setFlags["height"] {
			cfg.height = 32
		}
		if !setFlags["part-rows"] {
			cfg.partRows = 8
		}
		if !setFlags["picture-frames"] {
			cfg.pictureFrames = 2
		}
		if !setFlags["triad-count"] {
			cfg.triadCount = 512
		}
		if !setFlags["triad-part"] {
			cfg.triadPart = 128
		}
		if !setFlags["triad-frames"] {
			cfg.triadFrames = 2
		}
		if !setFlags["empty"] {
			cfg.emptyIters = 10
		}
		if !setFlags["idle"] {
			cfg.idleIters = 2
		}
		cfg.idleWaitNs = 1000
	}
	if cfg.birds < 1 || cfg.flockPart < 1 || cfg.frames < 1 || cfg.emptyIters < 1 || cfg.idleIters < 1 {
		return cfg, errors.New("birds, flock-part, frames, empty, and idle must be positive")
	}
	if cfg.width < 1 || cfg.height < 1 || cfg.partRows < 1 || cfg.pictureFrames < 1 {
		return cfg, errors.New("width, height, part-rows, and picture-frames must be positive")
	}
	if cfg.triadCount < 1 || cfg.triadPart < 1 || cfg.triadFrames < 1 {
		return cfg, errors.New("triad-count, triad-part, and triad-frames must be positive")
	}
	if cfg.birds > maxBirds {
		return cfg, fmt.Errorf("birds must be at most %d", maxBirds)
	}
	if cfg.frames > math.MaxInt32 || cfg.emptyIters > math.MaxInt32 || cfg.idleIters > math.MaxInt32 ||
		cfg.pictureFrames > math.MaxInt32 || cfg.triadFrames > math.MaxInt32 {
		return cfg, fmt.Errorf("frames, empty, and idle must be at most %d", math.MaxInt32)
	}
	if cfg.spin != 0 && cfg.spin != 1 {
		return cfg, errors.New("spin must be 0 or 1")
	}
	return cfg, nil
}

func threadCounts(hwThreads int) []int {
	counts := []int{1, 2, 4, 8}
	if hwThreads > 0 && !slices.Contains(counts, hwThreads) {
		counts = append(counts, hwThreads)
	}
	sort.Ints(counts)
	return counts
}

func buildFlock(cc, tmpDir string, extraFlags ...string) (string, error) {
	src, bin := filepath.Join(tmpDir, "flock.c"), filepath.Join(tmpDir, "flock")
	if err := os.WriteFile(src, flockSource, 0o644); err != nil {
		return "", err
	}
	args := append(slices.Clone(cCompileFlags), extraFlags...)
	args = append(args, "-o", bin, src, "-lm")
	if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("%s %s: %v\n%s", cc, strings.Join(args, " "), err, out)
	}
	return bin, nil
}

// medianAndP99 returns the median and 99th-percentile of non-empty times.
// For an even count the median is the mean of the two middle values; the 99%
// value of n sorted times is element ceil(0.99 * n), counted from 1.
func medianAndP99(times []float64) (median, p99 float64) {
	sorted := slices.Clone(times)
	sort.Float64s(sorted)
	n := len(sorted)
	if n%2 == 1 {
		median = sorted[n/2]
	} else {
		median = (sorted[n/2-1] + sorted[n/2]) / 2
	}
	p99 = sorted[(99*n+99)/100-1]
	return median, p99
}

func parseNonNegFloat(s string) (float64, error) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, err
	}
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, fmt.Errorf("invalid time %q", s)
	}
	return v, nil
}

func parseFloatList(fields []string) ([]float64, error) {
	out := make([]float64, 0, len(fields))
	for _, s := range fields {
		v, err := parseNonNegFloat(s)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func parseFlockOutput(out string, threads, partSize int, cfg config) (runResult, error) {
	res := runResult{Threads: threads, PartSize: partSize}
	var idleTimesUs []float64
	haveWorkerParts := false
	haveEmptyUs := false
	haveSeqMeanUs := false
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		var perr error
		switch f[0] {
		case "hash":
			res.BirdHash = f[1]
		case "sum":
			res.SumBits = f[1]
		case "worker_parts":
			res.WorkerParts, perr = strconv.ParseInt(f[1], 10, 64)
			haveWorkerParts = true
		case "empty_us":
			res.EmptyUs, perr = parseNonNegFloat(f[1])
			haveEmptyUs = true
		case "seq_mean_us":
			res.SeqMeanUs, perr = parseNonNegFloat(f[1])
			haveSeqMeanUs = true
		case "frames_us":
			res.FrameTimesUs, perr = parseFloatList(f[1:])
		case "idle_us":
			idleTimesUs, perr = parseFloatList(f[1:])
		}
		if perr != nil {
			return res, perr
		}
	}
	if res.BirdHash == "" || res.SumBits == "" || !haveWorkerParts || !haveEmptyUs || !haveSeqMeanUs ||
		len(res.FrameTimesUs) != cfg.frames || len(idleTimesUs) != cfg.idleIters {
		return res, fmt.Errorf("incomplete output for W=%d size=%d", threads, partSize)
	}
	if res.WorkerParts < 0 {
		return res, fmt.Errorf("negative worker_parts %d for W=%d size=%d", res.WorkerParts, threads, partSize)
	}
	if threads == 1 && res.WorkerParts != 0 {
		return res, fmt.Errorf("non-zero worker_parts %d for W=1 size=%d", res.WorkerParts, partSize)
	}
	if cfg.birds > 0 && partSize > 0 {
		maxParts := 2 * int64(cfg.frames) * (1 + (int64(cfg.birds)-1)/int64(partSize))
		if res.WorkerParts > maxParts {
			return res, fmt.Errorf("worker_parts %d exceeds %d total parts for W=%d size=%d", res.WorkerParts, maxParts, threads, partSize)
		}
	}
	res.MedianUs, res.P99Us = medianAndP99(res.FrameTimesUs)
	res.MaxUs = slices.Max(res.FrameTimesUs)
	res.IdleMedianUs, res.IdleP99Us = medianAndP99(idleTimesUs)
	return res, nil
}

func runFlock(bin string, threads, partSize int, cfg config) (runResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin,
		strconv.Itoa(threads), strconv.Itoa(partSize), strconv.Itoa(cfg.birds),
		strconv.Itoa(cfg.frames), strconv.Itoa(cfg.spin), strconv.Itoa(cfg.emptyIters),
		strconv.Itoa(cfg.idleIters), strconv.FormatUint(cfg.seed, 10))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			if msg != "" {
				return runResult{}, fmt.Errorf("flock (W=%d size=%d) timed out after %s: %w: %s", threads, partSize, cfg.timeout, err, msg)
			}
			return runResult{}, fmt.Errorf("flock (W=%d size=%d) timed out after %s: %w", threads, partSize, cfg.timeout, err)
		}
		if msg != "" {
			return runResult{}, fmt.Errorf("flock (W=%d size=%d): %w: %s", threads, partSize, err, msg)
		}
		return runResult{}, fmt.Errorf("flock (W=%d size=%d): %w", threads, partSize, err)
	}
	return parseFlockOutput(string(out), threads, partSize, cfg)
}

func execute(cfg config, threadsList, partSizes []int) (reportData, error) {
	tmpDir, err := os.MkdirTemp("", "chidoli-parallel-bench-*")
	if err != nil {
		return reportData{}, err
	}
	defer os.RemoveAll(tmpDir)

	cc := benchutil.CCompiler()
	bin, err := buildFlock(cc, tmpDir)
	if err != nil {
		return reportData{}, err
	}

	var runs []runResult
	seen := make(map[[2]int]bool)
	addRun := func(w, sz int) error {
		if seen[[2]int{w, sz}] {
			return nil
		}
		seen[[2]int{w, sz}] = true
		r, rerr := runFlock(bin, w, sz, cfg)
		if rerr != nil {
			return rerr
		}
		runs = append(runs, r)
		return nil
	}
	for _, w := range threadsList {
		if err := addRun(w, defaultPartSize); err != nil {
			return reportData{}, err
		}
	}
	for _, sz := range partSizes {
		if err := addRun(partSizeThreads, sz); err != nil {
			return reportData{}, err
		}
	}
	commit := "unknown"
	if root, err := benchutil.FindRepoRoot(); err == nil {
		commit = benchutil.CmdFirstLine("git", "-C", root, "rev-parse", "HEAD")
	}
	rep := reportData{
		Date: time.Now().Format(time.RFC3339), Commit: commit, Compiler: cc,
		CompilerVersion: benchutil.CmdFirstLine(cc, "--version"),
		Flags:           append(slices.Clone(cCompileFlags), "-lm"),
		OS:              runtime.GOOS, Arch: runtime.GOARCH,
		System: benchutil.CmdFirstLine("uname", "-sr"), CPU: benchutil.CPUModel(),
		Cores: physicalCores(), HardwareThreads: runtime.NumCPU(),
		Birds: cfg.birds, Frames: cfg.frames, Spin: cfg.spin,
		EmptyIters: cfg.emptyIters, IdleIters: cfg.idleIters, Seed: cfg.seed,
		Runs: runs,
	}
	err = checkResults(runs)
	if err != nil {
		rep.Mismatch = err.Error()
	}
	return rep, err
}

func checkResults(runs []runResult) error {
	if len(runs) == 0 {
		return errors.New("no runs to check")
	}
	baseHash := runs[0].BirdHash
	sumBySize := make(map[int]string)
	for _, r := range runs {
		if r.BirdHash != baseHash {
			return fmt.Errorf("%w: bird hash for W=%d size=%d is %s, want %s",
				errMismatch, r.Threads, r.PartSize, r.BirdHash, baseHash)
		}
		if want, ok := sumBySize[r.PartSize]; ok && r.SumBits != want {
			return fmt.Errorf("%w: sum for W=%d size=%d is %s, want %s",
				errMismatch, r.Threads, r.PartSize, r.SumBits, want)
		}
		sumBySize[r.PartSize] = r.SumBits
	}
	return nil
}

func physicalCores() int {
	if runtime.GOOS == "darwin" {
		if n, err := strconv.Atoi(benchutil.CmdFirstLine("sysctl", "-n", "hw.physicalcpu")); err == nil && n > 0 {
			return n
		}
	}
	if data, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		cores := make(map[string]struct{})
		var physID, coreID string
		for _, line := range strings.Split(string(data), "\n") {
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				if physID != "" && coreID != "" {
					cores[physID+":"+coreID] = struct{}{}
				}
				physID, coreID = "", ""
				continue
			}
			switch strings.TrimSpace(k) {
			case "physical id":
				physID = strings.TrimSpace(v)
			case "core id":
				coreID = strings.TrimSpace(v)
			}
		}
		return len(cores)
	}
	return 0
}

func writeJSON(path string, rep reportData) error {
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func writeSuiteJSON(path string, rep suiteReport) error {
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func printSuiteReport(w io.Writer, rep suiteReport) error {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "# Parallel Benchmark Report\n\n")
	fmt.Fprintf(&buf, "- Date: %s\n", rep.Date)
	fmt.Fprintf(&buf, "- Commit: `%s`\n", rep.Commit)
	fmt.Fprintf(&buf, "- C compiler: `%s` (%s)\n", rep.CCompiler, rep.CCompilerVersion)
	fmt.Fprintf(&buf, "- C flags: `%s`\n", strings.Join(rep.CFlags, " "))
	fmt.Fprintf(&buf, "- Chidoli compiler: `%s` (`%s`)\n", rep.ChidoliCompiler, strings.Join(rep.ChidoliFlags, " "))
	fmt.Fprintf(&buf, "- Chidoli parallel: %s\n", rep.ChidoliParallelStatus)
	fmt.Fprintf(&buf, "- System: %s/%s (%s), %s\n", rep.OS, rep.Arch, rep.System, rep.CPU)
	coresStr := "unknown"
	if rep.Cores > 0 {
		coresStr = strconv.Itoa(rep.Cores)
	}
	fmt.Fprintf(&buf, "- Cores / hardware threads: %s / %d\n", coresStr, rep.HardwareThreads)
	fmt.Fprintf(&buf, "- Mode: small=%t, seed=%d, spin=%d\n", rep.Small, rep.Seed, rep.Spin)
	fmt.Fprintf(&buf, "- Sizes: flock=%d birds (part %d, %d frames), picture=%dx%d (%d rows/part, %d frames), triad=%d f64 (part %d, %d frames), empty=%d/%d iters\n",
		rep.Birds, rep.FlockPart, rep.Frames, rep.Width, rep.Height, rep.PartRows, rep.PictureFrames,
		rep.TriadCount, rep.TriadPart, rep.TriadFrames, rep.EmptyIters, rep.IdleIters)

	fmt.Fprintf(&buf, "\n## Workloads\n\n| Workload | Variant | Threads | Median frame | 99%% within | Max | Bandwidth | Hash |\n| --- | --- | ---: | ---: | ---: | ---: | ---: | --- |\n")
	for _, r := range rep.Workloads {
		bw := "-"
		if r.Workload == "triad" {
			bw = fmtBandwidth(r.BandwidthGBs)
		}
		fmt.Fprintf(&buf, "| %s | %s | %d | %s | %s | %s | %s | `%s` |\n",
			r.Workload, r.Variant, r.Threads, fmtFrameUs(r.MedianUs), fmtFrameUs(r.P99Us),
			fmtFrameUs(r.MaxUs), bw, r.Hash)
	}

	fmt.Fprintf(&buf, "\n## Empty statement (criterion 5)\n\n| Variant | Threads | Empty mean | After 2 ms idle median | Idle 99%% |\n| --- | ---: | ---: | ---: | ---: |\n")
	for _, er := range rep.Empty {
		fmt.Fprintf(&buf, "| %s | %d | %s | %s | %s |\n",
			er.Variant, er.Threads, fmtShortUs(er.EmptyMeanUs), fmtShortUs(er.IdleMedianUs), fmtShortUs(er.IdleP99Us))
	}

	fmt.Fprintf(&buf, "\n## Point 13 Criteria\n\n| # | Criterion | Status | Detail |\n| ---: | --- | --- | --- |\n")
	for _, c := range rep.Criteria {
		fmt.Fprintf(&buf, "| %d | %s | %s | %s |\n", c.Number, c.Name, c.Status, c.Detail)
	}
	if rep.Mismatch != "" {
		fmt.Fprintf(&buf, "\nResult mismatch: %s\n", rep.Mismatch)
	}
	_, err := buf.WriteTo(w)
	return err
}

func printReport(w io.Writer, rep reportData) error {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "# Parallel Flock C Trial Report\n\n- Date: %s\n- Commit: `%s`\n- Compiler: `%s` (%s)\n- Flags: `%s`\n- System: %s/%s (%s), %s\n",
		rep.Date, rep.Commit, rep.Compiler, rep.CompilerVersion, strings.Join(rep.Flags, " "),
		rep.OS, rep.Arch, rep.System, rep.CPU)
	coresStr := "unknown"
	if rep.Cores > 0 {
		coresStr = strconv.Itoa(rep.Cores)
	}
	fmt.Fprintf(&buf, "- Cores / hardware threads: %s / %d\n- Workload: %d birds, %d frames, spin %d, empty %d, idle %d, seed %d\n",
		coresStr, rep.HardwareThreads, rep.Birds, rep.Frames, rep.Spin, rep.EmptyIters, rep.IdleIters, rep.Seed)

	baseMedian := 0.0
	for _, r := range rep.Runs {
		if r.Threads == 1 && r.PartSize == defaultPartSize {
			baseMedian = r.MedianUs
			break
		}
	}

	fmt.Fprintf(&buf, "\n## Threads (part size %d)\n\n| Threads | Median frame | Speed-up | 99%% of frames within | Empty statement | The same after 2 ms idle |\n| ---: | ---: | ---: | ---: | ---: | ---: |\n", defaultPartSize)
	for _, r := range rep.Runs {
		if r.PartSize == defaultPartSize {
			fmt.Fprintf(&buf, "| %d | %s | %s | %s | %s | %s |\n",
				r.Threads, fmtFrameUs(r.MedianUs), fmtSpeedup(baseMedian, r.MedianUs),
				fmtFrameUs(r.P99Us), fmtShortUs(r.EmptyUs), fmtShortUs(r.IdleMedianUs))
		}
	}

	fmt.Fprintf(&buf, "\n## Part sizes (%d threads)\n\n| Part size | Threads | Median frame | Speed-up | 99%% of frames within | Empty statement | The same after 2 ms idle |\n| ---: | ---: | ---: | ---: | ---: | ---: | ---: |\n", partSizeThreads)
	var sizeRuns []runResult
	for _, r := range rep.Runs {
		if r.Threads == partSizeThreads {
			sizeRuns = append(sizeRuns, r)
		}
	}
	sort.Slice(sizeRuns, func(i, j int) bool { return sizeRuns[i].PartSize < sizeRuns[j].PartSize })
	for _, r := range sizeRuns {
		fmt.Fprintf(&buf, "| %d | %d | %s | %s | %s | %s | %s |\n",
			r.PartSize, r.Threads, fmtFrameUs(r.MedianUs), fmtSpeedup(baseMedian, r.MedianUs),
			fmtFrameUs(r.P99Us), fmtShortUs(r.EmptyUs), fmtShortUs(r.IdleMedianUs))
	}
	fmt.Fprintf(&buf, "\nBird hash (all runs): `%s`\n", rep.Runs[0].BirdHash)
	fmt.Fprintf(&buf, "\nNotes:\n- Speed-up is relative to 1 thread with part size %d.\n- Empty statement is a mean; after-2-ms-idle is a median.\n- Force sum is compared across thread counts at part size %d only.\n", defaultPartSize, defaultPartSize)
	_, err := buf.WriteTo(w)
	return err
}

func fmtFrameUs(us float64) string {
	if us >= 1000 {
		return fmt.Sprintf("%.1f ms", us/1000)
	}
	return fmt.Sprintf("%.1f µs", us)
}

func fmtShortUs(us float64) string {
	if us < 10 {
		return fmt.Sprintf("%.2f µs", us)
	}
	return fmt.Sprintf("%.1f µs", us)
}

func fmtSpeedup(base, cur float64) string {
	if base <= 0 || cur <= 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.1f", base/cur)
}
