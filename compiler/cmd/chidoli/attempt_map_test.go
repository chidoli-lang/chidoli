package main

import (
	"os/exec"
	"strings"
	"testing"
)

const attemptMapFunctions = `fn fill(m: mut Map[i64, i64], first: i64) {
    for i in 0..64 {
        match put(mut m, first + i, i) {
            Some(old) {
                assert(false)
            }
            None {}
        }
    }
    assert(m.keys.len == 64)
}

fn misses(m: ref Map[i64, i64], first: i64) {
    assert(m.keys.len == 0)
    for i in 0..64 {
        match get(m, first + i) {
            Some(value) {
                assert(false)
            }
            None {}
        }
    }
}

fn fill_attempt(m: mut Map[i64, i64], keep: bool) -> Option[i64] {
    fill(mut m, 64)
    if keep {
        return Some(64)
    }
    return None
}

`

// 25.3, 34.3 and 34.5. The map takes 1536 bytes and the snapshot 1576.
func TestAttemptDiscardEmptyMap(t *testing.T) {
	const source = attemptMapFunctions + `fn main() {
    arena a(3112) {
        var m: Map[i64, i64] = alloc_map(mut a, 64)
%s
        match attempt(mut a, fill_attempt(mut m, false)) {
            Ok(result) {
                match result {
                    Some(n) {
                        assert(false)
                    }
                    None {}
                }
            }
            Err(s) {
                assert(false)
            }
        }
        misses(m, 0)
        misses(m, 64)
        fill(mut m, 64)
        let tail: []u8 = alloc_zeroed(mut a, 1576)
        print(m.keys.len)
    }
}
`
	for _, test := range []struct{ name, setup string }{
		{"fresh", ""},
		{"removed", `        fill(mut m, 0)
        for i in 0..64 {
            match remove(mut m, i) {
                Some(value) {
                    assert(value == i)
                }
                None {
                    assert(false)
                }
            }
        }
        misses(m, 0)
`},
	} {
		t.Run(test.name, func(t *testing.T) {
			runAttempts(t, strings.Replace(source, "%s", test.setup, 1), "64\n", 0)
		})
	}
	short := strings.Replace(source, "%s\n", "", 1)
	short = strings.Replace(short, "3112", "3111", 1)
	runAttempts(t, short, "", 101, "R0503:36:15")
	exe, _ := buildProgram(t, short)
	out, _ := exec.Command(exe).CombinedOutput()
	if !strings.HasSuffix(string(out), ": allocation needs 1576 bytes, 1575 bytes remain\n") {
		t.Fatalf("got %s, want the room of the whole table", out)
	}
}

// 34.4 and 34.5. The stop comes after the empty map is full, so the
// discard must see the entries that the stopped function left.
func TestAttemptStopFilledEmptyMap(t *testing.T) {
	runAttempts(t, attemptMapFunctions+`fn overfill(m: mut Map[i64, i64]) -> i64 {
    fill(mut m, 64)
    let old = put(mut m, 0, 1)
    return m.keys.len
}

fn main() {
    arena a(3112) {
        var m: Map[i64, i64] = alloc_map(mut a, 64)
        match attempt(mut a, overfill(mut m)) {
            Ok(n) {
                assert(false)
            }
            Err(s) {
                assert(s.code == 508)
            }
        }
        misses(m, 0)
        misses(m, 64)
        fill(mut m, 0)
        print(m.keys.len)
    }
}
`, "64\n", 0, "R0508:35:15")
}

// 34.4 and 34.5. An outer attempt can keep an inner discard or discard
// an inner keep on the same map.
func TestAttemptNestedEmptyMap(t *testing.T) {
	runAttempts(t, attemptMapFunctions+`fn outer(a: mut Arena, m: mut Map[i64, i64], keep_inner: bool) -> Option[i64] {
    match attempt(mut a, fill_attempt(mut m, keep_inner)) {
        Ok(result) {
            match result {
                Some(n) {
                    assert(keep_inner and n == 64 and m.keys.len == 64)
                }
                None {
                    assert(not keep_inner)
                    misses(m, 64)
                    fill(mut m, 0)
                }
            }
        }
        Err(s) {
            assert(false)
        }
    }
    if keep_inner {
        return None
    }
    return Some(64)
}

fn main() {
    arena a(3120) {
        arena inner(1576) {
            var m: Map[i64, i64] = alloc_map(mut a, 64)
            for i in 0..2 {
                match attempt(mut a, outer(mut inner, mut m, i == 0)) {
                    Ok(result) {
                        match result {
                            Some(n) {
                                assert(i == 1 and n == 64 and m.keys[0] == 0)
                            }
                            None {
                                assert(i == 0)
                                misses(m, 64)
                            }
                        }
                    }
                    Err(s) {
                        assert(false)
                    }
                }
            }
            print(m.keys.len)
        }
    }
}
`, "64\n", 0)
}

// 34.3 and 34.4. A map of capacity 0 needs only the room of its header,
// and its stop is caught.
func TestAttemptZeroCapacityMap(t *testing.T) {
	runAttempts(t, `fn put_one(m: mut Map[i64, i64]) -> i64 {
    let old = put(mut m, 1, 2)
    return m.keys.len
}

fn main() {
    arena a(40) {
        var m: Map[i64, i64] = alloc_map(mut a, 0)
        match attempt(mut a, put_one(mut m)) {
            Ok(n) {
                assert(false)
            }
            Err(s) {
                assert(s.code == 508 and m.keys.len == 0)
                print(s.code)
            }
        }
    }
}
`, "508\n", 0, "R0508:2:15")
}
