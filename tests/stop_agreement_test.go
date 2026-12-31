package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

type compilerConfig struct {
	name     string
	cc       string
	sanitize sanitizeMode
	timeout  time.Duration
}

type stopRun struct {
	config string
	res    execResult
}

func detectStopAgreementConfigs() []compilerConfig {
	var configs []compilerConfig
	var clangPath string
	for _, cc := range detectCCompilers() {
		if cc.name == "clang" {
			clangPath = cc.path
		}
		configs = append(configs, compilerConfig{
			name:     cc.name,
			cc:       cc.path,
			sanitize: sanitizeNone,
			timeout:  processTimeout,
		})
	}
	if clangPath != "" {
		configs = append(configs, compilerConfig{
			name:     "clang --sanitize",
			cc:       clangPath,
			sanitize: sanitizeUBSan,
			timeout:  processTimeout,
		})
	}
	return configs
}

func compareStopRuns(r testRunner, program string, hdr testHeader, runs []stopRun) error {
	baseName := filepath.Base(program)
	for _, run := range runs {
		if run.res.exitCode == 102 {
			return fmt.Errorf("%s: %s exited with 102 (sanitizer error)\n  stderr[1]: %q",
				program, run.config, firstLine(run.res.stderr))
		}
		if err := r.checkRuntime(run.res, baseName, hdr); err != nil {
			return fmt.Errorf("%s: %s: %w", program, run.config, err)
		}
		if err := checkSectionStopMessages(program, run.res.stderr, hdr); err != nil {
			return fmt.Errorf("%s: %s: %w", program, run.config, err)
		}
	}
	if len(runs) < 2 {
		return nil
	}
	base := runs[0]
	for _, other := range runs[1:] {
		if base.res.stderr != other.res.stderr {
			return fmt.Errorf("%s: stderr mismatch between %s and %s:\n  %s: %q\n  %s: %q",
				program, base.config, other.config, base.config, base.res.stderr, other.config, other.res.stderr)
		}
	}
	return nil
}

// TestCompilerStopAgreement checks rule 14.11: stop programs and run programs
// with caught stops produce identical stdout, exit code, and stderr (messages
// included) across Clang, GCC (when real GCC is installed), and Clang with
// --sanitize, with no exit code 102.
func TestCompilerStopAgreement(t *testing.T) {
	sanitize, err := parseSanitizeEnv()
	if err != nil {
		t.Fatal(err)
	}
	if sanitize == sanitizeAddress {
		t.Skip("skipping stop agreement test under CHIDOLI_SANITIZE=address (changes frames)")
	}
	// This test chooses its builds itself (Clang, GCC, and Clang with --sanitize).
	if sanitize != sanitizeNone {
		t.Skip("skipping stop agreement test under CHIDOLI_SANITIZE=1 (runs without it already compare clang --sanitize)")
	}

	const cmdDir = "../compiler/cmd/chidoli"
	requireImplDir(t, "compiler", cmdDir)

	configs := detectStopAgreementConfigs()
	names := make([]string, len(configs))
	for i, c := range configs {
		names[i] = c.name
	}
	if len(configs) < 2 {
		t.Skipf("need at least 2 compiler configurations (clang, gcc, clang --sanitize); found %d (%s)",
			len(configs), strings.Join(names, ", "))
	}
	t.Logf("configurations: %s", strings.Join(names, ", "))

	bin := buildImpl(t, cmdDir, "chidoli")
	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	required, err := loadCompilerConformanceList("../compiler/conformance.txt", allTests)
	if err != nil {
		t.Fatalf("../compiler/conformance.txt: %v", err)
	}
	runAll := os.Getenv("CHIDOLI_ALL") == "1"

	skipped := 0
	for _, relPath := range allTests {
		listed := required[relPath]
		if !listed && !runAll {
			continue
		}
		raw, err := os.ReadFile(relPath)
		if err != nil {
			t.Fatalf("reading %s: %v", relPath, err)
		}
		hdr, issues := parseTestHeader(raw)
		if len(issues) > 0 {
			t.Fatalf("%s:%d: %s", relPath, issues[0].line, issues[0].msg)
		}
		hasStops := hdr.kind == expectStop || len(hdr.caught) > 0
		wantCut, hasCut := (testRunner{}).firstCall(relPath)
		hasExtern := false
		if hasStops && !hasCut {
			modules, err := loadProgramModules(relPath, raw)
			if err != nil {
				t.Fatalf("loading modules of %s: %v", relPath, err)
			}
			hasExtern = programDeclaresExtern(modules)
		}
		recordSub := recordAgreementSubtest(hasStops, hasCut, hasExtern)
		if !hasStops && recordSub == "" {
			continue
		}
		covered, err := coveredByCurrentVersion(".", relPath, func(twin string) bool {
			return twinRuns(required, relPath, twin, runAll)
		})
		if err != nil {
			t.Fatalf("checking twin of %s: %v", relPath, err)
		}
		if covered {
			skipped++
			continue
		}

		if hasStops {
			t.Run(relPath, func(t *testing.T) {
				t.Parallel()
				baseName := filepath.Base(relPath)
				runs := make([]stopRun, 0, len(configs))
				for _, cfg := range configs {
					workDir := t.TempDir()
					if _, err := stageTestProgram(workDir, relPath, raw); err != nil {
						t.Fatalf("%s (%s): %v", relPath, cfg.name, err)
					}
					runner := testRunner{
						kind:     implCompiler,
						bin:      bin,
						cc:       cfg.cc,
						timeout:  cfg.timeout,
						sanitize: cfg.sanitize,
						env:      []string{"CC=" + cfg.cc},
					}
					exePath, err := runner.buildCompiledExe(workDir, baseName)
					if err != nil {
						if !listed {
							t.Skipf("%s (%s): %v", relPath, cfg.name, err)
						}
						t.Fatalf("%s (%s): %v", relPath, cfg.name, err)
					}
					res := runner.runCompiledExe(workDir, exePath)
					runs = append(runs, stopRun{config: cfg.name, res: res})
				}
				if err := compareStopRuns(testRunner{kind: implCompiler}, relPath, hdr, runs); err != nil {
					if !listed {
						t.Skip(err.Error())
					}
					t.Fatal(err)
				}
			})
		}

		// Rule 14.11, 15.3: also compare recording runs, full replays, and
		// (when the program reaches an external call) the R0601 stop of a
		// replay cut before the first external call across builds.
		if recordSub != "" {
			t.Run(relPath+recordSub, func(t *testing.T) {
				t.Parallel()
				if err := runCutReplayAgreement(t, bin, relPath, raw, hdr, wantCut, hasCut, configs); err != nil {
					if !listed {
						t.Skip(err.Error())
					}
					t.Fatal(err)
				}
			})
		}
	}
	t.Logf("left out %d programs identical to a run twin in %s", skipped, currentVersion())
}

func recordAgreementSubtest(hasStops, hasCut, hasExtern bool) string {
	if hasCut {
		return "/cut_replay"
	}
	if hasStops && hasExtern {
		return "/record_replay"
	}
	return ""
}

func runCutReplayAgreement(t *testing.T, bin, relPath string, raw []byte, hdr testHeader, wantCut firstExternCall, hasCut bool, configs []compilerConfig) error {
	t.Helper()
	baseName := filepath.Base(relPath)
	recRuns := make([]stopRun, 0, len(configs))
	recDirs := make([]string, len(configs))
	for i, cfg := range configs {
		recDir := t.TempDir()
		if _, err := stageTestProgram(recDir, relPath, raw); err != nil {
			t.Fatalf("%s (%s): %v", relPath, cfg.name, err)
		}
		recRunner := testRunner{kind: implCompiler, bin: bin, cc: cfg.cc, timeout: cfg.timeout, sanitize: cfg.sanitize, env: []string{"CC=" + cfg.cc}}
		recArgs := recRunner.recordRunArgs(baseName)
		if got, want := slices.Contains(recArgs, "--sanitize"), cfg.sanitize == sanitizeUBSan; got != want {
			t.Fatalf("%s (%s): record arguments %v: --sanitize is %v, want %v (14.11)", relPath, cfg.name, recArgs, got, want)
		}
		recRuns = append(recRuns, stopRun{config: cfg.name, res: recRunner.recordRun(recDir, baseName)})
		recDirs[i] = recDir
	}
	if err := compareStopRuns(testRunner{kind: implCompiler}, relPath, hdr, recRuns); err != nil {
		return fmt.Errorf("%s (record): %w", relPath, err)
	}
	recRaws := make([][]byte, len(configs))
	for i, cfg := range configs {
		recRaw, err := os.ReadFile(filepath.Join(recDirs[i], recordName))
		if err != nil {
			return fmt.Errorf("%s (%s): %w", relPath, cfg.name, err)
		}
		recRaws[i] = recRaw
	}
	var cut string
	var cutHdr testHeader
	if hasCut {
		var cName string
		cut, cName = cutBeforeFirstCall(string(recRaws[0]))
		if cName == "" {
			return fmt.Errorf("%s: record has no call line (14.11)", relPath)
		}
		var err error
		cutHdr, err = replayHeader(wantCut.stdout, "R0601 "+wantCut.place)
		if err != nil {
			t.Fatalf("%s: %v", relPath, err)
		}
		if wantCut.caught > len(hdr.caught) {
			t.Fatalf("%s: wantCut.caught (%d) exceeds header caught count (%d)", relPath, wantCut.caught, len(hdr.caught))
		}
		cutHdr.caught = hdr.caught[:wantCut.caught]
	} else {
		for i, cfg := range configs {
			if _, cName := cutBeforeFirstCall(string(recRaws[i])); cName != "" {
				return fmt.Errorf("%s (%s): the record has a call of %s, but the program is not in firstExternCalls (15.3)", relPath, cfg.name, cName)
			}
		}
	}
	fullRuns := make([]stopRun, 0, len(configs))
	cutRuns := make([]stopRun, 0, len(configs))
	for i, cfg := range configs {
		workDir := t.TempDir()
		if _, err := stageTestProgram(workDir, relPath, raw); err != nil {
			t.Fatalf("%s (%s): %v", relPath, cfg.name, err)
		}
		writeCLIFile(t, filepath.Join(workDir, recordName), string(recRaws[i]))
		if hasCut {
			writeCLIFile(t, filepath.Join(workDir, cutRecordName), cut)
		}
		runner := testRunner{kind: implCompiler, bin: bin, cc: cfg.cc, timeout: cfg.timeout, sanitize: cfg.sanitize, env: []string{"CC=" + cfg.cc}}
		rp := runner.replayersFor(versionOf(relPath))[0]
		// Rule 14.11: only the --sanitize configuration passes --sanitize to
		// replay, so the stops are compared with and without it.
		if got, want := slices.Contains(rp.args, "--sanitize"), cfg.sanitize == sanitizeUBSan; got != want {
			t.Fatalf("%s (%s): replay arguments %v: --sanitize is %v, want %v (14.11)", relPath, cfg.name, rp.args, got, want)
		}
		fullRuns = append(fullRuns, stopRun{config: cfg.name, res: runner.replay(rp, workDir, baseName, recordName)})
		if i > 0 {
			// A build that is wrong in its record and its replay alike agrees
			// with itself only.
			writeCLIFile(t, filepath.Join(workDir, recordName), string(recRaws[0]))
			fullRuns = append(fullRuns, stopRun{config: cfg.name + ", record of " + configs[0].name, res: runner.replay(rp, workDir, baseName, recordName)})
		}
		if hasCut {
			cutRuns = append(cutRuns, stopRun{config: cfg.name, res: runner.replay(rp, workDir, baseName, cutRecordName)})
		}
	}
	if err := compareStopRuns(testRunner{kind: implCompiler}, relPath, hdr, fullRuns); err != nil {
		return fmt.Errorf("%s (replay): %w", relPath, err)
	}
	if hasCut {
		if err := compareStopRuns(testRunner{kind: implCompiler}, relPath, cutHdr, cutRuns); err != nil {
			return err
		}
	}
	return nil
}

func TestCompareStopRuns(t *testing.T) {
	t.Parallel()
	const prog = "v0.0.1/06/sample.chi"
	hdr := testHeader{
		kind:   expectStop,
		code:   "R0201",
		line:   9,
		column: 12,
		stdout: "1\n",
	}
	okRes := execResult{
		exitCode: 101,
		stdout:   "1\n",
		stderr:   "stop[R0201] sample.chi:9:12: index out of bounds\n",
	}

	cases := []struct {
		name     string
		hdr      *testHeader
		runs     []stopRun
		wantSubs []string
	}{
		{
			name: "equal",
			runs: []stopRun{
				{config: "clang", res: okRes},
				{config: "gcc", res: okRes},
				{config: "clang --sanitize", res: okRes},
			},
		},
		{
			name: "extra_stderr_line",
			runs: []stopRun{
				{config: "clang", res: okRes},
				{
					config: "clang --sanitize",
					res: execResult{
						exitCode: 101,
						stdout:   "1\n",
						stderr:   "stop[R0201] sample.chi:9:12: index out of bounds\nextra line\n",
					},
				},
			},
			wantSubs: []string{prog, "clang --sanitize", "expected 1 stop line"},
		},
		{
			name: "different_message",
			runs: []stopRun{
				{config: "clang", res: okRes},
				{
					config: "gcc",
					res: execResult{
						exitCode: 101,
						stdout:   "1\n",
						stderr:   "stop[R0201] sample.chi:9:12: different message\n",
					},
				},
			},
			wantSubs: []string{
				prog, "clang", "gcc",
				"stop[R0201] sample.chi:9:12: index out of bounds",
				"stop[R0201] sample.chi:9:12: different message",
			},
		},
		{
			name: "equal_caught_different_second_message",
			hdr: &testHeader{
				kind:   expectStop,
				code:   "R0201",
				line:   9,
				column: 12,
				stdout: "1\n",
				caught: []expectedError{{code: "R0102", line: 4, column: 11}},
			},
			runs: []stopRun{
				{
					config: "clang",
					res: execResult{
						exitCode: 101,
						stdout:   "1\n",
						stderr:   "stop[R0102] sample.chi:4:11: division by zero\nstop[R0201] sample.chi:9:12: index out of bounds\n",
					},
				},
				{
					config: "gcc",
					res: execResult{
						exitCode: 101,
						stdout:   "1\n",
						stderr:   "stop[R0102] sample.chi:4:11: division by zero\nstop[R0201] sample.chi:9:12: different message\n",
					},
				},
			},
			wantSubs: []string{
				prog, "clang", "gcc",
				"stop[R0201] sample.chi:9:12: index out of bounds",
				"stop[R0201] sample.chi:9:12: different message",
			},
		},
		{
			name: "different_output",
			runs: []stopRun{
				{config: "clang", res: okRes},
				{
					config: "clang --sanitize",
					res: execResult{
						exitCode: 101,
						stdout:   "2\n",
						stderr:   okRes.stderr,
					},
				},
			},
			wantSubs: []string{prog, "clang --sanitize", "stdout mismatch"},
		},
		{
			name: "different_exit_code",
			runs: []stopRun{
				{config: "clang", res: okRes},
				{
					config: "gcc",
					res: execResult{
						exitCode: 0,
						stdout:   okRes.stdout,
						stderr:   okRes.stderr,
					},
				},
			},
			wantSubs: []string{prog, "gcc", "exited with 0, want 101"},
		},
		{
			name: "exit_code_102",
			runs: []stopRun{
				{config: "clang", res: okRes},
				{
					config: "clang --sanitize",
					res: execResult{
						exitCode: 102,
						stdout:   okRes.stdout,
						stderr:   "runtime error: signed integer overflow\n",
					},
				},
			},
			wantSubs: []string{prog, "clang --sanitize", "102"},
		},
		{
			name: "both_exit_code_102",
			runs: []stopRun{
				{config: "clang", res: execResult{exitCode: 102}},
				{config: "clang --sanitize", res: execResult{exitCode: 102}},
			},
			wantSubs: []string{prog, "clang", "102"},
		},
		{
			name: "both_equal_abnormal_exit",
			runs: []stopRun{
				{config: "clang", res: execResult{exitCode: 139, stderr: "segmentation fault\n"}},
				{config: "gcc", res: execResult{exitCode: 139, stderr: "segmentation fault\n"}},
			},
			wantSubs: []string{prog, "clang", "exited with 139, want 101"},
		},
	}

	var r testRunner
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			useHdr := hdr
			if tc.hdr != nil {
				useHdr = *tc.hdr
			}
			err := compareStopRuns(r, prog, useHdr, tc.runs)
			if len(tc.wantSubs) == 0 {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %v, got nil", tc.wantSubs)
			}
			for _, sub := range tc.wantSubs {
				if !strings.Contains(err.Error(), sub) {
					t.Errorf("error %q missing substring %q", err.Error(), sub)
				}
			}
		})
	}
}

func TestIsRealGCC(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		out  string
		want bool
	}{
		{
			name: "apple_clang_gcc",
			out:  "Apple clang version 21.0.0 (clang-2100.4.1.1)\nTarget: arm64-apple-darwin27.2.0\n",
			want: false,
		},
		{
			name: "clang_that_names_gcc",
			out:  "clang version 18.1.3\nSelected GCC installation: /usr/lib/gcc/x86_64-linux-gnu/13\n",
			want: false,
		},
		{
			name: "ubuntu_gcc",
			out:  "gcc (Ubuntu 13.2.0-23ubuntu4) 13.2.0\nCopyright (C) 2023 Free Software Foundation, Inc.\n",
			want: true,
		},
		{
			name: "fsf_gcc",
			out:  "gcc (GCC) 14.2.1 20240912\nCopyright (C) 2024 Free Software Foundation, Inc.\n",
			want: true,
		},
		{
			name: "empty",
			out:  "",
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := isRealGCC(tc.out); got != tc.want {
				t.Fatalf("isRealGCC(%q) = %v, want %v", tc.out, got, tc.want)
			}
		})
	}
}

func makeStopAgreementFake(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "fake-stop-agreement")
	const script = `#!/bin/sh
has_san=0
for arg in "$@"; do
    if [ "$arg" = "--sanitize" ]; then
        has_san=1
    fi
done
case "$CC" in fake-clang-san*)
    [ "$has_san" = "1" ] || { echo "missing --sanitize" >&2; exit 2; } ;;
*)
    [ "$has_san" = "0" ] || { echo "unexpected --sanitize" >&2; exit 2; } ;;
esac
case " $* " in
    *" --record run.rec "*)
        if [ "$CC" = "fake-clang-san-bad" ] || [ "$CC" = "fake-clang-san-same-fault" ]; then
            printf 'chidoli-record v0.6.0\nprogram 00\nclock 0\ncall abs -999 = 999\n' > run.rec
        elif [ "$CC" = "fake-clang-san" ]; then
            printf 'chidoli-record v0.6.0\nprogram 00\nclock 1000\ncall abs -3 = 3\n' > run.rec
        else
            printf 'chidoli-record v0.6.0\nprogram 00\nclock 0\ncall abs -3 = 3\n' > run.rec
        fi
        printf '0\n3\n'
        exit 0
        ;;
    *" --replay run.rec "*)
        want='^call abs -3 = 3$'
        [ "$CC" != "fake-clang-san-same-fault" ] || want='^call abs -999 = 999$'
        if grep -q "$want" run.rec; then
            printf '0\n3\n'
            exit 0
        fi
        printf '0\n'
        printf 'stop[R0601] sample.chi:13:11: wrong argument\n' >&2
        exit 101
        ;;
    *" --replay cut.rec "*)
        if grep -q '^clock 0$' cut.rec && ! grep -q '^call ' cut.rec; then
            printf '0\n'
            message='no line left'
            [ "$CC" != "fake-clang-san-cut" ] || message='another message'
            printf 'stop[R0601] sample.chi:13:11: %s\n' "$message" >&2
            exit 101
        fi
        printf 'unexpected cut.rec\n' >&2
        exit 2
        ;;
esac
printf 'unexpected args: %s\n' "$*" >&2
exit 2
`
	syscall.ForkLock.RLock()
	err := os.WriteFile(bin, []byte(script), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestStopAgreementCutReplay(t *testing.T) {
	t.Parallel()
	bin := makeStopAgreementFake(t)
	raw := []byte(fakeCallSource)
	hdr, issues := parseTestHeader(raw)
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	relPath := currentVersion() + "/10/sample.chi"
	wantCut := firstExternCall{place: "13:11", stdout: "0\n"}

	t.Run("different_clock_records_pass", func(t *testing.T) {
		t.Parallel()
		configs := []compilerConfig{
			{name: "clang", cc: "fake-clang", sanitize: sanitizeNone, timeout: processTimeout},
			{name: "clang --sanitize", cc: "fake-clang-san", sanitize: sanitizeUBSan, timeout: processTimeout},
		}
		if err := runCutReplayAgreement(t, bin, relPath, raw, hdr, wantCut, true, configs); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	for _, tc := range []struct{ name, cc, want string }{
		{"wrong_second_record_fails", "fake-clang-san-bad", "(replay)"},
		{"same_fault_in_record_and_replay_fails", "fake-clang-san-same-fault", "record of clang"},
		{"other_message_after_cut_fails", "fake-clang-san-cut", "another message"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			configs := []compilerConfig{
				{name: "clang", cc: "fake-clang", sanitize: sanitizeNone, timeout: processTimeout},
				{name: "clang --sanitize", cc: tc.cc, sanitize: sanitizeUBSan, timeout: processTimeout},
			}
			err := runCutReplayAgreement(t, bin, relPath, raw, hdr, wantCut, true, configs)
			checkErrSubstr(t, err, tc.want)
		})
	}
}

func makeCaughtStopAgreementFake(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "fake-caught-stop-agreement")
	const script = `#!/bin/sh
case " $* " in
    *" --record run.rec "*)
        printf 'chidoli-record v0.6.0\nprogram 00\nclock 0\ncall abs -3 = 3\n' > run.rec
        printf '0\n3\n'
        printf 'stop[R0102] sample.chi:14:11: division by zero\nstop[R0201] sample.chi:16:11: index out of range\n' >&2
        exit 0
        ;;
    *" --replay run.rec "*)
        printf '0\n3\n'
        printf 'stop[R0102] sample.chi:14:11: division by zero\nstop[R0201] sample.chi:16:11: index out of range\n' >&2
        exit 0
        ;;
    *" --replay cut.rec "*)
        printf '0\n'
        printf 'stop[R0102] sample.chi:14:11: division by zero\nstop[R0601] sample.chi:15:11: no line left\n' >&2
        exit 101
        ;;
esac
printf 'unexpected args: %s\n' "$*" >&2
exit 2
`
	syscall.ForkLock.RLock()
	err := os.WriteFile(bin, []byte(script), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestCaughtStopAgreementCutReplay(t *testing.T) {
	t.Parallel()
	bin := makeCaughtStopAgreementFake(t)
	raw := []byte(fakeCaughtCallSource)
	hdr, issues := parseTestHeader(raw)
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	relPath := currentVersion() + "/10/sample.chi"
	wantCut := firstExternCall{place: "15:11", stdout: "0\n", caught: 1}
	configs := []compilerConfig{
		{name: "clang", cc: "fake-clang", sanitize: sanitizeNone, timeout: processTimeout},
		{name: "clang --sanitize", cc: "fake-clang-san", sanitize: sanitizeUBSan, timeout: processTimeout},
	}
	if err := runCutReplayAgreement(t, bin, relPath, raw, hdr, wantCut, true, configs); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestStopAgreementRecordReplayWithoutCall(t *testing.T) {
	t.Parallel()
	bin := filepath.Join(t.TempDir(), "fake-stop-no-call")
	const script = `#!/bin/sh
case " $* " in
    *" --record run.rec "*)
        printf 'chidoli-record v0.6.0\nprogram 00\n' > run.rec
        printf '1\n'
        printf 'stop[R0102] sample.chi:11:22: division by zero\n' >&2
        exit 101
        ;;
    *" --replay run.rec "*)
        printf '1\n'
        msg='division by zero'
        [ "$CC" != "fake-clang-san-bad" ] || msg='other message'
        printf 'stop[R0102] sample.chi:11:22: %s\n' "$msg" >&2
        exit 101
        ;;
esac
printf 'unexpected args: %s\n' "$*" >&2
exit 2
`
	syscall.ForkLock.RLock()
	err := os.WriteFile(bin, []byte(script), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte("// rule: 10.9\n// expect: stop R0102 line 11 column 22\n// stdout:\n// 1\n// end\nextern \"abs\" fn absolute(x: i32) -> i32\n\nfn main() {\n    let zero: i32 = 0\n    print(1)\n    print(absolute(4 / zero))\n}\n")
	hdr, issues := parseTestHeader(raw)
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	relPath := currentVersion() + "/10/sample.chi"

	t.Run("passes_without_first_call", func(t *testing.T) {
		t.Parallel()
		configs := []compilerConfig{
			{name: "clang", cc: "fake-clang", sanitize: sanitizeNone, timeout: processTimeout},
			{name: "clang --sanitize", cc: "fake-clang-san", sanitize: sanitizeUBSan, timeout: processTimeout},
		}
		if err := runCutReplayAgreement(t, bin, relPath, raw, hdr, firstExternCall{}, false, configs); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("unlisted_call_fails", func(t *testing.T) {
		t.Parallel()
		calling := filepath.Join(t.TempDir(), "fake-stop-call")
		withCall := strings.Replace(script, `program 00\n`, `program 00\ncall abs 1\n`, 1)
		syscall.ForkLock.RLock()
		err := os.WriteFile(calling, []byte(withCall), 0o755)
		syscall.ForkLock.RUnlock()
		if err != nil {
			t.Fatal(err)
		}
		configs := []compilerConfig{{name: "clang", cc: "fake-clang", sanitize: sanitizeNone, timeout: processTimeout}}
		err = runCutReplayAgreement(t, calling, relPath, raw, hdr, firstExternCall{}, false, configs)
		checkErrSubstr(t, err, "not in firstExternCalls")
	})

	t.Run("unlisted_call_in_second_build_fails_before_replay", func(t *testing.T) {
		t.Parallel()
		secondCall := filepath.Join(t.TempDir(), "fake-stop-second-call")
		const secondScript = `#!/bin/sh
case " $* " in
    *" --record run.rec "*)
        if [ "$CC" = "fake-clang-san-call" ]; then
            printf 'chidoli-record v0.6.0\nprogram 00\ncall abs 1\n' > run.rec
        else
            printf 'chidoli-record v0.6.0\nprogram 00\n' > run.rec
        fi
        printf '1\n'
        printf 'stop[R0102] sample.chi:11:22: division by zero\n' >&2
        exit 101
        ;;
    *" --replay run.rec "*)
        printf 'replay should not run when a record has an unexpected call\n' >&2
        exit 2
        ;;
esac
printf 'unexpected args: %s\n' "$*" >&2
exit 2
`
		syscall.ForkLock.RLock()
		err := os.WriteFile(secondCall, []byte(secondScript), 0o755)
		syscall.ForkLock.RUnlock()
		if err != nil {
			t.Fatal(err)
		}
		configs := []compilerConfig{
			{name: "clang", cc: "fake-clang", sanitize: sanitizeNone, timeout: processTimeout},
			{name: "clang --sanitize", cc: "fake-clang-san-call", sanitize: sanitizeUBSan, timeout: processTimeout},
		}
		err = runCutReplayAgreement(t, secondCall, relPath, raw, hdr, firstExternCall{}, false, configs)
		checkErrSubstr(t, err, "clang --sanitize")
		checkErrSubstr(t, err, "not in firstExternCalls")
	})

	t.Run("replay_stderr_mismatch_fails", func(t *testing.T) {
		t.Parallel()
		configs := []compilerConfig{
			{name: "clang", cc: "fake-clang", sanitize: sanitizeNone, timeout: processTimeout},
			{name: "clang --sanitize", cc: "fake-clang-san-bad", sanitize: sanitizeUBSan, timeout: processTimeout},
		}
		err := runCutReplayAgreement(t, bin, relPath, raw, hdr, firstExternCall{}, false, configs)
		checkErrSubstr(t, err, "(replay)")
	})
}

func TestRecordAgreementSubtest(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		hasStops  bool
		hasCut    bool
		hasExtern bool
		want      string
	}{
		{"extern_with_first_call_and_stops", true, true, true, "/cut_replay"},
		{"extern_with_first_call_no_stops", false, true, true, "/cut_replay"},
		{"extern_without_first_call_and_stops", true, false, true, "/record_replay"},
		{"extern_without_first_call_no_stops", false, false, true, ""},
		{"no_extern_with_stops", true, false, false, ""},
		{"no_extern_no_stops", false, false, false, ""},
	}
	for _, tc := range cases {
		if got := recordAgreementSubtest(tc.hasStops, tc.hasCut, tc.hasExtern); got != tc.want {
			t.Errorf("%s: recordAgreementSubtest(%v, %v, %v) = %q, want %q",
				tc.name, tc.hasStops, tc.hasCut, tc.hasExtern, got, tc.want)
		}
	}
}
