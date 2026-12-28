package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// 34.9 and 11.8. Both ends of the attempted call are ineligible even
// if each would otherwise be selected for inlining.
func TestAttemptFrames(t *testing.T) {
	const src = `fn step() -> i64 {
    return 7
}

fn run(a: mut Arena) {
    let x = attempt(mut a, step())
}

fn main() {
    let bytes: [4096]u8 = zeroed()
    print(bytes[0])
    arena a(0) {
        run(mut a)
        print(step())
    }
}
`
	var out, unoptimized, retry strings.Builder
	tree := parse(t, src)
	frames, d, err := (Recording{}).Translate(tree, "a.chi", false, nil, &out)
	if d != nil || err != nil {
		t.Fatalf("%v %v", d, err)
	}
	marked := map[string]bool{"chdu_run": true}
	_, d, err = (Recording{}).Translate(tree, "a.chi", false, marked, &unoptimized)
	if d != nil || err != nil {
		t.Fatalf("%v %v", d, err)
	}
	for _, signature := range []string{"uint8_t *chd_room(chd_snapshot *s,", "void chd_snapshot_part(chd_snapshot *s,"} {
		if !strings.Contains(out.String(), "\nstatic inline __attribute__((always_inline)) "+signature) {
			t.Errorf("missing always_inline definition for %s", signature)
		}
		if !strings.Contains(unoptimized.String(), "\nstatic __attribute__((noinline)) "+signature) {
			t.Errorf("missing noinline definition for %s", signature)
		}
	}
	if frames.Costs["chdu_run"] != 256+16+16+16+16+8+512 || len(frames.Inline) != 0 || len(frames.Attempts) != 1 {
		t.Fatalf("%v %v %v", frames.Costs, frames.Inline, frames.Attempts)
	}
	missing, err := WriteStackRetry(strings.NewReader(unoptimized.String()), &retry, frames, marked)
	if missing || err != nil {
		t.Fatalf("%v %v", missing, err)
	}
	for name, owner := range frames.Attempts {
		signature := noinlinePrefix + "void " + name + "("
		if owner != "chdu_run" || strings.Count(out.String(), signature) != 1 || !strings.Contains(retry.String(), "CHD_STACK_UNOPTIMIZED "+signature) {
			t.Fatal(name, owner)
		}
		// 14.12. The helper has its own path and run restores the source path.
		before, after, _ := strings.Cut(out.String(), signature)
		if !strings.HasSuffix(before, "\n#line 1 \"<chidoli attempts>\"\n") {
			t.Error("missing #line for the attempt helper")
		}
		beforeRun, _, found := strings.Cut(after, functionPrefix+"void chdu_run(")
		if !found || !strings.HasSuffix(beforeRun, "\n#line 5 \"a.chi\"\n") {
			t.Error("missing #line for run after the attempt helper")
		}
		frames.Attempts[name] = "chdu_main"
		retry.Reset()
		missing, err := WriteStackRetry(strings.NewReader(out.String()), &retry, frames, map[string]bool{"chdu_main": true})
		if missing || err != nil || !strings.Contains(retry.String(), "CHD_STACK_UNOPTIMIZED "+signature) {
			t.Errorf("stack retry did not use the owner in StackFrames.Attempts: %v, %v", missing, err)
		}
	}
	for _, fragment := range []string{"_setjmp(", "_longjmp(", "_Noreturn void chd_stop"} {
		if !strings.Contains(out.String(), fragment) {
			t.Error(fragment)
		}
	}
	code := translateConstantData(t, "fn main() {\n    let s = Stop{code: 7}\n    print(s.code)\n}\n")
	if strings.Contains(code, "jmp_buf") || !strings.Contains(code, "int64_t chdu_code;") {
		t.Fatal("unexpected Stop translation")
	}
}

// Rules 11.8 and 34.9. A normal optimized build folds both helpers into the
// attempt even though it must measure and copy mutable state.
func TestOptimizedAttemptHelperReports(t *testing.T) {
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("Clang is unavailable")
	}
	code := translateConstantData(t, `fn step(x: mut i64) -> i64 {
    x += 1
    return x
}

fn main() {
    arena a(16) {
        var x = 0
        let r = attempt(mut a, step(mut x))
        print(x)
    }
}
`)
	object := filepath.Join(t.TempDir(), "program")
	cmd := exec.CommandContext(t.Context(), clang, "-std=c11", "-O2", "-pthread", "-fstack-usage", "-x", "c", "-", "-c", "-o", object+".o")
	cmd.Stdin = strings.NewReader(code)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Clang: %v\n%s", err, out)
	}
	report, err := os.ReadFile(object + ".su")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(report), ":chd_attempt_") {
		t.Fatalf("missing attempt in stack report:\n%s", report)
	}
	if line := regexp.MustCompile(`(?m)^.*:chd_(room|snapshot_part)(\.[^\t]+)?\t.*$`).Find(report); line != nil {
		t.Errorf("out-of-line helper in optimized stack report: %s", line)
	}
}
