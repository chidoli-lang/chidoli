package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// makeStackUsageCC writes a stand-in C compiler script in dir that invokes
// realCC and then modifies any -fstack-usage (.su) report according to mode.
// When -fstack-usage is passed and a .su file is found, it appends each
// "<function>\t<size>\t<kind>" entry written to the report to seenFile so the
// test can confirm the function name, size, and qualifier it wrote (11.8).
func makeStackUsageCC(t *testing.T, dir, realCC, mode, seenFile string) string {
	t.Helper()
	wrapper := filepath.Join(dir, "cc-wrapper.sh")
	quote := func(s string) string {
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	script := fmt.Sprintf(`#!/bin/sh
set -eu
REAL_CC=%s
MODE=%s
SEEN=%s

"$REAL_CC" "$@"

has_su=0
out=""
prev=""
for arg in "$@"; do
    case "$arg" in
        -fstack-usage) has_su=1 ;;
        -o?*) out="${arg#-o}" ;;
    esac
    if [ "$prev" = "-o" ]; then
        out="$arg"
    fi
    prev="$arg"
done

if [ "$has_su" -eq 0 ]; then
    exit 0
fi

if [ -n "$out" ]; then
    su_dir=$(dirname "$out")
else
    su_dir="."
fi

tab=$(printf '\t')
for su in "$su_dir"/*.su; do
    [ -f "$su" ] || continue
    if [ "$MODE" != "pass" ]; then
        tmp="$su.tmp.$$"
        : > "$tmp"
        while IFS= read -r line || [ -n "$line" ]; do
            case "$line" in
                *:chdu_main"$tab"*)
                    prefix="${line%%%%"$tab"*}"
                    case "$MODE" in
                        at_limit)
                            printf '%%s\t1040\tstatic\n' "$prefix" >> "$tmp"
                            ;;
                        over_limit)
                            printf '%%s\t1041\tstatic\n' "$prefix" >> "$tmp"
                            ;;
                        copy_over_limit)
                            printf '%%s\t512\tstatic\n' "$prefix" >> "$tmp"
                            printf '%%s.part.0\t513\tstatic\n' "$prefix" >> "$tmp"
                            ;;
                        copy_without_exact)
                            printf '%%s.part.0\t16\tstatic\n' "$prefix" >> "$tmp"
                            ;;
                        dynamic_bounded)
                            printf '%%s\t64\tdynamic,bounded\n' "$prefix" >> "$tmp"
                            ;;
                        dynamic_unbounded)
                            printf '%%s\t64\tdynamic\n' "$prefix" >> "$tmp"
                            ;;
                        missing_report)
                            ;;
                        attempt_at_limit|attempt_over_limit|attempt_copy_over_limit)
                            printf '%%s\t1000\tstatic\n' "$prefix" >> "$tmp"
                            ;;
                        *)
                            printf '%%s\n' "$line" >> "$tmp"
                            ;;
                    esac
                    ;;
                *:chdu_main.*"$tab"*)
                    case "$MODE" in
                        at_limit|over_limit|copy_over_limit|copy_without_exact|dynamic_bounded|missing_report|attempt_at_limit|attempt_over_limit|attempt_copy_over_limit)
                            ;;
                        *)
                            printf '%%s\n' "$line" >> "$tmp"
                            ;;
                    esac
                    ;;
                *:chd_attempt_*.*"$tab"*)
                    case "$MODE" in
                        attempt_at_limit|attempt_over_limit|attempt_copy_over_limit|attempt_dynamic_unbounded)
                            ;;
                        *)
                            printf '%%s\n' "$line" >> "$tmp"
                            ;;
                    esac
                    ;;
                *:chd_attempt_*"$tab"*)
                    prefix="${line%%%%"$tab"*}"
                    case "$MODE" in
                        attempt_at_limit)
                            printf '%%s\t2456\tstatic\n' "$prefix" >> "$tmp"
                            ;;
                        attempt_over_limit)
                            printf '%%s\t2457\tstatic\n' "$prefix" >> "$tmp"
                            ;;
                        attempt_copy_over_limit)
                            printf '%%s\t1200\tstatic\n' "$prefix" >> "$tmp"
                            printf '%%s.part.0\t1241\tstatic\n' "$prefix" >> "$tmp"
                            ;;
                        attempt_dynamic_unbounded)
                            printf '%%s\t64\tdynamic\n' "$prefix" >> "$tmp"
                            ;;
                        *)
                            printf '%%s\n' "$line" >> "$tmp"
                            ;;
                    esac
                    ;;
                *:chd_bytes_0"$tab"*)
                    prefix="${line%%%%"$tab"*}"
                    case "$MODE" in
                        bytes_at_limit)
                            printf '%%s\t4080\tstatic\n' "$prefix" >> "$tmp"
                            ;;
                        bytes_over_limit)
                            printf '%%s\t4081\tstatic\n' "$prefix" >> "$tmp"
                            ;;
                        *)
                            printf '%%s\n' "$line" >> "$tmp"
                            ;;
                    esac
                    ;;
                *:chd_bytes_0.*"$tab"*)
                    case "$MODE" in
                        bytes_at_limit|bytes_over_limit)
                            ;;
                        *)
                            printf '%%s\n' "$line" >> "$tmp"
                            ;;
                    esac
                    ;;
                *)
                    printf '%%s\n' "$line" >> "$tmp"
                    ;;
            esac
        done < "$su"
        if [ "$MODE" = "unknown_name" ]; then
            printf 'fake.c:1:1:bogus_stack_fn\t16\tstatic\n' >> "$tmp"
        fi
        mv "$tmp" "$su"
    fi
    while IFS="$tab" read -r loc size kind || [ -n "$loc" ]; do
        fn="${loc##*:}"
        printf '%%s\t%%s\t%%s\n' "$fn" "$size" "$kind" >> "$SEEN"
    done < "$su"
done
`, quote(realCC), quote(mode), quote(seenFile))

	syscall.ForkLock.RLock()
	err := os.WriteFile(wrapper, []byte(script), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatalf("writing cc wrapper: %v", err)
	}
	return wrapper
}

// checkSeenStackReports checks that the stand-in CC wrote the expected
// "<function>\t<size>\t<kind>" entries (or "<function>\t" prefix when size and
// qualifier are not fixed; one "*" stands for any text) and omitted any forbidden function names (rule 11.8).
func checkSeenStackReports(t *testing.T, seenFile string, wantLines, wantAbsentFns []string) {
	t.Helper()
	raw, err := os.ReadFile(seenFile)
	if err != nil {
		t.Fatalf("stand-in CC did not observe any -fstack-usage (.su) report: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) == 0 || (len(lines) == 1 && lines[0] == "") {
		t.Fatal("stand-in CC recorded no stack-usage entries")
	}
	for _, want := range wantLines {
		found := false
		prefix, suffix, hasStar := strings.Cut(want, "*")
		for _, line := range lines {
			if hasStar {
				if strings.HasPrefix(line, prefix) && strings.HasSuffix(line, suffix) {
					found = true
					break
				}
			} else if strings.HasSuffix(want, "\t") {
				if strings.HasPrefix(line, want) && len(line) > len(want) {
					found = true
					break
				}
			} else if line == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("stand-in CC did not write %q (saw:\n%s)", want, string(raw))
		}
	}
	for _, fn := range wantAbsentFns {
		prefix := fn + "\t"
		for _, line := range lines {
			if strings.HasPrefix(line, prefix) {
				t.Fatalf("stand-in CC unexpectedly wrote %q for %s (saw:\n%s)", line, fn, string(raw))
			}
		}
	}
}

// TestCompilerStackUsageReports checks rule 11.8 (and 12.2, 12.3): the compiler
// checks the C compiler's -fstack-usage reports, fails with exit code 3 and
// leaves no output executable behind when a report breaks 11.8, and succeeds
// when the report passes 11.8. Not tested here are the later compilations of
// point 3 and the limit of point 2 for the functions for columns.
//
// Frame cost of cliValidProgram's main ("fn main() { print(42) }") by rule 11.3:
//   - base:                256
//   - parameters / result:   0
//   - locals / arenas:       0
//   - print(42) call:        0 (built-in with no result type)
//   - literal 42 (i64):      8 (rule 5.5)
//     cost(main) = 264.
//
// Limit by rule 11.8 point 1: 4 * cost(main) = 1,056 bytes, with 16 bytes added
// to each report of chdu_main (and its chdu_main.* copies):
//   - single report of 1,040 bytes: 1,040 + 16 = 1,056 <= 1,056 (passes)
//   - single report of 1,041 bytes: 1,041 + 16 = 1,057 >  1,056 (fails)
//   - chdu_main (512) + chdu_main.part.0 (513):
//     each alone is <= 1,056, and 512 + 513 + 16 = 1,041 <= 1,056,
//     but (512 + 16) + (513 + 16) = 1,057 > 1,056 (fails)
func TestCompilerStackUsageReports(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("stack-usage stand-in test runs on macOS and Linux only")
	}

	runner := setupCLITest(t, implConfig{
		name: "compiler", kind: implCompiler,
		cmdDir: "../compiler/cmd/chidoli", binName: "chidoli",
	})

	realCC := os.Getenv("CC")
	if realCC == "" {
		realCC = "clang"
	}

	// An Option has no fixed form (33.6), so its function for bytes is never
	// inlined and stays chd_bytes_0 in the stack-usage report.
	const bytesStackProgram = "fn main() {\n    arena a(32) {\n        var out: List[u8] = alloc_list(mut a, 32)\n        let v: Option[i64] = Some(1)\n        append_bytes(mut out, v)\n        print(out.len)\n    }\n}\n"

	// By 11.3 and 34.9, cost(main) = 256 + 24 (arena) + 8 (0) + 512 (attempt)
	// + 16 (Result[i64, Stop]) + 16 (mut a) + 8 (one()) + 8 (v) + 8 (v)
	// + 8 (stop) + 8 (stop.code) = 872, so 4 * cost(main) = 3,488 bytes.
	const attemptStackProgram = "fn one() -> i64 {\n    return 1\n}\n\nfn main() {\n    arena a(0) {\n        match attempt(mut a, one()) {\n            Ok(v) {\n                print(v)\n            }\n            Err(stop) {\n                print(stop.code)\n            }\n        }\n    }\n}\n"

	// Rule 11.8: valid -fstack-usage reports build and run.
	for _, tc := range []struct {
		name      string
		mode      string
		src       string
		wantOut   string
		wantLines []string
	}{
		{"rule_11_8/unchanged_builds_and_runs", "pass", cliValidProgram, "42\n", []string{"chdu_main\t"}},
		{"rule_11_8/at_limit_builds_and_runs", "at_limit", cliValidProgram, "42\n", []string{"chdu_main\t1040\tstatic"}},
		{"rule_11_8/dynamic_bounded_builds_and_runs", "dynamic_bounded", cliValidProgram, "42\n", []string{"chdu_main\t64\tdynamic,bounded"}},
		{"rule_11_8/bytes_at_limit_builds_and_runs", "bytes_at_limit", bytesStackProgram, "12\n", []string{"chd_bytes_0\t4080\tstatic"}},
		{"rule_11_8/attempt_at_limit_builds_and_runs", "attempt_at_limit", attemptStackProgram, "1\n", []string{"chdu_main\t1000\tstatic", "chd_attempt_*\t2456\tstatic"}},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCLIFile(t, filepath.Join(dir, "app.chi"), tc.src)
			seen := filepath.Join(dir, "seen.txt")
			cc := makeStackUsageCC(t, dir, realCC, tc.mode, seen)

			res := runner.execCmdEnv(dir, []string{"CC=" + cc}, runner.bin, "build", "app.chi", "-o", "app", "--no-cache")
			if err := runner.checkBuildOK(res, "build", "app.chi"); err != nil {
				t.Fatal(err)
			}
			checkSeenStackReports(t, seen, tc.wantLines, nil)
			exePath := filepath.Join(dir, "app")
			if !fileExists(exePath) {
				t.Fatal("expected built executable to exist")
			}
			runRes := runner.execCmd(dir, exePath)
			if err := runner.checkExecOK(runRes, 0, "run", nil); err != nil {
				t.Fatal(err)
			}
			if runRes.stdout != tc.wantOut || runRes.stderr != "" {
				t.Fatalf("unexpected run output: stdout=%q stderr=%q", runRes.stdout, runRes.stderr)
			}
		})
	}

	// Rule 11.8, 12.2, 12.3: invalid -fstack-usage reports fail with exit 3,
	// empty stdout, non-empty stderr, and leave no output program behind.
	for _, tc := range []struct {
		name          string
		mode          string
		src           string
		wantLines     []string
		wantAbsentFns []string
	}{
		{"rule_11_8/over_limit", "over_limit", cliValidProgram, []string{"chdu_main\t1041\tstatic"}, nil},
		{"rule_11_8/copy_over_limit", "copy_over_limit", cliValidProgram, []string{"chdu_main\t512\tstatic", "chdu_main.part.0\t513\tstatic"}, nil},
		{"rule_11_8/copy_without_exact", "copy_without_exact", cliValidProgram, []string{"chdu_main.part.0\t16\tstatic"}, []string{"chdu_main"}},
		{"rule_11_8/dynamic_unbounded", "dynamic_unbounded", cliValidProgram, []string{"chdu_main\t64\tdynamic"}, nil},
		{"rule_11_8/missing_report", "missing_report", cliValidProgram, nil, []string{"chdu_main"}},
		{"rule_11_8/unknown_name", "unknown_name", cliValidProgram, []string{"bogus_stack_fn\t16\tstatic"}, nil},
		{"rule_11_8/bytes_over_limit", "bytes_over_limit", bytesStackProgram, []string{"chd_bytes_0\t4081\tstatic"}, nil},
		{"rule_11_8/attempt_over_limit", "attempt_over_limit", attemptStackProgram, []string{"chdu_main\t1000\tstatic", "chd_attempt_*\t2457\tstatic"}, nil},
		{"rule_11_8/attempt_copy_over_limit", "attempt_copy_over_limit", attemptStackProgram, []string{"chdu_main\t1000\tstatic", "chd_attempt_*\t1200\tstatic", "chd_attempt_*.part.0\t1241\tstatic"}, nil},
		{"rule_11_8/attempt_dynamic_unbounded", "attempt_dynamic_unbounded", attemptStackProgram, []string{"chd_attempt_*\t64\tdynamic"}, nil},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCLIFile(t, filepath.Join(dir, "app.chi"), tc.src)
			seen := filepath.Join(dir, "seen.txt")
			cc := makeStackUsageCC(t, dir, realCC, tc.mode, seen)

			res := runner.execCmdEnv(dir, []string{"CC=" + cc}, runner.bin, "build", "app.chi", "-o", "app", "--no-cache")
			if err := runner.checkExecOK(res, 3, "build", nil); err != nil {
				t.Fatal(err)
			}
			checkSeenStackReports(t, seen, tc.wantLines, tc.wantAbsentFns)
			if res.stdout != "" {
				t.Fatalf("expected empty stdout on internal error, got %q", res.stdout)
			}
			if strings.TrimSpace(res.stderr) == "" {
				t.Fatal("expected non-empty stderr on internal error")
			}
			if fileExists(filepath.Join(dir, "app")) {
				t.Fatal("output executable was left behind after failed stack-usage check")
			}
		})
	}
}
