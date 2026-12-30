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

// TestPictureFaultsChangeChecksum checks that a changed pixel, a lost lane,
// and a lost scalar rest each change the checksum of the picture workload.
func TestPictureFaultsChangeChecksum(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	// count=17 gives height=17, pixels=17*259=4403 (not a multiple of 8 or 4),
	// so every lane loop and every scalar rest runs.
	base := readPatchedWorkloadC(t, "picture_checked.c", 17, 2, 5)
	orig := runCChecksum(t, dir, "pic_orig", base, 5)

	for _, tc := range []struct {
		name string
		old  string
		mut  string
	}{
		{
			"changed_pixel_first",
			"    uint64_t total_light = 0;\n",
			"    picture.p[0] ^= 1u;\n    uint64_t total_light = 0;\n",
		},
		{
			"changed_pixel_last_initial",
			"    uint64_t total_light = 0;\n",
			"    picture.p[pixels - 1] ^= 0x00800000u;\n    uint64_t total_light = 0;\n",
		},
		{
			"changed_pixel_last_final",
			"    final_hash = mix_u64(final_hash, total_light);\n",
			"    picture.p[pixels - 1] ^= 1u;\n    final_hash = mix_u64(final_hash, total_light);\n",
		},
		{
			"lost_lane_paste8",
			"    r1 = (m1 & a1) | (~m1 & b1);\n",
			"    r1 = (m1 & a1) | (~m1 & b1);\n    r1[3] = a1[3];\n",
		},
		{
			"lost_lane_shade8",
			"    r1 = (a1 >> 1) & m1;\n",
			"    r1 = (a1 >> 1) & m1;\n    r1[3] = a1[3];\n",
		},
		{
			"lost_lane_light8",
			"    for (int64_t k = 0; k < 8; k++) {\n        sum = chk_add_u32(sum, sums.e[k]);\n",
			"    for (int64_t k = 0; k < 7; k++) {\n        sum = chk_add_u32(sum, sums.e[k]);\n",
		},
		{
			"lost_lane_checksum8",
			"    for (int64_t k = 0; k < 8; k++) {\n        sum = (sum ^ mixed.e[k]) * 16777619u;\n",
			"    for (int64_t k = 0; k < 7; k++) {\n        sum = (sum ^ mixed.e[k]) * 16777619u;\n",
		},
		{
			"lost_lane_mean4",
			"    double sum = sums.e[0] + sums.e[1] + sums.e[2] + sums.e[3];\n    for (int64_t i = full * 4; i < xs.len; i++) {\n        sum += xs.p[i];\n",
			"    double sum = sums.e[0] + sums.e[1] + sums.e[2];\n    for (int64_t i = full * 4; i < xs.len; i++) {\n        sum += xs.p[i];\n",
		},
		{
			"lost_lane_spread4",
			"    double sum = sums.e[0] + sums.e[1] + sums.e[2] + sums.e[3];\n    for (int64_t i = full * 4; i < xs.len; i++) {\n        double d = xs.p[i] - middle;\n",
			"    double sum = sums.e[0] + sums.e[1] + sums.e[2];\n    for (int64_t i = full * 4; i < xs.len; i++) {\n        double d = xs.p[i] - middle;\n",
		},
		{
			"lost_rest_paste8",
			"        for (int64_t i = rest; i < SPRITE_W; i++) {\n",
			"        for (int64_t i = rest; i < rest; i++) {\n",
		},
		{
			"lost_rest_shade8",
			"        for (int64_t i = rest; i < ROW_WIDTH; i++) {\n",
			"        for (int64_t i = rest; i < rest; i++) {\n",
		},
		{
			"lost_rest_light8",
			"    for (int64_t i = full * 8; i < picture.len; i++) {\n        sum = chk_add_u32(sum, picture.p[i] & 255u);\n",
			"    for (int64_t i = full * 8; i < full * 8; i++) {\n        sum = chk_add_u32(sum, picture.p[i] & 255u);\n",
		},
		{
			"lost_rest_checksum8",
			"    for (int64_t i = full * 8; i < picture.len; i++) {\n        sum = (sum ^ picture.p[i]) * 16777619u;\n",
			"    for (int64_t i = full * 8; i < full * 8; i++) {\n        sum = (sum ^ picture.p[i]) * 16777619u;\n",
		},
		{
			"lost_rest_mean4",
			"    for (int64_t i = full * 4; i < xs.len; i++) {\n        sum += xs.p[i];\n",
			"    for (int64_t i = full * 4; i < full * 4; i++) {\n        sum += xs.p[i];\n",
		},
		{
			"lost_rest_spread4",
			"    for (int64_t i = full * 4; i < xs.len; i++) {\n        double d = xs.p[i] - middle;\n",
			"    for (int64_t i = full * 4; i < full * 4; i++) {\n        double d = xs.p[i] - middle;\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !bytes.Contains(base, []byte(tc.old)) {
				t.Fatalf("picture_checked.c: %q not found", tc.old)
			}
			mut := bytes.Replace(base, []byte(tc.old), []byte(tc.mut), 1)
			mutSum := runCChecksum(t, dir, "pic_mut_"+tc.name, mut, 5)
			if orig == mutSum {
				t.Fatalf("picture checksum %s unchanged for mutation %s", orig, tc.name)
			}
		})
	}
}

// TestPictureCheckedEdges verifies load8_u32_chk, store8_u32_chk,
// load4_f64_chk bounds checks, u32x8_add_chk overflow checks on every lane,
// and UBSan cleanliness of both C baselines.
func TestPictureCheckedEdges(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	patched := readPatchedWorkloadC(t, "picture_checked.c", 17, 0, 1)
	incPath := filepath.Join(dir, "pic_inc.c")
	if err := os.WriteFile(incPath, patched, 0o644); err != nil {
		t.Fatal(err)
	}

	driver := fmt.Sprintf(`#define main old_main
#include %q
#undef main

int main(int argc, char **argv) {
    if (argc < 2) return 2;
    int mode = atoi(argv[1]);
    uint32_t ubuf[10] = {0, 1, 2, 3, 4, 5, 6, 7, 8, 9};
    double fbuf[6] = {1.0, 2.0, 3.0, 4.0, 5.0, 6.0};
    U32Slice us = {ubuf, 10};
    F64Slice fs = {fbuf, 6};
    if (mode == 0) {
        chd_u32x8 a = load8_u32_chk(us, 0);
        chd_u32x8 b = load8_u32_chk(us, 2);
        if (a.e[0] != 0 || a.e[7] != 7 || b.e[0] != 2 || b.e[7] != 9) return 10;
        store8_u32_chk(us, 2, a);
        if (ubuf[2] != 0 || ubuf[9] != 7) return 11;
        chd_f64x4 fa = load4_f64_chk(fs, 0);
        chd_f64x4 fb = load4_f64_chk(fs, 2);
        if (fa.e[0] != 1.0 || fa.e[3] != 4.0 || fb.e[0] != 3.0 || fb.e[3] != 6.0) return 12;
        chd_u32x8 maxv = u32x8_filled(UINT32_MAX);
        chd_u32x8 z = u32x8_filled(0u);
        chd_u32x8 s = u32x8_add_chk(maxv, z);
        for (int k = 0; k < 8; k++) if (s.e[k] != UINT32_MAX) return 13;
        return 0;
    }
    if (mode == 1) { (void)load8_u32_chk(us, 3); return 0; }
    if (mode == 2) { (void)load8_u32_chk(us, -1); return 0; }
    if (mode == 3) { U32Slice short_s = {ubuf, 7}; (void)load8_u32_chk(short_s, 0); return 0; }
    if (mode == 4) { store8_u32_chk(us, 3, u32x8_filled(1u)); return 0; }
    if (mode == 5) { (void)load4_f64_chk(fs, 3); return 0; }
    if (mode == 6) { F64Slice short_f = {fbuf, 3}; (void)load4_f64_chk(short_f, 0); return 0; }
    if (mode == 7) { store8_u32_chk(us, -1, u32x8_filled(1u)); return 0; }
    if (mode == 8) { U32Slice short_s = {ubuf, 7}; store8_u32_chk(short_s, 0, u32x8_filled(1u)); return 0; }
    if (mode == 9) { (void)load4_f64_chk(fs, -1); return 0; }
    if (mode >= 10 && mode < 18) {
        chd_u32x8 a = u32x8_filled(0u);
        chd_u32x8 b = u32x8_filled(0u);
        a.e[mode - 10] = UINT32_MAX;
        b.e[mode - 10] = 1u;
        (void)u32x8_add_chk(a, b);
        return 0;
    }
    return 3;
}
`, incPath)
	bin := compileC(t, dir, "pic_edges", []byte(driver))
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
	for _, mode := range []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17} {
		if got := runMode(mode); got != 101 {
			t.Fatalf("stopping edge case mode %d exited %d, want 101", mode, got)
		}
	}

	for _, name := range []string{"picture_checked.c", "picture_unchecked.c"} {
		t.Run("ubsan/"+name, func(t *testing.T) {
			src := readPatchedWorkloadC(t, name, 17, 1, 2)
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

// TestPictureStackBudget checks the stack budget checks of the timed helpers
// in picture_checked.c: the exact cost passes and returns its bytes, and one
// byte less stops with exit 101.
func TestPictureStackBudget(t *testing.T) {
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
			name:   "paste8",
			cost:   1153,
			before: "            if (chd_used + COST_PASTE8 > CHD_BUDGET) stop_now();\n",
			reset:  "            chd_used -= COST_PASTE8;\n",
		},
		{
			name:   "shade8",
			cost:   884,
			before: "            if (chd_used + COST_SHADE8 > CHD_BUDGET) stop_now();\n",
			reset:  "            chd_used -= COST_SHADE8;\n",
		},
		{
			name:   "light8",
			cost:   708,
			before: "            if (chd_used + COST_LIGHT8 > CHD_BUDGET) stop_now();\n",
			reset:  "            chd_used -= COST_LIGHT8;\n",
		},
		{
			name:   "checksum8",
			cost:   800,
			before: "            if (chd_used + COST_CHECKSUM8 > CHD_BUDGET) stop_now();\n",
			reset:  "            chd_used -= COST_CHECKSUM8;\n",
		},
		{
			name:   "mix_u64",
			cost:   320,
			before: "            if (chd_used + COST_MIX_U64 > CHD_BUDGET) stop_now();\n",
			reset:  "            chd_used -= COST_MIX_U64;\n",
		},
		{
			name:   "mean4",
			cost:   656,
			before: "            if (chd_used + COST_MEAN4 > CHD_BUDGET) stop_now();\n",
			reset:  "            chd_used -= COST_MEAN4;\n",
		},
		{
			name:   "spread4",
			cost:   976,
			before: "            if (chd_used + COST_SPREAD4 > CHD_BUDGET) stop_now();\n",
			reset:  "            chd_used -= COST_SPREAD4;\n",
		},
	} {
		base := readPatchedWorkloadC(t, "picture_checked.c", 17, 0, 1)
		constName := "COST_" + strings.ToUpper(tc.name)
		base = fmt.Appendf(base, "\n_Static_assert(CHD_BUDGET == 67108864, \"CHD_BUDGET\");\n_Static_assert(%s == %d, %q);\n",
			constName, tc.cost, constName)
		checkReturned := fmt.Sprintf("            if (chd_used != CHD_BUDGET - %d) _Exit(3);\n", tc.cost)
		checked := insertAtCall(t, base, tc.reset, 0, 1, len(tc.reset), checkReturned+"            chd_used = COST_MAIN;\n")
		for short, wantExit := range []int{0, 101} {
			set := fmt.Sprintf("            chd_used = CHD_BUDGET - %d;\n", tc.cost-short)
			src := insertAtCall(t, checked, tc.before, 0, 1, 0, set)
			bin := compileC(t, dir, fmt.Sprintf("picture_%s_%d", tc.name, short), src)
			if got := runCExitCode(t, bin); got != wantExit {
				t.Errorf("picture_checked.c/%s, %d bytes short: exit code = %d, want %d", tc.name, short, got, wantExit)
			}
		}
	}
}
