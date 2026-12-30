package main

import (
	"bytes"
	"testing"
	"unicode/utf8"
)

// Rule 5.12. The guard page catches overreads even when --sanitize cannot
// infer the size of a buffer passed through the C ABI.
func TestUTF8AtBufferEnd(t *testing.T) {
	const source = `export "utf8_start"

export "utf8_check" fn valid(data: ref []u8) -> bool {
    return is_utf8(data)
}
`
	const host = `#define _DEFAULT_SOURCE
#include "utf8.h"
#include <stdio.h>
#include <string.h>
#include <sys/mman.h>
#include <unistd.h>

static unsigned expected_bits, remaining;

static int check(const uint8_t *data, size_t len) {
    if (remaining == 0) {
        int next = getchar();
        if (next == EOF) return 0;
        expected_bits = (unsigned)next;
        remaining = 8;
    }
    bool want = (expected_bits & 1) != 0;
    expected_bits >>= 1;
    --remaining;
    bool got = !want;
    int32_t status = utf8_check(data, len, &got);
    if (status == 0 && got == want) return 1;
    fprintf(stderr, "UTF-8 status %d, valid %d, want %d for", status, got, want);
    for (size_t i = 0; i < len; ++i) fprintf(stderr, " %02x", (unsigned)data[i]);
    fputc('\n', stderr);
    return 0;
}

int32_t compare_utf8(void) {
    uint8_t limits[23];
    if (fread(limits, 1, sizeof limits, stdin) != sizeof limits) return 1;
    if (utf8_start(NULL, 0, 1048576) != 0) return 2;
    long page = sysconf(_SC_PAGESIZE);
    if (page < 256) return 3;
    uint8_t *base = mmap(NULL, 2 * (size_t)page, PROT_READ | PROT_WRITE,
                         MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
    if (base == MAP_FAILED || mprotect(base + page, page, PROT_NONE) != 0) return 4;
    uint8_t *end = base + page;
    for (unsigned len = 0; len <= 4; ++len) {
        unsigned radix = len == 4 ? sizeof limits : 256;
        unsigned count = 1;
        for (unsigned i = 0; i < len; ++i) count *= radix;
        uint8_t *data = end - len;
        for (unsigned value = 0; value < count; ++value) {
            unsigned digits = value;
            for (unsigned i = 0; i < len; ++i) {
                unsigned digit = digits % radix;
                data[i] = len == 4 ? limits[digit] : (uint8_t)digit;
                digits /= radix;
            }
            if (!check(data, len)) return 5;
        }
    }
    memset(end - 256, 'x', 256);
    for (unsigned len = 0; len <= 256; ++len) {
        if (!check(end - len, len)) return 6;
    }
    memcpy(end - 9, "\xe2\x82\xac", 3);
    for (unsigned len = 9; len <= 256; ++len) {
        if (!check(end - len, len)) return 7;
    }
    end[-1] = 0xc2;
    for (unsigned len = 9; len <= 256; ++len) {
        if (!check(end - len, len)) return 8;
    }
    if (getchar() != EOF || ferror(stdin)) return 9;
    return munmap(base, 2 * (size_t)page) != 0;
}
`
	bin := testCLI(t)
	t.Chdir(t.TempDir())
	command := func(tool string, args ...string) string {
		t.Helper()
		out, err := testCommand(t, tool, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", tool, args, err, out)
		}
		return string(out)
	}
	testFile(t, "utf8.chi", source, 0600)
	testFile(t, "utf8.h", command(bin, "check", "--c-header", "utf8.chi"), 0600)
	command(bin, "build", "--library", "--no-cache", "--emit-c", "utf8.generated.c", "utf8.chi")
	hostPath := testFile(t, "host.c", host, 0600)
	// Compile the generated library as a link input so --sanitize covers it.
	const runner = `extern "compare_utf8" fn compare_utf8() -> i32

fn main() {
    assert(compare_utf8() == 0)
}
`
	runnerPath := testFile(t, "runner.chi", runner, 0600)
	command(bin, "build", "--no-cache", "--sanitize", "--link", hostPath,
		"--link", "utf8.generated.c", "-o", "runner", runnerPath)

	limits := []byte{0x00, 0x7f, 0x80, 0x8f, 0x90, 0x9f, 0xa0, 0xbf, 0xc0, 0xc1, 0xc2,
		0xdf, 0xe0, 0xec, 0xed, 0xee, 0xef, 0xf0, 0xf1, 0xf3, 0xf4, 0xf5, 0xff}
	input := append([]byte(nil), limits...)
	var bit uint
	add := func(data []byte) {
		if bit == 0 {
			input = append(input, 0)
		}
		if utf8.Valid(data) {
			input[len(input)-1] |= 1 << bit
		}
		bit = (bit + 1) % 8
	}
	// Every proper prefix is already covered at its own length and ends at
	// the same guard page, including all prefixes of the four-byte cases.
	var data [4]byte
	for length := 0; length <= len(data); length++ {
		radix, count := 256, 1
		if length == 4 {
			radix = len(limits)
		}
		for i := 0; i < length; i++ {
			count *= radix
		}
		for value := 0; value < count; value++ {
			digits := value
			for i := 0; i < length; i++ {
				digit := digits % radix
				if length == 4 {
					data[i] = limits[digit]
				} else {
					data[i] = byte(digit)
				}
				digits /= radix
			}
			add(data[:length])
		}
	}
	ascii := bytes.Repeat([]byte{'x'}, 256)
	for length := 0; length <= len(ascii); length++ {
		add(ascii[len(ascii)-length:])
	}
	copy(ascii[len(ascii)-9:], "\xe2\x82\xac")
	for length := 9; length <= len(ascii); length++ {
		add(ascii[len(ascii)-length:])
	}
	ascii[len(ascii)-1] = 0xc2
	for length := 9; length <= len(ascii); length++ {
		add(ascii[len(ascii)-length:])
	}
	cmd := testCommand(t, "./runner")
	cmd.Stdin = bytes.NewReader(input)
	if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("UTF-8 comparison: %v\n%s", err, out)
	}
}
