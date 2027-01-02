package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/chidoli-lang/chidoli/bench/benchutil"
)

var errCheckFailed = errors.New("measurement check failed")

type extraOpts struct {
	minuteDur, sampleInterval             time.Duration
	calibFrames, delaysFrames, loadFrames int
	loadArrayBytes                        int64
	frameMargin                           float64 // long run: frames beyond what the calibration asks for
	sampleMem                             func(pid int) (vszKB, rssKB int64, err error)
	sampleClock                           func() (minKHz, maxKHz int64, ok bool)
}

func defaultExtraOpts(small bool) extraOpts {
	if small {
		return extraOpts{200 * time.Millisecond, 40 * time.Millisecond, 50, 50, 50, 1 << 20, 4, nil, nil}
	}
	return extraOpts{60 * time.Second, 10 * time.Second, 200, 10000, 1000, 256 << 20, 1.25, nil, nil}
}

type frameStats struct {
	Frames       int       `json:"frames"`
	MedianUs     float64   `json:"median_us"`
	P99Us        float64   `json:"p99_us"`
	P999Us       float64   `json:"p999_us"`
	MaxUs        float64   `json:"max_us"`
	MaxFrame     int       `json:"max_frame"`
	Hash         string    `json:"hash"`
	SumBits      string    `json:"sum_bits"`
	FrameTimesUs []float64 `json:"frame_times_us"`
}

type delaysRun struct {
	Variant string `json:"variant"`
	Threads int    `json:"threads"`
	Started string `json:"started"`
	frameStats
}

type loadPair struct {
	Variant        string     `json:"variant"`
	Threads        int        `json:"threads"`
	Started        string     `json:"started"`
	Alone          frameStats `json:"alone"`
	Loaded         frameStats `json:"loaded"`
	MedianRatio    float64    `json:"median_ratio"`
	LoadBytesMoved uint64     `json:"load_bytes_moved"`
	LoadElapsedNs  int64      `json:"load_elapsed_ns"`
	LoadGBs        float64    `json:"load_gb_s"`
}

type longMinute struct {
	Minute   int     `json:"minute,omitempty"`
	Frames   int     `json:"frames"`
	MedianUs float64 `json:"median_us"`
	P999Us   float64 `json:"p999_us"`
	MaxUs    float64 `json:"max_us"`
	MaxFrame int     `json:"max_frame"`
	VSZMaxKB int64   `json:"vsz_max_kb,omitempty"`
	RSSMaxKB int64   `json:"rss_max_kb,omitempty"`
	// The fastest core seen in this minute, where the system tells it.
	ClockMaxKHz int64 `json:"clock_max_khz,omitempty"`
}

type longSample struct {
	ElapsedNs   int64  `json:"elapsed_ns"` // before the memory was read
	EndNs       int64  `json:"end_ns"`     // after it
	VSZKB       int64  `json:"vsz_kb,omitempty"`
	RSSKB       int64  `json:"rss_kb,omitempty"`
	ClockMinKHz int64  `json:"clock_min_khz,omitempty"`
	ClockMaxKHz int64  `json:"clock_max_khz,omitempty"`
	Failed      bool   `json:"failed,omitempty"`
	Error       string `json:"error,omitempty"`
}

type longMemGrowth struct {
	Checked            bool   `json:"checked"`
	Grew               bool   `json:"grew"`
	FirstAfterMinVSZKB int64  `json:"first_after_min_vsz_kb,omitempty"`
	MaxLaterVSZKB      int64  `json:"max_later_vsz_kb,omitempty"`
	GrowthKB           int64  `json:"growth_kb,omitempty"`
	Detail             string `json:"detail"`
}

type longRun struct {
	Variant          string        `json:"variant"`
	Threads          int           `json:"threads"`
	Started          string        `json:"started"`
	CalibFrames      int           `json:"calib_frames"`
	CalibMedianUs    float64       `json:"calib_median_us"`
	CalibHash        string        `json:"calib_hash"`
	CalibSumBits     string        `json:"calib_sum_bits"`
	RequestedMinutes int           `json:"requested_minutes"`
	Frames           int           `json:"frames"`
	Minutes          []longMinute  `json:"minutes"`
	Incomplete       *longMinute   `json:"incomplete,omitempty"`
	Samples          []longSample  `json:"samples"`
	FailedSamples    int           `json:"failed_samples"`
	ClockAvailable   bool          `json:"clock_available"`
	MemGrowth        longMemGrowth `json:"mem_growth"`
	Hash             string        `json:"hash"`
	SumBits          string        `json:"sum_bits"`
	FrameTimesUs     []float64     `json:"frame_times_us"`
}

type extraReport struct {
	Date                  string      `json:"date"`
	Commit                string      `json:"commit"`
	Dirty                 string      `json:"dirty"`
	CCompiler             string      `json:"c_compiler"`
	CCompilerVersion      string      `json:"c_compiler_version"`
	CFlags                []string    `json:"c_flags"`
	ChidoliCompiler       string      `json:"chidoli_compiler"`
	ChidoliFlags          []string    `json:"chidoli_flags"`
	ChidoliParallelCFlags []string    `json:"chidoli_parallel_c_flags,omitempty"`
	OS                    string      `json:"os"`
	Arch                  string      `json:"arch"`
	System                string      `json:"system"`
	CPU                   string      `json:"cpu"`
	Cores                 int         `json:"cores"`
	HardwareThreads       int         `json:"hardware_threads"`
	Measure               string      `json:"measure"`
	Small                 bool        `json:"small"`
	Seed                  uint64      `json:"seed"`
	Birds                 int         `json:"birds"`
	FlockPart             int         `json:"flock_part"`
	Spin                  int         `json:"spin"`
	Threads               []int       `json:"threads"`
	Minutes               int         `json:"minutes,omitempty"`
	TimesJudged           bool        `json:"times_judged"`
	Mismatch              string      `json:"mismatch,omitempty"`
	Failures              []string    `json:"failures,omitempty"`
	Aborted               string      `json:"aborted,omitempty"` // the error that ended it early
	Sides                 []string    `json:"sides,omitempty"`   // as chosen by -sides
	Delays                []delaysRun `json:"delays,omitempty"`
	Load                  []loadPair  `json:"load,omitempty"`
	Long                  []longRun   `json:"long,omitempty"`
}

type extraResultEntry struct {
	Label, Hash, SumBits string
	Frames               int
}

// parseSidesFlag reads the sides to run, in the order given.
func parseSidesFlag(s string) ([]string, error) {
	names := map[string]string{"c": "c_checked", "chidoli": "chidoli_parallel"}
	var out []string
	for _, p := range strings.Split(s, ",") {
		v, ok := names[p]
		if !ok || slices.Contains(out, v) {
			return nil, fmt.Errorf("sides %q must name c, chidoli or both, each once", s)
		}
		out = append(out, v)
	}
	return out, nil
}

func runExtraMain(cfg config) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	runContext = ctx
	rep, err := executeExtra(cfg, defaultExtraOpts(cfg.small))
	return writeExtraResults(cfg, os.Stdout, rep, err)
}

// writeExtraResults writes what was measured, also after an error, and gives
// the exit status: 1 for a mismatch or a failed check, 2 for any other error.
func writeExtraResults(cfg config, stdout io.Writer, rep extraReport, err error) int {
	status := 0
	if err != nil {
		fmt.Fprintf(os.Stderr, "parallel: %v\n", err)
		status = 2
		if errors.Is(err, errMismatch) || errors.Is(err, errCheckFailed) {
			status = 1
		}
		if rep.Measure == "" {
			return status // nothing was started
		}
	}
	if cfg.jsonOut != "" {
		if jerr := writeExtraJSON(cfg.jsonOut, rep); jerr != nil {
			fmt.Fprintf(os.Stderr, "parallel: write json: %v\n", jerr)
			if status == 0 {
				status = 2
			}
		}
	}
	if perr := printExtraReport(stdout, rep); perr != nil {
		fmt.Fprintf(os.Stderr, "parallel: write report: %v\n", perr)
		return 2
	}
	return status
}

func parseThreadsFlag(s string) ([]int, error) {
	if s == "" {
		return nil, errors.New("threads list must not be empty")
	}
	var out []int
	for _, p := range strings.Split(s, ",") {
		v, err := strconv.Atoi(p)
		if p == "" || err != nil || v < 1 || v > maxThreads {
			return nil, fmt.Errorf("thread count %q must be an integer from 1 to %d", p, maxThreads)
		}
		out = append(out, v)
	}
	sort.Ints(out)
	return slices.Compact(out), nil
}

func resolveExtraThreads(explicit []int, cores int, small bool) ([]int, error) {
	if len(explicit) > 0 {
		out := slices.Clone(explicit)
		sort.Ints(out)
		return slices.Compact(out), nil
	}
	if !small && cores <= 0 {
		return nil, errors.New("physical core count is unknown")
	}
	out := []int{1, 4}
	if all := min(cores, maxThreads); all > 0 && !slices.Contains(out, all) {
		out = append(out, all)
	}
	sort.Ints(out)
	return out, nil
}

// p999 returns element ceil(0.999 * n), counted from 1, using integer arithmetic.
func p999(times []float64) float64 {
	sorted := slices.Clone(times)
	sort.Float64s(sorted)
	return sorted[int((int64(999)*int64(len(sorted))+999)/1000)-1]
}

// maxWithFrame returns the maximum value and its 1-based frame index (first on tie).
func maxWithFrame(times []float64) (float64, int) {
	if len(times) == 0 {
		return 0, 0
	}
	maxVal, frame := times[0], 1
	for i := 1; i < len(times); i++ {
		if times[i] > maxVal {
			maxVal, frame = times[i], i+1
		}
	}
	return maxVal, frame
}

func makeFrameStats(times []float64, hash, sum string) frameStats {
	med, p99 := medianAndP99(times)
	mx, mxf := maxWithFrame(times)
	return frameStats{len(times), med, p99, p999(times), mx, mxf, hash, sum, times}
}

func summarizeMinute(num int, times []float64, idx []int) longMinute {
	lm := longMinute{Minute: num, Frames: len(times)}
	if len(times) > 0 {
		lm.MedianUs, _ = medianAndP99(times)
		lm.P999Us = p999(times)
		mx, rel := maxWithFrame(times)
		lm.MaxUs, lm.MaxFrame = mx, idx[rel-1]
	}
	return lm
}

func bucketLongMinutes(times []float64, minuteDur time.Duration, samples []longSample) ([]longMinute, *longMinute) {
	minuteUs := float64(minuteDur) / float64(time.Microsecond)
	var totalUs, elapsedUs float64
	for _, t := range times {
		totalUs += t
	}
	complete := int(totalUs / minuteUs)
	buckets, idxBuckets := make([][]float64, complete), make([][]int, complete)
	var incTimes []float64
	var incIdx []int
	for i, t := range times {
		if m := int(elapsedUs / minuteUs); m < complete {
			buckets[m], idxBuckets[m] = append(buckets[m], t), append(idxBuckets[m], i+1)
		} else {
			incTimes, incIdx = append(incTimes, t), append(incIdx, i+1)
		}
		elapsedUs += t
	}
	totalNs := int64(totalUs * 1000.0)
	mins := make([]longMinute, complete)
	for m := 0; m < complete; m++ {
		lm := summarizeMinute(m+1, buckets[m], idxBuckets[m])
		lo, hi := int64(m)*int64(minuteDur), int64(m+1)*int64(minuteDur)
		for _, s := range samples {
			if !s.Failed && s.ElapsedNs >= lo && s.ElapsedNs < hi && s.EndNs < totalNs {
				lm.VSZMaxKB = max(lm.VSZMaxKB, s.VSZKB)
				lm.RSSMaxKB = max(lm.RSSMaxKB, s.RSSKB)
			}
			if s.ElapsedNs >= lo && s.ElapsedNs < hi {
				lm.ClockMaxKHz = max(lm.ClockMaxKHz, s.ClockMaxKHz)
			}
		}
		mins[m] = lm
	}
	if len(incTimes) == 0 {
		return mins, nil
	}
	inc := summarizeMinute(0, incTimes, incIdx)
	return mins, &inc
}

func checkMemGrowth(samples []longSample, minuteDur, totalFrameDur time.Duration) longMemGrowth {
	minNs, totNs := int64(minuteDur), int64(totalFrameDur)
	var elig []longSample
	for _, s := range samples {
		if !s.Failed && s.ElapsedNs >= minNs && s.EndNs < totNs {
			elig = append(elig, s)
		}
	}
	if len(elig) < 2 {
		return longMemGrowth{Detail: fmt.Sprintf("reserved memory growth was not checked (%d sample(s) after first minute before frame times ended; need at least 2)", len(elig))}
	}
	first, maxLater := elig[0].VSZKB, elig[1].VSZKB
	for _, s := range elig[2:] {
		maxLater = max(maxLater, s.VSZKB)
	}
	if maxLater > first {
		diff := maxLater - first
		return longMemGrowth{true, true, first, maxLater, diff, fmt.Sprintf("reserved memory grew by %d KiB (from %d KiB to %d KiB)", diff, first, maxLater)}
	}
	return longMemGrowth{true, false, first, maxLater, 0, fmt.Sprintf("no growth (first after 1 min: %d KiB, highest later: %d KiB)", first, maxLater)}
}

// longFailures names what makes a long run fail: too few complete minutes, and
// reserved memory that grew or was not checked.
func longFailures(label string, complete, want int, growth longMemGrowth) []string {
	var out []string
	if complete < want {
		out = append(out, fmt.Sprintf("%s: got %d complete minutes, want %d", label, complete, want))
	}
	if !growth.Checked || growth.Grew {
		out = append(out, fmt.Sprintf("%s: %s", label, growth.Detail))
	}
	return out
}

// memSampler returns a function that reads the memory of a process. It runs the
// program at the path bin, which is built from memory_sample.c.
func memSampler(bin string) func(pid int) (int64, int64, error) {
	return func(pid int) (int64, int64, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var stderr bytes.Buffer
		cmd := exec.CommandContext(ctx, bin, strconv.Itoa(pid))
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return 0, 0, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
		}
		f := strings.Fields(string(out))
		if len(f) != 2 {
			return 0, 0, fmt.Errorf("unexpected output of memory_sample %q", strings.TrimSpace(string(out)))
		}
		vsz, err1 := strconv.ParseInt(f[0], 10, 64)
		rss, err2 := strconv.ParseInt(f[1], 10, 64)
		if err1 != nil || err2 != nil || vsz <= 0 || rss < 0 {
			return 0, 0, fmt.Errorf("invalid figures of memory_sample %q", strings.TrimSpace(string(out)))
		}
		return vsz, rss, nil
	}
}

func sampleClockSysfs() (minKHz, maxKHz int64, ok bool) {
	paths, _ := filepath.Glob("/sys/devices/system/cpu/cpu*/cpufreq/scaling_cur_freq")
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if v, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64); err == nil && v > 0 {
			if !ok {
				minKHz, maxKHz, ok = v, v, true
			} else {
				minKHz, maxKHz = min(minKHz, v), max(maxKHz, v)
			}
		}
	}
	return minKHz, maxKHz, ok
}

func checkExtraResults(entries []extraResultEntry) error {
	if len(entries) == 0 {
		return errors.New("no runs to compare")
	}
	baseHash, baseSum := make(map[int]string), make(map[int]string)
	for _, e := range entries {
		if want, ok := baseHash[e.Frames]; ok && e.Hash != want {
			return fmt.Errorf("%w: %s (frames=%d) hash %s, want %s", errMismatch, e.Label, e.Frames, e.Hash, want)
		}
		if want, ok := baseSum[e.Frames]; ok && e.SumBits != want {
			return fmt.Errorf("%w: %s (frames=%d) sum %s, want %s", errMismatch, e.Label, e.Frames, e.SumBits, want)
		}
		baseHash[e.Frames], baseSum[e.Frames] = e.Hash, e.SumBits
	}
	return nil
}

func runMemoryLoad(loadBin string, arrayBytes int64, runFlockFn func() (string, error)) (string, uint64, int64, error) {
	cmd := exec.Command(loadBin, strconv.FormatInt(arrayBytes, 10))
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", 0, 0, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return "", 0, 0, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return "", 0, 0, err
	}
	done := false
	defer func() {
		if !done {
			_ = stdin.Close()
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
		}
	}()
	type doneMsg struct {
		line string
		err  error
	}
	readyCh, doneCh := make(chan error, 1), make(chan doneMsg, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		if !sc.Scan() || strings.TrimSpace(sc.Text()) != "ready" {
			got := sc.Text()
			_ = cmd.Process.Kill()
			werr := cmd.Wait()
			readyCh <- fmt.Errorf("memory_load failed before ready (line=%q, err=%v): %s", got, werr, strings.TrimSpace(stderr.String()))
			doneCh <- doneMsg{err: werr}
			return
		}
		readyCh <- nil
		var line2 string
		if sc.Scan() {
			line2 = strings.TrimSpace(sc.Text())
		}
		doneCh <- doneMsg{line2, cmd.Wait()}
	}()
	if err := <-readyCh; err != nil {
		return "", 0, 0, err
	}
	flockOut, flockErr := runFlockFn()
	select {
	case d := <-doneCh:
		done = true
		return "", 0, 0, fmt.Errorf("memory_load ended early: %v (%s)", d.err, strings.TrimSpace(stderr.String()))
	default:
	}
	_ = stdin.Close()
	d := <-doneCh
	done = true
	if flockErr != nil {
		return "", 0, 0, flockErr
	}
	if d.err != nil {
		return "", 0, 0, fmt.Errorf("memory_load failed: %w (%s)", d.err, strings.TrimSpace(stderr.String()))
	}
	if d.line == "" {
		return "", 0, 0, errors.New("memory_load ended early: it printed no result")
	}
	f := strings.Fields(d.line)
	if len(f) != 2 {
		return "", 0, 0, fmt.Errorf("memory_load output %q, want 2 fields", d.line)
	}
	moved, err1 := strconv.ParseUint(f[0], 10, 64)
	ns, err2 := strconv.ParseInt(f[1], 10, 64)
	if err1 != nil || err2 != nil || ns < 0 {
		return "", 0, 0, fmt.Errorf("invalid memory_load stats %q", d.line)
	}
	return flockOut, moved, ns, nil
}

func runLongProcess(parent context.Context, timeout time.Duration, env []string, bin string, args []string, opts extraOpts) (string, []longSample, int, bool, error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return "", nil, 0, false, err
	}
	memFn, clkFn := opts.sampleMem, opts.sampleClock
	if clkFn == nil {
		clkFn = sampleClockSysfs
	}
	stopCh, doneCh := make(chan struct{}), make(chan struct{})
	var samples []longSample
	failed, clockAvail := 0, false
	go func() {
		defer close(doneCh)
		ticker := time.NewTicker(opts.sampleInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				s := longSample{ElapsedNs: time.Since(start).Nanoseconds()}
				if vsz, rss, err := memFn(cmd.Process.Pid); err != nil {
					s.Failed, s.Error = true, err.Error()
					failed++
				} else {
					s.VSZKB, s.RSSKB = vsz, rss
				}
				s.EndNs = time.Since(start).Nanoseconds()
				if cmin, cmax, ok := clkFn(); ok {
					s.ClockMinKHz, s.ClockMaxKHz, clockAvail = cmin, cmax, true
				}
				samples = append(samples, s)
			}
		}
	}()
	werr := cmd.Wait()
	close(stopCh)
	<-doneCh
	if werr != nil {
		return "", samples, failed, clockAvail, fmt.Errorf("%s %v: %w: %s", filepath.Base(bin), args, werr, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), samples, failed, clockAvail, nil
}

func executeExtra(cfg config, opts extraOpts) (extraReport, error) {
	cores := physicalCores()
	threads, err := resolveExtraThreads(cfg.threads, cores, cfg.small)
	if err != nil {
		return extraReport{}, err
	}
	repoRoot, err := benchutil.FindRepoRoot()
	if err != nil {
		return extraReport{}, err
	}
	tmpDir, err := os.MkdirTemp("", "chidoli-parallel-extra-*")
	if err != nil {
		return extraReport{}, err
	}
	defer os.RemoveAll(tmpDir)

	cc := benchutil.CCompiler()
	flockCheckedBin, err := buildCProgram(cc, tmpDir, "flock_checked")
	if err != nil {
		return extraReport{}, fmt.Errorf("build flock_checked.c: %w", err)
	}
	var loadBin string
	if cfg.measure == "load" {
		if loadBin, err = buildCProgram(cc, tmpDir, "memory_load"); err != nil {
			return extraReport{}, fmt.Errorf("build memory_load.c: %w", err)
		}
	}
	chidoliBin, err := benchutil.BuildCompiler(repoRoot, tmpDir)
	if err != nil {
		return extraReport{}, err
	}

	buildFlockChi := func(frames int, tag string, capture bool) (string, []string, error) {
		ov := map[string]string{
			"num_birds": strconv.Itoa(cfg.birds), "part_size": strconv.Itoa(cfg.flockPart),
			"frames": strconv.Itoa(frames), "seed": strconv.FormatUint(cfg.seed, 10),
		}
		chiPath, err := writeChiFile(tmpDir, "flock.chi", "flock_"+tag+".chi", ov)
		if err != nil {
			return "", nil, err
		}
		outBin := filepath.Join(tmpDir, "flock_par_"+tag)
		if capture {
			out, flags, err := buildChiProgramCaptureCFlags(chidoliBin, cc, tmpDir, chiPath, outBin)
			if err != nil {
				return "", nil, fmt.Errorf("build flock.chi (%s): %v\n%s", tag, err, out)
			}
			return outBin, flags, nil
		}
		if out, err := buildChiProgram(chidoliBin, chiPath, outBin); err != nil {
			return "", nil, fmt.Errorf("build flock.chi (%s): %v\n%s", tag, err, out)
		}
		return outBin, nil, nil
	}
	cArgs := func(w, frames int) []string {
		return []string{strconv.Itoa(w), strconv.Itoa(cfg.flockPart), strconv.Itoa(cfg.birds), strconv.Itoa(frames), strconv.Itoa(cfg.spin), strconv.FormatUint(cfg.seed, 10)}
	}
	sideOrder := func(i int) []string {
		if len(cfg.sides) > 0 {
			return cfg.sides
		}
		if i%2 == 1 {
			return []string{"chidoli_parallel", "c_checked"}
		}
		return []string{"c_checked", "chidoli_parallel"}
	}
	runSide := func(side string, w, frames int, chiBin string, timeout time.Duration) (string, error) {
		if side == "chidoli_parallel" {
			return runCmdWithEnv(timeout, []string{"CHIDOLI_THREADS=" + strconv.Itoa(w)}, chiBin)
		}
		return runCmdWithEnv(timeout, nil, flockCheckedBin, cArgs(w, frames)...)
	}
	parseStats := func(out string, frames int, label string) (frameStats, error) {
		ft, h, s, err := parseUniformWorkloadOutput(out, frames, true)
		if err != nil {
			return frameStats{}, fmt.Errorf("%s parse: %w", label, err)
		}
		return makeFrameStats(ft, h, s), nil
	}

	runParsed := func(side string, w, frames int, chiBin string, timeout time.Duration, label string) (frameStats, error) {
		out, err := runSide(side, w, frames, chiBin, timeout)
		if err != nil {
			return frameStats{}, fmt.Errorf("%s: %w", label, err)
		}
		return parseStats(out, frames, label)
	}

	rep := extraReport{
		Date: time.Now().Format(time.RFC3339), Commit: benchutil.CmdFirstLine("git", "-C", repoRoot, "rev-parse", "HEAD"),
		Dirty: worktreeDirty(repoRoot), CCompiler: cc, CCompilerVersion: benchutil.CmdFirstLine(cc, "--version"),
		CFlags: append(slices.Clone(cCompileFlags), "-lm"), ChidoliCompiler: "chidoli (./compiler/cmd/chidoli)",
		ChidoliFlags: []string{"build", "--no-cache"}, OS: runtime.GOOS, Arch: runtime.GOARCH,
		System: benchutil.CmdFirstLine("uname", "-sr"), CPU: benchutil.CPUModel(), Cores: cores,
		HardwareThreads: runtime.NumCPU(), Measure: cfg.measure, Small: cfg.small, Seed: cfg.seed,
		Birds: cfg.birds, FlockPart: cfg.flockPart, Spin: cfg.spin, Threads: threads, Sides: cfg.sides,
	}

	// From here on an error keeps what was measured before it.
	var entries []extraResultEntry
	abort := func(err error) (extraReport, error) {
		rep.Aborted = err.Error()
		if len(entries) > 0 {
			if merr := checkExtraResults(entries); merr != nil {
				rep.Mismatch = merr.Error()
			}
		}
		return rep, err
	}
	switch cfg.measure {
	case "delays":
		frames := opts.delaysFrames
		chiBin, cflags, err := buildFlockChi(frames, "delays", true)
		if err != nil {
			return abort(err)
		}
		rep.ChidoliParallelCFlags = cflags
		timeout := max(cfg.timeout, 60*time.Minute)
		for i, w := range threads {
			for _, side := range sideOrder(i) {
				started := time.Now().Format(time.RFC3339)
				st, err := runParsed(side, w, frames, chiBin, timeout, fmt.Sprintf("delays %s (W=%d)", side, w))
				if err != nil {
					return abort(err)
				}
				rep.Delays = append(rep.Delays, delaysRun{side, w, started, st})
				entries = append(entries, extraResultEntry{fmt.Sprintf("%s@%dT", side, w), st.Hash, st.SumBits, frames})
			}
		}

	case "load":
		frames := opts.loadFrames
		chiBin, cflags, err := buildFlockChi(frames, "load", true)
		if err != nil {
			return abort(err)
		}
		rep.ChidoliParallelCFlags = cflags
		timeout := max(cfg.timeout, 20*time.Minute)
		for i, w := range threads {
			for _, side := range sideOrder(i) {
				started := time.Now().Format(time.RFC3339)
				alone, err := runParsed(side, w, frames, chiBin, timeout, fmt.Sprintf("load alone %s (W=%d)", side, w))
				if err != nil {
					return abort(err)
				}
				outL, moved, ns, err := runMemoryLoad(loadBin, opts.loadArrayBytes, func() (string, error) {
					return runSide(side, w, frames, chiBin, timeout)
				})
				if err != nil {
					return abort(fmt.Errorf("load loaded %s (W=%d): %w", side, w, err))
				}
				loaded, err := parseStats(outL, frames, fmt.Sprintf("load loaded %s (W=%d)", side, w))
				if err != nil {
					return abort(err)
				}
				ratio, gbs := 0.0, 0.0
				if alone.MedianUs > 0 {
					ratio = loaded.MedianUs / alone.MedianUs
				}
				if ns > 0 {
					gbs = float64(moved) / float64(ns)
				}
				rep.Load = append(rep.Load, loadPair{side, w, started, alone, loaded, ratio, moved, ns, gbs})
				entries = append(entries,
					extraResultEntry{fmt.Sprintf("%s@%dT(alone)", side, w), alone.Hash, alone.SumBits, frames},
					extraResultEntry{fmt.Sprintf("%s@%dT(loaded)", side, w), loaded.Hash, loaded.SumBits, frames},
				)
			}
		}

	case "long":
		rep.Minutes = cfg.minutes
		if opts.sampleMem == nil {
			bin, err := buildCProgram(cc, tmpDir, "memory_sample")
			if err != nil {
				return abort(fmt.Errorf("build memory_sample.c: %w", err))
			}
			opts.sampleMem = memSampler(bin)
			// Find out now, not after the run.
			if _, _, err := opts.sampleMem(os.Getpid()); err != nil {
				return abort(fmt.Errorf("the memory of a process cannot be read: %w", err))
			}
		}
		calibBin, cflags, err := buildFlockChi(opts.calibFrames, "calib", true)
		if err != nil {
			return abort(err)
		}
		rep.ChidoliParallelCFlags = cflags
		longBins := make(map[int]string)
		longTimeout := max(cfg.timeout, time.Duration(cfg.minutes)*opts.minuteDur*3+10*time.Minute)
		for i, w := range threads {
			sides := sideOrder(i)
			calibs := make(map[string]frameStats, 2)
			// Always both sides: their 200 frames are compared for every number of
			// threads, and the number of frames comes from the faster one.
			for _, side := range []string{"c_checked", "chidoli_parallel"} {
				st, err := runParsed(side, w, opts.calibFrames, calibBin, cfg.timeout, fmt.Sprintf("long calib %s (W=%d)", side, w))
				if err != nil {
					return abort(err)
				}
				calibs[side] = st
				entries = append(entries, extraResultEntry{fmt.Sprintf("%s@%dT(calib)", side, w), st.Hash, st.SumBits, opts.calibFrames})
			}
			minMed := min(calibs["c_checked"].MedianUs, calibs["chidoli_parallel"].MedianUs)
			if minMed <= 0 {
				return abort(fmt.Errorf("long calib (W=%d): non-positive median %.3f us", w, minMed))
			}
			longFrames := int(math.Ceil(float64(cfg.minutes) * (float64(opts.minuteDur) / float64(time.Microsecond)) / minMed * opts.frameMargin))
			if longFrames < 1 || longFrames > math.MaxInt32 {
				return abort(fmt.Errorf("long frames %d out of range for W=%d", longFrames, w))
			}
			chiLongBin, ok := longBins[longFrames]
			if !ok {
				if chiLongBin, _, err = buildFlockChi(longFrames, fmt.Sprintf("long_%d", longFrames), false); err != nil {
					return abort(err)
				}
				longBins[longFrames] = chiLongBin
			}
			for _, side := range sides {
				started := time.Now().Format(time.RFC3339)
				var out string
				var samples []longSample
				var failed int
				var clkAvail bool
				if side == "chidoli_parallel" {
					out, samples, failed, clkAvail, err = runLongProcess(runContext, longTimeout, []string{"CHIDOLI_THREADS=" + strconv.Itoa(w)}, chiLongBin, nil, opts)
				} else {
					out, samples, failed, clkAvail, err = runLongProcess(runContext, longTimeout, nil, flockCheckedBin, cArgs(w, longFrames), opts)
				}
				if err != nil {
					return abort(fmt.Errorf("long %s (W=%d): %w", side, w, err))
				}
				ft, h, s, err := parseUniformWorkloadOutput(out, longFrames, true)
				if err != nil {
					return abort(fmt.Errorf("long %s parse (W=%d): %w", side, w, err))
				}
				var totalUs float64
				for _, t := range ft {
					totalUs += t
				}
				mins, inc := bucketLongMinutes(ft, opts.minuteDur, samples)
				growth := checkMemGrowth(samples, opts.minuteDur, time.Duration(totalUs*float64(time.Microsecond)))
				rep.Failures = append(rep.Failures, longFailures(fmt.Sprintf("%s@%dT", side, w), len(mins), cfg.minutes, growth)...)
				cal := calibs[side]
				rep.Long = append(rep.Long, longRun{
					side, w, started, opts.calibFrames, cal.MedianUs, cal.Hash, cal.SumBits, cfg.minutes, longFrames,
					mins, inc, samples, failed, clkAvail, growth, h, s, ft,
				})
				entries = append(entries, extraResultEntry{fmt.Sprintf("%s@%dT(long)", side, w), h, s, longFrames})
			}
		}
	}

	if merr := checkExtraResults(entries); merr != nil {
		rep.Mismatch = merr.Error()
		return rep, merr
	}
	if len(rep.Failures) > 0 {
		return rep, fmt.Errorf("%w: %s", errCheckFailed, strings.Join(rep.Failures, "; "))
	}
	return rep, nil
}

func writeExtraJSON(path string, rep extraReport) error {
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func printExtraReport(w io.Writer, rep extraReport) error {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "# Parallel Benchmark Report (%s)\n\n- Date: %s\n- Commit: `%s` (%s)\n- C compiler: `%s` (%s)\n- C flags: `%s`\n- Chidoli compiler: `%s` (`%s`)\n",
		rep.Measure, rep.Date, rep.Commit, rep.Dirty, rep.CCompiler, rep.CCompilerVersion, strings.Join(rep.CFlags, " "), rep.ChidoliCompiler, strings.Join(rep.ChidoliFlags, " "))
	if len(rep.ChidoliParallelCFlags) > 0 {
		fmt.Fprintf(&buf, "- Chidoli C flags (parallel): `%s`\n", strings.Join(rep.ChidoliParallelCFlags, " "))
	}
	coresStr := "unknown"
	if rep.Cores > 0 {
		coresStr = strconv.Itoa(rep.Cores)
	}
	fmt.Fprintf(&buf, "- System: %s/%s (%s), %s\n- Cores / hardware threads: %s / %d\n- Flock: birds=%d, part=%d, seed=%d, spin=%d (C only), small=%t, threads=%v\n- Times: not judged (limits have not been set yet).\n",
		rep.OS, rep.Arch, rep.System, rep.CPU, coresStr, rep.HardwareThreads, rep.Birds, rep.FlockPart, rep.Seed, rep.Spin, rep.Small, rep.Threads)

	switch rep.Measure {
	case "delays":
		fmt.Fprintf(&buf, "\n## Rare delays\n\n| Variant | Threads | Frames | Median | 99%% | 99.9%% | Max | Max frame | Started | Hash |\n| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | --- | --- |\n")
		for _, r := range rep.Delays {
			fmt.Fprintf(&buf, "| %s | %d | %d | %s | %s | %s | %s | %d | %s | `%s` |\n",
				r.Variant, r.Threads, r.Frames, fmtFrameUs(r.MedianUs), fmtFrameUs(r.P99Us), fmtFrameUs(r.P999Us), fmtFrameUs(r.MaxUs), r.MaxFrame, r.Started, r.Hash)
		}
	case "load":
		fmt.Fprintf(&buf, "\n## Flock beside memory load\n\n| Variant | Threads | Alone med | Alone 99%% | Alone 99.9%% | Alone max | Loaded med | Loaded 99%% | Loaded 99.9%% | Loaded max | Med ratio | Load BW | Started |\n| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | --- |\n")
		for _, p := range rep.Load {
			fmt.Fprintf(&buf, "| %s | %d | %s | %s | %s | %s | %s | %s | %s | %s | %.3fx | %s | %s |\n",
				p.Variant, p.Threads, fmtFrameUs(p.Alone.MedianUs), fmtFrameUs(p.Alone.P99Us), fmtFrameUs(p.Alone.P999Us), fmtFrameUs(p.Alone.MaxUs),
				fmtFrameUs(p.Loaded.MedianUs), fmtFrameUs(p.Loaded.P99Us), fmtFrameUs(p.Loaded.P999Us), fmtFrameUs(p.Loaded.MaxUs), p.MedianRatio, fmtBandwidth(p.LoadGBs), p.Started)
		}
	case "long":
		for _, r := range rep.Long {
			fmt.Fprintf(&buf, "\n## Long run: %s (%d threads, %d frames)\n\n- Started: %s\n- Result: hash `%s`\n- Calibration: %d frames, median %s, hash `%s`\n- Complete minutes: %d (requested %d)\n- Reserved memory: %s\n- Samples: %d total, %d failed\n",
				r.Variant, r.Threads, r.Frames, r.Started, r.Hash, r.CalibFrames, fmtFrameUs(r.CalibMedianUs), r.CalibHash, len(r.Minutes), r.RequestedMinutes, r.MemGrowth.Detail, len(r.Samples), r.FailedSamples)
			if r.ClockAvailable {
				var cmin, cmax int64
				for _, s := range r.Samples {
					if s.ClockMinKHz > 0 && (cmin == 0 || s.ClockMinKHz < cmin) {
						cmin = s.ClockMinKHz
					}
					cmax = max(cmax, s.ClockMaxKHz)
				}
				fmt.Fprintf(&buf, "- Processor clock: %.2f - %.2f GHz\n", float64(cmin)/1e6, float64(cmax)/1e6)
			} else {
				fmt.Fprintf(&buf, "- Processor clock: the system does not tell it\n")
			}
			fmt.Fprintf(&buf, "\n| Minute | Frames | Median | 99.9%% | Max | Max frame | Reserved max | RSS max | Clock max |\n| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |\n")
			for _, m := range r.Minutes {
				vsz, rss := "-", "-"
				if m.VSZMaxKB > 0 {
					vsz = fmt.Sprintf("%d KiB", m.VSZMaxKB)
				}
				if m.RSSMaxKB > 0 {
					rss = fmt.Sprintf("%d KiB", m.RSSMaxKB)
				}
				clock := "-"
				if m.ClockMaxKHz > 0 {
					clock = fmt.Sprintf("%.2f GHz", float64(m.ClockMaxKHz)/1e6)
				}
				fmt.Fprintf(&buf, "| %d | %d | %s | %s | %s | %d | %s | %s | %s |\n",
					m.Minute, m.Frames, fmtFrameUs(m.MedianUs), fmtFrameUs(m.P999Us), fmtFrameUs(m.MaxUs), m.MaxFrame, vsz, rss, clock)
			}
			if r.Incomplete != nil {
				fmt.Fprintf(&buf, "\nIncomplete rest: %d frames, median %s, 99.9%% %s, max %s (frame %d)\n",
					r.Incomplete.Frames, fmtFrameUs(r.Incomplete.MedianUs), fmtFrameUs(r.Incomplete.P999Us), fmtFrameUs(r.Incomplete.MaxUs), r.Incomplete.MaxFrame)
			}
		}
	}
	if rep.Mismatch != "" {
		fmt.Fprintf(&buf, "\nResult mismatch: %s\n", rep.Mismatch)
	}
	if rep.Aborted != "" {
		fmt.Fprintf(&buf, "\nIncomplete: ended early by an error: %s\n", rep.Aborted)
	}
	for _, f := range rep.Failures {
		fmt.Fprintf(&buf, "\nFailure: %s\n", f)
	}
	_, err := buf.WriteTo(w)
	return err
}
