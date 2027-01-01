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

// TestLaneKindsFaultsChangeChecksum checks that a changed element, a lost lane
// in each part, a lost scalar rest in each part, a wrong comparison, and a
// wrong count each change the checksum of the lane_kinds workload.
func TestLaneKindsFaultsChangeChecksum(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	// count=85 is not a multiple of 8 or 4 and has >3 full 8-lane blocks so
	// every lane loop, all three filter_blocks8 branches, and every scalar
	// rest run.
	base := readPatchedWorkloadC(t, "lane_kinds_checked.c", 85, 2, 5)
	orig := runCChecksum(t, dir, "lk_orig", base, 5)

	for _, tc := range []struct {
		name string
		old  string
		mut  string
	}{
		{
			"changed_pos_first_final",
			"    if (total_hits < 0 || total_filter < 0) stop_now();\n",
			"    pos.p[0] += 1;\n    if (total_hits < 0 || total_filter < 0) stop_now();\n",
		},
		{
			"changed_pos_initial",
			"    int64_t total_hits = 0;\n",
			"    pos.p[3] += 1;\n    int64_t total_hits = 0;\n",
		},
		{
			"changed_pos_last",
			"    int64_t total_hits = 0;\n",
			"    pos.p[COUNT - 1] += 1;\n    int64_t total_hits = 0;\n",
		},
		{
			"changed_noise_last",
			"    int64_t total_hits = 0;\n",
			"    noise.p[COUNT - 1] ^= 1u;\n    int64_t total_hits = 0;\n",
		},
		{
			"changed_dx_last",
			"    int64_t total_hits = 0;\n",
			"    dx.p[COUNT - 1] += 0.1;\n    int64_t total_hits = 0;\n",
		},
		{
			"changed_dy_last",
			"    int64_t total_hits = 0;\n",
			"    dy.p[COUNT - 1] += 0.1;\n    int64_t total_hits = 0;\n",
		},
		{
			"changed_zone_last",
			"    int64_t total_hits = 0;\n",
			"    zone.p[COUNT - 1] += 1;\n    int64_t total_hits = 0;\n",
		},
		{
			"lost_lane_move_clamp8",
			"        chd_i32x8 clamped = i32x8_select(i32x8_gt(low, hi_v), hi_v, low);\n        store8_i32_chk(pos, off, clamped);\n",
			"        chd_i32x8 clamped = i32x8_select(i32x8_gt(low, hi_v), hi_v, low);\n        clamped.e[7] = pos.p[off + 7];\n        store8_i32_chk(pos, off, clamped);\n",
		},
		{
			"lost_lane_mix_noise4",
			"        chd_u32x4 c = u32x4_wmul(u32x4_xor(t, u32x4_shr(t, 7u)), k2);\n        store4_u32_chk(noise, off, c);\n",
			"        chd_u32x4 c = u32x4_wmul(u32x4_xor(t, u32x4_shr(t, 7u)), k2);\n        c.e[3] = noise.p[off + 3];\n        store4_u32_chk(noise, off, c);\n",
		},
		{
			"lost_lane_normalize8",
			"        store8_f64_chk(dx, off, f64x8_select(f64x8_ge(y, zero_v), nx, f64x8_neg(nx)));\n",
			"        chd_f64x8 ox = f64x8_select(f64x8_ge(y, zero_v), nx, f64x8_neg(nx));\n        ox.e[7] = dx.p[off + 7];\n        store8_f64_chk(dx, off, ox);\n",
		},
		{
			"lost_select_normalize8",
			"        store8_f64_chk(dx, off, f64x8_select(f64x8_ge(y, zero_v), nx, f64x8_neg(nx)));\n",
			"        store8_f64_chk(dx, off, nx);\n",
		},
		{
			"wrong_cmp_normalize8",
			"f64x8_select(f64x8_ge(y, zero_v), nx, f64x8_neg(nx))",
			"f64x8_select(f64x8_le(y, zero_v), nx, f64x8_neg(nx))",
		},
		{
			"lost_lane_count_hits8",
			"        chd_boolx8 m = boolx8_and(f64x8_ge(d, lo_v), f64x8_le(d, hi_v));\n        hits = chk_add_i64(hits, boolx8_count(m));\n",
			"        chd_boolx8 m = boolx8_and(f64x8_ge(d, lo_v), f64x8_le(d, hi_v));\n        m.e[7] = 0;\n        hits = chk_add_i64(hits, boolx8_count(m));\n",
		},
		{
			"lost_lane_filter_blocks8",
			"                store8_i32_chk(zone, off, i32x8_add_chk(v, delta_v));\n",
			"                chd_i32x8 nv = i32x8_add_chk(v, delta_v);\n                nv.e[7] = v.e[7];\n                store8_i32_chk(zone, off, nv);\n",
		},
		{
			"lost_lane_normalize8_dy",
			"        store8_f64_chk(dy, off, ny);\n",
			"        ny.e[7] = dy.p[off + 7];\n        store8_f64_chk(dy, off, ny);\n",
		},
		{
			"lost_sub_filter_mixed",
			"i32x8_select(active, i32x8_sub_chk(v, delta_v), v)",
			"i32x8_select(active, i32x8_sub_chk(v, i32x8_filled(0)), v)",
		},
		{
			"lost_upper_clamp_move_clamp8",
			"i32x8_select(i32x8_gt(low, hi_v), hi_v, low)",
			"low",
		},
		{
			"any_for_all_filter_blocks8",
			"if (boolx8_all(hot)) {",
			"if (boolx8_any(hot)) {",
		},
		{
			"lost_rest_move_clamp8",
			"    for (int64_t i = rest; i < pos.len; i++) {\n",
			"    for (int64_t i = rest; i < rest; i++) {\n",
		},
		{
			"lost_rest_mix_noise4",
			"    for (int64_t i = rest; i < noise.len; i++) {\n",
			"    for (int64_t i = rest; i < rest; i++) {\n",
		},
		{
			"lost_rest_normalize8",
			"    for (int64_t i = rest; i < dx.len; i++) {\n        double x = dx.p[i] + kick_x;\n",
			"    for (int64_t i = rest; i < rest; i++) {\n        double x = dx.p[i] + kick_x;\n",
		},
		{
			"lost_rest_count_hits8",
			"    for (int64_t i = rest; i < dx.len; i++) {\n        double xv = dx.p[i];\n",
			"    for (int64_t i = rest; i < rest; i++) {\n        double xv = dx.p[i];\n",
		},
		{
			"lost_rest_filter_blocks8",
			"    for (int64_t i = rest; i < zone.len; i++) {\n",
			"    for (int64_t i = rest; i < rest; i++) {\n",
		},
		{
			"wrong_cmp_move_clamp8",
			"        chd_i32x8 low = i32x8_select(i32x8_lt(moved, lo_v), lo_v, moved);\n",
			"        chd_i32x8 low = i32x8_select(i32x8_gt(moved, lo_v), lo_v, moved);\n",
		},
		{
			"wrong_cmp_count_hits8",
			"        chd_boolx8 m = boolx8_and(f64x8_ge(d, lo_v), f64x8_le(d, hi_v));\n",
			"        chd_boolx8 m = boolx8_and(f64x8_ge(d, lo_v), f64x8_ge(d, hi_v));\n",
		},
		{
			"wrong_cmp_filter_blocks8",
			"        chd_boolx8 active = i32x8_gt(v, zero_v);\n",
			"        chd_boolx8 active = i32x8_lt(v, zero_v);\n",
		},
		{
			"wrong_count_hits",
			"            total_hits = chk_add_i64(total_hits, h);\n",
			"            total_hits = chk_add_i64(total_hits, h + 1);\n",
		},
		{
			"wrong_count_filter_skipped",
			"            skipped = chk_add_i64(skipped, 1);\n",
			"            skipped = chk_add_i64(skipped, 2);\n",
		},
		{
			"wrong_count_filter_hot",
			"                full_hot = chk_add_i64(full_hot, 1);\n",
			"                full_hot = chk_add_i64(full_hot, 2);\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !bytes.Contains(base, []byte(tc.old)) {
				t.Fatalf("lane_kinds_checked.c: %q not found", tc.old)
			}
			mut := bytes.Replace(base, []byte(tc.old), []byte(tc.mut), 1)
			mutSum := runCChecksum(t, dir, "lk_mut_"+tc.name, mut, 5)
			if orig == mutSum {
				t.Fatalf("lane_kinds checksum %s unchanged for mutation %s", orig, tc.name)
			}
		})
	}

	// Even total frames (2 + 4 = 6, so 6*19 = 114 == 2 mod 4, matching the
	// normal 1050*19 = 19950 == 2 mod 4): deleting the scalar rest of
	// filter_blocks8 must still change the checksum.
	t.Run("lost_rest_filter_blocks8_even_frames", func(t *testing.T) {
		evenBase := readPatchedWorkloadC(t, "lane_kinds_checked.c", 85, 2, 4)
		evenOrig := runCChecksum(t, dir, "lk_even_orig", evenBase, 4)
		const oldLoop = "    for (int64_t i = rest; i < zone.len; i++) {\n"
		const mutLoop = "    for (int64_t i = rest; i < rest; i++) {\n"
		if !bytes.Contains(evenBase, []byte(oldLoop)) {
			t.Fatalf("lane_kinds_checked.c: %q not found", oldLoop)
		}
		evenMut := bytes.Replace(evenBase, []byte(oldLoop), []byte(mutLoop), 1)
		evenMutSum := runCChecksum(t, dir, "lk_even_mut", evenMut, 4)
		if evenOrig == evenMutSum {
			t.Fatalf("lane_kinds even-frame checksum %s unchanged when filter_blocks8 scalar rest is deleted", evenOrig)
		}
	})
}

// TestLaneKindsNormalizeMidFrameFault checks that a small fault injected into
// dx after normalize8 in a single middle frame changes the checksum, for both
// dy < 0 and dy >= 0 elements, in a vector lane and in the scalar rest.
func TestLaneKindsNormalizeMidFrameFault(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	base := readPatchedWorkloadC(t, "lane_kinds_checked.c", 85, 2, 5)
	orig := runCChecksum(t, dir, "lk_mid_orig", base, 5)

	const anchor = "        for (int64_t n = 0; n < HITS_REPS; n++) {\n"
	if !bytes.Contains(base, []byte(anchor)) {
		t.Fatalf("lane_kinds_checked.c: %q not found", anchor)
	}
	for _, tc := range []struct {
		name, from, to, cond string
	}{
		{"dy_neg", "0", "dx.len / 8 * 8", "dy.p[i] < 0.0"},
		{"dy_nonneg", "0", "dx.len / 8 * 8", "dy.p[i] >= 0.0"},
		{"rest_dy_neg", "dx.len / 8 * 8", "dx.len", "dy.p[i] < 0.0"},
		{"rest_dy_nonneg", "dx.len / 8 * 8", "dx.len", "dy.p[i] >= 0.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inject := fmt.Sprintf(`        if (frame == (WARMUP_FRAMES + MEASURED_FRAMES) / 2) {
            int found = 0;
            for (int64_t i = %s; i < %s; i++) {
                if (%s) {
                    dx.p[i] += 1e-6;
                    found = 1;
                    break;
                }
            }
            if (!found) _Exit(4);
        }
`, tc.from, tc.to, tc.cond)
			mut := bytes.Replace(base, []byte(anchor), []byte(inject+anchor), 1)
			mutSum := runCChecksum(t, dir, "lk_mid_"+tc.name, mut, 5)
			if orig == mutSum {
				t.Fatalf("lane_kinds checksum %s unchanged after mid-frame dx fault (%s)", orig, tc.name)
			}
		})
	}
}

func TestLaneKindsRefusesZeroCount(t *testing.T) {
	for _, tc := range []struct {
		file string
		isC  bool
	}{
		{"workloads/lane_kinds.chi", false},
		{"workloads/lane_kinds_checked.c", true},
		{"workloads/lane_kinds_unchecked.c", true},
	} {
		raw, err := workloadFS.ReadFile(tc.file)
		if err != nil {
			t.Fatal(err)
		}
		for _, badCount := range []int{0, -1} {
			if _, err := patchSource(raw, tc.isC, badCount, 1, 2); err == nil {
				t.Fatalf("patchSource(%s, count=%d) succeeded, want error", tc.file, badCount)
			}
		}
	}

	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"lane_kinds_checked.c", "lane_kinds_unchecked.c"} {
		t.Run("static_assert/"+name, func(t *testing.T) {
			raw, err := workloadFS.ReadFile("workloads/" + name)
			if err != nil {
				t.Fatal(err)
			}
			zeroSrc, err := patchSourceAllowZero(raw, true, 0, 1, 2)
			if err != nil {
				t.Fatal(err)
			}
			srcPath := filepath.Join(dir, "zero_"+name)
			binPath := filepath.Join(dir, "zero_"+strings.TrimSuffix(name, ".c"))
			if err := os.WriteFile(srcPath, zeroSrc, 0o644); err != nil {
				t.Fatal(err)
			}
			args := append([]string{"-I", dir}, cFlags...)
			args = append(args, "-o", binPath, srcPath)
			out, err := exec.Command(benchutil.CCompiler(), args...).CombinedOutput()
			if err == nil || !bytes.Contains(out, []byte("COUNT must be at least 1")) {
				t.Fatalf("compile %s with COUNT=0: err=%v, want the _Static_assert failure\n%s", name, err, out)
			}
		})
	}
}

// TestLaneKindsCheckedEdges verifies bounds checks on all checked loads and
// stores, overflow checks of i32x8_add_chk and i32x8_sub_chk in every lane in
// both directions, and UBSan cleanliness of both C baselines.
func TestLaneKindsCheckedEdges(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	patched := readPatchedWorkloadC(t, "lane_kinds_checked.c", 85, 0, 1)
	incPath := filepath.Join(dir, "lk_inc.c")
	if err := os.WriteFile(incPath, patched, 0o644); err != nil {
		t.Fatal(err)
	}

	driver := fmt.Sprintf(`#define main old_main
#include %q
#undef main

int main(int argc, char **argv) {
    if (argc < 2) return 2;
    int mode = atoi(argv[1]);
    int32_t ibuf[10] = {0, 1, 2, 3, 4, 5, 6, 7, 8, 9};
    uint32_t ubuf[6] = {10, 11, 12, 13, 14, 15};
    double fbuf[10] = {1.0, 2.0, 3.0, 4.0, 5.0, 6.0, 7.0, 8.0, 9.0, 10.0};
    I32Slice is = {ibuf, 10};
    U32Slice us = {ubuf, 6};
    F64Slice fs = {fbuf, 10};
    if (mode == 0) {
        chd_i32x8 ia = load8_i32_chk(is, 0);
        chd_i32x8 ib = load8_i32_chk(is, 2);
        if (ia.e[0] != 0 || ia.e[7] != 7 || ib.e[0] != 2 || ib.e[7] != 9) return 10;
        store8_i32_chk(is, 2, ia);
        if (ibuf[2] != 0 || ibuf[9] != 7) return 11;

        chd_u32x4 ua = load4_u32_chk(us, 0);
        chd_u32x4 ub = load4_u32_chk(us, 2);
        if (ua.e[0] != 10 || ua.e[3] != 13 || ub.e[0] != 12 || ub.e[3] != 15) return 12;
        store4_u32_chk(us, 2, ua);
        if (ubuf[2] != 10 || ubuf[5] != 13) return 13;

        chd_f64x8 fa = load8_f64_chk(fs, 0);
        chd_f64x8 fb = load8_f64_chk(fs, 2);
        if (fa.e[0] != 1.0 || fa.e[7] != 8.0 || fb.e[0] != 3.0 || fb.e[7] != 10.0) return 14;
        store8_f64_chk(fs, 2, fa);
        if (fbuf[2] != 1.0 || fbuf[9] != 8.0) return 15;

        chd_i32x8 maxv = i32x8_filled(INT32_MAX);
        chd_i32x8 minv = i32x8_filled(INT32_MIN);
        chd_i32x8 z = i32x8_filled(0);
        chd_i32x8 neg1 = i32x8_filled(-1);
        chd_i32x8 s1 = i32x8_add_chk(maxv, z);
        chd_i32x8 s2 = i32x8_add_chk(minv, z);
        chd_i32x8 s3 = i32x8_add_chk(maxv, minv);
        chd_i32x8 d1 = i32x8_sub_chk(minv, minv);
        chd_i32x8 d2 = i32x8_sub_chk(neg1, minv);
        chd_i32x8 d3 = i32x8_sub_chk(maxv, z);
        for (int k = 0; k < 8; k++) {
            if (s1.e[k] != INT32_MAX || s2.e[k] != INT32_MIN || s3.e[k] != -1) return 16;
            if (d1.e[k] != 0 || d2.e[k] != INT32_MAX || d3.e[k] != INT32_MAX) return 17;
        }
        return 0;
    }
    /* load8_i32_chk edges */
    if (mode == 1) { (void)load8_i32_chk(is, 3); return 0; }
    if (mode == 2) { (void)load8_i32_chk(is, -1); return 0; }
    if (mode == 3) { I32Slice s = {ibuf, 7}; (void)load8_i32_chk(s, 0); return 0; }
    /* store8_i32_chk edges */
    if (mode == 4) { store8_i32_chk(is, 3, i32x8_filled(1)); return 0; }
    if (mode == 5) { store8_i32_chk(is, -1, i32x8_filled(1)); return 0; }
    if (mode == 6) { I32Slice s = {ibuf, 7}; store8_i32_chk(s, 0, i32x8_filled(1)); return 0; }
    /* load4_u32_chk edges */
    if (mode == 7) { (void)load4_u32_chk(us, 3); return 0; }
    if (mode == 8) { (void)load4_u32_chk(us, -1); return 0; }
    if (mode == 9) { U32Slice s = {ubuf, 3}; (void)load4_u32_chk(s, 0); return 0; }
    /* store4_u32_chk edges */
    if (mode == 10) { store4_u32_chk(us, 3, u32x4_filled(1u)); return 0; }
    if (mode == 11) { store4_u32_chk(us, -1, u32x4_filled(1u)); return 0; }
    if (mode == 12) { U32Slice s = {ubuf, 3}; store4_u32_chk(s, 0, u32x4_filled(1u)); return 0; }
    /* load8_f64_chk edges */
    if (mode == 13) { (void)load8_f64_chk(fs, 3); return 0; }
    if (mode == 14) { (void)load8_f64_chk(fs, -1); return 0; }
    if (mode == 15) { F64Slice s = {fbuf, 7}; (void)load8_f64_chk(s, 0); return 0; }
    /* store8_f64_chk edges */
    if (mode == 16) { store8_f64_chk(fs, 3, f64x8_filled(1.0)); return 0; }
    if (mode == 17) { store8_f64_chk(fs, -1, f64x8_filled(1.0)); return 0; }
    if (mode == 18) { F64Slice s = {fbuf, 7}; store8_f64_chk(s, 0, f64x8_filled(1.0)); return 0; }
    /* i32x8_add_chk positive overflow in each lane 0..7 */
    if (mode >= 20 && mode < 28) {
        chd_i32x8 a = i32x8_filled(0);
        chd_i32x8 b = i32x8_filled(0);
        a.e[mode - 20] = INT32_MAX;
        b.e[mode - 20] = 1;
        (void)i32x8_add_chk(a, b);
        return 0;
    }
    /* i32x8_add_chk negative overflow in each lane 0..7 */
    if (mode >= 28 && mode < 36) {
        chd_i32x8 a = i32x8_filled(0);
        chd_i32x8 b = i32x8_filled(0);
        a.e[mode - 28] = INT32_MIN;
        b.e[mode - 28] = -1;
        (void)i32x8_add_chk(a, b);
        return 0;
    }
    /* i32x8_sub_chk positive overflow in each lane 0..7 */
    if (mode >= 36 && mode < 44) {
        chd_i32x8 a = i32x8_filled(0);
        chd_i32x8 b = i32x8_filled(0);
        a.e[mode - 36] = INT32_MAX;
        b.e[mode - 36] = -1;
        (void)i32x8_sub_chk(a, b);
        return 0;
    }
    /* i32x8_sub_chk negative overflow in each lane 0..7 */
    if (mode >= 44 && mode < 52) {
        chd_i32x8 a = i32x8_filled(0);
        chd_i32x8 b = i32x8_filled(0);
        a.e[mode - 44] = INT32_MIN;
        b.e[mode - 44] = 1;
        (void)i32x8_sub_chk(a, b);
        return 0;
    }
    return 3;
}
`, incPath)
	bin := compileC(t, dir, "lk_edges", []byte(driver))
	runMode := func(mode int) int {
		cmd := exec.Command(bin, fmt.Sprintf("%d", mode))
		err := cmd.Run()
		if err == nil {
			return 0
		}
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode()
		}
		t.Fatalf("mode %d: %v", mode, err)
		return -1
	}
	if got := runMode(0); got != 0 {
		t.Fatalf("valid edge cases exited %d, want 0", got)
	}
	for mode := 1; mode <= 18; mode++ {
		if got := runMode(mode); got != 101 {
			t.Fatalf("stopping bounds edge mode %d exited %d, want 101", mode, got)
		}
	}
	for mode := 20; mode < 52; mode++ {
		if got := runMode(mode); got != 101 {
			t.Fatalf("stopping overflow mode %d exited %d, want 101", mode, got)
		}
	}

	for _, name := range []string{"lane_kinds_checked.c", "lane_kinds_unchecked.c"} {
		t.Run("ubsan/"+name, func(t *testing.T) {
			src := readPatchedWorkloadC(t, name, 85, 1, 2)
			srcPath := filepath.Join(dir, "ubsan_"+name)
			binPath := filepath.Join(dir, strings.TrimSuffix(name, ".c")+"_ubsan")
			if err := os.WriteFile(srcPath, src, 0o644); err != nil {
				t.Fatal(err)
			}
			args := append([]string{"-I", dir, "-fsanitize=undefined", "-fno-sanitize-recover=all"}, cFlags...)
			args = append(args, "-o", binPath, srcPath)
			if out, err := exec.Command(benchutil.CCompiler(), args...).CombinedOutput(); err != nil {
				t.Fatalf("compile %s with UBSan: %v\n%s", name, err, out)
			}
			if _, _, _, err := runBinary(binPath, 2); err != nil {
				t.Fatalf("run %s (UBSan): %v", name, err)
			}
		})
	}
}

// TestLaneKindsStackBudget checks the stack budget checks of the timed helpers
// in lane_kinds_checked.c: the exact cost passes and returns its bytes, and
// one byte less stops with exit 101.
func TestLaneKindsStackBudget(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		cost   int
		before string
		reset  string
	}{
		{
			name:   "move_clamp8",
			cost:   1486,
			before: "            if (chd_used + COST_MOVE_CLAMP8 > CHD_BUDGET) stop_now();\n",
			reset:  "            chd_used -= COST_MOVE_CLAMP8;\n",
		},
		{
			name:   "mix_noise4",
			cost:   988,
			before: "            if (chd_used + COST_MIX_NOISE4 > CHD_BUDGET) stop_now();\n",
			reset:  "            chd_used -= COST_MIX_NOISE4;\n",
		},
		{
			name:   "normalize8",
			cost:   3593,
			before: "            if (chd_used + COST_NORMALIZE8 > CHD_BUDGET) stop_now();\n",
			reset:  "            chd_used -= COST_NORMALIZE8;\n",
		},
		{
			name:   "count_hits8",
			cost:   2131,
			before: "            if (chd_used + COST_COUNT_HITS8 > CHD_BUDGET) stop_now();\n",
			reset:  "            chd_used -= COST_COUNT_HITS8;\n",
		},
		{
			name:   "filter_blocks8",
			cost:   1541,
			before: "            if (chd_used + COST_FILTER_BLOCKS8 > CHD_BUDGET) stop_now();\n",
			reset:  "            chd_used -= COST_FILTER_BLOCKS8;\n",
		},
	} {
		base := readPatchedWorkloadC(t, "lane_kinds_checked.c", 85, 0, 1)
		constName := "COST_" + strings.ToUpper(tc.name)
		base = fmt.Appendf(base, "\n_Static_assert(CHD_BUDGET == 67108864, \"CHD_BUDGET\");\n_Static_assert(%s == %d, %q);\n",
			constName, tc.cost, constName)
		checkReturned := fmt.Sprintf("            if (chd_used != CHD_BUDGET - %d) _Exit(3);\n", tc.cost)
		checked := insertAtCall(t, base, tc.reset, 0, 1, len(tc.reset), checkReturned+"            chd_used = COST_MAIN;\n")
		for short, wantExit := range []int{0, 101} {
			set := fmt.Sprintf("            chd_used = CHD_BUDGET - %d;\n", tc.cost-short)
			src := insertAtCall(t, checked, tc.before, 0, 1, 0, set)
			bin := compileC(t, dir, fmt.Sprintf("lane_kinds_%s_%d", tc.name, short), src)
			if got := runCExitCode(t, bin); got != wantExit {
				t.Errorf("lane_kinds_checked.c/%s, %d bytes short: exit code = %d, want %d", tc.name, short, got, wantExit)
			}
		}
	}
}
