package cgen

import (
	"strings"
	"testing"
)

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
		".chdu_src = {(chd_arr_0_data *)(chd_p0 != NULL ? chd_p0 : (const chd_arr_0_data *)chd_empty), chd_p0_len_}",
		".chdu_rows = {(chd_arr_0_data *)(chd_p0 != NULL ? chd_p0 : (chd_arr_0_data *)chd_empty), chd_p0_len_}",
		".chdu_grids = {(chd_arr_1_data *)(chd_p1 != NULL ? chd_p1 : (const chd_arr_1_data *)chd_empty), chd_p1_len_}",
		".chdu_out_grids = {(chd_arr_1_data *)(chd_p2 != NULL ? chd_p2 : (chd_arr_1_data *)chd_empty), chd_p2_len_}",
		".chdu_values = {(int32_t *)(chd_p3 != NULL ? chd_p3 : (const int32_t *)chd_empty), chd_p3_len_}",
		".chdu_out_values = {(int32_t *)(chd_p4 != NULL ? chd_p4 : (int32_t *)chd_empty), chd_p4_len_}",
		".chdu_cells = {(chdu_Cell *)(chd_p5 != NULL ? chd_p5 : (const chdu_Cell *)chd_empty), chd_p5_len_}",
		".chdu_out_cells = {(chdu_Cell *)(chd_p6 != NULL ? chd_p6 : (chdu_Cell *)chd_empty), chd_p6_len_}",
		".chdu_text = {(const uint8_t *)(chd_p7 != NULL ? chd_p7 : (const uint8_t *)chd_empty), chd_p7_len_}",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("generated C is missing %q", want)
		}
	}
}
