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
// Each slot starts at generation 1, each removal raises it by 1, and at
// 4,294,967,295 the slot is retired, so after 4,294,967,294 removals. Only then
// does a program show which slot was used.
//
// Of the three slots, the middle one is freed last and has 2 removals when the
// loop starts; the others have 1. So the loop, which inserts and removes,
// retires a slot after 4,294,967,292 iterations only if it uses the middle one
// each time: two more inserts work and the third stops with R0506. If it uses
// the lowest slot, the highest one or the one freed first, no slot is retired.
// One iteration less retires none, and all three inserts work.
//
// Each program runs its loop over four billion times, so only the compiler
// runs it, and only when CHIDOLI_SANITIZE is "0": the nightly workflow sets
// that for its builds without a sanitizer, CI on a pull request sets nothing.
func TestCompilerPoolFreeSlotOrder(t *testing.T) {
	if os.Getenv("CHIDOLI_SANITIZE") != "0" {
		t.Skip("about 20 s of processor time; runs in the nightly workflow, or with CHIDOLI_SANITIZE=0")
	}

	runner := setupCLITest(t, implConfig{
		name: "compiler", kind: implCompiler,
		cmdDir: "../compiler/cmd/chidoli", binName: "chidoli",
	})
	runner.timeout = 2 * time.Minute // The usual minute is short on a busy machine.

	const (
		loopAtLimit = 4_294_967_292 // With the 2 before the loop: 4,294,967,294 removals.
		loopOneLess = loopAtLimit - 1
		stopLine    = 20
		stopColumn  = 14 // The third insert after the loop.
		programTmpl = "" +
			"fn main() {\n" +
			"    arena room(64) {\n" +
			"        var p: Pool[i64] = alloc_pool(mut room, 3)\n" +
			"        let a = insert(mut p, 1)\n" +
			"        let b = insert(mut p, 2)\n" +
			"        let c = insert(mut p, 3)\n" +
			"        drop remove(mut p, b)\n" +
			"        let d = insert(mut p, 4)\n" +
			"        drop remove(mut p, a)\n" +
			"        drop remove(mut p, c)\n" +
			"        drop remove(mut p, d)\n" +
			"        for i in 0..%d {\n" +
			"            let h = insert(mut p, i)\n" +
			"            drop remove(mut p, h)\n" +
			"        }\n" +
			"        drop insert(mut p, 10)\n" +
			"        print(p.rows.len)\n" +
			"        drop insert(mut p, 20)\n" +
			"        print(p.rows.len)\n" +
			"        drop insert(mut p, 30)\n" +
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
				stdout: "1\n2\n",
			},
		},
		{
			name:  "rule_10_10/one_below_retire_limit_ok",
			loops: loopOneLess,
			want: testHeader{
				kind:   expectRun,
				stdout: "1\n2\n3\n",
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
