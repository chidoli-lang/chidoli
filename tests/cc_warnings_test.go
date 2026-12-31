package tests

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
)

type ccMask uint8

const (
	ccMaskClang ccMask = 1 << iota
	ccMaskGCC
	ccMaskBoth = ccMaskClang | ccMaskGCC
)

func (m ccMask) matches(kind ccKind) bool {
	switch kind {
	case ccClang:
		return m&ccMaskClang != 0
	case ccGCC:
		return m&ccMaskGCC != 0
	default:
		return false
	}
}

type expectedCCWarning struct {
	compilers ccMask
	warning   string
}

// knownCCWarnings lists conformance programs whose generated C is known to
// emit a default C compiler warning, together with which compiler(s) emit it
// and the warning flag name (for example "-Warray-bounds"). Every entry is
// checked in both directions: an unlisted warning fails, and a listed warning
// that no longer appears fails so the list cannot become stale. Only the
// builds of the conformance programs are looked at, not those with --record or
// --replay and not those of TestCompilerStopAgreement.
var knownCCWarnings = map[string][]expectedCCWarning{}

const ccWarningWrapperScript = `#!/bin/sh
if [ -z "$CHIDOLI_CC_STDERR_LOG" ]; then
    exec "$CHIDOLI_REAL_CC" "$@"
fi
if [ "$#" -eq 1 ] && [ "$1" = "--version" ]; then
    exec "$CHIDOLI_REAL_CC" "$@"
fi
LC_ALL=C
export LC_ALL
tmp="${CHIDOLI_CC_STDERR_LOG}.$$"
"$CHIDOLI_REAL_CC" "$@" 2>"$tmp"
rc=$?
if [ -s "$tmp" ]; then
    cat "$tmp" >&2
fi
cat "$tmp" >>"$CHIDOLI_CC_STDERR_LOG"
rm -f "$tmp"
exit $rc
`

// writeCCWarningWrapper writes the CC wrapper script into dir and returns its
// path. The wrapper runs $CHIDOLI_REAL_CC with the same arguments, passes on
// its output and exit code, and creates or appends to $CHIDOLI_CC_STDERR_LOG
// on every non-version invocation (empty when clean). A lone --version
// invocation is passed straight through with exec. The compiler stores no
// result of a build with a script as CC (12.9).
func writeCCWarningWrapper(dir string) (string, error) {
	path := filepath.Join(dir, "cc-warn-wrapper")
	return path, writeScript(path, ccWarningWrapperScript)
}

// writeScript writes a program. It holds ForkLock, so that no test that forks
// meanwhile keeps the file open for writing (ETXTBSY).
func writeScript(path, text string) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	return os.WriteFile(path, []byte(text), 0o755)
}

type ccWarning struct {
	line string
	flag string
}

// extractWarningFlag returns the trailing [-W...] flag name from a C compiler
// warning line (with any trailing '=' trimmed, as GCC prints for e.g.
// [-Warray-bounds=]), or "" if none is present.
func extractWarningFlag(line string) string {
	line = strings.TrimSpace(line)
	if !strings.HasSuffix(line, "]") {
		return ""
	}
	idx := strings.LastIndex(line, "[-W")
	if idx < 0 {
		return ""
	}
	flag := strings.TrimSuffix(line[idx+1:len(line)-1], "=")
	if strings.ContainsAny(flag, " \t[]") {
		return ""
	}
	return flag
}

// linkerWarning is a line of the linker, whatever its path and its prefix are.
var linkerWarning = regexp.MustCompile(`^(\S*[/-])?(ld|ld64|collect2)(\.\w+)?: warning:`)

// parseCCWarnings extracts C compiler warning lines from stderr. Linker
// warnings are not about the generated C and are ignored.
func parseCCWarnings(stderr string) []ccWarning {
	var out []ccWarning
	for _, raw := range strings.Split(stderr, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		if linkerWarning.MatchString(line) {
			continue
		}
		if strings.Contains(line, ": warning:") || strings.HasPrefix(line, "warning:") {
			out = append(out, ccWarning{
				line: line,
				flag: extractWarningFlag(line),
			})
		}
	}
	return out
}

func expectedWarningsFor(known map[string][]expectedCCWarning, relPath string, kind ccKind) []string {
	if relPath == "" {
		return nil
	}
	var out []string
	for _, w := range known[relPath] {
		if w.compilers.matches(kind) {
			out = append(out, w.warning)
		}
	}
	return out
}

// checkCCWarnings verifies that ccStderr for relPath compiled with kind
// contains every warning listed in known for (relPath, kind) and no others.
func checkCCWarnings(relPath, program string, kind ccKind, ccStderr string, known map[string][]expectedCCWarning) error {
	expected := expectedWarningsFor(known, relPath, kind)
	expSet := make(map[string]bool, len(expected))
	for _, f := range expected {
		expSet[f] = true
	}
	warnings := parseCCWarnings(ccStderr)
	seen := make(map[string]bool, len(expected))
	var unexpected []string
	for _, w := range warnings {
		if w.flag != "" && expSet[w.flag] {
			seen[w.flag] = true
			continue
		}
		unexpected = append(unexpected, w.line)
	}
	if len(unexpected) > 0 {
		label := relPath
		if label == "" {
			label = program
		}
		return fmt.Errorf("C compiler (%s) emitted unexpected warning(s) for %s (%s):\n%s",
			kind, label, program, firstLines(ccStderr, 10))
	}
	var missing []string
	for _, f := range expected {
		if !seen[f] {
			missing = append(missing, f)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%s is listed in knownCCWarnings for %s (%s), but the C compiler did not emit those warning(s)",
			relPath, kind, strings.Join(missing, ", "))
	}
	return nil
}

// TestKnownCCWarningsExist checks that every entry in knownCCWarnings names an
// existing conformance test file and a non-empty warning flag.
func TestKnownCCWarningsExist(t *testing.T) {
	t.Parallel()
	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	testSet := make(map[string]bool, len(allTests))
	for _, p := range allTests {
		testSet[p] = true
	}
	for relPath, entries := range knownCCWarnings {
		if !testSet[relPath] {
			t.Errorf("knownCCWarnings entry %q matches no conformance test", relPath)
		}
		if len(entries) == 0 {
			t.Errorf("knownCCWarnings entry %q has no warnings", relPath)
		}
		for _, e := range entries {
			if e.compilers == 0 {
				t.Errorf("knownCCWarnings entry %q has empty compiler mask", relPath)
			}
			if !strings.HasPrefix(e.warning, "-W") {
				t.Errorf("knownCCWarnings entry %q has invalid warning flag %q", relPath, e.warning)
			}
		}
	}
}

func TestExtractWarningFlag(t *testing.T) {
	t.Parallel()
	cases := []struct {
		line string
		want string
	}{
		{"a.c:12:5: warning: shift count >= width of type [-Wshift-count-overflow]", "-Wshift-count-overflow"},
		{"a.c:42:12: warning: array subscript 5 is above array bounds of 'int64_t[3]' [-Warray-bounds=]", "-Warray-bounds"},
		{"a.c:1:1: warning: unnamed warning", ""},
		{"a.c:1:1: warning: message with [brackets]", ""},
		{"a.c:1:1: warning: [-Wfoo] trailing text", ""},
		{"a.c:1:1: warning: bad flag [-Wfoo bar]", ""},
	}
	for _, tc := range cases {
		if got := extractWarningFlag(tc.line); got != tc.want {
			t.Errorf("extractWarningFlag(%q) = %q, want %q", tc.line, got, tc.want)
		}
	}
}

func TestCheckCCWarnings(t *testing.T) {
	t.Parallel()
	const (
		prog      = "v0.6.0/06/oob.chi"
		shiftWarn = "oob.c:12:5: warning: shift count >= width of type [-Wshift-count-overflow]\n    int x = 1 << 40;\n"
		clangOOB  = "oob.c:20:5: warning: array index 5 is past the end of the array [-Warray-bounds]\n"
		gccOOB    = "oob.c:20:5: warning: array subscript 5 is above array bounds of 'int64_t[3]' [-Warray-bounds=]\n"
		gccDiv    = "oob.c:21:5: warning: division by zero [-Wdiv-by-zero]\n"
		unnamed   = "oob.c:22:5: warning: something unexpected\n"
		ldWarn    = "ld: warning: ignoring duplicate libraries: '-lm'\nld64.lld: warning: x\n/usr/bin/ld: warning: y\n/usr/bin/x86_64-linux-gnu-ld.bfd: warning: z\n"
		ownFile   = "/work/world.c:3:1: warning: an ld: warning: in the text\n"
	)

	known := map[string][]expectedCCWarning{
		"v0.6.0/06/clang_only.chi": {{compilers: ccMaskClang, warning: "-Warray-bounds"}},
		"v0.6.0/06/gcc_only.chi":   {{compilers: ccMaskGCC, warning: "-Warray-bounds"}},
		"v0.6.0/06/both.chi":       {{compilers: ccMaskBoth, warning: "-Warray-bounds"}},
		"v0.6.0/06/split.chi": {
			{compilers: ccMaskClang, warning: "-Warray-bounds"},
			{compilers: ccMaskGCC, warning: "-Wdiv-by-zero"},
		},
	}

	cases := []struct {
		name    string
		relPath string
		kind    ccKind
		stderr  string
		wantSub string // empty means expect nil error
	}{
		{"unlisted_clean", prog, ccClang, "", ""},
		{"unlisted_ld_warning_ignored", prog, ccClang, ldWarn, ""},
		{"unlisted_clang_warning", prog, ccClang, shiftWarn, "-Wshift-count-overflow"},
		{"unlisted_gcc_warning", prog, ccGCC, gccOOB, "-Warray-bounds="},
		{"unlisted_ld_in_text", prog, ccClang, ownFile, "world.c"},
		{"unlisted_unnamed_warning", prog, ccClang, unnamed, "something unexpected"},

		{"clang_only_on_clang_warns", "v0.6.0/06/clang_only.chi", ccClang, clangOOB, ""},
		{"clang_only_on_clang_stale", "v0.6.0/06/clang_only.chi", ccClang, "", "did not emit"},
		{"clang_only_on_clang_extra", "v0.6.0/06/clang_only.chi", ccClang, clangOOB + shiftWarn, "-Wshift-count-overflow"},
		{"clang_only_on_gcc_clean", "v0.6.0/06/clang_only.chi", ccGCC, "", ""},
		{"clang_only_on_gcc_warns", "v0.6.0/06/clang_only.chi", ccGCC, gccOOB, "unexpected warning"},

		{"gcc_only_on_gcc_warns", "v0.6.0/06/gcc_only.chi", ccGCC, gccOOB, ""},
		{"gcc_only_on_gcc_stale", "v0.6.0/06/gcc_only.chi", ccGCC, "", "did not emit"},
		{"gcc_only_on_clang_clean", "v0.6.0/06/gcc_only.chi", ccClang, "", ""},
		{"gcc_only_on_clang_warns", "v0.6.0/06/gcc_only.chi", ccClang, clangOOB, "unexpected warning"},

		{"both_on_clang", "v0.6.0/06/both.chi", ccClang, clangOOB, ""},
		{"both_on_gcc", "v0.6.0/06/both.chi", ccGCC, gccOOB, ""},
		{"both_on_gcc_stale", "v0.6.0/06/both.chi", ccGCC, "", "did not emit"},

		{"split_on_clang", "v0.6.0/06/split.chi", ccClang, clangOOB, ""},
		{"split_on_gcc", "v0.6.0/06/split.chi", ccGCC, gccDiv, ""},
		{"split_wrong_compiler_warning", "v0.6.0/06/split.chi", ccClang, gccDiv, "-Wdiv-by-zero"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := checkCCWarnings(tc.relPath, "oob.chi", tc.kind, tc.stderr, known)
			checkErrSubstr(t, err, tc.wantSub)
		})
	}
}

func TestCCWarningWrapper(t *testing.T) {
	t.Parallel()
	// Use spaces in every directory and file name to verify quoting.
	baseDir := filepath.Join(t.TempDir(), "dir with spaces")
	wrapDir := filepath.Join(baseDir, "wrap dir")
	ccDir := filepath.Join(baseDir, "cc dir")
	logDir := filepath.Join(baseDir, "log dir")
	for _, d := range []string{wrapDir, ccDir, logDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	wrapper, err := writeCCWarningWrapper(wrapDir)
	if err != nil {
		t.Fatal(err)
	}

	fakeCC := filepath.Join(ccDir, "my fake cc")
	fakeScript := `#!/bin/sh
if [ "$#" -eq 1 ] && [ "$1" = "--version" ]; then
    printf '%s\n' "$FAKE_VERSION"
    exit 0
fi
printf 'args:'
for a in "$@"; do
    printf ' [%s]' "$a"
done
printf '\n'
if [ -n "$FAKE_STDERR" ]; then
    printf '%s\n' "$FAKE_STDERR" >&2
fi
exit "${FAKE_EXIT:-0}"
`
	if err := writeScript(fakeCC, fakeScript); err != nil {
		t.Fatal(err)
	}

	logPath := filepath.Join(logDir, "cc stderr.log")
	runWrapper := func(extraEnv []string, args ...string) (string, string, int) {
		t.Helper()
		cmd := exec.Command(wrapper, args...)
		cmd.Env = append(os.Environ(),
			"CHIDOLI_REAL_CC="+fakeCC,
			"CHIDOLI_CC_STDERR_LOG="+logPath,
		)
		cmd.Env = append(cmd.Env, extraEnv...)
		var outBuf, errBuf strings.Builder
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
		err := cmd.Run()
		code := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else {
				t.Fatalf("running wrapper: %v", err)
			}
		}
		return outBuf.String(), errBuf.String(), code
	}

	// 1. --version passes through for Clang and GCC and does not create the log.
	for _, tc := range []struct {
		ver  string
		want ccKind
	}{
		{"clang version 18.1.0", ccClang},
		{"gcc (GCC) 14.2.0\nCopyright (C) Free Software Foundation, Inc.", ccGCC},
	} {
		out, errOut, code := runWrapper([]string{"FAKE_VERSION=" + tc.ver}, "--version")
		if code != 0 || errOut != "" || parseCCKind(out) != tc.want {
			t.Fatalf("--version (%s): code=%d out=%q err=%q", tc.want, code, out, errOut)
		}
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("--version should not create stderr log, got stat err=%v", err)
	}

	// 1b. A clean compile (no stderr) still creates an empty log file.
	out, errOut, code := runWrapper(nil, "-O2", "clean.c", "-o", "clean.out")
	if code != 0 || errOut != "" || out != "args: [-O2] [clean.c] [-o] [clean.out]\n" {
		t.Fatalf("clean compile: code=%d out=%q err=%q", code, out, errOut)
	}
	loggedClean, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("clean compile must create stderr log: %v", err)
	}
	if string(loggedClean) != "" {
		t.Fatalf("clean compile stderr log = %q, want empty", string(loggedClean))
	}
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}

	// 2. Arguments with spaces, stdout, stderr, and exit code are passed on,
	//    and stderr is also appended to the log.
	const warnLine = "a b.c:1:5: warning: shift count >= width of type [-Wshift-count-overflow]"
	out, errOut, code = runWrapper(
		[]string{"FAKE_STDERR=" + warnLine, "FAKE_EXIT=0"},
		"-O2", "file with spaces.c", "-o", "out dir/my prog",
	)
	if code != 0 {
		t.Fatalf("compile exit code = %d, want 0", code)
	}
	wantOut := "args: [-O2] [file with spaces.c] [-o] [out dir/my prog]\n"
	if out != wantOut {
		t.Fatalf("stdout = %q, want %q", out, wantOut)
	}
	if errOut != warnLine+"\n" {
		t.Fatalf("stderr = %q, want %q", errOut, warnLine+"\n")
	}
	logged, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("reading log: %v", err)
	}
	if string(logged) != warnLine+"\n" {
		t.Fatalf("logged stderr = %q, want %q", string(logged), warnLine+"\n")
	}

	// 3. Non-zero exit code and stderr are preserved.
	_, errOut, code = runWrapper([]string{"FAKE_STDERR=fatal error", "FAKE_EXIT=7"}, "bad.c")
	if code != 7 || errOut != "fatal error\n" {
		t.Fatalf("failing compile: code=%d stderr=%q, want 7 and %q", code, errOut, "fatal error\n")
	}
}

// TestRunnerCCWarningEndToEnd proves with the real chidoli compiler that a
// C compiler warning hidden by chidoli build makes the conformance runner fail,
// that listing the program in knownWarnings allows the expected warning, that
// a stale list entry fails when the warning disappears, and that paths with
// spaces work end-to-end.
func TestRunnerCCWarningEndToEnd(t *testing.T) {
	t.Parallel()
	const compilerDir = "../compiler/cmd/chidoli"
	requireImplDir(t, "compiler", compilerDir)
	bin := buildImpl(t, compilerDir, "chidoli")

	realCC := os.Getenv("CC")
	if realCC == "" {
		realCC = "clang"
	}

	baseDir := filepath.Join(t.TempDir(), "space dir")
	wrapDir := filepath.Join(baseDir, "cc wrapper")
	if err := os.MkdirAll(wrapDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wrapper, err := writeCCWarningWrapper(wrapDir)
	if err != nil {
		t.Fatal(err)
	}

	const fakeWarn = "fake.c:1:5: warning: shift count >= width of type [-Wshift-count-overflow]"
	quote := func(s string) string {
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	// A stand-in CC that delegates to realCC and adds one fake warning on every
	// non-version compile, simulating a C compiler warning that chidoli build hides.
	warnCC := filepath.Join(baseDir, "warn cc")
	warnCCScript := fmt.Sprintf(`#!/bin/sh
if [ "$#" -eq 1 ] && [ "$1" = "--version" ]; then
    exec %s "$@"
fi
%s "$@"
rc=$?
if [ "$rc" -eq 0 ]; then
    printf '%%s\n' %s >&2
fi
exit $rc
`, quote(realCC), quote(realCC), quote(fakeWarn))
	if err := writeScript(warnCC, warnCCScript); err != nil {
		t.Fatal(err)
	}

	src := []byte("// rule: 2.1\n// expect: run\n// stdout:\n// 42\n// end\nfn main() {\n    print(42)\n}\n")
	hdr, issues := parseTestHeader(src)
	if len(issues) > 0 {
		t.Fatalf("parseTestHeader: %v", issues)
	}
	const relPath = "v0.6.0/02/warn_probe.chi"

	baseRunner := testRunner{kind: implCompiler, bin: bin, timeout: processTimeout}
	kind, err := baseRunner.detectCCKind(t.TempDir(), realCC)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("clean_build_passes", func(t *testing.T) {
		t.Parallel()
		workDir := filepath.Join(t.TempDir(), "work dir")
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			t.Fatal(err)
		}
		r := testRunner{kind: implCompiler, bin: bin, cc: realCC, ccWrapper: wrapper, ccKind: kind, timeout: processTimeout}
		if err := r.runTest(workDir, relPath, src, hdr); err != nil {
			t.Fatalf("clean build failed: %v", err)
		}
	})

	t.Run("fake_warning_fails_unlisted", func(t *testing.T) {
		t.Parallel()
		workDir := filepath.Join(t.TempDir(), "work dir")
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			t.Fatal(err)
		}
		r := testRunner{kind: implCompiler, bin: bin, cc: warnCC, ccWrapper: wrapper, ccKind: kind, timeout: processTimeout}
		err := r.runTest(workDir, relPath, src, hdr)
		checkErrSubstr(t, err, "-Wshift-count-overflow")
	})

	t.Run("fake_warning_passes_when_listed", func(t *testing.T) {
		t.Parallel()
		workDir := filepath.Join(t.TempDir(), "work dir")
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			t.Fatal(err)
		}
		mask := ccMaskClang
		if kind == ccGCC {
			mask = ccMaskGCC
		}
		known := map[string][]expectedCCWarning{
			relPath: {{compilers: mask, warning: "-Wshift-count-overflow"}},
		}
		r := testRunner{kind: implCompiler, bin: bin, cc: warnCC, ccWrapper: wrapper, ccKind: kind, knownWarnings: known, timeout: processTimeout}
		if err := r.runTest(workDir, relPath, src, hdr); err != nil {
			t.Fatalf("listed warning should pass, got: %v", err)
		}
	})

	t.Run("stale_list_entry_fails_when_clean", func(t *testing.T) {
		t.Parallel()
		workDir := filepath.Join(t.TempDir(), "work dir")
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			t.Fatal(err)
		}
		mask := ccMaskClang
		if kind == ccGCC {
			mask = ccMaskGCC
		}
		known := map[string][]expectedCCWarning{
			relPath: {{compilers: mask, warning: "-Wshift-count-overflow"}},
		}
		r := testRunner{kind: implCompiler, bin: bin, cc: realCC, ccWrapper: wrapper, ccKind: kind, knownWarnings: known, timeout: processTimeout}
		err := r.runTest(workDir, relPath, src, hdr)
		checkErrSubstr(t, err, "did not emit")
	})

	t.Run("missing_log_from_misrouted_wrapper_fails", func(t *testing.T) {
		t.Parallel()
		workDir := filepath.Join(t.TempDir(), "work dir")
		elsewhere := filepath.Join(t.TempDir(), "elsewhere.stderr")
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			t.Fatal(err)
		}
		misroutedWrapper := filepath.Join(wrapDir, "cc-misrouted-wrapper")
		misroutedScript := fmt.Sprintf("#!/bin/sh\nCHIDOLI_CC_STDERR_LOG=%s\nexport CHIDOLI_CC_STDERR_LOG\nexec %s \"$@\"\n",
			quote(elsewhere), quote(wrapper))
		if err := writeScript(misroutedWrapper, misroutedScript); err != nil {
			t.Fatal(err)
		}
		r := testRunner{kind: implCompiler, bin: bin, cc: realCC, ccWrapper: misroutedWrapper, ccKind: kind, timeout: processTimeout}
		err := r.runTest(workDir, relPath, src, hdr)
		checkErrSubstr(t, err, "reading CC stderr log")
		if _, statErr := os.Stat(elsewhere); statErr != nil {
			t.Fatalf("expected misrouted wrapper to write %s: %v", elsewhere, statErr)
		}
	})
}
