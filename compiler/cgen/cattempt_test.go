package cgen

import (
	"regexp"
	"strings"
	"testing"
)

// 34.3 and 34.9. The table's copy length is conditional, but its room is not.
func TestAttemptEmptyMapTableCopy(t *testing.T) {
	code := translateConstantData(t, `fn size(m: mut Map[i64, i64]) -> i64 {
    return m.keys.len
}

fn main() {
    arena a(256) {
        var m: Map[i64, i64] = alloc_map(mut a, 2)
        let r = attempt(mut a, size(mut m))
    }
}
`)
	const reserve = "chd_snapshot_part(&s, args->chdu_m->table, args->chdu_m->len ? table_bytes : 0, table_bytes);"
	if !strings.Contains(code, reserve) {
		t.Fatal("the table reservation must copy zero bytes when the original map is empty")
	}
}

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
	attempts := make(map[string]Frame)
	for name, frame := range frames.Symbols {
		if frame.Kind == FrameAttempt {
			attempts[name] = frame
		}
	}
	if frames.Symbols["chdu_run"].Limit != 4*(256+16+16+16+16+8+512) || len(frames.Inline) != 0 || len(attempts) != 1 {
		t.Fatalf("%v %v %v", frames.Symbols["chdu_run"], frames.Inline, attempts)
	}
	missing, err := WriteStackRetry(strings.NewReader(unoptimized.String()), &retry, frames, marked)
	if missing || err != nil {
		t.Fatalf("%v %v", missing, err)
	}
	for name, frame := range attempts {
		owner := frame.Owner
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
		// Both functions of an attempt are aligned before their definitions.
		for _, aligned := range []string{name, "chdu_step"} {
			declaration := regexp.MustCompile(`(?m)^static [^;{]*\b` + aligned + `\([^;{]*\) __attribute__\(\(aligned\(64\)\)\);$`)
			definition := regexp.MustCompile(`(?m)^static .*\b` + aligned + `\(.*\) \{$`)
			at, start := declaration.FindStringIndex(out.String()), definition.FindStringIndex(out.String())
			if at == nil || start == nil || at[0] > start[0] {
				t.Errorf("%s is not aligned before its definition", aligned)
			}
		}
		frame.Owner = "chdu_main"
		frames.Symbols[name] = frame
		retry.Reset()
		missing, err := WriteStackRetry(strings.NewReader(out.String()), &retry, frames, map[string]bool{"chdu_main": true})
		if missing || err != nil || !strings.Contains(retry.String(), "CHD_STACK_UNOPTIMIZED "+signature) {
			t.Errorf("stack retry did not use the attempt frame's owner: %v, %v", missing, err)
		}
	}
	for _, fragment := range []string{"_setjmp(", "_longjmp(", "_Noreturn void chd_stop", "s->failed(s->arena, s->args);"} {
		if !strings.Contains(out.String(), fragment) {
			t.Error(fragment)
		}
	}
	code := translateConstantData(t, "fn main() {\n    let s = Stop{code: 7}\n    print(s.code)\n}\n")
	if strings.Contains(code, "jmp_buf") || !strings.Contains(code, "int64_t chdu_code;") {
		t.Fatal("unexpected Stop translation")
	}
}
