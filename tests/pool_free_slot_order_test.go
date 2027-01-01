package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestCompilerPoolFreeSlotOrder checks rule 10.10: insert takes the free slot
// that was freed most recently.
//
// Each slot starts at generation 1, each removal raises its generation by 1,
// and at generation 4,294,967,295 the slot is retired (after 4,294,967,294
// removals). In a pool of capacity 2, inserting two elements and removing both
// gives each of the two slots 1 removal (generation 2), leaving the second
// removed slot as the one freed most recently.
//
// Repeating insert and remove in a loop:
//   - 4,294,967,293 iterations give the slot freed last 1 + 4,294,967,293 =
//     4,294,967,294 removals in all (generation 4,294,967,295, retired), while
//     the other slot still has 1 removal (generation 2, free). One more insert
//     succeeds (rows.len == 1) and the next stops with R0506. Under a
//     freed-first order, removals are split across both slots and both inserts
//     succeed.
//   - 4,294,967,292 iterations (one removal less) give the slot freed last
//     1 + 4,294,967,292 = 4,294,967,293 removals in all (generation
//     4,294,967,294, still free), so both final inserts succeed (rows.len == 1,
//     then 2).
//
// Each program runs its loop over four billion times, so only the compiler
// runs it, and only when CHIDOLI_SANITIZE is "0": the nightly builds without a
// sanitizer set that, CI on a pull request sets nothing.
func TestCompilerPoolFreeSlotOrder(t *testing.T) {
	if os.Getenv("CHIDOLI_SANITIZE") != "0" {
		t.Skip("about 20 s of processor time; runs at night, or with CHIDOLI_SANITIZE=0")
	}

	runner := setupCLITest(t, implConfig{
		name: "compiler", kind: implCompiler,
		cmdDir: "../compiler/cmd/chidoli", binName: "chidoli",
	})
	runner.timeout = 5 * time.Minute // The usual minute is short on a busy machine.

	const (
		// Initial setup removes each of the two slots once (1 removal each).
		loopAtLimit = 4_294_967_293 // 1 + 4,294,967,293 = 4,294,967,294 removals (retired)
		loopOneLess = 4_294_967_292 // 1 + 4,294,967,292 = 4,294,967,293 removals (still free)
		stopLine    = 14
		stopColumn  = 14 // "        drop insert(mut p, 20)" -> "insert" at col 14
		programTmpl = "" +
			"fn main() {\n" +
			"    arena room(64) {\n" +
			"        var p: Pool[i64] = alloc_pool(mut room, 2)\n" +
			"        let a = insert(mut p, 1)\n" +
			"        let b = insert(mut p, 2)\n" +
			"        drop remove(mut p, a)\n" +
			"        drop remove(mut p, b)\n" +
			"        for i in 0..%d {\n" +
			"            let h = insert(mut p, i)\n" +
			"            drop remove(mut p, h)\n" +
			"        }\n" +
			"        drop insert(mut p, 10)\n" +
			"        print(p.rows.len)\n" +
			"        drop insert(mut p, 20)\n" +
			"        print(p.rows.len)\n" +
			"    }\n" +
			"}\n"
	)

	cases := []struct {
		name  string
		loops int64
		want  testHeader
	}{
		{
			name:  "rule_10_10/at_retire_limit_stops_r0506",
			loops: loopAtLimit,
			want: testHeader{
				kind:   expectStop,
				code:   "R0506",
				line:   stopLine,
				column: stopColumn,
				stdout: "1\n",
			},
		},
		{
			name:  "rule_10_10/one_below_retire_limit_ok",
			loops: loopOneLess,
			want: testHeader{
				kind:   expectRun,
				stdout: "1\n2\n",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			src := fmt.Sprintf(programTmpl, tc.loops)
			writeCLIFile(t, filepath.Join(dir, "a.chi"), src)

			buildRes := runner.execCmd(dir, runner.bin, "build", "a.chi", "-o", "app")
			if err := runner.checkBuildOK(buildRes, "build", "a.chi"); err != nil {
				t.Fatal(err)
			}

			runRes := runner.execCmd(dir, filepath.Join(dir, "app"))
			if err := runner.checkRuntime(runRes, "a.chi", tc.want); err != nil {
				t.Fatal(err)
			}
		})
	}
}
