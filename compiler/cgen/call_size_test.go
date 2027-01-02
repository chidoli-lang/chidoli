package cgen

import (
	"strings"
	"testing"
)

func TestTryChainGeneratedSize(t *testing.T) {
	const header = `fn step(s: i64) -> Result[i64, i64] {
    return Ok(s + 1)
}

fn chain() -> Result[i64, i64] {
    var s: i64 = 0
`
	const footer = `    return Ok(s)
}

fn main() {
    let result = chain()
}
`
	const short, long = 1000, 2000
	size := func(n int) int {
		return len(translateConstantData(t, header+strings.Repeat("    s = step(s)?\n", n)+footer))
	}
	added := size(long) - size(short)
	const limit = 340
	if added > limit*(long-short) {
		t.Errorf("generated C grew by %.2f bytes per added call, want at most %d", float64(added)/(long-short), limit)
	}
}
