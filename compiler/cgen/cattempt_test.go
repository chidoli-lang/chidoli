package cgen

import (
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
	var out, retry strings.Builder
	frames, d, err := (Recording{}).Translate(parse(t, src), "a.chi", false, nil, &out)
	if d != nil || err != nil {
		t.Fatalf("%v %v", d, err)
	}
	if frames.Costs["chdu_run"] != 256+16+16+16+16+8+512 || len(frames.Inline) != 0 || len(frames.Attempts) != 1 {
		t.Fatalf("%v %v %v", frames.Costs, frames.Inline, frames.Attempts)
	}
	missing, err := WriteStackRetry(strings.NewReader(out.String()), &retry, frames.Costs, map[string]bool{"chdu_run": true})
	if missing || err != nil {
		t.Fatalf("%v %v", missing, err)
	}
	for name, owner := range frames.Attempts {
		signature := noinlinePrefix + "void " + name + "("
		if owner != "chdu_run" || strings.Count(out.String(), signature) != 1 || !strings.Contains(retry.String(), "CHD_STACK_UNOPTIMIZED "+signature) {
			t.Fatal(name, owner)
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
