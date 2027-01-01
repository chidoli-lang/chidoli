package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/bench/benchutil"
)

// TestTablesAndTransfersStackBudget checks rules 11.3 and 11.4 for every
// stack-budget check in table_pool_checked.c, table_list_checked.c, and
// transfers_checked.c: each call site passes when the remaining budget equals
// the callee's exact rule-11.3 cost (and restores chd_used on return) and
// stops with exit code 101 when one byte less remains.
func TestTablesAndTransfersStackBudget(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}

	type helperSite struct {
		name    string
		cost    int
		calls   int
		nonLeaf bool
	}
	type fileSpec struct {
		file     string
		count    int
		measured int
		helpers  []helperSite
	}
	specs := []fileSpec{
		{
			file:     "table_pool_checked.c",
			count:    16,
			measured: 1,
			helpers: []helperSite{
				{name: "hash_bytes", cost: 409, calls: 1},
				{name: "bytes_equal", cost: 374, calls: 1},
				{name: "intern", cost: 961, calls: 1, nonLeaf: true},
				{name: "score_rows", cost: 544, calls: 1},
				{name: "adjust_rows", cost: 497, calls: 1},
				{name: "walk_buckets", cost: 761, calls: 1},
			},
		},
		{
			file:     "table_list_checked.c",
			count:    16,
			measured: 1,
			helpers: []helperSite{
				{name: "hash_bytes", cost: 409, calls: 1},
				{name: "bytes_equal", cost: 374, calls: 1},
				{name: "intern", cost: 949, calls: 1, nonLeaf: true},
				{name: "score_rows", cost: 544, calls: 1},
				{name: "adjust_rows", cost: 497, calls: 1},
				{name: "walk_buckets", cost: 761, calls: 1},
			},
		},
		{
			file:     "transfers_checked.c",
			count:    16,
			measured: 2,
			helpers: []helperSite{
				{name: "run_day", cost: 465, calls: 2, nonLeaf: true},
				{name: "run_orders", cost: 664, calls: 1, nonLeaf: true},
				{name: "note", cost: 320, calls: 1},
				{name: "check_amount", cost: 361, calls: 2},
				{name: "limit_of", cost: 377, calls: 1},
				{name: "deposit", cost: 441, calls: 1},
				{name: "mix", cost: 320, calls: 4},
			},
		},
	}

	type insertion struct {
		pos  int
		seq  int
		text string
	}
	findAll := func(t *testing.T, src []byte, needle string, want int) []int {
		t.Helper()
		var offsets []int
		start := 0
		for {
			idx := bytes.Index(src[start:], []byte(needle))
			if idx < 0 {
				break
			}
			offsets = append(offsets, start+idx)
			start += idx + len(needle)
		}
		if len(offsets) != want {
			t.Fatalf("found %d occurrences of %q, want %d", len(offsets), needle, want)
		}
		return offsets
	}

	for _, spec := range specs {
		t.Run(strings.TrimSuffix(spec.file, ".c"), func(t *testing.T) {
			src := readPatchedWorkloadC(t, spec.file, spec.count, 0, spec.measured)

			const usedDecl = "static int64_t chd_used = 0;\n"
			if bytes.Count(src, []byte(usedDecl)) != 1 {
				t.Fatalf("%s: no single %q", spec.file, usedDecl)
			}
			const retNull = "    return NULL;\n"
			if bytes.Count(src, []byte(retNull)) != 1 {
				t.Fatalf("%s: no single %q", spec.file, retNull)
			}
			const mainDecl = "int main(void) { return run_on_stack(bench_main); }"
			if bytes.Count(src, []byte(mainDecl)) != 1 {
				t.Fatalf("%s: no single %q", spec.file, mainDecl)
			}

			var asserts bytes.Buffer
			asserts.WriteString("\n_Static_assert(CHD_BUDGET == 67108864, \"CHD_BUDGET\");\n")

			var edits []insertion
			seq := 0
			addEdit := func(pos int, text string) {
				edits = append(edits, insertion{pos: pos, seq: seq, text: text})
				seq++
			}

			type siteInfo struct {
				id    int
				label string
			}
			var sites []siteInfo
			for _, h := range spec.helpers {
				constName := "COST_" + strings.ToUpper(h.name)
				fmt.Fprintf(&asserts, "_Static_assert(%s == %d, %q);\n", constName, h.cost, constName)

				chkLine := fmt.Sprintf("if (chd_used + %s > CHD_BUDGET) stop_now();\n", constName)
				addLine := fmt.Sprintf("chd_used += %s;\n", constName)
				subLine := fmt.Sprintf("chd_used -= %s;\n", constName)

				chkPos := findAll(t, src, chkLine, h.calls)
				addPos := findAll(t, src, addLine, h.calls)
				subPos := findAll(t, src, subLine, h.calls)

				for c := range h.calls {
					id := len(sites)
					label := h.name
					if h.calls > 1 {
						label = fmt.Sprintf("%s#%d", h.name, c)
					}
					sites = append(sites, siteInfo{id: id, label: label})

					addEdit(chkPos[c], fmt.Sprintf(
						"int64_t chd_prev_%d = 0; int chd_armed_%d = (chd_test_site == %d && !chd_test_hit); "+
							"if (chd_armed_%d) { chd_prev_%d = chd_used; chd_used = CHD_BUDGET - (%s - chd_test_short); } ",
						id, id, id, id, id, constName))

					if h.nonLeaf {
						addEdit(addPos[c]+len(addLine), fmt.Sprintf(
							"int64_t chd_hold_%d = 0; if (chd_armed_%d) { chd_hold_%d = chd_used; chd_used = COST_MAIN; }\n",
							id, id, id))
						addEdit(subPos[c], fmt.Sprintf(
							"if (chd_armed_%d) { if (chd_used != COST_MAIN) _Exit(4); chd_used = chd_hold_%d; } ",
							id, id))
					}

					addEdit(subPos[c]+len(subLine), fmt.Sprintf(
						"if (chd_armed_%d) { if (chd_used != CHD_BUDGET - %s) _Exit(3); chd_used = chd_prev_%d; chd_test_hit = 1; }\n",
						id, constName, id))
				}
			}

			slices.SortFunc(edits, func(a, b insertion) int {
				if a.pos != b.pos {
					return b.pos - a.pos
				}
				return b.seq - a.seq
			})
			patched := slices.Clone(src)
			for _, e := range edits {
				patched = slices.Concat(patched[:e.pos], []byte(e.text), patched[e.pos:])
			}
			patched = bytes.Replace(patched, []byte(usedDecl),
				[]byte(usedDecl+"static int chd_test_site = -1;\nstatic int chd_test_short = 0;\nstatic int chd_test_hit = 0;\n"), 1)
			patched = bytes.Replace(patched, []byte(retNull),
				[]byte("    if (chd_test_site >= 0 && !chd_test_hit) _Exit(5);\n"+retNull), 1)
			patched = bytes.Replace(patched, []byte(mainDecl), []byte(`int main(int argc, char **argv) {
    if (argc != 3) return 2;
    chd_test_site = atoi(argv[1]);
    chd_test_short = atoi(argv[2]);
    return run_on_stack(bench_main);
}`), 1)
			patched = append(patched, asserts.Bytes()...)

			bin := compileC(t, dir, strings.TrimSuffix(spec.file, ".c")+"_budget", patched)
			for _, site := range sites {
				for short, wantExit := range []int{0, 101} {
					name := fmt.Sprintf("%s/short=%d", site.label, short)
					t.Run(name, func(t *testing.T) {
						cmd := exec.Command(bin, fmt.Sprintf("%d", site.id), fmt.Sprintf("%d", short))
						err := cmd.Run()
						got := 0
						if err != nil {
							var exitErr *exec.ExitError
							if errors.As(err, &exitErr) {
								got = exitErr.ExitCode()
							} else {
								t.Fatalf("run %s: %v", name, err)
							}
						}
						if got != wantExit {
							t.Fatalf("%s: exit code = %d, want %d", name, got, wantExit)
						}
					})
				}
			}
		})
	}
}

// TestTablesAndTransfersCheckedChecks verifies bounds checks (chk_idx),
// signed-overflow checks (chk_add_i64, chk_sub_i64, chk_mul_i64), full list
// (R0504), full pool (R0506), and arena budget checks (R0502) in
// table_pool_checked.c, table_list_checked.c, and transfers_checked.c by
// calling the workloads' own functions directly.
func TestTablesAndTransfersCheckedChecks(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}

	runMode := func(t *testing.T, bin, mode string) int {
		t.Helper()
		cmd := exec.Command(bin, mode)
		err := cmd.Run()
		if err == nil {
			return 0
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode()
		}
		t.Fatalf("run %s %s: %v", filepath.Base(bin), mode, err)
		return -1
	}

	type modeCase struct {
		mode     string
		wantExit int
	}

	// Both table_pool_checked.c and table_list_checked.c share the same helper
	// signatures; only rows access (pool vs list) and R0506 vs R0504 differ.
	for _, tc := range []struct {
		name      string
		file      string
		isPool    bool
		extraMode []modeCase
	}{
		{
			name:   "table_pool",
			file:   "table_pool_checked.c",
			isPool: true,
			extraMode: []modeCase{
				{"r0506_full_pool", 101},
				{"r0506_last_gen", 101},
			},
		},
		{
			name:   "table_list",
			file:   "table_list_checked.c",
			isPool: false,
			extraMode: []modeCase{
				{"r0504_full_list", 101},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			patched := readPatchedWorkloadC(t, tc.file, 16, 0, 1)
			incPath := filepath.Join(dir, tc.name+"_inc.c")
			if err := os.WriteFile(incPath, patched, 0o644); err != nil {
				t.Fatal(err)
			}
			allocRows := "alloc_list_name(a, cap)"
			rowField := "names.rows.p"
			extraCases := `
    if (strcmp(m, "r0504_full_list") == 0) {
        Names names = make_names(&a, 1, 4);
        (void)intern(&names, text, 0, 6, 3);
        (void)intern(&names, text, 6, 6, 3);
        return 0;
    }`
			if tc.isPool {
				allocRows = "pool_alloc(a, cap)"
				rowField = "names.rows.rows"
				extraCases = `
    if (strcmp(m, "r0506_full_pool") == 0) {
        Names names = make_names(&a, 1, 4);
        (void)intern(&names, text, 0, 6, 3);
        (void)intern(&names, text, 6, 6, 3);
        return 0;
    }
    if (strcmp(m, "r0506_last_gen") == 0) {
        Names names = make_names(&a, 2, 4);
        names.rows.low = UINT32_MAX;
        (void)intern(&names, text, 0, 6, 3);
        return 0;
    }`
			}
			driver := fmt.Sprintf(`#define main old_main
#include %q
#undef main

static Names make_names(Arena *a, int64_t cap, int64_t buckets) {
    Names names;
    names.rows = %s;
    names.heads = alloc_filled_i64(a, buckets, -1);
    names.lookups = 0;
    names.hits = 0;
    return names;
}

int main(int argc, char **argv) {
    if (argc != 2) return 2;
    const char *m = argv[1];
    static uint8_t mem[4096];
    Arena a = {mem, (int64_t)sizeof(mem), 0};
    /* Two 6-byte words differing only at byte 5, plus single-byte "b" (odd hash). */
    uint8_t raw[13] = {'a','b','c','d','e','a','a','b','c','d','e','b','b'};
    U8Slice text = {raw, 13};

    if (strcmp(m, "valid_edges") == 0) {
        if (chk_idx(0, 4) != 0 || chk_idx(3, 4) != 3) return 10;
        if (chk_add_i64(INT64_MAX - 1, 1) != INT64_MAX) return 11;
        if (chk_add_i64(INT64_MIN + 1, -1) != INT64_MIN) return 12;
        if (chk_sub_i64(INT64_MIN + 1, 1) != INT64_MIN) return 13;
        if (chk_sub_i64(INT64_MAX - 1, -1) != INT64_MAX) return 14;
        if (chk_mul_i64(INT64_MAX / 2, 2) != INT64_MAX - 1) return 15;
        if (chk_mul_i64(INT64_MIN / 2, 2) != INT64_MIN) return 16;

        (void)hash_bytes(text, 0, 13);
        if (!bytes_equal(text, 0, 0, 6)) return 17;
        if (bytes_equal(text, 0, 6, 6)) return 18;

        Names names = make_names(&a, 2, 4);
        names.lookups = INT64_MAX - 1;
        int64_t idx = intern(&names, text, 0, 6, 3);
        if (idx != 0 || names.lookups != INT64_MAX) return 19;

        names.lookups = 0;
        %s[0].uses = INT64_MAX - 1;
        names.hits = INT64_MAX - 1;
        if (intern(&names, text, 0, 6, 3) != 0) return 20;
        if (%s[0].uses != INT64_MAX || names.hits != INT64_MAX) return 21;

        %s[0].uses = INT64_MAX / 3;
        %s[0].length = 0;
        %s[0].hash = 0;
        score_rows(&names, 0);

        %s[0].uses = INT64_MAX / 2;
        %s[0].rank = 0;
        adjust_rows(&names, 0);

        %s[0].uses = INT64_MAX - 1;
        %s[0].rank = 0;
        (void)walk_buckets(&names);
        return 0;
    }

    if (strcmp(m, "chk_idx_neg") == 0) { (void)chk_idx(-1, 4); return 0; }
    if (strcmp(m, "chk_idx_end") == 0) { (void)chk_idx(4, 4); return 0; }
    if (strcmp(m, "chk_add_hi") == 0) { (void)chk_add_i64(INT64_MAX, 1); return 0; }
    if (strcmp(m, "chk_add_lo") == 0) { (void)chk_add_i64(INT64_MIN, -1); return 0; }
    if (strcmp(m, "chk_sub_lo") == 0) { (void)chk_sub_i64(INT64_MIN, 1); return 0; }
    if (strcmp(m, "chk_sub_hi") == 0) { (void)chk_sub_i64(INT64_MAX, -1); return 0; }
    if (strcmp(m, "chk_mul_hi") == 0) { (void)chk_mul_i64(INT64_MAX / 2 + 1, 2); return 0; }
    if (strcmp(m, "chk_mul_min") == 0) { (void)chk_mul_i64(INT64_MIN, -1); return 0; }

    if (strcmp(m, "hash_idx_neg") == 0) { (void)hash_bytes(text, -1, 1); return 0; }
    if (strcmp(m, "hash_idx_end") == 0) { (void)hash_bytes(text, 13, 1); return 0; }

    if (strcmp(m, "eq_idx_a_neg") == 0) { (void)bytes_equal(text, -1, 0, 1); return 0; }
    if (strcmp(m, "eq_idx_a_end") == 0) { (void)bytes_equal(text, 13, 0, 1); return 0; }
    if (strcmp(m, "eq_idx_b_neg") == 0) { (void)bytes_equal(text, 0, -1, 1); return 0; }
    if (strcmp(m, "eq_idx_b_end") == 0) { (void)bytes_equal(text, 0, 13, 1); return 0; }

    if (strcmp(m, "intern_lookups_ovf") == 0) {
        Names names = make_names(&a, 2, 4);
        names.lookups = INT64_MAX;
        (void)intern(&names, text, 0, 6, 3);
        return 0;
    }
    if (strcmp(m, "intern_heads_end") == 0) {
        Names names = make_names(&a, 2, 1);
        /* raw[12] == 'b' has odd FNV-1a hash, so (h & 1) == 1 == heads.len. */
        (void)intern(&names, text, 12, 1, 1);
        return 0;
    }
    if (strcmp(m, "intern_rows_end") == 0) {
        Names names = make_names(&a, 2, 4);
        for (int64_t b = 0; b < 4; b++) names.heads.p[b] = 0;
        (void)intern(&names, text, 0, 6, 3);
        return 0;
    }
    if (strcmp(m, "intern_uses_ovf") == 0) {
        Names names = make_names(&a, 2, 4);
        (void)intern(&names, text, 0, 6, 3);
        %s[0].uses = INT64_MAX;
        (void)intern(&names, text, 0, 6, 3);
        return 0;
    }
    if (strcmp(m, "intern_hits_ovf") == 0) {
        Names names = make_names(&a, 2, 4);
        (void)intern(&names, text, 0, 6, 3);
        names.hits = INT64_MAX;
        (void)intern(&names, text, 0, 6, 3);
        return 0;
    }
    if (strcmp(m, "score_mul_hi") == 0) {
        Names names = make_names(&a, 2, 4);
        (void)intern(&names, text, 0, 6, 3);
        %s[0].uses = INT64_MAX / 3 + 1;
        score_rows(&names, 0);
        return 0;
    }
    if (strcmp(m, "score_add_ovf") == 0) {
        Names names = make_names(&a, 2, 4);
        (void)intern(&names, text, 0, 6, 3);
        %s[0].uses = 0;
        %s[0].length = INT64_MAX;
        %s[0].hash = 1;
        score_rows(&names, 0);
        return 0;
    }
    if (strcmp(m, "adjust_mul_hi") == 0) {
        Names names = make_names(&a, 2, 4);
        (void)intern(&names, text, 0, 6, 3);
        %s[0].uses = INT64_MAX / 2 + 1;
        %s[0].rank = 0;
        adjust_rows(&names, 0);
        return 0;
    }
    if (strcmp(m, "adjust_add_ovf") == 0) {
        Names names = make_names(&a, 2, 4);
        (void)intern(&names, text, 0, 6, 3);
        %s[0].uses = 1;
        %s[0].rank = INT64_MAX;
        adjust_rows(&names, 0);
        return 0;
    }
    if (strcmp(m, "walk_rows_end") == 0) {
        Names names = make_names(&a, 2, 4);
        names.heads.p[0] = 0;
        (void)walk_buckets(&names);
        return 0;
    }
    if (strcmp(m, "walk_add_ovf") == 0) {
        Names names = make_names(&a, 2, 4);
        (void)intern(&names, text, 0, 6, 3);
        %s[0].uses = INT64_MAX;
        (void)walk_buckets(&names);
        return 0;
    }%s
    return 3;
}
`, incPath, allocRows,
				rowField, rowField, rowField, rowField, rowField, rowField, rowField, rowField, rowField,
				rowField, rowField, rowField, rowField, rowField, rowField, rowField, rowField, rowField, rowField,
				extraCases)

			bin := compileC(t, dir, tc.name+"_checks", []byte(driver))
			cases := append([]modeCase{
				{"valid_edges", 0},
				{"chk_idx_neg", 101},
				{"chk_idx_end", 101},
				{"chk_add_hi", 101},
				{"chk_add_lo", 101},
				{"chk_sub_lo", 101},
				{"chk_sub_hi", 101},
				{"chk_mul_hi", 101},
				{"chk_mul_min", 101},
				{"hash_idx_neg", 101},
				{"hash_idx_end", 101},
				{"eq_idx_a_neg", 101},
				{"eq_idx_a_end", 101},
				{"eq_idx_b_neg", 101},
				{"eq_idx_b_end", 101},
				{"intern_lookups_ovf", 101},
				{"intern_heads_end", 101},
				{"intern_rows_end", 101},
				{"intern_uses_ovf", 101},
				{"intern_hits_ovf", 101},
				{"score_mul_hi", 101},
				{"score_add_ovf", 101},
				{"adjust_mul_hi", 101},
				{"adjust_add_ovf", 101},
				{"walk_rows_end", 101},
				{"walk_add_ovf", 101},
			}, tc.extraMode...)
			for _, mc := range cases {
				t.Run(mc.mode, func(t *testing.T) {
					if got := runMode(t, bin, mc.mode); got != mc.wantExit {
						t.Fatalf("%s/%s: exit code = %d, want %d", tc.name, mc.mode, got, mc.wantExit)
					}
				})
			}
		})
	}

	t.Run("transfers", func(t *testing.T) {
		patched := readPatchedWorkloadC(t, "transfers_checked.c", 16, 0, 1)
		incPath := filepath.Join(dir, "transfers_inc.c")
		if err := os.WriteFile(incPath, patched, 0o644); err != nil {
			t.Fatal(err)
		}
		driver := fmt.Sprintf(`#define main old_main
#include %q
#undef main

int main(int argc, char **argv) {
    if (argc != 2) return 2;
    const char *m = argv[1];
    int64_t bal[2] = {100, 100};
    int64_t lim[2] = {50, -1};
    int64_t seen[2] = {0, 0};
    Bank bank = {{bal, 2}, {lim, 2}, {seen, 2}, 0};

    if (strcmp(m, "valid_edges") == 0) {
        if (chk_idx(0, 2) != 0 || chk_idx(1, 2) != 1) return 10;
        if (chk_add_i64(INT64_MAX - 1, 1) != INT64_MAX) return 11;
        if (chk_add_i64(INT64_MIN + 1, -1) != INT64_MIN) return 12;
        if (chk_sub_i64(INT64_MIN + 1, 1) != INT64_MIN) return 13;
        if (chk_sub_i64(INT64_MAX - 1, -1) != INT64_MAX) return 14;
        if (chk_mul_i64(INT64_MAX / 2, 2) != INT64_MAX - 1) return 15;
        if (chk_mul_i64(INT64_MIN / 2, 2) != INT64_MIN) return 16;

        Result r = check_amount(INT64_MAX, 0);
        if (r.ok || r.v != INT64_MAX) return 17;
        Option o0 = limit_of(&bank, 0);
        Option o1 = limit_of(&bank, 1);
        if (!o0.some || o0.v != 50 || o1.some) return 18;

        bal[0] = INT64_MAX - 1;
        r = deposit(&bank, 0, 1);
        if (r.ok || r.v != INT64_MAX - MAX_BALANCE) return 19;

        seen[1] = INT64_MAX - 1;
        if (note(&bank, 1) != INT64_MAX) return 20;

        /* run_orders debit just inside INT64_MAX: (INT64_MAX - 1) - (-1) == INT64_MAX. */
        bal[1] = INT64_MAX - 1;
        bal[0] = 0;
        seen[1] = 0;
        Order ord = {1, 0, -1};
        OrderSlice os = {&ord, 1};
        int64_t at = 0;
        r = run_orders(&bank, os, &at);
        if (!r.ok || bal[1] != INT64_MAX) return 21;

        /* run_day refused just inside INT64_MAX. */
        bal[0] = 0;
        bank.refused = INT64_MAX - 1;
        Order refOrd = {0, 1, 10};
        OrderSlice ros = {&refOrd, 1};
        (void)run_day(&bank, ros);
        if (bank.refused != INT64_MAX) return 22;
        return 0;
    }

    if (strcmp(m, "chk_idx_neg") == 0) { (void)chk_idx(-1, 2); return 0; }
    if (strcmp(m, "chk_idx_end") == 0) { (void)chk_idx(2, 2); return 0; }
    if (strcmp(m, "chk_add_hi") == 0) { (void)chk_add_i64(INT64_MAX, 1); return 0; }
    if (strcmp(m, "chk_add_lo") == 0) { (void)chk_add_i64(INT64_MIN, -1); return 0; }
    if (strcmp(m, "chk_sub_lo") == 0) { (void)chk_sub_i64(INT64_MIN, 1); return 0; }
    if (strcmp(m, "chk_sub_hi") == 0) { (void)chk_sub_i64(INT64_MAX, -1); return 0; }
    if (strcmp(m, "chk_mul_hi") == 0) { (void)chk_mul_i64(INT64_MAX / 2 + 1, 2); return 0; }
    if (strcmp(m, "chk_mul_min") == 0) { (void)chk_mul_i64(INT64_MIN, -1); return 0; }

    if (strcmp(m, "check_amount_sub_hi") == 0) { (void)check_amount(INT64_MAX, -1); return 0; }
    if (strcmp(m, "check_amount_sub_lo") == 0) { (void)check_amount(1, INT64_MIN); return 0; }

    if (strcmp(m, "limit_of_idx_neg") == 0) { (void)limit_of(&bank, -1); return 0; }
    if (strcmp(m, "limit_of_idx_end") == 0) { (void)limit_of(&bank, 2); return 0; }

    if (strcmp(m, "deposit_idx_neg") == 0) { (void)deposit(&bank, -1, 1); return 0; }
    if (strcmp(m, "deposit_idx_end") == 0) { (void)deposit(&bank, 2, 1); return 0; }
    if (strcmp(m, "deposit_add_hi") == 0) { bal[0] = INT64_MAX; (void)deposit(&bank, 0, 1); return 0; }
    if (strcmp(m, "deposit_add_lo") == 0) { bal[0] = INT64_MIN; (void)deposit(&bank, 0, -1); return 0; }

    if (strcmp(m, "note_idx_neg") == 0) { (void)note(&bank, -1); return 0; }
    if (strcmp(m, "note_idx_end") == 0) { (void)note(&bank, 2); return 0; }
    if (strcmp(m, "note_add_hi") == 0) { seen[0] = INT64_MAX; (void)note(&bank, 0); return 0; }

    if (strcmp(m, "run_orders_idx_neg") == 0) {
        Order ord = {0, 1, 1};
        OrderSlice os = {&ord, 1};
        int64_t at = -1;
        (void)run_orders(&bank, os, &at);
        return 0;
    }
    if (strcmp(m, "run_orders_bal_end") == 0) {
        bank.balances.len = 1;
        Order ord = {1, 0, 1};
        OrderSlice os = {&ord, 1};
        int64_t at = 0;
        (void)run_orders(&bank, os, &at);
        return 0;
    }
    if (strcmp(m, "run_orders_sub_ovf") == 0) {
        bal[1] = INT64_MAX;
        bal[0] = 0;
        Order ord = {1, 0, -1};
        OrderSlice os = {&ord, 1};
        int64_t at = 0;
        (void)run_orders(&bank, os, &at);
        return 0;
    }
    if (strcmp(m, "run_day_refused_ovf") == 0) {
        bal[0] = 0;
        bank.refused = INT64_MAX;
        Order ord = {0, 1, 10};
        OrderSlice os = {&ord, 1};
        (void)run_day(&bank, os);
        return 0;
    }
    if (strcmp(m, "run_day_digest_err_ovf") == 0) {
        bal[0] = 0;
        Order ords[2] = {{0, 1, INT64_MAX ^ 1}, {0, 1, 10}};
        OrderSlice os = {ords, 2};
        (void)run_day(&bank, os);
        return 0;
    }
    if (strcmp(m, "run_day_digest_ok_ovf") == 0) {
        bal[0] = 0;
        bal[1] = 100;
        Order ords[2] = {{0, 1, INT64_MAX ^ 1}, {1, 0, 1}};
        OrderSlice os = {ords, 2};
        (void)run_day(&bank, os);
        return 0;
    }
    return 3;
}
`, incPath)

		bin := compileC(t, dir, "transfers_checks", []byte(driver))
		for _, mc := range []modeCase{
			{"valid_edges", 0},
			{"chk_idx_neg", 101},
			{"chk_idx_end", 101},
			{"chk_add_hi", 101},
			{"chk_add_lo", 101},
			{"chk_sub_lo", 101},
			{"chk_sub_hi", 101},
			{"chk_mul_hi", 101},
			{"chk_mul_min", 101},
			{"check_amount_sub_hi", 101},
			{"check_amount_sub_lo", 101},
			{"limit_of_idx_neg", 101},
			{"limit_of_idx_end", 101},
			{"deposit_idx_neg", 101},
			{"deposit_idx_end", 101},
			{"deposit_add_hi", 101},
			{"deposit_add_lo", 101},
			{"note_idx_neg", 101},
			{"note_idx_end", 101},
			{"note_add_hi", 101},
			{"run_orders_idx_neg", 101},
			{"run_orders_bal_end", 101},
			{"run_orders_sub_ovf", 101},
			{"run_day_refused_ovf", 101},
			{"run_day_digest_err_ovf", 101},
			{"run_day_digest_ok_ovf", 101},
		} {
			t.Run(mc.mode, func(t *testing.T) {
				if got := runMode(t, bin, mc.mode); got != mc.wantExit {
					t.Fatalf("transfers/%s: exit code = %d, want %d", mc.mode, got, mc.wantExit)
				}
			})
		}
	})

	// Arena budget checks (R0502): exact limit passes, one byte over stops (101).
	for _, tc := range []struct {
		name      string
		file      string
		check     string
		capExpr   string
		afterOpen string // reset chd_open so an inner arena still fits on exact
	}{
		{
			name:      "table_pool/input_arena",
			file:      "table_pool_checked.c",
			check:     "    if (input_cap < 0 || input_cap > CHD_ARENA_BUDGET - chd_open) stop_now();\n",
			capExpr:   "input_cap",
			afterOpen: "    chd_open = in_saved_open + input_cap;\n",
		},
		{
			name:    "table_pool/frame_arena",
			file:    "table_pool_checked.c",
			check:   "        if (frame_cap < 0 || frame_cap > CHD_ARENA_BUDGET - chd_open) stop_now();\n",
			capExpr: "frame_cap",
		},
		{
			name:      "table_list/input_arena",
			file:      "table_list_checked.c",
			check:     "    if (input_cap < 0 || input_cap > CHD_ARENA_BUDGET - chd_open) stop_now();\n",
			capExpr:   "input_cap",
			afterOpen: "    chd_open = in_saved_open + input_cap;\n",
		},
		{
			name:    "table_list/frame_arena",
			file:    "table_list_checked.c",
			check:   "        if (frame_cap < 0 || frame_cap > CHD_ARENA_BUDGET - chd_open) stop_now();\n",
			capExpr: "frame_cap",
		},
		{
			name:    "transfers/storage_arena",
			file:    "transfers_checked.c",
			check:   "    if (cap < 0 || cap > CHD_ARENA_BUDGET - chd_open) stop_now();\n",
			capExpr: "cap",
		},
	} {
		t.Run("arena/"+tc.name, func(t *testing.T) {
			base := readPatchedWorkloadC(t, tc.file, 16, 0, 1)
			if bytes.Count(base, []byte(tc.check)) != 1 {
				t.Fatalf("%s: no single %q", tc.file, tc.check)
			}
			if tc.afterOpen != "" {
				if bytes.Count(base, []byte(tc.afterOpen)) != 1 {
					t.Fatalf("%s: no single %q", tc.file, tc.afterOpen)
				}
				base = bytes.Replace(base, []byte(tc.afterOpen), []byte("    chd_open = input_cap;\n"), 1)
			}
			for over, wantExit := range []int{0, 101} {
				set := fmt.Sprintf("    chd_open = CHD_ARENA_BUDGET - %s + %d;\n", tc.capExpr, over)
				src := bytes.Replace(base, []byte(tc.check), []byte(set+tc.check), 1)
				safe := strings.ReplaceAll(tc.name, "/", "_")
				bin := compileC(t, dir, fmt.Sprintf("arena_%s_%d", safe, over), src)
				if got := runCExitCode(t, bin); got != wantExit {
					t.Fatalf("%s over=%d: exit code = %d, want %d", tc.name, over, got, wantExit)
				}
			}
		})
	}
}

// TestTablesAndTransfersChecksumNoticesFaults mutates one part of the unchecked
// C of transfers, table_pool, and table_list at a time and checks that each
// mutation changes the checksum.
func TestTablesAndTransfersChecksumNoticesFaults(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}

	type fault struct {
		name     string
		old, new string
	}

	runFaults := func(t *testing.T, prefix, file string, count, warmup, measured int, faults []fault) {
		t.Helper()
		base := readPatchedWorkloadC(t, file, count, warmup, measured)
		orig := runCChecksum(t, dir, prefix+"_orig", base, measured)
		for _, tc := range faults {
			t.Run(tc.name, func(t *testing.T) {
				if n := bytes.Count(base, []byte(tc.old)); n != 1 {
					t.Fatalf("%s: found %d occurrences of %q, want 1", file, n, tc.old)
				}
				mut := bytes.Replace(base, []byte(tc.old), []byte(tc.new), 1)
				got := runCChecksum(t, dir, prefix+"_"+tc.name, mut, measured)
				if got == orig {
					t.Fatalf("%s/%s: checksum stayed %s", prefix, tc.name, orig)
				}
			})
		}
	}

	// Count 65,536 notices amount >= most, sum >= max_balance, and no-limit up
	// to 40, which small counts (5, 64, 85) miss. Two frames run both orders
	// and returns.
	t.Run("transfers", func(t *testing.T) {
		runFaults(t, "transfers", "transfers_unchecked.c", 65536, 0, 2, []fault{
			{"amount_ge_most", "    if (amount > most) {", "    if (amount >= most) {"},
			{"sum_ge_max_balance", "    if (sum > MAX_BALANCE) {", "    if (sum >= MAX_BALANCE) {"},
			{"no_limit_up_to_40", "    if (limit < 0) {", "    if (limit <= 40) {"},
			{"skip_note", "        (void)note(bank, order.from);", "        ;"},
			{"skip_balance_check", "        r = check_amount(order.amount, balance);", "        r = (Result){1, 0};"},
			{"skip_limit_check", "        if (limit.some) {", "        if (0) {"},
			{"skip_deposit", "        r = deposit(bank, order.to, order.amount);", "        r = (Result){1, 0};"},
			{"skip_debit", "        bank->balances.p[order.from] -= order.amount;", "        ;"},
			{"skip_refused", "            bank->refused = bank->refused + 1;", "            ;"},
			{"wrong_err_digest", "            digest = digest + (at ^ r.v);", "            digest = digest + at;"},
			{"skip_returns", "            d = run_day(&bank, returns);", "            d = run_day(&bank, orders);"},
		})
	})

	for _, tbl := range []struct {
		name     string
		file     string
		usesOld  string
		capOld   string
		capNew   string
		allocOld string
		allocNew string
	}{
		{
			name:     "table_pool",
			file:     "table_pool_unchecked.c",
			usesOld:  "                names->rows.rows[cur].uses += 1;",
			capOld:   "unique_count * 60 + buckets * 8 + 1024",
			capNew:   "COUNT * 60 + buckets * 8 + 1024",
			allocOld: "pool_alloc(&frame_mem, unique_count)",
			allocNew: "pool_alloc(&frame_mem, COUNT)",
		},
		{
			name:     "table_list",
			file:     "table_list_unchecked.c",
			usesOld:  "                names->rows.p[cur].uses += 1;",
			capOld:   "unique_count * 48 + buckets * 8 + 1024",
			capNew:   "COUNT * 48 + buckets * 8 + 1024",
			allocOld: "alloc_list_name(&frame_mem, unique_count)",
			allocNew: "alloc_list_name(&frame_mem, COUNT)",
		},
	} {
		t.Run(tbl.name, func(t *testing.T) {
			unmod := readPatchedWorkloadC(t, tbl.file, 64, 0, 2)
			orig := runCChecksum(t, dir, tbl.name+"_orig", unmod, 2)
			// Faults that turn hits into misses (wrong start, lost chain) can
			// insert up to COUNT rows; widen only the row backing store so they
			// stay in bounds while leaving the unchanged checksum identical.
			if bytes.Count(unmod, []byte(tbl.capOld)) != 1 || bytes.Count(unmod, []byte(tbl.allocOld)) != 1 {
				t.Fatalf("%s: expected capacity markers not found", tbl.file)
			}
			base := bytes.Replace(unmod, []byte(tbl.capOld), []byte(tbl.capNew), 1)
			base = bytes.Replace(base, []byte(tbl.allocOld), []byte(tbl.allocNew), 1)
			if widened := runCChecksum(t, dir, tbl.name+"_widened", base, 2); widened != orig {
				t.Fatalf("%s: widened checksum %s != original %s", tbl.name, widened, orig)
			}
			for _, tc := range []fault{
				{"hash", "        h = (h ^ (uint64_t)text.p[start + k]) * 1099511628211ULL;", "        h = (h ^ (uint64_t)text.p[start + k]) * 1099511628213ULL;"},
				{"uses", tbl.usesOld, "                ;"},
				{"hits", "                names->hits += 1;", "                ;"},
				{"lookups", "    names->lookups += 1;", "    ;"},
				{"start", "    Name entry = {start, length, h, head, 1, 0};", "    Name entry = {start + 1, length, h, head, 1, 0};"},
				{"lost_chain", "    Name entry = {start, length, h, head, 1, 0};", "    Name entry = {start, length, h, -1, 1, 0};"},
				{"skip_score_rows", "        score_rows(&names, salt);", "        ;"},
				{"skip_adjust_rows", "        adjust_rows(&names, salt);", "        ;"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					if n := bytes.Count(base, []byte(tc.old)); n != 1 {
						t.Fatalf("%s: found %d occurrences of %q, want 1", tbl.file, n, tc.old)
					}
					mut := bytes.Replace(base, []byte(tc.old), []byte(tc.new), 1)
					got := runCChecksum(t, dir, tbl.name+"_"+tc.name, mut, 2)
					if got == orig {
						t.Fatalf("%s/%s: checksum stayed %s", tbl.name, tc.name, orig)
					}
				})
			}
		})
	}
}

// TestTablesWordComparison patches hash_bytes in table_pool and table_list
// (Chidoli, checked C, unchecked C) to keep only 8 bits so that different words
// with the same hash and the same length collide, checks that such collisions
// occur and all three versions agree on the checksum, and checks that a
// bytes_equal that always returns true changes the checksum.
//
// Neither a bytes_equal that stops one byte short (k < length - 1) nor leaving
// out the row.length == length guard can change the checksum on the workload's
// generated words: every word has length in 6..12 (so length - 1 >= 5), and
// bytes 0..4 hold the base-26 encoding of its unique id (up to 26^5 =
// 11,881,376). Any two distinct words therefore already differ within their
// first five bytes, so bytes_equal returns false before reaching byte 5 or the
// end of the shorter word.
func TestTablesWordComparison(t *testing.T) {
	dir := t.TempDir()
	if err := writeCommonHeader(dir); err != nil {
		t.Fatal(err)
	}
	const (
		count    = 1024 // 256 unique words across 256 8-bit hashes and 7 lengths
		warmup   = 0
		measured = 2
	)

	var compilerBin string
	if !testing.Short() {
		root, err := benchutil.FindRepoRoot()
		if err != nil {
			t.Fatal(err)
		}
		compilerBin, err = benchutil.BuildCompiler(root, dir)
		if err != nil {
			t.Fatal(err)
		}
	}

	var sums [2]string
	for idx, name := range []string{"table_pool", "table_list"} {
		t.Run(name, func(t *testing.T) {
			const cOldRet = "    }\n    return h;\n}"
			const cNewRet = "    }\n    return h & 255ULL;\n}"

			checked := readPatchedWorkloadC(t, name+"_checked.c", count, warmup, measured)
			unchecked := readPatchedWorkloadC(t, name+"_unchecked.c", count, warmup, measured)
			for _, pair := range []struct {
				label string
				src   []byte
			}{
				{name + "_checked.c", checked},
				{name + "_unchecked.c", unchecked},
			} {
				if n := bytes.Count(pair.src, []byte(cOldRet)); n != 1 {
					t.Fatalf("%s: found %d occurrences of %q, want 1", pair.label, n, cOldRet)
				}
			}
			checked = bytes.Replace(checked, []byte(cOldRet), []byte(cNewRet), 1)
			unchecked = bytes.Replace(unchecked, []byte(cOldRet), []byte(cNewRet), 1)

			// Verify that different words with the same hash and same length
			// actually hit bytes_equal's return-false path.
			const eqRet0 = "            return 0;\n"
			const retNull = "    return NULL;\n"
			if bytes.Count(unchecked, []byte(eqRet0)) != 1 || bytes.Count(unchecked, []byte(retNull)) != 1 {
				t.Fatalf("%s_unchecked.c: expected markers not found", name)
			}
			probe := bytes.Replace(unchecked, []byte("static uint8_t *arena_region = NULL;\n"),
				[]byte("static uint8_t *arena_region = NULL;\nstatic int64_t bytes_eq_false = 0;\n"), 1)
			probe = bytes.Replace(probe, []byte(eqRet0), []byte("            bytes_eq_false++;\n            return 0;\n"), 1)
			probe = bytes.Replace(probe, []byte(retNull), []byte("    if (bytes_eq_false == 0) _Exit(5);\n"+retNull), 1)
			probeSum := runCChecksum(t, dir, name+"_probe", probe, measured)

			checkedSum := runCChecksum(t, dir, name+"_checked_8bit", checked, measured)
			uncheckedSum := runCChecksum(t, dir, name+"_unchecked_8bit", unchecked, measured)
			if checkedSum != uncheckedSum || checkedSum != probeSum {
				t.Fatalf("%s: checked=%s unchecked=%s probe=%s", name, checkedSum, uncheckedSum, probeSum)
			}
			sums[idx] = checkedSum

			// bytes_equal always returning true must change the checksum.
			alwaysTrue := bytes.Replace(unchecked, []byte(eqRet0), []byte("            return 1;\n"), 1)
			alwaysTrueSum := runCChecksum(t, dir, name+"_eq_true", alwaysTrue, measured)
			if alwaysTrueSum == uncheckedSum {
				t.Fatalf("%s: bytes_equal always true kept checksum %s", name, uncheckedSum)
			}

			if compilerBin != "" {
				raw, err := workloadFS.ReadFile("workloads/" + name + ".chi")
				if err != nil {
					t.Fatal(err)
				}
				chiSrc, err := patchSource(raw, false, count, warmup, measured)
				if err != nil {
					t.Fatal(err)
				}
				const chiOldRet = "    return h\n}"
				const chiNewRet = "    return h & 255\n}"
				if n := bytes.Count(chiSrc, []byte(chiOldRet)); n != 1 {
					t.Fatalf("%s.chi: found %d occurrences of %q, want 1", name, n, chiOldRet)
				}
				chiSrc = bytes.Replace(chiSrc, []byte(chiOldRet), []byte(chiNewRet), 1)
				chiPath := filepath.Join(dir, name+"_8bit.chi")
				chiBin := filepath.Join(dir, name+"_8bit_chi")
				if err := os.WriteFile(chiPath, chiSrc, 0o644); err != nil {
					t.Fatal(err)
				}
				if out, err := exec.Command(compilerBin, chidoliBuildArgs(chiPath, chiBin)...).CombinedOutput(); err != nil {
					t.Fatalf("build %s.chi: %v\n%s", name, err, out)
				}
				_, chiSum, _, err := runBinary(chiBin, measured)
				if err != nil {
					t.Fatal(err)
				}
				if chiSum != checkedSum {
					t.Fatalf("%s: chidoli=%s checked=%s", name, chiSum, checkedSum)
				}
			}
		})
	}
	if sums[0] != "" && sums[1] != "" && sums[0] != sums[1] {
		t.Fatalf("table_pool=%s != table_list=%s", sums[0], sums[1])
	}
}
