package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/bench/benchutil"
)

// expectedCallsRareChecksum computes the calls_rare workload checksum directly
// from the rules of calls_rare.chi and calls_rare_host.c (without running any
// of the three implementations).
func expectedCallsRareChecksum(count, warmup, measured int64) int64 {
	const (
		mul        uint64 = 6364136223846793005
		textReps   int64  = 64
		wideReps   int64  = 256
		refuseReps int64  = 256
		reopenReps int64  = 256
	)
	mixHash := func(h, v int64) int64 {
		return int64((uint64(h) + uint64(v)) * mul)
	}
	textHash := func(text []byte, salt int64) int64 {
		h := salt
		for _, b := range text {
			h = int64((uint64(h) + uint64(b)) * mul)
		}
		return int64(uint64(h) + uint64(len(text)))
	}

	baseTexts := [4][]byte{
		[]byte("alpha caf\xc3\xa9 r\xc3\xa9sum\xc3\xa9 na\xc3\xafve \xce\xb1\xce\xb2\xce\xb3 zone"),
		[]byte("beta \xc3\xbcber pi\xc3\xb1ata fa\xc3\xa7ade \xce\xb4\xce\xb5\xce\xb6 trail end"),
		[]byte("gamma cr\xc3\xa8me d\xc3\xa9j\xc3\xa0 \xc3\xa5ngstr\xc3\xb6m \xe1\xb8\x80\xe1\xb8\x81 line"),
		[]byte("delta gar\xc3\xa7on r\xc3\xb4le no\xc3\xabl \xce\xb7\xce\xb8\xce\xb9 path mark"),
	}

	var inBuf, outBuf [8]int64
	for i := int64(0); i < 8; i++ {
		inBuf[i] = i*7 + 3
		outBuf[i] = i*13 + 5
	}

	worldTotal := int64(11)
	worldTick := int64(0)
	checksum := int64(0)

	for frame := int64(0); frame < warmup+measured; frame++ {
		frameSum := int64(0)
		for s := int64(0); s < count; s++ {
			for r := int64(0); r < textReps; r++ {
				idx := (s + r) & 3
				res := textHash(baseTexts[idx], s+r)
				frameSum = mixHash(frameSum, 0)
				frameSum = mixHash(frameSum, res)
			}

			for r := int64(0); r < wideReps; r++ {
				k0 := s
				k1 := r + 1
				k2 := ((s + r) & 7) + 1
				k3 := ((s ^ r) & 15) + 3
				sum := int64(uint64(k0) + uint64(k1))
				for i := 0; i < 8; i++ {
					v := int64(uint64(inBuf[i])*uint64(k2) + uint64(outBuf[i]) + uint64(k3))
					outBuf[i] = v
					sum = int64(uint64(sum) + uint64(v))
				}
				frameSum = mixHash(frameSum, 0)
				frameSum = mixHash(frameSum, sum)
			}

			for r := int64(0); r < refuseReps; r++ {
				frameSum = mixHash(frameSum, -3)
				frameSum = mixHash(frameSum, 17+s+r)
				frameSum = mixHash(frameSum, r&1)
				frameSum = mixHash(frameSum, -6)
				frameSum = mixHash(frameSum, 29+s+r)
			}

			// Kind 4: trip stops with R0201 (201), peek on closed world returns -7;
			// neither writes result_.
			frameSum = mixHash(frameSum, 201)
			frameSum = mixHash(frameSum, 41+s)
			frameSum = mixHash(frameSum, -7)
			frameSum = mixHash(frameSum, 53+s)

			// Kind 5: reopen world REOPEN_REPS times, then peek.
			for r := int64(0); r < reopenReps; r++ {
				worldTotal = s*31 + r
				worldTick = 0
				frameSum = mixHash(frameSum, 0)
				frameSum = mixHash(frameSum, 1)
			}
			frameSum = mixHash(frameSum, 0)
			frameSum = mixHash(frameSum, int64(uint64(worldTotal)+uint64(worldTick)))
		}
		checksum = mixHash(checksum, frameSum)
	}

	checksum = mixHash(checksum, 0)
	checksum = mixHash(checksum, int64(uint64(worldTotal)+uint64(worldTick)))
	for i := 0; i < 8; i++ {
		checksum = mixHash(checksum, outBuf[i])
	}
	return checksum
}

func TestCallsRareChecksumAndAgreement(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping calls_rare checksum test in -short mode")
	}

	repoRoot, err := benchutil.FindRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	tmpDir := t.TempDir()
	compilerBin, err := benchutil.BuildCompiler(repoRoot, tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeCommonHeader(tmpDir); err != nil {
		t.Fatal(err)
	}
	cc := benchutil.CCompiler()
	small := workloadSpec{
		name:      "calls_rare",
		count:     4,
		warmup:    1,
		measured:  2,
		hostFile:  "calls_rare_host.c",
		libSymbol: "calls_rare_wide",
	}

	bins, err := buildWorkload(compilerBin, cc, tmpDir, small)
	if err != nil {
		t.Fatalf("buildWorkload(calls_rare): %v", err)
	}
	res, err := measureWorkload(bins, small, 1, 0)
	if err != nil {
		t.Fatalf("measureWorkload(calls_rare): %v", err)
	}
	wantSum := fmt.Sprintf("%d", expectedCallsRareChecksum(int64(small.count), int64(small.warmup), int64(small.measured)))
	if res.checksum != wantSum {
		t.Fatalf("calls_rare small checksum = %q, want %q", res.checksum, wantSum)
	}
}

// TestCallsRareRefusalsAndCodes checks rules 35.6, 35.7, and 35.8 on both
// calls_rare_checked.c and the compiled Chidoli library of calls_rare.chi:
// refusal codes (-2, -3, -4, -5, -6, -7, -8), check order, stops (201, 501,
// 503), world close/reopen, and stop lines on standard error. It also checks
// the busy flag (-1) and ASan/UBSan on calls_rare_checked.c.
func TestCallsRareRefusalsAndCodes(t *testing.T) {
	checkedSrc, err := workloadFS.ReadFile("workloads/calls_rare_checked.c")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	repoRoot, err := benchutil.FindRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	compilerBin, err := benchutil.BuildCompiler(repoRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	chiSrc, err := workloadFS.ReadFile("workloads/calls_rare.chi")
	if err != nil {
		t.Fatal(err)
	}
	chiPath := filepath.Join(dir, "calls_rare.chi")
	if err := os.WriteFile(chiPath, chiSrc, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := writeLibraryHeader(compilerBin, dir, chiPath, "calls_rare.h"); err != nil {
		t.Fatal(err)
	}

	sharedDriver := `#include "calls_rare.h"
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

static int64_t expect_text_hash(const uint8_t *p, int64_t n, int64_t salt) {
    uint64_t h = (uint64_t)salt;
    for (int64_t i = 0; i < n; i++) {
        h = (h + (uint64_t)p[i]) * 6364136223846793005ULL;
    }
    return (int64_t)(h + (uint64_t)n);
}

int main(void) {
    void *work = malloc(4096);
    void *block = malloc(4096);
    void *other = malloc(4096);
    void *moved = malloc(4096);
    if (!work || !block || !other || !moved) return 2;
    memset(work, 0, 4096);
    memset(block, 0, 4096);
    memset(other, 0, 4096);

    struct World *w = NULL;
    struct World *v = NULL;
    int64_t out = 777;

    /* 1. Before start: -2 beats pointer checks (-3, -4) for every export. */
    if (calls_rare_open(NULL, -1, 16, 0, NULL) != -2) return 10;
    if (calls_rare_text(NULL, -1, 0, NULL) != -2) return 11;
    if (calls_rare_wide(NULL, -1, NULL, -1, 0, 0, 0, 0, NULL) != -2) return 12;
    if (calls_rare_trip(NULL, NULL, -1, 0, NULL) != -2) return 13;
    if (calls_rare_peek(NULL, NULL) != -2) return 14;

    /* 2. calls_rare_start checks in order: -4 before -3 before -8. */
    if (calls_rare_start((char *)work + 1, -1, 0) != -4) return 15;
    if (calls_rare_start(work, (int64_t)1073741825, 0) != -4) return 16;
    if (calls_rare_start((void *)(UINTPTR_MAX - 7u), 8, 1048576) != -4) return 17;
    if (calls_rare_start((char *)work + 8, 64, 0) != -3) return 18;
    if (calls_rare_start(NULL, 64, 0) != -3) return 19;
    /* Rule 11.3: wide_mix has max export cost 553 -> min stack 65536 + 4*553 = 67748. */
    if (calls_rare_start(work, 4096, 67747) != -8) return 20;
    if (calls_rare_open(block, 4096, 16, 1, &w) != -2) return 21;

    if (calls_rare_start(work, 4096, 67748) != 0) return 22;
    if (calls_rare_start(NULL, 0, 1048576) != 0) return 23;
    if (calls_rare_start(work, 4096, 1048576) != 0) return 24;

    /* 3. calls_rare_open checks: -4 (len < 104, > 1 GiB, wrap), -3, -6, stops 501/503. */
    if (calls_rare_open(NULL, 103, 16, 1, NULL) != -4) return 25;
    if (calls_rare_open(block, (int64_t)1073741825, 16, 1, &w) != -4) return 26;
    if (calls_rare_open((char *)block + 8, 104, 16, 1, &w) != -3) return 27;
    if (calls_rare_open(NULL, 104, 16, 1, &w) != -3) return 28;
    if (calls_rare_open(block, 4096, 16, 1, NULL) != -3) return 29;
    if (calls_rare_open(block, 4096, 16, 1, (struct World **)((char *)block + 16)) != -6) return 30;
    if (calls_rare_open(work, 4096, 16, 1, &w) != -6) return 31;
    if (calls_rare_open(block, 4096, 16, 1, (struct World **)work) != -6) return 32;

    if (calls_rare_open(block, 4096, 16, 11, &w) != 0 || w != (struct World *)block) return 33;
    struct World *saved = w;
    if (calls_rare_open(other, 4096, -1, 1, &saved) != 501 || saved != w) return 34;
    if (calls_rare_open(other, 104, 16, 1, &saved) != 503 || saved != w) return 35;
    /* Largest pool capacity that fits a 4096-byte block is 142; 143 stops with 503. */
    if (calls_rare_open(other, 4096, 142, 1, &v) != 0 || v != (struct World *)other) return 86;
    if (calls_rare_open(other, 4096, 143, 1, &saved) != 503 || saved != w) return 87;
    /* Pool over 1 GiB (fits in i64) and pool whose size overflows i64 both stop with 503. */
    if (calls_rare_open(other, 4096, 50000000, 1, &saved) != 503 || saved != w) return 104;
    if (calls_rare_open(other, 4096, INT64_MAX / 2, 1, &saved) != 503 || saved != w) return 105;
    /* The slots fit in i64, but the entries do not, and then only their sum does not. */
    if (calls_rare_open(other, 4096, INT64_MAX / 14, 1, &saved) != 503 || saved != w) return 106;
    if (calls_rare_open(other, 4096, INT64_MAX / 20, 1, &saved) != 503 || saved != w) return 107;

    /* 4. calls_rare_text checks: -4, -3, -5 (UTF-8), result_, -6, and valid UTF-8. */
    const uint8_t ok_utf8[] = "caf\xc3\xa9 \xce\xb1 \xe1\xb8\x80 \xf0\x9f\x98\x80";
    const uint8_t bad_cont[] = {0x80};
    const uint8_t bad_overlong[] = {0xC0, 0xAF};
    const uint8_t bad_surrogate[] = {0xED, 0xA0, 0x80};
    const uint8_t bad_high[] = {0xF4, 0x90, 0x80, 0x80};
    const uint8_t bad_trunc[] = {0xE2, 0x82};
    const uint8_t bad_e0[] = {0xE0, 0x80, 0x80};
    const uint8_t bad_f0[] = {0xF0, 0x80, 0x80, 0x80};
    const uint8_t bad_f5[] = {0xF5, 0x80, 0x80, 0x80};
    const uint8_t bad_last_cont[] = {0xF0, 0x9F, 0x98, 0x41};
    if (calls_rare_text(ok_utf8, -1, 0, NULL) != -4) return 36;
    if (calls_rare_text(ok_utf8, (int64_t)1073741825, 0, &out) != -4) return 37;
    if (calls_rare_text((const uint8_t *)(UINTPTR_MAX - 3u), 4, 0, &out) != -4) return 38;
    if (calls_rare_text(NULL, 1, 0, NULL) != -3) return 39;
    if (calls_rare_text(bad_cont, sizeof(bad_cont), 0, NULL) != -5) return 40;
    if (calls_rare_text(bad_overlong, sizeof(bad_overlong), 0, &out) != -5) return 41;
    if (calls_rare_text(bad_surrogate, sizeof(bad_surrogate), 0, &out) != -5) return 42;
    if (calls_rare_text(bad_high, sizeof(bad_high), 0, &out) != -5) return 43;
    if (calls_rare_text(bad_trunc, sizeof(bad_trunc), 0, &out) != -5) return 44;
    if (calls_rare_text(bad_e0, sizeof(bad_e0), 0, &out) != -5) return 88;
    if (calls_rare_text(bad_f0, sizeof(bad_f0), 0, &out) != -5) return 89;
    if (calls_rare_text(bad_f5, sizeof(bad_f5), 0, &out) != -5) return 90;
    if (calls_rare_text(bad_last_cont, sizeof(bad_last_cont), 0, &out) != -5) return 91;
    if (calls_rare_text(ok_utf8, (int64_t)(sizeof(ok_utf8) - 1), 0, NULL) != -3) return 45;
    if (calls_rare_text(ok_utf8, (int64_t)(sizeof(ok_utf8) - 1), 0, (int64_t *)((uintptr_t)&out + 4u)) != -3) return 46;
    if (calls_rare_text((const uint8_t *)work, 8, 0, &out) != -6) return 47;
    if (calls_rare_text(ok_utf8, (int64_t)(sizeof(ok_utf8) - 1), 0, (int64_t *)work) != -6) return 48;
    _Alignas(int64_t) uint8_t overlap_buf[16];
    memset(overlap_buf, 'a', sizeof(overlap_buf));
    if (calls_rare_text(overlap_buf, 16, 0, (int64_t *)overlap_buf) != -6) return 49;
    if (calls_rare_text(NULL, 0, 42, &out) != 0 || out != 42) return 50;
    if (calls_rare_text(ok_utf8, (int64_t)(sizeof(ok_utf8) - 1), 7, &out) != 0) return 51;

    /* UTF-8 8-byte ASCII steps: heap-sized texts of every length 1..17 (valid
       and with a bad last byte, so ASan checks exact bounds), each byte lane
       of an 8-byte word, and multi-byte characters across an 8-byte border. */
    for (int64_t len = 1; len <= 17; len++) {
        uint8_t *buf = malloc((size_t)len);
        if (!buf) return 2;
        for (int64_t k = 0; k < len; k++) {
            buf[k] = (k == len - 1) ? 0x7Fu : (uint8_t)('a' + (k % 26));
        }
        if (calls_rare_text(buf, len, len, &out) != 0 || out != expect_text_hash(buf, len, len)) {
            free(buf);
            return 92;
        }
        buf[len - 1] = 0x80u;
        if (calls_rare_text(buf, len, 0, &out) != -5) {
            free(buf);
            return 93;
        }
        buf[len - 1] = 0xC3u;
        if (calls_rare_text(buf, len, 0, &out) != -5) {
            free(buf);
            return 103;
        }
        free(buf);
    }

    for (int pos = 0; pos < 8; pos++) {
        uint8_t lane_bad[8];
        memset(lane_bad, 'a', sizeof(lane_bad));
        lane_bad[pos] = 0x80u;
        if (calls_rare_text(lane_bad, 8, 0, &out) != -5) return 94;

        uint8_t lane_ok[9];
        memset(lane_ok, 'a', sizeof(lane_ok));
        lane_ok[pos] = 0xC3u;
        lane_ok[pos + 1] = 0xA9u;
        if (calls_rare_text(lane_ok, 9, pos, &out) != 0 || out != expect_text_hash(lane_ok, 9, pos)) return 104;
    }

    const uint8_t cross_ok_2[] = "1234567\xc3\xa9" "123456789";
    const uint8_t cross_ok_3a[] = "123456\xe2\x82\xac" "123456789";
    const uint8_t cross_ok_3b[] = "1234567\xe2\x82\xac" "123456789";
    const uint8_t cross_ok_4a[] = "12345\xf0\x9f\x98\x80" "123456789";
    const uint8_t cross_ok_4b[] = "123456\xf0\x9f\x98\x80" "123456789";
    const uint8_t cross_ok_4c[] = "1234567\xf0\x9f\x98\x80" "123456789";
    int64_t n2 = (int64_t)(sizeof(cross_ok_2) - 1);
    int64_t n3a = (int64_t)(sizeof(cross_ok_3a) - 1);
    int64_t n3b = (int64_t)(sizeof(cross_ok_3b) - 1);
    int64_t n4a = (int64_t)(sizeof(cross_ok_4a) - 1);
    int64_t n4b = (int64_t)(sizeof(cross_ok_4b) - 1);
    int64_t n4c = (int64_t)(sizeof(cross_ok_4c) - 1);
    if (calls_rare_text(cross_ok_2, n2, 3, &out) != 0 || out != expect_text_hash(cross_ok_2, n2, 3)) return 95;
    if (calls_rare_text(cross_ok_3a, n3a, 3, &out) != 0 || out != expect_text_hash(cross_ok_3a, n3a, 3)) return 96;
    if (calls_rare_text(cross_ok_3b, n3b, 3, &out) != 0 || out != expect_text_hash(cross_ok_3b, n3b, 3)) return 97;
    if (calls_rare_text(cross_ok_4a, n4a, 3, &out) != 0 || out != expect_text_hash(cross_ok_4a, n4a, 3)) return 98;
    if (calls_rare_text(cross_ok_4b, n4b, 3, &out) != 0 || out != expect_text_hash(cross_ok_4b, n4b, 3)) return 99;
    if (calls_rare_text(cross_ok_4c, n4c, 3, &out) != 0 || out != expect_text_hash(cross_ok_4c, n4c, 3)) return 100;

    const uint8_t cross_bad_cont[] = "1234567\xc3" "a12345678";
    const uint8_t tail_bad_trunc[] = "1234567812345678\xe2\x82";
    const uint8_t resumed_group_bad[] = "caf\xc3\xa9" "123123456781234567\xc3";
    if (calls_rare_text(cross_bad_cont, (int64_t)(sizeof(cross_bad_cont) - 1), 0, &out) != -5) return 102;
    if (calls_rare_text(tail_bad_trunc, (int64_t)(sizeof(tail_bad_trunc) - 1), 0, &out) != -5) return 105;
    if (calls_rare_text(resumed_group_bad, (int64_t)(sizeof(resumed_group_bad) - 1), 0, &out) != -5) return 107;

    /* The decoder: first bytes EF and F1, a first byte C1, a bad third byte
       after E1, and a 4-byte character cut at the end of its array. */
    const uint8_t ok_ef_f1[7] = {0xEFu, 0xBFu, 0xBFu, 0xF1u, 0x80u, 0x80u, 0x80u};
    const uint8_t bad_c1[2] = {0xC1u, 0xBFu};
    const uint8_t bad_e1[3] = {0xE1u, 0x80u, 0x41u};
    const uint8_t cut_f0[3] = {0xF0u, 0x9Fu, 0x98u};
    if (calls_rare_text(ok_ef_f1, 7, 3, &out) != 0 || out != expect_text_hash(ok_ef_f1, 7, 3)) return 108;
    if (calls_rare_text(bad_c1, 2, 0, &out) != -5) return 109;
    if (calls_rare_text(bad_e1, 3, 0, &out) != -5) return 110;
    if (calls_rare_text(cut_f0, 3, 0, &out) != -5) return 111;

    /* 5. calls_rare_wide checks: -4, -3, -6, and valid call (>6 words). */
    int64_t *a = malloc(8 * sizeof(int64_t));
    int64_t *b = malloc(8 * sizeof(int64_t));
    if (!a || !b) return 2;
    for (int i = 0; i < 8; i++) {
        a[i] = i + 1;
        b[i] = (i + 1) * 10;
    }
    if (calls_rare_wide(a, -1, NULL, 1, 0, 0, 0, 0, NULL) != -4) return 52;
    if (calls_rare_wide(a, (int64_t)134217729, b, 8, 0, 0, 0, 0, &out) != -4) return 53;
    if (calls_rare_wide(NULL, 1, b, 8, 0, 0, 0, 0, &out) != -3) return 54;
    if (calls_rare_wide((const int64_t *)((uintptr_t)a + 4u), 0, b, -1, 0, 0, 0, 0, &out) != -3) return 55;
    if (calls_rare_wide(a, 8, b, -1, 0, 0, 0, 0, &out) != -4) return 56;
    if (calls_rare_wide(a, 8, NULL, 1, 0, 0, 0, 0, &out) != -3) return 57;
    if (calls_rare_wide(a, 8, b, 8, 0, 0, 0, 0, NULL) != -3) return 58;
    if (calls_rare_wide(a, 8, a + 2, 6, 0, 0, 0, 0, &out) != -6) return 59;
    if (calls_rare_wide(a, 8, b, 8, 0, 0, 0, 0, &b[3]) != -6) return 60;
    if (calls_rare_wide(a, 8, b, 8, 0, 0, 0, 0, &a[3]) != -6) return 61;
    if (calls_rare_wide((const int64_t *)work, 8, b, 8, 0, 0, 0, 0, &out) != -6) return 62;
    if (calls_rare_wide(a, 8, (int64_t *)work, 8, 0, 0, 0, 0, &out) != -6) return 63;
    if (calls_rare_wide(a, 8, b, 8, 0, 0, 0, 0, (int64_t *)work) != -6) return 64;
    if (calls_rare_wide(NULL, 0, b, 8, 3, 4, 5, 6, &out) != 0 || out != 7) return 65;
    if (calls_rare_wide(a, 8, b, 8, 1, 2, 3, 4, &out) != 0 || out != 503) return 66;

    /* 6. calls_rare_trip & calls_rare_peek: world checks, stop (R0201), closed (-7), reopen. */
    int64_t vals[4] = {10, 20, 30, 40};
    if (calls_rare_trip((struct World *)(UINTPTR_MAX - 7u), vals, 4, 0, &out) != -4) return 67;
    if (calls_rare_trip(NULL, vals, 4, 0, &out) != -3) return 68;
    if (calls_rare_trip((struct World *)((uintptr_t)block + 8u), vals, 4, 0, &out) != -3) return 69;
    memcpy(moved, block, 4096);
    if (calls_rare_trip((struct World *)moved, vals, 4, 0, NULL) != -7) return 70;
    if (calls_rare_peek((const struct World *)moved, NULL) != -7) return 71;
    if (calls_rare_peek(w, (int64_t *)w) != -6) return 72;
    if (calls_rare_trip(w, (const int64_t *)w, 4, 0, &out) != -6) return 73;
    if (calls_rare_trip(w, vals, 4, 0, (int64_t *)work) != -6) return 74;

    if (calls_rare_trip(w, vals, 4, 2, &out) != 0 || out != 41) return 75;
    if (calls_rare_peek(w, &out) != 0 || out != 42) return 76;

    /* Open second world to verify stop closes only the mut world passed to it. */
    if (calls_rare_open(other, 4096, 16, 99, &v) != 0) return 77;
    out = 12345;
    if (calls_rare_trip(w, vals, 4, 4, &out) != 201 || out != 12345) return 78;
    if (calls_rare_peek(w, &out) != -7 || out != 12345) return 79;
    if (calls_rare_trip(w, vals, 4, 0, &out) != -7 || out != 12345) return 80;
    if (calls_rare_peek(v, &out) != 0 || out != 99) return 81;

    /* Reopen in the same block, then close-and-reopen again while open. */
    if (calls_rare_open(block, 4096, 16, 200, &w) != 0 || w != (struct World *)block) return 82;
    if (calls_rare_peek(w, &out) != 0 || out != 200) return 83;
    if (calls_rare_open(block, 4096, 16, 305, &w) != 0 || w != (struct World *)block) return 84;
    if (calls_rare_peek(w, &out) != 0 || out != 305) return 85;

    free(b);
    free(a);
    free(moved);
    free(other);
    free(block);
    free(work);
    return 0;
}
`

	driverPath := filepath.Join(dir, "shared_driver.c")
	if err := os.WriteFile(driverPath, []byte(sharedDriver), 0o644); err != nil {
		t.Fatal(err)
	}

	// Build checked C library object and Chidoli library object.
	checkedPath := filepath.Join(dir, "calls_rare_checked.c")
	if err := os.WriteFile(checkedPath, checkedSrc, 0o644); err != nil {
		t.Fatal(err)
	}
	checkedObj := filepath.Join(dir, "calls_rare_checked.o")
	cc := benchutil.CCompiler()
	chkArgs := append([]string{"-I", dir}, cCompileFlags()...)
	chkArgs = append(chkArgs, "-c", checkedPath, "-o", checkedObj)
	if out, err := exec.Command(cc, chkArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compile calls_rare_checked.c: %v\n%s", err, out)
	}

	sanFlags := []string{"-fsanitize=address,undefined", "-fno-sanitize-recover=all"}
	checkedSanObj := filepath.Join(dir, "calls_rare_checked_san.o")
	chkSanArgs := append([]string{"-I", dir}, cCompileFlags()...)
	chkSanArgs = append(chkSanArgs, sanFlags...)
	chkSanArgs = append(chkSanArgs, "-c", checkedPath, "-o", checkedSanObj)
	if out, err := exec.Command(cc, chkSanArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compile calls_rare_checked.c (asan/ubsan): %v\n%s", err, out)
	}

	chiObj := filepath.Join(dir, "calls_rare_chi.o")
	buildCmd := exec.Command(compilerBin, chidoliLibraryArgs("calls_rare.chi", chiObj)...)
	buildCmd.Dir = dir
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build library calls_rare.chi: %v\n%s", err, out)
	}

	const wantTripLine = "stop[R0201] calls_rare.chi:55:19: index out of bounds\n"
	wantStderr := strings.Join([]string{
		"stop[R0501] calls_rare.chi:17:18: negative allocation count",
		"stop[R0503] calls_rare.chi:17:18: allocation needs 448 bytes, 0 bytes remain",
		"stop[R0503] calls_rare.chi:17:18: allocation needs 4008 bytes, 3992 bytes remain",
		"stop[R0503] calls_rare.chi:17:18: allocation needs 1400000000 bytes, 3992 bytes remain",
		"stop[R0503] calls_rare.chi:17:18: allocation request does not fit in i64",
		"stop[R0503] calls_rare.chi:17:18: allocation request does not fit in i64",
		"stop[R0503] calls_rare.chi:17:18: allocation request does not fit in i64",
		"stop[R0201] calls_rare.chi:55:19: index out of bounds",
		"",
	}, "\n")

	for _, tc := range []struct {
		name  string
		obj   string
		flags []string
	}{
		{"checked_c", checkedObj, nil},
		{"checked_c_asan_ubsan", checkedSanObj, sanFlags},
		{"chidoli_lib", chiObj, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binPath := filepath.Join(dir, "driver_"+tc.name)
			args := append([]string{"-I", dir}, cFlags...)
			args = append(args, tc.flags...)
			args = append(args, "-o", binPath, driverPath, tc.obj)
			if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
				t.Fatalf("link %s: %v\n%s", tc.name, err, out)
			}
			cmd := exec.Command(binPath)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("%s driver failed: %v\nstderr:\n%s", tc.name, err, stderr.String())
			}
			gotErr := stderr.String()
			if n := strings.Count(gotErr, wantTripLine); n != 1 {
				t.Errorf("%s trip stop line count = %d, want 1\nstderr:\n%s", tc.name, n, gotErr)
			}
			if gotErr != wantStderr {
				t.Errorf("%s stderr =\n%q\nwant:\n%q", tc.name, gotErr, wantStderr)
			}
		})
	}

	// White-box check on calls_rare_checked.c: busy flag (-1) beats -2 and does
	// not clear the flag, and chd_pool_count advances on each open, under plain
	// build and ASan/UBSan.
	incPath := filepath.Join(dir, "calls_rare_checked_inc.c")
	if err := os.WriteFile(incPath, checkedSrc, 0o644); err != nil {
		t.Fatal(err)
	}
	busyDriver := fmt.Sprintf(`#include %q
#include <stdlib.h>
int main(void) {
    (void)atomic_flag_test_and_set_explicit(&chd_busy, memory_order_acquire);
    if (calls_rare_start(NULL, -1, 0) != -1) return 10;
    if (calls_rare_open(NULL, -1, 16, 0, NULL) != -1) return 11;
    if (calls_rare_text(NULL, -1, 0, NULL) != -1) return 12;
    if (calls_rare_wide(NULL, -1, NULL, -1, 0, 0, 0, 0, NULL) != -1) return 13;
    if (calls_rare_trip(NULL, NULL, -1, 0, NULL) != -1) return 14;
    if (calls_rare_peek(NULL, NULL) != -1) return 15;
    if (!atomic_flag_test_and_set_explicit(&chd_busy, memory_order_acquire)) return 16;
    atomic_flag_clear_explicit(&chd_busy, memory_order_release);

    void *work = malloc(4096);
    void *block = malloc(4096);
    if (!work || !block) return 17;
    if (calls_rare_start(work, 4096, 1048576) != 0) return 18;
    struct World *w = NULL;
    if (calls_rare_open(block, 4096, 16, 1, &w) != 0) return 19;
    if (chd_pool_count != 1 || world_data(w)->entries.id != 1) return 20;
    if (calls_rare_open(block, 4096, -1, 2, &w) != 501) return 21;
    if (chd_pool_count != 1) return 22;
    if (calls_rare_open(block, 4096, 16, 3, &w) != 0) return 23;
    if (chd_pool_count != 2 || world_data(w)->entries.id != 2) return 24;
    free(block);
    free(work);
    return 0;
}
`, incPath)
	for _, tc := range []struct {
		name  string
		flags []string
	}{
		{"busy_plain", nil},
		{"busy_asan_ubsan", []string{"-fsanitize=address,undefined", "-fno-sanitize-recover=all"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := compileCWithFlags(t, dir, "calls_rare_"+tc.name, []byte(busyDriver), tc.flags...)
			if got := runCExitCodeArgs(t, bin); got != 0 {
				t.Fatalf("%s exited %d, want 0", tc.name, got)
			}
		})
	}
}

func TestCallsRareAcceptMissFails(t *testing.T) {
	specs, err := selectWorkloads("calls_rare")
	if err != nil {
		t.Fatalf("selectWorkloads(calls_rare): %v", err)
	}
	if len(specs) != 1 || specs[0].name != "calls_rare" {
		t.Fatalf("selectWorkloads(calls_rare) = %+v", specs)
	}
	if specs[0].targetChecked != 1.05 || specs[0].targetUnchecked != 1.50 {
		t.Fatalf("targets = (%.2f, %.2f), want (1.05, 1.50)", specs[0].targetChecked, specs[0].targetUnchecked)
	}

	missRuns := makeFiveRuns(
		specs,
		[acceptRuns]float64{1.04, 1.05, 1.06, 1.07, 1.08},
		[acceptRuns]float64{1.40, 1.45, 1.51, 1.55, 1.60},
	)
	res, err := evaluateAccept(specs, missRuns)
	if err != nil {
		t.Fatalf("evaluateAccept(miss): %v", err)
	}
	if code := acceptExitCode(res.rows); code != 1 {
		t.Fatalf("acceptExitCode = %d, want 1 when calls_rare misses 1.05", code)
	}
	var buf bytes.Buffer
	if err := writeAcceptReport(&buf, "cc", res); err != nil {
		t.Fatalf("writeAcceptReport: %v", err)
	}
	report := buf.String()
	for _, want := range []string{
		"| calls_rare | checked C | 1.040x | 1.050x | 1.060x | 1.070x | 1.080x | 1.060x | 1.05x | binding | missed |",
		"| calls_rare | unchecked C | 1.400x | 1.450x | 1.510x | 1.550x | 1.600x | 1.510x | 1.50x | goal | missed |",
		"- `calls_rare` vs unchecked C (median 1.510x, goal 1.50x)",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("accept report missing %q:\n%s", want, report)
		}
	}

	passRuns := makeFiveRuns(
		specs,
		[acceptRuns]float64{1.03, 1.04, 1.05, 1.06, 1.07},
		[acceptRuns]float64{1.40, 1.45, 1.50, 1.55, 1.60},
	)
	passRes, err := evaluateAccept(specs, passRuns)
	if err != nil {
		t.Fatalf("evaluateAccept(pass): %v", err)
	}
	if code := acceptExitCode(passRes.rows); code != 0 {
		t.Fatalf("acceptExitCode = %d, want 0 when calls_rare meets 1.05", code)
	}
}

func TestCallsRareOnlyCLI(t *testing.T) {
	cfg, err := parseArgs([]string{"-only", "calls_rare"})
	if err != nil {
		t.Fatalf("parseArgs(-only calls_rare): %v", err)
	}
	if cfg.only != "calls_rare" {
		t.Fatalf("cfg.only = %q, want calls_rare", cfg.only)
	}
	specs, err := selectWorkloads(cfg.only)
	if err != nil {
		t.Fatalf("selectWorkloads(calls_rare): %v", err)
	}
	if len(specs) != 1 || specs[0].name != "calls_rare" {
		t.Fatalf("selectWorkloads(calls_rare) = %+v, want [calls_rare]", specs)
	}
}
