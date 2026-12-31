package cgen

import (
	"strings"
	"testing"
)

func TestSection37C(t *testing.T) {
	const source = `let success: Result[bool] = Ok

fn check() -> Result[bool] {
    return Ok
}

fn half() -> Result[i64, bool] {
    check()?
    return Ok(1)
}

fn number() -> i64 {
    return 2
}

fn find() -> Option[i64] {
    return Some(3)
}

fn run() -> Result[bool] {
    drop number()
    drop half()?
    return success
}

fn nothing() {}

fn try_it(a: mut Arena) -> Result[Stop] {
    attempt(mut a, nothing())?
    drop attempt(mut a, number())?
    return Ok
}

fn main() {
    if find() is Some(x) {
        print(x)
    }
    if find() is None {}
}
`
	code := translateConstantData(t, source)
	run := generatedFunction(t, code, "run")
	if strings.Contains(run, "= chdu_number(") || strings.Count(run, "chdu_number(") != 1 || strings.Count(run, "chdu_half(") != 1 || strings.Index(run, ".tag ==") < 0 || strings.Index(run, ".u.e0") < strings.Index(run, ".u.e1") || !strings.Contains(run, "(void)") {
		t.Errorf("drop before propagation or repeated call:\n%s", run)
	}
	half := generatedFunction(t, code, "half")
	if !strings.Contains(half, ".u.e1") || strings.Count(half, ".u.e0") != 1 {
		t.Errorf("missing or extra member access:\n%s", half)
	}
	check := generatedFunction(t, code, "check")
	if !strings.Contains(check, ".tag") || strings.Contains(check, ".u.") {
		t.Errorf("payloadless Ok:\n%s", check)
	}
	main := generatedFunction(t, code, "main")
	if strings.Count(main, "chdu_find(") != 2 || !strings.Contains(main, ".tag == 0") || !strings.Contains(main, ".tag == 1") || !strings.Contains(main, "const int64_t chdu_x =") || strings.Count(main, ".u.e1") != 1 {
		t.Errorf("is:\n%s", main)
	}
	if !strings.Contains(code, "    chdu_nothing(") || strings.Contains(code, "= chdu_nothing(") {
		t.Error("expected a standalone void call in the attempt helper")
	}
}
