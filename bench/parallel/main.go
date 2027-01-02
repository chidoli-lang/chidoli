// Command parallel builds and runs the parallel benchmark suite (flock,
// picture, triad, and empty statement), checks bit-for-bit reproducibility,
// evaluates the point 13 criteria over five rounds, prints a Markdown report,
// and optionally writes every frame time to a JSON file.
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

var cCompileFlags = []string{
	"-std=c11", "-O2", "-Wall", "-Wextra",
	"-fwrapv", "-fno-strict-aliasing", "-ffp-contract=off", "-fno-finite-loops",
	"-pthread",
}

const (
	defaultPartSize      = 1024
	defaultRounds        = 5
	defaultBirds         = 100000
	defaultFrames        = 200
	defaultWidth         = 1024
	defaultHeight        = 1024
	defaultPartRows      = 16
	defaultPictureFrames = 50
	defaultTriadCount    = 16777216
	defaultTriadPart     = 65536
	defaultTriadFrames   = 40
	defaultSpin          = 1
	defaultEmptyIters    = 20000
	defaultIdleIters     = 200
	defaultIdleWaitNs    = int64(2000000)
	defaultSeed          = uint64(1)
	tailFrames4T         = 1000
	maxBirds             = 1000000
)

type config struct {
	birds, flockPart, frames, spin, emptyIters, idleIters int
	width, height, partRows, pictureFrames                int
	triadCount, triadPart, triadFrames                    int
	rounds                                                int
	flockTailFrames, pictureTailFrames                    int
	idleWaitNs                                            int64
	small                                                 bool
	seed                                                  uint64
	jsonOut                                               string
	timeout                                               time.Duration // of each run
	measure                                               string
	threads                                               []int
	minutes                                               int
	sides                                                 []string // empty: both, in turn
}

func (c config) hasDefaultSettings() bool {
	return !c.small &&
		c.birds == defaultBirds &&
		c.flockPart == defaultPartSize &&
		c.frames == defaultFrames &&
		c.flockTailFrames == tailFrames4T &&
		c.width == defaultWidth &&
		c.height == defaultHeight &&
		c.partRows == defaultPartRows &&
		c.pictureFrames == defaultPictureFrames &&
		c.pictureTailFrames == tailFrames4T &&
		c.triadCount == defaultTriadCount &&
		c.triadPart == defaultTriadPart &&
		c.triadFrames == defaultTriadFrames &&
		c.spin == defaultSpin &&
		c.emptyIters == defaultEmptyIters &&
		c.idleIters == defaultIdleIters &&
		c.idleWaitNs == defaultIdleWaitNs &&
		c.seed == defaultSeed &&
		c.rounds == defaultRounds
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
	if cfg.measure != "" {
		os.Exit(runExtraMain(cfg))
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
		if c.Status == statusFail || c.Status == statusIncomplete {
			os.Exit(1)
		}
	}
}

func parseArgs(args []string) (config, error) {
	fs := flag.NewFlagSet("parallel", flag.ContinueOnError)
	cfg := config{
		idleWaitNs:        defaultIdleWaitNs,
		flockTailFrames:   tailFrames4T,
		pictureTailFrames: tailFrames4T,
		timeout:           10 * time.Minute,
	}
	fs.BoolVar(&cfg.small, "small", false, "use small sizes for CI without judging times")
	fs.IntVar(&cfg.rounds, "rounds", defaultRounds, "number of rounds (times judged only at default 5)")
	fs.IntVar(&cfg.birds, "birds", defaultBirds, "number of birds")
	fs.IntVar(&cfg.flockPart, "flock-part", defaultPartSize, "flock part size")
	fs.IntVar(&cfg.frames, "frames", defaultFrames, "number of flock frames (4 threads uses 1000 by default)")
	fs.IntVar(&cfg.width, "width", defaultWidth, "picture width")
	fs.IntVar(&cfg.height, "height", defaultHeight, "picture height")
	fs.IntVar(&cfg.partRows, "part-rows", defaultPartRows, "picture rows per part")
	fs.IntVar(&cfg.pictureFrames, "picture-frames", defaultPictureFrames, "number of picture frames (4 threads uses 1000 by default)")
	fs.IntVar(&cfg.triadCount, "triad-count", defaultTriadCount, "triad array length")
	fs.IntVar(&cfg.triadPart, "triad-part", defaultTriadPart, "triad part size")
	fs.IntVar(&cfg.triadFrames, "triad-frames", defaultTriadFrames, "number of triad frames")
	fs.IntVar(&cfg.spin, "spin", defaultSpin, "spin before sleeping in C baselines only (1 or 0)")
	fs.IntVar(&cfg.emptyIters, "empty", defaultEmptyIters, "empty statement iterations")
	fs.IntVar(&cfg.idleIters, "idle", defaultIdleIters, "after-2ms-idle iterations")
	fs.Uint64Var(&cfg.seed, "seed", defaultSeed, "PRNG seed")
	fs.StringVar(&cfg.jsonOut, "json", "", "write metadata and all frame times as JSON")
	var threadsStr, sidesStr string
	fs.StringVar(&cfg.measure, "measure", "", "extra measurement to run: delays, load, or long")
	fs.StringVar(&threadsStr, "threads", "", "comma-separated thread counts (1..64), only with -measure")
	fs.StringVar(&sidesStr, "sides", "", "sides to run in this order: c, chidoli or both with a comma; only with -measure")
	fs.IntVar(&cfg.minutes, "minutes", 30, "duration in minutes, only with -measure long")
	if err := fs.Parse(args); err != nil {
		return cfg, err
	}
	if fs.NArg() != 0 {
		return cfg, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	setFlags := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = true })
	switch cfg.measure {
	case "":
		if setFlags["threads"] {
			return cfg, errors.New("-threads is only valid with -measure")
		}
		if setFlags["sides"] {
			return cfg, errors.New("-sides is only valid with -measure")
		}
		if setFlags["minutes"] {
			return cfg, errors.New("-minutes is only valid with -measure long")
		}
	case "delays", "load", "long":
		for _, name := range []string{
			"rounds", "frames", "width", "height", "part-rows", "picture-frames",
			"triad-count", "triad-part", "triad-frames", "empty", "idle",
		} {
			if setFlags[name] {
				return cfg, fmt.Errorf("-%s is not valid with -measure %s", name, cfg.measure)
			}
		}
		if cfg.measure != "long" && setFlags["minutes"] {
			return cfg, errors.New("-minutes is only valid with -measure long")
		}
		if setFlags["threads"] {
			th, err := parseThreadsFlag(threadsStr)
			if err != nil {
				return cfg, err
			}
			cfg.threads = th
		}
		if setFlags["sides"] {
			sides, err := parseSidesFlag(sidesStr)
			if err != nil {
				return cfg, err
			}
			cfg.sides = sides
		}
	default:
		return cfg, fmt.Errorf("unknown -measure %q (want delays, load, or long)", cfg.measure)
	}
	if cfg.small {
		if cfg.measure == "long" && !setFlags["minutes"] {
			cfg.minutes = 2
		}
		if !setFlags["rounds"] {
			cfg.rounds = 1
		}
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
		cfg.flockTailFrames = cfg.frames
		cfg.pictureTailFrames = cfg.pictureFrames
	} else {
		if setFlags["frames"] {
			cfg.flockTailFrames = cfg.frames
		}
		if setFlags["picture-frames"] {
			cfg.pictureTailFrames = cfg.pictureFrames
		}
	}
	if cfg.rounds < 1 {
		return cfg, errors.New("rounds must be positive")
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
		return cfg, fmt.Errorf("frames, picture-frames, triad-frames, empty, and idle must be at most %d", math.MaxInt32)
	}
	if cfg.spin != 0 && cfg.spin != 1 {
		return cfg, errors.New("spin must be 0 or 1")
	}
	if cfg.measure == "long" && (cfg.minutes < 1 || cfg.minutes > 1440) {
		return cfg, errors.New("minutes must be from 1 to 1440")
	}
	return cfg, nil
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

// medianOf returns the median of a non-empty slice without mutating it.
func medianOf(vals []float64) float64 {
	sorted := slices.Clone(vals)
	sort.Float64s(sorted)
	n := len(sorted)
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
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

func physicalCoresFromCPUInfo(data string) int {
	cores := make(map[string]struct{})
	var physID, coreID string
	flush := func() {
		if physID != "" && coreID != "" {
			cores[physID+":"+coreID] = struct{}{}
		}
		physID, coreID = "", ""
	}
	for _, line := range strings.Split(data, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			flush()
			continue
		}
		switch strings.TrimSpace(k) {
		case "physical id":
			physID = strings.TrimSpace(v)
		case "core id":
			coreID = strings.TrimSpace(v)
		}
	}
	flush()
	return len(cores)
}

func physicalCoresFromSysfs(paths []string) int {
	seen := make(map[string]struct{})
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		s := strings.TrimSpace(string(data))
		if s != "" {
			seen[s] = struct{}{}
		}
	}
	return len(seen)
}

func physicalCores() int {
	if runtime.GOOS == "darwin" {
		if n, err := strconv.Atoi(benchutil.CmdFirstLine("sysctl", "-n", "hw.physicalcpu")); err == nil && n > 0 {
			return n
		}
	}
	if data, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		if n := physicalCoresFromCPUInfo(string(data)); n > 0 {
			return n
		}
	}
	if paths, err := filepath.Glob("/sys/devices/system/cpu/cpu*/topology/thread_siblings_list"); err == nil && len(paths) > 0 {
		if n := physicalCoresFromSysfs(paths); n > 0 {
			return n
		}
	}
	return 0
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
	dirtyStr := "unknown"
	switch rep.Dirty {
	case "clean":
		dirtyStr = "clean"
	case "dirty":
		dirtyStr = "dirty (uncommitted changes)"
	}
	fmt.Fprintf(&buf, "- Commit: `%s` (%s)\n", rep.Commit, dirtyStr)
	fmt.Fprintf(&buf, "- C compiler: `%s` (%s)\n", rep.CCompiler, rep.CCompilerVersion)
	fmt.Fprintf(&buf, "- C flags: `%s`\n", strings.Join(rep.CFlags, " "))
	if len(rep.ChidoliEmptyFlags) > 0 {
		fmt.Fprintf(&buf, "- Chidoli compiler: `%s` (`%s`; empty statement: `%s`)\n",
			rep.ChidoliCompiler, strings.Join(rep.ChidoliFlags, " "), strings.Join(rep.ChidoliEmptyFlags, " "))
	} else {
		fmt.Fprintf(&buf, "- Chidoli compiler: `%s` (`%s`)\n", rep.ChidoliCompiler, strings.Join(rep.ChidoliFlags, " "))
	}
	if len(rep.ChidoliCFlags) > 0 && len(rep.ChidoliParallelCFlags) > 0 && !slices.Equal(rep.ChidoliCFlags, rep.ChidoliParallelCFlags) {
		fmt.Fprintf(&buf, "- Chidoli C flags (loop): `%s`\n", strings.Join(rep.ChidoliCFlags, " "))
		fmt.Fprintf(&buf, "- Chidoli C flags (parallel): `%s`\n", strings.Join(rep.ChidoliParallelCFlags, " "))
	} else if len(rep.ChidoliCFlags) > 0 {
		fmt.Fprintf(&buf, "- Chidoli C flags: `%s`\n", strings.Join(rep.ChidoliCFlags, " "))
	} else if len(rep.ChidoliParallelCFlags) > 0 {
		fmt.Fprintf(&buf, "- Chidoli C flags: `%s`\n", strings.Join(rep.ChidoliParallelCFlags, " "))
	}
	fmt.Fprintf(&buf, "- System: %s/%s (%s), %s\n", rep.OS, rep.Arch, rep.System, rep.CPU)
	coresStr := "unknown"
	if rep.Cores > 0 {
		coresStr = strconv.Itoa(rep.Cores)
	}
	fmt.Fprintf(&buf, "- Cores / hardware threads: %s / %d\n", coresStr, rep.HardwareThreads)
	fmt.Fprintf(&buf, "- Mode: small=%t, rounds=%d, seed=%d, spin=%d (C only)\n", rep.Small, rep.Rounds, rep.Seed, rep.Spin)
	fmt.Fprintf(&buf, "- Sizes: flock=%d birds (part %d, %d frames; 4T %d), picture=%dx%d (%d rows/part, %d frames; 4T %d), triad=%d f64 (part %d, %d frames), empty=%d/%d iters\n",
		rep.Birds, rep.FlockPart, rep.Frames, rep.FlockTailFrames,
		rep.Width, rep.Height, rep.PartRows, rep.PictureFrames, rep.PictureTailFrames,
		rep.TriadCount, rep.TriadPart, rep.TriadFrames, rep.EmptyIters, rep.IdleIters)

	type aggKey struct {
		workload string
		variant  string
		threads  int
		frames   int
	}
	type aggRow struct {
		key     aggKey
		medians []float64
		p99s    []float64
		maxs    []float64
		bws     []float64
		hash    string
	}
	var order []aggKey
	rows := make(map[aggKey]*aggRow)
	for _, r := range rep.Workloads {
		k := aggKey{r.Workload, r.Variant, r.Threads, len(r.FrameTimesUs)}
		row, ok := rows[k]
		if !ok {
			row = &aggRow{key: k, hash: r.Hash}
			rows[k] = row
			order = append(order, k)
		}
		row.medians = append(row.medians, r.MedianUs)
		row.p99s = append(row.p99s, r.P99Us)
		row.maxs = append(row.maxs, r.MaxUs)
		if r.BandwidthGBs > 0 {
			row.bws = append(row.bws, r.BandwidthGBs)
		}
	}

	// Base 1-thread median per (workload, variant, frames) for speed-up so both sides use the same frames.
	type baseKey struct {
		workload string
		variant  string
		frames   int
	}
	base1T := make(map[baseKey]float64)
	for _, k := range order {
		if k.threads == 1 {
			base1T[baseKey{k.workload, k.variant, k.frames}] = medianOf(rows[k].medians)
		}
	}

	fmt.Fprintf(&buf, "\n## Workloads\n\n| Workload | Variant | Threads | Frames | Median frame | Speed-up | 99%% within | Max | Bandwidth | Hash |\n| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | --- |\n")
	for _, k := range order {
		row := rows[k]
		med := medianOf(row.medians)
		p99 := medianOf(row.p99s)
		mx := slices.Max(row.maxs)
		sp := "-"
		if base, ok := base1T[baseKey{k.workload, k.variant, k.frames}]; ok {
			sp = fmtSpeedup(base, med)
		}
		bw := "-"
		if k.workload == "triad" && len(row.bws) > 0 {
			bw = fmtBandwidth(medianOf(row.bws))
		}
		fmt.Fprintf(&buf, "| %s | %s | %d | %d | %s | %s | %s | %s | %s | `%s` |\n",
			k.workload, k.variant, k.threads, k.frames, fmtFrameUs(med), sp, fmtFrameUs(p99),
			fmtFrameUs(mx), bw, row.hash)
	}

	type emptyKey struct {
		variant string
		threads int
	}
	type emptyAgg struct {
		key   emptyKey
		means []float64
		idles []float64
		p99s  []float64
	}
	var eOrder []emptyKey
	eRows := make(map[emptyKey]*emptyAgg)
	for _, er := range rep.Empty {
		k := emptyKey{er.Variant, er.Threads}
		row, ok := eRows[k]
		if !ok {
			row = &emptyAgg{key: k}
			eRows[k] = row
			eOrder = append(eOrder, k)
		}
		row.means = append(row.means, er.EmptyMeanUs)
		row.idles = append(row.idles, er.IdleMedianUs)
		row.p99s = append(row.p99s, er.IdleP99Us)
	}

	fmt.Fprintf(&buf, "\n## Empty statement (criterion 5)\n\n| Variant | Threads | Empty mean | After 2 ms idle median | Idle 99%% |\n| --- | ---: | ---: | ---: | ---: |\n")
	for _, k := range eOrder {
		row := eRows[k]
		fmt.Fprintf(&buf, "| %s | %d | %s | %s | %s |\n",
			k.variant, k.threads, fmtShortUs(medianOf(row.means)), fmtShortUs(medianOf(row.idles)), fmtShortUs(medianOf(row.p99s)))
	}

	fmt.Fprintf(&buf, "\n## Point 13 Criteria\n\nCriteria 2 to 6 count only on the reference machine (D26).\n\n| # | Criterion | Status | Detail |\n| ---: | --- | --- | --- |\n")
	for _, c := range rep.Criteria {
		fmt.Fprintf(&buf, "| %d | %s | %s | %s |\n", c.Number, c.Name, c.Status, c.Detail)
	}
	if rep.Mismatch != "" {
		fmt.Fprintf(&buf, "\nResult mismatch: %s\n", rep.Mismatch)
	}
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
	return fmt.Sprintf("%.2fx", base/cur)
}
