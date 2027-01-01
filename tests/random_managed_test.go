package tests

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/interp"
)

// Random program generator and independent specification model for section 38
// (lists and slices as fields of a struct), exercising worlds with and without
// a pool, different field positions, append, clear, element writes, a list lent
// as a slice, insert and remove in the pool beside them, save and restore, and kept and discarded attempts (including mut Saves[World]).

type rmRNG uint64

func (r *rmRNG) next() uint64 {
	x := uint64(*r)
	x ^= x << 13
	x ^= x >> 7
	x ^= x << 17
	*r = rmRNG(x)
	return x
}

func (r *rmRNG) intn(n int) int {
	return int(r.next() % uint64(n))
}

type rmState struct {
	listA  []int64
	listB  []uint8
	sliceC []int32
	sliceD []uint8
	pool   []int64
	tag    int64
}

func (s rmState) clone() rmState {
	return rmState{
		listA:  append([]int64(nil), s.listA...),
		listB:  append([]uint8(nil), s.listB...),
		sliceC: append([]int32(nil), s.sliceC...),
		sliceD: append([]uint8(nil), s.sliceD...),
		pool:   append([]int64(nil), s.pool...),
		tag:    s.tag,
	}
}

func (s rmState) printTo(out *strings.Builder, hasPool bool) {
	sum := int64(0)
	for _, v := range s.listA {
		sum += v
	}
	fmt.Fprintf(out, "%d\n", sum)
	if hasPool {
		fmt.Fprintf(out, "%d\n", len(s.pool))
		for _, v := range s.pool {
			fmt.Fprintf(out, "%d\n", v)
		}
	}
	fmt.Fprintf(out, "%d\n", len(s.listA))
	for _, v := range s.listA {
		fmt.Fprintf(out, "%d\n", v)
	}
	fmt.Fprintf(out, "%d\n", len(s.listB))
	for _, v := range s.listB {
		fmt.Fprintf(out, "%d\n", v)
	}
	for _, v := range s.sliceC {
		fmt.Fprintf(out, "%d\n", v)
	}
	for _, v := range s.sliceD {
		fmt.Fprintf(out, "%d\n", v)
	}
	fmt.Fprintf(out, "%d\n", s.tag)
}

func genManagedStructProgram(seed uint64, idx int) (src, wantOut string) {
	rng := rmRNG(seed*0x9e3779b97f4a7c15 ^ uint64(idx+1)*0xbf58476d1ce4e5b9 | 1)
	hasPool := idx%2 == 0
	layout := idx / 2 % 4

	capA := 2 + rng.intn(3) // 2..4
	capB := 1 + rng.intn(3) // 1..3
	lenC := 1 + rng.intn(3) // 1..3
	lenD := rng.intn(3)     // 0..2

	st := rmState{
		sliceC: make([]int32, lenC),
		sliceD: make([]uint8, lenD),
		tag:    int64(10 + rng.intn(20)),
	}
	var saves [2]*rmState

	var b strings.Builder
	var want strings.Builder

	// Struct fields in varied positions (first, middle, last).
	type fieldSpec struct{ decl, init string }
	fListA := fieldSpec{"la: List[i64]", fmt.Sprintf("la: alloc_list(mut work, %d)", capA)}
	fListB := fieldSpec{"lb: List[u8]", fmt.Sprintf("lb: alloc_list(mut work, %d)", capB)}
	fSliceC := fieldSpec{"sc: []i32", fmt.Sprintf("sc: alloc_zeroed(mut work, %d)", lenC)}
	fSliceD := fieldSpec{"sd: []u8", fmt.Sprintf("sd: alloc_zeroed(mut work, %d)", lenD)}
	fTag := fieldSpec{"tag: i64", fmt.Sprintf("tag: %d", st.tag)}
	fPool := fieldSpec{"p: Pool[i64]", "p: alloc_pool(mut work, 2)"}

	var fields []fieldSpec
	switch layout {
	case 0:
		fields = []fieldSpec{fListA, fSliceC, fListB, fSliceD, fTag}
		if hasPool {
			fields = append([]fieldSpec{fPool}, fields...)
		}
	case 1:
		fields = []fieldSpec{fSliceC, fTag, fListA, fSliceD, fListB}
		if hasPool {
			fields = append(fields, fPool)
		}
	case 2:
		fields = []fieldSpec{fTag, fListB, fSliceD, fListA, fSliceC}
		if hasPool {
			fields = append(fields[:2], append([]fieldSpec{fPool}, fields[2:]...)...)
		}
	default:
		fields = []fieldSpec{fSliceD, fListA, fTag, fSliceC, fListB}
		if hasPool {
			fields = append(fields[:3], append([]fieldSpec{fPool}, fields[3:]...)...)
		}
	}

	b.WriteString("struct World {\n")
	for _, f := range fields {
		fmt.Fprintf(&b, "    %s\n", f.decl)
	}
	b.WriteString("}\n\n")

	ops := 7
	if hasPool {
		ops = 9
	}

	// Helper to emit a deterministic mutation step on `w` and mirror it on `s`.
	emitted := 0
	emitMut := func(buf *strings.Builder, indent string, s *rmState, op int) {
		emitted++
		switch op {
		case 6: // lend la as mut []i64
			d := int64(1 + rng.intn(9))
			fmt.Fprintf(buf, "%sbump(mut w.la, %d)\n", indent, d)
			for i := range s.listA {
				s.listA[i] += d
			}
		case 7: // insert into the pool
			if len(s.pool) < 2 {
				v := int64(400 + rng.intn(90))
				fmt.Fprintf(buf, "%slet h%d = insert(mut w.p, %d)\n", indent, emitted, v)
				s.pool = append(s.pool, v)
			}
		case 8: // remove from the pool; the last row moves into its place
			if n := len(s.pool); n > 0 {
				i := rng.intn(n)
				fmt.Fprintf(buf, "%slet h%d = handle_at(w.p, %d)\n%slet v%d = remove(mut w.p, h%d)\n", indent, emitted, i, indent, emitted, emitted)
				s.pool[i] = s.pool[n-1]
				s.pool = s.pool[:n-1]
			}
		case 0: // append to la
			if len(s.listA) < capA {
				v := int64(1 + rng.intn(90))
				fmt.Fprintf(buf, "%sappend(mut w.la, %d)\n", indent, v)
				s.listA = append(s.listA, v)
			}
		case 1: // append to lb
			if len(s.listB) < capB {
				v := uint8(1 + rng.intn(200))
				fmt.Fprintf(buf, "%sappend(mut w.lb, %d)\n", indent, v)
				s.listB = append(s.listB, v)
			}
		case 2: // overwrite element of la
			if len(s.listA) > 0 {
				i := rng.intn(len(s.listA))
				v := int64(100 + rng.intn(90))
				fmt.Fprintf(buf, "%sw.la[%d] = %d\n", indent, i, v)
				s.listA[i] = v
			}
		case 3: // clear la and append
			v := int64(200 + rng.intn(50))
			fmt.Fprintf(buf, "%sclear(mut w.la)\n%sappend(mut w.la, %d)\n", indent, indent, v)
			s.listA = []int64{v}
		case 4: // write sc and sd
			i := rng.intn(lenC)
			v := int32(1 + rng.intn(90))
			fmt.Fprintf(buf, "%sw.sc[%d] = %d\n", indent, i, v)
			s.sliceC[i] = v
			if n := len(s.listB); n > 0 {
				j := rng.intn(n)
				u := uint8(1 + rng.intn(200))
				fmt.Fprintf(buf, "%sw.lb[%d] = %d\n", indent, j, u)
				s.listB[j] = u
			}
			if lenD > 0 {
				j := rng.intn(lenD)
				u := uint8(1 + rng.intn(90))
				fmt.Fprintf(buf, "%sw.sd[%d] = %d\n", indent, j, u)
				s.sliceD[j] = u
			}
		default: // update tag and clear lb
			d := int64(1 + rng.intn(9))
			fmt.Fprintf(buf, "%sw.tag += %d\n%sclear(mut w.lb)\n", indent, d, indent)
			s.tag += d
			s.listB = nil
		}
	}

	// Emit attempt helper functions (one kept, one discarded).
	b.WriteString("fn sum(xs: ref []i64) -> i64 {\n    var s: i64 = 0\n    for i in 0..xs.len {\n        s += xs[i]\n    }\n    return s\n}\n\n")
	b.WriteString("fn bump(xs: mut []i64, d: i64) {\n    for i in 0..xs.len {\n        xs[i] += d\n    }\n}\n\n")
	b.WriteString("fn dump(w: ref World) {\n    print(sum(w.la))\n")
	if hasPool {
		b.WriteString("    print(w.p.rows.len)\n    for i in 0..w.p.rows.len {\n        print(w.p.rows[i])\n    }\n")
	}
	b.WriteString("    print(w.la.len)\n    for i in 0..w.la.len {\n        print(w.la[i])\n    }\n")
	b.WriteString("    print(w.lb.len)\n    for i in 0..w.lb.len {\n        print(w.lb[i])\n    }\n")
	b.WriteString("    for i in 0..w.sc.len {\n        print(w.sc[i])\n    }\n")
	b.WriteString("    for i in 0..w.sd.len {\n        print(w.sd[i])\n    }\n")
	b.WriteString("    print(w.tag)\n}\n\n")

	b.WriteString("fn try_step(w: mut World, keep: bool, v: i64) -> Result[i64, i64] {\n")
	b.WriteString("    if w.la.len > 0 {\n        w.la[0] = v\n    } else {\n        append(mut w.la, v)\n    }\n")
	b.WriteString("    w.sc[0] = i32(v)\n")
	b.WriteString("    w.tag += 1\n")
	if hasPool {
		b.WriteString("    if w.p.rows.len > 0 {\n        w.p.rows[0] = v\n    }\n")
	}
	b.WriteString("    if keep {\n        return Ok(w.tag)\n    }\n")
	b.WriteString("    clear(mut w.la)\n    append(mut w.la, v + 1)\n")
	if hasPool {
		b.WriteString("    if w.p.rows.len < 2 {\n        let h = insert(mut w.p, v)\n    }\n")
	}
	b.WriteString("    return Err(1)\n}\n\n")

	if hasPool {
		b.WriteString("fn try_save(s: mut Saves[World], w: ref World, slot: i64, keep: bool) -> Result[i64, i64] {\n")
		b.WriteString("    save(mut s, slot, w)\n")
		b.WriteString("    if keep {\n        return Ok(slot)\n    }\n")
		b.WriteString("    return Err(1)\n}\n\n")
	}

	b.WriteString("fn main() {\n")
	b.WriteString("    arena work(4096) {\n")
	b.WriteString("        var w = World{\n")
	for _, f := range fields {
		fmt.Fprintf(&b, "            %s,\n", f.init)
	}
	b.WriteString("        }\n")
	if hasPool {
		b.WriteString("        var saves: Saves[World] = alloc_saves(mut work, w, 2)\n")
	}
	b.WriteString("        arena att(4096) {\n")

	// Initial mutations so lists have elements.
	emitMut(&b, "            ", &st, 0)
	emitMut(&b, "            ", &st, 1)
	emitMut(&b, "            ", &st, 4)

	if hasPool {
		emitMut(&b, "            ", &st, 7)
		b.WriteString("            save(mut saves, 0, w)\n")
		c0 := st.clone()
		saves[0] = &c0
	}

	for step := range 8 {
		action := rng.intn(6)
		switch {
		case action < 3:
			emitMut(&b, "            ", &st, rng.intn(ops))
		case action == 3: // attempt on mut World (kept or discarded)
			keep := rng.intn(2) == 0
			v := int64(300 + step*7)
			fmt.Fprintf(&b, "            let r%d = attempt(mut att, try_step(mut w, %t, %d))\n", step, keep, v)
			if keep {
				if len(st.listA) > 0 {
					st.listA[0] = v
				} else {
					st.listA = append(st.listA, v)
				}
				st.sliceC[0] = int32(v)
				st.tag++
				if len(st.pool) > 0 {
					st.pool[0] = v
				}
			}
		case action == 4 && hasPool: // attempt on mut Saves[World]
			slot := rng.intn(2)
			keep := rng.intn(2) == 0
			fmt.Fprintf(&b, "            let rs%d = attempt(mut att, try_save(mut saves, w, %d, %t))\n", step, slot, keep)
			if keep {
				c := st.clone()
				saves[slot] = &c
			}
		case hasPool: // restore an existing save slot
			slot := rng.intn(2)
			if saves[slot] == nil {
				slot = 0
			}
			fmt.Fprintf(&b, "            restore(mut w, saves, %d)\n", slot)
			st = saves[slot].clone()
		default:
			emitMut(&b, "            ", &st, rng.intn(ops))
		}
		b.WriteString("            dump(w)\n")
		st.printTo(&want, hasPool)
	}

	b.WriteString("        }\n    }\n}\n")
	return b.String(), want.String()
}

// TestRandomManagedStructs generates deterministic random programs exercising
// section 38 (lists and slices as fields of a struct), verifies each against
// an independent specification model in the reference interpreter, and runs
// against the compiler once compiler/conformance.txt lists a section 38 test.
func TestRandomManagedStructs(t *testing.T) {
	cfg, err := parseRandomConfig()
	if err != nil {
		t.Fatal(err)
	}

	// Check whether the compiler lists a section 38 program (or CHIDOLI_ALL=1).
	var compilerRunner *testRunner
	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	required, err := loadCompilerConformanceList("../compiler/conformance.txt", allTests)
	if err != nil {
		t.Fatal(err)
	}
	if anySectionTestListed(allTests, required, suiteVersions, "38") || os.Getenv("CHIDOLI_ALL") == "1" {
		const cmdDir = "../compiler/cmd/chidoli"
		requireImplDir(t, "compiler", cmdDir)
		compilerRunner = &testRunner{kind: implCompiler, bin: buildImpl(t, cmdDir, "chidoli"), timeout: processTimeout, sanitize: cfg.sanitize}
	}

	// As many as TestRandomSavesBytes, since each needs the C compiler.
	count := savesBytesProgramCount(cfg.count)
	if cfg.hasOnly {
		count = max(count, cfg.only+1)
	}
	for i := range count {
		if cfg.hasOnly && i != cfg.only {
			continue
		}
		i := i
		t.Run(fmt.Sprintf("prog_%02d", i), func(t *testing.T) {
			t.Parallel()
			src, wantOut := genManagedStructProgram(cfg.seed, i)

			toks, err := interp.Lex([]byte(src))
			if err != nil {
				t.Fatalf("interp lex: %v\n%s", err, src)
			}
			prog, err := interp.Parse(toks)
			if err != nil {
				t.Fatalf("interp parse: %v\n%s", err, src)
			}
			cp, err := interp.Check(prog)
			if err != nil {
				t.Fatalf("interp check: %v\n%s", err, src)
			}
			var out bytes.Buffer
			stop := interp.Run(cp, interp.RunOptions{
				VirtualClock: true,
				WriteLine: func(b []byte) error {
					out.Write(b)
					return nil
				},
			})
			if stop != nil {
				t.Fatalf("interp stop %s at %d:%d: %s\n%s", stop.Code, stop.Pos.Line, stop.Pos.Col, stop.Msg, src)
			}
			if out.String() != wantOut {
				t.Fatalf("interp stdout mismatch:\n%s\nprogram:\n%s", diffOutput(wantOut, out.String()), src)
			}

			if compilerRunner != nil {
				dir := t.TempDir()
				writeCLIFile(t, filepath.Join(dir, "prog.chi"), src)
				res := compilerRunner.execCmd(dir, compilerRunner.bin, "run", "prog.chi")
				if err := compilerRunner.checkExecOK(res, 0, "compiler run", nil); err != nil {
					t.Fatalf("%v\n%s", err, src)
				}
				if res.stdout != wantOut {
					t.Fatalf("compiler stdout mismatch:\n%s\nprogram:\n%s", diffOutput(wantOut, res.stdout), src)
				}
			}
		})
	}
}
