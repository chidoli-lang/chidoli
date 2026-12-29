package cgen

import (
	"strings"
	"testing"
)

// 35.7. Check the generated declarations because call timings vary by layout.
func TestExportCallChecks(t *testing.T) {
	const source = `struct Shot {
    id: i64
}

struct World {
    shots: Pool[Shot]
}

export "lib_start"

export "lib_ping" fn ping() {}

export "lib_six" fn six(a: i64, b: i64, c: i64, d: i64, e: i64, f: i64) {}

export "lib_seven" fn seven(a: i64, b: i64, c: i64, d: i64, e: i64, f: i64, g: i64) {}

export "lib_mix" fn mix(a: mut []i64, b: ref str, c: i64, d: i64) {}

export "lib_more" fn more(a: mut []i64, b: ref str, c: i64, d: i64, e: i64) {}

export "lib_small" fn small(a: mut Arena, b: i64, c: i64, d: i64, e: i64) -> World {
    return World{shots: alloc_pool(mut a, e)}
}

export "lib_large" fn large(a: mut Arena, b: i64, c: i64, d: i64, e: i64, f: i64) -> World {
    return World{shots: alloc_pool(mut a, f)}
}

export "lib_open" fn open(storage: mut Arena, n: i64) -> World {
    return World{shots: alloc_pool(mut storage, n)}
}

export "lib_step" fn step(w: mut World, n: i64) {}

export "lib_add" fn add(x: i64, y: i64) -> i64 {
    return x + y
}

export "lib_run" fn run(n: i64) -> i64 {
    arena a(256) {
        let r = attempt(mut a, add(n, 1))
    }
    return add(n, 2)
}
`
	var out strings.Builder
	if _, d, err := TranslateLibrary(parse(t, source), "main.chi", false, nil, &out); d != nil || err != nil {
		t.Fatalf("translate library: %v, %v", d, err)
	}
	for _, want := range []string{
		"static alignas(128) jmp_buf chd_export_jump;",
		"static inline __attribute__((always_inline)) int32_t chd_check_range(",
		"static inline __attribute__((always_inline)) bool chd_check_world(",
		"static inline __attribute__((always_inline)) bool chd_disjoint(",
		"chdu_open(&chd_storage, chd_p1, world);",
		"chdu_step((chdu_World *)((unsigned char *)chd_p0 + 32), chd_p1);",
		"static __attribute__((used)) __attribute__((noinline)) int64_t chdu_add(int64_t chd_p0, int64_t chd_p1) {",
		"*chd_result = chdu_add(chd_p0, chd_p1);",
		"chdu_add((args)->chdu_x, (args)->chdu_y)",
		"chdu_add((&chdt_",
		// 35.10. Six words including both halves of slices and strings,
		// or the final pointer for the world result.
		"void chdu_six(int64_t chd_p0, int64_t chd_p1, int64_t chd_p2, int64_t chd_p3, int64_t chd_p4, int64_t chd_p5) {",
		"chdu_six(chd_p0, chd_p1, chd_p2, chd_p3, chd_p4, chd_p5);",
		"chdu_mix(chd_slice_0 chd_p0, chd_str chd_p1, int64_t chd_p2, int64_t chd_p3) {",
		"chdu_mix((chd_slice_0){",
		"chdu_small(chd_arena * chd_p0, int64_t chd_p1, int64_t chd_p2, int64_t chd_p3, int64_t chd_p4, chdu_World *chd_world_result) {",
		"chdu_small(&chd_storage, chd_p1, chd_p2, chd_p3, chd_p4, world);",
		"*chd_world_result = ",
		"chdu_World *chd_world_result;\n} chd_params_large;",
		".chd_world_result = world,",
		"*chd_args->chd_world_result = ",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("generated C is missing %q", want)
		}
	}
	for _, name := range []string{"seven", "more", "large"} {
		for _, want := range []string{
			"chdu_" + name + "(const chd_params_" + name + " *chd_args) {",
			"const chd_params_" + name + " args = {",
			"chdu_" + name + "(&args);",
		} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("generated C is missing %q", want)
			}
		}
	}
	if strings.Contains(out.String(), "const chd_params_add args =") {
		t.Error("export wrapper packs arguments into a struct")
	}
	if strings.Contains(out.String(), "chd_params_small") {
		t.Error("six-word opener declares an unused parameter struct")
	}
}

// 35.10. The fallback and the C parameter must have the same pointer type
// before the conversion to the slice storage type, including in C11.
func TestExportSliceFallbackPointerTypes(t *testing.T) {
	const source = `struct Cell {
    value: i32
}

export "md_start"

export "md_first" fn first(src: ref [][4]i32) -> i32 {
    return src[0][0]
}

export "md_slices" fn slices(
    rows: mut [][4]i32,
    grids: ref [][2][4]i32,
    out_grids: mut [][2][4]i32,
    values: ref []i32,
    out_values: mut []i32,
    cells: ref []Cell,
    out_cells: mut []Cell,
    text: ref str,
) {}
`
	var out strings.Builder
	if _, d, err := TranslateLibrary(parse(t, source), "main.chi", false, nil, &out); d != nil || err != nil {
		t.Fatalf("translate library: %v, %v", d, err)
	}
	for _, want := range []string{
		"(chd_slice_0){(chd_arr_0_data *)(chd_p0 != NULL ? chd_p0 : (const chd_arr_0_data *)chd_empty), chd_p0_len_}",
		"(chd_slice_0){(chd_arr_0_data *)(chd_p0 != NULL ? chd_p0 : (chd_arr_0_data *)chd_empty), chd_p0_len_}",
		"(chd_slice_1){(chd_arr_1_data *)(chd_p1 != NULL ? chd_p1 : (const chd_arr_1_data *)chd_empty), chd_p1_len_}",
		"(chd_slice_1){(chd_arr_1_data *)(chd_p2 != NULL ? chd_p2 : (chd_arr_1_data *)chd_empty), chd_p2_len_}",
		"(chd_slice_2){(int32_t *)(chd_p3 != NULL ? chd_p3 : (const int32_t *)chd_empty), chd_p3_len_}",
		"(chd_slice_2){(int32_t *)(chd_p4 != NULL ? chd_p4 : (int32_t *)chd_empty), chd_p4_len_}",
		"(chd_slice_3){(chdu_Cell *)(chd_p5 != NULL ? chd_p5 : (const chdu_Cell *)chd_empty), chd_p5_len_}",
		"(chd_slice_3){(chdu_Cell *)(chd_p6 != NULL ? chd_p6 : (chdu_Cell *)chd_empty), chd_p6_len_}",
		"(chd_str){(const uint8_t *)(chd_p7 != NULL ? chd_p7 : (const uint8_t *)chd_empty), chd_p7_len_}",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("generated C is missing %q", want)
		}
	}
}
