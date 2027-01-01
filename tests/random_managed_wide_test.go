package tests

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Wide random differential generator for section 38 (managed structs).
// Programs run in both the compiler and the interpreter and must agree on
// stdout, exit code, and every stop's code and line. Exact-size and
// one-byte-short arenas for saves (38.5, 32.3) and attempts (38.6, 34.3)
// also record the expected outcome so a wrong size formula fails even if
// both implementations share it.

type rmwCovKind int

const (
	rmwCovElemI64 rmwCovKind = iota
	rmwCovElemU8
	rmwCovElemBool
	rmwCovElemF64
	rmwCovElemPad
	rmwCovElemArr
	rmwCovElemOpt
	rmwCovElemLane
	rmwCovPools0
	rmwCovPools1
	rmwCovPools2
	rmwCovGenericBox
	rmwCovAllocFilled
	rmwCovAllocZeroed
	rmwCovListCap0
	rmwCovTwoArenas
	rmwCovLoopOps
	rmwCovDeferMut
	rmwCovMutTwoLevels
	rmwCovSaveShorter
	rmwCovSaveLonger
	rmwCovSaveEqual
	rmwCovRestoreInAttempt
	rmwCovNestedAttempt
	rmwCovAttemptKeep
	rmwCovAttemptErr
	rmwCovAttemptStopOOB
	rmwCovAttemptStopFull
	rmwCovAttemptStopOvf
	rmwCovAttemptStopDiv0
	rmwCovSavesExact
	rmwCovSavesShort
	rmwCovAttemptExact
	rmwCovAttemptShort
	rmwCovUncaughtEndStop
	rmwCovCount
)

var rmwCovNames = [rmwCovCount]string{
	"elem_i64", "elem_u8", "elem_bool", "elem_f64",
	"elem_pad", "elem_arr", "elem_opt", "elem_lane",
	"pools_0", "pools_1", "pools_2", "generic_box",
	"alloc_filled", "alloc_zeroed", "list_cap0", "two_arenas",
	"loop_ops", "defer_mut", "mut_two_levels",
	"save_shorter", "save_longer", "save_equal",
	"restore_in_attempt", "nested_attempt",
	"attempt_keep", "attempt_err",
	"attempt_stop_oob", "attempt_stop_full", "attempt_stop_ovf", "attempt_stop_div0",
	"saves_exact", "saves_short", "attempt_exact", "attempt_short",
	"uncaught_end_stop",
}

type rmwElemSpec struct {
	name      string
	size      int
	align     int
	cov       rmwCovKind
	lit       func(k int) string
	printElem func(expr string) string
}

// Element types for list and slice fields (5.5, 28.1, 38.1).
var rmwElems = []rmwElemSpec{
	{
		name: "i64", size: 8, align: 8, cov: rmwCovElemI64,
		lit:       func(k int) string { return fmt.Sprintf("%d", 10+k) },
		printElem: func(e string) string { return fmt.Sprintf("        print(%s)\n", e) },
	},
	{
		name: "u8", size: 1, align: 1, cov: rmwCovElemU8,
		lit:       func(k int) string { return fmt.Sprintf("%d", 1+(k*7)%200) },
		printElem: func(e string) string { return fmt.Sprintf("        print(%s)\n", e) },
	},
	{
		name: "bool", size: 1, align: 1, cov: rmwCovElemBool,
		lit:       func(k int) string { return fmt.Sprintf("%t", k%2 == 0) },
		printElem: func(e string) string { return fmt.Sprintf("        print(%s)\n", e) },
	},
	{
		name: "f64", size: 8, align: 8, cov: rmwCovElemF64,
		lit:       func(k int) string { return fmt.Sprintf("%d.5", k-3) },
		printElem: func(e string) string { return fmt.Sprintf("        print(%s)\n", e) },
	},
	{
		// struct Pad { tag: u8, val: i64 } has 7 bytes of padding -> size 16, align 8 (5.5).
		name: "Pad", size: 16, align: 8, cov: rmwCovElemPad,
		lit: func(k int) string { return fmt.Sprintf("Pad{tag: %d, val: %d}", 1+k%50, 100+k) },
		printElem: func(e string) string {
			return fmt.Sprintf("        print(%s.tag)\n        print(%s.val)\n", e, e)
		},
	},
	{
		// [3]u8 has size 3, align 1 (5.5), exercising 8-byte rounding (38.5, 38.6).
		name: "[3]u8", size: 3, align: 1, cov: rmwCovElemArr,
		lit: func(k int) string { return fmt.Sprintf("[%d, %d, %d]", 1+k%40, 2+k%40, 3+k%40) },
		printElem: func(e string) string {
			return fmt.Sprintf("        print(%s[0])\n        print(%s[1])\n        print(%s[2])\n", e, e, e)
		},
	},
	{
		// Option[i64] has tag (4) + pad (4) + payload (8) = size 16, align 8 (5.5).
		name: "Option[i64]", size: 16, align: 8, cov: rmwCovElemOpt,
		lit: func(k int) string {
			if k%3 == 0 {
				return "None"
			}
			return fmt.Sprintf("Some(%d)", 20+k)
		},
		printElem: func(e string) string {
			return fmt.Sprintf("        match %s {\n            Some(v) {\n                print(v)\n            }\n            None {\n                print(-1)\n            }\n        }\n", e)
		},
	},
	{
		// f64x4 lane type from section 28: size 32, align 8 (28.1).
		name: "f64x4", size: 32, align: 8, cov: rmwCovElemLane,
		lit: func(k int) string { return fmt.Sprintf("filled(%d.5)", k+1) },
		printElem: func(e string) string {
			return fmt.Sprintf("        print(%s[0])\n        print(%s[1])\n        print(%s[2])\n        print(%s[3])\n", e, e, e, e)
		},
	},
}

type rmwProgram struct {
	src          string
	wantStopCode string // "" means exit 0; otherwise expected uncaught stop code
	wantStopLine int    // 1-based line of expected uncaught stop when wantStopCode != ""
	cov          [rmwCovCount]int
}

// rmwSanitizeIndex chooses 7 indices per defaultRandomCount to run under both
// UBSan and ASan when CHIDOLI_SANITIZE is unset or 0.
func rmwSanitizeIndex(idx int) bool {
	switch idx % defaultRandomCount {
	case 0, 1, 2, 3, 5, 8, 13:
		return true
	}
	return false
}

func rmwRoundUp8(n int) int { return (n + 7) &^ 7 }

type rmwConfig struct {
	rng          rmRNG
	numPools     int
	elemA, elemB rmwElemSpec
	capA, capB   int
	lenB, lenC   int
	capP0, capP1 int
	sbFilled     bool
	useGeneric   bool
	saveCmp      int // 0=shorter, 1=longer, 2=equal
	stopKind     int // 0=OOB, 1=full, 2=overflow, 3=div0
	shortSaves   bool
	shortAttempt bool
	uncaughtEnd  bool
	placeBytes   int
	savesPlaces  int
}

// computePlaceBytes computes one Saves[World] place (38.5, 32.3) and attempt
// room for mut World (38.6, 34.3) from field sizes, capacities and 8-byte rounding.
func (c *rmwConfig) computePlaceBytes() int {
	// World fields (all align 8): p0 (40)?, p1 (40)?, la (24), lb (24), sb (16), sc (16), tag (8).
	worldSize := c.numPools*40 + 24 + 24 + 16 + 16 + 8
	place := rmwRoundUp8(worldSize)
	if c.numPools >= 1 {
		place += rmwRoundUp8(c.capP0*12) + rmwRoundUp8(c.capP0*8) // Pool[i64] (20.4, 32.3)
	}
	if c.numPools >= 2 {
		place += rmwRoundUp8(c.capP1*12) + rmwRoundUp8(c.capP1*1) // Pool[u8] (20.4, 32.3)
	}
	place += rmwRoundUp8(c.capA * 8)            // la: List[i64] by capacity (38.5)
	place += rmwRoundUp8(c.capB * c.elemA.size) // lb: List[elemA] by capacity (38.5)
	place += rmwRoundUp8(c.lenB * c.elemB.size) // sb: []elemB by length (38.5)
	place += rmwRoundUp8(c.lenC * 8)            // sc: []i64 by length (38.5)
	return place
}

func makeRMWConfig(seed uint64, idx int) rmwConfig {
	u := uint64(idx)
	rng := rmRNG(seed*0x9e3779b97f4a7c15 ^ (u+1)*0xbf58476d1ce4e5b9 | 1)
	nElems := uint64(len(rmwElems))
	c := rmwConfig{
		rng:         rng,
		numPools:    int(u % 3),
		elemA:       rmwElems[u%nElems],
		elemB:       rmwElems[(u/nElems+u+3)%nElems],
		capA:        3 + rng.intn(3), // 3..5
		capB:        2 + rng.intn(2), // 2..3
		lenB:        1 + rng.intn(3), // 1..3
		lenC:        2 + rng.intn(2), // 2..3
		capP0:       2,
		capP1:       2,
		sbFilled:    u%2 == 0,
		useGeneric:  u%2 == 1,
		saveCmp:     int((u / 3) % 3),
		stopKind:    int((u / 2) % 4),
		savesPlaces: 2,
	}
	if u%5 == 0 {
		c.capB = 0 // alloc_list with capacity 0 (38.2)
	}
	if u%7 == 0 {
		c.lenB = 0 // slice field of length 0 (38.5)
	}
	switch u % 8 {
	case 1:
		if c.numPools >= 1 {
			c.shortSaves = true
		} else {
			c.shortAttempt = true
		}
	case 2:
		c.shortAttempt = true
	case 3:
		c.uncaughtEnd = true
	}
	c.placeBytes = c.computePlaceBytes()
	return c
}

func (c *rmwConfig) emitTypesAndHelpers(b *strings.Builder) {
	if c.elemA.name == "Pad" || c.elemB.name == "Pad" {
		b.WriteString("struct Pad {\n    tag: u8\n    val: i64\n}\n\n")
	}
	if c.useGeneric {
		// Generic managed struct (38.1, 38.2, 24).
		b.WriteString("struct Box[T] {\n    head: T\n    items: List[T]\n    buf: []T\n}\n\n")
		b.WriteString("fn box_push[T](b: mut Box[T], v: T) {\n    append(mut b.items, copy(v))\n    b.buf[0] = copy(v)\n}\n\n")
	}
	b.WriteString("struct World {\n")
	if c.numPools >= 1 {
		b.WriteString("    p0: Pool[i64]\n")
	}
	if c.numPools >= 2 {
		b.WriteString("    p1: Pool[u8]\n")
	}
	fmt.Fprintf(b, "    la: List[i64]\n    lb: List[%s]\n    sb: []%s\n    sc: []i64\n    tag: i64\n}\n\n",
		c.elemA.name, c.elemB.name)

	// dump prints lengths and every element of all fields.
	b.WriteString("fn dump(w: ref World) {\n")
	if c.numPools >= 1 {
		b.WriteString("    print(w.p0.rows.len)\n    for i in 0..w.p0.rows.len {\n        print(w.p0.rows[i])\n    }\n")
	}
	if c.numPools >= 2 {
		b.WriteString("    print(w.p1.rows.len)\n    for i in 0..w.p1.rows.len {\n        print(w.p1.rows[i])\n    }\n")
	}
	b.WriteString("    print(w.la.len)\n    for i in 0..w.la.len {\n        print(w.la[i])\n    }\n")
	b.WriteString("    print(w.lb.len)\n    for i in 0..w.lb.len {\n")
	b.WriteString(c.elemA.printElem("w.lb[i]"))
	b.WriteString("    }\n    print(w.sb.len)\n    for i in 0..w.sb.len {\n")
	b.WriteString(c.elemB.printElem("w.sb[i]"))
	b.WriteString("    }\n    print(w.sc.len)\n    for i in 0..w.sc.len {\n        print(w.sc[i])\n    }\n    print(w.tag)\n}\n\n")

	// Two-level mut calls and defer mutating a field (38.3, 9).
	fmt.Fprintf(b, "fn on_defer(w: mut World) {\n    w.tag += 3\n    w.sc[0] += 1\n    if w.la.len < %d {\n        append(mut w.la, w.tag)\n    }\n}\n\n", c.capA)
	fmt.Fprintf(b, "fn mut_inner(w: mut World, v: i64) {\n    if w.la.len < %d {\n        append(mut w.la, v)\n    } else {\n        w.la[0] = v\n    }\n    w.sc[1] = v\n}\n\n", c.capA)
	b.WriteString("fn mut_outer(w: mut World, v: i64) {\n    defer on_defer(mut w)\n    mut_inner(mut w, v)\n    w.tag += 1\n}\n\n")

	// Attempt target: kept (mode 0), Err (mode 1), or stop after mutating fields (mode 2).
	fmt.Fprintf(b, "fn try_mut(w: mut World, mode: i64, stop_kind: i64, v: i64) -> Result[i64, i64] {\n")
	fmt.Fprintf(b, "    if w.la.len < %d {\n        append(mut w.la, v)\n    } else {\n        w.la[0] = v\n    }\n", c.capA)
	if c.capB > 0 {
		fmt.Fprintf(b, "    if w.lb.len < %d {\n        append(mut w.lb, %s)\n    }\n", c.capB, c.elemA.lit(5))
	}
	if c.lenB > 0 {
		fmt.Fprintf(b, "    w.sb[0] = %s\n", c.elemB.lit(6))
	}
	b.WriteString("    w.sc[0] = v\n    w.tag += 2\n")
	if c.numPools >= 1 {
		b.WriteString("    if w.p0.rows.len < 2 {\n        let h = insert(mut w.p0, v)\n    }\n")
	}
	b.WriteString("    if mode == 0 {\n        return Ok(w.tag)\n    }\n")
	b.WriteString("    if mode == 1 {\n        return Err(w.tag)\n    }\n")
	b.WriteString("    if stop_kind == 0 {\n        let bad = w.la[w.la.len]\n        return Ok(bad)\n    }\n")
	fmt.Fprintf(b, "    if stop_kind == 1 {\n        for i in 0..%d {\n            append(mut w.la, v + i)\n        }\n        return Ok(w.la.len)\n    }\n", c.capA+1)
	b.WriteString("    if stop_kind == 2 {\n        var big: i64 = 9223372036854775807\n        big += 1\n        return Ok(big)\n    }\n")
	b.WriteString("    var z: i64 = 0\n    let q = w.tag / z\n    return Ok(q)\n}\n\n")

	// Nested attempt (34.4, 38.6).
	b.WriteString("fn try_nested(w: mut World, inner: mut Arena, keep_outer: bool, inner_mode: i64) -> Result[i64, i64] {\n")
	b.WriteString("    w.tag += 5\n    w.sc[0] += 2\n")
	b.WriteString("    let r = attempt(mut inner, try_mut(mut w, inner_mode, 0, 77))\n")
	b.WriteString("    if keep_outer {\n        return Ok(w.tag)\n    }\n    return Err(w.tag)\n}\n\n")

	if c.numPools >= 1 {
		b.WriteString("fn try_restore(w: mut World, saves: ref Saves[World], keep: bool) -> Result[i64, i64] {\n")
		b.WriteString("    w.tag += 9\n    restore(mut w, saves, 0)\n    w.tag += 1\n")
		b.WriteString("    if keep {\n        return Ok(w.tag)\n    }\n    return Err(w.tag)\n}\n\n")
	}
}

func emitLine(b *strings.Builder, line *int, s string) {
	b.WriteString(s)
	*line += strings.Count(s, "\n")
}

func genManagedWideProgram(seed uint64, idx int) rmwProgram {
	c := makeRMWConfig(seed, idx)
	var p rmwProgram
	p.cov[c.elemA.cov]++
	p.cov[c.elemB.cov]++
	p.cov[rmwCovPools0+rmwCovKind(c.numPools)]++
	p.cov[rmwCovTwoArenas]++
	if c.useGeneric {
		p.cov[rmwCovGenericBox]++
	}
	if c.capB == 0 {
		p.cov[rmwCovListCap0]++
	}
	if c.sbFilled {
		p.cov[rmwCovAllocFilled]++
		p.cov[rmwCovAllocZeroed]++ // sc uses alloc_zeroed when sb uses alloc_filled
	} else {
		p.cov[rmwCovAllocZeroed]++
		p.cov[rmwCovAllocFilled]++ // sc uses alloc_filled when sb uses alloc_zeroed
	}

	var b strings.Builder
	c.emitTypesAndHelpers(&b)
	line := 1 + strings.Count(b.String(), "\n")

	savesBytes := c.savesPlaces * c.placeBytes
	if c.shortSaves {
		savesBytes--
		p.cov[rmwCovSavesShort]++
	} else if c.numPools >= 1 {
		p.cov[rmwCovSavesExact]++
	}
	attBytes := c.placeBytes
	if c.shortAttempt {
		attBytes--
		p.cov[rmwCovAttemptShort]++
	} else {
		p.cov[rmwCovAttemptExact]++
	}
	outerAttBytes := c.placeBytes + 8 // mut World + mut Arena (34.3, 38.6)

	emitLine(&b, &line, "fn main() {\n")
	emitLine(&b, &line, "    arena a1(4096) {\n")
	emitLine(&b, &line, "        arena a2(4096) {\n")
	emitLine(&b, &line, "            var w = World{\n")
	if c.numPools >= 1 {
		emitLine(&b, &line, fmt.Sprintf("                p0: alloc_pool(mut a1, %d),\n", c.capP0))
	}
	if c.numPools >= 2 {
		emitLine(&b, &line, fmt.Sprintf("                p1: alloc_pool(mut a2, %d),\n", c.capP1))
	}
	emitLine(&b, &line, fmt.Sprintf("                la: alloc_list(mut a1, %d),\n", c.capA))
	emitLine(&b, &line, fmt.Sprintf("                lb: alloc_list(mut a1, %d),\n", c.capB))
	if c.sbFilled {
		emitLine(&b, &line, fmt.Sprintf("                sb: alloc_filled(mut a2, %d, %s),\n", c.lenB, c.elemB.lit(1)))
		emitLine(&b, &line, fmt.Sprintf("                sc: alloc_zeroed(mut a2, %d),\n", c.lenC))
	} else {
		emitLine(&b, &line, fmt.Sprintf("                sb: alloc_zeroed(mut a2, %d),\n", c.lenB))
		emitLine(&b, &line, fmt.Sprintf("                sc: alloc_filled(mut a2, %d, 7),\n", c.lenC))
	}
	emitLine(&b, &line, fmt.Sprintf("                tag: %d,\n            }\n", 1+c.rng.intn(9)))

	if c.useGeneric {
		emitLine(&b, &line, "            let seed: i64 = 12\n")
		emitLine(&b, &line, "            var box = Box{head: seed, items: alloc_list(mut a1, 2), buf: alloc_filled(mut a2, 2, seed)}\n")
		emitLine(&b, &line, "            box_push(mut box, 34)\n")
		emitLine(&b, &line, "            print(box.items.len)\n            print(box.items[0])\n            print(box.buf[0])\n")
	}

	// Initial writes while w.la is not full (so cap > len when saves/attempt run).
	emitLine(&b, &line, "            append(mut w.la, 11)\n")
	if c.capB > 0 {
		emitLine(&b, &line, fmt.Sprintf("            append(mut w.lb, %s)\n", c.elemA.lit(2)))
	}
	if c.numPools >= 1 {
		emitLine(&b, &line, "            let hp0 = insert(mut w.p0, 41)\n")
	}
	if c.numPools >= 2 {
		emitLine(&b, &line, "            let hp1 = insert(mut w.p1, 9)\n")
	}
	emitLine(&b, &line, "            dump(w)\n")

	// Two-level mut call + defer mutating fields.
	emitLine(&b, &line, "            mut_outer(mut w, 22)\n            dump(w)\n")
	p.cov[rmwCovMutTwoLevels]++
	p.cov[rmwCovDeferMut]++

	// Exact or one-byte-short arena for Saves[World] (38.5, 32.3).
	indent := "            "
	if c.numPools >= 1 {
		emitLine(&b, &line, fmt.Sprintf("%sarena sa(%d) {\n", indent, savesBytes))
		indent += "    "
		if c.shortSaves {
			p.wantStopCode = "R0503"
			p.wantStopLine = line
		}
		emitLine(&b, &line, fmt.Sprintf("%svar saves: Saves[World] = alloc_saves(mut sa, w, %d)\n", indent, c.savesPlaces))
		// Save twice into place 0 with shorter, longer, or equal list (38.5, 32.2).
		emitLine(&b, &line, fmt.Sprintf("%ssave(mut saves, 0, w)\n", indent))
		switch c.saveCmp {
		case 0:
			emitLine(&b, &line, fmt.Sprintf("%sclear(mut w.la)\n%sappend(mut w.la, 55)\n", indent, indent))
			if p.wantStopCode == "" {
				p.cov[rmwCovSaveShorter]++
			}
		case 1:
			emitLine(&b, &line, fmt.Sprintf("%sif w.la.len < %d {\n%s    append(mut w.la, 66)\n%s}\n", indent, c.capA, indent, indent))
			if p.wantStopCode == "" {
				p.cov[rmwCovSaveLonger]++
			}
		default:
			emitLine(&b, &line, fmt.Sprintf("%sw.la[0] = 77\n", indent))
			if p.wantStopCode == "" {
				p.cov[rmwCovSaveEqual]++
			}
		}
		emitLine(&b, &line, fmt.Sprintf("%ssave(mut saves, 0, w)\n%sclear(mut w.la)\n%srestore(mut w, saves, 0)\n%sdump(w)\n", indent, indent, indent, indent))
	}

	// Loop that appends, clears and restores (38.3, 38.5).
	if p.wantStopCode == "" {
		p.cov[rmwCovLoopOps]++
	}
	emitLine(&b, &line, fmt.Sprintf("%sfor i in 0..3 {\n%s    if w.la.len < %d {\n%s        append(mut w.la, 30 + i)\n%s    }\n%s    if i == 1 {\n%s        clear(mut w.la)\n%s    }\n",
		indent, indent, c.capA, indent, indent, indent, indent, indent))
	if c.numPools >= 1 {
		emitLine(&b, &line, fmt.Sprintf("%s    if i == 2 {\n%s        restore(mut w, saves, 0)\n%s    }\n", indent, indent, indent))
	}
	emitLine(&b, &line, fmt.Sprintf("%s    dump(w)\n%s}\n", indent, indent))

	// Exact or one-byte-short arena for attempts (38.6, 34.3).
	emitLine(&b, &line, fmt.Sprintf("%sarena att(%d) {\n", indent, attBytes))
	attInd := indent + "    "
	if c.shortAttempt && p.wantStopCode == "" {
		p.wantStopCode = "R0503"
		p.wantStopLine = line
	}
	emitLine(&b, &line, fmt.Sprintf("%slet r0 = attempt(mut att, try_mut(mut w, 0, 0, 81))\n%sdump(w)\n", attInd, attInd))
	emitLine(&b, &line, fmt.Sprintf("%slet r1 = attempt(mut att, try_mut(mut w, 1, 0, 82))\n%sdump(w)\n", attInd, attInd))
	emitLine(&b, &line, fmt.Sprintf("%slet r2 = attempt(mut att, try_mut(mut w, 2, %d, 83))\n%sdump(w)\n", attInd, c.stopKind, attInd))
	if p.wantStopCode == "" {
		p.cov[rmwCovAttemptKeep]++
		p.cov[rmwCovAttemptErr]++
		p.cov[rmwCovAttemptStopOOB+rmwCovKind(c.stopKind)]++
	}
	if c.numPools >= 1 {
		keepR := c.rng.intn(2) == 0
		emitLine(&b, &line, fmt.Sprintf("%slet r3 = attempt(mut att, try_restore(mut w, saves, %t))\n%sdump(w)\n", attInd, keepR, attInd))
		if p.wantStopCode == "" {
			p.cov[rmwCovRestoreInAttempt]++
		}
	}
	keepOuter := c.rng.intn(2) == 0
	innerMode := c.rng.intn(3)
	emitLine(&b, &line, fmt.Sprintf("%sarena outer_att(%d) {\n%s    let r4 = attempt(mut outer_att, try_nested(mut w, mut att, %t, %d))\n%s    dump(w)\n%s}\n%s}\n",
		attInd, outerAttBytes, attInd, keepOuter, innerMode, attInd, attInd, indent))
	if p.wantStopCode == "" {
		p.cov[rmwCovNestedAttempt]++
	}

	// Optional uncaught stop at the end of main.
	if c.uncaughtEnd && p.wantStopCode == "" {
		p.cov[rmwCovUncaughtEndStop]++
		if c.numPools >= 1 && c.rng.intn(2) == 0 {
			p.wantStopCode = "R0509"
			p.wantStopLine = line
			emitLine(&b, &line, fmt.Sprintf("%srestore(mut w, saves, 1)\n", indent))
		} else {
			p.wantStopCode = "R0201"
			p.wantStopLine = line
			emitLine(&b, &line, fmt.Sprintf("%sprint(w.la[w.la.len])\n", indent))
		}
	}

	if c.numPools >= 1 {
		emitLine(&b, &line, "            }\n")
	}
	emitLine(&b, &line, "        }\n    }\n}\n")
	p.src = b.String()
	return p
}

// checkRMWExpected verifies the program's exit code and final stop against the
// generator's expected outcome (especially exact vs short arena R0503).
func checkRMWExpected(impl string, res execResult, fn string, p rmwProgram) error {
	if p.wantStopCode == "" {
		if res.exitCode != 0 {
			return fmt.Errorf("%s: exit=%d, want 0; stderr=%q", impl, res.exitCode, res.stderr)
		}
		return nil
	}
	if res.exitCode != 101 {
		return fmt.Errorf("%s: exit=%d, want 101 (%s at line %d); stderr=%q",
			impl, res.exitCode, p.wantStopCode, p.wantStopLine, res.stderr)
	}
	lines := strings.Split(strings.TrimSuffix(res.stderr, "\n"), "\n")
	last := strings.TrimSuffix(lines[len(lines)-1], "\r")
	wantPrefix := fmt.Sprintf("stop[%s] %s:%d:", p.wantStopCode, fn, p.wantStopLine)
	if !strings.HasPrefix(last, wantPrefix) {
		return fmt.Errorf("%s: last stderr line %q does not start with %q", impl, last, wantPrefix)
	}
	return nil
}

// TestRandomManagedWideGenerator checks determinism and construct coverage of
// genManagedWideProgram without running the compiler.
func TestRandomManagedWideGenerator(t *testing.T) {
	t.Parallel()
	const sampleN = 96
	var tot [rmwCovCount]int
	var sanCov [rmwCovCount]int
	for i := range sampleN {
		p := genManagedWideProgram(1, i)
		if i < defaultRandomCount && rmwSanitizeIndex(i) {
			for k := rmwCovKind(0); k < rmwCovCount; k++ {
				sanCov[k] += p.cov[k]
			}
		}
		if i < 8 {
			p2 := genManagedWideProgram(1, i)
			if p.src != p2.src || p.wantStopCode != p2.wantStopCode || p.wantStopLine != p2.wantStopLine {
				t.Fatalf("non-deterministic program for seed=1 index=%d", i)
			}
		}
		for k := rmwCovKind(0); k < rmwCovCount; k++ {
			tot[k] += p.cov[k]
		}
	}
	p0 := genManagedWideProgram(1, 0)
	p1 := genManagedWideProgram(1, 1)
	p2 := genManagedWideProgram(2, 0)
	if p0.src == p1.src || p0.src == p2.src {
		t.Fatal("expected distinct managed wide programs for different indices/seeds")
	}
	if pMax := genManagedWideProgram(1, math.MaxInt); pMax.src == "" {
		t.Fatal("expected non-empty managed wide program for math.MaxInt")
	}
	for _, k := range []rmwCovKind{
		rmwCovPools0, rmwCovPools1, rmwCovPools2,
		rmwCovGenericBox, rmwCovSavesExact, rmwCovSavesShort,
		rmwCovAttemptExact, rmwCovAttemptShort, rmwCovUncaughtEndStop,
	} {
		if sanCov[k] == 0 {
			t.Errorf("default sanitizer sample never covered %s", rmwCovNames[k])
		}
	}
	var summary []string
	for k := rmwCovKind(0); k < rmwCovCount; k++ {
		summary = append(summary, fmt.Sprintf("%s=%d", rmwCovNames[k], tot[k]))
		if tot[k] < 2 {
			t.Errorf("managed wide generator covered %s only %d times in %d programs (want >= 2)",
				rmwCovNames[k], tot[k], sampleN)
		}
	}
	t.Logf("managed wide coverage over %d programs: %s", sampleN, strings.Join(summary, ", "))
}

// TestRandomManagedWide runs wide differential managed-struct programs through
// both the compiler and the interpreter, checking fmt --check, expected arena
// and stop outcomes, compiler-vs-interpreter agreement, and sanitizers on a subset.
func TestRandomManagedWide(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping random managed wide tests in -short mode")
	}
	cfg, err := parseRandomConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.count = savesBytesProgramCount(cfg.count)

	const (
		compilerDir = "../compiler/cmd/chidoli"
		interpDir   = "../interp/cmd/interp"
	)
	requireImplDir(t, "compiler", compilerDir)
	requireImplDir(t, "interpreter", interpDir)

	compBin := buildImpl(t, compilerDir, "chidoli")
	interpBin := buildImpl(t, interpDir, "interp")
	compRunner := testRunner{kind: implCompiler, bin: compBin, timeout: processTimeout, sanitize: cfg.sanitize}
	interpRunner := testRunner{kind: implInterp, bin: interpBin, timeout: processTimeout}
	ubsanRunner := testRunner{kind: implCompiler, bin: compBin, timeout: processTimeout, sanitize: sanitizeUBSan}
	asanRunner := testRunner{kind: implCompiler, bin: compBin, timeout: processTimeout, sanitize: sanitizeAddress}

	indices := []int{cfg.only}
	if !cfg.hasOnly {
		indices = make([]int, cfg.count)
		for i := range indices {
			indices[i] = i
		}
	}
	for _, idx := range indices {
		idx := idx
		t.Run(fmt.Sprintf("seed_%d/idx_%d", cfg.seed, idx), func(t *testing.T) {
			t.Parallel()
			p := genManagedWideProgram(cfg.seed, idx)
			fn := fmt.Sprintf("mw_%d.chi", idx)
			workDir := t.TempDir()
			writeCLIFile(t, filepath.Join(workDir, fn), p.src)
			repro := fmt.Sprintf("CC=%q CHIDOLI_SANITIZE=%q CHIDOLI_RANDOM_SEED=%d CHIDOLI_RANDOM_ONLY=%d go test -v -run %q ./tests/",
				os.Getenv("CC"), os.Getenv("CHIDOLI_SANITIZE"), cfg.seed, idx, t.Name())

			if err := checkFmtCheckClean(compRunner, workDir, fn, []byte(p.src)); err != nil {
				t.Fatalf("non-canonical layout\nreproduce: %s\n%v\nprogram:\n%s", repro, err, p.src)
			}

			exePath, err := compRunner.buildCompiledExe(workDir, fn)
			if err != nil {
				t.Fatalf("compiler build failed\nreproduce: %s\n%v\nprogram:\n%s", repro, err, p.src)
			}
			cRes := compRunner.runCompiledExe(workDir, exePath)
			iRes := interpRunner.execCmd(workDir, interpRunner.bin, fn, "--virtual-clock")
			if err := checkRMWExpected("compiler", cRes, fn, p); err != nil {
				t.Fatalf("compiler vs expected\nreproduce: %s\n%v\nprogram:\n%s", repro, err, p.src)
			}
			if err := checkRMWExpected("interp", iRes, fn, p); err != nil {
				t.Fatalf("interp vs expected\nreproduce: %s\n%v\nprogram:\n%s", repro, err, p.src)
			}
			if err := compareRandomRuns(cRes, iRes, map[string]string{fn: p.src}, fn); err != nil {
				t.Fatalf("compiler vs interp\nreproduce: %s\n%v", repro, err)
			}

			if cfg.sanitize == sanitizeNone && rmwSanitizeIndex(idx) {
				for _, sr := range []struct {
					name   string
					runner testRunner
				}{
					{"ubsan", ubsanRunner},
					{"asan", asanRunner},
				} {
					sDir := t.TempDir()
					writeCLIFile(t, filepath.Join(sDir, fn), p.src)
					sExe, err := sr.runner.buildCompiledExe(sDir, fn)
					if err != nil {
						t.Fatalf("%s build failed\nreproduce: %s\n%v\nprogram:\n%s", sr.name, repro, err, p.src)
					}
					sRes := sr.runner.runCompiledExe(sDir, sExe)
					if err := checkRMWExpected("compiler/"+sr.name, sRes, fn, p); err != nil {
						t.Fatalf("%s vs expected\nreproduce: %s\n%v\nprogram:\n%s", sr.name, repro, err, p.src)
					}
					if sRes.stdout != cRes.stdout || sRes.stderr != cRes.stderr {
						t.Fatalf("%s vs compiler mismatch (14.11)\nreproduce: %s\ncompiler stderr: %q\n%s stderr: %q",
							sr.name, repro, cRes.stderr, sr.name, sRes.stderr)
					}
				}
			}
		})
	}
}
