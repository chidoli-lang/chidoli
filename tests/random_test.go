package tests

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chidoli-lang/chidoli/interp"
)

const (
	defaultRandomSeed  uint64 = 1
	defaultRandomCount        = 20
)

type randomConfig struct {
	seed     uint64
	count    int
	only     int
	hasOnly  bool
	sanitize sanitizeMode
}

func parseRandomConfig() (randomConfig, error) {
	cfg := randomConfig{seed: defaultRandomSeed, count: defaultRandomCount}
	if v := os.Getenv("CHIDOLI_RANDOM_SEED"); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return cfg, fmt.Errorf("invalid CHIDOLI_RANDOM_SEED=%q: want non-negative integer", v)
		}
		cfg.seed = n
	}
	if v := os.Getenv("CHIDOLI_RANDOM_COUNT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return cfg, fmt.Errorf("invalid CHIDOLI_RANDOM_COUNT=%q: want integer >= 1", v)
		}
		cfg.count = n
	}
	if v := os.Getenv("CHIDOLI_RANDOM_ONLY"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return cfg, fmt.Errorf("invalid CHIDOLI_RANDOM_ONLY=%q: want non-negative integer", v)
		}
		cfg.only, cfg.hasOnly = n, true
	}
	san, err := parseSanitizeEnv()
	if err != nil {
		return cfg, err
	}
	cfg.sanitize = san
	return cfg, nil
}

// validStopCodeList lists all stop codes of rule 11.2 that a program without
// replay (18.4) can give. validStopCodes is built from this list.
var validStopCodeList = []string{
	"R0101", "R0102", "R0103", "R0104",
	"R0201", "R0301", "R0401",
	"R0501", "R0502", "R0503", "R0504", "R0505",
	"R0506", "R0507", "R0508", "R0509", "R0510",
}

var validStopCodes = func() map[string]bool {
	m := make(map[string]bool, len(validStopCodeList))
	for _, c := range validStopCodeList {
		m[c] = true
	}
	return m
}()

var (
	stopPrefixRe            = regexp.MustCompile(`^stop\[(R[0-9]{4})\] `)
	stopLocMsgRe            = regexp.MustCompile(`^[1-9][0-9]*:[1-9][0-9]*: .+$`)
	siblingCallRe           = regexp.MustCompile(`fn0\(mut (v[0-9]+)\.f0, (v[0-9]+)\.f1,`)
	mixedFnDeclRe           = regexp.MustCompile(`^(?:export "[^"]+" )?fn (fn[0-9]+)\(([^)]+)\)`)
	mixedCallExprRe         = regexp.MustCompile(`(wrapping_add|wrapping_sub|select\(| \^ | \+ | - | \* )`)
	posInfExprRe            = regexp.MustCompile(`(?:^|[^-0-9.])1\.0 / 0\.0(?:[^0-9eE.]|$)`)
	filledCallRe            = regexp.MustCompile(`(?:^|[^A-Za-z0-9_])filled\(`)
	soaArrRe                = regexp.MustCompile(`\bsoa \[[0-9A-Za-z_]+\]`)
	soaSliceRe              = regexp.MustCompile(`\bsoa \[\]`)
	soaSliceAllocRe         = regexp.MustCompile(`\bsoa \[\]([A-Za-z_][A-Za-z0-9_]*)\s*=\s*alloc_(?:zeroed|filled)\([^,]+,\s*([0-9]+)`)
	soaZeroLenRe            = regexp.MustCompile(`\bsoa \[0\]|:\s*soa \[\][A-Za-z0-9_]+\s*=\s*alloc_(?:zeroed|filled)\([^,]+,\s*0\b`)
	soaVarDeclRe            = regexp.MustCompile(`(?:(?:let|var)\s+([a-zA-Z_][a-zA-Z0-9_]*)\s*:\s*soa \[|([a-zA-Z_][a-zA-Z0-9_]*):\s*(?:(?:ref|mut)\s+)?soa \[)`)
	u8PrefixAllocRe         = regexp.MustCompile(`:\s*\[\]u8\s*=\s*alloc_zeroed\([^,]+,\s*([1-9][0-9]*)\)`)
	vecVarDeclRe            = regexp.MustCompile(`(?:(?:let|var)\s+([a-zA-Z_][a-zA-Z0-9_]*)\s*:\s*Vec[234]\b|([a-zA-Z_][a-zA-Z0-9_]*):\s*(?:(?:ref|mut)\s+)?Vec[234]\s*(?:[,)]|$))`)
	dotCallRe               = regexp.MustCompile(`\bdot\(`)
	crossCallRe             = regexp.MustCompile(`\bcross\(`)
	sqrtCallRe              = regexp.MustCompile(`\bsqrt\(`)
	swizzleSuffixRe         = regexp.MustCompile(`\.([xyzw]{2,4})\b`)
	stopLineColRe           = regexp.MustCompile(`^stop\[R[0-9]{4}\] [^:]+:([1-9][0-9]*):([1-9][0-9]*):`)
	untypedAllocFilledLetRe = regexp.MustCompile(`(?:^|\n)[ \t]*let\s+[A-Za-z_][A-Za-z0-9_]*\s*=\s*alloc_filled\(`)
	untypedAllocFilledVarRe = regexp.MustCompile(`(?:^|\n)[ \t]*var\s+[A-Za-z_][A-Za-z0-9_]*\s*=\s*alloc_filled\(`)
	typedAllocFilledRe      = regexp.MustCompile(`(?:^|\n)[ \t]*(?:let|var)\s+[A-Za-z_][A-Za-z0-9_]*\s*:\s*\[\][^=\n]*=\s*alloc_filled\(`)
	exportStartRe           = regexp.MustCompile(`(?m)^export "[^"]+"$`)
	exportFnRe              = regexp.MustCompile(`(?m)^(?:pub )?export "[^"]+" fn ([A-Za-z_][A-Za-z0-9_]*)\(`)
)

// wholeNumberRe matches tok as a whole numeric token (or float expression of
// whole numeric tokens), not as a substring of a larger number or identifier.
func wholeNumberRe(tok string) *regexp.Regexp {
	left := `(?:^|[^A-Za-z0-9_.-])`
	if strings.HasPrefix(tok, "-") {
		left = `(?:^|[^A-Za-z0-9_.])`
	}
	return regexp.MustCompile(left + regexp.QuoteMeta(tok) + `(?:$|[^A-Za-z0-9_.])`)
}

// validateStopLine checks that line is a single valid 13.2 stop line naming
// one of allowedFiles and carrying a rule 11.2 stop code.
func validateStopLine(impl, line string, allowedFiles []string) (string, error) {
	m := stopPrefixRe.FindStringSubmatchIndex(line)
	if m == nil {
		return "", fmt.Errorf("%s: stderr is not a valid 13.2 stop line for %q: %q", impl, strings.Join(allowedFiles, ", "), line)
	}
	code := line[m[2]:m[3]]
	if !validStopCodes[code] {
		return "", fmt.Errorf("%s: stderr has unknown stop code %q (rule 11.2): %q", impl, code, line)
	}
	rest := line[m[1]:]
	for _, fn := range allowedFiles {
		if afterFile, ok := strings.CutPrefix(rest, fn+":"); ok && stopLocMsgRe.MatchString(afterFile) {
			return code, nil
		}
	}
	return "", fmt.Errorf("%s: stderr is not a valid 13.2 stop line for %q: %q", impl, strings.Join(allowedFiles, ", "), line)
}

// validateRandomRun checks that a single execution of a generated program
// ended cleanly or stopped uncaught (exit 101) for fileName carrying rule 11.2
// stop codes. When allowCaught is true, caught 13.2 stop lines are allowed
// before exit 0 or before the uncaught stop on exit 101 (34.6); when false,
// exit 0 requires empty stderr and exit 101 requires a single stop line.
// It returns the uncaught stop code (empty on exit 0).
func validateRandomRun(impl string, res execResult, allowCaught bool, fileName string) (string, error) {
	return validateRandomRunFiles(impl, res, allowCaught, fileName)
}

// validateRandomRunFiles is like validateRandomRun, accepting 13.2 stop lines
// naming any of allowedFiles (for multi-module programs, 23.15).
func validateRandomRunFiles(impl string, res execResult, allowCaught bool, allowedFiles ...string) (string, error) {
	if isASanReport(res.stderr) {
		return "", fmt.Errorf("%s: AddressSanitizer report (exit=%d):\n%s", impl, res.exitCode, firstLines(res.stderr, 10))
	}
	if res.timedOut {
		return "", fmt.Errorf("%s: timed out", impl)
	}
	if res.startErr != nil {
		return "", fmt.Errorf("%s: did not run to its end: %v", impl, res.startErr)
	}
	switch res.exitCode {
	case 0:
		if res.stderr == "" {
			return "", nil
		}
		if !allowCaught {
			return "", fmt.Errorf("%s: exit 0 with non-empty stderr and no attempt: %q", impl, res.stderr)
		}
		lines, err := splitStderrLines(res.stderr)
		if err != nil {
			return "", fmt.Errorf("%s: exit 0 with invalid stderr: %v", impl, err)
		}
		for _, line := range lines {
			if _, err := validateStopLine(impl, line, allowedFiles); err != nil {
				return "", fmt.Errorf("exit 0: %w", err)
			}
		}
		return "", nil
	case 101:
		lines, err := splitStderrLines(res.stderr)
		if err != nil {
			return "", fmt.Errorf("%s: exit 101 with invalid stderr: %v", impl, err)
		}
		if !allowCaught && len(lines) != 1 {
			return "", fmt.Errorf("%s: exit 101 with %d stop lines and no attempt, want 1: %q", impl, len(lines), res.stderr)
		}
		var lastCode string
		for _, line := range lines {
			code, err := validateStopLine(impl, line, allowedFiles)
			if err != nil {
				return "", fmt.Errorf("exit 101: %w", err)
			}
			lastCode = code
		}
		return lastCode, nil
	default:
		return "", fmt.Errorf("%s: unexpected exit code %d (want 0 or 101), stderr[1]=%q", impl, res.exitCode, firstLine(res.stderr))
	}
}

// normalizeStopLine keeps stop[CODE] path:line:col: (rule 12.5 and D23 allow
// the message text after the column to differ between compiler and interpreter).
func normalizeStopLine(line string) string {
	if !strings.HasPrefix(line, "stop[") {
		return line
	}
	for i, colons := 0, 0; i < len(line); i++ {
		if line[i] == ':' {
			colons++
			if colons == 3 {
				return line[:i+1]
			}
		}
	}
	return line
}

// normalizeStopLines normalizes every stop line in stderr in order (D23, 34.6).
func normalizeStopLines(stderr string) string {
	if stderr == "" {
		return ""
	}
	lines := strings.Split(strings.TrimSuffix(stderr, "\n"), "\n")
	for i, line := range lines {
		lines[i] = normalizeStopLine(strings.TrimSuffix(line, "\r"))
	}
	return strings.Join(lines, "\n")
}

// hasAttempt reports whether any file in a generated program contains an
// attempt expression, which is the only way a stop can be caught (34.4).
func hasAttempt(files map[string]string) bool {
	for _, src := range files {
		if strings.Contains(src, "attempt(") {
			return true
		}
	}
	return false
}

// compareRandomRuns validates compiler and interpreter runs and compares exit
// code, standard output, and every stop line up to the column in order (12.5,
// 34.6, D23). It also checks that programs without attempts have no caught
// stop lines (34.4).
func compareRandomRuns(cRes, iRes execResult, files map[string]string, allowedFiles ...string) error {
	allowCaught := hasAttempt(files)
	if _, err := validateRandomRunFiles("compiler", cRes, allowCaught, allowedFiles...); err != nil {
		return fmt.Errorf("invalid run: %w", err)
	}
	if _, err := validateRandomRunFiles("interp", iRes, allowCaught, allowedFiles...); err != nil {
		return fmt.Errorf("invalid run: %w", err)
	}
	if cRes.exitCode != iRes.exitCode || cRes.stdout != iRes.stdout ||
		normalizeStopLines(cRes.stderr) != normalizeStopLines(iRes.stderr) {
		return fmt.Errorf("mismatch\ncompiler: exit=%d stderr=%q\ninterp:   exit=%d stderr=%q\nstdout diff (want=interp, got=compiler):\n%s",
			cRes.exitCode, cRes.stderr, iRes.exitCode, iRes.stderr, diffOutput(iRes.stdout, cRes.stdout))
	}
	return nil
}

func TestRandomDifferential(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping random differential tests in -short mode")
	}
	cfg, err := parseRandomConfig()
	if err != nil {
		t.Fatal(err)
	}
	const (
		compilerDir = "../compiler/cmd/chidoli"
		interpDir   = "../interp/cmd/interp"
	)
	requireImplDir(t, "compiler", compilerDir)
	requireImplDir(t, "interpreter", interpDir)

	compBin := buildImpl(t, compilerDir, "chidoli")
	interpBin := buildImpl(t, interpDir, "interp")
	compRunner := testRunner{kind: implCompiler, bin: compBin, timeout: processTimeout, sanitize: cfg.sanitize}
	interpRunner := testRunner{kind: implInterp, bin: interpBin, timeout: processTimeout}

	indices := []int{cfg.only}
	if !cfg.hasOnly {
		indices = make([]int, cfg.count)
		for i := range indices {
			indices[i] = i
		}
	}
	// The programs of random_checks_test.go reach checks of 12.10 that a compiler
	// may leave out or must keep (15.7): one per index, and at least one for
	// every required case.
	checks := indices
	if !cfg.hasOnly {
		checks = make([]int, checksProgramCount(cfg.count))
		for i := range checks {
			checks[i] = i
		}
	}
	// Two-module programs with generics and maps, and programs with attempts,
	// run on every fourth index (or on the single index named by
	// CHIDOLI_RANDOM_ONLY) so nightly runs stay fast.
	everyFourth := indices
	if !cfg.hasOnly {
		everyFourth = nil
		for _, idx := range indices {
			if idx%4 == 0 {
				everyFourth = append(everyFourth, idx)
			}
		}
	}
	for _, kind := range []string{"idx", "checks", "mod", "attempt"} {
		for _, idx := range map[string][]int{"idx": indices, "checks": checks, "mod": everyFourth, "attempt": everyFourth}[kind] {
			t.Run(fmt.Sprintf("seed_%d/%s_%d", cfg.seed, kind, idx), func(t *testing.T) {
				t.Parallel()
				switch kind {
				case "mod":
					p := generateRandomModuleProgram(cfg.seed, idx)
					runRandomDifferentialFiles(t, cfg, compRunner, interpRunner, idx,
						map[string]string{"main.chi": p.mainSrc, p.modFile: p.modSrc},
						"main.chi", []string{"main.chi", p.modFile})
				case "checks":
					src, fileName := generateChecksProgram(cfg.seed, idx), fmt.Sprintf("checks_%d.chi", idx)
					runRandomDifferential(t, cfg, compRunner, interpRunner, idx, src, fileName)
				case "attempt":
					src, fileName := generateRandomAttemptProgram(cfg.seed, idx), fmt.Sprintf("attempt_%d.chi", idx)
					runRandomDifferential(t, cfg, compRunner, interpRunner, idx, src, fileName)
				default:
					src, fileName := generateRandomProgram(cfg.seed, idx), fmt.Sprintf("rand_%d.chi", idx)
					runRandomDifferential(t, cfg, compRunner, interpRunner, idx, src, fileName)
				}
			})
		}
	}
}

// runRandomDifferential builds and runs one generated program with the
// compiler and the interpreter and compares them (rule 12.5).
func runRandomDifferential(t *testing.T, cfg randomConfig, compRunner, interpRunner testRunner, idx int, src, fileName string) {
	runRandomDifferentialFiles(t, cfg, compRunner, interpRunner, idx,
		map[string]string{fileName: src}, fileName, []string{fileName})
}

func formatProgramFiles(files map[string]string, fileOrder []string) string {
	if len(fileOrder) == 1 {
		return files[fileOrder[0]]
	}
	var b strings.Builder
	for i, fn := range fileOrder {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "--- %s ---\n%s", fn, files[fn])
	}
	return b.String()
}

// runRandomDifferentialFiles builds and runs a single- or multi-file generated
// program with the compiler and the interpreter and compares them (12.5, 23.15).
func runRandomDifferentialFiles(t *testing.T, cfg randomConfig, compRunner, interpRunner testRunner, idx int, files map[string]string, mainFile string, fileOrder []string) {
	workDir := t.TempDir()
	for _, fn := range fileOrder {
		if err := os.WriteFile(filepath.Join(workDir, fn), []byte(files[fn]), 0o644); err != nil {
			t.Fatalf("writing %s: %v", fn, err)
		}
	}
	repro := fmt.Sprintf("CC=%q CHIDOLI_SANITIZE=%q CHIDOLI_RANDOM_SEED=%d CHIDOLI_RANDOM_ONLY=%d go test -v -run %q ./tests/",
		os.Getenv("CC"), os.Getenv("CHIDOLI_SANITIZE"), cfg.seed, idx, t.Name())
	if len(fileOrder) == 1 {
		wantChecks, err := predictChecks(files[mainFile], mainFile)
		if err != nil {
			t.Fatalf("predictChecks (seed=%d, index=%d)\nreproduce: %s\n%v\nprogram:\n%s",
				cfg.seed, idx, repro, err, formatProgramFiles(files, fileOrder))
		}
		chkRes := compRunner.execCmd(workDir, compRunner.bin, "check", "--checks", mainFile)
		if err := compRunner.checkExecOK(chkRes, 0, "check --checks", nil); err != nil {
			t.Fatalf("check --checks (seed=%d, index=%d)\nreproduce: %s\n%v\nprogram:\n%s",
				cfg.seed, idx, repro, err, formatProgramFiles(files, fileOrder))
		}
		if chkRes.stderr != "" {
			t.Fatalf("check --checks stderr (seed=%d, index=%d)\nreproduce: %s\n%q\nprogram:\n%s",
				cfg.seed, idx, repro, chkRes.stderr, formatProgramFiles(files, fileOrder))
		}
		if err := compareChecksOutput(chkRes.stdout, wantChecks); err != nil {
			t.Fatalf("check --checks mismatch (seed=%d, index=%d)\nreproduce: %s\n%v\nprogram:\n%s",
				cfg.seed, idx, repro, err, formatProgramFiles(files, fileOrder))
		}
	}
	exePath, err := compRunner.buildCompiledExe(workDir, mainFile)
	if err != nil {
		t.Fatalf("compiler rejected generated program (seed=%d, index=%d)\nreproduce: %s\n%v\nprogram:\n%s",
			cfg.seed, idx, repro, err, formatProgramFiles(files, fileOrder))
	}
	cRes := compRunner.runCompiledExe(workDir, exePath)
	iRes := interpRunner.execCmd(workDir, interpRunner.bin, mainFile, "--virtual-clock")
	err = compareRandomRuns(cRes, iRes, files, fileOrder...)
	if err != nil {
		t.Fatalf("(seed=%d, index=%d)\nreproduce: %s\n%v\nprogram:\n%s",
			cfg.seed, idx, repro, err, formatProgramFiles(files, fileOrder))
	}
}

func TestRandomConfigValidation(t *testing.T) {
	for _, k := range []string{"CHIDOLI_RANDOM_SEED", "CHIDOLI_RANDOM_COUNT", "CHIDOLI_RANDOM_ONLY", "CHIDOLI_SANITIZE"} {
		t.Setenv(k, "")
	}
	if cfg, err := parseRandomConfig(); err != nil || cfg.seed != defaultRandomSeed || cfg.count != defaultRandomCount || cfg.hasOnly || cfg.sanitize != sanitizeNone {
		t.Fatalf("defaults: got (%+v, %v)", cfg, err)
	}
	for _, tc := range []struct{ k, v string }{
		{"CHIDOLI_RANDOM_SEED", "-1"}, {"CHIDOLI_RANDOM_SEED", "abc"},
		{"CHIDOLI_RANDOM_COUNT", "0"}, {"CHIDOLI_RANDOM_COUNT", "-5"},
		{"CHIDOLI_RANDOM_ONLY", "-1"}, {"CHIDOLI_RANDOM_ONLY", "x"},
		{"CHIDOLI_SANITIZE", "yes"},
	} {
		t.Run(tc.k+"="+tc.v, func(t *testing.T) {
			t.Setenv(tc.k, tc.v)
			if _, err := parseRandomConfig(); err == nil {
				t.Fatalf("expected error for %s=%q", tc.k, tc.v)
			}
		})
	}
}

func TestRandomGeneratorProperties(t *testing.T) {
	for i := 0; i < 10; i++ {
		if generateRandomProgram(42, i) != generateRandomProgram(42, i) {
			t.Fatalf("non-deterministic output for seed=42 index=%d", i)
		}
	}
	if generateRandomProgram(1, 0) == generateRandomProgram(1, 1) {
		t.Fatal("expected distinct programs for different indices")
	}

	const sampleN = 300
	required := []string{
		"i8", "i16", "i32", "i64", "u8", "u16", "u32", "u64", "f32", "f64", "bool",
		" + ", " - ", " * ", " / ", " % ", " & ", " | ", " ^ ", " << ", " >> ",
		" == ", " != ", " < ", " <= ", " > ", " >= ", " and ", " or ", "not ", "~",
		"wrapping_add(", "wrapping_sub(", "wrapping_mul(", "wrapping_neg(", "wrapping_shl(",
		"struct ", "[2][g_len]", "copy(", "zeroed()", "select(", ".len",
		"+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<=", ">>=",
		"if ", "} else if ", "} else {", "for ", " in 0..", "for {", "break", "continue",
		"fn f0(", "-> ", "let g_len: i64 = g_base + 1", "print(",
		"arena ", "alloc_zeroed(", "alloc_filled(", "alloc_list(",
		"append(", "clear(", "copy_string(", "is_utf8(",
		"ref ", "mut ", "ref [][g_len]", "List[", "[]", ": str ", `\u{`, `""`, // ": str ", not "struct"
	}
	requiredWhole := []struct {
		name string
		re   *regexp.Regexp
	}{
		{"0.0 / 0.0", wholeNumberRe("0.0 / 0.0")},
		{"-1.0 / 0.0", wholeNumberRe("-1.0 / 0.0")},
		{"1.0 / 0.0", posInfExprRe},
		{"-0.0", wholeNumberRe("-0.0")},
		{"filled(", filledCallRe},
	}
	wantIntBounds := []string{
		"i8:-128", "i8:127",
		"i16:-32768", "i16:32767",
		"i32:-2147483648", "i32:2147483647",
		"i64:-9223372036854775808", "i64:9223372036854775807",
		"u8:0", "u8:255",
		"u16:0", "u16:65535",
		"u32:0", "u32:4294967295",
		"u64:0", "u64:18446744073709551615",
	}
	seenIntBounds := make(map[string]bool, len(wantIntBounds))
	seen := make([]bool, len(required))
	seenWhole := make([]bool, len(requiredWhole))
	progs := make([]string, sampleN)
	stats := make([]genStats, sampleN)
	structVariety := newProgramVarietyStats()
	viewsVariety := newProgramVarietyStats()
	var siblingFieldCalls, mixedModeCalls int
	var untypedAllocFilledLet, untypedAllocFilledVar, typedAllocFilled int
	var exportStructProgs, exportViewsProgs, exportStructFns, exportViewsFns int
	var totCov genCoverage
	var totV005 emittedV005
	for i := 0; i < sampleN; i++ {
		var st genStats
		progs[i], st = generateRandomProgramWithStats(1, i)
		stats[i] = st
		totCov.add(st.cov)
		totV005.add(countEmittedV005(progs[i]))
		for j, tok := range required {
			if !seen[j] && strings.Contains(progs[i], tok) {
				seen[j] = true
			}
		}
		for j, req := range requiredWhole {
			if !seenWhole[j] && req.re.MatchString(progs[i]) {
				seenWhole[j] = true
			}
		}
		if len(seenIntBounds) < len(wantIntBounds) {
			collectTypedIntBounds(t, progs[i], wantIntBounds, seenIntBounds)
		}
		if hasSiblingFieldCall(progs[i]) {
			siblingFieldCalls++
		}
		if hasMixedModeExprCall(progs[i]) {
			mixedModeCalls++
		}
		untypedAllocFilledLet += len(untypedAllocFilledLetRe.FindAllStringIndex(progs[i], -1))
		untypedAllocFilledVar += len(untypedAllocFilledVarRe.FindAllStringIndex(progs[i], -1))
		typedAllocFilled += len(typedAllocFilledRe.FindAllStringIndex(progs[i], -1))
		if exportStartRe.MatchString(progs[i]) {
			nExp := 0
			for _, m := range exportFnRe.FindAllStringSubmatch(progs[i], -1) {
				// lanes_step is exported in every structured program with exports.
				if m[1] != "lanes_step" {
					nExp++
				}
			}
			if nExp > 0 {
				if i%2 == 0 && i%8 != 0 {
					exportStructProgs++
					exportStructFns += nExp
				} else if i%2 == 1 {
					exportViewsProgs++
					exportViewsFns += nExp
				}
			}
		}
		switch {
		case i%2 == 1:
			viewsVariety.record(measureProgramVariety(progs[i]))
		case i%8 != 0:
			structVariety.record(measureProgramVariety(progs[i]))
		}
	}
	structVariety.logAndCheck(t, "structured", programVarietyDemand{
		wantProgs:      sampleN/2 - (sampleN+7)/8,
		minAvgStmts:    600,
		minStmtSpread:  150,
		minFuncs:       6,
		minAvgFuncs:    25,
		requireFnRange: true,
		minStructs:     1,
		minMaxStructs:  3,
		minAvgStructs:  1.8,
		minGlobals:     3,
		requireGlRange: true,
		minMaxNest:     4,
	})
	viewsVariety.logAndCheck(t, "views", programVarietyDemand{
		wantProgs:      sampleN / 2,
		minAvgStmts:    120,
		minStmtSpread:  50,
		minFuncs:       5,
		minAvgFuncs:    5,
		requireFnRange: true,
		minStructs:     2,
		minMaxStructs:  2,
		minAvgStructs:  2.0,
		minGlobals:     3,
		requireGlRange: true,
		minMaxNest:     3,
	})
	for j, tok := range required {
		if !seen[j] {
			t.Errorf("construct %q never appeared in %d programs", tok, sampleN)
		}
	}
	for j, req := range requiredWhole {
		if !seenWhole[j] {
			t.Errorf("whole expression %q never appeared in %d programs", req.name, sampleN)
		}
	}
	for _, want := range wantIntBounds {
		if !seenIntBounds[want] {
			t.Errorf("typed integer boundary %q never appeared in %d programs", want, sampleN)
		}
	}
	v005Items := totV005.items()
	var v005Summary []string
	for _, it := range v005Items {
		v005Summary = append(v005Summary, fmt.Sprintf("%s=%d", it.name, it.count))
		if it.count == 0 {
			t.Errorf("emitted construct %s never appeared in %d programs", it.name, sampleN)
		}
	}
	t.Logf("emitted v0.0.5 coverage over %d programs: %s", sampleN, strings.Join(v005Summary, ", "))
	if siblingFieldCalls == 0 {
		t.Errorf("sibling-field borrow call (mut v.f0 alongside v.f1) never appeared in %d programs", sampleN)
	}
	if mixedModeCalls == 0 {
		t.Errorf("mixed mut/ref/value call with expression value argument never appeared in %d programs", sampleN)
	}
	t.Logf("ordinary alloc_filled declarations (10.2) over %d programs: untyped_let=%d, untyped_var=%d, typed=%d",
		sampleN, untypedAllocFilledLet, untypedAllocFilledVar, typedAllocFilled)
	if untypedAllocFilledLet == 0 {
		t.Errorf("untyped let = alloc_filled(...) declaration (10.2) never appeared in %d programs", sampleN)
	}
	if untypedAllocFilledVar == 0 {
		t.Errorf("untyped var = alloc_filled(...) declaration (10.2) never appeared in %d programs", sampleN)
	}
	if typedAllocFilled == 0 {
		t.Errorf("typed let/var : []T = alloc_filled(...) declaration never appeared in %d programs", sampleN)
	}
	t.Logf("exported functions (35.1, 35.2) over %d programs: structured=%d (%d fns), views=%d (%d fns)",
		sampleN, exportStructProgs, exportStructFns, exportViewsProgs, exportViewsFns)
	if exportStructProgs == 0 || exportStructFns == 0 {
		t.Errorf("no structured program exported functions (35.1, 35.2) in %d programs", sampleN)
	}
	if exportViewsProgs == 0 || exportViewsFns == 0 {
		t.Errorf("no views program exported functions (35.1, 35.2) in %d programs", sampleN)
	}
	var covSummary []string
	for k, name := range covNames {
		covSummary = append(covSummary, fmt.Sprintf("%s=%d", name, totCov[k]))
		if totCov[k] == 0 {
			t.Errorf("generator never emitted %s in %d programs", name, sampleN)
		}
	}
	t.Logf("generator coverage over %d programs: %s", sampleN, strings.Join(covSummary, ", "))
	if testing.Short() {
		return
	}
	const (
		compilerDir = "../compiler/cmd/chidoli"
		interpDir   = "../interp/cmd/interp"
	)
	requireImplDir(t, "compiler", compilerDir)
	requireImplDir(t, "interpreter", interpDir)
	compBin := buildImpl(t, compilerDir, "chidoli")
	interpBin := buildImpl(t, interpDir, "interp")
	compRunner := testRunner{kind: implCompiler, bin: compBin, timeout: processTimeout}
	runner := testRunner{kind: implInterp, bin: interpBin, timeout: processTimeout}

	stopCodes := []string{"R0101", "R0102", "R0103", "R0104", "R0201", "R0301", "R0401", "R0501", "R0502", "R0503", "R0504", "R0505", "R0506"}
	stopCodeIndex := make(map[string]int, len(stopCodes))
	for k, code := range stopCodes {
		stopCodeIndex[code] = k
	}
	type poolStopCheck struct {
		cov  covKind
		code string
	}
	poolStopChecks := []poolStopCheck{
		{covPoolStopFull, "R0506"},
		{covPoolStopHandleAt, "R0201"},
		{covPoolStopRowsOOB, "R0201"},
		{covPoolStopNegCap, "R0501"},
		{covPoolStopNoFit, "R0503"},
		{covSoaStopNoFit, "R0503"},
		{covSoaStopBounds, "R0201"},
	}
	var stops, structStops, viewsStops, subtestsRan atomic.Int64
	var recFinVerified atomic.Int64
	var colBoundsStops atomic.Int64
	stopKinds := make([]atomic.Int64, len(stopCodes))
	poolStopReached := make([]atomic.Int64, len(poolStopChecks))
	spawned := 0
	t.Run("stop_share", func(t *testing.T) {
		for i := 0; i < sampleN; i++ {
			i := i
			spawned++
			t.Run(strconv.Itoa(i), func(t *testing.T) {
				subtestsRan.Add(1)
				t.Parallel()
				dir := t.TempDir()
				fn := fmt.Sprintf("p_%d.chi", i)
				if err := os.WriteFile(filepath.Join(dir, fn), []byte(progs[i]), 0o644); err != nil {
					t.Fatal(err)
				}
				checkRes := compRunner.execCmd(dir, compBin, "check", fn)
				if err := compRunner.checkExecOK(checkRes, 0, "check", nil); err != nil {
					t.Fatalf("compiler rejected generated program (seed=1, index=%d): %v\nprogram:\n%s", i, err, progs[i])
				}
				if checkRes.stderr != "" {
					t.Fatalf("compiler check wrote stderr (seed=1, index=%d): %q\nprogram:\n%s", i, checkRes.stderr, progs[i])
				}
				if err := checkFmtCheckClean(compRunner, dir, fn, []byte(progs[i])); err != nil {
					t.Fatalf("non-canonical layout (seed=1, index=%d): %v\nprogram:\n%s", i, err, progs[i])
				}
				res := runner.execCmd(dir, interpBin, fn, "--virtual-clock")
				code, err := validateRandomRun("interp", res, strings.Contains(progs[i], "attempt("), fn)
				if err != nil {
					t.Fatalf("seed=1 index=%d: %v\nprogram:\n%s", i, err, progs[i])
				}
				// Attempts write a line for each stop they catch. Only the last
				// one can be of the stop that ended the program.
				lines := strings.SplitAfter(res.stderr, "\n")
				endLine := lines[max(0, len(lines)-2)]
				if code != "" {
					stops.Add(1)
					if i%2 == 1 {
						viewsStops.Add(1)
					} else if i%8 != 0 {
						structStops.Add(1)
					}
					if k, ok := stopCodeIndex[code]; ok {
						stopKinds[k].Add(1)
					}
					if code == "R0201" && isColumnBoundsStop(progs[i], endLine) {
						colBoundsStops.Add(1)
					}
				}
				// The marker shows that the call was reached, also in a program that
				// stops later.
				if stats[i].cov[covRecFinite] > 0 {
					_, rest, reached := strings.Cut("\n"+res.stdout, "\n"+recFinMarker+"\n")
					switch {
					case !reached && code == "":
						t.Errorf("seed=1 index=%d: the finite recursion was not reached\nprogram:\n%s", i, progs[i])
					case reached && !strings.HasPrefix(rest, fmt.Sprintf("%d\n", stats[i].recFinWant)):
						t.Errorf("seed=1 index=%d: finite recursion did not give %d\nstdout:\n%s\nprogram:\n%s",
							i, stats[i].recFinWant, res.stdout, progs[i])
					case reached:
						recFinVerified.Add(1)
					}
				}
				builtPoolStop := -1
				for j, ps := range poolStopChecks {
					if stats[i].cov[ps.cov] > 0 {
						builtPoolStop = j
						break
					}
				}
				if builtPoolStop >= 0 {
					ps := poolStopChecks[builtPoolStop]
					wantLine, wantCol := stats[i].wantStopLine, stats[i].wantStopCol
					gotLine, gotCol, hasLoc := parseStopLineCol(endLine)
					if wantLine == 0 || wantCol == 0 {
						t.Errorf("seed=1 index=%d: generator did not record stop location for %s (%s)\nprogram:\n%s",
							i, covNames[ps.cov], ps.code, progs[i])
					} else if code != ps.code || !hasLoc || gotLine != wantLine || gotCol != wantCol {
						t.Errorf("seed=1 index=%d: built to reach %s (%s at %d:%d), got stop %q at %d:%d (stderr=%q)\nprogram:\n%s",
							i, covNames[ps.cov], ps.code, wantLine, wantCol, code, gotLine, gotCol, firstLine(endLine), progs[i])
					} else {
						poolStopReached[builtPoolStop].Add(1)
					}
				} else if stats[i].cov[covPoolStructDecl] > 0 {
					if code == "R0501" || code == "R0502" || code == "R0503" || code == "R0506" {
						t.Errorf("seed=1 index=%d: non-hazard pool setup stopped unexpectedly with %s\nprogram:\n%s",
							i, code, progs[i])
					}
				} else if stats[i].cov[covSoaExactArena] > 0 && code == "R0503" {
					t.Errorf("seed=1 index=%d: exact-size column arena stopped unexpectedly with R0503\nprogram:\n%s",
						i, progs[i])
				}
			})
		}
		if spawned != sampleN {
			t.Fatalf("spawned %d stop_share subtests, want %d", spawned, sampleN)
		}
	})
	if int(subtestsRan.Load()) < sampleN {
		t.Logf("skipping whole-run stop_share demands (%d/%d subtests selected by -run or -skip)", subtestsRan.Load(), sampleN)
		return
	}
	share := float64(stops.Load()) / float64(sampleN)
	structShare := float64(structStops.Load()) / float64(structVariety.progs)
	viewsShare := float64(viewsStops.Load()) / float64(viewsVariety.progs)
	var stopParts []string
	for k, code := range stopCodes {
		stopParts = append(stopParts, fmt.Sprintf("%s=%d", code, stopKinds[k].Load()))
	}
	t.Logf("stop share over %d programs: %d/%d (%.1f%%, structured=%d/%d %.1f%%, views=%d/%d %.1f%%) [%s]",
		sampleN, stops.Load(), sampleN, share*100,
		structStops.Load(), structVariety.progs, structShare*100,
		viewsStops.Load(), viewsVariety.progs, viewsShare*100,
		strings.Join(stopParts, " "))
	var poolStopParts []string
	for j, ps := range poolStopChecks {
		n := poolStopReached[j].Load()
		poolStopParts = append(poolStopParts, fmt.Sprintf("%s=%d", covNames[ps.cov], n))
		if n == 0 {
			t.Errorf("pool stop %s (%s) never reached in %d programs", covNames[ps.cov], ps.code, sampleN)
		}
	}
	t.Logf("pool stops reached over %d programs: %s", sampleN, strings.Join(poolStopParts, ", "))
	t.Logf("column bounds stops reached over %d programs: %d", sampleN, colBoundsStops.Load())
	if colBoundsStops.Load() == 0 {
		t.Errorf("stop at a bounds check of a column (R0201) never triggered in %d programs", sampleN)
	}
	if recFinVerified.Load() == 0 {
		t.Errorf("finite recursion result never verified in %d programs", sampleN)
	}
	if share < 0.15 || share > 0.40 {
		t.Fatalf("stop share %.1f%% out of [15%%, 40%%]", share*100)
	}
	if structShare < 0.40 || structShare > 0.75 {
		t.Errorf("structured stop share %.1f%% out of [40%%, 75%%]", structShare*100)
	}
	if viewsShare < 0.15 || viewsShare > 0.40 {
		t.Errorf("views stop share %.1f%% out of [15%%, 40%%]", viewsShare*100)
	}
	for k, code := range stopCodes {
		if stopKinds[k].Load() == 0 {
			t.Errorf("stop code %s never triggered in %d programs", code, sampleN)
		}
	}
}

type programVarietyStats struct {
	progs                              int
	totStmts, minStmts, maxStmts       int
	totFuncs, minFuncs, maxFuncs       int
	totStructs, minStructs, maxStructs int
	totGlobals, minGlobals, maxGlobals int
	maxNest                            int
}

type programVarietyDemand struct {
	wantProgs      int
	minAvgStmts    float64
	minStmtSpread  int
	minFuncs       int
	minAvgFuncs    float64
	requireFnRange bool
	minStructs     int
	minMaxStructs  int
	minAvgStructs  float64
	minGlobals     int
	requireGlRange bool
	minMaxNest     int
}

func newProgramVarietyStats() programVarietyStats {
	const inf = 1 << 30
	return programVarietyStats{
		minStmts:   inf,
		minFuncs:   inf,
		minStructs: inf,
		minGlobals: inf,
	}
}

func (v *programVarietyStats) record(stmts, funcs, structs, globals, nest int) {
	v.progs++
	v.totStmts += stmts
	v.totFuncs += funcs
	v.totStructs += structs
	v.totGlobals += globals
	v.minStmts = min(v.minStmts, stmts)
	v.maxStmts = max(v.maxStmts, stmts)
	v.minFuncs = min(v.minFuncs, funcs)
	v.maxFuncs = max(v.maxFuncs, funcs)
	v.minStructs = min(v.minStructs, structs)
	v.maxStructs = max(v.maxStructs, structs)
	v.minGlobals = min(v.minGlobals, globals)
	v.maxGlobals = max(v.maxGlobals, globals)
	v.maxNest = max(v.maxNest, nest)
}

func (v programVarietyStats) logAndCheck(t *testing.T, kind string, d programVarietyDemand) {
	t.Helper()
	if v.progs != d.wantProgs || v.progs == 0 {
		t.Fatalf("%s variety counted %d programs, want %d", kind, v.progs, d.wantProgs)
	}
	avgStmts := float64(v.totStmts) / float64(v.progs)
	avgFuncs := float64(v.totFuncs) / float64(v.progs)
	avgStructs := float64(v.totStructs) / float64(v.progs)
	avgGlobals := float64(v.totGlobals) / float64(v.progs)
	t.Logf("%s variety over %d programs: stmts=%d..%d (avg %.1f), funcs=%d..%d (avg %.1f), structs=%d..%d (avg %.1f), globals=%d..%d (avg %.1f), max nesting=%d",
		kind, v.progs, v.minStmts, v.maxStmts, avgStmts,
		v.minFuncs, v.maxFuncs, avgFuncs,
		v.minStructs, v.maxStructs, avgStructs,
		v.minGlobals, v.maxGlobals, avgGlobals, v.maxNest)
	if avgStmts < d.minAvgStmts {
		t.Errorf("%s avg stmts = %.1f, want >= %.1f", kind, avgStmts, d.minAvgStmts)
	}
	if v.maxStmts-v.minStmts < d.minStmtSpread {
		t.Errorf("%s stmt spread = %d (%d..%d), want >= %d", kind, v.maxStmts-v.minStmts, v.minStmts, v.maxStmts, d.minStmtSpread)
	}
	if v.minFuncs < d.minFuncs || avgFuncs < d.minAvgFuncs || (d.requireFnRange && v.maxFuncs <= v.minFuncs) {
		t.Errorf("%s funcs = %d..%d (avg %.1f), want min >= %d, avg >= %.1f, varied=%v",
			kind, v.minFuncs, v.maxFuncs, avgFuncs, d.minFuncs, d.minAvgFuncs, d.requireFnRange)
	}
	if v.minStructs < d.minStructs || v.maxStructs < d.minMaxStructs || avgStructs < d.minAvgStructs {
		t.Errorf("%s structs = %d..%d (avg %.1f), want min >= %d, max >= %d, avg >= %.1f",
			kind, v.minStructs, v.maxStructs, avgStructs, d.minStructs, d.minMaxStructs, d.minAvgStructs)
	}
	if v.minGlobals < d.minGlobals || (d.requireGlRange && v.maxGlobals <= v.minGlobals) {
		t.Errorf("%s globals = %d..%d, want min >= %d, varied=%v",
			kind, v.minGlobals, v.maxGlobals, d.minGlobals, d.requireGlRange)
	}
	if v.maxNest < d.minMaxNest {
		t.Errorf("%s max nesting = %d, want >= %d", kind, v.maxNest, d.minMaxNest)
	}
}

func measureProgramVariety(src string) (stmts, funcs, structs, globals, maxNest int) {
	inFn := false
	for _, line := range strings.Split(src, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" {
			continue
		}
		_, isFn := parseFnDeclHeader(line)
		switch {
		case strings.HasPrefix(line, "struct "):
			structs++
		case strings.HasPrefix(line, "let "):
			globals++
		case isFn:
			funcs++
			inFn = true
		case line == "}":
			inFn = false
		case inFn && !strings.HasPrefix(trim, "}"):
			stmts++
			indent := (len(line) - len(strings.TrimLeft(line, " "))) / 4
			if indent > maxNest {
				maxNest = indent
			}
		}
	}
	return stmts, funcs, structs, globals, maxNest
}

func hasSiblingFieldCall(src string) bool {
	for _, m := range siblingCallRe.FindAllStringSubmatch(src, -1) {
		if m[1] == m[2] {
			return true
		}
	}
	return false
}

func extractCallArgs(s string) ([]string, bool) {
	src := []byte(s)
	var args []string
	depth := 0
	start := 0
	for i := 0; i < len(src); {
		if end, ok := skipChidoliLiteralOrComment(src, i); ok {
			i = end
			continue
		}
		switch src[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth == 0 {
				if src[i] != ')' {
					return nil, false
				}
				tail := strings.TrimSpace(s[start:i])
				if tail != "" || len(args) > 0 {
					args = append(args, tail)
				}
				return args, true
			}
			depth--
		case ',':
			if depth == 0 {
				args = append(args, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
		i++
	}
	return nil, false
}

func isIdentByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

func hasMixedModeExprCall(src string) bool {
	mixedFns := map[string][]int{}
	lines := strings.Split(src, "\n")
	for _, line := range lines {
		m := mixedFnDeclRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		var hasMut, hasRef bool
		var valPositions []int
		for i, p := range strings.Split(m[2], ",") {
			p = strings.TrimSpace(p)
			_, typ, ok := strings.Cut(p, ":")
			if !ok {
				continue
			}
			typ = strings.TrimSpace(typ)
			switch {
			case strings.HasPrefix(typ, "mut "):
				hasMut = true
			case strings.HasPrefix(typ, "ref "):
				hasRef = true
			default:
				valPositions = append(valPositions, i)
			}
		}
		if hasMut && hasRef && len(valPositions) > 0 {
			mixedFns[m[1]] = valPositions
		}
	}
	if len(mixedFns) == 0 {
		return false
	}
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if _, ok := parseFnDeclHeader(trim); ok {
			continue
		}
		for fn, valPositions := range mixedFns {
			needle := fn + "("
			for off := 0; off < len(trim); {
				idx := strings.Index(trim[off:], needle)
				if idx < 0 {
					break
				}
				pos := off + idx
				off = pos + len(needle)
				if pos > 0 && isIdentByte(trim[pos-1]) {
					continue
				}
				args, ok := extractCallArgs(trim[off:])
				if !ok {
					continue
				}
				hasMutArg := false
				for _, arg := range args {
					if strings.HasPrefix(arg, "mut ") {
						hasMutArg = true
						break
					}
				}
				if !hasMutArg {
					continue
				}
				for _, vp := range valPositions {
					if vp < len(args) && mixedCallExprRe.MatchString(args[vp]) {
						return true
					}
				}
			}
		}
	}
	return false
}

func TestHasMixedModeExprCall(t *testing.T) {
	t.Parallel()
	const decl = "fn fn4(p0: mut i32, p1: ref []i32, p2: i32) -> i32 {\n    return p2\n}\n"
	if !hasMixedModeExprCall(decl + "fn main() {\n    let r = fn4(mut x, ys, z + 1)\n}\n") {
		t.Fatal("mixed-mode call with expression value argument rejected")
	}
	if !hasMixedModeExprCall(decl + "fn main() {\n    let r = fn4(mut x, ys, wrapping_add(a, b))\n}\n") {
		t.Fatal("mixed-mode call with wrapping_add value argument rejected")
	}
	if !hasMixedModeExprCall(decl + "fn main() {\n    let r = fn4(mut x, ys, ')' + z)\n}\n") {
		t.Fatal("mixed-mode call with byte literal containing ')' rejected")
	}
	if hasMixedModeExprCall(decl + "fn main() {\n    let r = fn4(mut x, ys, z) + 1\n}\n") {
		t.Fatal("expression after call unexpectedly matched value argument")
	}
	if hasMixedModeExprCall(decl + "fn main() {\n    let r = fn4(mut a[i + 1], ys, z)\n}\n") {
		t.Fatal("expression in earlier argument unexpectedly matched value argument")
	}
}

func TestValidateRandomRun(t *testing.T) {
	t.Parallel()
	const fn = "rand_0.chi"
	for _, allowCaught := range []bool{false, true} {
		if code, err := validateRandomRun("compiler", execResult{exitCode: 0}, allowCaught, fn); err != nil || code != "" {
			t.Fatalf("clean exit 0 (allowCaught=%v): got (%q, %v), want (\"\", nil)", allowCaught, code, err)
		}
		if code, err := validateRandomRun("interp", execResult{exitCode: 101, stderr: "stop[R0102] rand_0.chi:4:12: division by zero\n"}, allowCaught, fn); err != nil || code != "R0102" {
			t.Fatalf("valid stop (allowCaught=%v): got (%q, %v), want (\"R0102\", nil)", allowCaught, code, err)
		}
		if code, err := validateRandomRun("interp", execResult{exitCode: 101, stderr: "stop[R0102] rand_0.chi:4:12: called from x:2:3: division by zero\n"}, allowCaught, fn); err != nil || code != "R0102" {
			t.Fatalf("valid stop with location in message (allowCaught=%v): got (%q, %v), want (\"R0102\", nil)", allowCaught, code, err)
		}
		if code, err := validateRandomRun("interp", execResult{exitCode: 101, stderr: "stop[R0102] rand_0.chi:4:12: division by zero (not R0101)\n"}, allowCaught, fn); err != nil || code != "R0102" {
			t.Fatalf("valid stop mentioning second code in message (allowCaught=%v): got (%q, %v), want (\"R0102\", nil)", allowCaught, code, err)
		}
	}
	caughtExit0 := execResult{exitCode: 0, stderr: "stop[R0102] rand_0.chi:4:12: caught\nstop[R0301] rand_0.chi:9:5: caught\n"}
	caughtExit101 := execResult{exitCode: 101, stderr: "stop[R0102] rand_0.chi:4:12: caught\nstop[R0301] rand_0.chi:9:5: uncaught\n"}
	if code, err := validateRandomRun("compiler", caughtExit0, true, fn); err != nil || code != "" {
		t.Fatalf("exit 0 with caught stops (allowCaught=true): got (%q, %v), want (\"\", nil)", code, err)
	}
	if code, err := validateRandomRun("interp", caughtExit101, true, fn); err != nil || code != "R0301" {
		t.Fatalf("exit 101 with caught then uncaught stop (allowCaught=true): got (%q, %v), want (\"R0301\", nil)", code, err)
	}
	if _, err := validateRandomRun("compiler", caughtExit0, false, fn); err == nil {
		t.Fatal("exit 0 with caught stops (allowCaught=false): expected error, got nil")
	} else {
		checkErrSubstr(t, err, "no attempt")
	}
	if _, err := validateRandomRun("interp", caughtExit101, false, fn); err == nil {
		t.Fatal("exit 101 with two stop lines (allowCaught=false): expected error, got nil")
	} else {
		checkErrSubstr(t, err, "no attempt")
	}
	badCases := []struct {
		name        string
		allowCaught bool
		res         execResult
		want        string // the cause that the error names
	}{
		{"crash_sigsegv_empty", false, execResult{exitCode: 139}, "unexpected exit code 139"},
		{"exit_1_error", false, execResult{exitCode: 1, stderr: "error[E3001] rand_0.chi:1:1: bad\n"}, "unexpected exit code 1"},
		{"exit_0_nonstop_stderr_strict", false, execResult{exitCode: 0, stderr: "warning\n"}, "no attempt"},
		{"exit_0_nonstop_stderr_caught", true, execResult{exitCode: 0, stderr: "warning\n"}, "not a valid 13.2 stop line"},
		{"exit_0_missing_newline", true, execResult{exitCode: 0, stderr: "stop[R0102] rand_0.chi:4:12: caught"}, "invalid stderr"},
		{"exit_0_bad_second_line", true, execResult{exitCode: 0, stderr: "stop[R0102] rand_0.chi:4:12: caught\nwarning\n"}, "not a valid 13.2 stop line"},
		{"exit_101_empty_stderr", false, execResult{exitCode: 101}, "invalid stderr"},
		{"exit_101_bad_second_line", true, execResult{exitCode: 101, stderr: "stop[R0102] rand_0.chi:4:12: a\nstop[R0102] other.chi:4:12: b\n"}, "not a valid 13.2 stop line"},
		{"exit_101_wrong_file", false, execResult{exitCode: 101, stderr: "stop[R0102] other.chi:4:12: a\n"}, "not a valid 13.2 stop line"},
		{"exit_101_unknown_code", false, execResult{exitCode: 101, stderr: "stop[R9999] rand_0.chi:4:12: unknown\n"}, "unknown stop code"},
		{"exit_101_malformed", false, execResult{exitCode: 101, stderr: "fatal: boom\n"}, "not a valid 13.2 stop line"},
		{"timed_out", false, execResult{exitCode: -1, timedOut: true}, "timed out"},
		{"asan_report", false, execResult{exitCode: 1, stderr: "==1==ERROR: AddressSanitizer: boom\n"}, "AddressSanitizer report"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := validateRandomRun("compiler", tc.res, tc.allowCaught, fn)
			checkErrSubstr(t, err, tc.want)
		})
	}
	for _, code := range validStopCodeList {
		line := fmt.Sprintf("stop[%s] %s:4:12: stop\n", code, fn)
		if got, err := validateRandomRun("interp", execResult{exitCode: 101, stderr: line}, false, fn); err != nil || got != code {
			t.Fatalf("valid stop %s: got (%q, %v), want (%q, nil)", code, got, err, code)
		}
	}
}

func TestCompareRandomRuns(t *testing.T) {
	t.Parallel()
	const fn = "rand_0.chi"
	plain := map[string]string{fn: "fn main() {}\n"}
	caught := map[string]string{fn: "attempt(mut a, f())"}
	// Matching caught stops on exit 0 with different message text after column.
	c0 := execResult{exitCode: 0, stdout: "ok\n", stderr: "stop[R0102] rand_0.chi:4:12: compiler msg\nstop[R0503] rand_0.chi:9:5: arena full\n"}
	i0 := execResult{exitCode: 0, stdout: "ok\n", stderr: "stop[R0102] rand_0.chi:4:12: interp msg\nstop[R0503] rand_0.chi:9:5: out of room\n"}
	if err := compareRandomRuns(c0, i0, caught, fn); err != nil {
		t.Fatalf("matching caught stops rejected: %v", err)
	}
	// Mismatching second stop line (same first line).
	iDiff2 := execResult{exitCode: 0, stdout: "ok\n", stderr: "stop[R0102] rand_0.chi:4:12: interp msg\nstop[R0503] rand_0.chi:9:6: out of room\n"}
	checkErrSubstr(t, compareRandomRuns(c0, iDiff2, caught, fn), "mismatch")
	// Extra stop line on one side.
	iExtra := execResult{exitCode: 0, stdout: "ok\n", stderr: "stop[R0102] rand_0.chi:4:12: interp msg\n"}
	checkErrSubstr(t, compareRandomRuns(c0, iExtra, caught, fn), "mismatch")
	// Reversed stop lines on exit 101.
	c101 := execResult{exitCode: 101, stderr: "stop[R0102] rand_0.chi:4:12: a\nstop[R0301] rand_0.chi:9:5: b\n"}
	i101 := execResult{exitCode: 101, stderr: "stop[R0301] rand_0.chi:9:5: b\nstop[R0102] rand_0.chi:4:12: a\n"}
	checkErrSubstr(t, compareRandomRuns(c101, i101, caught, fn), "mismatch")
	// Only an attempt catches a stop: compareRandomRuns rejects caught stops
	// when the source has no attempt.
	for _, res := range []execResult{c0, c101} {
		checkErrSubstr(t, compareRandomRuns(res, res, plain, fn), "no attempt")
		if err := compareRandomRuns(res, res, caught, fn); err != nil {
			t.Error(err)
		}
	}
}

// TestValidStopCodesMatchesSpec checks that validStopCodes contains every stop
// code of rule 11.2 in the current specification that a program without
// external functions or replay can give, and no unknown codes.
func TestValidStopCodesMatchesSpec(t *testing.T) {
	t.Parallel()
	ver := suiteVersions[len(suiteVersions)-1]
	specPath := filepath.Join("..", "spec", ver, "11-run-time-stops.md")
	raw, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatalf("reading %s: %v", specPath, err)
	}
	// Rule 11.2 table rows begin with `| Rxxxx |`.
	rowRe := regexp.MustCompile(`(?m)^\| (R[0-9]{4}) \|`)
	replayOnly := map[string]bool{"R0601": true, "R0602": true}
	specCodes := map[string]bool{}
	for _, m := range rowRe.FindAllStringSubmatch(string(raw), -1) {
		code := m[1]
		if replayOnly[code] {
			continue
		}
		specCodes[code] = true
		if !validStopCodes[code] {
			t.Errorf("spec %s rule 11.2 stop code %s missing from validStopCodes", ver, code)
		}
	}
	if len(specCodes) == 0 {
		t.Fatalf("found no stop codes in %s", specPath)
	}
	for code := range validStopCodes {
		if !specCodes[code] {
			t.Errorf("validStopCodes contains %s, which is not a non-replay stop code in %s rule 11.2", code, ver)
		}
	}
}

func TestWholeNumberRe(t *testing.T) {
	t.Parallel()
	re127 := wholeNumberRe("127")
	for _, s := range []string{"127", "let x = 127\n", "i8(127)", "[127, 0]"} {
		if !re127.MatchString(s) {
			t.Errorf("wholeNumberRe(\"127\") did not match %q", s)
		}
	}
	for _, s := range []string{"1272", "1127", "-127", "127.0", "v127", "127_0"} {
		if re127.MatchString(s) {
			t.Errorf("wholeNumberRe(\"127\") unexpectedly matched %q", s)
		}
	}
	reNeg128 := wholeNumberRe("-128")
	for _, s := range []string{"-128", "i8(-128)", "x = -128\n"} {
		if !reNeg128.MatchString(s) {
			t.Errorf("wholeNumberRe(\"-128\") did not match %q", s)
		}
	}
	for _, s := range []string{"-1280", "-128.0", "x-128"} {
		if reNeg128.MatchString(s) {
			t.Errorf("wholeNumberRe(\"-128\") unexpectedly matched %q", s)
		}
	}
}

func TestViewsWalkerSiblingFields(t *testing.T) {
	t.Parallel()
	i32T := vPrim(intPrims[2])
	arrT := genType{kind: gkArray, elem: ptrType(i32T), arrLen: 2, arrLenStr: "2"}
	g := &viewsGen{
		rng: newRNG(1, 0),
		structs: []genStruct{
			{name: "Pair", fields: []genField{
				{name: "x", typ: i32T},
				{name: "y", typ: i32T},
			}},
			{name: "ArrPair", fields: []genField{
				{name: "a", typ: arrT},
				{name: "b", typ: arrT},
			}},
		},
		lockedLists:  map[string]bool{},
		nonEmptySeqs: map[string]string{},
		sb:           &stmtBorrows{},
	}
	pairT := genType{kind: gkStruct, structIdx: 0}
	arrPairT := genType{kind: gkStruct, structIdx: 1}
	scope := []vVar{
		{name: "p", typ: pairT, mutable: true, listCap: -1},
		{name: "q", typ: arrPairT, mutable: true, listCap: -1},
	}

	// Reserve mut p.x and mut q.a: walkers must still find p.y and q.b,
	// and never return p, p.x, q, or q.a.
	g.sb.borrowMut(placePath{root: "p"}.withField("x"))
	g.sb.borrowMut(placePath{root: "q"}.withField("a"))

	refPlaces := g.collectPlaces(scope, false, &i32T, 2, false)
	var refCodes []string
	for _, pl := range refPlaces {
		refCodes = append(refCodes, pl.code)
		if pathsOverlap(pl.path, placePath{root: "p"}.withField("x")) || pathsOverlap(pl.path, placePath{root: "q"}.withField("a")) {
			t.Fatalf("collectPlaces(ref) returned overlapping path %q", pl.code)
		}
	}
	if !containsStr(refCodes, "p.y") {
		t.Fatalf("collectPlaces(ref) did not find sibling p.y; got %v", refCodes)
	}

	mutPlaces := g.collectPlaces(scope, true, &i32T, 2, true)
	var mutCodes []string
	for _, pl := range mutPlaces {
		mutCodes = append(mutCodes, pl.code)
		if pathsOverlap(pl.path, placePath{root: "p"}.withField("x")) {
			t.Fatalf("collectPlaces(mut) returned overlapping path %q", pl.code)
		}
	}
	if !containsStr(mutCodes, "p.y") {
		t.Fatalf("collectPlaces(mut) did not find sibling p.y; got %v", mutCodes)
	}

	slicePlaces := g.collectSliceArgPlaces(scope, i32T, false)
	var sliceCodes []string
	for _, pl := range slicePlaces {
		sliceCodes = append(sliceCodes, pl.code)
		if pathsOverlap(pl.path, placePath{root: "q"}.withField("a")) {
			t.Fatalf("collectSliceArgPlaces returned overlapping path %q", pl.code)
		}
	}
	if !containsStr(sliceCodes, "q.b") {
		t.Fatalf("collectSliceArgPlaces did not find sibling q.b; got %v", sliceCodes)
	}

	// Reserve whole p: neither p, p.x, nor p.y may be returned.
	g.sb = &stmtBorrows{}
	g.sb.borrowMut(placePath{root: "p"})
	for _, pl := range g.collectPlaces(scope[:1], false, nil, 2, false) {
		t.Fatalf("collectPlaces after whole-struct borrow returned %q", pl.code)
	}
}

func TestEmitUseValueNestedPayload(t *testing.T) {
	t.Parallel()
	i32T := genType{kind: gkPrim, prim: intPrims[2]}
	u0 := genUnion{
		name: "U0",
		cases: []genCase{
			{name: "A", hasPayload: true, payload: i32T},
			{name: "B"},
		},
	}
	optU0 := genType{kind: gkOption, elem: &genType{kind: gkUnion, unionIdx: 0}}
	g := &structGen{unions: []genUnion{u0}}
	g.emitUseValue("p", optU0, "")
	got := g.buf.String()
	want := "match p {\n" +
		"    Some(v1) {\n" +
		"        print(0)\n" +
		"        match v1 {\n" +
		"            U0.A(v2) {\n" +
		"                print(0)\n" +
		"                print(v2)\n" +
		"            }\n" +
		"            U0.B {\n" +
		"                print(1)\n" +
		"            }\n" +
		"        }\n" +
		"    }\n" +
		"    None {\n" +
		"        print(1)\n" +
		"    }\n" +
		"}\n"
	if got != want {
		t.Fatalf("emitUseValue(Option[U0]) =\n%s\nwant:\n%s", got, want)
	}
	// Rules 5.14, 7.10: emitPoolMatchOpt must print None differently from Some(0).
	g.buf.Reset()
	g.emitPoolMatchOpt("get(p, h)", genType{kind: gkPrim, prim: intPrims[2]}, "")
	gotPoolOpt := g.buf.String()
	wantPoolOpt := "match get(p, h) {\n" +
		"    Some(v3) {\n" +
		"        print(\"some\")\n" +
		"        print(v3)\n" +
		"    }\n" +
		"    None {\n" +
		"        print(\"none\")\n" +
		"    }\n" +
		"}\n"
	if gotPoolOpt != wantPoolOpt {
		t.Fatalf("emitPoolMatchOpt(i32) =\n%s\nwant:\n%s", gotPoolOpt, wantPoolOpt)
	}
}

func containsStr(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

type emittedV005 struct {
	colArray           int
	colArrayField      int
	colArrayParam      int
	colArrayResult     int
	colSlice           int
	colFieldBorrow     int
	colWholeRead       int
	colWholeWrite      int
	colZeroLen         int
	soaWideElem        int
	soaUnalignedPrefix int
	vecAdd             int
	vecSub             int
	vecNeg             int
	vecMulR            int
	vecMulL            int
	vecDiv             int
	vecAddAssign       int
	vecSubAssign       int
	vecMulAssign       int
	vecDivAssign       int
	swizzle            int
	swizzleRepeat      int
	dot                int
	cross              int
	sqrt               int
}

func (e *emittedV005) add(o emittedV005) {
	e.colArray += o.colArray
	e.colArrayField += o.colArrayField
	e.colArrayParam += o.colArrayParam
	e.colArrayResult += o.colArrayResult
	e.colSlice += o.colSlice
	e.colFieldBorrow += o.colFieldBorrow
	e.colWholeRead += o.colWholeRead
	e.colWholeWrite += o.colWholeWrite
	e.colZeroLen += o.colZeroLen
	e.soaWideElem += o.soaWideElem
	e.soaUnalignedPrefix += o.soaUnalignedPrefix
	e.vecAdd += o.vecAdd
	e.vecSub += o.vecSub
	e.vecNeg += o.vecNeg
	e.vecMulR += o.vecMulR
	e.vecMulL += o.vecMulL
	e.vecDiv += o.vecDiv
	e.vecAddAssign += o.vecAddAssign
	e.vecSubAssign += o.vecSubAssign
	e.vecMulAssign += o.vecMulAssign
	e.vecDivAssign += o.vecDivAssign
	e.swizzle += o.swizzle
	e.swizzleRepeat += o.swizzleRepeat
	e.dot += o.dot
	e.cross += o.cross
	e.sqrt += o.sqrt
}

func (e emittedV005) items() []struct {
	name  string
	count int
} {
	return []struct {
		name  string
		count int
	}{
		{"column array", e.colArray},
		{"column array field", e.colArrayField},
		{"column array parameter", e.colArrayParam},
		{"column array result", e.colArrayResult},
		{"column slice", e.colSlice},
		{"field borrow", e.colFieldBorrow},
		{"whole element read", e.colWholeRead},
		{"whole element written", e.colWholeWrite},
		{"zero length", e.colZeroLen},
		{"SoaElem >=17 fields", e.soaWideElem},
		{"unaligned []u8 prefix before column slice", e.soaUnalignedPrefix},
		{"vector +", e.vecAdd},
		{"vector -", e.vecSub},
		{"vector unary -", e.vecNeg},
		{"vector * scalar", e.vecMulR},
		{"scalar * vector", e.vecMulL},
		{"vector / scalar", e.vecDiv},
		{"vector +=", e.vecAddAssign},
		{"vector -=", e.vecSubAssign},
		{"vector *=", e.vecMulAssign},
		{"vector /=", e.vecDivAssign},
		{"swizzle", e.swizzle},
		{"swizzle with repeated letter", e.swizzleRepeat},
		{"dot", e.dot},
		{"cross", e.cross},
		{"sqrt", e.sqrt},
	}
}

// soaVarsAtLine returns the names of soa variables in scope at 1-indexed lineNum:
// top-level globals plus parameters and locals of the function containing lineNum.
func soaVarsAtLine(lines []string, lineNum int) map[string]bool {
	out := map[string]bool{}
	var curFn map[string]bool
	inFn := false
	curHasTarget := false
	for i, l := range lines {
		ln := i + 1
		if !inFn && strings.HasPrefix(l, "let ") {
			addMatchedVars(out, soaVarDeclRe, l)
			continue
		}
		if _, ok := parseFnDeclHeader(l); ok {
			inFn = true
			curFn = map[string]bool{}
			curHasTarget = (ln == lineNum)
			addMatchedVars(curFn, soaVarDeclRe, l)
			continue
		}
		if l == "}" {
			if curHasTarget {
				for v := range curFn {
					out[v] = true
				}
			}
			inFn = false
			curFn = nil
			curHasTarget = false
			continue
		}
		if inFn {
			if ln == lineNum {
				curHasTarget = true
			}
			if ln <= lineNum {
				addMatchedVars(curFn, soaVarDeclRe, strings.TrimSpace(l))
			}
		}
	}
	if curHasTarget {
		for v := range curFn {
			out[v] = true
		}
	}
	return out
}

func hasRepeatedLetter(s string) bool {
	for i := 0; i < len(s); i++ {
		for j := i + 1; j < len(s); j++ {
			if s[i] == s[j] {
				return true
			}
		}
	}
	return false
}

func isSingleFieldAccess(after string) bool {
	if len(after) < 2 || after[0] != '.' {
		return false
	}
	c := after[1]
	isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
	return isLetter && (len(after) == 2 || !isIdentByte(after[2]))
}

func addMatchedVars(dst map[string]bool, re *regexp.Regexp, line string) {
	for _, m := range re.FindAllStringSubmatch(line, -1) {
		if m[1] != "" {
			dst[m[1]] = true
		} else if m[2] != "" {
			dst[m[2]] = true
		}
	}
}

// parseSourceAligns parses top-level struct, union and distinct type
// declarations from Chidoli source and returns a lookup for type alignments
// (5.5, 5.11, 5.15, 5.17, 21.2, 22.2).
func parseSourceAligns(src string) func(string) int64 {
	structFields := map[string][]string{}
	unionPayloads := map[string][]string{}
	distinctBase := map[string]string{}
	var curStruct, curUnion string
	for _, line := range strings.Split(src, "\n") {
		trim := strings.TrimSpace(line)
		if curStruct != "" {
			if line == "}" {
				curStruct = ""
				continue
			}
			if _, typ, ok := strings.Cut(trim, ":"); ok {
				structFields[curStruct] = append(structFields[curStruct], strings.TrimSpace(typ))
			}
			continue
		}
		if curUnion != "" {
			if line == "}" {
				curUnion = ""
				continue
			}
			if open := strings.IndexByte(trim, '('); open >= 0 {
				if close := strings.LastIndexByte(trim, ')'); close > open {
					unionPayloads[curUnion] = append(unionPayloads[curUnion], strings.TrimSpace(trim[open+1:close]))
				}
			}
			continue
		}
		if strings.HasPrefix(line, "struct ") {
			if name, _, ok := strings.Cut(strings.TrimPrefix(line, "struct "), " "); ok {
				curStruct = name
				structFields[name] = nil
			}
		} else if strings.HasPrefix(line, "union ") {
			if name, _, ok := strings.Cut(strings.TrimPrefix(line, "union "), " "); ok {
				curUnion = name
				unionPayloads[name] = nil
			}
		} else if strings.HasPrefix(line, "type ") {
			if name, base, ok := strings.Cut(strings.TrimPrefix(line, "type "), "="); ok {
				distinctBase[strings.TrimSpace(name)] = strings.TrimPrefix(strings.TrimSpace(base), "distinct ")
			}
		}
	}
	memo := map[string]int64{}
	visiting := map[string]bool{}
	var alignOf func(string) int64
	alignOf = func(t string) int64 {
		t = strings.TrimSpace(t)
		if a, ok := memo[t]; ok {
			return a
		}
		if visiting[t] {
			return 1
		}
		visiting[t] = true
		defer delete(visiting, t)
		var a int64 = 1
		switch {
		case t == "bool" || t == "i8" || t == "u8":
			a = 1
		case t == "i16" || t == "u16":
			a = 2
		case t == "i32" || t == "u32" || t == "f32" || t == "Vec2" || t == "Vec3" || t == "Vec4" ||
			t == "f32x4" || t == "f32x8" || t == "i32x4" || t == "i32x8" || t == "u32x4" || t == "u32x8" ||
			t == "boolx4" || t == "boolx8":
			a = 4
		case t == "i64" || t == "u64" || t == "f64" || t == "str" || t == "f64x4" || t == "f64x8":
			a = 8
		case strings.HasPrefix(t, "soa ["):
			if close := strings.IndexByte(t, ']'); close >= 5 {
				lenStr := strings.TrimSpace(t[5:close])
				if lenStr == "" {
					a = 8
				} else if lenStr == "0" {
					a = 1
				} else {
					a = alignOf(t[close+1:])
				}
			}
		case strings.HasPrefix(t, "["):
			if close := strings.IndexByte(t, ']'); close > 0 {
				lenStr := strings.TrimSpace(t[1:close])
				if lenStr == "" {
					a = 8
				} else if lenStr == "0" {
					a = 1
				} else {
					a = alignOf(t[close+1:])
				}
			}
		case strings.HasPrefix(t, "List[") || strings.HasPrefix(t, "Pool["):
			a = 8
		case strings.HasPrefix(t, "Handle["):
			a = 4
		case strings.HasPrefix(t, "Option[") && strings.HasSuffix(t, "]"):
			a = max(4, alignOf(t[len("Option["):len(t)-1]))
		case strings.HasPrefix(t, "Result[") && strings.HasSuffix(t, "]"):
			inner := t[len("Result[") : len(t)-1]
			depth := 0
			a = 4
			for i := 0; i < len(inner); i++ {
				switch inner[i] {
				case '[':
					depth++
				case ']':
					depth--
				case ',':
					if depth == 0 {
						a = max(a, alignOf(inner[:i]), alignOf(inner[i+1:]))
					}
				}
			}
		default:
			if fs, ok := structFields[t]; ok {
				for _, ft := range fs {
					a = max(a, alignOf(ft))
				}
			} else if ps, ok := unionPayloads[t]; ok {
				a = 4
				for _, pt := range ps {
					a = max(a, alignOf(pt))
				}
			} else if base, ok := distinctBase[t]; ok {
				a = alignOf(base)
			}
		}
		memo[t] = a
		return a
	}
	return alignOf
}

// countEmittedV005 counts v0.0.5 constructs directly from emitted Chidoli source.
// Vector operators, swizzles, dot, cross and sqrt are counted only outside the
// fixed vec_ops_check helper so random-generator coverage is measured directly.
func countEmittedV005(src string) emittedV005 {
	var c emittedV005
	c.colArray = len(soaArrRe.FindAllStringIndex(src, -1))
	c.colSlice = len(soaSliceRe.FindAllStringIndex(src, -1))
	c.colZeroLen = len(soaZeroLenRe.FindAllStringIndex(src, -1))

	globalSoa := map[string]bool{}
	globalVec := map[string]bool{}
	soaVars := map[string]bool{}
	vecVars := map[string]bool{}

	alignOf := parseSourceAligns(src)
	inFn := false
	inVecFixed := false
	inStruct := false
	inSoaElem := false
	soaElemFields := 0
	inArena := false
	arenaIndent := 0
	var arenaPrefixBytes int64
	arenaSawSoaSlice := false
	arenaUnalignedSoa := false
	for _, line := range strings.Split(src, "\n") {
		if !inFn && !inStruct && strings.HasPrefix(line, "struct ") {
			inStruct = true
			inSoaElem = strings.HasPrefix(line, "struct SoaElem ")
			soaElemFields = 0
			continue
		}
		if inStruct {
			if line == "}" {
				if inSoaElem && soaElemFields >= 17 {
					c.soaWideElem++
				}
				inStruct = false
				inSoaElem = false
				continue
			}
			trim := strings.TrimSpace(line)
			if trim != "" {
				if inSoaElem {
					soaElemFields++
				}
				c.colArrayField += len(soaArrRe.FindAllStringIndex(trim, -1))
			}
			continue
		}
		if !inFn && strings.HasPrefix(line, "let ") {
			addMatchedVars(globalSoa, soaVarDeclRe, line)
			addMatchedVars(globalVec, vecVarDeclRe, line)
			continue
		}
		if fnName, ok := parseFnDeclHeader(line); ok {
			inFn = true
			inVecFixed = fnName == "vec_ops_check"
			inArena = false
			if openIdx := strings.IndexByte(line, '('); openIdx > 0 {
				if fnName != "main" && !strings.HasPrefix(fnName, "soa_") {
					if closeIdx := strings.IndexByte(line[openIdx+1:], ')'); closeIdx >= 0 {
						params := line[openIdx+1 : openIdx+1+closeIdx]
						c.colArrayParam += len(soaArrRe.FindAllStringIndex(params, -1))
						afterParams := line[openIdx+1+closeIdx+1:]
						if _, retPart, ok := strings.Cut(afterParams, "->"); ok {
							c.colArrayResult += len(soaArrRe.FindAllStringIndex(retPart, -1))
						}
					}
				}
			}
			soaVars = map[string]bool{}
			for k := range globalSoa {
				soaVars[k] = true
			}
			vecVars = map[string]bool{}
			for k := range globalVec {
				vecVars[k] = true
			}
			addMatchedVars(soaVars, soaVarDeclRe, line)
			addMatchedVars(vecVars, vecVarDeclRe, line)
			continue
		}
		if line == "}" {
			inFn = false
			inVecFixed = false
			inArena = false
			continue
		}
		if inVecFixed {
			continue
		}
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "struct ") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if strings.HasPrefix(trim, "arena ") {
			inArena = true
			arenaIndent = indent
			arenaPrefixBytes = 0
			arenaSawSoaSlice = false
			arenaUnalignedSoa = false
		} else if inArena {
			if trim == "}" && indent == arenaIndent {
				if arenaUnalignedSoa {
					c.soaUnalignedPrefix++
				}
				inArena = false
			} else if !arenaSawSoaSlice {
				if m := u8PrefixAllocRe.FindStringSubmatch(trim); m != nil {
					if n, err := strconv.ParseInt(m[1], 10, 64); err == nil {
						arenaPrefixBytes += n
					}
				}
				if m := soaSliceAllocRe.FindStringSubmatch(trim); m != nil {
					if n, err := strconv.ParseInt(m[2], 10, 64); err == nil && n > 0 {
						arenaSawSoaSlice = true
						elemAlign := alignOf(m[1])
						if alignUp(arenaPrefixBytes, elemAlign) > arenaPrefixBytes {
							arenaUnalignedSoa = true
						}
					}
				}
			}
		}
		addMatchedVars(soaVars, soaVarDeclRe, trim)
		addMatchedVars(vecVars, vecVarDeclRe, trim)
		c.dot += len(dotCallRe.FindAllStringIndex(trim, -1))
		c.cross += len(crossCallRe.FindAllStringIndex(trim, -1))
		c.sqrt += len(sqrtCallRe.FindAllStringIndex(trim, -1))

		for v := range soaVars {
			needle := v + "["
			for off := 0; off < len(trim); {
				idx := strings.Index(trim[off:], needle)
				if idx < 0 {
					break
				}
				pos := off + idx
				off = pos + len(needle)
				if pos > 0 && isIdentByte(trim[pos-1]) {
					continue
				}
				// Find matching ']'.
				depth := 1
				end := off
				for end < len(trim) && depth > 0 {
					if trim[end] == '[' {
						depth++
					} else if trim[end] == ']' {
						depth--
					}
					end++
				}
				if depth != 0 {
					continue
				}
				after := trim[end:]
				before := strings.TrimSpace(trim[:pos])
				if strings.HasPrefix(after, ".") {
					// Field access on column element: check if borrowed (mut or ref arg to user fn).
					if strings.HasSuffix(before, "mut") && (len(before) == 3 || !isIdentByte(before[len(before)-4])) {
						c.colFieldBorrow++
					} else if strings.HasPrefix(trim, "soa_") && (strings.HasSuffix(before, "(") || strings.HasSuffix(before, ",")) {
						c.colFieldBorrow++
					}
				} else if before == "" && strings.HasPrefix(after, " = ") {
					c.colWholeWrite++
				} else {
					c.colWholeRead++
				}
			}
		}

		// Vector operators on declared vector variables (excluding scalar component accesses like v.x).
		for v := range vecVars {
			for off := 0; off < len(trim); {
				idx := strings.Index(trim[off:], v)
				if idx < 0 {
					break
				}
				pos := off + idx
				end := pos + len(v)
				off = end
				if (pos > 0 && isIdentByte(trim[pos-1])) || (end < len(trim) && isIdentByte(trim[end])) {
					continue
				}
				// Skip declaration LHS.
				if strings.HasPrefix(trim, "let "+v+":") || strings.HasPrefix(trim, "var "+v+":") {
					if pos < 6 {
						continue
					}
				}
				after := trim[end:]
				if isSingleFieldAccess(after) {
					continue
				}
				before := trim[:pos]
				switch {
				case strings.HasPrefix(after, " += "):
					c.vecAddAssign++
				case strings.HasPrefix(after, " -= "):
					c.vecSubAssign++
				case strings.HasPrefix(after, " *= "):
					c.vecMulAssign++
				case strings.HasPrefix(after, " /= "):
					c.vecDivAssign++
				case strings.HasPrefix(after, " + "):
					c.vecAdd++
				case strings.HasPrefix(after, " - "):
					c.vecSub++
				case strings.HasPrefix(after, " * "):
					c.vecMulR++
				case strings.HasPrefix(after, " / "):
					c.vecDiv++
				}
				if strings.HasSuffix(before, " * ") {
					c.vecMulL++
				}
				if strings.HasSuffix(before, "-") {
					c.vecNeg++
				}
			}
		}

		// Swizzles (.xy, .zyx, .xx, etc.) on vector variables or expressions.
		for _, m := range swizzleSuffixRe.FindAllStringSubmatchIndex(trim, -1) {
			dotPos := m[0]
			sw := trim[m[2]:m[3]]
			if dotPos == 0 {
				continue
			}
			prev := trim[dotPos-1]
			isVecRecv := prev == ')' || prev == '}'
			if !isVecRecv && isIdentByte(prev) {
				start := dotPos - 1
				for start > 0 && isIdentByte(trim[start-1]) {
					start--
				}
				if vecVars[trim[start:dotPos]] {
					isVecRecv = true
				}
			}
			if isVecRecv {
				c.swizzle++
				if hasRepeatedLetter(sw) {
					c.swizzleRepeat++
				}
			}
		}
	}
	return c
}

// parseStopLineCol extracts the 1-based line and column from a 13.2 stop line.
func parseStopLineCol(stderr string) (line, col int, ok bool) {
	m := stopLineColRe.FindStringSubmatch(firstLine(stderr))
	if m == nil {
		return 0, 0, false
	}
	line, err1 := strconv.Atoi(m[1])
	col, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return line, col, true
}

// isColumnBoundsStop reports whether stderr names a stop whose line and column
// match the '[' of an index into one of src's declared soa variables.
func isColumnBoundsStop(src, stderr string) bool {
	m := stopLineColRe.FindStringSubmatch(firstLine(stderr))
	if m == nil {
		return false
	}
	lineNum, err1 := strconv.Atoi(m[1])
	colNum, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil || lineNum < 1 || colNum < 1 {
		return false
	}
	lines := strings.Split(src, "\n")
	if lineNum > len(lines) {
		return false
	}
	line := lines[lineNum-1]
	for v := range soaVarsAtLine(lines, lineNum) {
		needle := v + "["
		for off := 0; off < len(line); {
			idx := strings.Index(line[off:], needle)
			if idx < 0 {
				break
			}
			pos := off + idx
			off = pos + len(needle)
			if (pos == 0 || !isIdentByte(line[pos-1])) && colNum == pos+len(v)+1 {
				return true
			}
		}
	}
	return false
}

func TestRequiredWholeExprMatch(t *testing.T) {
	t.Parallel()
	if posInfExprRe.MatchString("let x: f64 = -1.0 / 0.0") {
		t.Error("posInfExprRe matched -1.0 / 0.0")
	}
	if posInfExprRe.MatchString("let x: f64 = 1.0 / 0.05") {
		t.Error("posInfExprRe matched 1.0 / 0.05")
	}
	if !posInfExprRe.MatchString("let x: f64 = (1.0 / 0.0)") {
		t.Error("posInfExprRe missed (1.0 / 0.0)")
	}
	if !posInfExprRe.MatchString("let x: f32 = f32(1.0 / 0.0)") {
		t.Error("posInfExprRe missed f32(1.0 / 0.0)")
	}
	if filledCallRe.MatchString("let xs: []i32 = alloc_filled(mut a, 2, 0)") {
		t.Error("filledCallRe matched alloc_filled(")
	}
	if !filledCallRe.MatchString("let xs: [2]i32 = filled(7)") {
		t.Error("filledCallRe missed filled(")
	}
}

// TestUnalignedColumnCounters compares the generator's counters of unaligned
// column allocations with the count from the source text. The generator counts
// only arenas of exact size or one byte less, the source count has every arena.
// It takes more programs than the default run: aligned prefixes are rare in
// arenas that are one byte too small.
func TestUnalignedColumnCounters(t *testing.T) {
	t.Parallel()
	const programs = 5000
	noFit := 0
	for i := 0; i < programs; i++ {
		src, st := generateRandomProgramWithStats(1, i)
		noFit += st.cov[covSoaUnalignedNoFit]
		n := st.cov[covSoaUnalignedExact] + st.cov[covSoaUnalignedNoFit]
		if got := countEmittedV005(src).soaUnalignedPrefix; n > got {
			t.Errorf("seed=1 index=%d: the generator counts %d unaligned column allocations, the program has %d\nprogram:\n%s",
				i, n, got, src)
		}
	}
	if noFit == 0 {
		t.Errorf("no unaligned column allocation that does not fit in %d programs", programs)
	}
}

// TestParseSourceAligns holds parseSourceAligns to the layout rules. 5.11 gives
// str, slices, column slices and lists a size but no alignment; the 8 expected
// for them is only what the counters use.
func TestParseSourceAligns(t *testing.T) {
	t.Parallel()
	alignOf := parseSourceAligns(`type Meters = distinct i64

type Small = distinct u16

struct Bytes {
    f0: u8
    f1: [3]u8
}

struct Mixed {
    f0: u8
    f1: Meters
}

struct Links {
    f0: u8
    f1: Handle[Mixed]
}

union Shape {
    Dot
    Line(u8)
    Far(Mixed)
}
`)
	for _, tc := range []struct {
		typ  string
		want int64
	}{
		{"bool", 1}, {"u8", 1}, {"i16", 2}, {"f32", 4}, {"u64", 8}, {"str", 8},
		{"Vec2", 4}, {"Vec3", 4}, {"Vec4", 4},
		{"f32x4", 4}, {"f32x8", 4}, {"i32x4", 4}, {"i32x8", 4}, {"u32x4", 4}, {"u32x8", 4},
		{"f64x4", 8}, {"f64x8", 8}, {"boolx4", 4}, {"boolx8", 4},
		{"Option[f64x4]", 8}, {"Option[boolx4]", 4}, {"[3]f64x8", 8},
		{"Meters", 8}, {"Small", 2}, {"Handle[Mixed]", 4},
		{"Bytes", 1}, {"Mixed", 8}, {"Links", 4}, {"Shape", 8},
		{"[]u8", 8}, {"[0]Mixed", 1}, {"[2]Small", 2}, {"[2][3]Links", 4},
		{"soa []Bytes", 8}, {"soa [0]Mixed", 1}, {"soa [2]Mixed", 8},
		{"List[u8]", 8}, {"Option[u8]", 4}, {"Option[Meters]", 8},
		{"Result[u8, Small]", 4}, {"Result[Option[u8], Mixed]", 8},
	} {
		if got := alignOf(tc.typ); got != tc.want {
			t.Errorf("alignment of %s: got %d, want %d", tc.typ, got, tc.want)
		}
	}
}

func TestCountEmittedV005(t *testing.T) {
	t.Parallel()
	src := `struct P {
    f0: i32
    f1: i32
}

struct Holder {
    cols: soa [2]P
}

struct SoaElem {
    f0: i32
    f1: i32
    f2: i32
    f3: i32
    f4: i32
    f5: i32
    f6: i32
    f7: i32
    f8: i32
    f9: i32
    f10: i32
    f11: i32
    f12: i32
    f13: i32
    f14: i32
    f15: i32
    f16: i32
}

fn fn0(p0: soa [2]P) -> soa [2]P {
    return copy(p0)
}

fn vec_ops_check(v: Vec3) {
    let fixed: Vec3 = -v + v * 2.0
    print(dot(v, fixed))
    print(sqrt(1.0))
}

fn main() {
    var ca: soa [2]P = zeroed()
    var cz: soa [0]P = zeroed()
    arena ar(64) {
        let pad: []u8 = alloc_zeroed(mut ar, 3)
        var cs: soa []P = alloc_zeroed(mut ar, 2)
        soa_borrow_pair(mut ca[0].f0, ca[1].f1)
        let w: P = copy(ca[0])
        cs[0] = copy(ca[1])
    }
    var v: Vec3 = Vec3{x: 1.0, y: 2.0, z: 3.0}
    v += v
    v -= v
    v *= 2.0
    v /= 2.0
    let a: Vec3 = v + v - (-v)
    let b: Vec3 = 2.0 * v + v * 3.0 + v / 4.0
    let s: Vec3 = v.xxy
    let d: f32 = dot(v, s)
    let c: Vec3 = cross(v, s)
    let r: f32 = sqrt(d)
}
`
	got := countEmittedV005(src)
	for _, it := range got.items() {
		if it.count == 0 {
			t.Errorf("countEmittedV005 missed %s (got 0)", it.name)
		}
	}
	// Column arrays in main and soa_* helpers must not count as outside-main shapes,
	// and SoaElem with 16 fields must not count as >=17 fields.
	narrowOnly := `struct SoaElem {
    f0: i32
    f1: i32
    f2: i32
    f3: i32
    f4: i32
    f5: i32
    f6: i32
    f7: i32
    f8: i32
    f9: i32
    f10: i32
    f11: i32
    f12: i32
    f13: i32
    f14: i32
    f15: i32
}

fn soa_helper(p0: soa [2]SoaElem) -> soa [2]SoaElem {
    return copy(p0)
}

fn main() {
    var ca: soa [2]SoaElem = zeroed()
}
`
	nGot := countEmittedV005(narrowOnly)
	if nGot.colArrayField != 0 || nGot.colArrayParam != 0 || nGot.colArrayResult != 0 || nGot.soaWideElem != 0 {
		t.Errorf("countEmittedV005 counted narrow/helper/main shapes: %+v", nGot)
	}
	// R4: fixed vec_ops_check body must not contribute to counts.
	fixedOnly := `fn vec_ops_check(v: Vec3) {
    let fixed: Vec3 = -v + v * 2.0
    let sw: Vec2 = v.xx
    let c: Vec3 = cross(v, fixed)
    print(dot(v, c))
    print(sqrt(1.0))
}
`
	fGot := countEmittedV005(fixedOnly)
	if fGot.vecNeg != 0 || fGot.vecAdd != 0 || fGot.vecMulR != 0 || fGot.swizzle != 0 || fGot.cross != 0 || fGot.dot != 0 || fGot.sqrt != 0 {
		t.Errorf("countEmittedV005 counted constructs inside vec_ops_check: %+v", fGot)
	}
	// R5: scalar arithmetic on a single component (v.x) must not count as a vector operator.
	compOnly := `fn main() {
    var v: Vec3 = Vec3{x: 1.0, y: 2.0, z: 3.0}
    let a: f32 = 2.0 * v.x
    let b: f32 = (-v.x) + v.y - v.z / 2.0
    v.x += 1.0
}
`
	cGot := countEmittedV005(compOnly)
	if cGot.vecAdd != 0 || cGot.vecSub != 0 || cGot.vecNeg != 0 || cGot.vecMulL != 0 || cGot.vecMulR != 0 || cGot.vecDiv != 0 || cGot.vecAddAssign != 0 {
		t.Errorf("countEmittedV005 counted scalar component arithmetic as vector op: %+v", cGot)
	}
	// A prefix whose size is already a multiple of the
	// element alignment must not count as an unaligned column allocation.
	alignedPrefixes := `struct Align4 {
    f0: i32
}

struct Align1 {
    f0: u8
}

fn main() {
    arena a1(64) {
        let pad: []u8 = alloc_zeroed(mut a1, 4)
        var cs: soa []Align4 = alloc_zeroed(mut a1, 2)
    }
    arena a2(64) {
        let pad: []u8 = alloc_zeroed(mut a2, 3)
        var cs: soa []Align1 = alloc_zeroed(mut a2, 2)
    }
}
`
	alignedPrefixes += `
struct Cell {
    f0: i64
}

struct Links {
    f0: Handle[Cell]
}

fn g() {
    arena a3(64) {
        let pad: []u8 = alloc_zeroed(mut a3, 4)
        var cs: soa []Links = alloc_zeroed(mut a3, 2)
    }
}
`
	if got := countEmittedV005(alignedPrefixes); got.soaUnalignedPrefix != 0 {
		t.Errorf("countEmittedV005 counted already-aligned prefixes as unaligned: %d", got.soaUnalignedPrefix)
	}
	unalignedDistinct := `type Meters = distinct i64

struct Row {
    f0: Meters
}

fn main() {
    arena a1(64) {
        let pad: []u8 = alloc_zeroed(mut a1, 1)
        var cs: soa []Row = alloc_zeroed(mut a1, 2)
    }
}
`
	if got := countEmittedV005(unalignedDistinct); got.soaUnalignedPrefix != 1 {
		t.Errorf("countEmittedV005 missed the unaligned prefix before a distinct i64: got %d, want 1", got.soaUnalignedPrefix)
	}
	// R7: column must match the '[' of a column variable in scope at that line.
	if !isColumnBoundsStop(src, "stop[R0201] p_0.chi:48:11: bounds\n") {
		t.Error("isColumnBoundsStop missed cs[ on line 48 col 11")
	}
	if !isColumnBoundsStop(src, "stop[R0201] p_0.chi:48:24: bounds\n") {
		t.Error("isColumnBoundsStop missed ca[ on line 48 col 24")
	}
	if isColumnBoundsStop(src, "stop[R0201] p_0.chi:48:9: bounds\n") {
		t.Error("isColumnBoundsStop falsely matched col 9 (not '[') on line 48")
	}
	if isColumnBoundsStop(src, "stop[R0201] p_0.chi:50:5: bounds\n") {
		t.Error("isColumnBoundsStop falsely matched non-column line 50")
	}
	mixedLine := "fn main() {\n    var cs: soa []P = alloc_zeroed(mut ar, 2)\n    cs[0].f0 = arr[3]\n}\n"
	if isColumnBoundsStop(mixedLine, "stop[R0201] p_0.chi:3:19: bounds\n") {
		t.Error("isColumnBoundsStop falsely matched arr[ on a line that also names cs")
	}
	if !isColumnBoundsStop(mixedLine, "stop[R0201] p_0.chi:3:7: bounds\n") {
		t.Error("isColumnBoundsStop missed cs[ on mixed line")
	}
	// Same local name in two functions: soa in one, plain array in the other.
	sameNameFns := "fn f0() {\n    var v3: soa [2]S0 = zeroed()\n    print(v3[2].f0)\n}\n\nfn main() {\n    var v3: [2]i32 = zeroed()\n    print(v3[2])\n}\n"
	if isColumnBoundsStop(sameNameFns, "stop[R0201] p_0.chi:8:13: bounds\n") {
		t.Error("isColumnBoundsStop falsely matched plain array v3[ in main because f0 declared v3: soa [2]S0")
	}
	if !isColumnBoundsStop(sameNameFns, "stop[R0201] p_0.chi:3:13: bounds\n") {
		t.Error("isColumnBoundsStop missed soa v3[ in f0")
	}
}

func TestVecVarDeclRe(t *testing.T) {
	t.Parallel()
	for line, want := range map[string]bool{
		"let v1: Vec3 = zeroed()":                      true,
		"fn f(v2: Vec2, n: i64) {":                     true,
		"fn f(v2: mut Vec4) -> i64 {":                  true,
		"let s = S0{f0: Vec3{x: 1.0, y: 2.0, z: 3.0}}": false,
	} {
		if got := vecVarDeclRe.MatchString(line); got != want {
			t.Errorf("vecVarDeclRe on %q = %t, want %t", line, got, want)
		}
	}
}

// poolSoaTarget reports whether e, the target of an assignment or an argument
// with mut in the function fn, lies in the rows of a pool or in a column.
func poolSoaTarget(e interp.Expr, fn string) bool {
	switch x := e.(type) {
	case *interp.FieldExpr:
		// Rule 21.10: a column view a.f passed as a mutable slice writes to column f.
		return x.IsRows || isSoa(x.Base.GetType()) || poolSoaTarget(x.Base, fn)
	case *interp.IndexExpr:
		if isSoa(x.Base.GetType()) {
			return true
		}
		// The parameter of this helper is a slice, but it always gets rows.
		if id, ok := x.Base.(*interp.IdentExpr); ok && fn == "pool_touch_st" && id.Name == "rows" {
			return true
		}
		return poolSoaTarget(x.Base, fn)
	}
	return false
}

func isSoa(t *interp.Type) bool {
	return t != nil && (t.Kind == interp.TySoaArray || t.Kind == interp.TySoaSlice)
}

// typeExprFor converts a checked handle or value type back into a TypeExpr so
// `let h = insert(...)` can be replaced by `let h: Handle[E] = zeroed()`
// (rules 5.17, 10.2, 10.10).
func typeExprFor(t *interp.Type) interp.TypeExpr {
	switch t.Kind {
	case interp.TyHandle:
		return &interp.HandleTypeExpr{Elem: typeExprFor(t.Elem)}
	case interp.TyArray:
		return &interp.ArrayTypeExpr{Len: &interp.IntLitExpr{Text: strconv.FormatInt(t.Len, 10)}, Elem: typeExprFor(t.Elem)}
	case interp.TyOption:
		return &interp.OptionTypeExpr{Elem: typeExprFor(t.Elem)}
	case interp.TyResult:
		var ok interp.TypeExpr
		if t.Cases[0].Payload != nil {
			ok = typeExprFor(t.Cases[0].Payload)
		}
		return &interp.ResultTypeExpr{Ok: ok, Err: typeExprFor(t.Cases[1].Payload)}
	default:
		return &interp.NamedTypeExpr{Name: t.Name}
	}
}

// writesPoolSoa reports whether the statement s of the function fn itself
// writes to a pool or a column.
func writesPoolSoa(s interp.Stmt, fn string) bool {
	switch st := s.(type) {
	case *interp.AssignStmt:
		if poolSoaTarget(st.Target, fn) {
			return true
		}
		// Rule 10.10: `hs[i] = insert(mut p, v)` writes an element into pool p.
		c, ok := st.Value.(*interp.CallExpr)
		return ok && c.Kind == interp.CallInsert
	case *interp.CallStmt:
		for i, isMut := range st.Call.ArgMut {
			if !isMut {
				continue
			}
			arg := st.Call.Args[i]
			t := arg.GetType()
			if poolSoaTarget(arg, fn) || isSoa(t) || t != nil && (t.Kind == interp.TyPool || t.IsPoolStruct) {
				return true
			}
		}
	case *interp.LetDecl:
		// Rule 10.10: `let h = insert(mut p, v)` writes an element into pool p.
		c, ok := st.Init.(*interp.CallExpr)
		return ok && c.Kind == interp.CallInsert
	case *interp.MatchStmt:
		c, ok := st.Subject.(*interp.CallExpr)
		return ok && (c.Kind == interp.CallSet || c.Kind == interp.CallRemove)
	case *interp.DropStmt:
		e := unwrapParen(st.Expr)
		if q, ok := e.(*interp.QuestionExpr); ok {
			e = unwrapParen(q.Operand)
		}
		if c, ok := e.(*interp.CallExpr); ok {
			if c.Kind == interp.CallInsert || c.Kind == interp.CallSet || c.Kind == interp.CallRemove {
				return true
			}
			for i, isMut := range c.ArgMut {
				if !isMut {
					continue
				}
				arg := c.Args[i]
				t := arg.GetType()
				if poolSoaTarget(arg, fn) || isSoa(t) || t != nil && (t.Kind == interp.TyPool || t.IsPoolStruct) {
					return true
				}
			}
		}
	case *interp.QuestionStmt:
		e := unwrapParen(st.Expr)
		if q, ok := e.(*interp.QuestionExpr); ok {
			e = unwrapParen(q.Operand)
		}
		if c, ok := e.(*interp.CallExpr); ok {
			for i, isMut := range c.ArgMut {
				if !isMut {
					continue
				}
				arg := c.Args[i]
				t := arg.GetType()
				if poolSoaTarget(arg, fn) || isSoa(t) || t != nil && (t.Kind == interp.TyPool || t.IsPoolStruct) {
					return true
				}
			}
		}
	}
	return false
}

// walkStmts numbers the statements of p in source order and calls visit with
// each. If visit returns true, the statement is deleted and the walk ends.
func walkStmts(p *interp.Program, visit func(n int, s interp.Stmt, fn string) bool) {
	n := 0
	var walk func(b *interp.Block, fn string) bool
	walk = func(b *interp.Block, fn string) bool {
		if b == nil {
			return false
		}
		for i, s := range b.Stmts {
			if visit(n, s, fn) {
				b.Stmts = append(b.Stmts[:i], b.Stmts[i+1:]...)
				return true
			}
			n++
			var inner []*interp.Block
			switch st := s.(type) {
			case *interp.MatchStmt:
				for _, a := range st.Arms {
					inner = append(inner, a.Body)
				}
			case *interp.IfStmt:
				inner = append(inner, st.Then)
				if st.Else != nil {
					inner = append(inner, &interp.Block{Stmts: []interp.Stmt{st.Else}})
				}
			case *interp.IfIsStmt:
				inner = append(inner, st.Body)
			case *interp.Block:
				inner = append(inner, st)
			case *interp.ForRangeStmt:
				inner = append(inner, st.Body)
			case *interp.ForCondStmt:
				inner = append(inner, st.Body)
			case *interp.ArenaStmt:
				inner = append(inner, st.Body)
			}
			for _, in := range inner {
				if walk(in, fn) {
					return true
				}
			}
		}
		return false
	}
	for _, fn := range p.Funcs {
		if walk(fn.Body, fn.Name) {
			return
		}
	}
}

// clearMatchArms empties the arm bodies of statement target if it is a MatchStmt.
func clearMatchArms(p *interp.Program, target int) bool {
	cleared := false
	walkStmts(p, func(n int, s interp.Stmt, _ string) bool {
		if n == target {
			if ms, ok := s.(*interp.MatchStmt); ok {
				for _, arm := range ms.Arms {
					arm.Body = &interp.Block{}
				}
				cleared = true
			}
		}
		return false
	})
	return cleared
}

// stripFnPrints removes the direct prints of function fnName, so that deleting
// a call to fnName is not counted as observed merely because its prints vanish.
func stripFnPrints(p *interp.Program, fnName string) {
	var strip func(b *interp.Block)
	strip = func(b *interp.Block) {
		if b == nil {
			return
		}
		kept := b.Stmts[:0]
		for _, s := range b.Stmts {
			if cs, ok := s.(*interp.CallStmt); ok && cs.Call.Name == "print" {
				continue
			}
			switch st := s.(type) {
			case *interp.MatchStmt:
				for _, a := range st.Arms {
					strip(a.Body)
				}
			case *interp.IfStmt:
				strip(st.Then)
				if st.Else != nil {
					if eb, ok := st.Else.(*interp.Block); ok {
						strip(eb)
					} else if ei, ok := st.Else.(*interp.IfStmt); ok {
						strip(&interp.Block{Stmts: []interp.Stmt{ei}})
					} else if eii, ok := st.Else.(*interp.IfIsStmt); ok {
						strip(eii.Body)
					}
				}
			case *interp.IfIsStmt:
				strip(st.Body)
			case *interp.Block:
				strip(st)
			case *interp.ForRangeStmt:
				strip(st.Body)
			case *interp.ForCondStmt:
				strip(st.Body)
			case *interp.ArenaStmt:
				strip(st.Body)
			}
			kept = append(kept, s)
		}
		b.Stmts = kept
	}
	for _, fn := range p.Funcs {
		if fn.Name == fnName {
			strip(fn.Body)
		}
	}
}

// runObserved lexes, parses, optionally mutates, checks, and runs src under
// the virtual clock, returning the program and its collected output (with any
// stop code).
func runObserved(t *testing.T, src string, mutate func(*interp.Program)) (*interp.Program, string) {
	t.Helper()
	toks, err := interp.Lex([]byte(src))
	if err != nil {
		t.Fatalf("lex: %v", err)
	}
	p, err := interp.Parse(toks)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if mutate != nil {
		mutate(p)
	}
	cp, err := interp.Check(p)
	if err != nil {
		return p, "rejected"
	}
	var out bytes.Buffer
	stop := interp.Run(cp, interp.RunOptions{VirtualClock: true, WriteLine: func(b []byte) error {
		out.Write(b)
		return nil
	}})
	if stop != nil {
		// The interpreter finds a conflict of borrows (E5009) only here.
		if stop.IsInternal || stop.IsMemErr {
			return p, "rejected"
		}
		out.WriteString("stop " + stop.Code)
	}
	return p, out.String()
}

// TestRandomPoolSoaWritesObserved deletes each write to a pool or a column from
// random programs, one at a time. A program whose output stays the same does
// not show that the write happens, so a compiler that loses it would pass.
// For `match set(...)` / `match remove(...)`, the baseline empties the match
// arms so output printed inside the match itself is not counted. For a user
// call statement, prints inside the callee are stripped from both baseline and
// mutated runs so deleting the call is not counted merely for its own prints.
// For `let h = insert(...)`, the initializer is replaced by `zeroed()` with the
// handle's type so `h` stays declared (rules 5.17, 10.2, 10.10).
func TestRandomPoolSoaWritesObserved(t *testing.T) {
	t.Parallel()
	// Measured: 1779 of 1974 (90.12%), older 1403 of 1587 (88.41%).
	const programs, minPercent = 60, 80
	total, seen, olderTotal, olderSeen, colCallsSeen, letInsertsSeen, assignInsertsSeen, dropWritesSeen := 0, 0, 0, 0, 0, 0, 0, 0
	unseen := map[string]int{}
	for idx, found := 0, 0; found < programs; idx++ {
		src, _ := generateStructuredProgramWithStatsForVersion(newRNG(defaultRandomSeed, idx), true, idx*2)
		if !strings.Contains(src, "Pool[") && !strings.Contains(src, "soa [") {
			continue
		}
		found++
		whole, want := runObserved(t, src, nil)
		if want == "rejected" {
			t.Fatalf("program %d is rejected", idx)
		}
		var writes []int
		var kinds []string
		var isMatch []bool
		var callees []string
		var insertTypes []*interp.Type
		var isAssignInsert []bool
		var isDrop []bool
		var isQuestion []bool
		walkStmts(whole, func(n int, s interp.Stmt, fn string) bool {
			if writesPoolSoa(s, fn) {
				writes = append(writes, n)
				kinds = append(kinds, fmt.Sprintf("%s %T", fn, s))
				_, m := s.(*interp.MatchStmt)
				isMatch = append(isMatch, m)
				callee := ""
				if cs, ok := s.(*interp.CallStmt); ok && cs.Call.Kind == interp.CallUser {
					callee = cs.Call.Name
				}
				callees = append(callees, callee)
				var insType *interp.Type
				if ld, ok := s.(*interp.LetDecl); ok {
					insType = ld.ResolvedType
				}
				insertTypes = append(insertTypes, insType)
				assignIns := false
				if as, ok := s.(*interp.AssignStmt); ok {
					if c, ok := as.Value.(*interp.CallExpr); ok && c.Kind == interp.CallInsert {
						assignIns = true
					}
				}
				isAssignInsert = append(isAssignInsert, assignIns)
				_, d := s.(*interp.DropStmt)
				isDrop = append(isDrop, d)
				_, q := s.(*interp.QuestionStmt)
				isQuestion = append(isQuestion, q)
			}
			return false
		})
		for i, w := range writes {
			baseWant := want
			if isMatch[i] {
				_, baseWant = runObserved(t, src, func(base *interp.Program) {
					if !clearMatchArms(base, w) {
						t.Fatalf("program %d: clearMatchArms missed statement %d (%s)", idx, w, kinds[i])
					}
				})
				if baseWant == "rejected" {
					t.Fatalf("program %d with cleared match arms %d (%s) is rejected", idx, w, kinds[i])
				}
			} else if callees[i] != "" {
				_, baseWant = runObserved(t, src, func(base *interp.Program) {
					stripFnPrints(base, callees[i])
				})
				if baseWant == "rejected" {
					t.Fatalf("program %d with stripped prints in %s (%s) is rejected", idx, callees[i], kinds[i])
				}
			}
			_, got := runObserved(t, src, func(p *interp.Program) {
				if insertTypes[i] != nil {
					walkStmts(p, func(n int, s interp.Stmt, _ string) bool {
						if n == w {
							ld := s.(*interp.LetDecl)
							ld.Type = typeExprFor(insertTypes[i])
							ld.Init = &interp.CallExpr{Name: "zeroed"}
						}
						return false
					})
				} else {
					walkStmts(p, func(n int, _ interp.Stmt, _ string) bool { return n == w })
				}
				// Only now, since taking statements away changes the numbers.
				if callees[i] != "" {
					stripFnPrints(p, callees[i])
				}
			})
			// Every write but column calls, inserts, drop, and ? statements, which joined the sample later.
			// A threshold of their own keeps the larger sample from hiding a loss here.
			older := callees[i] != "soa_col_touch" && insertTypes[i] == nil && !isAssignInsert[i] && !isDrop[i] && !isQuestion[i]
			total++
			if older {
				olderTotal++
			}
			switch got {
			case "rejected":
				t.Fatalf("program %d without statement %d (%s) is rejected", idx, w, kinds[i])
			case baseWant:
				unseen[kinds[i]]++
			default:
				seen++
				if older {
					olderSeen++
				}
				if callees[i] == "soa_col_touch" {
					colCallsSeen++
				}
				if insertTypes[i] != nil {
					letInsertsSeen++
				}
				if isAssignInsert[i] {
					assignInsertsSeen++
				}
				if isDrop[i] {
					dropWritesSeen++
				}
			}
		}
	}
	if total == 0 || seen*100 < total*minPercent {
		t.Fatalf("%d of %d writes to pools and columns show in the output, want at least %d%%; the others: %v", seen, total, minPercent, unseen)
	}
	if olderTotal == 0 || olderSeen*100 < olderTotal*minPercent {
		t.Fatalf("%d of %d older writes to pools and columns show in the output, want at least %d%%; all unseen writes: %v", olderSeen, olderTotal, minPercent, unseen)
	}
	if colCallsSeen == 0 {
		t.Fatal("no soa_col_touch column calls observed")
	}
	if letInsertsSeen == 0 {
		t.Fatal("no let insert(...) pool writes observed")
	}
	if assignInsertsSeen == 0 {
		t.Fatal("no assign insert(...) pool writes observed")
	}
	if dropWritesSeen == 0 {
		t.Fatal("no drop pool/column writes observed")
	}
	t.Logf("%d of %d writes to pools and columns show in the output (%.2f%%, older=%d/%d %.2f%%, soa_col_touch=%d, let_insert=%d, assign_insert=%d, drop_write=%d); the others: %v",
		seen, total, 100*float64(seen)/float64(total), olderSeen, olderTotal, 100*float64(olderSeen)/float64(olderTotal), colCallsSeen, letInsertsSeen, assignInsertsSeen, dropWritesSeen, unseen)
}

// TestRandomLanesStoresObserved deletes each call statement of store4 and
// store8 from the default random programs, one at a time, and checks that both
// widths affect the output and that no reached store in lanes_step is invisible.
func TestRandomLanesStoresObserved(t *testing.T) {
	t.Parallel()
	type storeSite struct {
		idx  int
		fn   string
		name string
	}
	total := map[string]int{"store4": 0, "store8": 0}
	seen := map[string]int{"store4": 0, "store8": 0}
	unseenLanes := 0
	for i := 0; i < defaultRandomCount; i++ {
		src, _ := generateRandomProgramWithStats(defaultRandomSeed, i)
		if !strings.Contains(src, "store4(") && !strings.Contains(src, "store8(") {
			continue
		}
		whole, want := runObserved(t, src, nil)
		var sites []storeSite
		walkStmts(whole, func(n int, s interp.Stmt, fn string) bool {
			if cs, ok := s.(*interp.CallStmt); ok && (cs.Call.Name == "store4" || cs.Call.Name == "store8") {
				sites = append(sites, storeSite{idx: n, fn: fn, name: cs.Call.Name})
			}
			return false
		})
		if len(sites) == 0 {
			continue
		}
		if want == "rejected" {
			t.Fatalf("program %d is rejected", i)
		}
		for _, site := range sites {
			_, got := runObserved(t, src, func(p *interp.Program) {
				walkStmts(p, func(n int, _ interp.Stmt, _ string) bool { return n == site.idx })
			})
			if got == "rejected" {
				t.Fatalf("program %d without %s at stmt %d (%s) is rejected", i, site.name, site.idx, site.fn)
			}
			total[site.name]++
			if got != want {
				seen[site.name]++
			} else if strings.HasPrefix(site.fn, "lanes_step") {
				unseenLanes++
				t.Errorf("program %d: deleting %s in %s (stmt %d) did not change output", i, site.name, site.fn, site.idx)
			}
		}
	}
	for _, w := range []string{"store4", "store8"} {
		if seen[w] == 0 {
			t.Fatalf("no %s deletion changed the output (total %d)", w, total[w])
		}
	}
	t.Logf("store4: %d/%d observed, store8: %d/%d observed, unseen in lanes_step: %d",
		seen["store4"], total["store4"], seen["store8"], total["store8"], unseenLanes)
}

func exprHasUserCall(e interp.Expr) bool {
	if e == nil {
		return false
	}
	switch x := e.(type) {
	case *interp.ParenExpr:
		return exprHasUserCall(x.Inner)
	case *interp.UnaryExpr:
		return exprHasUserCall(x.Operand)
	case *interp.BinaryExpr:
		return exprHasUserCall(x.Left) || exprHasUserCall(x.Right)
	case *interp.FieldExpr:
		return exprHasUserCall(x.Base)
	case *interp.IndexExpr:
		return exprHasUserCall(x.Base) || exprHasUserCall(x.Index)
	case *interp.CallExpr:
		if x.Kind == interp.CallUser || x.Kind == interp.CallPrint {
			return true
		}
		for _, a := range x.Args {
			if exprHasUserCall(a) {
				return true
			}
		}
	case *interp.StructLitExpr:
		for _, f := range x.Fields {
			if exprHasUserCall(f.Value) {
				return true
			}
		}
	case *interp.ArrayLitExpr:
		for _, el := range x.Elems {
			if exprHasUserCall(el) {
				return true
			}
		}
	case *interp.CaseValueExpr:
		for _, a := range x.Args {
			if exprHasUserCall(a) {
				return true
			}
		}
	case *interp.QuestionExpr:
		return exprHasUserCall(x.Operand)
	}
	return false
}

// TestRandomViewsWritesObserved deletes each pure assignment in views programs,
// one at a time, and checks that at least half of them change the output (15.7).
// Many others leave the value as it was, such as `&= 7` for a small number.
// Assignments whose RHS calls a user function are skipped so output printed
// inside the RHS is not counted as observing the write.
func TestRandomViewsWritesObserved(t *testing.T) {
	t.Parallel()
	const programs, minPercent = 16, 50
	total, seen := 0, 0
	for k := 0; k < programs; k++ {
		idx := 2*k + 1 // odd indices use generateViewsProgram
		src := generateRandomProgram(defaultRandomSeed, idx)
		whole, want := runObserved(t, src, nil)
		if want == "rejected" {
			t.Fatalf("views program %d is rejected", idx)
		}
		var writes []int
		walkStmts(whole, func(n int, s interp.Stmt, _ string) bool {
			if as, ok := s.(*interp.AssignStmt); ok && !exprHasUserCall(as.Value) && !exprHasUserCall(as.Target) {
				writes = append(writes, n)
			}
			return false
		})
		for _, w := range writes {
			_, got := runObserved(t, src, func(p *interp.Program) {
				walkStmts(p, func(n int, _ interp.Stmt, _ string) bool { return n == w })
			})
			total++
			if got == "rejected" {
				t.Fatalf("views program %d without assignment %d is rejected", idx, w)
			}
			if got != want {
				seen++
			}
		}
	}
	if total == 0 || seen*100 < total*minPercent {
		t.Fatalf("%d of %d assignments in views programs show in the output (%.1f%%), want at least %d%%",
			seen, total, 100*float64(seen)/float64(max(total, 1)), minPercent)
	}
	t.Logf("%d of %d assignments in views programs show in the output (%.1f%%)",
		seen, total, 100*float64(seen)/float64(max(total, 1)))
}

// TestRandomDefaultV007Coverage checks that the default random programs
// (seed 1, indices 0..defaultRandomCount-1) cover v0.0.7 constructs:
// whole column arguments (21.10), lanes and masks (28), and @noalloc (29).
func TestRandomDefaultV007Coverage(t *testing.T) {
	t.Parallel()
	counts := map[string]int{
		"column_arg_ref":             0,
		"column_arg_mut":             0,
		"load4":                      0,
		"load8":                      0,
		"store4":                     0,
		"store8":                     0,
		"any_of":                     0,
		"all_of":                     0,
		"count_of":                   0,
		"mask_select":                0,
		"cross_mask_select_4":        0,
		"cross_mask_select_8":        0,
		"noalloc":                    0,
		"lanes_float_add":            0,
		"lanes_float_sub":            0,
		"lanes_float_mul":            0,
		"lanes_float_div":            0,
		"lanes_float_neg":            0,
		"lanes_sqrt":                 0,
		"lanes_f32_add_4":            0,
		"lanes_f32_add_8":            0,
		"lanes_f32_sub_4":            0,
		"lanes_f32_sub_8":            0,
		"lanes_f32_mul_4":            0,
		"lanes_f32_mul_8":            0,
		"lanes_f32_div_4":            0,
		"lanes_f32_div_8":            0,
		"lanes_f32_neg_4":            0,
		"lanes_f32_neg_8":            0,
		"lanes_f32_sqrt_4":           0,
		"lanes_f32_sqrt_8":           0,
		"lanes_f32_sqrt_neg_4":       0,
		"lanes_f32_sqrt_neg_8":       0,
		"lanes_f32_add_assign_4":     0,
		"lanes_f32_add_assign_8":     0,
		"lanes_f32_sub_assign_4":     0,
		"lanes_f32_sub_assign_8":     0,
		"lanes_f32_mul_assign_4":     0,
		"lanes_f32_mul_assign_8":     0,
		"lanes_f32_div_assign_4":     0,
		"lanes_f32_div_assign_8":     0,
		"lanes_f64_add_4":            0,
		"lanes_f64_add_8":            0,
		"lanes_f64_sub_4":            0,
		"lanes_f64_sub_8":            0,
		"lanes_f64_mul_4":            0,
		"lanes_f64_mul_8":            0,
		"lanes_f64_div_4":            0,
		"lanes_f64_div_8":            0,
		"lanes_f64_neg_4":            0,
		"lanes_f64_neg_8":            0,
		"lanes_f64_sqrt_4":           0,
		"lanes_f64_sqrt_8":           0,
		"lanes_f64_sqrt_neg_4":       0,
		"lanes_f64_sqrt_neg_8":       0,
		"lanes_f64_add_assign_4":     0,
		"lanes_f64_add_assign_8":     0,
		"lanes_f64_sub_assign_4":     0,
		"lanes_f64_sub_assign_8":     0,
		"lanes_f64_mul_assign_4":     0,
		"lanes_f64_mul_assign_8":     0,
		"lanes_f64_div_assign_4":     0,
		"lanes_f64_div_assign_8":     0,
		"lanes_int_add_4":            0,
		"lanes_int_add_8":            0,
		"lanes_int_sub_4":            0,
		"lanes_int_sub_8":            0,
		"lanes_i32_neg_4":            0,
		"lanes_i32_neg_8":            0,
		"lanes_int_and_4":            0,
		"lanes_int_and_8":            0,
		"lanes_int_or_4":             0,
		"lanes_int_or_8":             0,
		"lanes_int_xor_4":            0,
		"lanes_int_xor_8":            0,
		"lanes_int_and_assign_4":     0,
		"lanes_int_and_assign_8":     0,
		"lanes_int_or_assign_4":      0,
		"lanes_int_or_assign_8":      0,
		"lanes_int_xor_assign_4":     0,
		"lanes_int_xor_assign_8":     0,
		"lanes_int_not_4":            0,
		"lanes_int_not_8":            0,
		"lanes_int_shr_4":            0,
		"lanes_int_shr_8":            0,
		"lanes_wrapping_add_4":       0,
		"lanes_wrapping_add_8":       0,
		"lanes_wrapping_sub_4":       0,
		"lanes_wrapping_sub_8":       0,
		"lanes_wrapping_mul_4":       0,
		"lanes_wrapping_mul_8":       0,
		"lanes_wrapping_shl_4":       0,
		"lanes_wrapping_shl_8":       0,
		"lanes_caught_load4_r0201":   0,
		"lanes_caught_load8_r0201":   0,
		"lanes_caught_store4_r0201":  0,
		"lanes_caught_store8_r0201":  0,
		"lanes_competing_s0_r0201":   0,
		"lanes_competing_s1_r0101":   0,
		"lanes_competing_s2_r0201":   0,
		"lanes_competing_s3_r0103":   0,
		"lanes_competing_s4_r0101":   0,
		"lanes_select_untaken_r0101": 0,
		"lanes_reduce_vs_scalar_f32": 0,
		"lanes_reduce_vs_scalar_f64": 0,
		"lanes_reduce_vs_scalar_i32": 0,
		"lanes_reduce_vs_scalar_u32": 0,
		"lanes_cmp":                  0,
		"mask_and":                   0,
		"mask_or":                    0,
		"mask_not":                   0,
	}
	for _, lt := range lanesTypes {
		counts[lt.name] = 0
	}
	for _, mt := range maskTypes {
		counts[mt.name] = 0
	}
	floatBinOpName := map[interp.TokenKind]string{
		interp.TokPlus:  "add",
		interp.TokMinus: "sub",
		interp.TokStar:  "mul",
		interp.TokSlash: "div",
	}
	floatAssignOpName := map[interp.TokenKind]string{
		interp.TokPlusEq:  "add",
		interp.TokMinusEq: "sub",
		interp.TokStarEq:  "mul",
		interp.TokSlashEq: "div",
	}
	lanesStops := map[string]int{}
	lanesTotal := 0
	type lanesTryKey struct {
		elem  string
		op    string
		width int
		lane  int
	}
	lanesTryOK := map[lanesTryKey]int{}
	lanesTryStop := map[lanesTryKey]map[string]int{}
	recordLanesTryOut := func(out string) {
		lines := strings.Split(out, "\n")
		for _, line := range lines {
			switch {
			case line == "LMEM_ERR:load:4":
				counts["lanes_caught_load4_r0201"]++
			case line == "LMEM_ERR:load:8":
				counts["lanes_caught_load8_r0201"]++
			case line == "LMEM_ERR:store:4":
				counts["lanes_caught_store4_r0201"]++
			case line == "LMEM_ERR:store:8":
				counts["lanes_caught_store8_r0201"]++
			case line == "LSEL_OVF:101":
				counts["lanes_select_untaken_r0101"]++
			case line == "LCOMP:0:201":
				counts["lanes_competing_s0_r0201"]++
			case line == "LCOMP:1:101":
				counts["lanes_competing_s1_r0101"]++
			case line == "LCOMP:2:201":
				counts["lanes_competing_s2_r0201"]++
			case line == "LCOMP:3:103":
				counts["lanes_competing_s3_r0103"]++
			case line == "LCOMP:4:101":
				counts["lanes_competing_s4_r0101"]++
			case strings.HasPrefix(line, "LCOMP:"):
				t.Fatalf("unexpected LCOMP marker %q", line)
			case strings.HasPrefix(line, "LRED_OK:"):
				el := strings.TrimPrefix(line, "LRED_OK:")
				counts["lanes_reduce_vs_scalar_"+el]++
			}
		}
		for li := 0; li+2 < len(lines); li++ {
			line := lines[li]
			var isOK bool
			var rest string
			switch {
			case strings.HasPrefix(line, "LTRY_OK:"):
				isOK, rest = true, strings.TrimPrefix(line, "LTRY_OK:")
			case strings.HasPrefix(line, "LTRY_ERR:"):
				isOK, rest = false, strings.TrimPrefix(line, "LTRY_ERR:")
			default:
				continue
			}
			parts := strings.Split(rest, ":")
			if len(parts) != 3 {
				t.Fatalf("malformed LTRY marker %q", line)
			}
			w, errW := strconv.Atoi(parts[2])
			lane, errK := strconv.Atoi(lines[li+1])
			if errW != nil || errK != nil {
				t.Fatalf("malformed LTRY numbers %q / %q", line, lines[li+1])
			}
			key := lanesTryKey{elem: parts[0], op: parts[1], width: w, lane: lane}
			if isOK {
				lanesTryOK[key]++
			} else {
				if lanesTryStop[key] == nil {
					lanesTryStop[key] = map[string]int{}
				}
				lanesTryStop[key][lines[li+2]]++
			}
			li += 2
		}
	}
	for i := 0; i < defaultRandomCount; i++ {
		src, _ := generateRandomProgramWithStats(defaultRandomSeed, i)
		if strings.Contains(src, "\n@noalloc\n") || strings.HasPrefix(src, "@noalloc\n") {
			counts["noalloc"]++
		}
		toks, err := interp.Lex([]byte(src))
		if err != nil {
			t.Fatalf("index %d lex: %v", i, err)
		}
		prog, err := interp.Parse(toks)
		if err != nil {
			t.Fatalf("index %d parse: %v", i, err)
		}
		cp, err := interp.Check(prog)
		if err != nil {
			t.Fatalf("index %d check: %v", i, err)
		}
		type fnRange struct {
			start, end int
			helper     bool // makes no stop of its own on purpose
		}
		var lanesRanges []fnRange
		for fi, fn := range prog.Funcs {
			if strings.HasPrefix(fn.Name, "lanes_") {
				helper := fn.Name != "lanes_step" && !strings.HasPrefix(fn.Name, "lanes_step_") && fn.Name != "lanes_stop"
				if fn.Name == "lanes_step" {
					lanesTotal++
				}
				endLine := 1 << 30
				if fi+1 < len(prog.Funcs) {
					endLine = prog.Funcs[fi+1].Pos.Line - 1
				}
				lanesRanges = append(lanesRanges, fnRange{fn.Pos.Line, endLine, helper})
			}
		}
		if len(lanesRanges) > 0 {
			var out bytes.Buffer
			// A failed assertion in a function on lanes is a wrong value, also
			// when an attempt catches it; a helper stops only inside an attempt.
			checkStop := func(stop *interp.StopError, caught bool) {
				for _, r := range lanesRanges {
					if stop.Pos.Line < r.start || stop.Pos.Line > r.end {
						continue
					}
					if stop.Code == "R0301" || r.helper && !caught {
						t.Errorf("index %d: unexpected stop %s (caught: %v) at %d:%d in a function on lanes: %s\n%s",
							i, stop.Code, caught, stop.Pos.Line, stop.Pos.Col, stop.Msg, src)
					} else if !caught {
						lanesStops[stop.Code]++
					}
					return
				}
			}
			stop := interp.Run(cp, interp.RunOptions{
				VirtualClock: true,
				WriteLine: func(b []byte) error {
					out.Write(b)
					return nil
				},
				OnStop: func(stop *interp.StopError) { checkStop(stop, true) },
			})
			recordLanesTryOut(out.String())
			if stop != nil && !stop.IsInternal && !stop.IsMemErr {
				checkStop(stop, false)
			}
		}
		maskOrigin := map[string]string{}
		negFloatArr := map[string]bool{}
		// Skip the fixed fallback 3rd arg of outer cross-mask select (r4 + filled(0.5)
		// and a8 + s8) so per-width float + - * / counts reflect drawn operators only.
		skipFixedFloatArith := false
		maskElemOf := func(e interp.Expr) string {
			e = unwrapParen(e)
			switch x := e.(type) {
			case *interp.IdentExpr:
				return maskOrigin[x.Name]
			case *interp.BinaryExpr:
				if x.Left.GetType() != nil {
					if lt, ok := lanesTypeForKind(x.Left.GetType().Kind); ok {
						return lt.elem
					}
				}
			}
			return ""
		}
		var walkE func(e interp.Expr)
		walkE = func(e interp.Expr) {
			if e == nil {
				return
			}
			if et := e.GetType(); et != nil {
				if name, ok := lanesOrMaskTypeName(et.Kind); ok {
					counts[name]++
				}
			}
			switch x := e.(type) {
			case *interp.ParenExpr:
				walkE(x.Inner)
			case *interp.UnaryExpr:
				if et := x.GetType(); et != nil {
					switch {
					case isFloatLanesTypeKind(et.Kind) && x.Op == interp.TokMinus:
						counts["lanes_float_neg"]++
						lt, _ := lanesTypeForKind(et.Kind)
						counts[fmt.Sprintf("lanes_%s_neg_%d", lt.elem, lt.lanes)]++
					case et.Kind == interp.TyI32x4 && x.Op == interp.TokMinus:
						counts["lanes_i32_neg_4"]++
					case et.Kind == interp.TyI32x8 && x.Op == interp.TokMinus:
						counts["lanes_i32_neg_8"]++
					case isIntLanesTypeKind(et.Kind) && x.Op == interp.TokTilde:
						if w, ok := lanesCountForKind(et.Kind); ok {
							counts[fmt.Sprintf("lanes_int_not_%d", w)]++
						}
					case isMaskTypeKind(et.Kind) && x.Op == interp.TokTilde:
						counts["mask_not"]++
					}
				}
				walkE(x.Operand)
			case *interp.BinaryExpr:
				if et := x.GetType(); et != nil {
					switch {
					case isFloatLanesTypeKind(et.Kind):
						if name, ok := floatBinOpName[x.Op]; ok {
							counts["lanes_float_"+name]++
							if !skipFixedFloatArith {
								lt, _ := lanesTypeForKind(et.Kind)
								counts[fmt.Sprintf("lanes_%s_%s_%d", lt.elem, name, lt.lanes)]++
							}
						}
					case isIntLanesTypeKind(et.Kind):
						if w, ok := lanesCountForKind(et.Kind); ok {
							switch x.Op {
							case interp.TokPlus:
								counts[fmt.Sprintf("lanes_int_add_%d", w)]++
							case interp.TokMinus:
								counts[fmt.Sprintf("lanes_int_sub_%d", w)]++
							case interp.TokAmp:
								counts[fmt.Sprintf("lanes_int_and_%d", w)]++
							case interp.TokPipe:
								counts[fmt.Sprintf("lanes_int_or_%d", w)]++
							case interp.TokCaret:
								counts[fmt.Sprintf("lanes_int_xor_%d", w)]++
							case interp.TokShr:
								counts[fmt.Sprintf("lanes_int_shr_%d", w)]++
							}
						}
					case isMaskTypeKind(et.Kind):
						switch x.Op {
						case interp.TokAmp:
							counts["mask_and"]++
						case interp.TokPipe:
							counts["mask_or"]++
						case interp.TokEqEq, interp.TokNotEq, interp.TokLt, interp.TokLtEq, interp.TokGt, interp.TokGtEq:
							counts["lanes_cmp"]++
						}
					}
				}
				walkE(x.Left)
				walkE(x.Right)
			case *interp.FieldExpr:
				walkE(x.Base)
			case *interp.IndexExpr:
				walkE(x.Base)
				walkE(x.Index)
			case *interp.CallExpr:
				switch x.Kind {
				case interp.CallLoad4:
					counts["load4"]++
				case interp.CallLoad8:
					counts["load8"]++
				case interp.CallStore4:
					counts["store4"]++
				case interp.CallStore8:
					counts["store8"]++
				case interp.CallAnyOf:
					counts["any_of"]++
				case interp.CallAllOf:
					counts["all_of"]++
				case interp.CallCountOf:
					counts["count_of"]++
				case interp.CallSqrt:
					if len(x.Args) == 1 && x.Args[0].GetType() != nil && isFloatLanesTypeKind(x.Args[0].GetType().Kind) {
						counts["lanes_sqrt"]++
						lt, _ := lanesTypeForKind(x.Args[0].GetType().Kind)
						counts[fmt.Sprintf("lanes_%s_sqrt_%d", lt.elem, lt.lanes)]++
						if loadCall, ok := unwrapParen(x.Args[0]).(*interp.CallExpr); ok && len(loadCall.Args) >= 1 &&
							((lt.lanes == 4 && loadCall.Kind == interp.CallLoad4) || (lt.lanes == 8 && loadCall.Kind == interp.CallLoad8)) {
							if id, ok := unwrapParen(loadCall.Args[0]).(*interp.IdentExpr); ok && negFloatArr[id.Name] {
								counts[fmt.Sprintf("lanes_%s_sqrt_neg_%d", lt.elem, lt.lanes)]++
							}
						}
					}
				case interp.CallWrappingAdd:
					if len(x.Args) == 2 && x.Args[0].GetType() != nil && isIntLanesTypeKind(x.Args[0].GetType().Kind) {
						if w, ok := lanesCountForKind(x.Args[0].GetType().Kind); ok {
							counts[fmt.Sprintf("lanes_wrapping_add_%d", w)]++
						}
					}
				case interp.CallWrappingSub:
					if len(x.Args) == 2 && x.Args[0].GetType() != nil && isIntLanesTypeKind(x.Args[0].GetType().Kind) {
						if w, ok := lanesCountForKind(x.Args[0].GetType().Kind); ok {
							counts[fmt.Sprintf("lanes_wrapping_sub_%d", w)]++
						}
					}
				case interp.CallWrappingMul:
					if len(x.Args) == 2 && x.Args[0].GetType() != nil && isIntLanesTypeKind(x.Args[0].GetType().Kind) {
						if w, ok := lanesCountForKind(x.Args[0].GetType().Kind); ok {
							counts[fmt.Sprintf("lanes_wrapping_mul_%d", w)]++
						}
					}
				case interp.CallWrappingShl:
					if len(x.Args) == 2 && x.Args[0].GetType() != nil && isIntLanesTypeKind(x.Args[0].GetType().Kind) {
						if w, ok := lanesCountForKind(x.Args[0].GetType().Kind); ok {
							counts[fmt.Sprintf("lanes_wrapping_shl_%d", w)]++
						}
					}
				case interp.CallSelect:
					if len(x.Args) == 3 && x.Args[0].GetType() != nil && isMaskTypeKind(x.Args[0].GetType().Kind) {
						counts["mask_select"]++
						if x.Args[1].GetType() != nil {
							if lt, ok := lanesTypeForKind(x.Args[1].GetType().Kind); ok {
								if orig := maskElemOf(x.Args[0]); orig != "" && orig != lt.elem {
									counts[fmt.Sprintf("cross_mask_select_%d", lt.lanes)]++
								}
							}
						}
					}
				}
				outerSelect := x.Kind == interp.CallSelect && len(x.Args) == 3
				if outerSelect {
					inner, ok := unwrapParen(x.Args[1]).(*interp.CallExpr)
					outerSelect = ok && inner.Kind == interp.CallSelect
				}
				for j, a := range x.Args {
					if fe, ok := unwrapParen(a).(*interp.FieldExpr); ok && fe.IsSoaCol {
						if j < len(x.ArgMut) && x.ArgMut[j] {
							counts["column_arg_mut"]++
						} else {
							counts["column_arg_ref"]++
						}
					}
					if outerSelect && j == 2 {
						prev := skipFixedFloatArith
						skipFixedFloatArith = true
						walkE(a)
						skipFixedFloatArith = prev
					} else {
						walkE(a)
					}
				}
			case *interp.StructLitExpr:
				for _, f := range x.Fields {
					walkE(f.Value)
				}
			case *interp.ArrayLitExpr:
				for _, el := range x.Elems {
					walkE(el)
				}
			case *interp.CaseValueExpr:
				for _, a := range x.Args {
					walkE(a)
				}
			case *interp.QuestionExpr:
				walkE(x.Operand)
			}
		}
		var walkS func(s interp.Stmt)
		walkS = func(s interp.Stmt) {
			if s == nil {
				return
			}
			switch st := s.(type) {
			case *interp.Block:
				for _, bs := range st.Stmts {
					walkS(bs)
				}
			case *interp.LetDecl:
				if st.Init != nil && st.Init.GetType() != nil && isMaskTypeKind(st.Init.GetType().Kind) {
					if orig := maskElemOf(st.Init); orig != "" {
						maskOrigin[st.Name] = orig
					}
				}
				hasNeg := false
				if al, ok := unwrapParen(st.Init).(*interp.ArrayLitExpr); ok {
					for _, el := range al.Elems {
						switch x := unwrapParen(el).(type) {
						case *interp.FloatLitExpr:
							if x.Neg {
								hasNeg = true
							}
						case *interp.UnaryExpr:
							if x.Op == interp.TokMinus {
								hasNeg = true
							}
						}
						if hasNeg {
							break
						}
					}
				}
				negFloatArr[st.Name] = hasNeg
				walkE(st.Init)
			case *interp.AssignStmt:
				if tt := st.Target.GetType(); tt != nil {
					switch {
					case isFloatLanesTypeKind(tt.Kind):
						if name, ok := floatAssignOpName[st.Op]; ok {
							counts["lanes_float_"+name]++
							lt, _ := lanesTypeForKind(tt.Kind)
							counts[fmt.Sprintf("lanes_%s_%s_assign_%d", lt.elem, name, lt.lanes)]++
						}
					case isIntLanesTypeKind(tt.Kind):
						if w, ok := lanesCountForKind(tt.Kind); ok {
							switch st.Op {
							case interp.TokPlusEq:
								counts[fmt.Sprintf("lanes_int_add_%d", w)]++
							case interp.TokMinusEq:
								counts[fmt.Sprintf("lanes_int_sub_%d", w)]++
							case interp.TokAmpEq:
								counts[fmt.Sprintf("lanes_int_and_assign_%d", w)]++
							case interp.TokPipeEq:
								counts[fmt.Sprintf("lanes_int_or_assign_%d", w)]++
							case interp.TokCaretEq:
								counts[fmt.Sprintf("lanes_int_xor_assign_%d", w)]++
							case interp.TokShrEq:
								counts[fmt.Sprintf("lanes_int_shr_%d", w)]++
							}
						}
					case isMaskTypeKind(tt.Kind):
						switch st.Op {
						case interp.TokAmpEq:
							counts["mask_and"]++
						case interp.TokPipeEq:
							counts["mask_or"]++
						}
					}
				}
				walkE(st.Target)
				walkE(st.Value)
			case *interp.CallStmt:
				walkE(st.Call)
			case *interp.DropStmt:
				walkE(st.Expr)
			case *interp.QuestionStmt:
				walkE(st.Expr)
			case *interp.IfIsStmt:
				walkE(st.Subject)
				walkS(st.Body)
			case *interp.IfStmt:
				walkE(st.Cond)
				walkS(st.Then)
				walkS(st.Else)
			case *interp.ForRangeStmt:
				walkE(st.Start)
				walkE(st.End)
				walkS(st.Body)
			case *interp.ForCondStmt:
				walkE(st.Cond)
				walkS(st.Body)
			case *interp.ArenaStmt:
				walkE(st.Capacity)
				walkS(st.Body)
			case *interp.ReturnStmt:
				walkE(st.Value)
			case *interp.MatchStmt:
				walkE(st.Subject)
				for _, a := range st.Arms {
					walkS(a.Body)
				}
			case *interp.DeferStmt:
				walkE(st.Call)
			}
		}
		for _, fn := range prog.Funcs {
			clear(maskOrigin)
			clear(negFloatArr)
			walkS(fn.Body)
		}
	}
	t.Logf("default v0.0.7 coverage over %d programs (%d with lanes_step, lanes stops=%v): %v", defaultRandomCount, lanesTotal, lanesStops, counts)
	for k, n := range counts {
		if n == 0 {
			t.Errorf("default random programs (count=%d) never emitted %s", defaultRandomCount, k)
		}
	}

	// Every lane of w4 and w8 in lanes_step_i32 and lanes_step_u32 is seen in
	// the output, also one that a select drops later: one changed bit in one
	// lane changes it.
	var sawI32Mut, sawU32Mut bool
	for i := 0; i < defaultRandomCount; i += 2 {
		src, _ := generateRandomProgramWithStats(defaultRandomSeed, i)
		var elem string
		switch {
		case strings.Contains(src, "fn lanes_step_i32("):
			elem = "i32"
		case strings.Contains(src, "fn lanes_step_u32("):
			elem = "u32"
		default:
			continue
		}
		_, baseOut := runObserved(t, src, nil)
		if baseOut == "rejected" || !strings.Contains(baseOut, "LTRY_OK:"+elem+":") {
			continue // program stopped before reaching lanes_step_<elem>
		}
		for _, width := range []int{4, 8} {
			old := fmt.Sprintf("^ ~bw%d\n", width)
			if strings.Count(src, old) != 1 {
				t.Fatalf("index %d: want one %q in the generated source", i, old)
			}
			for lane := range width {
				bits := make([]string, width)
				for k := range bits {
					bits[k] = "0"
				}
				bits[lane] = "1"
				repl := fmt.Sprintf("^ ~bw%[1]d ^ load%[1]d([%[2]s], 0)\n", width, strings.Join(bits, ", "))
				_, mutOut := runObserved(t, strings.Replace(src, old, repl, 1), nil)
				if mutOut == "rejected" {
					t.Fatalf("index %d: program with lane %d of w%d changed is rejected", i, lane, width)
				}
				if mutOut == baseOut {
					t.Errorf("index %d (%s): lane %d of w%d is not seen in the output", i, elem, lane, width)
				}
			}
		}
		if elem == "i32" {
			sawI32Mut = true
		} else {
			sawU32Mut = true
		}
	}
	if !sawI32Mut || !sawU32Mut {
		t.Errorf("did not find non-stopping i32/u32 lanes programs in default sample (i32=%v, u32=%v)", sawI32Mut, sawU32Mut)
	}
	for _, code := range []string{"R0101", "R0103"} {
		if lanesStops[code] == 0 {
			t.Errorf("default random programs (count=%d) never stopped in lanes with %s", defaultRandomCount, code)
		}
	}
	for _, elem := range []string{"i32", "u32"} {
		for _, w := range []int{4, 8} {
			for _, op := range lanesTryOps(elem) {
				wantCode := "101"
				if op.shift {
					wantCode = "103"
				}
				for k := 0; k < w; k++ {
					key := lanesTryKey{elem: elem, op: op.name, width: w, lane: k}
					if lanesTryOK[key] == 0 {
						t.Errorf("default random programs (count=%d) never ran a succeeding lanes_try_%s_%d(%s) on lane %d",
							defaultRandomCount, op.name, w, elem, k)
					}
					stops := lanesTryStop[key]
					if stops[wantCode] == 0 {
						t.Errorf("default random programs (count=%d) never caught stop R0%s from lanes_try_%s_%d(%s) on lane %d (got %v)",
							defaultRandomCount, wantCode, op.name, w, elem, k, stops)
					}
					for gotCode := range stops {
						if gotCode != wantCode {
							t.Errorf("lanes_try_%s_%d(%s) on lane %d caught unexpected stop code %q, want %q",
								op.name, w, elem, k, gotCode, wantCode)
						}
					}
				}
			}
		}
	}
}

func TestRandomByteLiterals(t *testing.T) {
	t.Parallel()
	var sawConst, sawGlobal, sawIndex bool // sawConst: a local one that is no index and fills no array
	for i := 0; i < 60; i++ {
		if i%2 == 1 {
			continue // views generator
		}
		src := generateRandomProgram(1, i)
		toks, err := interp.Lex([]byte(src))
		if err != nil {
			t.Fatalf("index %d lex: %v\n%s", i, err, src)
		}
		prog, err := interp.Parse(toks)
		if err != nil {
			t.Fatalf("index %d parse: %v\n%s", i, err, src)
		}
		if _, err := interp.Check(prog); err != nil {
			t.Fatalf("index %d check: %v\n%s", i, err, src)
		}
		if _, err := predictChecks(src, fmt.Sprintf("rand_%d.chi", i)); err != nil {
			t.Fatalf("index %d predictChecks: %v\n%s", i, err, src)
		}
		for _, g := range prog.Globals {
			if _, ok := g.Init.(*interp.ByteLitExpr); ok {
				sawGlobal = true
			}
		}
		var walkE func(interp.Expr)
		walkE = func(e interp.Expr) {
			if e == nil {
				return
			}
			switch x := e.(type) {
			case *interp.ByteLitExpr:
				sawConst = true
			case *interp.IndexExpr:
				if _, ok := x.Index.(*interp.ByteLitExpr); ok {
					sawIndex = true
				} else {
					walkE(x.Index)
				}
				walkE(x.Base)
			case *interp.ParenExpr:
				walkE(x.Inner)
			case *interp.UnaryExpr:
				walkE(x.Operand)
			case *interp.BinaryExpr:
				walkE(x.Left)
				walkE(x.Right)
			case *interp.FieldExpr:
				walkE(x.Base)
			case *interp.CallExpr:
				for _, a := range x.Args {
					if _, ok := a.(*interp.ByteLitExpr); ok && x.Name == "filled" {
						continue // A structured program with a byte index has this one.
					}
					walkE(a)
				}
			case *interp.StructLitExpr:
				for _, f := range x.Fields {
					walkE(f.Value)
				}
			case *interp.ArrayLitExpr:
				for _, el := range x.Elems {
					walkE(el)
				}
			case *interp.CaseValueExpr:
				for _, a := range x.Args {
					walkE(a)
				}
			case *interp.QuestionExpr:
				walkE(x.Operand)
			}
		}
		walkStmts(prog, func(_ int, s interp.Stmt, _ string) bool {
			switch st := s.(type) {
			case *interp.LetDecl:
				walkE(st.Init)
			case *interp.AssignStmt:
				walkE(st.Target)
				walkE(st.Value)
			case *interp.CallStmt:
				walkE(st.Call)
			case *interp.ReturnStmt:
				walkE(st.Value)
			}
			return false
		})
	}
	if !sawConst || !sawGlobal || !sawIndex {
		t.Fatalf("random generator missing byte literals: const=%v global=%v index=%v", sawConst, sawGlobal, sawIndex)
	}
}

func isErrOnlyResultType(t *interp.Type) bool {
	return t != nil && t.Kind == interp.TyResult && len(t.Cases) == 2 && t.Cases[0].Payload == nil && t.Cases[1].Payload != nil
}

func TestRandomDefaultSec37Coverage(t *testing.T) {
	t.Parallel()
	counts := map[string]int{
		"drop_mut_call":        0,
		"drop_try_opt":         0,
		"drop_try_res":         0,
		"res1_fn":              0,
		"res1_ok":              0,
		"res1_err":             0,
		"res1_align_1":         0,
		"res1_align_2":         0,
		"res1_align_4":         0,
		"res1_align_8":         0,
		"res1_match":           0,
		"res1_field":           0,
		"res1_array":           0,
		"res1_option":          0,
		"try_stmt_in_res1":     0,
		"try_stmt_in_res2":     0,
		"try_stmt_in_loop":     0,
		"try_stmt_with_defer":  0,
		"if_is_some":           0,
		"if_is_none":           0,
		"else_if_is_some":      0,
		"else_if_is_none":      0,
		"if_is_var":            0,
		"if_is_elem":           0,
		"if_is_field":          0,
		"if_is_call":           0,
		"if_is_copy_elem":      0,
		"if_is_copy_field":     0,
		"if_is_get":            0,
		"if_is_mut_var":        0,
		"if_is_mut_elem":       0,
		"if_is_mut_field":      0,
		"if_is_mut_copy_elem":  0,
		"if_is_mut_copy_field": 0,
		"if_is_mut_get":        0,
		"if_move_is_some":      0,
		"run_try_stmt_ok":      0,
		"run_try_stmt_err":     0,
		"run_drop_opt_ok":      0,
		"run_drop_opt_none":    0,
		"run_drop_res_ok":      0,
		"run_drop_res_err":     0,
		"try_res2_user":        0,
		"drop_res2_try":        0,
		"drop_res2_try_ok":     0,
		"drop_res2_try_err":    0,
		"try_res1_stmt":        0,
		"rand_drop_call":       0,
		"rand_drop_opt_try":    0,
		"rand_drop_res_try":    0,
		"rand_is_call":         0,
		"rand_is_place":        0,
		"rand_is_none":         0,
	}
	res1Sizes := map[int64]int{}

	var placeKeyOf func(interp.Expr) string
	placeKeyOf = func(e interp.Expr) string {
		e = unwrapParen(e)
		switch x := e.(type) {
		case *interp.IdentExpr:
			return x.Name
		case *interp.FieldExpr:
			base := placeKeyOf(x.Base)
			if base == "" {
				return ""
			}
			return base + "." + x.Field
		case *interp.IndexExpr:
			base := placeKeyOf(x.Base)
			if base == "" {
				return ""
			}
			switch ix := unwrapParen(x.Index).(type) {
			case *interp.IntLitExpr:
				if ix.Neg {
					return base + "[-" + ix.Text + "]"
				}
				return base + "[" + ix.Text + "]"
			case *interp.IdentExpr:
				return base + "[" + ix.Name + "]"
			default:
				return ""
			}
		default:
			return ""
		}
	}
	placesOverlap := func(a, b string) bool {
		if a == "" || b == "" {
			return false
		}
		if a == b {
			return true
		}
		if strings.HasPrefix(a, b) && (a[len(b)] == '.' || a[len(b)] == '[') {
			return true
		}
		if strings.HasPrefix(b, a) && (b[len(a)] == '.' || b[len(a)] == '[') {
			return true
		}
		return false
	}
	exprUsesName := func(e interp.Expr, name string) bool {
		if e == nil || name == "" {
			return false
		}
		found := false
		var scanE func(interp.Expr)
		scanE = func(e interp.Expr) {
			if e == nil || found {
				return
			}
			switch x := e.(type) {
			case *interp.IdentExpr:
				if x.Name == name {
					found = true
				}
			case *interp.ParenExpr:
				scanE(x.Inner)
			case *interp.IndexExpr:
				scanE(x.Base)
				scanE(x.Index)
			case *interp.FieldExpr:
				scanE(x.Base)
			case *interp.CallExpr:
				for _, a := range x.Args {
					scanE(a)
				}
			}
		}
		scanE(e)
		return found
	}
	blockMutatesBeforePrint := func(b *interp.Block, place, name string) bool {
		if b == nil || place == "" || name == "" {
			return false
		}
		mutated := false
		printedAfter := false
		var scanS func(interp.Stmt)
		scanS = func(s interp.Stmt) {
			if s == nil || printedAfter {
				return
			}
			switch st := s.(type) {
			case *interp.Block:
				for _, bs := range st.Stmts {
					scanS(bs)
				}
			case *interp.AssignStmt:
				if placesOverlap(placeKeyOf(st.Target), place) {
					mutated = true
				}
			case *interp.CallStmt:
				if st.Call.Kind == interp.CallPrint {
					if mutated {
						for _, a := range st.Call.Args {
							if exprUsesName(a, name) {
								printedAfter = true
								return
							}
						}
					}
					return
				}
				for i, a := range st.Call.Args {
					if i < len(st.Call.ArgMut) && st.Call.ArgMut[i] && placesOverlap(placeKeyOf(a), place) {
						mutated = true
					}
				}
			case *interp.DropStmt:
				e := unwrapParen(st.Expr)
				if q, ok := e.(*interp.QuestionExpr); ok {
					e = unwrapParen(q.Operand)
				}
				if ce, ok := e.(*interp.CallExpr); ok {
					for i, a := range ce.Args {
						if i < len(ce.ArgMut) && ce.ArgMut[i] && placesOverlap(placeKeyOf(a), place) {
							mutated = true
						}
					}
				}
			case *interp.IfStmt:
				scanS(st.Then)
				scanS(st.Else)
			case *interp.IfIsStmt:
				scanS(st.Body)
			}
		}
		scanS(b)
		return printedAfter
	}

	for i := 0; i < defaultRandomCount; i++ {
		src, st := generateRandomProgramWithStats(defaultRandomSeed, i)
		counts["try_res2_user"] += st.cov[covTryResultUser]
		counts["try_res1_stmt"] += st.cov[covTryResultStmt]
		counts["rand_drop_call"] += st.cov[covDropCall]
		counts["rand_drop_opt_try"] += st.cov[covDropOptionTry]
		counts["rand_drop_res_try"] += st.cov[covDropResultTry]
		counts["rand_is_call"] += st.cov[covIsCall]
		counts["rand_is_place"] += st.cov[covIsPlace]
		counts["rand_is_none"] += st.cov[covIsNone]
		toks, err := interp.Lex([]byte(src))
		if err != nil {
			t.Fatalf("index %d lex: %v", i, err)
		}
		prog, err := interp.Parse(toks)
		if err != nil {
			t.Fatalf("index %d parse: %v", i, err)
		}
		cp, err := interp.Check(prog)
		if err != nil {
			t.Fatalf("index %d check: %v", i, err)
		}
		var out bytes.Buffer
		runErr := interp.Run(cp, interp.RunOptions{
			VirtualClock: true,
			WriteLine: func(b []byte) error {
				out.Write(b)
				return nil
			},
		})
		if err := checkStopNotSpecial(runErr); err != nil {
			t.Fatalf("index %d run: %v", i, err)
		}
		origOut := out.String()
		var dropRes2Lines []int
		for _, line := range strings.Split(out.String(), "\n") {
			switch line {
			case "S37_TRY_STMT_OK":
				counts["run_try_stmt_ok"]++
			case "S37_TRY_STMT_ERR":
				counts["run_try_stmt_err"]++
			case "S37_DROP_OPT_OK":
				counts["run_drop_opt_ok"]++
			case "S37_DROP_OPT_NONE":
				counts["run_drop_opt_none"]++
			case "S37_DROP_RES_OK":
				counts["run_drop_res_ok"]++
			case "S37_DROP_RES_ERR":
				counts["run_drop_res_err"]++
			}
		}

		res1FieldStored := false
		res1FieldRead := false
		for _, fn := range prog.Funcs {
			retT := fn.ReturnType
			if isErrOnlyResultType(retT) {
				counts["res1_fn"]++
				errT := retT.Cases[1].Payload
				res1Sizes[errT.Size]++
				switch errT.Align {
				case 1:
					counts["res1_align_1"]++
				case 2:
					counts["res1_align_2"]++
				case 4:
					counts["res1_align_4"]++
				case 8:
					counts["res1_align_8"]++
				}
			}
			hasDefer := false
			var checkDefer func(interp.Stmt)
			checkDefer = func(s interp.Stmt) {
				if s == nil || hasDefer {
					return
				}
				switch st := s.(type) {
				case *interp.Block:
					for _, bs := range st.Stmts {
						checkDefer(bs)
					}
				case *interp.DeferStmt:
					hasDefer = true
				case *interp.IfStmt:
					checkDefer(st.Then)
					checkDefer(st.Else)
				case *interp.IfIsStmt:
					checkDefer(st.Body)
				case *interp.ForRangeStmt:
					checkDefer(st.Body)
				case *interp.ForCondStmt:
					checkDefer(st.Body)
				case *interp.ArenaStmt:
					checkDefer(st.Body)
				case *interp.MatchStmt:
					for _, a := range st.Arms {
						checkDefer(a.Body)
					}
				}
			}
			checkDefer(fn.Body)

			var walkE func(interp.Expr)
			walkE = func(e interp.Expr) {
				if e == nil {
					return
				}
				switch x := e.(type) {
				case *interp.ParenExpr:
					walkE(x.Inner)
				case *interp.UnaryExpr:
					walkE(x.Operand)
				case *interp.BinaryExpr:
					walkE(x.Left)
					walkE(x.Right)
				case *interp.FieldExpr:
					if isErrOnlyResultType(x.GetType()) {
						res1FieldRead = true
					}
					walkE(x.Base)
				case *interp.IndexExpr:
					walkE(x.Base)
					walkE(x.Index)
				case *interp.CallExpr:
					for _, a := range x.Args {
						walkE(a)
					}
				case *interp.StructLitExpr:
					for _, f := range x.Fields {
						if isErrOnlyResultType(f.Value.GetType()) {
							res1FieldStored = true
						}
						walkE(f.Value)
					}
				case *interp.ArrayLitExpr:
					for _, el := range x.Elems {
						walkE(el)
					}
				case *interp.CaseValueExpr:
					if isErrOnlyResultType(x.Typ) {
						if x.Case == "Ok" && !x.HasParens {
							counts["res1_ok"]++
						} else if x.Case == "Err" {
							counts["res1_err"]++
						}
					}
					for _, a := range x.Args {
						walkE(a)
					}
				case *interp.QuestionExpr:
					walkE(x.Operand)
				}
			}
			var walkS func(s interp.Stmt, inLoop bool, afterElse bool)
			walkS = func(s interp.Stmt, inLoop bool, afterElse bool) {
				if s == nil {
					return
				}
				switch st := s.(type) {
				case *interp.Block:
					for _, bs := range st.Stmts {
						walkS(bs, inLoop, false)
					}
				case *interp.LetDecl:
					if st.ResolvedType != nil {
						if st.ResolvedType.Kind == interp.TyArray && isErrOnlyResultType(st.ResolvedType.Elem) {
							counts["res1_array"]++
						}
						if st.ResolvedType.Kind == interp.TyOption && isErrOnlyResultType(st.ResolvedType.Elem) {
							counts["res1_option"]++
						}
					}
					walkE(st.Init)
				case *interp.AssignStmt:
					if fe, ok := unwrapParen(st.Target).(*interp.FieldExpr); ok && isErrOnlyResultType(fe.GetType()) {
						res1FieldStored = true
						walkE(fe.Base)
					} else {
						walkE(st.Target)
					}
					walkE(st.Value)
				case *interp.CallStmt:
					walkE(st.Call)
				case *interp.DropStmt:
					e := unwrapParen(st.Expr)
					isQ := false
					if q, ok := e.(*interp.QuestionExpr); ok {
						isQ = true
						if retT != nil {
							if retT.Kind == interp.TyOption {
								counts["drop_try_opt"]++
							} else if retT.Kind == interp.TyResult {
								counts["drop_try_res"]++
							}
						}
						e = unwrapParen(q.Operand)
					}
					if ce, ok := e.(*interp.CallExpr); ok && ce.Kind == interp.CallUser {
						if isQ && !strings.HasPrefix(fn.Name, "s37_") && !strings.HasPrefix(ce.Name, "s37_") &&
							ce.Typ != nil && ce.Typ.Kind == interp.TyResult && !isErrOnlyResultType(ce.Typ) {
							counts["drop_res2_try"]++
							dropRes2Lines = append(dropRes2Lines, st.Pos.Line)
						}
						for _, m := range ce.ArgMut {
							if m {
								counts["drop_mut_call"]++
								break
							}
						}
					}
					walkE(st.Expr)
				case *interp.QuestionStmt:
					if retT != nil && retT.Kind == interp.TyResult {
						if isErrOnlyResultType(retT) {
							counts["try_stmt_in_res1"]++
						} else {
							counts["try_stmt_in_res2"]++
						}
					}
					if inLoop {
						counts["try_stmt_in_loop"]++
					}
					if hasDefer {
						counts["try_stmt_with_defer"]++
					}
					walkE(st.Expr)
				case *interp.IfIsStmt:
					if st.Case == "Some" {
						counts["if_is_some"]++
						if afterElse {
							counts["else_if_is_some"]++
						}
					} else if st.Case == "None" {
						counts["if_is_none"]++
						if afterElse {
							counts["else_if_is_none"]++
						}
					}
					subj := unwrapParen(st.Subject)
					var mutRoot, mutKey string
					switch sx := subj.(type) {
					case *interp.IdentExpr:
						counts["if_is_var"]++
						mutRoot, mutKey = sx.Name, "if_is_mut_var"
					case *interp.IndexExpr:
						counts["if_is_elem"]++
						mutRoot, mutKey = placeKeyOf(sx), "if_is_mut_elem"
					case *interp.FieldExpr:
						counts["if_is_field"]++
						mutRoot, mutKey = placeKeyOf(sx), "if_is_mut_field"
					case *interp.CallExpr:
						switch sx.Kind {
						case interp.CallCopy:
							if len(sx.Args) == 1 {
								arg := unwrapParen(sx.Args[0])
								switch arg.(type) {
								case *interp.IndexExpr:
									counts["if_is_copy_elem"]++
									mutKey = "if_is_mut_copy_elem"
								case *interp.FieldExpr:
									counts["if_is_copy_field"]++
									mutKey = "if_is_mut_copy_field"
								}
								mutRoot = placeKeyOf(arg)
							}
						case interp.CallGet:
							counts["if_is_get"]++
							if len(sx.Args) >= 1 {
								mutRoot, mutKey = placeKeyOf(sx.Args[0]), "if_is_mut_get"
							}
						default:
							counts["if_is_call"]++
						}
					}
					if st.Case == "Some" && mutRoot != "" && mutKey != "" && blockMutatesBeforePrint(st.Body, mutRoot, st.Binding) {
						counts[mutKey]++
					}
					walkE(st.Subject)
					walkS(st.Body, inLoop, false)
				case *interp.IfStmt:
					walkE(st.Cond)
					walkS(st.Then, inLoop, false)
					walkS(st.Else, inLoop, true)
				case *interp.ForRangeStmt:
					walkE(st.Start)
					walkE(st.End)
					walkS(st.Body, true, false)
				case *interp.ForCondStmt:
					walkE(st.Cond)
					walkS(st.Body, true, false)
				case *interp.ArenaStmt:
					walkE(st.Capacity)
					walkS(st.Body, inLoop, false)
				case *interp.ReturnStmt:
					walkE(st.Value)
				case *interp.MatchStmt:
					if isErrOnlyResultType(st.Subject.GetType()) {
						counts["res1_match"]++
					}
					walkE(st.Subject)
					for _, a := range st.Arms {
						walkS(a.Body, inLoop, false)
					}
				case *interp.DeferStmt:
					walkE(st.Call)
				}
			}
			walkS(fn.Body, false, false)
		}
		if res1FieldStored && res1FieldRead {
			counts["res1_field"]++
		}
		if len(dropRes2Lines) > 0 {
			srcLines := strings.Split(src, "\n")
			runSrc := func(modSrc string) (string, *interp.StopError) {
				mtoks, err := interp.Lex([]byte(modSrc))
				if err != nil {
					t.Fatalf("index %d probe lex: %v", i, err)
				}
				mprog, err := interp.Parse(mtoks)
				if err != nil {
					t.Fatalf("index %d probe parse: %v", i, err)
				}
				mcp, err := interp.Check(mprog)
				if err != nil {
					t.Fatalf("index %d probe check: %v", i, err)
				}
				var mout bytes.Buffer
				merr := interp.Run(mcp, interp.RunOptions{
					VirtualClock: true,
					WriteLine: func(b []byte) error {
						mout.Write(b)
						return nil
					},
				})
				return mout.String(), merr
			}
			for _, ln := range dropRes2Lines {
				if ln <= 0 || ln > len(srcLines) {
					continue
				}
				line := srcLines[ln-1]
				ind := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
				probe := append([]string(nil), srcLines...)
				probe[ln-1] = ind + "print(\"__S37_DROP_RES2_ENTER__\")\n" + line + "\n" + ind + "print(\"__S37_DROP_RES2_OK__\")"
				pOut, pErr := runSrc(strings.Join(probe, "\n"))
				if err := checkStopNotSpecial(pErr); err != nil {
					t.Fatalf("index %d line %d probe run: %v", i, ln, err)
				}
				entered, okHit := 0, 0
				for _, pl := range strings.Split(pOut, "\n") {
					switch pl {
					case "__S37_DROP_RES2_ENTER__":
						entered++
					case "__S37_DROP_RES2_OK__":
						okHit++
					}
				}
				if entered == 0 {
					continue
				}
				omit := append([]string(nil), srcLines...)
				omit[ln-1] = ""
				oOut, oErr := runSrc(strings.Join(omit, "\n"))
				if err := checkStopNotSpecial(oErr); err != nil {
					t.Fatalf("index %d line %d omit run: %v", i, ln, err)
				}
				visibleEffect := oOut != origOut || (oErr == nil) != (runErr == nil)
				if !visibleEffect {
					continue
				}
				if okHit > 0 {
					counts["drop_res2_try_ok"]++
				}
				if entered > okHit && pErr == nil {
					counts["drop_res2_try_err"]++
				}
			}
		}
	}
	for i := 0; i < defaultRandomCount; i++ {
		p := generateRandomResourceProgram(defaultRandomSeed, i)
		counts["if_move_is_some"] += p.counts[rrIfMoveIsSome]
	}
	t.Logf("default section 37 coverage over %d programs (Result[E] sizes=%v): %v", defaultRandomCount, res1Sizes, counts)
	for k, n := range counts {
		if n == 0 {
			t.Errorf("default random programs (count=%d) never emitted %s", defaultRandomCount, k)
		}
	}
	if len(res1Sizes) < 4 {
		t.Errorf("default random programs emitted Result[E] for only %d distinct sizes (%v), want >= 4", len(res1Sizes), res1Sizes)
	}
}

// collectTypedIntBounds parses and typechecks src, recording every integer
// boundary literal paired with its checked type name (for example "i8:127").
func collectTypedIntBounds(t *testing.T, src string, want []string, seen map[string]bool) {
	t.Helper()
	wantSet := make(map[string]bool, len(want))
	for _, w := range want {
		wantSet[w] = true
	}
	toks, err := interp.Lex([]byte(src))
	if err != nil {
		t.Fatalf("lex generated program: %v", err)
	}
	prog, err := interp.Parse(toks)
	if err != nil {
		t.Fatalf("parse generated program: %v", err)
	}
	if _, err := interp.Check(prog); err != nil {
		t.Fatalf("check generated program: %v", err)
	}
	record := func(typ *interp.Type, text string, neg bool) {
		if typ == nil {
			return
		}
		if neg {
			text = "-" + text
		}
		key := typ.Name + ":" + text
		if wantSet[key] {
			seen[key] = true
		}
	}
	var walkE func(interp.Expr)
	walkE = func(e interp.Expr) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *interp.IntLitExpr:
			record(x.Typ, x.Text, x.Neg)
		case *interp.ParenExpr:
			walkE(x.Inner)
		case *interp.UnaryExpr:
			if x.Op == interp.TokMinus {
				if lit, ok := x.Operand.(*interp.IntLitExpr); ok && !lit.Neg {
					record(x.Typ, lit.Text, true)
					return
				}
			}
			walkE(x.Operand)
		case *interp.BinaryExpr:
			walkE(x.Left)
			walkE(x.Right)
		case *interp.FieldExpr:
			walkE(x.Base)
		case *interp.IndexExpr:
			walkE(x.Base)
			walkE(x.Index)
		case *interp.CallExpr:
			for _, a := range x.Args {
				walkE(a)
			}
		case *interp.StructLitExpr:
			for _, f := range x.Fields {
				walkE(f.Value)
			}
		case *interp.ArrayLitExpr:
			for _, el := range x.Elems {
				walkE(el)
			}
		case *interp.CaseValueExpr:
			for _, a := range x.Args {
				walkE(a)
			}
		case *interp.QuestionExpr:
			walkE(x.Operand)
		}
	}
	for _, g := range prog.Globals {
		walkE(g.Init)
	}
	walkStmts(prog, func(_ int, s interp.Stmt, _ string) bool {
		switch st := s.(type) {
		case *interp.LetDecl:
			walkE(st.Init)
		case *interp.AssignStmt:
			walkE(st.Target)
			walkE(st.Value)
		case *interp.CallStmt:
			walkE(st.Call)
		case *interp.IfStmt:
			walkE(st.Cond)
		case *interp.ForRangeStmt:
			walkE(st.Start)
			walkE(st.End)
		case *interp.ForCondStmt:
			walkE(st.Cond)
		case *interp.ArenaStmt:
			walkE(st.Capacity)
		case *interp.ReturnStmt:
			walkE(st.Value)
		case *interp.MatchStmt:
			walkE(st.Subject)
		case *interp.DeferStmt:
			walkE(st.Call)
		}
		return false
	})
}
