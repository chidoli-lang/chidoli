package tests

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

type splitMix64 struct{ state uint64 }

func newRNG(seed uint64, index int) *splitMix64 {
	s := seed*0x9e3779b97f4a7c15 ^ (uint64(index)+1)*0xbf58476d1ce4e5b9
	if s == 0 {
		s = 0x94d049bb133111eb
	}
	r := &splitMix64{state: s}
	r.next()
	return r
}

func (r *splitMix64) next() uint64 {
	r.state += 0x9e3779b97f4a7c15
	z := r.state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func (r *splitMix64) intn(n int) int         { return int(r.next() % uint64(n)) }
func (r *splitMix64) chance(num, d int) bool { return r.intn(d) < num }

type primInfo struct {
	name            string
	bits            int
	signed, isFloat bool
	minLit, maxLit  string
	safe, edge      []string
}

var (
	intPrims = []primInfo{
		{"i8", 8, true, false, "-128", "127", []string{"0", "1", "-1", "2", "-3", "7"}, []string{"-128", "127", "0", "1", "-1"}},
		{"i16", 16, true, false, "-32768", "32767", []string{"0", "1", "-1", "2", "-7", "13"}, []string{"-32768", "32767", "0", "1", "-1"}},
		{"i32", 32, true, false, "-2147483648", "2147483647", []string{"0", "1", "-1", "2", "-9", "42"}, []string{"-2147483648", "2147483647", "0", "1", "-1"}},
		{"i64", 64, true, false, "-9223372036854775808", "9223372036854775807", []string{"0", "1", "-1", "2", "-11", "100"}, []string{"-9223372036854775808", "9223372036854775807", "0", "1", "-1"}},
		{"u8", 8, false, false, "0", "255", []string{"0", "1", "2", "3", "5", "7"}, []string{"0", "1", "255", "128"}},
		{"u16", 16, false, false, "0", "65535", []string{"0", "1", "2", "4", "9", "15"}, []string{"0", "1", "65535", "32768"}},
		{"u32", 32, false, false, "0", "4294967295", []string{"0", "1", "2", "5", "11", "31"}, []string{"0", "1", "4294967295", "2147483648"}},
		{"u64", 64, false, false, "0", "18446744073709551615", []string{"0", "1", "2", "7", "17", "63"}, []string{"0", "1", "18446744073709551615", "9223372036854775808"}},
	}
	floatPrims = []primInfo{
		{"f32", 32, true, true, "-3.4e38", "3.4e38",
			[]string{"0.0", "-0.0", "1.0", "-1.0", "0.5", "-2.5", "1.0e-40"},
			[]string{"0.0", "-0.0", "1.0", "-1.0", "3.4e38", "-3.4e38", "1.0e-40", "(0.0 / 0.0)", "(1.0 / 0.0)", "(-1.0 / 0.0)"}},
		{"f64", 64, true, true, "-1.7e308", "1.7e308",
			[]string{"0.0", "-0.0", "1.0", "-1.0", "0.25", "-3.5", "1.0e-310"},
			[]string{"0.0", "-0.0", "1.0", "-1.0", "1.7e308", "-1.7e308", "1.0e-310", "(0.0 / 0.0)", "(1.0 / 0.0)", "(-1.0 / 0.0)"}},
	}
	boolPrim = primInfo{name: "bool", bits: 1, safe: []string{"true", "false"}, edge: []string{"true", "false"}}
	cmpOps   = []string{"==", "!=", "<", "<=", ">", ">="}
)

type covKind int

const (
	covUnionDecl covKind = iota
	covUnionPayload
	covUnionEmpty
	covOptionSome
	covOptionNone
	covResultOk
	covResultErr
	covResultOkOr
	covMatchUnion
	covMatchOption
	covMatchResult
	covMatchArmUsed
	covMatchArmIgnored
	covTryOption
	covTryResult
	covTryResultStmt
	covTryResultUser
	covDropCall
	covDropTry
	covDropResultTry
	covForcedDropResultTry
	covIsCall
	covIsPlace
	covIsNone
	covDeferFn
	covDeferBlock
	covDeferLoop
	covDeferMulti
	covDeferLateArg
	covDeferUserFn
	covFailAssert
	covRecFinite
	covRecOverflow
	covPoolScalar
	covPoolStructElem
	covPoolInsert
	covPoolGet
	covPoolSet
	covPoolRemove
	covPoolStale
	covPoolHandleLocal
	covPoolHandleArray
	covPoolHandleAt
	covPoolRowsIter
	covPoolRowsSlice
	covPoolStructDecl
	covPoolStructInit
	covPoolStructParen
	covPoolStopFull
	covPoolStopHandleAt
	covPoolStopRowsOOB
	covPoolStopNegCap
	covPoolStopNoFit
	covSoaStopNoFit
	covSoaStopBounds
	covSoaExactArena
	covSoaUnalignedExact
	covSoaUnalignedNoFit
	covLanesIntAndAssign
	covLanesIntOrAssign
	covLanesIntXorAssign
	covLanesCaughtLoadOOB
	covLanesCaughtStoreOOB
	covLanesCompLoadOOBBeforeAdd
	covLanesCompArgOvfBeforeStore
	covLanesCompTargetBeforeShift
	covLanesCompLeftShiftBeforeAdd
	covLanesCompInnerAddBeforeShiftIdx
	covLanesSelectUntakenOvf
	covLanesReduceVsScalar
	covCount
)

var covNames = [covCount]string{
	"union decl", "union payload value", "union empty value",
	"Option Some", "Option None", "Result Ok", "Result Err", "Result ok_or",
	"match union", "match Option", "match Result",
	"match arm payload used", "match arm payload ignored",
	"? on Option", "? on Result",
	"? statement on Result[E]", "let = f()? on user Result[T, E]",
	"random drop f()", "random drop f()?", "random drop f()? on Result[T, E]",
	"forced drop f()? on Result[T, E]",
	"random is on call", "random is on place", "random is None",
	"defer in function", "defer in nested block", "defer in loop",
	"multiple defers in one block", "defer with mutated arg", "defer user fn call",
	"failing assert", "deep finite recursion", "deep overflowing recursion",
	"pool of scalar", "pool of struct", "pool insert", "pool get", "pool set", "pool remove",
	"pool stale handle", "handle in local", "handle in array", "pool handle_at",
	"pool rows iteration", "pool rows as slice arg",
	"pool struct decl", "pool struct init", "pool struct paren init",
	"pool stop R0506 full", "pool stop R0201 handle_at", "pool stop R0201 rows",
	"pool stop R0501 alloc_pool", "pool stop R0503 alloc_pool",
	"soa stop R0503 alloc",
	"soa stop R0201 bounds",
	"soa exact arena",
	"soa unaligned prefix exact arena",
	"soa unaligned prefix no-fit arena",
	"lanes int &=",
	"lanes int |=",
	"lanes int ^=",
	"lanes caught load R0201",
	"lanes caught store R0201",
	"lanes competing load R0201 before + R0101",
	"lanes competing arg R0101 before store R0201",
	"lanes competing target R0201 before >> R0103",
	"lanes competing left >> R0103 before right + R0101",
	"lanes competing inner + R0101 before >> and index",
	"lanes select untaken overflow (36.1)",
	"lanes reductions vs scalar loop",
}

// genCoverage records constructs emitted by the structured generator so tests
// can check generator coverage directly rather than by scanning program text.
type genCoverage [covCount]int

type genStats struct {
	cov          genCoverage
	recFinWant   int64
	wantStopLine int
	wantStopCol  int
	structs      []genStruct
	unions       []genUnion
	gLen         int
}

func (c *genCoverage) add(o genCoverage) {
	for i := range c {
		c[i] += o[i]
	}
}

var byteLitPool = []string{
	"'0'", "'A'", "'z'", "' '", `'"'`, `'\''`, `'\\'`, `'\n'`, `'\t'`, `'('`, `'['`, `']'`, `'~'`,
}

// pickPrimLit picks a safe or edge literal for primitive type p.
func pickPrimLit(r *splitMix64, p primInfo, edge bool) string {
	return pickPrimLitFor(r, p, edge, false)
}

func pickPrimLitFor(r *splitMix64, p primInfo, edge, byteLits bool) string {
	if byteLits && p.name == "u8" && r.chance(1, 3) {
		return byteLitPool[r.intn(len(byteLitPool))]
	}
	if edge {
		return p.edge[r.intn(len(p.edge))]
	}
	return p.safe[r.intn(len(p.safe))]
}

// generateRandomProgram returns a deterministic, valid, terminating Chidoli
// program for the given seed and index. Half of the programs exercise v0.0.2
// constructs (strings, borrows, arenas, slices, lists); the rest keep the
// v0.0.1 full-construct skeleton and randomly structured programs.
func generateRandomProgram(seed uint64, index int) string {
	src, _ := generateRandomProgramWithStats(seed, index)
	return src
}

func generateRandomProgramWithStats(seed uint64, index int) (string, genStats) {
	r := newRNG(seed, index)
	if index%2 == 1 {
		return generateViewsProgram(r), genStats{}
	}
	if index%8 == 0 {
		return generateSkeletonProgramForVersion(r, true), genStats{}
	}
	return generateStructuredProgramWithStatsForVersion(r, true, index)
}

func emitHazardSnippet(buf *strings.Builder, r *splitMix64, pInt, aInt primInfo, arrName, ind, vn string, hazard int) {
	wf := func(f string, args ...any) { fmt.Fprintf(buf, f, args...) }
	switch hazard {
	case 1: // R0101 overflow
		wf("%svar %s: %s = %s\n", ind, vn, pInt.name, pInt.maxLit)
		switch r.intn(5) {
		case 0:
			wf("%s%s += 1\n", ind, vn)
		case 1:
			wf("%s%s = %s\n%sprint(%s - 1)\n", ind, vn, pInt.minLit, ind, vn)
		case 2:
			if pInt.signed {
				wf("%s%s = %s\n%sprint(-%s)\n", ind, vn, pInt.minLit, ind, vn)
			} else {
				wf("%s%s *= 2\n", ind, vn)
			}
		case 3:
			if pInt.signed {
				wf("%s%s = %s\n%slet %s_m: %s = -1\n%sprint(%s %s %s_m)\n",
					ind, vn, pInt.minLit, ind, vn, pInt.name, ind, vn, []string{"/", "%"}[r.intn(2)], vn)
			} else {
				wf("%s%s <<= 1\n", ind, vn)
			}
		default:
			wf("%sprint(%s << 1)\n", ind, vn)
		}
	case 2: // R0102 div/rem by 0
		wf("%slet %s: %s = 0\n%sprint(1 %s %s)\n", ind, vn, pInt.name, ind, []string{"/", "%"}[r.intn(2)], vn)
	case 3: // R0103 bad shift
		ops := []string{"%sprint(%s << %d)\n", "%sprint(%s >> %d)\n", "%sprint(wrapping_shl(%s, %d))\n"}
		wf("%slet %s: %s = 1\n"+ops[r.intn(3)], ind, vn, pInt.name, ind, vn, pInt.bits+r.intn(4))
	case 4: // R0104 bad conversion
		switch r.intn(4) {
		case 0:
			wf("%slet %s: f64 = 0.0 / 0.0\n%sprint(%s(%s))\n", ind, vn, ind, pInt.name, vn)
		case 1:
			wf("%slet %s: f32 = -1.0 / 0.0\n%sprint(%s(%s))\n", ind, vn, ind, aInt.name, vn)
		case 2:
			wf("%slet %s: f64 = 128.0\n%sprint(i8(%s))\n", ind, vn, ind, vn)
		default:
			wf("%slet %s: i64 = -5\n%sprint(u8(%s))\n", ind, vn, ind, vn)
		}
	case 5: // R0201 bounds
		if arrName == "" {
			wf("%slet %s: [2]i32 = [1, 2]\n", ind, vn)
			arrName = vn
		}
		switch r.intn(3) {
		case 0:
			wf("%slet %s_i: i64 = %s.len\n%sprint(%s[%s_i])\n", ind, vn, arrName, ind, arrName, vn)
		case 1:
			wf("%slet %s_i: i64 = -1\n%sprint(%s[%s_i])\n", ind, vn, ind, arrName, vn)
		default:
			wf("%slet %s_i: u64 = 18446744073709551615\n%sprint(%s[%s_i])\n", ind, vn, ind, arrName, vn)
		}
	}
}

// --- Kind 1: fixed skeleton covering every v0.0.1 construct ---

type progGen struct {
	rng                                *splitMix64
	buf                                strings.Builder
	hazard, gLen                       int
	pInt, aInt, eInt, sTyp, pFlt, aFlt primInfo
	byteLits                           bool
}

func generateSkeletonProgramForVersion(r *splitMix64, byteLits bool) string {
	pIdx := r.intn(len(intPrims))
	aIdx := (pIdx + 1 + r.intn(len(intPrims)-1)) % len(intPrims)
	fIdx := r.intn(2)
	g := &progGen{
		rng: r, gLen: 2 + r.intn(2),
		pInt: intPrims[pIdx], aInt: intPrims[aIdx], eInt: intPrims[r.intn(len(intPrims))],
		sTyp: intPrims[4+r.intn(4)], pFlt: floatPrims[fIdx], aFlt: floatPrims[1-fIdx],
		byteLits: byteLits,
	}
	if r.chance(27, 100) {
		g.hazard = 1 + r.intn(5)
	}
	g.emit()
	return g.buf.String()
}

func (g *progGen) wf(format string, args ...any) { fmt.Fprintf(&g.buf, format, args...) }

func (g *progGen) randIntExpr(p primInfo, v string, depth int) string {
	if depth <= 0 {
		if g.rng.chance(2, 3) {
			return v
		}
		return pickPrimLitFor(g.rng, p, g.rng.chance(1, 2), g.byteLits)
	}
	a, b := g.randIntExpr(p, v, depth-1), g.randIntExpr(p, v, depth-1)
	switch g.rng.intn(8) {
	case 0:
		return fmt.Sprintf("wrapping_add(%s, %s)", a, b)
	case 1:
		return fmt.Sprintf("wrapping_sub(%s, %s)", a, b)
	case 2:
		return fmt.Sprintf("wrapping_mul(%s, %s)", a, b)
	case 3:
		return fmt.Sprintf("wrapping_neg(%s)", a)
	case 4:
		return fmt.Sprintf("wrapping_shl(%s, %d)", a, g.rng.intn(p.bits))
	case 5:
		return fmt.Sprintf("(%s %s %s)", a, []string{"&", "|", "^"}[g.rng.intn(3)], b)
	case 6:
		return fmt.Sprintf("(~%s >> %d)", a, g.rng.intn(p.bits))
	default:
		return fmt.Sprintf("select(%s %s %s, %s, %s)", v, cmpOps[g.rng.intn(6)], pickPrimLitFor(g.rng, p, false, g.byteLits), a, b)
	}
}

func (g *progGen) randFloatExpr(p primInfo, v string, depth int) string {
	if depth <= 0 {
		if g.rng.chance(1, 2) {
			return v
		}
		return pickPrimLit(g.rng, p, true)
	}
	a, b := g.randFloatExpr(p, v, depth-1), g.randFloatExpr(p, v, depth-1)
	switch g.rng.intn(5) {
	case 0:
		if strings.HasPrefix(a, "-") {
			return fmt.Sprintf("(- %s)", a)
		}
		return fmt.Sprintf("(-%s)", a)
	case 1:
		return fmt.Sprintf("(%s + %s * %s)", a, b, pickPrimLit(g.rng, p, false))
	case 2:
		return fmt.Sprintf("(%s - %s / %s)", a, b, pickPrimLit(g.rng, p, true))
	case 3:
		return fmt.Sprintf("select(%s %s %s, %s, %s)", v, cmpOps[g.rng.intn(6)], pickPrimLit(g.rng, p, true), a, b)
	default:
		return fmt.Sprintf("(%s * %s)", a, b)
	}
}

func (g *progGen) emit() {
	gNumExpr := fmt.Sprintf("%s(g_base) + 1", g.pInt.name)
	if g.pInt.name == "i64" {
		gNumExpr = "g_base * 2 + 1"
	}
	g.wf(`struct Pair {
    a: %s
    b: %s
    ok: bool
}

struct Box {
    items: [g_len]%s
    tag: %s
}

let g_len: i64 = g_base + 1
let g_base: i64 = %d
let g_num: %s = %s
let g_flt: %s = %s
let g_arr: [g_len]%s = filled(%s)
let g_arr_c: [g_len]%s = copy(g_arr)
let g_pair: Pair = Pair{a: g_num, b: g_flt, ok: g_len > 1}

fn f0(p: Pair, k: %s) -> %s {
    let w: %s = %s
    if p.ok and p.a >= 0 {
        return wrapping_add(w, 1)
    } else if not p.ok or k != k {
        return wrapping_sub(w, 1)
    } else {
        return w
    }
}

fn f1(bx: Box, n: %s) -> Box {
    var out: Box = copy(bx)
    print(f0(g_pair, n))
    for idx in 0..out.items.len {
        out.items[idx] = wrapping_add(out.items[idx], %s)
    }
    return copy(out)
}

fn f2(x: %s, y: %s) {
    print(x)
    if y == 0 {
        return
    }
    print(y)
}

`,
		g.pInt.name, g.pFlt.name, g.eInt.name, g.aInt.name,
		g.gLen-1, g.pInt.name, gNumExpr, g.pFlt.name, pickPrimLit(g.rng, g.pFlt, true),
		g.eInt.name, pickPrimLitFor(g.rng, g.eInt, false, g.byteLits), g.eInt.name,
		g.aInt.name, g.pInt.name, g.pInt.name, g.randIntExpr(g.pInt, "p.a", 2),
		g.aInt.name, pickPrimLitFor(g.rng, g.eInt, false, g.byteLits), g.aFlt.name, g.sTyp.name)

	if g.byteLits {
		g.wf("let g_byte = %s\n\n", byteLitPool[g.rng.intn(len(byteLitPool))])
	}

	flag := pickPrimLit(g.rng, boolPrim, false)
	elems := make([]string, g.gLen)
	for i := range elems {
		elems[i] = pickPrimLitFor(g.rng, g.eInt, g.rng.chance(1, 2), g.byteLits)
	}
	matInit := "zeroed()"
	if g.rng.chance(1, 2) {
		matInit = fmt.Sprintf("filled(filled(%s))", pickPrimLitFor(g.rng, g.eInt, false, g.byteLits))
	}
	arithLine := "print(s1 + s2 * 2 + s1 / s2 + s1 % s2)"
	if g.pInt.signed {
		arithLine = "print(-s1 + s2 * 2 - s1 / s2 + s1 % s2)"
	}

	g.wf(`fn main() {
    var a: %s = %s
    var b: %s = %s
    var u: %s = %s
    var f: %s = %s
    var f2v: %s = %s
    var flg: bool = %s
    var pr: Pair = Pair{a: a, b: f, ok: flg}
    var arr: [g_len]%s = [%s]
    var bx: Box = Box{items: copy(g_arr_c), tag: b}
    var mat: [2][g_len]%s = %s
    let dl: i64
    if clock_ns() >= 0 and arr.len == g_len {
        dl = mat.len + mat[0].len
    } else {
        dl = 1
    }
    print(dl)
    print(a)
    print(b)
    print(u)
    print(f)
    print(f2v)
    print(flg)
    let r1: %s = %s
    let r2: %s = %s
    print(r1)
    print(r2)
    print(~a & %s | a ^ %s)
    print(f == r2 or f != f and f < r2 or f <= r2 and f > r2 or f >= r2)
    let sc1 = false and (a / 0 == 0)
    let sc2 = true or (arr[99] == 0)
    print(not flg and (sc1 or sc2))
    let s1: %s = a & 7
    let s2: %s = (a & 3) + 1
    %s
    let sh: %s = u & %d
    print(a >> sh)
    print((a & 3) << (sh & 1))
    print(wrapping_shl(a, sh))
`,
		g.pInt.name, pickPrimLitFor(g.rng, g.pInt, g.rng.chance(3, 5), g.byteLits),
		g.aInt.name, pickPrimLitFor(g.rng, g.aInt, g.rng.chance(3, 5), g.byteLits),
		g.sTyp.name, pickPrimLitFor(g.rng, g.sTyp, g.rng.chance(2, 5), g.byteLits),
		g.pFlt.name, pickPrimLit(g.rng, g.pFlt, true),
		g.aFlt.name, pickPrimLit(g.rng, g.aFlt, true),
		flag, g.eInt.name, strings.Join(elems, ", "), g.eInt.name, matInit,
		g.pInt.name, g.randIntExpr(g.pInt, "a", 2),
		g.pFlt.name, g.randFloatExpr(g.pFlt, "f", 2),
		pickPrimLitFor(g.rng, g.pInt, false, g.byteLits), pickPrimLitFor(g.rng, g.pInt, false, g.byteLits),
		g.pInt.name, g.pInt.name, arithLine, g.sTyp.name, g.pInt.bits-1)

	if g.hazard >= 1 && g.hazard <= 3 {
		emitHazardSnippet(&g.buf, g.rng, g.pInt, g.aInt, "arr", "    ", "hz", g.hazard)
	}

	sfLit := []string{"-0.5", "3.75", "0.9", "-0.9"}[g.rng.intn(4)]
	g.wf(`    print(%s(a))
    print(%s(u))
    print(%s(f))
    print(%s(f2v))
    let sm: %s = a & 15
    print(%s(sm))
    let sf: %s = %s
    print(%s(sf))
`,
		g.pFlt.name, g.aFlt.name, g.aFlt.name, g.pFlt.name,
		g.pInt.name, g.aInt.name, g.pFlt.name, sfLit, g.pInt.name)

	if g.hazard >= 4 {
		emitHazardSnippet(&g.buf, g.rng, g.pInt, g.aInt, "arr", "    ", "hz", g.hazard)
	}

	g.wf(`    a = a & 15
    a += 3
    a -= 1
    a *= 2
    a /= 2
    a %%= 5
    a &= 7
    a |= 2
    a ^= 1
    a <<= 1
    a >>= 1
    pr.a = a
    pr.b += 1.25
    arr[0] = %s & 7
    arr[1] = wrapping_add(arr[0], 1)
    mat[0][1] = arr[1]
    mat[1][0] = arr[0]
    bx.items[0] = arr[0]
    let sa: [g_len]%s = select(pr.ok, copy(arr), copy(g_arr))
    print(sa[0])
    print(pr.a)
    print(pr.b)
    for i1 in 0..arr.len {
        if i1 == 0 {
            continue
        }
        arr[i1] = wrapping_add(arr[i1], 1)
        if i1 >= 2 {
            break
        }
    }
    var c1: i64 = 0
    for c1 < 4 {
        c1 += 1
        if c1 == 2 {
            continue
        }
        print(c1)
        if c1 == 3 {
            break
        }
    }
    var c2: u8 = 0
    for {
        c2 += 1
        if c2 == 1 {
            continue
        }
        print(c2)
        if c2 >= 2 {
            break
        }
    }
    bx = f1(copy(bx), b)
    f2(f2v, u)
    assert(bx.items.len == g_len)
    print(bx.items[0])
    print(mat[1][0])
`, pickPrimLitFor(g.rng, g.eInt, false, g.byteLits), g.eInt.name)
	if g.byteLits {
		idxLit := []string{`'\t'`, `'\n'`}[g.rng.intn(2)]
		g.wf("    let btbl: [11]u8 = filled(g_byte)\n    print(btbl[%s])\n", idxLit)
	}
	g.wf("    print(clock_ns())\n}\n")
}

// --- Kind 2: randomly structured programs ---

const (
	precOr = iota + 1
	precAnd
	precNot
	precCmp
	precBitOr
	precBitXor
	precBitAnd
	precShift
	precAdd
	precMul
	precUnary
	precAtom
)

type (
	rVar struct {
		name    string
		typ     genType
		mutable bool
	}
	rFunc struct {
		name   string
		params []rVar
		hasRet bool
		retTyp genType
	}
	rExpr struct {
		code  string
		prec  int
		typed bool
	}
	placeCand struct {
		code string
		typ  genType
	}
)

type structGen struct {
	rng                    *splitMix64
	buf                    strings.Builder
	structs                []genStruct
	unions                 []genUnion
	globals                []rVar
	funcs                  []rFunc
	gLen, hazard, varSeq   int
	curFn                  int
	hasTagged              bool
	hasRecFin              bool
	hasPools               bool
	hasSoa                 bool
	soaStructIdx           int
	poolHazard             int
	poolScalarType         genType
	poolStructElemType     genType
	recFinShape            int
	recOvfShape            int
	failAssertInFn         bool
	hazDone, inLoop, inHdr bool
	cov                    genCoverage
	recFinWant             int64
	wantStopLine           int
	wantStopCol            int
	printHelpers           strings.Builder
	printHelperSeen        map[string][]string
	lanesConstDecls        strings.Builder
	lanesConstSeen         map[string]string
	byteLits               bool
	withExport             bool
	index                  int
	lanesElem2             string
	lanesMemElem           string
	lanesConstIdx          int
	maskConstIdx           int
	intStructOrd           int
	lanesShrAmt            int
	lanesStopMode          int
	lanesStopUseParam      bool
	lanesStopBadAmt        uint64
	lanesStopSlice         string
	rng37                  *splitMix64
	s37ErrTyp              genType
	s37ErrSeed2            int
	s37Loop1N              int
	s37Loop2N              int
}

func generateStructuredProgramWithStats(r *splitMix64) (string, genStats) {
	return generateStructuredProgramWithStatsForVersion(r, true, 0)
}

func generateStructuredProgramWithStatsForVersion(r *splitMix64, byteLits bool, index int) (string, genStats) {
	g := &structGen{rng: r, gLen: 2 + r.intn(2), soaStructIdx: -1, byteLits: byteLits, index: index}
	g.rng37 = &splitMix64{state: r.state ^ 0x3737c0de9a1b2c3d}
	if g.rng37.state == 0 {
		g.rng37.state = 0x94d049bb133111eb
	}
	otherElems := []string{"i32", "u32", "f64"}
	g.lanesElem2 = otherElems[(index/2)%len(otherElems)]
	allLanesElems := []string{"f32", "i32", "u32", "f64"}
	structOrd := index/2 - index/8
	if structOrd < 0 {
		structOrd = 0
	}
	i64ForArr := genType{kind: gkPrim, prim: intPrims[3]}
	s37ErrTypes := []genType{
		{kind: gkPrim, prim: intPrims[4]},                            // u8: size 1, align 1
		{kind: gkPrim, prim: intPrims[5]},                            // u16: size 2, align 2
		{kind: gkVec, vecLen: 3},                                     // Vec3: size 12, align 4
		{kind: gkPrim, prim: intPrims[3]},                            // i64: size 8, align 8
		{kind: gkArray, elem: &i64ForArr, arrLen: 2, arrLenStr: "2"}, // [2]i64: size 16, align 8, explicit-copy
	}
	g.s37ErrTyp = s37ErrTypes[structOrd%len(s37ErrTypes)]
	g.lanesMemElem = allLanesElems[structOrd%len(allLanesElems)]
	g.lanesConstIdx = structOrd % len(lanesTypes)
	g.maskConstIdx = structOrd % len(maskTypes)
	// The number of earlier structured programs whose lanesElem2 is an integer
	// type; the pattern repeats every period indices.
	period := 8 * len(otherElems)
	for k := 0; k < period && index > 0; k += 2 {
		if k%8 != 0 && (k/2)%len(otherElems) != 2 {
			g.intStructOrd += index / period
			if k < index%period {
				g.intStructOrd++
			}
		}
	}
	roll := r.intn(100)
	switch {
	case roll < 14:
		g.hazard = 1 + r.intn(5)
	case roll < 20:
		g.hazard = 6 // failing assert (R0301)
		g.failAssertInFn = r.chance(1, 2)
	case roll < 26:
		g.hazard = 7 // deep overflowing recursion (R0401)
	case roll < 42:
		g.hazard = 8 // pool runtime stop (R0506, R0201, R0501, R0503)
		g.poolHazard = r.intn(5)
	case roll < 48:
		g.hazard = 9 // column bounds check stop (R0201)
	}
	// With every seed these two stop in lanes, not by the hazard drawn above.
	if index == 6 || index == 14 {
		g.hazard = 0
	}
	g.hasRecFin = g.hazard != 7 && r.chance(1, 3)
	g.hasTagged = r.chance(3, 4)
	g.hasPools = g.hazard == 8 || r.chance(3, 5)
	g.hasSoa = g.hazard == 9 || r.chance(3, 5)
	g.withExport = r.chance(1, 2)
	if g.hazard == 0 && (g.lanesElem2 == "i32" || g.lanesElem2 == "u32") {
		switch {
		case index == 6:
			g.lanesStopMode = 1 // R0101 in one lane (guaranteed in default 20)
		case index == 14:
			g.lanesStopMode = 2 // R0103 for shift amount >= 32 (guaranteed in default 20)
		case (g.index/2)%8 == 1:
			g.lanesStopMode = 1 // R0101 in one lane
		case (g.index/2)%8 == 5:
			g.lanesStopMode = 2 // R0103 for shift amount >= 32
		}
	}
	g.buildDecls()
	g.emitTopLevel()
	return g.buf.String(), genStats{
		cov:          g.cov,
		recFinWant:   g.recFinWant,
		wantStopLine: g.wantStopLine,
		wantStopCol:  g.wantStopCol,
		structs:      g.structs,
		unions:       g.unions,
		gLen:         g.gLen,
	}
}

func (g *structGen) wf(f string, args ...any) { fmt.Fprintf(&g.buf, f, args...) }

// recordStopLine records the 1-based line and column of tok in line (rule 11.2)
// and appends line to g.buf.
func (g *structGen) recordStopLine(line, tok string) {
	col := strings.Index(line, tok)
	if col < 0 {
		panic(fmt.Sprintf("stop token %q not found in %q", tok, line))
	}
	g.wantStopLine = 1 + strings.Count(g.buf.String(), "\n")
	g.wantStopCol = col + 1
	g.buf.WriteString(line)
}

// recordStopFirstTok records the 1-based line and column of tok on the first
// line emitted by fn (rule 11.2).
func (g *structGen) recordStopFirstTok(tok string, fn func()) {
	lineNo := 1 + strings.Count(g.buf.String(), "\n")
	start := g.buf.Len()
	fn()
	emitted := g.buf.String()[start:]
	if nl := strings.IndexByte(emitted, '\n'); nl >= 0 {
		emitted = emitted[:nl]
	}
	col := strings.Index(emitted, tok)
	if col < 0 {
		panic(fmt.Sprintf("stop token %q not found in %q", tok, emitted))
	}
	g.wantStopLine = lineNo
	g.wantStopCol = col + 1
}

func (g *structGen) freshVar() string { g.varSeq++; return fmt.Sprintf("v%d", g.varSeq) }
func (g *structGen) typeName(t genType) string {
	return t.name(g.structs, g.unions...)
}
func (g *structGen) randIntType() genType {
	return genType{kind: gkPrim, prim: intPrims[g.rng.intn(8)]}
}
func (g *structGen) randUnsignedType() genType {
	return genType{kind: gkPrim, prim: intPrims[4+g.rng.intn(4)]}
}

func (g *structGen) randPrimType() genType {
	p := g.rng.intn(11)
	if p < 8 {
		return genType{kind: gkPrim, prim: intPrims[p]}
	}
	if p < 10 {
		return genType{kind: gkPrim, prim: floatPrims[p-8]}
	}
	return genType{kind: gkPrim, prim: boolPrim}
}

func (g *structGen) randVecType() genType {
	return genType{kind: gkVec, vecLen: 2 + g.rng.intn(3)}
}

func (g *structGen) randLanesType() genType {
	return genType{kind: gkLanes, lanesIdx: g.rng.intn(len(lanesTypes))}
}

func (g *structGen) randMaskType() genType {
	return genType{kind: gkMask, maskIdx: g.rng.intn(len(maskTypes))}
}

func lanesElemPrim(lt lanesTypeInfo) primInfo {
	switch lt.elem {
	case "f32":
		return floatPrims[0]
	case "f64":
		return floatPrims[1]
	case "i32":
		return intPrims[2]
	case "u32":
		return intPrims[6]
	}
	panic(fmt.Sprintf("unknown lane elem %q", lt.elem))
}

func (g *structGen) ensureLanesOrMaskConst(t genType) string {
	tName := g.typeName(t)
	if g.lanesConstSeen == nil {
		g.lanesConstSeen = make(map[string]string)
	}
	if cname, ok := g.lanesConstSeen[tName]; ok {
		return cname
	}
	cname := "g_lm_" + tName
	var fillLit string
	switch t.kind {
	case gkLanes:
		lt := lanesTypes[t.lanesIdx]
		var lits []string
		switch {
		case lt.isInt && lt.signed:
			lits = []string{"-7", "3", "19", "-42"}
		case lt.isInt:
			lits = []string{"3", "7", "19", "42"}
		default:
			lits = []string{"0.5", "-1.25", "2.5", "-3.75"}
		}
		fillLit = lits[g.rng.intn(len(lits))]
	case gkMask:
		fillLit = "true"
	default:
		unhandledKind("ensureLanesOrMaskConst", t.kind)
	}
	fmt.Fprintf(&g.lanesConstDecls, "let %s: %s = filled(%s)\n", cname, tName, fillLit)
	g.lanesConstSeen[tName] = cname
	return cname
}

func (g *structGen) randType(maxStruct, arrDepth int) genType {
	c := g.rng.intn(16)
	if c < 5 || (maxStruct == 0 && arrDepth == 0 && c >= 10) {
		return g.randPrimType()
	}
	if c < 7 {
		return g.randVecType()
	}
	if c < 9 {
		return g.randLanesType()
	}
	if c == 9 {
		return g.randMaskType()
	}
	if c < 13 && maxStruct > 0 {
		return genType{kind: gkStruct, structIdx: g.rng.intn(maxStruct)}
	}
	if arrDepth > 0 {
		if g.rng.chance(1, 3) {
			elem := g.randVecType()
			if maxStruct > 0 && g.rng.chance(1, 2) {
				elem = genType{kind: gkStruct, structIdx: g.rng.intn(maxStruct)}
			}
			n := 1 + g.rng.intn(3)
			nStr := fmt.Sprintf("%d", n)
			if n == g.gLen && g.rng.chance(1, 2) {
				nStr = "g_len"
			}
			return genType{kind: gkSoaArray, elem: &elem, arrLen: n, arrLenStr: nStr}
		}
		elem := g.randType(maxStruct, arrDepth-1)
		n := 1 + g.rng.intn(3)
		nStr := fmt.Sprintf("%d", n)
		if n == g.gLen && g.rng.chance(1, 2) {
			nStr = "g_len"
		}
		return genType{kind: gkArray, elem: &elem, arrLen: n, arrLenStr: nStr}
	}
	return g.randPrimType()
}

// randTaggedPayloadType picks a payload type for Option or Result.
// Column arrays are replaced by a primitive type because a column array has no
// literal (21.5), so Option[soa [N]T] and Result[soa [N]T, E] stay uncovered by
// the random generator.
func (g *structGen) randTaggedPayloadType() genType {
	t := g.randType(len(g.structs), 1)
	if t.kind == gkSoaArray {
		return g.randPrimType()
	}
	return t
}

func (g *structGen) randTaggedType() genType {
	switch g.rng.intn(3) {
	case 0:
		if len(g.unions) > 0 {
			return genType{kind: gkUnion, unionIdx: g.rng.intn(len(g.unions))}
		}
		fallthrough
	case 1:
		elem := g.randTaggedPayloadType()
		if len(g.unions) > 0 && g.rng.chance(1, 4) {
			elem = genType{kind: gkUnion, unionIdx: g.rng.intn(len(g.unions))}
		}
		return genType{kind: gkOption, elem: &elem}
	default:
		okT := g.randTaggedPayloadType()
		errT := g.randType(len(g.structs), 0)
		if len(g.unions) > 0 && g.rng.chance(2, 3) {
			errT = genType{kind: gkUnion, unionIdx: g.rng.intn(len(g.unions))}
		}
		return genType{kind: gkResult, elem: &okT, errTyp: &errT}
	}
}

func (g *structGen) randValueType(maxStruct, arrDepth int) genType {
	if g.hasTagged && g.rng.chance(7, 20) {
		return g.randTaggedType()
	}
	return g.randType(maxStruct, arrDepth)
}

func (g *structGen) buildDecls() {
	for i := 0; i < 1+g.rng.intn(3); i++ {
		fields := make([]genField, 1+g.rng.intn(3))
		for j := range fields {
			fields[j] = genField{fmt.Sprintf("f%d", j), g.randType(i, 1)}
		}
		g.structs = append(g.structs, genStruct{fmt.Sprintf("S%d", i), fields})
	}
	// Two programs of the default run always hold a struct in a struct (5.5, 12.11).
	if g.index%8 == 4 {
		n := len(g.structs)
		g.structs = append(g.structs, genStruct{fmt.Sprintf("S%d", n), []genField{
			{"f0", genType{kind: gkPrim, prim: intPrims[4]}},
			{"f1", genType{kind: gkStruct, structIdx: n - 1}},
		}})
	}
	if g.hasTagged {
		for i := 0; i < 1+g.rng.intn(2); i++ {
			// Rules 5.13, 12.11: include unions without any payload cases.
			if g.rng.chance(1, 3) {
				nEmpty := 2 + g.rng.intn(2)
				cases := make([]genCase, 0, nEmpty)
				for j := 0; j < nEmpty; j++ {
					cases = append(cases, genCase{name: fmt.Sprintf("C%d", j)})
				}
				g.unions = append(g.unions, genUnion{name: fmt.Sprintf("U%d", i), cases: cases})
				continue
			}
			nPay := 1 + g.rng.intn(2)
			emptyFirst := g.rng.chance(1, 2)
			cases := make([]genCase, 0, nPay+1)
			addEmpty := func() {
				cases = append(cases, genCase{name: fmt.Sprintf("C%d", len(cases))})
			}
			if emptyFirst {
				addEmpty()
			}
			for j := 0; j < nPay; j++ {
				pt := g.randType(len(g.structs), 1)
				if i > 0 && g.rng.chance(1, 4) {
					pt = genType{kind: gkUnion, unionIdx: g.rng.intn(i)}
				}
				cases = append(cases, genCase{name: fmt.Sprintf("C%d", len(cases)), hasPayload: true, payload: pt})
			}
			if !emptyFirst {
				addEmpty()
			}
			g.unions = append(g.unions, genUnion{name: fmt.Sprintf("U%d", i), cases: cases})
		}
	}
	if g.hasPools {
		g.poolScalarType = g.randPrimType()
		g.poolStructElemType = genType{kind: gkStruct, structIdx: g.rng.intn(len(g.structs))}
	}
	if g.hasSoa {
		baseStructs := len(g.structs)
		nFields := 1 + g.rng.intn(9)
		if g.rng.chance(1, 8) {
			nFields = 17 + g.rng.intn(8)
		}
		allowArr := g.rng.chance(1, 2)
		var noArrStructs []int
		for i := 0; i < baseStructs; i++ {
			if !(genType{kind: gkStruct, structIdx: i}).explicitCopy(g.structs) {
				noArrStructs = append(noArrStructs, i)
			}
		}
		fields := make([]genField, nFields)
		hasArr := false
		for j := 0; j < nFields; j++ {
			var ft genType
			switch g.rng.intn(8) {
			case 0, 1:
				ft = g.randPrimType()
			case 2:
				ft = g.randVecType()
			case 3:
				ft = g.randLanesType()
			case 4:
				ft = g.randMaskType()
			case 5, 6:
				if allowArr {
					ft = genType{kind: gkStruct, structIdx: g.rng.intn(baseStructs)}
				} else if len(noArrStructs) > 0 {
					ft = genType{kind: gkStruct, structIdx: noArrStructs[g.rng.intn(len(noArrStructs))]}
				} else {
					ft = g.randPrimType()
				}
			default:
				if allowArr {
					elem := g.randPrimType()
					switch g.rng.intn(4) {
					case 1:
						elem = g.randVecType()
					case 2:
						elem = g.randLanesType()
					case 3:
						elem = g.randMaskType()
					}
					n := 1 + g.rng.intn(3)
					nStr := fmt.Sprintf("%d", n)
					if n == g.gLen && g.rng.chance(1, 2) {
						nStr = "g_len"
					}
					ft = genType{kind: gkArray, elem: &elem, arrLen: n, arrLenStr: nStr}
					hasArr = true
				} else {
					ft = g.randPrimType()
				}
			}
			fields[j] = genField{fmt.Sprintf("f%d", j), ft}
		}
		if allowArr && !hasArr && nFields >= 2 {
			elem := g.randPrimType()
			fields[nFields-1].typ = genType{kind: gkArray, elem: &elem, arrLen: 2, arrLenStr: "2"}
		}
		g.soaStructIdx = len(g.structs)
		g.structs = append(g.structs, genStruct{"SoaElem", fields})
	}
	i64t := genType{kind: gkPrim, prim: intPrims[3]}
	g.globals = []rVar{{name: "g_len", typ: i64t}, {name: "g_base", typ: i64t}}
	for i := 0; i < 1+g.rng.intn(3); i++ {
		g.globals = append(g.globals, rVar{name: fmt.Sprintf("g%d", i), typ: g.randValueType(len(g.structs), 1)})
	}
	nFn := 1 + g.rng.intn(5)
	var sharedErr genType
	if g.hasTagged {
		nFn = 6
		if g.rng.chance(2, 3) {
			sharedErr = genType{kind: gkUnion, unionIdx: 0}
		} else {
			sharedErr = g.randType(len(g.structs), 0)
		}
	}
	for i := 0; i < nFn; i++ {
		params := make([]rVar, g.rng.intn(4))
		for j := range params {
			params[j] = rVar{name: fmt.Sprintf("p%d", j), typ: g.randValueType(len(g.structs), 1)}
		}
		fn := rFunc{name: fmt.Sprintf("fn%d", i), params: params}
		switch {
		case g.hasTagged && (i == 0 || i == 1):
			elem := g.randTaggedPayloadType()
			if g.rng.chance(1, 4) {
				elem = genType{kind: gkUnion, unionIdx: g.rng.intn(len(g.unions))}
			}
			fn.hasRet, fn.retTyp = true, genType{kind: gkOption, elem: &elem}
		case g.hasTagged && i == 2:
			errT := sharedErr
			fn.hasRet, fn.retTyp = true, genType{kind: gkResult, errTyp: &errT}
		case g.hasTagged && (i == 3 || i == 5):
			okT, errT := g.randTaggedPayloadType(), sharedErr
			fn.hasRet, fn.retTyp = true, genType{kind: gkResult, elem: &okT, errTyp: &errT}
		case g.hasTagged && i == 4:
			// Leave fn4 without a result type so defer and call statements can call it.
		case !g.hasTagged && i == 0 && g.rng.chance(1, 2):
			// Leave fn0 without a result type half the time.
		case g.rng.chance(3, 4):
			fn.hasRet, fn.retTyp = true, g.randValueType(len(g.structs), 1)
		}
		g.funcs = append(g.funcs, fn)
	}
	// Struct holding Result[E], explicit-copy Option[[2]i64], and plain Option[i64] for section 37.
	u8t := genType{kind: gkPrim, prim: intPrims[4]}
	s37Err := g.s37ErrTyp
	s37Arr2I64 := genType{kind: gkArray, elem: &i64t, arrLen: 2, arrLenStr: "2"}
	g.structs = append(g.structs, genStruct{
		name: "S37Box",
		fields: []genField{
			{name: "pad", typ: u8t},
			{name: "res", typ: genType{kind: gkResult, errTyp: &s37Err}},
			{name: "opt", typ: genType{kind: gkOption, elem: &s37Arr2I64}},
			{name: "num", typ: genType{kind: gkOption, elem: &i64t}},
			{name: "tag", typ: i64t},
		},
	})
}

func (g *structGen) constExpr(t genType) string {
	switch t.kind {
	case gkPrim:
		return pickPrimLitFor(g.rng, t.prim, false, g.byteLits)
	case gkVec:
		if g.rng.chance(1, 3) {
			return "zeroed()"
		}
		parts := make([]string, t.vecLen)
		for i := range parts {
			parts[i] = fmt.Sprintf("%s: %s", vecFieldNames[i], pickPrimLit(g.rng, floatPrims[0], false))
		}
		return fmt.Sprintf("Vec%d{%s}", t.vecLen, strings.Join(parts, ", "))
	case gkLanes:
		if g.rng.chance(1, 3) {
			return "zeroed()"
		}
		p := lanesElemPrim(lanesTypes[t.lanesIdx])
		return fmt.Sprintf("filled(%s)", pickPrimLit(g.rng, p, false))
	case gkMask:
		if g.rng.chance(1, 3) {
			return "zeroed()"
		}
		return fmt.Sprintf("filled(%s)", pickPrimLit(g.rng, boolPrim, false))
	case gkArray, gkSoaArray:
		if g.rng.chance(1, 2) {
			return "zeroed()"
		}
		return fmt.Sprintf("filled(%s)", g.constExpr(*t.elem))
	case gkStruct:
		if g.rng.chance(1, 3) {
			return "zeroed()"
		}
		st := g.structs[t.structIdx]
		parts := make([]string, len(st.fields))
		for i, f := range st.fields {
			parts[i] = fmt.Sprintf("%s: %s", f.name, g.constExpr(f.typ))
		}
		return fmt.Sprintf("%s{%s}", st.name, strings.Join(parts, ", "))
	case gkUnion:
		if g.rng.chance(1, 4) {
			return "zeroed()"
		}
		u := g.unions[t.unionIdx]
		c := u.cases[g.rng.intn(len(u.cases))]
		if c.hasPayload {
			g.cov[covUnionPayload]++
			return fmt.Sprintf("%s.%s(%s)", u.name, c.name, g.constExpr(c.payload))
		}
		g.cov[covUnionEmpty]++
		return fmt.Sprintf("%s.%s", u.name, c.name)
	case gkOption:
		if g.rng.chance(1, 2) {
			g.cov[covOptionNone]++
			return "None"
		}
		g.cov[covOptionSome]++
		return fmt.Sprintf("Some(%s)", g.constExpr(*t.elem))
	case gkResult:
		if t.isErrOnlyResult() {
			if g.rng.chance(1, 2) {
				g.cov[covResultOk]++
				return "Ok"
			}
			g.cov[covResultErr]++
			return fmt.Sprintf("Err(%s)", g.constExpr(*t.errTyp))
		}
		if g.rng.chance(1, 2) {
			g.cov[covResultOk]++
			return fmt.Sprintf("Ok(%s)", g.constExpr(*t.elem))
		}
		g.cov[covResultErr]++
		return fmt.Sprintf("Err(%s)", g.constExpr(*t.errTyp))
	}
	unhandledKind("constExpr", t.kind)
	return ""
}

func (g *structGen) emitTopLevel() {
	for _, st := range g.structs {
		g.wf("struct %s {\n", st.name)
		for _, f := range st.fields {
			g.wf("    %s: %s\n", f.name, g.typeName(f.typ))
		}
		g.wf("}\n\n")
	}
	if g.hasPools {
		g.emitPoolStructDecl()
	}
	for _, u := range g.unions {
		g.cov[covUnionDecl]++
		g.wf("union %s {\n", u.name)
		for _, c := range u.cases {
			if c.hasPayload {
				g.wf("    %s(%s)\n", c.name, g.typeName(c.payload))
			} else {
				g.wf("    %s\n", c.name)
			}
		}
		g.wf("}\n\n")
	}
	g.wf("let g_len: i64 = g_base + 1\nlet g_base: i64 = %d\n", g.gLen-1)
	constsInsertOff := g.buf.Len()
	for _, gv := range g.globals[2:] {
		g.wf("let %s: %s = %s\n", gv.name, g.typeName(gv.typ), g.constExpr(gv.typ))
	}
	if g.byteLits && g.rng.chance(1, 3) {
		g.wf("let g_byte = %s\n", byteLitPool[g.rng.intn(len(byteLitPool))])
	}
	g.wf("\n")
	if g.withExport {
		g.wf("export \"chi_start\"\n\n")
	}
	for i, fn := range g.funcs {
		g.curFn, g.varSeq, g.inLoop = i, 0, false
		ps := make([]string, len(fn.params))
		exportable := g.withExport && (!fn.hasRet || fn.retTyp.kind == gkPrim)
		for j, p := range fn.params {
			ps[j] = fmt.Sprintf("%s: %s", p.name, g.typeName(p.typ))
			if p.typ.kind != gkPrim {
				exportable = false
			}
		}
		ret := ""
		if fn.hasRet {
			ret = " -> " + g.typeName(fn.retTyp)
		}
		if exportable {
			g.wf("export \"chi_%s\" fn %s(%s)%s {\n", fn.name, fn.name, strings.Join(ps, ", "), ret)
		} else {
			g.wf("fn %s(%s)%s {\n", fn.name, strings.Join(ps, ", "), ret)
		}
		scope := append(append([]rVar{}, g.globals...), fn.params...)
		if g.hasTagged && i == 3 {
			g.wf("    print(%d)\n", 3730+g.rng37.intn(10))
		}
		if g.hasTagged && i == 5 && !g.funcs[3].retTyp.elem.isKept() {
			saved := g.rng
			g.rng = g.rng37
			g.emitDropResTry(scope, "    ", 3, true)
			g.wf("    print(%d)\n", 3750+g.rng37.intn(10))
			g.rng = saved
		}
		if g.hasTagged && fn.hasRet && (fn.retTyp.kind == gkOption || fn.retTyp.kind == gkResult) && i > 0 && !(i == 3 && g.index%4 == 2) {
			if g.rng.chance(1, 2) {
				g.wf("    defer print(%s)\n", g.genExpr(scope, g.randPrimType(), 1, false).code)
				g.cov[covDeferFn]++
			}
			scope = g.emitTryStmt(scope, "    ", fn.retTyp)
		}
		scope = g.emitBlockStmts(scope, 1, 2+g.rng.intn(4), fn.hasRet, fn.retTyp)
		if fn.hasRet {
			cov := g.cov
			retCode := g.genExpr(scope, fn.retTyp, 2, true).code
			if g.hasTagged && i == 3 && g.index%4 == 2 {
				g.cov = cov
				g.wf("    return Ok(zeroed())\n")
			} else {
				g.wf("    return %s\n", retCode)
			}
		}
		g.wf("}\n\n")
	}
	if g.hazard == 6 && g.failAssertInFn {
		g.emitFailAssertFn()
	}
	if g.hasRecFin {
		g.emitRecFinFns()
	}
	if g.hazard == 7 {
		g.emitRecOvfFns()
	}
	helpersStart := g.buf.Len()
	if g.hasPools {
		g.emitPoolHelpers()
	}
	g.emitVecHelper()
	g.emitSec37Helpers()
	g.emitLanesHelper("lanes_step", "f32", g.withExport)
	g.emitLanesHelper("lanes_step_"+g.lanesElem2, g.lanesElem2, false)
	g.emitLanesReduceHelper("f32")
	g.emitLanesReduceHelper(g.lanesElem2)
	g.emitLanesMemTryHelpers(g.lanesMemElem)
	g.emitLanesTryHelpers(g.lanesElem2)
	g.emitLanesIntExtrasHelpers(g.lanesElem2)
	if g.lanesStopMode != 0 {
		g.emitLanesStopHelper(g.lanesElem2, g.lanesStopMode)
	}
	if g.hasSoa {
		g.emitSoaHelpers()
	}
	g.curFn, g.varSeq, g.inLoop = len(g.funcs), 0, false
	g.wf("fn main() {\n")
	scope := append([]rVar{}, g.globals...)
	for i := 0; i < 3+g.rng.intn(2); i++ {
		t := g.randValueType(len(g.structs), 1)
		if i == 0 {
			t = g.randIntType()
		} else if i == 1 && g.hasTagged {
			t = genType{kind: gkUnion, unionIdx: 0}
		} else if i == 2 {
			t = g.randVecType()
		}
		vn := g.freshVar()
		g.wf("    var %s: %s = %s\n", vn, g.typeName(t), g.genExpr(scope, t, 1, true).code)
		scope = append(scope, rVar{vn, t, true})
	}
	nStmts := 4 + g.rng.intn(5)
	scope = g.emitBlockStmts(scope, 1, nStmts/2, false, genType{})
	g.emitVecMain(scope)
	g.emitSec37Main()
	if g.hasRecFin {
		g.emitRecFinCall()
	}
	if g.hasPools && g.hazard != 8 {
		g.emitPoolMain(scope)
	}
	if g.hasSoa && g.hazard != 9 {
		g.emitSoaMain(scope)
	}
	g.emitLanesMain()
	if g.byteLits && g.rng.chance(1, 3) {
		vn := g.freshVar()
		fillLit := byteLitPool[g.rng.intn(len(byteLitPool))]
		idxLit := []string{`'\t'`, `'\n'`}[g.rng.intn(2)]
		g.wf("    let %s: [11]u8 = filled(%s)\n    print(%s[%s])\n", vn, fillLit, vn, idxLit)
	}
	if g.hazard != 0 && !g.hazDone {
		g.hazDone = true
		switch {
		case g.hazard >= 1 && g.hazard <= 5:
			pInt, aInt := g.randIntType().prim, g.randIntType().prim
			emitHazardSnippet(&g.buf, g.rng, pInt, aInt, "", "    ", g.freshVar(), g.hazard)
		case g.hazard == 6:
			g.emitFailAssertMain(scope)
		case g.hazard == 7:
			g.emitRecOvfCall()
		case g.hazard == 8:
			g.emitPoolHazardMain(scope)
		case g.hazard == 9:
			g.emitSoaHazardMain(scope)
		}
	}
	scope = g.emitBlockStmts(scope, 1, nStmts-nStmts/2, false, genType{})
	if g.hasTagged {
		g.emitMatchStmt(scope, g.funcs[1].retTyp, g.genCall(scope, 1, 1).code, "    ", 1, false, genType{})
		g.emitMatchStmt(scope, g.funcs[2].retTyp, g.genCall(scope, 2, 1).code, "    ", 1, false, genType{})
		g.emitMatchStmt(scope, g.funcs[3].retTyp, g.genCall(scope, 3, 1).code, "    ", 1, false, genType{})
		g.emitMatchStmt(scope, g.funcs[5].retTyp, g.genCall(scope, 5, 1).code, "    ", 1, false, genType{})
		uT := genType{kind: gkUnion, unionIdx: 0}
		g.emitMatchStmt(scope, uT, g.genExpr(scope, uT, 1, false).code, "    ", 1, false, genType{})
	}
	for i, printed := len(scope)-1, 0; i >= len(g.globals) && printed < 3; i-- {
		if scope[i].typ.kind == gkPrim {
			g.wf("    print(%s)\n", scope[i].name)
			printed++
		}
	}
	g.wf("    print(clock_ns())\n")
	if g.lanesStopMode != 0 {
		if g.lanesStopMode == 2 && g.lanesStopUseParam {
			g.wf("    lanes_stop(%s, %d)\n", g.lanesStopSlice, g.lanesStopBadAmt)
		} else {
			g.wf("    lanes_stop(%s)\n", g.lanesStopSlice)
		}
	}
	g.wf("}\n")
	if g.printHelpers.Len() > 0 {
		h := g.printHelpers.String()
		all := g.buf.String()
		if g.wantStopLine > strings.Count(all[:helpersStart], "\n") {
			g.wantStopLine += strings.Count(h, "\n")
		}
		g.buf.Reset()
		g.buf.WriteString(all[:helpersStart])
		g.buf.WriteString(h)
		g.buf.WriteString(all[helpersStart:])
	}
	if g.lanesConstDecls.Len() > 0 {
		lc := g.lanesConstDecls.String()
		all := g.buf.String()
		if g.wantStopLine > strings.Count(all[:constsInsertOff], "\n") {
			g.wantStopLine += strings.Count(lc, "\n")
		}
		g.buf.Reset()
		g.buf.WriteString(all[:constsInsertOff])
		g.buf.WriteString(lc)
		g.buf.WriteString(all[constsInsertOff:])
	}
}

func wrapPrec(e rExpr, minPrec int) string {
	if e.prec < minPrec {
		return "(" + e.code + ")"
	}
	return e.code
}

// primLitExpr picks a literal for primitive type p as an rExpr, wrapping
// non-default primitive types in a conversion when requireTyped is true.
func primLitExpr(r *splitMix64, p primInfo, edge, requireTyped bool) rExpr {
	return primLitExprFor(r, p, edge, requireTyped, false)
}

func primLitExprFor(r *splitMix64, p primInfo, edge, requireTyped, byteLits bool) rExpr {
	lit := pickPrimLitFor(r, p, false, byteLits)
	if edge {
		lit = pickPrimLitFor(r, p, true, byteLits)
	}
	if strings.HasPrefix(lit, "'") {
		// Rule 31.2: a byte literal already has type u8; u8('a') is E4014.
		return rExpr{lit, precAtom, true}
	}
	isDefault := p.name == "bool" || p.name == "i64" || p.name == "f64"
	if requireTyped && !isDefault {
		if p.name == "f32" {
			if strings.HasPrefix(lit, "(") {
				return rExpr{"f32" + lit, precAtom, true}
			}
			return rExpr{fmt.Sprintf("f32(%s)", lit), precAtom, true}
		}
		inner := pickPrimLitFor(r, p, false, byteLits)
		if strings.HasPrefix(inner, "'") {
			return rExpr{inner, precAtom, true}
		}
		return rExpr{fmt.Sprintf("%s(%s)", p.name, inner), precAtom, true}
	}
	prec := precAtom
	if strings.HasPrefix(lit, "-") && !strings.HasPrefix(lit, "(") {
		prec = precUnary
	}
	return rExpr{lit, prec, isDefault}
}

func (g *structGen) collectPlaces(scope []rVar, mutableOnly bool, target *genType, maxDepth int) []placeCand {
	var out []placeCand
	var walk func(prefix string, t genType, depth int)
	walk = func(prefix string, t genType, depth int) {
		if target == nil || t.equal(*target) {
			out = append(out, placeCand{prefix, t})
		}
		if depth <= 0 {
			return
		}
		if t.kind == gkStruct {
			for _, f := range g.structs[t.structIdx].fields {
				walk(prefix+"."+f.name, f.typ, depth-1)
			}
		} else if t.kind == gkVec {
			f32 := genType{kind: gkPrim, prim: floatPrims[0]}
			for i := 0; i < t.vecLen; i++ {
				walk(prefix+"."+vecFieldNames[i], f32, depth-1)
			}
		} else if (t.kind == gkArray || t.kind == gkSoaArray) && t.arrLen > 0 {
			walk(fmt.Sprintf("%s[%s]", prefix, g.safeIndexExpr(scope, t.arrLen)), *t.elem, depth-1)
		}
	}
	for _, v := range scope {
		if !mutableOnly || v.mutable {
			walk(v.name, v.typ, maxDepth)
		}
	}
	return out
}

func (g *structGen) safeIndexExpr(scope []rVar, arrLen int) string {
	if arrLen == 1 || g.rng.chance(1, 2) {
		return fmt.Sprintf("%d", g.rng.intn(arrLen))
	}
	var intVars []rVar
	for _, v := range scope {
		if v.typ.isInt() {
			intVars = append(intVars, v)
		}
	}
	if len(intVars) == 0 {
		return fmt.Sprintf("%d", g.rng.intn(arrLen))
	}
	v := intVars[g.rng.intn(len(intVars))]
	if v.typ.isSignedInt() {
		return fmt.Sprintf("select(%s >= 0 and %s < %d, %s, %d)", v.name, v.name, arrLen, v.name, g.rng.intn(arrLen))
	}
	return fmt.Sprintf("select(%s < %d, %s, %d)", v.name, arrLen, v.name, g.rng.intn(arrLen))
}

func (g *structGen) matchingFuncs(t genType) []int {
	var ids []int
	for i := 0; i < g.curFn; i++ {
		if g.funcs[i].hasRet && g.funcs[i].retTyp.equal(t) {
			ids = append(ids, i)
		}
	}
	return ids
}

func (g *structGen) genCall(scope []rVar, fnIdx, depth int) rExpr {
	fn := g.funcs[fnIdx]
	args := make([]string, len(fn.params))
	for i, p := range fn.params {
		args[i] = g.genExpr(scope, p.typ, depth, true).code
	}
	return rExpr{fmt.Sprintf("%s(%s)", fn.name, strings.Join(args, ", ")), precAtom, true}
}

func (g *structGen) genPair(scope []rVar, t genType, depth int, hasExp bool) (rExpr, rExpr) {
	a, b := g.genExpr(scope, t, depth, hasExp), g.genExpr(scope, t, depth, hasExp)
	if !hasExp && !a.typed && !b.typed && t.kind == gkPrim {
		a = primLitExprFor(g.rng, t.prim, false, true, g.byteLits)
	}
	return a, b
}

func (g *structGen) genTyped(scope []rVar, t genType, depth int, hasExp bool) rExpr {
	a := g.genExpr(scope, t, depth, hasExp)
	if !hasExp && !a.typed && t.kind == gkPrim {
		return primLitExprFor(g.rng, t.prim, false, true, g.byteLits)
	}
	return a
}

func (g *structGen) genExpr(scope []rVar, t genType, depth int, hasExp bool) rExpr {
	if depth <= 0 {
		return g.genLeaf(scope, t, hasExp)
	}
	if fns := g.matchingFuncs(t); len(fns) > 0 && g.rng.chance(1, 6) {
		return g.genCall(scope, fns[g.rng.intn(len(fns))], depth-1)
	}
	if g.curFn > 0 && g.rng.chance(1, 8) {
		for i := 0; i < g.curFn; i++ {
			fn := g.funcs[i]
			if !fn.hasRet {
				continue
			}
			if fn.retTyp.kind == gkStruct {
				for _, f := range g.structs[fn.retTyp.structIdx].fields {
					if f.typ.equal(t) {
						return rExpr{g.genCall(scope, i, depth-1).code + "." + f.name, precAtom, true}
					}
				}
			} else if fn.retTyp.kind == gkArray && fn.retTyp.elem.equal(t) {
				return rExpr{fmt.Sprintf("%s[%s]", g.genCall(scope, i, depth-1).code, g.safeIndexExpr(scope, fn.retTyp.arrLen)), precAtom, true}
			}
		}
	}
	if (hasExp || t.kind != gkSoaArray) && g.rng.chance(1, 7) {
		c := g.genExpr(scope, genType{kind: gkPrim, prim: boolPrim}, depth-1, true)
		a, b := g.genPair(scope, t, depth-1, hasExp)
		return rExpr{fmt.Sprintf("select(%s, %s, %s)", c.code, a.code, b.code), precAtom, true}
	}
	switch t.kind {
	case gkPrim:
	case gkVec:
		return g.genVecExpr(scope, t, depth, hasExp)
	case gkLanes:
		if hasExp && g.rng.chance(1, 2) {
			if g.rng.chance(1, 3) {
				return rExpr{"zeroed()", precAtom, true}
			}
			p := lanesElemPrim(lanesTypes[t.lanesIdx])
			return rExpr{fmt.Sprintf("filled(%s)", g.genExpr(scope, genType{kind: gkPrim, prim: p}, depth-1, true).code), precAtom, true}
		}
		return g.genLeaf(scope, t, hasExp)
	case gkMask:
		if hasExp && g.rng.chance(1, 2) {
			if g.rng.chance(1, 3) {
				return rExpr{"zeroed()", precAtom, true}
			}
			return rExpr{fmt.Sprintf("filled(%s)", g.genExpr(scope, genType{kind: gkPrim, prim: boolPrim}, depth-1, true).code), precAtom, true}
		}
		return g.genLeaf(scope, t, hasExp)
	case gkArray, gkStruct, gkSoaArray:
		if hasExp && g.rng.chance(1, 3) {
			if (t.kind == gkArray || t.kind == gkSoaArray) && g.rng.chance(1, 2) {
				return rExpr{fmt.Sprintf("filled(%s)", g.genExpr(scope, *t.elem, depth-1, true).code), precAtom, true}
			}
			return rExpr{"zeroed()", precAtom, true}
		}
		return g.genLeaf(scope, t, hasExp)
	case gkUnion:
		if hasExp && g.rng.chance(1, 4) {
			return rExpr{"zeroed()", precAtom, true}
		}
		return g.genLeaf(scope, t, hasExp)
	case gkOption:
		if hasExp && g.rng.chance(1, 5) {
			return rExpr{"zeroed()", precAtom, true}
		}
		if hasExp && g.rng.chance(1, 3) {
			g.cov[covOptionNone]++
			return rExpr{"None", precAtom, true}
		}
		if g.rng.chance(1, 2) {
			g.cov[covOptionSome]++
			return rExpr{fmt.Sprintf("Some(%s)", g.genTyped(scope, *t.elem, depth-1, hasExp).code), precAtom, true}
		}
		return g.genLeaf(scope, t, hasExp)
	case gkResult:
		if hasExp && g.rng.chance(1, 6) {
			return rExpr{"zeroed()", precAtom, true}
		}
		if t.isErrOnlyResult() {
			if hasExp {
				if g.rng.chance(1, 2) {
					g.cov[covResultOk]++
					return rExpr{"Ok", precAtom, true}
				}
				g.cov[covResultErr]++
				return rExpr{fmt.Sprintf("Err(%s)", g.genExpr(scope, *t.errTyp, depth-1, true).code), precAtom, true}
			}
			return g.genLeaf(scope, t, false)
		}
		if g.rng.chance(1, 3) {
			optE := g.genTyped(scope, genType{kind: gkOption, elem: t.elem}, depth-1, hasExp).code
			errE := g.genTyped(scope, *t.errTyp, depth-1, hasExp).code
			g.cov[covResultOkOr]++
			return rExpr{fmt.Sprintf("ok_or(%s, %s)", optE, errE), precAtom, true}
		}
		if hasExp {
			if g.rng.chance(1, 2) {
				g.cov[covResultOk]++
				return rExpr{fmt.Sprintf("Ok(%s)", g.genExpr(scope, *t.elem, depth-1, true).code), precAtom, true}
			}
			g.cov[covResultErr]++
			return rExpr{fmt.Sprintf("Err(%s)", g.genExpr(scope, *t.errTyp, depth-1, true).code), precAtom, true}
		}
		return g.genLeaf(scope, t, false)
	default:
		unhandledKind("genExpr", t.kind)
	}
	if t.isBool() {
		return g.genBoolExpr(scope, depth)
	}
	if t.isFloat() {
		return g.genFloatExpr(scope, t, depth, hasExp)
	}
	return g.genIntExpr(scope, t, depth, hasExp)
}

func (g *structGen) genLeaf(scope []rVar, t genType, hasExp bool) rExpr {
	if places := g.collectPlaces(scope, false, &t, 2); len(places) > 0 && g.rng.chance(2, 3) {
		p := places[g.rng.intn(len(places))]
		return rExpr{t.placeAsValue(p.code, g.structs, g.unions...), precAtom, true}
	}
	switch t.kind {
	case gkPrim:
		if t.prim.name == "i64" && g.rng.chance(1, 5) {
			for _, v := range scope {
				if v.typ.kind == gkArray {
					return rExpr{v.name + ".len", precAtom, true}
				}
			}
			return rExpr{"clock_ns()", precAtom, true}
		}
		return primLitExprFor(g.rng, t.prim, g.rng.chance(1, 3), !hasExp, g.byteLits)
	case gkVec:
		if hasExp && g.rng.chance(1, 4) {
			return rExpr{"zeroed()", precAtom, true}
		}
		f32 := genType{kind: gkPrim, prim: floatPrims[0]}
		parts := make([]string, t.vecLen)
		for i := range parts {
			parts[i] = fmt.Sprintf("%s: %s", vecFieldNames[i], g.genLeaf(scope, f32, true).code)
		}
		lit := fmt.Sprintf("Vec%d{%s}", t.vecLen, strings.Join(parts, ", "))
		if g.inHdr {
			lit = "(" + lit + ")"
		}
		return rExpr{lit, precAtom, true}
	case gkSoaArray:
		if g.rng.chance(1, 2) {
			return rExpr{"zeroed()", precAtom, true}
		}
		return rExpr{fmt.Sprintf("filled(%s)", g.genLeaf(scope, *t.elem, true).code), precAtom, true}
	case gkLanes:
		if hasExp {
			if g.rng.chance(1, 3) {
				return rExpr{"zeroed()", precAtom, true}
			}
			p := lanesElemPrim(lanesTypes[t.lanesIdx])
			return rExpr{fmt.Sprintf("filled(%s)", g.genLeaf(scope, genType{kind: gkPrim, prim: p}, true).code), precAtom, true}
		}
		return rExpr{g.ensureLanesOrMaskConst(t), precAtom, true}
	case gkMask:
		if hasExp {
			if g.rng.chance(1, 3) {
				return rExpr{"zeroed()", precAtom, true}
			}
			return rExpr{fmt.Sprintf("filled(%s)", g.genLeaf(scope, genType{kind: gkPrim, prim: boolPrim}, true).code), precAtom, true}
		}
		return rExpr{g.ensureLanesOrMaskConst(t), precAtom, true}
	case gkArray:
		if hasExp && g.rng.chance(1, 2) {
			if g.rng.chance(1, 2) {
				return rExpr{"zeroed()", precAtom, true}
			}
			return rExpr{fmt.Sprintf("filled(%s)", g.genLeaf(scope, *t.elem, true).code), precAtom, true}
		}
		els := make([]string, t.arrLen)
		for i := range els {
			els[i] = g.genLeaf(scope, *t.elem, hasExp || i > 0).code
		}
		return rExpr{"[" + strings.Join(els, ", ") + "]", precAtom, true}
	case gkStruct:
		if hasExp && g.rng.chance(1, 3) {
			return rExpr{"zeroed()", precAtom, true}
		}
		st := g.structs[t.structIdx]
		parts := make([]string, len(st.fields))
		for i, f := range st.fields {
			parts[i] = fmt.Sprintf("%s: %s", f.name, g.genLeaf(scope, f.typ, true).code)
		}
		lit := fmt.Sprintf("%s{%s}", st.name, strings.Join(parts, ", "))
		if g.inHdr {
			lit = "(" + lit + ")"
		}
		return rExpr{lit, precAtom, true}
	case gkUnion:
		u := g.unions[t.unionIdx]
		c := u.cases[g.rng.intn(len(u.cases))]
		if c.hasPayload {
			g.cov[covUnionPayload]++
			return rExpr{fmt.Sprintf("%s.%s(%s)", u.name, c.name, g.genLeaf(scope, c.payload, true).code), precAtom, true}
		}
		g.cov[covUnionEmpty]++
		return rExpr{fmt.Sprintf("%s.%s", u.name, c.name), precAtom, true}
	case gkOption:
		if hasExp && g.rng.chance(1, 2) {
			g.cov[covOptionNone]++
			return rExpr{"None", precAtom, true}
		}
		g.cov[covOptionSome]++
		return rExpr{fmt.Sprintf("Some(%s)", g.genLeaf(scope, *t.elem, hasExp).code), precAtom, true}
	case gkResult:
		if t.isErrOnlyResult() {
			if g.rng.chance(1, 2) {
				g.cov[covResultOk]++
				return rExpr{"Ok", precAtom, true}
			}
			g.cov[covResultErr]++
			return rExpr{fmt.Sprintf("Err(%s)", g.genLeaf(scope, *t.errTyp, true).code), precAtom, true}
		}
		if hasExp {
			if g.rng.chance(1, 2) {
				g.cov[covResultOk]++
				return rExpr{fmt.Sprintf("Ok(%s)", g.genLeaf(scope, *t.elem, true).code), precAtom, true}
			}
			g.cov[covResultErr]++
			return rExpr{fmt.Sprintf("Err(%s)", g.genLeaf(scope, *t.errTyp, true).code), precAtom, true}
		}
		g.cov[covOptionSome]++
		g.cov[covResultOkOr]++
		return rExpr{fmt.Sprintf("ok_or(Some(%s), %s)", g.genLeaf(scope, *t.elem, false).code, g.genLeaf(scope, *t.errTyp, false).code), precAtom, true}
	}
	unhandledKind("genLeaf", t.kind)
	return rExpr{}
}

func (g *structGen) genIntExpr(scope []rVar, t genType, depth int, hasExp bool) rExpr {
	switch g.rng.intn(9) {
	case 0, 1:
		ops := []struct {
			op   string
			prec int
		}{{"|", precBitOr}, {"^", precBitXor}, {"&", precBitAnd}}
		ch := ops[g.rng.intn(3)]
		a, b := g.genPair(scope, t, depth-1, hasExp)
		res := rExpr{fmt.Sprintf("%s %s %s", wrapPrec(a, ch.prec), ch.op, wrapPrec(b, ch.prec+1)), ch.prec, a.typed || b.typed}
		if g.rng.chance(1, 5) {
			return rExpr{"(" + res.code + ")", precAtom, res.typed}
		}
		return res
	case 2:
		a, b := g.genPair(scope, t, depth-1, hasExp)
		am, bm := fmt.Sprintf("(%s & 7)", wrapPrec(a, precBitAnd)), fmt.Sprintf("(%s & 3)", wrapPrec(b, precBitAnd))
		switch g.rng.intn(5) {
		case 0:
			return rExpr{fmt.Sprintf("%s + %s * 2", am, bm), precAdd, a.typed || b.typed}
		case 1:
			if t.isSignedInt() {
				return rExpr{fmt.Sprintf("%s - %s", am, bm), precAdd, a.typed || b.typed}
			}
			return rExpr{fmt.Sprintf("(%s + 4) - %s", am, bm), precAdd, a.typed || b.typed}
		case 2:
			return rExpr{fmt.Sprintf("%s * %s", am, bm), precMul, a.typed || b.typed}
		case 3:
			return rExpr{fmt.Sprintf("%s / (%s + 1)", am, bm), precMul, a.typed || b.typed}
		default:
			return rExpr{fmt.Sprintf("%s %% (%s + 1)", am, bm), precMul, a.typed || b.typed}
		}
	case 3:
		a := g.genTyped(scope, t, depth-1, hasExp)
		u := g.genExpr(scope, g.randUnsignedType(), depth-1, false)
		switch g.rng.intn(3) {
		case 0:
			return rExpr{fmt.Sprintf("%s >> (%s & %d)", wrapPrec(a, precShift), wrapPrec(u, precBitAnd), t.prim.bits-1), precShift, true}
		case 1:
			return rExpr{fmt.Sprintf("(%s & 3) << (%s & 1)", wrapPrec(a, precBitAnd), wrapPrec(u, precBitAnd)), precShift, true}
		default:
			return rExpr{fmt.Sprintf("wrapping_shl(%s, %s & %d)", a.code, wrapPrec(u, precBitAnd), t.prim.bits-1), precAtom, true}
		}
	case 4, 5:
		switch g.rng.intn(4) {
		case 0:
			a, b := g.genPair(scope, t, depth-1, hasExp)
			return rExpr{fmt.Sprintf("wrapping_add(%s, %s)", a.code, b.code), precAtom, true}
		case 1:
			a, b := g.genPair(scope, t, depth-1, hasExp)
			return rExpr{fmt.Sprintf("wrapping_sub(%s, %s)", a.code, b.code), precAtom, true}
		case 2:
			a, b := g.genPair(scope, t, depth-1, hasExp)
			return rExpr{fmt.Sprintf("wrapping_mul(%s, %s)", a.code, b.code), precAtom, true}
		default:
			return rExpr{fmt.Sprintf("wrapping_neg(%s)", g.genTyped(scope, t, depth-1, hasExp).code), precAtom, true}
		}
	case 6:
		a := g.genTyped(scope, t, depth-1, hasExp)
		if t.isSignedInt() && g.rng.chance(1, 2) {
			return rExpr{fmt.Sprintf("-(%s & 15)", wrapPrec(a, precBitAnd)), precUnary, a.typed}
		}
		return rExpr{"~" + wrapPrec(a, precAtom), precUnary, a.typed}
	case 7:
		if g.rng.chance(1, 3) {
			fe := g.genExpr(scope, genType{kind: gkPrim, prim: floatPrims[g.rng.intn(2)]}, depth-1, false)
			fw := wrapPrec(fe, precCmp+1)
			return rExpr{fmt.Sprintf("%s(select(%s >= 0.0 and %s < 10.0, %s, 1.5))", t.prim.name, fw, fw, fe.code), precAtom, true}
		}
		st := g.randIntType()
		for st.equal(t) {
			st = g.randIntType()
		}
		return rExpr{fmt.Sprintf("%s(%s & 7)", t.prim.name, wrapPrec(g.genExpr(scope, st, depth-1, false), precBitAnd)), precAtom, true}
	}
	return g.genLeaf(scope, t, hasExp)
}

func (g *structGen) genFloatExpr(scope []rVar, t genType, depth int, hasExp bool) rExpr {
	switch g.rng.intn(7) {
	case 0, 1:
		ops := []struct {
			op   string
			prec int
		}{{"+", precAdd}, {"-", precAdd}, {"*", precMul}, {"/", precMul}}
		ch := ops[g.rng.intn(4)]
		a, b := g.genPair(scope, t, depth-1, hasExp)
		res := rExpr{fmt.Sprintf("%s %s %s", wrapPrec(a, ch.prec), ch.op, wrapPrec(b, ch.prec+1)), ch.prec, a.typed || b.typed}
		if g.rng.chance(1, 5) {
			return rExpr{"(" + res.code + ")", precAtom, res.typed}
		}
		return res
	case 2:
		a := g.genTyped(scope, t, depth-1, hasExp)
		return rExpr{"-" + wrapPrec(a, precAtom), precUnary, a.typed}
	case 3:
		st := g.randIntType()
		if g.rng.chance(1, 2) {
			st = genType{kind: gkPrim, prim: floatPrims[1]}
			if t.prim.name == "f64" {
				st = genType{kind: gkPrim, prim: floatPrims[0]}
			}
		}
		return rExpr{fmt.Sprintf("%s(%s)", t.prim.name, g.genExpr(scope, st, depth-1, false).code), precAtom, true}
	case 4:
		x := g.genTyped(scope, t, depth-1, hasExp)
		return rExpr{fmt.Sprintf("sqrt(%s)", x.code), precAtom, x.typed}
	case 5:
		if t.prim.name == "f32" {
			vt := g.randVecType()
			a := g.genVecExpr(scope, vt, depth-1, false)
			b := g.genVecExpr(scope, vt, depth-1, false)
			return rExpr{fmt.Sprintf("dot(%s, %s)", a.code, b.code), precAtom, true}
		}
	}
	return g.genLeaf(scope, t, hasExp)
}

func (g *structGen) randSwizzle(srcLen, dstLen int) string {
	b := make([]byte, dstLen)
	for i := range b {
		b[i] = vecFieldNames[g.rng.intn(srcLen)][0]
	}
	// Frequently ensure at least one repeated letter (22.6).
	if dstLen >= 2 && g.rng.chance(2, 3) {
		b[1] = b[0]
	}
	return string(b)
}

func (g *structGen) genVecExpr(scope []rVar, t genType, depth int, hasExp bool) rExpr {
	if depth <= 0 {
		return g.genLeaf(scope, t, hasExp)
	}
	f32 := genType{kind: gkPrim, prim: floatPrims[0]}
	switch g.rng.intn(8) {
	case 0:
		op := []string{"+", "-"}[g.rng.intn(2)]
		a := g.genVecExpr(scope, t, depth-1, false)
		b := g.genVecExpr(scope, t, depth-1, false)
		return rExpr{fmt.Sprintf("%s %s %s", wrapPrec(a, precAdd), op, wrapPrec(b, precAdd+1)), precAdd, true}
	case 1:
		a := g.genVecExpr(scope, t, depth-1, false)
		return rExpr{"-" + wrapPrec(a, precAtom), precUnary, true}
	case 2:
		a := g.genVecExpr(scope, t, depth-1, false)
		s := g.genFloatExpr(scope, f32, depth-1, true)
		op := []string{"*", "/"}[g.rng.intn(2)]
		return rExpr{fmt.Sprintf("%s %s %s", wrapPrec(a, precMul), op, wrapPrec(s, precMul+1)), precMul, true}
	case 3:
		s := g.genTyped(scope, f32, depth-1, false)
		a := g.genVecExpr(scope, t, depth-1, false)
		return rExpr{fmt.Sprintf("%s * %s", wrapPrec(s, precMul), wrapPrec(a, precMul+1)), precMul, true}
	case 4, 5:
		srcT := g.randVecType()
		v := g.genVecExpr(scope, srcT, depth-1, false)
		sw := g.randSwizzle(srcT.vecLen, t.vecLen)
		return rExpr{fmt.Sprintf("%s.%s", wrapPrec(v, precAtom), sw), precAtom, true}
	case 6:
		if t.vecLen == 3 {
			a := g.genVecExpr(scope, t, depth-1, false)
			b := g.genVecExpr(scope, t, depth-1, false)
			return rExpr{fmt.Sprintf("cross(%s, %s)", a.code, b.code), precAtom, true}
		}
	}
	return g.genLeaf(scope, t, hasExp)
}

func (g *structGen) genBoolExpr(scope []rVar, depth int) rExpr {
	bt := genType{kind: gkPrim, prim: boolPrim}
	switch g.rng.intn(6) {
	case 0, 1:
		op, prec := "and", precAnd
		if g.rng.chance(1, 2) {
			op, prec = "or", precOr
		}
		a, b := g.genExpr(scope, bt, depth-1, true), g.genExpr(scope, bt, depth-1, true)
		return rExpr{fmt.Sprintf("%s %s %s", wrapPrec(a, prec), op, wrapPrec(b, prec+1)), prec, true}
	case 2:
		return rExpr{"not " + wrapPrec(g.genExpr(scope, bt, depth-1, true), precNot), precNot, true}
	case 3, 4:
		ct := g.randPrimType()
		op := cmpOps[g.rng.intn(len(cmpOps))]
		if ct.isBool() {
			op = cmpOps[g.rng.intn(2)]
		}
		a, b := g.genExpr(scope, ct, depth-1, false), g.genExpr(scope, ct, depth-1, false)
		return rExpr{fmt.Sprintf("%s %s %s", wrapPrec(a, precCmp+1), op, wrapPrec(b, precCmp+1)), precCmp, true}
	}
	return g.genLeaf(scope, bt, true)
}

func (g *structGen) genHeaderCond(scope []rVar, depth int) string {
	g.inHdr = true
	c := g.genExpr(scope, genType{kind: gkPrim, prim: boolPrim}, depth, true).code
	g.inHdr = false
	return c
}

func (g *structGen) emitBlockStmts(scope []rVar, depth, count int, hasRet bool, retTyp genType) []rVar {
	ind := strings.Repeat("    ", depth)
	choices := 13
	if g.hasTagged {
		choices = 15
	}
	defersInBlock := 0
	multiCounted := false
	for i := 0; i < count; i++ {
		pick := g.rng.intn(choices)
		if depth >= 3 && (pick >= 5 && pick <= 8 || pick == 12 || pick == 13) {
			pick = g.rng.intn(5)
		}
		switch pick {
		case 0:
			t, vn := g.randValueType(len(g.structs), 1), g.freshVar()
			if g.rng.chance(1, 5) && !g.inLoop && depth <= 2 {
				g.wf("%slet %s: %s\n%sif %s {\n%s    %s = %s\n%s} else {\n%s    %s = %s\n%s}\n",
					ind, vn, g.typeName(t), ind, g.genHeaderCond(scope, 1),
					ind, vn, g.genExpr(scope, t, 1, true).code, ind, ind, vn, g.genExpr(scope, t, 1, true).code, ind)
				scope = append(scope, rVar{name: vn, typ: t})
			} else {
				mut := g.rng.chance(3, 5)
				kw := "let"
				if mut {
					kw = "var"
				}
				g.wf("%s%s %s: %s = %s\n", ind, kw, vn, g.typeName(t), g.genExpr(scope, t, 2, true).code)
				scope = append(scope, rVar{vn, t, mut})
			}
		case 1, 2:
			places := g.collectPlaces(scope, true, nil, 2)
			if len(places) == 0 {
				g.wf("%sprint(%s)\n", ind, g.genExpr(scope, g.randPrimType(), 1, false).code)
				continue
			}
			p := places[g.rng.intn(len(places))]
			if (p.typ.isNumeric() || p.typ.isVec()) && g.rng.chance(1, 2) {
				g.emitCompoundAssign(scope, p, ind)
			} else {
				g.wf("%s%s = %s\n", ind, p.code, g.genExpr(scope, p.typ, 2, true).code)
			}
		case 3:
			g.wf("%sprint(%s)\n", ind, g.genExpr(scope, g.randPrimType(), 2, false).code)
		case 4:
			var voids []int
			for j := 0; j < g.curFn; j++ {
				if !g.funcs[j].hasRet {
					voids = append(voids, j)
				}
			}
			if len(voids) > 0 && g.rng.chance(2, 3) {
				g.wf("%s%s\n", ind, g.genCall(scope, voids[g.rng.intn(len(voids))], 1).code)
			} else {
				g.wf("%sassert(clock_ns() >= 0)\n", ind)
			}
		case 5:
			g.wf("%sif %s {\n", ind, g.genHeaderCond(scope, 2))
			g.emitBlockStmts(scope, depth+1, 1+g.rng.intn(2), hasRet, retTyp)
			if g.rng.chance(1, 2) {
				g.wf("%s} else if %s {\n", ind, g.genHeaderCond(scope, 1))
				g.emitBlockStmts(scope, depth+1, 1+g.rng.intn(2), hasRet, retTyp)
			}
			if g.rng.chance(2, 3) {
				g.wf("%s} else {\n", ind)
				g.emitBlockStmts(scope, depth+1, 1+g.rng.intn(2), hasRet, retTyp)
			}
			g.wf("%s}\n", ind)
		case 6:
			lv, lt := g.freshVar(), g.randIntType()
			lo := g.rng.intn(2)
			hi := lo + 1 + g.rng.intn(3)
			if lt.prim.name == "i64" {
				g.wf("%sfor %s in %d..%d {\n", ind, lv, lo, hi)
			} else {
				g.wf("%sfor %s in %s(%d)..%d {\n", ind, lv, lt.prim.name, lo, hi)
			}
			prev := g.inLoop
			g.inLoop = true
			g.emitBlockStmts(append(append([]rVar{}, scope...), rVar{name: lv, typ: lt}), depth+1, 1+g.rng.intn(2), hasRet, retTyp)
			g.inLoop = prev
			g.wf("%s}\n", ind)
		case 7:
			cnt, lim := g.freshVar(), 1+g.rng.intn(3)
			g.wf("%svar %s: i64 = 0\n", ind, cnt)
			prev := g.inLoop
			g.inLoop = true
			ls := append(append([]rVar{}, scope...), rVar{name: cnt, typ: genType{kind: gkPrim, prim: intPrims[3]}})
			if g.rng.chance(1, 2) {
				g.wf("%sfor %s < %d {\n%s    %s += 1\n", ind, cnt, lim, ind, cnt)
			} else {
				g.wf("%sfor {\n%s    %s += 1\n%s    if %s > %d {\n%s        break\n%s    }\n", ind, ind, cnt, ind, cnt, lim, ind, ind)
			}
			g.emitBlockStmts(ls, depth+1, 1+g.rng.intn(2), hasRet, retTyp)
			g.inLoop = prev
			g.wf("%s}\n", ind)
		case 8:
			if g.inLoop {
				kw := []string{"continue", "break"}[g.rng.intn(2)]
				g.wf("%sif %s {\n%s    %s\n%s}\n", ind, g.genHeaderCond(scope, 1), ind, kw, ind)
			} else {
				g.wf("%sprint(%s)\n", ind, g.genExpr(scope, g.randPrimType(), 1, false).code)
			}
		case 9:
			if hasRet || g.curFn < len(g.funcs) {
				c := g.genHeaderCond(scope, 1)
				if hasRet {
					g.wf("%sif %s {\n%s    return %s\n%s}\n", ind, c, ind, g.genExpr(scope, retTyp, 1, true).code, ind)
				} else {
					g.wf("%sif %s {\n%s    return\n%s}\n", ind, c, ind, ind)
				}
			} else {
				g.wf("%sprint(%s)\n", ind, g.genExpr(scope, g.randPrimType(), 1, false).code)
			}
		case 10:
			g.emitDeferStmt(scope, ind, depth, &defersInBlock, &multiCounted)
		case 11:
			var dropFns, dropOptTry, dropResTry []int
			for j := 0; j < g.curFn; j++ {
				fn := g.funcs[j]
				if !fn.hasRet {
					continue
				}
				if !fn.retTyp.isKept() {
					dropFns = append(dropFns, j)
				}
				if hasRet && retTyp.kind == gkOption && fn.retTyp.kind == gkOption && !fn.retTyp.elem.isKept() {
					dropOptTry = append(dropOptTry, j)
				}
				if hasRet && retTyp.kind == gkResult && fn.retTyp.kind == gkResult && !fn.retTyp.isErrOnlyResult() && fn.retTyp.errTyp.equal(*retTyp.errTyp) && !fn.retTyp.elem.isKept() {
					dropResTry = append(dropResTry, j)
				}
			}
			switch {
			case len(dropOptTry) > 0 && g.rng.chance(1, 3):
				fi := dropOptTry[g.rng.intn(len(dropOptTry))]
				g.cov[covDropTry]++
				g.wf("%sdrop %s?\n", ind, g.genCall(scope, fi, 1).code)
			case len(dropResTry) > 0 && g.rng.chance(2, 3):
				fi := dropResTry[g.rng.intn(len(dropResTry))]
				g.emitDropResTry(scope, ind, fi, false)
			case len(dropFns) > 0:
				fi := dropFns[g.rng.intn(len(dropFns))]
				g.cov[covDropCall]++
				g.wf("%sdrop %s\n", ind, g.genCall(scope, fi, 1).code)
			default:
				g.wf("%sprint(%s)\n", ind, g.genExpr(scope, g.randPrimType(), 1, false).code)
			}
		case 12:
			var optPlaces []placeCand
			for _, p := range g.collectPlaces(scope, false, nil, 1) {
				if p.typ.kind == gkOption {
					optPlaces = append(optPlaces, p)
				}
			}
			var optFns []int
			for j := 0; j < g.curFn; j++ {
				if fn := g.funcs[j]; fn.hasRet && fn.retTyp.kind == gkOption {
					optFns = append(optFns, j)
				}
			}
			var optT genType
			var subjCode string
			switch {
			case len(optFns) > 0 && g.rng.chance(1, 2):
				fi := optFns[g.rng.intn(len(optFns))]
				optT = g.funcs[fi].retTyp
				g.inHdr = true
				subjCode = g.genCall(scope, fi, 1).code
				g.inHdr = false
				g.cov[covIsCall]++
			case len(optPlaces) > 0 && g.rng.chance(2, 3):
				p := optPlaces[g.rng.intn(len(optPlaces))]
				optT = p.typ
				subjCode = p.typ.placeAsValue(p.code, g.structs, g.unions...)
				g.cov[covIsPlace]++
			default:
				elemT := g.randPrimType()
				optT = genType{kind: gkOption, elem: &elemT}
				g.inHdr = true
				subjCode = fmt.Sprintf("Some(%s)", g.genTyped(scope, elemT, 1, false).code)
				g.inHdr = false
				g.cov[covOptionSome]++
			}
			if !optT.isKept() && g.rng.chance(1, 2) {
				g.cov[covIsNone]++
				g.wf("%sif %s is None {\n", ind, subjCode)
				g.emitBlockStmts(scope, depth+1, 1+g.rng.intn(2), hasRet, retTyp)
				g.wf("%s}\n", ind)
			} else {
				pv := g.freshVar()
				g.wf("%sif %s is Some(%s) {\n", ind, subjCode, pv)
				g.emitUseValue(pv, *optT.elem, ind+"    ")
				g.emitBlockStmts(append(append([]rVar{}, scope...), rVar{name: pv, typ: *optT.elem}), depth+1, 1+g.rng.intn(2), hasRet, retTyp)
				g.wf("%s}\n", ind)
			}
		case 13:
			var tagged []placeCand
			for _, p := range g.collectPlaces(scope, false, nil, 1) {
				if p.typ.isTagged() {
					tagged = append(tagged, p)
				}
			}
			if len(tagged) > 0 && g.rng.chance(2, 3) {
				p := tagged[g.rng.intn(len(tagged))]
				g.emitMatchStmt(scope, p.typ, p.typ.placeAsValue(p.code, g.structs, g.unions...), ind, depth, hasRet, retTyp)
			} else {
				t := g.randTaggedType()
				g.emitMatchStmt(scope, t, g.genExpr(scope, t, 1, false).code, ind, depth, hasRet, retTyp)
			}
		case 14:
			if hasRet && (retTyp.kind == gkOption || retTyp.kind == gkResult) {
				scope = g.emitTryStmt(scope, ind, retTyp)
			} else {
				g.wf("%sprint(%s)\n", ind, g.genExpr(scope, g.randPrimType(), 1, false).code)
			}
		}
	}
	return scope
}

func (g *structGen) taggedArms(t genType) []genCase {
	switch t.kind {
	case gkUnion:
		u := g.unions[t.unionIdx]
		arms := make([]genCase, len(u.cases))
		for i, c := range u.cases {
			arms[i] = genCase{name: u.name + "." + c.name, hasPayload: c.hasPayload, payload: c.payload}
		}
		return arms
	case gkOption:
		return []genCase{{name: "Some", hasPayload: true, payload: *t.elem}, {name: "None"}}
	case gkResult:
		if t.isErrOnlyResult() {
			return []genCase{{name: "Ok"}, {name: "Err", hasPayload: true, payload: *t.errTyp}}
		}
		return []genCase{{name: "Ok", hasPayload: true, payload: *t.elem}, {name: "Err", hasPayload: true, payload: *t.errTyp}}
	default:
		unhandledKind("taggedArms", t.kind)
		return nil
	}
}

func (g *structGen) emitUseValue(expr string, t genType, ind string) {
	switch t.kind {
	case gkPrim:
		g.wf("%sprint(%s)\n", ind, expr)
	case gkVec:
		for i := 0; i < t.vecLen; i++ {
			g.wf("%sprint(%s.%s)\n", ind, expr, vecFieldNames[i])
		}
	case gkLanes:
		lv := g.freshVar()
		g.wf("%sfor %s in 0..%d {\n%s    print(%s[%s])\n%s}\n",
			ind, lv, lanesTypes[t.lanesIdx].lanes, ind, expr, lv, ind)
	case gkMask:
		lv := g.freshVar()
		g.wf("%sfor %s in 0..%d {\n%s    print(%s[%s])\n%s}\n",
			ind, lv, maskTypes[t.maskIdx].lanes, ind, expr, lv, ind)
	case gkArray, gkSoaArray:
		if t.arrLen == 0 {
			g.wf("%sprint(%s.len)\n", ind, expr)
		} else {
			g.emitUseValue(expr+"[0]", *t.elem, ind)
		}
	case gkStruct:
		f := g.structs[t.structIdx].fields[0]
		g.emitUseValue(expr+"."+f.name, f.typ, ind)
	case gkUnion, gkOption, gkResult:
		g.wf("%smatch %s {\n", ind, t.placeAsValue(expr, g.structs, g.unions...))
		armInd, bodyInd := ind+"    ", ind+"        "
		for idx, arm := range g.taggedArms(t) {
			if !arm.hasPayload {
				g.wf("%s%s {\n%sprint(%d)\n%s}\n", armInd, arm.name, bodyInd, idx, armInd)
				continue
			}
			vn := g.freshVar()
			g.wf("%s%s(%s) {\n%sprint(%d)\n", armInd, arm.name, vn, bodyInd, idx)
			g.emitUseValue(vn, arm.payload, bodyInd)
			g.wf("%s}\n", armInd)
		}
		g.wf("%s}\n", ind)
	default:
		unhandledKind("emitUseValue", t.kind)
	}
}

func (g *structGen) emitMatchStmt(scope []rVar, target genType, scrutinee, ind string, depth int, hasRet bool, retTyp genType) {
	switch target.kind {
	case gkUnion:
		g.cov[covMatchUnion]++
	case gkOption:
		g.cov[covMatchOption]++
	case gkResult:
		g.cov[covMatchResult]++
	default:
		unhandledKind("emitMatchStmt", target.kind)
	}
	arms := g.taggedArms(target)
	if g.rng.chance(1, 2) {
		for l, r := 0, len(arms)-1; l < r; l, r = l+1, r-1 {
			arms[l], arms[r] = arms[r], arms[l]
		}
	}
	g.wf("%smatch %s {\n", ind, scrutinee)
	armInd, bodyInd := ind+"    ", ind+"        "
	for idx, arm := range arms {
		if !arm.hasPayload {
			if g.rng.chance(1, 3) {
				g.wf("%s%s {}\n", armInd, arm.name)
			} else {
				g.wf("%s%s {\n%sprint(%d)\n%s}\n", armInd, arm.name, bodyInd, idx, armInd)
			}
			continue
		}
		pv := g.freshVar()
		if g.rng.chance(3, 5) {
			g.cov[covMatchArmUsed]++
			g.wf("%s%s(%s) {\n", armInd, arm.name, pv)
			g.emitUseValue(pv, arm.payload, bodyInd)
			if depth < 2 && g.rng.chance(1, 2) {
				g.emitBlockStmts(append(append([]rVar{}, scope...), rVar{name: pv, typ: arm.payload}), depth+2, 1, hasRet, retTyp)
			}
			g.wf("%s}\n", armInd)
		} else {
			g.cov[covMatchArmIgnored]++
			if g.rng.chance(1, 3) {
				g.wf("%s%s(%s) {}\n", armInd, arm.name, pv)
			} else {
				g.wf("%s%s(%s) {\n%sprint(%d)\n%s}\n", armInd, arm.name, pv, bodyInd, idx+10, armInd)
			}
		}
	}
	g.wf("%s}\n", ind)
}

func (g *structGen) emitDropResTry(scope []rVar, ind string, fi int, forced bool) {
	if forced {
		g.cov[covForcedDropResultTry]++
	} else {
		g.cov[covDropTry]++
		g.cov[covDropResultTry]++
	}
	g.wf("%sdrop %s?\n", ind, g.genCall(scope, fi, 1).code)
}

func (g *structGen) emitTryStmt(scope []rVar, ind string, retTyp genType) []rVar {
	var optFns, resFns, res1Fns []int
	for i := 0; i < g.curFn; i++ {
		if fn := g.funcs[i]; fn.hasRet {
			if fn.retTyp.kind == gkOption {
				optFns = append(optFns, i)
			} else if retTyp.kind == gkResult && fn.retTyp.kind == gkResult && fn.retTyp.errTyp.equal(*retTyp.errTyp) {
				if fn.retTyp.isErrOnlyResult() {
					res1Fns = append(res1Fns, i)
				} else {
					resFns = append(resFns, i)
				}
			}
		}
	}
	vn := g.freshVar()
	var expr string
	var okT genType
	switch retTyp.kind {
	case gkOption:
		var optPlaces []placeCand
		for _, p := range g.collectPlaces(scope, false, nil, 1) {
			if p.typ.kind == gkOption {
				optPlaces = append(optPlaces, p)
			}
		}
		switch {
		case len(optFns) > 0 && (len(optPlaces) == 0 || g.rng.chance(2, 3)):
			fi := optFns[g.rng.intn(len(optFns))]
			expr, okT = g.genCall(scope, fi, 1).code, *g.funcs[fi].retTyp.elem
		case len(optPlaces) > 0:
			p := optPlaces[g.rng.intn(len(optPlaces))]
			expr, okT = p.typ.placeAsValue(p.code, g.structs, g.unions...), *p.typ.elem
		default:
			okT = g.randTaggedPayloadType()
			g.cov[covOptionSome]++
			expr = fmt.Sprintf("Some(%s)", g.genTyped(scope, okT, 1, false).code)
		}
		g.cov[covTryOption]++
	case gkResult:
		errT := *retTyp.errTyp
		if len(res1Fns) > 0 && (len(resFns) == 0 || g.rng.chance(1, 3)) {
			fi := res1Fns[g.rng.intn(len(res1Fns))]
			g.cov[covTryResult]++
			g.cov[covTryResultStmt]++
			g.wf("%s%s?\n", ind, g.genCall(scope, fi, 1).code)
			return scope
		}
		switch {
		case len(resFns) > 0 && (len(optFns) == 0 || g.rng.chance(2, 3)):
			fi := resFns[g.rng.intn(len(resFns))]
			g.cov[covTryResultUser]++
			expr, okT = g.genCall(scope, fi, 1).code, *g.funcs[fi].retTyp.elem
		case len(optFns) > 0:
			fi := optFns[g.rng.intn(len(optFns))]
			g.cov[covResultOkOr]++
			expr, okT = fmt.Sprintf("ok_or(%s, %s)", g.genCall(scope, fi, 1).code, g.genTyped(scope, errT, 1, false).code), *g.funcs[fi].retTyp.elem
		default:
			okT = g.randTaggedPayloadType()
			g.cov[covOptionSome]++
			g.cov[covResultOkOr]++
			expr = fmt.Sprintf("ok_or(Some(%s), %s)", g.genTyped(scope, okT, 1, false).code, g.genTyped(scope, errT, 1, false).code)
		}
		g.cov[covTryResult]++
	default:
		unhandledKind("emitTryStmt", retTyp.kind)
		return scope
	}
	g.wf("%slet %s: %s = %s?\n", ind, vn, g.typeName(okT), expr)
	g.emitUseValue(vn, okT, ind)
	return append(scope, rVar{name: vn, typ: okT})
}

func (g *structGen) emitCompoundAssign(scope []rVar, p placeCand, ind string) {
	if p.typ.isVec() {
		f32 := genType{kind: gkPrim, prim: floatPrims[0]}
		switch g.rng.intn(4) {
		case 0:
			g.wf("%s%s += %s\n", ind, p.code, g.genVecExpr(scope, p.typ, 1, true).code)
		case 1:
			g.wf("%s%s -= %s\n", ind, p.code, g.genVecExpr(scope, p.typ, 1, true).code)
		case 2:
			g.wf("%s%s *= %s\n", ind, p.code, g.genFloatExpr(scope, f32, 1, true).code)
		default:
			g.wf("%s%s /= %s\n", ind, p.code, g.genFloatExpr(scope, f32, 1, true).code)
		}
		return
	}
	if p.typ.isFloat() {
		g.wf("%s%s %s %s\n", ind, p.code, []string{"+=", "-=", "*=", "/="}[g.rng.intn(4)], g.genExpr(scope, p.typ, 1, true).code)
		return
	}
	switch g.rng.intn(7) {
	case 0:
		g.wf("%s%s %s %s\n", ind, p.code, []string{"&=", "|=", "^="}[g.rng.intn(3)], g.genExpr(scope, p.typ, 1, true).code)
	case 1:
		g.wf("%s%s >>= %d\n", ind, p.code, g.rng.intn(p.typ.prim.bits))
	case 2:
		g.wf("%s%s &= 7\n%s%s += %d\n", ind, p.code, ind, p.code, 1+g.rng.intn(5))
	case 3:
		g.wf("%s%s &= 7\n%s%s *= 2\n", ind, p.code, ind, p.code)
	case 4:
		g.wf("%s%s &= 7\n%s%s += 4\n%s%s -= %d\n", ind, p.code, ind, p.code, ind, p.code, 1+g.rng.intn(3))
	case 5:
		g.wf("%s%s &= 7\n%s%s <<= 1\n", ind, p.code, ind, p.code)
	default:
		g.wf("%s%s %s %d\n", ind, p.code, []string{"/=", "%="}[g.rng.intn(2)], 1+g.rng.intn(4))
	}
}

func (g *structGen) recordDefer(depth int, defersInBlock *int, multiCounted *bool) {
	switch {
	case g.inLoop:
		g.cov[covDeferLoop]++
	case depth == 1:
		g.cov[covDeferFn]++
	default:
		g.cov[covDeferBlock]++
	}
	*defersInBlock++
	if *defersInBlock >= 2 && !*multiCounted {
		*multiCounted = true
		g.cov[covDeferMulti]++
	}
}

func (g *structGen) emitOneDeferCall(scope []rVar, ind string) {
	var voids []int
	for j := 0; j < g.curFn; j++ {
		if !g.funcs[j].hasRet {
			voids = append(voids, j)
		}
	}
	if len(voids) > 0 && g.rng.chance(1, 2) {
		g.wf("%sdefer %s\n", ind, g.genCall(scope, voids[g.rng.intn(len(voids))], 1).code)
		g.cov[covDeferUserFn]++
		return
	}
	if g.rng.chance(1, 5) {
		g.wf("%sdefer assert(clock_ns() >= 0)\n", ind)
		return
	}
	g.wf("%sdefer print(%s)\n", ind, g.genExpr(scope, g.randPrimType(), 1, false).code)
}

func (g *structGen) emitDeferStmt(scope []rVar, ind string, depth int, defersInBlock *int, multiCounted *bool) {
	var mutPrims []rVar
	for _, v := range scope {
		if v.mutable && v.typ.kind == gkPrim {
			mutPrims = append(mutPrims, v)
		}
	}
	if len(mutPrims) > 0 && g.rng.chance(1, 2) {
		mv := mutPrims[g.rng.intn(len(mutPrims))]
		g.wf("%sdefer print(%s)\n", ind, mv.name)
		g.recordDefer(depth, defersInBlock, multiCounted)
		switch {
		case mv.typ.isInt():
			g.wf("%s%s = wrapping_add(%s, 1)\n", ind, mv.name, mv.name)
		case mv.typ.isBool():
			g.wf("%s%s = not %s\n", ind, mv.name, mv.name)
		default:
			g.wf("%s%s += 1.5\n", ind, mv.name)
		}
		g.cov[covDeferLateArg]++
	} else {
		g.emitOneDeferCall(scope, ind)
		g.recordDefer(depth, defersInBlock, multiCounted)
	}
	if g.rng.chance(1, 2) {
		g.emitOneDeferCall(scope, ind)
		g.recordDefer(depth, defersInBlock, multiCounted)
	}
}

func (g *structGen) emitFailAssertFn() {
	g.wf(`fn fail_assert(x: i64) {
    defer print(88888)
    print(x)
    assert(x < 0)
    print(77777)
}

`)
	g.cov[covDeferFn]++
}

func (g *structGen) emitFailAssertMain(scope []rVar) {
	g.wf("    defer print(99999)\n")
	g.cov[covDeferFn]++
	g.wf("    print(%d)\n", 100+g.rng.intn(900))
	g.cov[covFailAssert]++
	if g.failAssertInFn {
		g.wf("    fail_assert(%d)\n", 1+g.rng.intn(10))
		return
	}
	var intVars []rVar
	for _, v := range scope {
		if v.typ.isInt() {
			intVars = append(intVars, v)
		}
	}
	switch g.rng.intn(4) {
	case 0:
		g.wf("    assert(false)\n")
	case 1:
		g.wf("    assert(clock_ns() < 0)\n")
	case 2:
		if len(intVars) > 0 {
			v := intVars[g.rng.intn(len(intVars))]
			g.wf("    assert((%s & 7) > 7)\n", v.name)
			return
		}
		g.wf("    assert(false)\n")
	default:
		if len(intVars) > 0 {
			v := intVars[g.rng.intn(len(intVars))]
			g.wf("    assert(%s != %s)\n", v.name, v.name)
			return
		}
		g.wf("    assert(clock_ns() < 0)\n")
	}
}

func (g *structGen) emitRecFinFns() {
	g.recFinShape = g.rng.intn(3)
	switch g.recFinShape {
	case 0:
		g.wf(`fn rec_fin(n: i64, acc: i64) -> i64 {
    if n <= 0 {
        return acc
    }
    let step: i64 = wrapping_add(acc, n & 7)
    return rec_fin(n - 1, step)
}

`)
	case 1:
		g.wf(`fn rec_fin(n: i64) -> i64 {
    let pad: [256]i64 = zeroed()
    if n <= 0 {
        return pad[0]
    }
    return wrapping_add(rec_fin(n - 1), pad[0] + 1)
}

`)
	default:
		g.wf(`fn rec_fin_a(n: i64, acc: i64) -> i64 {
    if n <= 0 {
        return acc
    }
    return rec_fin_b(n - 1, wrapping_add(acc, 1))
}

fn rec_fin_b(n: i64, acc: i64) -> i64 {
    if n <= 0 {
        return acc
    }
    return rec_fin_a(n - 1, wrapping_add(acc, 2))
}

`)
	}
}

// recFinMarker is the line that a program prints right before the result of its
// finite recursion.
const recFinMarker = "rec_fin_result"

func (g *structGen) emitRecFinCall() {
	g.wf("    print(\"%s\")\n", recFinMarker)
	var want int64
	switch g.recFinShape {
	case 0:
		depth := 500 + g.rng.intn(1500)
		for k := int64(depth); k > 0; k-- {
			want += k & 7
		}
		g.wf("    print(rec_fin(%d, 0))\n", depth)
	case 1:
		depth := 200 + g.rng.intn(400)
		want = int64(depth)
		g.wf("    print(rec_fin(%d))\n", depth)
	default:
		depth := 400 + g.rng.intn(800)
		want = int64((depth+1)/2 + (depth/2)*2)
		g.wf("    print(rec_fin_a(%d, 0))\n", depth)
	}
	g.recFinWant = want
	g.cov[covRecFinite]++
}

func (g *structGen) emitRecOvfFns() {
	g.recOvfShape = g.rng.intn(3)
	padLens := []int{1024, 2048, 4096}
	padLen := padLens[g.rng.intn(len(padLens))]
	switch g.recOvfShape {
	case 0:
		g.wf(`fn rec_ovf(n: i64) {
    let pad: [%d]i64 = zeroed()
    print(n + pad[0])
    rec_ovf(n + 1)
}

`, padLen)
	case 1:
		g.wf(`fn rec_ovf(n: i64) -> i64 {
    let pad: [%d]i64 = zeroed()
    print(n + pad[0])
    if n <= 0 {
        return 0
    }
    return wrapping_add(rec_ovf(n - 1), 1)
}

`, padLen)
	default:
		padLen2 := padLens[g.rng.intn(len(padLens))]
		g.wf(`fn rec_ovf_a(n: i64) {
    let pad: [%d]i64 = zeroed()
    let tag: i32 = i32(n & 7)
    print(n + pad[0] + i64(tag))
    rec_ovf_b(n + 1)
}

fn rec_ovf_b(n: i64) {
    let pad: [%d]i64 = zeroed()
    print(n + pad[0])
    rec_ovf_a(n + 1)
}

`, padLen, padLen2)
	}
}

func (g *structGen) emitRecOvfCall() {
	g.wf("    defer print(99999)\n")
	g.cov[covDeferFn]++
	g.cov[covRecOverflow]++
	switch g.recOvfShape {
	case 0:
		g.wf("    rec_ovf(0)\n")
	case 1:
		g.wf("    print(rec_ovf(10000))\n")
	default:
		g.wf("    rec_ovf_a(0)\n")
	}
}

func (g *structGen) emitPoolStructDecl() {
	g.cov[covPoolStructDecl]++
	g.wf(`struct PWorld {
    items: Pool[%s]
    nums: Pool[%s]
    tag: i64
    active: bool
}

`, g.typeName(g.poolStructElemType), g.typeName(g.poolScalarType))
}

func (g *structGen) emitPoolHelpers() {
	sT := g.typeName(g.poolScalarType)
	stT := g.typeName(g.poolStructElemType)
	valExpr := g.poolStructElemType.placeAsValue("v", g.structs, g.unions...)
	g.wf(`fn pool_read_s(rows: ref []%s) -> i64 {
    var total: i64 = rows.len
    for i in 0..rows.len {
        print(rows[i])
        total += 1
    }
    return total
}

fn pool_touch_st(rows: mut []%s, v: %s) {
    if rows.len > 0 {
        rows[0] = %s
    }
}

fn pool_read_st(rows: ref []%s) -> i64 {
`, sT, stT, stT, valExpr, stT)
	g.emitPrintAll("rows", g.poolStructElemType, false, "    ")
	g.wf(`    return rows.len
}

fn pworld_step(w: mut PWorld, v: %s) {
    w.tag += 1
    if w.nums.rows.len < 3 {
        let h = insert(mut w.nums, v)
        match get(w.nums, h) {
            Some(x) {
                print(x)
            }
            None {}
        }
    }
    for i in 0..w.nums.rows.len {
        let h = handle_at(w.nums, i)
        match set(mut w.nums, h, v) {
            Some(prev) {
                print(prev)
            }
            None {}
        }
    }
}

fn pworld_peek(w: ref PWorld) {
    print(w.tag)
    print(w.items.rows.len)
    print(pool_read_s(w.nums.rows))
}

`, sT)
}

func (g *structGen) distinctLitPair(t genType) (string, string) {
	switch t.kind {
	case gkPrim:
		switch {
		case t.prim.name == "bool":
			return "false", "true"
		case t.prim.isFloat:
			return "1.0", "2.0"
		default:
			return "1", "2"
		}
	case gkVec:
		var fa, fb []string
		for i := 0; i < t.vecLen; i++ {
			fa = append(fa, fmt.Sprintf("%s: %d.0", vecFieldNames[i], i+1))
			fb = append(fb, fmt.Sprintf("%s: %d.0", vecFieldNames[i], i+5))
		}
		return fmt.Sprintf("Vec%d{%s}", t.vecLen, strings.Join(fa, ", ")),
			fmt.Sprintf("Vec%d{%s}", t.vecLen, strings.Join(fb, ", "))
	case gkLanes:
		if lanesTypes[t.lanesIdx].isInt {
			return "filled(1)", "filled(2)"
		}
		return "filled(1.0)", "filled(2.0)"
	case gkMask:
		return "filled(false)", "filled(true)"
	case gkArray, gkSoaArray:
		a, b := g.distinctLitPair(*t.elem)
		return fmt.Sprintf("filled(%s)", a), fmt.Sprintf("filled(%s)", b)
	case gkStruct:
		s := g.structs[t.structIdx]
		var fa, fb []string
		for _, f := range s.fields {
			a, b := g.distinctLitPair(f.typ)
			fa = append(fa, fmt.Sprintf("%s: %s", f.name, a))
			fb = append(fb, fmt.Sprintf("%s: %s", f.name, b))
		}
		return fmt.Sprintf("%s{%s}", s.name, strings.Join(fa, ", ")),
			fmt.Sprintf("%s{%s}", s.name, strings.Join(fb, ", "))
	default:
		unhandledKind("distinctLitPair", t.kind)
		return "", ""
	}
}

func (g *structGen) emitPoolMatchOpt(expr string, elemT genType, ind string) {
	pv := g.freshVar()
	g.cov[covMatchOption]++
	g.cov[covMatchArmUsed]++
	g.wf("%smatch %s {\n%s    Some(%s) {\n%s        print(\"some\")\n", ind, expr, ind, pv, ind)
	g.emitUseValue(pv, elemT, ind+"        ")
	g.wf("%s    }\n%s    None {\n%s        print(\"none\")\n%s    }\n%s}\n", ind, ind, ind, ind, ind)
}

const (
	poolArenaMargin = 256
	arenaBudgetMax  = 1 << 30 // 1 GiB (11.6)
)

type poolAllocReq struct {
	elem genType
	capN int
}

func (g *structGen) poolArenaCap(reqs ...poolAllocReq) int64 {
	var used int64
	for _, req := range reqs {
		sz, _ := req.elem.layout(g.structs, g.unions...)
		used = poolArenaStep(used, sz, int64(req.capN))
	}
	capBytes := used + poolArenaMargin
	if capBytes > arenaBudgetMax {
		panic(fmt.Sprintf("pool arena capacity %d exceeds 1 GiB limit (11.6)", capBytes))
	}
	return capBytes
}

func (g *structGen) emitPoolMain(scope []rVar) {
	ar := g.freshVar()
	sT := g.poolScalarType
	stT := g.poolStructElemType
	sName := g.typeName(sT)
	stName := g.typeName(stT)
	ind := "        "

	capS := 3 + g.rng.intn(3)
	capSt := 3 + g.rng.intn(3)
	capW := 4 + g.rng.intn(2)
	arCap := g.poolArenaCap(
		poolAllocReq{sT, capS},
		poolAllocReq{stT, capSt},
		poolAllocReq{stT, capW},
		poolAllocReq{sT, capW},
	)
	g.wf("    arena %s(%d) {\n", ar, arCap)

	// 1. Standalone scalar pool
	sv0, sv1 := g.distinctLitPair(sT)
	stv0, stv1 := g.distinctLitPair(stT)
	ps := g.freshVar()
	g.cov[covPoolScalar]++
	g.wf("%svar %s: Pool[%s] = alloc_pool(mut %s, %d)\n", ind, ps, sName, ar, capS)

	h0, h1 := g.freshVar(), g.freshVar()
	g.wf("%slet %s = insert(mut %s, %s)\n", ind, h0, ps, g.genExpr(scope, sT, 1, true).code)
	g.wf("%slet %s = insert(mut %s, %s)\n", ind, h1, ps, g.genExpr(scope, sT, 1, true).code)
	g.cov[covPoolInsert] += 2
	g.cov[covPoolHandleLocal] += 2

	hs := g.freshVar()
	g.wf("%svar %s: [3]Handle[%s] = zeroed()\n", ind, hs, sName)
	g.wf("%s%s[0] = %s\n%s%s[1] = %s\n", ind, hs, h0, ind, hs, h1)
	g.cov[covPoolHandleArray]++

	ha := g.freshVar()
	g.wf("%slet %s = handle_at(%s, 0)\n", ind, ha, ps)
	g.wf("%sprint(%s == %s[0])\n%sprint(%s[0] != %s[2])\n", ind, ha, hs, ind, hs, hs)
	g.cov[covPoolHandleAt]++

	// get live handle and stale zeroed handle
	g.cov[covPoolGet] += 2
	g.cov[covPoolStale]++
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s, %s[0])", ps, hs), sT, ind)
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s, %s[2])", ps, hs), sT, ind)

	// set live handle
	g.cov[covPoolSet]++
	nv := g.distinctExpr(ps+".rows[1]", sT, scope, ind)
	g.emitPoolMatchOpt(fmt.Sprintf("set(mut %s, %s[1], %s)", ps, hs, nv), sT, ind)

	// iterate over rows (20.1), including parenthesized forms and slice arg
	li := g.freshVar()
	g.cov[covPoolRowsIter]++
	g.wf("%sfor %s in 0..%s.rows.len {\n", ind, li, ps)
	g.wf("%s    print(%s.rows[%s])\n", ind, ps, li)
	row := fmt.Sprintf("%s.rows[%s]", ps, li)
	nr := g.distinctExpr(row, sT, scope, ind+"    ")
	g.wf("%s    %s = %s\n", ind, row, nr)
	g.wf("%s}\n", ind)
	g.wf("%sif (%s.rows).len > 0 {\n%s    print((%s.rows)[0])\n%s}\n", ind, ps, ind, ps, ind)
	g.cov[covPoolRowsSlice]++
	if g.rng.chance(1, 2) {
		g.wf("%sprint(pool_read_s((%s.rows)))\n", ind, ps)
	} else {
		g.wf("%sprint(pool_read_s(%s.rows))\n", ind, ps)
	}

	// Give rows distinct values before removing row 0, then verify moved row
	// value, handle_at(ps, 0), and get(ps, old moved handle) right after removal.
	g.wf("%s%s.rows[0] = select(%s.rows[0] == %s, %s, %s)\n", ind, ps, ps, sv0, sv1, sv0)
	if sT.isBool() {
		g.wf("%s%s.rows[1] = not %s.rows[0]\n", ind, ps, ps)
	} else {
		// A value that is neither that of row 0 nor the old one of row 1.
		sv2 := "3"
		if sT.prim.isFloat {
			sv2 = "3.0"
		}
		free := func(v string) string {
			return fmt.Sprintf("%s.rows[0] != %s and %s.rows[1] != %s", ps, v, ps, v)
		}
		g.wf("%s%s.rows[1] = select(%s, %s, select(%s, %s, %s))\n", ind, ps, free(sv0), sv0, free(sv1), sv1, sv2)
	}
	g.cov[covPoolRemove]++
	g.emitPoolMatchOpt(fmt.Sprintf("remove(mut %s, %s[0])", ps, hs), sT, ind)
	g.wf("%sprint(%s.rows.len)\n%sprint(handle_at(%s, 0) == %s[1])\n%sprint(%s.rows[0])\n", ind, ps, ind, ps, hs, ind, ps)
	g.cov[covPoolHandleAt]++
	g.cov[covPoolGet]++
	// The old bytes of the moved row still hold its value, so only a new value
	// shows that the handle finds the row's new place.
	g.wf("%s%s.rows[0] = select(%s.rows[0] == %s, %s, %s)\n", ind, ps, ps, sv0, sv1, sv0)
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s, %s[1])", ps, hs), sT, ind)
	g.cov[covPoolGet]++
	g.cov[covPoolSet]++
	g.cov[covPoolRemove]++
	g.cov[covPoolStale]++
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s, %s[0])", ps, hs), sT, ind)
	g.emitPoolMatchOpt(fmt.Sprintf("set(mut %s, %s[0], %s)", ps, hs, g.genExpr(scope, sT, 1, true).code), sT, ind)
	g.emitPoolMatchOpt(fmt.Sprintf("remove(mut %s, %s[0])", ps, hs), sT, ind)

	h2 := g.freshVar()
	g.wf("%slet %s = insert(mut %s, %s)\n", ind, h2, ps, g.genExpr(scope, sT, 1, true).code)
	g.wf("%sprint(%s != %s[0])\n", ind, h2, hs)
	g.wf("%sprint(pool_read_s(%s.rows))\n", ind, ps)
	g.cov[covPoolInsert]++
	g.cov[covPoolHandleLocal]++
	g.cov[covPoolRowsSlice]++
	g.cov[covPoolGet] += 2
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s, %s)", ps, h2), sT, ind)
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s, %s[0])", ps, hs), sT, ind)

	// 2. Standalone struct pool
	pst := g.freshVar()
	g.cov[covPoolStructElem]++
	g.wf("%svar %s: Pool[%s] = alloc_pool(mut %s, %d)\n", ind, pst, stName, ar, capSt)

	hst := g.freshVar()
	g.wf("%svar %s: [2]Handle[%s] = zeroed()\n", ind, hst, stName)
	g.wf("%s%s[0] = insert(mut %s, %s)\n", ind, hst, pst, g.genExpr(scope, stT, 1, true).code)
	g.wf("%s%s[1] = insert(mut %s, %s)\n", ind, hst, pst, stv1)
	g.cov[covPoolHandleArray]++
	g.cov[covPoolInsert] += 2

	g.cov[covPoolGet]++
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s, %s[0])", pst, hst), stT, ind)
	g.cov[covPoolSet]++
	g.emitPoolMatchOpt(fmt.Sprintf("set(mut %s, %s[1], %s)", pst, hst, stv0), stT, ind)

	g.cov[covPoolRowsIter]++
	g.emitPrintAll(pst+".rows", stT, false, ind)
	g.cov[covPoolRowsSlice] += 2
	g.wf("%spool_touch_st(mut %s.rows, %s)\n", ind, pst, stv1)
	g.wf("%sprint(pool_read_st(%s.rows))\n", ind, pst)

	// Two distinct rows, so that remove shows which one it takes.
	g.wf("%s%s.rows[0] = %s\n%s%s.rows[1] = %s\n", ind, pst, stv0, ind, pst, stv1)
	g.cov[covPoolRemove]++
	g.emitPoolMatchOpt(fmt.Sprintf("remove(mut %s, %s[0])", pst, hst), stT, ind)
	g.cov[covPoolHandleAt]++
	g.wf("%sprint(handle_at(%s, 0) == %s[1])\n", ind, pst, hst)
	g.emitPrintAll(pst+".rows", stT, false, ind)
	g.cov[covPoolGet]++
	g.wf("%s%s.rows[0] = %s\n", ind, pst, stv0)
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s, %s[1])", pst, hst), stT, ind)

	// 3. Pool struct PWorld (5.9, 20.2)
	pw := g.freshVar()
	tagInit := g.rng.intn(10)
	if g.rng.chance(1, 2) {
		g.cov[covPoolStructParen]++
		g.wf("%svar %s = (PWorld{items: alloc_pool(mut %s, %d), nums: alloc_pool(mut %s, %d), tag: %d, active: true})\n",
			ind, pw, ar, capW, ar, capW, tagInit)
	} else {
		g.cov[covPoolStructInit]++
		g.wf("%svar %s: PWorld = PWorld{items: alloc_pool(mut %s, %d), nums: alloc_pool(mut %s, %d), tag: %d, active: false}\n",
			ind, pw, ar, capW, ar, capW, tagInit)
	}
	wh0, wh1 := g.freshVar(), g.freshVar()
	g.wf("%slet %s = insert(mut %s.items, %s)\n", ind, wh0, pw, g.genExpr(scope, stT, 1, true).code)
	g.wf("%slet %s = insert(mut %s.nums, %s)\n", ind, wh1, pw, g.genExpr(scope, sT, 1, true).code)
	g.cov[covPoolInsert] += 2
	g.cov[covPoolHandleLocal] += 2

	// Cross-pool stale handle (wrong pool id): h0 and wh1 are both the first
	// insertion of their pools before any removal, so slot and generation match.
	g.cov[covPoolGet] += 2
	g.cov[covPoolStale]++
	g.cov[covMatchOption]++
	g.cov[covMatchArmIgnored]++
	cpv := g.freshVar()
	g.wf("%smatch get(%s.nums, %s) {\n%s    Some(%s) {\n%s        print(\"cross_some\")\n%s    }\n%s    None {\n%s        print(\"cross_none\")\n%s    }\n%s}\n",
		ind, pw, h0, ind, cpv, ind, ind, ind, ind, ind, ind)
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s.items, %s)", pw, wh0), stT, ind)

	pv := g.distinctExpr(pw+".nums.rows[0]", sT, scope, ind)
	g.wf("%spworld_step(mut %s, %s)\n", ind, pw, pv)
	g.wf("%spworld_peek(%s)\n", ind, pw)
	g.wf("%spool_touch_st(mut %s.items.rows, %s)\n", ind, pw, stv1)
	g.wf("%sprint(pool_read_st(%s.items.rows))\n", ind, pw)
	g.cov[covPoolRowsSlice] += 2

	li3 := g.freshVar()
	g.cov[covPoolRowsIter]++
	g.wf("%sfor %s in 0..%s.items.rows.len {\n", ind, li3, pw)
	lh := g.freshVar()
	g.wf("%s    let %s = handle_at(%s.items, %s)\n", ind, lh, pw, li3)
	g.cov[covPoolHandleAt]++
	g.cov[covPoolGet]++
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s.items, %s)", pw, lh), stT, ind+"    ")
	g.wf("%s}\n", ind)

	g.cov[covPoolRemove]++
	g.emitPoolMatchOpt(fmt.Sprintf("remove(mut %s.nums, %s)", pw, wh1), sT, ind)
	g.cov[covPoolGet]++
	g.emitPoolMatchOpt(fmt.Sprintf("get(%s.nums, %s)", pw, wh1), sT, ind)

	g.wf("    }\n")
}

func (g *structGen) emitPoolHazardMain(scope []rVar) {
	ar := g.freshVar()
	g.wf("    defer print(99999)\n")
	g.cov[covDeferFn]++
	switch g.poolHazard {
	case 0: // R0506: insert into a full pool
		g.cov[covPoolStopFull]++
		capN := g.rng.intn(3)
		if g.rng.chance(1, 2) {
			arCap := g.poolArenaCap(poolAllocReq{g.poolScalarType, capN})
			g.wf("    arena %s(%d) {\n", ar, arCap)
			p := g.freshVar()
			g.cov[covPoolScalar]++
			g.wf("        var %s: Pool[%s] = alloc_pool(mut %s, %d)\n", p, g.typeName(g.poolScalarType), ar, capN)
			for i := 0; i < capN; i++ {
				h := g.freshVar()
				g.wf("        let %s = insert(mut %s, %s)\n", h, p, g.genExpr(scope, g.poolScalarType, 1, true).code)
				g.cov[covPoolInsert]++
				g.cov[covPoolHandleLocal]++
			}
			hOver := g.freshVar()
			g.recordStopLine(fmt.Sprintf("        let %s = insert(mut %s, %s)\n", hOver, p, g.genExpr(scope, g.poolScalarType, 1, true).code), "insert")
			g.wf("        print(%s == %s)\n", hOver, hOver)
		} else {
			arCap := g.poolArenaCap(
				poolAllocReq{g.poolStructElemType, capN},
				poolAllocReq{g.poolScalarType, 2},
			)
			g.wf("    arena %s(%d) {\n", ar, arCap)
			pw := g.freshVar()
			g.cov[covPoolStructInit]++
			g.cov[covPoolStructElem]++
			g.cov[covPoolScalar]++
			g.wf("        var %s: PWorld = PWorld{items: alloc_pool(mut %s, %d), nums: alloc_pool(mut %s, 2), tag: 0, active: true}\n", pw, ar, capN, ar)
			for i := 0; i < capN; i++ {
				h := g.freshVar()
				g.wf("        let %s = insert(mut %s.items, %s)\n", h, pw, g.genExpr(scope, g.poolStructElemType, 1, true).code)
				g.cov[covPoolInsert]++
				g.cov[covPoolHandleLocal]++
			}
			hOver := g.freshVar()
			g.recordStopLine(fmt.Sprintf("        let %s = insert(mut %s.items, %s)\n", hOver, pw, g.genExpr(scope, g.poolStructElemType, 1, true).code), "insert")
			g.wf("        print(%s == %s)\n", hOver, hOver)
		}
		g.wf("    }\n")
	case 1: // R0201: handle_at out of range
		g.cov[covPoolStopHandleAt]++
		arCap := g.poolArenaCap(poolAllocReq{g.poolScalarType, 4})
		g.wf("    arena %s(%d) {\n", ar, arCap)
		p := g.freshVar()
		g.cov[covPoolScalar]++
		g.wf("        var %s: Pool[%s] = alloc_pool(mut %s, 4)\n", p, g.typeName(g.poolScalarType), ar)
		nIns := g.rng.intn(3)
		for i := 0; i < nIns; i++ {
			h := g.freshVar()
			g.wf("        let %s = insert(mut %s, %s)\n", h, p, g.genExpr(scope, g.poolScalarType, 1, true).code)
			g.cov[covPoolInsert]++
			g.cov[covPoolHandleLocal]++
		}
		badIdx := fmt.Sprintf("%s.rows.len", p)
		if g.rng.chance(1, 2) {
			badIdx = "-1"
		}
		hb := g.freshVar()
		g.cov[covPoolHandleAt]++
		g.recordStopLine(fmt.Sprintf("        let %s = handle_at(%s, %s)\n", hb, p, badIdx), "handle_at")
		g.wf("        print(%s == %s)\n", hb, hb)
		g.wf("    }\n")
	case 2: // R0201: p.rows[i] out of range
		g.cov[covPoolStopRowsOOB]++
		arCap := g.poolArenaCap(poolAllocReq{g.poolScalarType, 4})
		g.wf("    arena %s(%d) {\n", ar, arCap)
		p := g.freshVar()
		g.cov[covPoolScalar]++
		g.wf("        var %s: Pool[%s] = alloc_pool(mut %s, 4)\n", p, g.typeName(g.poolScalarType), ar)
		if g.rng.chance(1, 2) {
			h := g.freshVar()
			g.wf("        let %s = insert(mut %s, %s)\n", h, p, g.genExpr(scope, g.poolScalarType, 1, true).code)
			g.cov[covPoolInsert]++
			g.cov[covPoolHandleLocal]++
		}
		badIdx := fmt.Sprintf("%s.rows.len", p)
		if g.rng.chance(1, 2) {
			badIdx = "-1"
		}
		g.recordStopLine(fmt.Sprintf("        print(%s.rows[%s])\n", p, badIdx), "[")
		g.wf("    }\n")
	case 3: // R0501: alloc_pool with negative capacity
		g.cov[covPoolStopNegCap]++
		arCap := g.poolArenaCap(poolAllocReq{g.poolScalarType, 4})
		g.wf("    arena %s(%d) {\n", ar, arCap)
		p := g.freshVar()
		neg := -(1 + g.rng.intn(5))
		g.cov[covPoolScalar]++
		g.recordStopLine(fmt.Sprintf("        var %s: Pool[%s] = alloc_pool(mut %s, %d)\n", p, g.typeName(g.poolScalarType), ar, neg), "alloc_pool")
		g.wf("        print(%s.rows.len)\n", p)
		g.wf("    }\n")
	case 4: // R0503: alloc_pool does not fit in arena
		g.cov[covPoolStopNoFit]++
		if g.rng.chance(1, 2) {
			g.wf("    arena %s(79) {\n", ar)
			p := g.freshVar()
			g.cov[covPoolScalar]++
			g.recordStopLine(fmt.Sprintf("        var %s: Pool[i64] = alloc_pool(mut %s, 4)\n", p, ar), "alloc_pool")
			g.wf("        print(%s.rows.len)\n", p)
			g.wf("    }\n")
		} else {
			g.wf("    arena %s(40) {\n", ar)
			p := g.freshVar()
			g.cov[covPoolStructElem]++
			g.recordStopLine(fmt.Sprintf("        var %s: Pool[%s] = alloc_pool(mut %s, 4)\n", p, g.typeName(g.poolStructElemType), ar), "alloc_pool")
			g.wf("        print(%s.rows.len)\n", p)
			g.wf("    }\n")
		}
	}
}

func (g *structGen) collectPrintItems(expr string, t genType, ind string, out *[]string) {
	saved := g.buf
	g.buf = strings.Builder{}
	g.emitPrintFieldsRaw(expr, t, ind, out)
	g.buf = saved
}

func (g *structGen) emitPrintFieldsRaw(expr string, t genType, ind string, out *[]string) {
	switch t.kind {
	case gkPrim:
		*out = append(*out, fmt.Sprintf("%sprint(%s)\n", ind, expr))
	case gkVec:
		for i := 0; i < t.vecLen; i++ {
			*out = append(*out, fmt.Sprintf("%sprint(%s.%s)\n", ind, expr, vecFieldNames[i]))
		}
	case gkLanes:
		for i := 0; i < lanesTypes[t.lanesIdx].lanes; i++ {
			*out = append(*out, fmt.Sprintf("%sprint(%s[%d])\n", ind, expr, i))
		}
	case gkMask:
		for i := 0; i < maskTypes[t.maskIdx].lanes; i++ {
			*out = append(*out, fmt.Sprintf("%sprint(%s[%d])\n", ind, expr, i))
		}
	case gkStruct:
		for _, f := range g.structs[t.structIdx].fields {
			g.emitPrintFieldsRaw(expr+"."+f.name, f.typ, ind, out)
		}
	case gkArray, gkSoaArray:
		if t.arrLen == 0 {
			*out = append(*out, fmt.Sprintf("%sprint(%s.len)\n", ind, expr))
			return
		}
		g.emitPrintFieldsRaw(expr+"[0]", *t.elem, ind, out)
		if t.arrLen > 1 {
			g.emitPrintFieldsRaw(fmt.Sprintf("%s[%d]", expr, t.arrLen-1), *t.elem, ind, out)
		}
	case gkUnion, gkOption, gkResult:
		g.buf.Reset()
		g.emitUseValue(expr, t, ind)
		*out = append(*out, g.buf.String())
	default:
		unhandledKind("emitPrintFields", t.kind)
	}
}

// maxPrintBlockSize is the largest number of leaves that one helper function prints.
const maxPrintBlockSize = 64

// printHelperMin is the number of leaves from which a value is printed by helper
// functions, so that values printed one after the other stay within the bound.
const printHelperMin = maxPrintBlockSize/4 + 1

// emitPrintVia prints the leaves of the value inline: in place if there are few,
// else through helper functions of at most maxPrintBlockSize leaves each, one set
// for each key. Long bodies take Clang with a sanitizer minutes (#957).
func (g *structGen) emitPrintVia(key, params, helperExpr, args, inline string, t genType, ind string) {
	var items []string
	savedSeq := g.varSeq
	g.collectPrintItems(inline, t, ind, &items)
	if len(items) < printHelperMin {
		for _, s := range items {
			g.buf.WriteString(s)
		}
		return
	}
	g.varSeq = savedSeq
	if g.printHelperSeen == nil {
		g.printHelperSeen = make(map[string][]string)
	}
	fns, ok := g.printHelperSeen[key]
	if !ok {
		items = nil
		g.collectPrintItems(helperExpr, t, "    ", &items)
		for chunk := range slices.Chunk(items, maxPrintBlockSize) {
			name := fmt.Sprintf("pr_%d_%d", len(g.printHelperSeen), len(fns))
			fns = append(fns, name)
			fmt.Fprintf(&g.printHelpers, "fn %s(%s) {\n%s}\n\n", name, params, strings.Join(chunk, ""))
		}
		g.printHelperSeen[key] = fns
	}
	for _, fn := range fns {
		g.wf("%s%s(%s)\n", ind, fn, args)
	}
}

func (g *structGen) emitPrintFields(expr string, t genType, ind string) {
	tName := g.typeName(t)
	g.emitPrintVia("val_"+tName, "x: ref "+tName, "x", expr, expr, t, ind)
}

func (g *structGen) emitPrintSoaElem(seq, idxExpr string, elemT genType, ind string) {
	tName := g.typeName(elemT)
	g.emitPrintVia("soaat_"+tName, "xs: ref soa []"+tName+", i: i64", "xs[i]", seq+", "+idxExpr, fmt.Sprintf("%s[%s]", seq, idxExpr), elemT, ind)
}

func (g *structGen) emitMutFieldBody(name string, t genType, ind string) {
	switch t.kind {
	case gkPrim:
		switch {
		case t.isBool():
			g.wf("%s%s = not %s\n", ind, name, name)
		case t.isFloat():
			g.wf("%s%s += 1.25\n", ind, name)
		default:
			g.wf("%s%s = wrapping_add(%s, 1)\n", ind, name, name)
		}
	case gkVec:
		parts := make([]string, t.vecLen)
		for i := range parts {
			parts[i] = fmt.Sprintf("%s: 0.5", vecFieldNames[i])
		}
		g.wf("%s%s %s Vec%d{%s}\n", ind, name, []string{"+=", "-="}[g.rng.intn(2)], t.vecLen, strings.Join(parts, ", "))
	case gkLanes:
		if lanesTypes[t.lanesIdx].isInt {
			g.wf("%s%s = wrapping_add(%s, filled(1))\n", ind, name, name)
		} else {
			g.wf("%s%s += filled(1.25)\n", ind, name)
		}
	case gkMask:
		g.wf("%s%s = ~%s\n", ind, name, name)
	case gkArray, gkSoaArray:
		if t.arrLen > 0 {
			g.emitMutFieldBody(name+"[0]", *t.elem, ind)
		}
	case gkStruct:
		f0 := g.structs[t.structIdx].fields[0]
		g.emitMutFieldBody(name+"."+f0.name, f0.typ, ind)
	case gkUnion, gkOption, gkResult:
		g.wf("%s%s = zeroed()\n", ind, name)
	default:
		unhandledKind("emitMutFieldBody", t.kind)
	}
}

func (g *structGen) canSeedByIndex(t genType) bool {
	switch t.kind {
	case gkPrim, gkVec, gkLanes, gkMask:
		return true
	case gkArray, gkSoaArray:
		return t.arrLen > 0 && g.canSeedByIndex(*t.elem)
	case gkStruct:
		fs := g.structs[t.structIdx].fields
		return len(fs) > 0 && g.canSeedByIndex(fs[0].typ)
	case gkUnion, gkOption, gkResult:
		return false
	default:
		unhandledKind("canSeedByIndex", t.kind)
		return false
	}
}

func (g *structGen) emitIndexMutField(name string, t genType, idxVar, baseVar, ind string) {
	switch t.kind {
	case gkPrim:
		switch {
		case t.isBool():
			g.wf("%sif ((%s + %s) & 1) == 1 {\n%s    %s = not %s\n%s}\n", ind, idxVar, baseVar, ind, name, name, ind)
		case t.isFloat():
			g.wf("%s%s += %s(%s + %s) + 0.25\n", ind, name, t.prim.name, idxVar, baseVar)
		case t.prim.name == "i64":
			g.wf("%s%s = wrapping_add(%s, %s + %s)\n", ind, name, name, idxVar, baseVar)
		default:
			g.wf("%s%s = wrapping_add(%s, %s(%s + %s))\n", ind, name, name, t.prim.name, idxVar, baseVar)
		}
	case gkVec:
		parts := make([]string, t.vecLen)
		for i := range parts {
			parts[i] = fmt.Sprintf("%s: f32(%s + %s) + %.1f", vecFieldNames[i], idxVar, baseVar, float64(i)+0.5)
		}
		g.wf("%s%s += Vec%d{%s}\n", ind, name, t.vecLen, strings.Join(parts, ", "))
	case gkLanes:
		lt := lanesTypes[t.lanesIdx]
		if lt.isInt {
			g.wf("%s%s = wrapping_add(%s, filled(%s(%s + %s)))\n", ind, name, name, lt.elem, idxVar, baseVar)
		} else {
			g.wf("%s%s += filled(%s(%s + %s) + 0.25)\n", ind, name, lt.elem, idxVar, baseVar)
		}
	case gkMask:
		g.wf("%sif ((%s + %s) & 1) == 1 {\n%s    %s = ~%s\n%s}\n", ind, idxVar, baseVar, ind, name, name, ind)
	case gkArray, gkSoaArray:
		if t.arrLen > 0 {
			g.emitIndexMutField(name+"[0]", *t.elem, idxVar, baseVar, ind)
		}
	case gkStruct:
		f0 := g.structs[t.structIdx].fields[0]
		g.emitIndexMutField(name+"."+f0.name, f0.typ, idxVar, baseVar, ind)
	case gkUnion, gkOption, gkResult:
		g.wf("%s%s = zeroed()\n", ind, name)
	default:
		unhandledKind("emitIndexMutField", t.kind)
	}
}

// emitPrintAll prints every element of seq as emitPrintFields does, which shows
// the first and the last element of an array inside it.
func (g *structGen) emitPrintAll(seq string, elemT genType, isSoa bool, ind string) {
	li := g.freshVar()
	g.wf("%sfor %s in 0..%s.len {\n", ind, li, seq)
	if isSoa {
		// Loops that read columns directly stay in the programs for wide elements too.
		var items []string
		savedSeq := g.varSeq
		g.collectPrintItems(fmt.Sprintf("%s[%s]", seq, li), elemT, ind+"    ", &items)
		g.varSeq = savedSeq
		if n := len(items); n >= printHelperMin {
			g.buf.WriteString(items[0] + items[n/2] + items[n-1])
		}
		// An element of columns cannot be lent as a whole.
		g.emitPrintSoaElem(seq, li, elemT, ind+"    ")
	} else {
		g.emitPrintFields(fmt.Sprintf("%s[%s]", seq, li), elemT, ind+"    ")
	}
	g.wf("%s}\n", ind)
}

// distinctExpr returns a random value for place. If t is primitive, it differs
// from the value that place holds, unless both are NaN, and is a variable,
// whose declaration is written here: a call that borrows place cannot also read
// it (E5009). A value of another type can be equal to that of place, so a write
// of it is not always visible in the output.
func (g *structGen) distinctExpr(place string, t genType, scope []rVar, ind string) string {
	if t.kind == gkMask {
		w := g.freshVar()
		g.wf("%slet %s: %s = ~%s\n", ind, w, g.typeName(t), place)
		return w
	}
	e := g.genExpr(scope, t, 1, true).code
	if t.kind == gkLanes {
		v, w := g.freshVar(), g.freshVar()
		g.wf("%slet %s: %s = %s\n", ind, v, g.typeName(t), e)
		if lanesTypes[t.lanesIdx].isInt {
			g.wf("%slet %s: %s = select(%s == %s, wrapping_add(%s, filled(1)), %s)\n", ind, w, g.typeName(t), place, v, v, v)
		} else {
			g.wf("%slet %s: %s = select(%s == %s, %s + filled(1.0), %s)\n", ind, w, g.typeName(t), place, v, v, v)
		}
		return w
	}
	if t.kind != gkPrim {
		return e
	}
	a, b := g.distinctLitPair(t)
	v, w := g.freshVar(), g.freshVar()
	g.wf("%slet %s: %s = %s\n", ind, v, g.typeName(t), e)
	g.wf("%slet %s: %s = select(%s == %s, select(%s == %s, %s, %s), %s)\n", ind, w, g.typeName(t), place, v, v, a, b, a, v)
	return w
}

func (g *structGen) randMidIdx(n int) int {
	if n >= 3 {
		return 1 + g.rng.intn(n-2)
	}
	return g.rng.intn(n)
}

func (g *structGen) emitVecHelper() {
	v2T := genType{kind: gkVec, vecLen: 2}
	v3T := genType{kind: gkVec, vecLen: 3}
	v4T := genType{kind: gkVec, vecLen: 4}
	g.wf("fn vec_ops_check(va_in: Vec2, vb_in: Vec3, vc_in: Vec4, s: f32, f32_in: f32, f64_in: f64) {\n")
	g.wf("    var va: Vec2 = va_in\n")
	g.wf("    var vb: Vec3 = vb_in\n")
	g.wf("    var vc: Vec4 = vc_in\n")
	g.wf("    va += Vec2{x: 1.5, y: -0.5}\n")
	g.wf("    va -= va.xx\n")
	g.wf("    vb *= s\n")
	g.wf("    vc /= 2.0\n")
	g.wf("    let v3r: Vec3 = s * vb + (-vb) / 4.0\n")
	g.wf("    let sw2: Vec2 = vb.%s\n", g.randSwizzle(3, 2))
	g.wf("    let sw3: Vec3 = va.%s\n", g.randSwizzle(2, 3))
	g.wf("    let sw4: Vec4 = vc.%s\n", g.randSwizzle(4, 4))
	g.wf("    let cr: Vec3 = cross(vb, sw3)\n")
	g.wf("    print(dot(va, sw2))\n")
	g.wf("    print(dot(vb, cr))\n")
	g.wf("    print(dot(vc, sw4))\n")
	g.wf("    let r32: f32 = sqrt(f32_in)\n")
	g.wf("    let r64: f64 = sqrt(f64_in)\n")
	g.wf("    print(r32)\n    print(r64)\n")
	g.emitPrintFields("va", v2T, "    ")
	g.emitPrintFields("v3r", v3T, "    ")
	g.emitPrintFields("cr", v3T, "    ")
	g.emitPrintFields("sw4", v4T, "    ")
	g.wf("}\n\n")
}

func (g *structGen) emitVecMain(scope []rVar) {
	v2T := genType{kind: gkVec, vecLen: 2}
	v3T := genType{kind: gkVec, vecLen: 3}
	v4T := genType{kind: gkVec, vecLen: 4}
	f32T := genType{kind: gkPrim, prim: floatPrims[0]}
	f64T := genType{kind: gkPrim, prim: floatPrims[1]}

	va, vb, vc := g.freshVar(), g.freshVar(), g.freshVar()
	s, a32, a64 := g.freshVar(), g.freshVar(), g.freshVar()
	g.wf("    let %s: Vec2 = %s\n", va, g.genVecExpr(scope, v2T, 1, true).code)
	g.wf("    let %s: Vec3 = %s\n", vb, g.genVecExpr(scope, v3T, 1, true).code)
	g.wf("    let %s: Vec4 = %s\n", vc, g.genVecExpr(scope, v4T, 1, true).code)
	g.wf("    let %s: f32 = %s\n", s, g.genFloatExpr(scope, f32T, 1, true).code)
	g.wf("    let %s: f32 = %s\n", a32, g.genFloatExpr(scope, f32T, 1, true).code)
	g.wf("    let %s: f64 = %s\n", a64, g.genFloatExpr(scope, f64T, 1, true).code)
	g.wf("    vec_ops_check(%s, %s, %s, %s, %s, %s)\n", va, vb, vc, s, a32, a64)
}

func (g *structGen) emitSoaHelpers() {
	st := g.structs[g.soaStructIdx]
	elemT := genType{kind: gkStruct, structIdx: g.soaStructIdx}
	eName := st.name
	f0 := st.fields[0]

	g.wf("fn soa_seed(cols: mut soa []%s, base: i64) {\n", eName)
	g.wf("    for i in 0..cols.len {\n")
	nf := len(st.fields)
	firstIdx := -1
	for j := 0; j < nf; j++ {
		if g.canSeedByIndex(st.fields[j].typ) {
			firstIdx = j
			break
		}
	}
	if firstIdx < 0 {
		firstIdx = 0
	}
	lastIdx := -1
	for j := nf - 1; j >= 0; j-- {
		if g.canSeedByIndex(st.fields[j].typ) {
			lastIdx = j
			break
		}
	}
	if lastIdx < 0 {
		lastIdx = nf - 1
	}
	g.emitIndexMutField("cols[i]."+st.fields[firstIdx].name, st.fields[firstIdx].typ, "i", "base", "        ")
	if lastIdx-firstIdx > 1 {
		var midSeedable []int
		for j := firstIdx + 1; j < lastIdx; j++ {
			if g.canSeedByIndex(st.fields[j].typ) {
				midSeedable = append(midSeedable, j)
			}
		}
		var midIdx int
		if len(midSeedable) > 0 {
			midIdx = midSeedable[g.rng.intn(len(midSeedable))]
		} else {
			midIdx = firstIdx + 1 + g.rng.intn(lastIdx-firstIdx-1)
		}
		g.emitIndexMutField("cols[i]."+st.fields[midIdx].name, st.fields[midIdx].typ, "i", "base", "        ")
	}
	if lastIdx != firstIdx {
		g.emitIndexMutField("cols[i]."+st.fields[lastIdx].name, st.fields[lastIdx].typ, "i", "base", "        ")
	}
	g.wf("    }\n")
	g.wf("}\n\n")

	g.wf("@noalloc\n")
	g.wf("fn soa_sum_len(cols: ref soa []%s) -> i64 {\n", eName)
	g.wf("    var total: i64 = cols.len\n")
	g.wf("    for i in 0..cols.len {\n")
	g.wf("        total += 1\n")
	g.emitPrintFields("cols[i]."+f0.name, f0.typ, "        ")
	g.wf("    }\n")
	g.wf("    return total\n")
	g.wf("}\n\n")

	g.wf("fn soa_step(cols: mut soa []%s, init: %s) {\n", eName, eName)
	g.wf("    for i in 0..cols.len {\n")
	g.emitMutFieldBody("cols[i]."+f0.name, f0.typ, "        ")
	g.wf("    }\n")
	g.wf("    if cols.len > 0 {\n")
	g.wf("        cols[0] = %s\n", elemT.placeAsValue("init", g.structs, g.unions...))
	g.wf("    }\n")
	g.wf("}\n\n")

	g.wf("fn soa_mut_f0(x: mut %s) {\n", g.typeName(f0.typ))
	g.emitMutFieldBody("x", f0.typ, "    ")
	g.wf("}\n\n")

	if len(st.fields) >= 2 {
		f1 := st.fields[1]
		g.wf("fn soa_borrow_pair(a: mut %s, b: ref %s) {\n", g.typeName(f0.typ), g.typeName(f1.typ))
		g.emitMutFieldBody("a", f0.typ, "    ")
		g.emitPrintFields("b", f1.typ, "    ")
		g.wf("}\n\n")
	}

	g.wf("fn soa_copy_between(dst: mut soa []%s, src: ref soa []%s) {\n", eName, eName)
	g.wf("    if dst.len > 0 and src.len > 0 {\n")
	g.wf("        dst[0] = %s\n", elemT.placeAsValue("src[src.len - 1]", g.structs, g.unions...))
	g.wf("    }\n")
	g.wf("}\n\n")

	g.wf("@noalloc\n")
	g.wf("fn soa_col_touch(xs: mut []%s) {\n", g.typeName(f0.typ))
	g.wf("    for i in 0..xs.len {\n")
	g.emitMutFieldBody("xs[i]", f0.typ, "        ")
	g.wf("    }\n")
	g.wf("}\n\n")

	g.wf("@noalloc\n")
	g.wf("fn soa_col_read(xs: ref []%s) -> i64 {\n", g.typeName(f0.typ))
	g.wf("    for i in 0..xs.len {\n")
	g.emitPrintFields("xs[i]", f0.typ, "        ")
	g.wf("    }\n")
	g.wf("    return xs.len\n")
	g.wf("}\n\n")
}

// emitLanesHelper emits a @noalloc helper exercising elem lanes (4 and 8 wide),
// boolx4/boolx8, load4/8, store4/8, mask ops, any_of/all_of/count_of,
// cross-element select (4 and 8 wide), float NaN comparisons, and integer
// checked/bitwise/shift/wrapping ops (28, 29, 36).
func (g *structGen) emitLanesHelper(fnName, elem string, exported bool) {
	elems := []string{"f32", "i32", "u32", "f64"}
	l4 := lanesTypeForElemAndWidth(elem, 4)
	l8 := lanesTypeForElemAndWidth(elem, 8)

	var others []string
	for _, e := range elems {
		if e != elem {
			others = append(others, e)
		}
	}
	otherElem := others[g.rng.intn(len(others))]
	o4 := lanesTypeForElemAndWidth(otherElem, 4)
	o8 := lanesTypeForElemAndWidth(otherElem, 8)

	cmpOps := []string{"==", "!=", "<", "<=", ">", ">="}
	maskOps := []string{"&", "|"}
	maskAssignOps := []string{"&=", "|="}
	cmp1 := cmpOps[g.rng.intn(len(cmpOps))]
	cmp2 := cmpOps[g.rng.intn(len(cmpOps))]
	cmp3 := cmpOps[g.rng.intn(len(cmpOps))]
	cmp4 := cmpOps[g.rng.intn(len(cmpOps))]
	cmpO4 := cmpOps[g.rng.intn(len(cmpOps))]
	cmpO8 := cmpOps[g.rng.intn(len(cmpOps))]
	mOp1 := maskOps[g.rng.intn(len(maskOps))]
	mOp2 := maskOps[g.rng.intn(len(maskOps))]
	maOp := maskAssignOps[g.rng.intn(len(maskAssignOps))]
	off4 := g.rng.intn(l8.lanes - l4.lanes + 1)
	idx4 := g.rng.intn(l4.lanes)
	idx8 := g.rng.intn(l8.lanes)

	uTypes := []string{"u8", "u16", "u32", "u64"}
	goodAmts := []int{0, 1, 5, 13, 31}
	var shrTy1, shrTy2, shlTy string
	var shrAmt1, shrAmt2Init, shrAmt2, shlAmtInit, shlAmt int
	if l4.isInt {
		shrTy1 = uTypes[g.rng.intn(len(uTypes))]
		shrTy2 = uTypes[g.rng.intn(len(uTypes))]
		shlTy = uTypes[g.rng.intn(len(uTypes))]
		shrAmt1 = goodAmts[g.rng.intn(len(goodAmts))]
		shrAmt2Init = goodAmts[g.rng.intn(len(goodAmts))]
		shrAmt2 = goodAmts[g.rng.intn(len(goodAmts))]
		if shrAmt2 == shrAmt2Init {
			shrAmt2 = goodAmts[(g.rng.intn(len(goodAmts)-1)+1)%len(goodAmts)]
			if shrAmt2 == shrAmt2Init {
				shrAmt2 = 31 - shrAmt2Init
			}
		}
		shlAmtInit = goodAmts[g.rng.intn(len(goodAmts))]
		shlAmt = goodAmts[g.rng.intn(len(goodAmts))]
		g.lanesShrAmt = shrAmt1
	}

	g.wf("@noalloc\n")
	if l4.isInt {
		g.wf("fn %s(xs: mut []%s, ys: ref []%s, scale: %s, sh_p: %s) -> i64 {\n", fnName, l4.elem, l4.elem, l4.elem, shrTy1)
	} else if exported {
		g.wf("export \"chi_%s\" fn %s(xs: mut []%s, ys: ref []%s, scale: %s) -> i64 {\n", fnName, fnName, l4.elem, l4.elem, l4.elem)
	} else {
		g.wf("fn %s(xs: mut []%s, ys: ref []%s, scale: %s) -> i64 {\n", fnName, l4.elem, l4.elem, l4.elem)
	}
	g.wf("    let a4: %s = load%d(xs, %d)\n", l4.name, l4.lanes, off4)
	g.wf("    let b4: %s = load%d(ys, %d)\n", l4.name, l4.lanes, off4)
	g.wf("    let s4: %s = filled(scale)\n", l4.name)
	g.wf("    let z4: %s = zeroed()\n", l4.name)

	// Make 4- and 8-lane masks from lanes of another element type for cross-type
	// select (28.5, 36.2). At least one lane's top bits differ between ox and oy.
	var ox4Init, oy4Init, ox8Init, oy8Init string
	switch otherElem {
	case "f32", "f64":
		ox4Init = "[1.0, -2.0, 3.5, 0.5]"
		oy4Init = "[0.5, 1.0, 3.5, -2.0]"
		ox8Init = "[1.0, -2.0, 3.5, 0.5, -4.0, 0.0, 2.25, -0.5]"
		oy8Init = "[0.5, 1.0, 3.5, -2.0, -1.0, 0.0, -2.25, 0.5]"
	case "i32":
		ox4Init = "[-2147483648, 0, 7, 2147483647]"
		oy4Init = "[1, 0, 5, -2147483647]"
		ox8Init = "[-2147483648, 0, 7, 2147483647, -5, 12, -1, 100]"
		oy8Init = "[1, 0, 5, -2147483647, -5, -12, 1, 99]"
	case "u32":
		ox4Init = "[0, 12, 4294967295, 7]"
		oy4Init = "[1, 12, 1, 2147483648]"
		ox8Init = "[0, 12, 4294967295, 7, 2147483648, 5, 300, 4294967294]"
		oy8Init = "[1, 12, 1, 2147483648, 2147483647, 5, 300, 0]"
	}
	g.wf("    let ox4: [4]%s = %s\n", o4.elem, ox4Init)
	g.wf("    let oy4: [4]%s = %s\n", o4.elem, oy4Init)
	g.wf("    let om4: %s = load4(ox4, 0) %s load4(oy4, 0)\n", o4.mask, cmpO4)
	g.wf("    let ox8: [8]%s = %s\n", o8.elem, ox8Init)
	g.wf("    let oy8: [8]%s = %s\n", o8.elem, oy8Init)
	g.wf("    let om8: %s = load8(ox8, 0) %s load8(oy8, 0)\n", o8.mask, cmpO8)

	if !l4.isInt {
		arithOps := []string{"+", "-", "*", "/"}
		assignOps := []string{"+=", "-=", "*=", "/="}
		consts := []string{"0.25", "0.5", "1.5", "2.0"}
		rot := g.index / 2
		pickPair := func(a, b string) (string, string) {
			if g.rng.chance(1, 2) {
				return a, b
			}
			return b, a
		}
		var op4a, op4b, aOp4a, aOp4b string
		var op8a, op8b, aOp8a, aOp8b string
		if rot%2 == 0 {
			op4a, op4b = pickPair("/", "+")
			aOp4a, aOp4b = pickPair("+=", "/=")
			op8a, op8b = pickPair("/", "+")
			aOp8a, aOp8b = pickPair("+=", "/=")
		} else {
			op4a, op4b = pickPair("*", "-")
			aOp4a, aOp4b = pickPair("-=", "*=")
			op8a, op8b = pickPair("*", "-")
			aOp8a, aOp8b = pickPair("-=", "*=")
		}
		aVal4a := consts[g.rng.intn(len(consts))]
		aVal4b := consts[g.rng.intn(len(consts))]
		aVal8a := consts[g.rng.intn(len(consts))]
		aVal8b := consts[g.rng.intn(len(consts))]
		fOp4a := arithOps[g.rng.intn(len(arithOps))]
		fOp4b := arithOps[g.rng.intn(len(arithOps))]
		fAOp4 := assignOps[g.rng.intn(len(assignOps))]
		fAVal4 := consts[g.rng.intn(len(consts))]
		fOp8a := arithOps[g.rng.intn(len(arithOps))]
		fOp8b := arithOps[g.rng.intn(len(arithOps))]
		fAOp8 := assignOps[g.rng.intn(len(assignOps))]
		fAVal8 := consts[g.rng.intn(len(consts))]
		op8c := arithOps[g.rng.intn(len(arithOps))]
		op8d := arithOps[g.rng.intn(len(arithOps))]

		g.wf("    var r4: %s = (a4 %s s4) %s b4\n", l4.name, op4a, op4b)
		g.wf("    r4 %s filled(%s)\n", aOp4a, aVal4a)
		g.wf("    r4 %s filled(%s)\n", aOp4b, aVal4b)
		g.wf("    let d4: %s = (a4 %s s4) %s b4\n", l4.name, fOp4a, fOp4b)
		g.wf("    var f4: %s = d4\n", l4.name)
		g.wf("    f4 %s filled(%s)\n", fAOp4, fAVal4)
		g.wf("    let m4: %s = r4 %s b4\n", l4.mask, cmp1)
		g.wf("    let n4: %s = (a4 %s z4) %s ~m4\n", l4.mask, cmp2, mOp1)
		g.wf("    let neg4: %s = -r4\n", l4.name)
		g.wf("    let sq4: %s = sqrt(select(r4 >= z4, r4, neg4))\n", l4.name)
		g.wf("    let c4: %s = select(om4, select(m4 %s n4, sq4, b4), r4 + filled(0.5))\n", l4.name, mOp2)
		g.wf("    for k in 0..4 {\n")
		g.wf("        print(r4[k])\n")
		g.wf("        print(neg4[k])\n")
		g.wf("        print(sq4[k])\n")
		g.wf("        print(d4[k])\n")
		g.wf("        print(f4[k])\n")
		g.wf("    }\n")
		g.wf("    store%d(mut xs, %d, c4)\n", l4.lanes, off4)
		g.wf("    let a8: %s = load%d(xs, 0)\n", l8.name, l8.lanes)
		g.wf("    let b8: %s = load%d(ys, 0)\n", l8.name, l8.lanes)
		g.wf("    let s8: %s = filled(scale)\n", l8.name)
		g.wf("    let z8: %s = zeroed()\n", l8.name)
		g.wf("    var r8: %s = (a8 %s s8) %s b8\n", l8.name, op8a, op8b)
		g.wf("    r8 %s filled(%s)\n", aOp8a, aVal8a)
		g.wf("    r8 %s filled(%s)\n", aOp8b, aVal8b)
		g.wf("    let d8: %s = (a8 %s s8) %s b8\n", l8.name, fOp8a, fOp8b)
		g.wf("    var f8: %s = d8\n", l8.name)
		g.wf("    f8 %s filled(%s)\n", fAOp8, fAVal8)
		g.wf("    let neg8: %s = -r8\n", l8.name)
		g.wf("    let sq8: %s = sqrt(select(r8 >= z8, r8, neg8))\n", l8.name)
		g.wf("    var m8: %s = a8 %s b8\n", l8.mask, cmp3)
		g.wf("    let m8b: %s = a8 %s s8\n", l8.mask, cmp4)
		g.wf("    m8 %s m8b\n", maOp)
		g.wf("    let c8: %s = select(om8, select(m8, a8 %s b8, a8 %s b8), a8 + s8)\n", l8.name, op8c, op8d)
		g.wf("    for k in 0..8 {\n")
		g.wf("        print(r8[k])\n")
		g.wf("        print(neg8[k])\n")
		g.wf("        print(sq8[k])\n")
		g.wf("        print(d8[k])\n")
		g.wf("        print(f8[k])\n")
		g.wf("    }\n")
		g.wf("    store%d(mut xs, 0, c8)\n", l8.lanes)
		sqnW := 4
		if rot%2 == 1 {
			sqnW = 8
		}
		sqnL := lanesTypeForElemAndWidth(elem, sqnW)
		allSqnVals := []string{"0.25", "1.0", "2.25", "4.0", "6.25", "9.0", "12.25", "16.0"}
		sqnVals := append([]string{}, allSqnVals[:sqnW]...)
		negLane := g.rng.intn(sqnW)
		sqnVals[negLane] = "-" + sqnVals[negLane]
		g.wf("    let sqn_in: [%d]%s = [%s]\n", sqnW, elem, strings.Join(sqnVals, ", "))
		g.wf("    let sqn_v: %s = sqrt(load%d(sqn_in, 0))\n", sqnL.name, sqnW)
		g.wf("    var sqn_out: [%d]%s = zeroed()\n", sqnW, elem)
		g.wf("    store%d(mut sqn_out, 0, sqn_v)\n", sqnW)
		g.wf("    for k in 0..%d {\n", sqnW)
		g.wf("        print(sqn_out[k])\n")
		g.wf("    }\n")

		// NaN in one lane of f32/f64 with all six comparison masks printed (22.1, 28.2).
		nanW := 4
		if g.rng.chance(1, 2) {
			nanW = 8
		}
		nanLane := g.rng.intn(nanW)
		nl := lanesTypeForElemAndWidth(elem, nanW)
		nanElems := make([]string, nanW)
		baseVals := []string{"-1.5", "0.0", "2.5", "1.0", "-0.5", "3.0", "1.5", "-2.0"}
		for k := 0; k < nanW; k++ {
			nanElems[k] = baseVals[k]
		}
		nanElems[nanLane] = "fnan"
		g.wf("    let fz: %s = 0.0\n", elem)
		g.wf("    let fnan: %s = fz / fz\n", elem)
		g.wf("    let narr: [%d]%s = [%s]\n", nanW, elem, strings.Join(nanElems, ", "))
		g.wf("    let nv: %s = load%d(narr, 0)\n", nl.name, nanW)
		g.wf("    let nc: %s = load%d(ys, 0)\n", nl.name, nanW)
		g.wf("    print(nv[%d])\n", nanLane)
		g.wf("    let nm_eq: %s = nv == nc\n", nl.mask)
		g.wf("    let nm_ne: %s = nv != nc\n", nl.mask)
		g.wf("    let nm_lt: %s = nv < nc\n", nl.mask)
		g.wf("    let nm_le: %s = nv <= nc\n", nl.mask)
		g.wf("    let nm_gt: %s = nv > nc\n", nl.mask)
		g.wf("    let nm_ge: %s = nv >= nc\n", nl.mask)
		g.wf("    for k in 0..%d {\n", nanW)
		g.wf("        print(nm_eq[k])\n")
		g.wf("        print(nm_ne[k])\n")
		g.wf("        print(nm_lt[k])\n")
		g.wf("        print(nm_le[k])\n")
		g.wf("        print(nm_gt[k])\n")
		g.wf("        print(nm_ge[k])\n")
		g.wf("    }\n")

		g.wf("    print(any_of(m4))\n")
		g.wf("    print(all_of(m8))\n")
		g.wf("    print(c4[%d])\n", idx4)
		g.wf("    print(m8[%d])\n", idx8)
		g.wf("    return count_of(m4) + count_of(m8)\n")
		g.wf("}\n\n")
		return
	}

	// Integer lanes (i32x4/i32x8 or u32x4/u32x8): checked +/- (and unary - for i32),
	// bitwise & | ^ ~, >> and >>= with parameter and changed var amounts, and
	// wrapping_add/_sub/_mul/_shl on both 4- and 8-lane widths (28.2, 28.5).
	g.wf("    var sh2: %s = %d\n", shrTy2, shrAmt2Init)
	g.wf("    sh2 = %d\n", shrAmt2)
	if g.rng.chance(1, 2) {
		g.wf("    let shl1: %s = %d\n", shlTy, shlAmt)
	} else {
		g.wf("    var shl1: %s = %d\n", shlTy, shlAmtInit)
		g.wf("    shl1 = %d\n", shlAmt)
	}
	if l4.signed {
		// Bounded derivatives of a4/b4 so checked +, -, unary -, +=, -= do not overflow here.
		g.wf("    let ba4: %s = a4 >> u8(2)\n", l4.name)
		g.wf("    let bb4: %s = b4 >> u8(2)\n", l4.name)
		g.wf("    var r4: %s = (ba4 + bb4) - (-ba4)\n", l4.name)
		g.wf("    r4 += filled(3)\n")
		g.wf("    r4 -= filled(1)\n")
	} else {
		g.wf("    let mask1k4: %s = filled(1023)\n", l4.name)
		g.wf("    let ba4: %s = a4 & mask1k4\n", l4.name)
		g.wf("    let bb4: %s = b4 & mask1k4\n", l4.name)
		g.wf("    var r4: %s = (ba4 + filled(2048)) - bb4\n", l4.name)
		g.wf("    r4 += filled(5)\n")
		g.wf("    r4 -= filled(2)\n")
	}
	intBitAssignOps := []string{"&=", "|=", "^="}
	qInt := (g.index / 2) / 3
	bOp4a := intBitAssignOps[qInt%3]
	bOp4b := intBitAssignOps[(qInt+1+g.rng.intn(2))%3]
	bOp8a := intBitAssignOps[(qInt+1)%3]
	bOp8b := intBitAssignOps[(qInt+2+g.rng.intn(2))%3]
	for _, bop := range []string{bOp4a, bOp4b, bOp8a, bOp8b} {
		switch bop {
		case "&=":
			g.cov[covLanesIntAndAssign]++
		case "|=":
			g.cov[covLanesIntOrAssign]++
		case "^=":
			g.cov[covLanesIntXorAssign]++
		}
	}
	g.wf("    var bw4: %s = ((a4 & b4) | (a4 ^ s4)) >> sh_p\n", l4.name)
	g.wf("    bw4 >>= sh2\n")
	g.wf("    bw4 %s (b4 | filled(7))\n", bOp4a)
	g.wf("    bw4 %s (s4 ^ filled(3))\n", bOp4b)
	g.wf("    let w4: %s = wrapping_add(wrapping_sub(a4, b4), wrapping_mul(wrapping_shl(s4, shl1), b4)) ^ ~bw4\n", l4.name)
	g.wf("    for k in 0..4 {\n")
	g.wf("        print(w4[k])\n")
	g.wf("    }\n")
	g.wf("    let m4: %s = r4 %s b4\n", l4.mask, cmp1)
	g.wf("    let n4: %s = (a4 %s z4) %s ~m4\n", l4.mask, cmp2, mOp1)
	g.wf("    let c4: %s = select(om4, select(m4 %s n4, w4, r4), wrapping_add(r4, filled(11)))\n", l4.name, mOp2)
	g.wf("    store%d(mut xs, %d, c4)\n", l4.lanes, off4)

	g.wf("    let a8: %s = load%d(xs, 0)\n", l8.name, l8.lanes)
	g.wf("    let b8: %s = load%d(ys, 0)\n", l8.name, l8.lanes)
	g.wf("    let s8: %s = filled(scale)\n", l8.name)
	if l8.signed {
		g.wf("    let ba8: %s = a8 >> u8(2)\n", l8.name)
		g.wf("    let bb8: %s = b8 >> u8(2)\n", l8.name)
		g.wf("    var r8: %s = (ba8 + bb8) - (-ba8)\n", l8.name)
		g.wf("    r8 += filled(3)\n")
		g.wf("    r8 -= filled(1)\n")
	} else {
		g.wf("    let mask1k8: %s = filled(1023)\n", l8.name)
		g.wf("    let ba8: %s = a8 & mask1k8\n", l8.name)
		g.wf("    let bb8: %s = b8 & mask1k8\n", l8.name)
		g.wf("    var r8: %s = (ba8 + filled(2048)) - bb8\n", l8.name)
		g.wf("    r8 += filled(5)\n")
		g.wf("    r8 -= filled(2)\n")
	}
	g.wf("    var bw8: %s = ((a8 & b8) | (a8 ^ s8)) >> sh_p\n", l8.name)
	g.wf("    bw8 >>= sh2\n")
	g.wf("    bw8 %s (b8 | filled(7))\n", bOp8a)
	g.wf("    bw8 %s (s8 ^ filled(3))\n", bOp8b)
	g.wf("    let w8: %s = wrapping_add(wrapping_sub(a8, b8), wrapping_mul(wrapping_shl(s8, shl1), b8)) ^ ~bw8\n", l8.name)
	g.wf("    for k in 0..8 {\n")
	g.wf("        print(w8[k])\n")
	g.wf("    }\n")
	g.wf("    var m8: %s = a8 %s b8\n", l8.mask, cmp3)
	g.wf("    let m8b: %s = a8 %s s8\n", l8.mask, cmp4)
	g.wf("    m8 %s m8b\n", maOp)
	g.wf("    let c8: %s = select(om8, select(m8, w8, r8), wrapping_add(r8, filled(13)))\n", l8.name)
	g.wf("    store%d(mut xs, 0, c8)\n", l8.lanes)
	g.wf("    print(any_of(m4))\n")
	g.wf("    print(all_of(m8))\n")
	g.wf("    print(c4[%d])\n", idx4)
	g.wf("    print(m8[%d])\n", idx8)
	g.wf("    print(xs[%d])\n", off4)
	g.wf("    print(xs[%d])\n", idx8)
	g.wf("    return count_of(m4) + count_of(m8)\n")
	g.wf("}\n\n")
}

// emitLanesStopHelper emits a @noalloc helper that stops with R0101 (in one
// lane of 4 or 8) or R0103 (shift amount >= 32 on 4 or 8 lanes), called as the
// last statement of main when no other hazard is set (28.2, 28.5).
func (g *structGen) emitLanesStopHelper(elem string, stopMode int) {
	uTypes := []string{"u8", "u16", "u32", "u64"}
	stopW := 4
	if g.rng.chance(1, 2) {
		stopW = 8
	}
	l := lanesTypeForElemAndWidth(elem, stopW)

	g.wf("@noalloc\n")
	if stopMode == 1 {
		g.wf("fn lanes_stop(xs: ref []%s) {\n", elem)
		badLane := g.rng.intn(stopW)
		arr := make([]string, stopW)
		for k := 0; k < stopW; k++ {
			arr[k] = "1"
		}
		if l.signed {
			switch g.rng.intn(5) {
			case 0:
				arr[badLane] = "2147483647"
				g.wf("    let edge: [%d]i32 = [%s]\n", stopW, strings.Join(arr, ", "))
				g.wf("    let ovf: %s = load%d(edge, 0) + filled(1)\n", l.name, stopW)
				g.wf("    print(ovf[0])\n")
			case 1:
				arr[badLane] = "-2147483648"
				g.wf("    let edge: [%d]i32 = [%s]\n", stopW, strings.Join(arr, ", "))
				g.wf("    let ovf: %s = load%d(edge, 0) - filled(1)\n", l.name, stopW)
				g.wf("    print(ovf[0])\n")
			case 2:
				arr[badLane] = "-2147483648"
				g.wf("    let edge: [%d]i32 = [%s]\n", stopW, strings.Join(arr, ", "))
				g.wf("    let ovf: %s = -load%d(edge, 0)\n", l.name, stopW)
				g.wf("    print(ovf[0])\n")
			case 3:
				arr[badLane] = "2147483647"
				g.wf("    let edge: [%d]i32 = [%s]\n", stopW, strings.Join(arr, ", "))
				g.wf("    var ovf: %s = load%d(edge, 0)\n", l.name, stopW)
				g.wf("    ovf += filled(1)\n")
				g.wf("    print(ovf[0])\n")
			default:
				arr[badLane] = "-2147483648"
				g.wf("    let edge: [%d]i32 = [%s]\n", stopW, strings.Join(arr, ", "))
				g.wf("    var ovf: %s = load%d(edge, 0)\n", l.name, stopW)
				g.wf("    ovf -= filled(1)\n")
				g.wf("    print(ovf[0])\n")
			}
		} else {
			switch g.rng.intn(4) {
			case 0:
				arr[badLane] = "4294967295"
				g.wf("    let edge: [%d]u32 = [%s]\n", stopW, strings.Join(arr, ", "))
				g.wf("    let ovf: %s = load%d(edge, 0) + filled(1)\n", l.name, stopW)
				g.wf("    print(ovf[0])\n")
			case 1:
				arr[badLane] = "0"
				g.wf("    let edge: [%d]u32 = [%s]\n", stopW, strings.Join(arr, ", "))
				g.wf("    let ovf: %s = load%d(edge, 0) - filled(1)\n", l.name, stopW)
				g.wf("    print(ovf[0])\n")
			case 2:
				arr[badLane] = "4294967295"
				g.wf("    let edge: [%d]u32 = [%s]\n", stopW, strings.Join(arr, ", "))
				g.wf("    var ovf: %s = load%d(edge, 0)\n", l.name, stopW)
				g.wf("    ovf += filled(1)\n")
				g.wf("    print(ovf[0])\n")
			default:
				arr[badLane] = "0"
				g.wf("    let edge: [%d]u32 = [%s]\n", stopW, strings.Join(arr, ", "))
				g.wf("    var ovf: %s = load%d(edge, 0)\n", l.name, stopW)
				g.wf("    ovf -= filled(1)\n")
				g.wf("    print(ovf[0])\n")
			}
		}
		g.wf("    print(xs[0])\n")
		g.wf("}\n\n")
		return
	}

	// stopMode == 2: R0103 for shift amount >= 32 (including u64 4294967296 + k).
	badTy := uTypes[g.rng.intn(len(uTypes))]
	var badAmt uint64
	if badTy == "u64" && g.rng.chance(2, 3) {
		badAmt = 4294967296 + uint64(g.rng.intn(32))
	} else if g.rng.chance(1, 2) {
		badAmt = 32
	} else {
		badAmt = 32 + uint64(1+g.rng.intn(3))
	}
	g.lanesStopBadAmt = badAmt
	g.lanesStopUseParam = g.rng.chance(1, 2)

	if g.lanesStopUseParam {
		g.wf("fn lanes_stop(xs: ref []%s, bad_sh: %s) {\n", elem, badTy)
	} else {
		g.wf("fn lanes_stop(xs: ref []%s) {\n", elem)
		g.wf("    var bad_sh: %s = 1\n", badTy)
		g.wf("    bad_sh = %d\n", badAmt)
	}
	g.wf("    var sv: %s = load%d(xs, 0)\n", l.name, stopW)
	switch g.rng.intn(3) {
	case 0:
		g.wf("    let sbad: %s = sv >> bad_sh\n", l.name)
		g.wf("    print(sbad[0])\n")
	case 1:
		g.wf("    sv >>= bad_sh\n")
		g.wf("    print(sv[0])\n")
	default:
		g.wf("    let sbad: %s = wrapping_shl(sv, bad_sh)\n", l.name)
		g.wf("    print(sbad[0])\n")
	}
	g.wf("}\n\n")
}

func (g *structGen) emitLanesMain() {
	// Read and print constant globals: two lanes types, so that the default run
	// has every one of the eight, and one mask type (28.1, 6.9).
	for _, typ := range []genType{
		{kind: gkLanes, lanesIdx: g.lanesConstIdx},
		{kind: gkLanes, lanesIdx: (g.lanesConstIdx + len(lanesTypes)/2) % len(lanesTypes)},
		{kind: gkMask, maskIdx: g.maskConstIdx},
	} {
		cname, v := g.ensureLanesOrMaskConst(typ), g.freshVar()
		g.wf("    let %s: %s = %s\n", v, g.typeName(typ), cname)
		g.emitPrintFields(v, typ, "    ")
	}

	// First helper: f32 always (on a column array soa [8]Vec2).
	{
		inits := []string{"-1.5", "0.5", "1.25", "2.0", "3.5"}
		biases := []string{"1.5", "2.5", "3.5"}
		steps := []string{"0.25", "0.5", "0.75"}
		scales := []string{"-1.5", "0.75", "1.25", "2.0"}
		initX := inits[g.rng.intn(len(inits))]
		initY := inits[g.rng.intn(len(inits))]
		bias := biases[g.rng.intn(len(biases))]
		stepY := steps[g.rng.intn(len(steps))]
		scale := scales[g.rng.intn(len(scales))]

		lv := g.freshVar()
		g.wf("    var %s: soa [8]Vec2 = filled(Vec2{x: %s, y: %s})\n", lv, initX, initY)
		g.wf("    for i in 0..%s.len {\n", lv)
		g.wf("        %s[i].x = f32(i) - %s\n", lv, bias)
		g.wf("        %s[i].y = f32(i) * %s + 1.0\n", lv, stepY)
		g.wf("    }\n")
		g.wf("    print(lanes_step(mut %s.x, %s.y, %s))\n", lv, lv, scale)
		g.wf("    lanes_reduce_f32(%s.x, %s.y)\n", lv, lv)
		g.wf("    for i in 0..%s.len {\n", lv)
		g.wf("        print(%s[i].x)\n", lv)
		g.wf("    }\n")
	}

	// Second helper: rotated by index among i32, u32, f64.
	fn2 := "lanes_step_" + g.lanesElem2
	var lx2, ly2 string
	switch g.lanesElem2 {
	case "f64":
		biases := []string{"1.5", "2.5", "3.5"}
		steps := []string{"0.25", "0.5", "0.75"}
		scales := []string{"-1.5", "0.75", "1.25", "2.0"}
		bias := biases[g.rng.intn(len(biases))]
		stepY := steps[g.rng.intn(len(steps))]
		scale := scales[g.rng.intn(len(scales))]

		lx := g.freshVar()
		ly := g.freshVar()
		lx2, ly2 = lx, ly
		g.wf("    var %s: [8]f64 = zeroed()\n", lx)
		g.wf("    var %s: [8]f64 = zeroed()\n", ly)
		g.wf("    for i in 0..%s.len {\n", lx)
		g.wf("        %s[i] = f64(i) - %s\n", lx, bias)
		g.wf("        %s[i] = f64(i) * %s + 1.0\n", ly, stepY)
		g.wf("    }\n")
		g.wf("    print(%s(mut %s, %s, %s))\n", fn2, lx, ly, scale)
		g.wf("    for i in 0..%s.len {\n", lx)
		g.wf("        print(%s[i])\n", lx)
		g.wf("    }\n")
	case "i32":
		scales := []string{"-3", "5", "17", "2147483647"}
		scale := scales[g.rng.intn(len(scales))]
		lx := g.freshVar()
		ly := g.freshVar()
		lx2, ly2 = lx, ly
		g.lanesStopSlice = lx
		g.wf("    var %s: [8]i32 = [-2147483648, -7, 0, 2147483647, -2147483647, 5, 13, 2147483646]\n", lx)
		g.wf("    var %s: [8]i32 = [11, 2147483647, -2147483648, -3, 7, 19, -1, 42]\n", ly)
		g.wf("    print(%s(mut %s, %s, %s, %d))\n", fn2, lx, ly, scale, g.lanesShrAmt)
		g.wf("    for i in 0..%s.len {\n", lx)
		g.wf("        print(%s[i])\n", lx)
		g.wf("    }\n")
	case "u32":
		scales := []string{"3", "7", "255", "4294967295"}
		scale := scales[g.rng.intn(len(scales))]
		lx := g.freshVar()
		ly := g.freshVar()
		lx2, ly2 = lx, ly
		g.lanesStopSlice = lx
		g.wf("    var %s: [8]u32 = [0, 240, 2147483648, 4294967295, 1, 31, 1024, 4294967294]\n", lx)
		g.wf("    var %s: [8]u32 = [15, 4294967295, 0, 7, 255, 2147483647, 3, 99]\n", ly)
		g.wf("    print(%s(mut %s, %s, %s, %d))\n", fn2, lx, ly, scale, g.lanesShrAmt)
		g.wf("    for i in 0..%s.len {\n", lx)
		g.wf("        print(%s[i])\n", lx)
		g.wf("    }\n")
	default:
		panic(fmt.Sprintf("unknown lanesElem2 %q", g.lanesElem2))
	}
	g.wf("    lanes_reduce_%s(%s, %s)\n", g.lanesElem2, lx2, ly2)
	g.wf("    lanes_mem_run()\n")
	if g.lanesElem2 != "f64" {
		g.wf("    lanes_try_run()\n")
		g.wf("    lanes_int_extras()\n")
	}
}

// emitLanesReduceHelper emits a @noalloc helper comparing mask reductions
// (any_of, all_of, count_of) and a sum over lanes (checked and wrapping for
// integer lanes, exact dyadic values for float lanes) against scalar loops
// over single values (28.5, 36.1).
func (g *structGen) emitLanesReduceHelper(elem string) {
	g.cov[covLanesReduceVsScalar]++
	l4 := lanesTypeForElemAndWidth(elem, 4)
	l8 := lanesTypeForElemAndWidth(elem, 8)
	cmpOp := cmpOps[g.rng.intn(len(cmpOps))]
	dyadic := []string{"-3.5", "-2.25", "-1.0", "-0.5", "0.0", "0.25", "0.75", "1.5", "2.5", "3.25"}
	sxElems := make([]string, 16)
	zeroLit := "0.0"
	if l4.isInt {
		zeroLit = "0"
		for i := range sxElems {
			if l4.signed {
				sxElems[i] = fmt.Sprintf("%d", g.rng.intn(1001)-500)
			} else {
				sxElems[i] = fmt.Sprintf("%d", g.rng.intn(1001))
			}
		}
	} else {
		for i := range sxElems {
			sxElems[i] = dyadic[g.rng.intn(len(dyadic))]
		}
	}
	g.wf("@noalloc\n")
	g.wf("fn lanes_reduce_%s(xs: ref []%s, ys: ref []%s) {\n", elem, elem, elem)
	g.wf("    var lane_any4: bool = false\n")
	g.wf("    var lane_all4: bool = true\n")
	g.wf("    var lane_cnt4: i64 = 0\n")
	g.wf("    for b in 0..2 {\n")
	g.wf("        let m4: %s = load4(xs, b * 4) %s load4(ys, b * 4)\n", l4.mask, cmpOp)
	g.wf("        var b_any: bool = false\n")
	g.wf("        var b_all: bool = true\n")
	g.wf("        var b_cnt: i64 = 0\n")
	g.wf("        for k in 0..4 {\n")
	g.wf("            if xs[b * 4 + k] %s ys[b * 4 + k] {\n", cmpOp)
	g.wf("                b_any = true\n")
	g.wf("                b_cnt += 1\n")
	g.wf("            } else {\n")
	g.wf("                b_all = false\n")
	g.wf("            }\n")
	g.wf("        }\n")
	g.wf("        assert(any_of(m4) == b_any)\n")
	g.wf("        assert(all_of(m4) == b_all)\n")
	g.wf("        assert(count_of(m4) == b_cnt)\n")
	g.wf("        lane_any4 = lane_any4 or any_of(m4)\n")
	g.wf("        lane_all4 = lane_all4 and all_of(m4)\n")
	g.wf("        lane_cnt4 += count_of(m4)\n")
	g.wf("    }\n")
	g.wf("    let m8: %s = load8(xs, 0) %s load8(ys, 0)\n", l8.mask, cmpOp)
	g.wf("    var sc_any: bool = false\n")
	g.wf("    var sc_all: bool = true\n")
	g.wf("    var sc_cnt: i64 = 0\n")
	g.wf("    for i in 0..8 {\n")
	g.wf("        if xs[i] %s ys[i] {\n", cmpOp)
	g.wf("            sc_any = true\n")
	g.wf("            sc_cnt += 1\n")
	g.wf("        } else {\n")
	g.wf("            sc_all = false\n")
	g.wf("        }\n")
	g.wf("    }\n")
	g.wf("    assert(any_of(m8) == sc_any)\n")
	g.wf("    assert(all_of(m8) == sc_all)\n")
	g.wf("    assert(count_of(m8) == sc_cnt)\n")
	g.wf("    assert(lane_any4 == sc_any)\n")
	g.wf("    assert(lane_all4 == sc_all)\n")
	g.wf("    assert(lane_cnt4 == sc_cnt)\n")
	oneA, oneB := "1.0", "2.0"
	if l4.isInt {
		oneA, oneB = "1", "2"
	}
	g.wf("    let base4: %s = filled(%s)\n", l4.name, oneA)
	g.wf("    for k in 0..4 {\n")
	g.wf("        var one4: [4]%s = filled(%s)\n", elem, oneA)
	g.wf("        one4[k] = %s\n", oneB)
	g.wf("        let m_one_t4: %s = load4(one4, 0) != base4\n", l4.mask)
	g.wf("        let m_one_f4: %s = load4(one4, 0) == base4\n", l4.mask)
	g.wf("        assert(any_of(m_one_t4))\n")
	g.wf("        assert(not all_of(m_one_t4))\n")
	g.wf("        assert(count_of(m_one_t4) == 1)\n")
	g.wf("        assert(any_of(m_one_f4))\n")
	g.wf("        assert(not all_of(m_one_f4))\n")
	g.wf("        assert(count_of(m_one_f4) == 3)\n")
	g.wf("    }\n")
	g.wf("    let base8: %s = filled(%s)\n", l8.name, oneA)
	g.wf("    for k in 0..8 {\n")
	g.wf("        var one8: [8]%s = filled(%s)\n", elem, oneA)
	g.wf("        one8[k] = %s\n", oneB)
	g.wf("        let m_one_t8: %s = load8(one8, 0) != base8\n", l8.mask)
	g.wf("        let m_one_f8: %s = load8(one8, 0) == base8\n", l8.mask)
	g.wf("        assert(any_of(m_one_t8))\n")
	g.wf("        assert(not all_of(m_one_t8))\n")
	g.wf("        assert(count_of(m_one_t8) == 1)\n")
	g.wf("        assert(any_of(m_one_f8))\n")
	g.wf("        assert(not all_of(m_one_f8))\n")
	g.wf("        assert(count_of(m_one_f8) == 7)\n")
	g.wf("    }\n")
	g.wf("    let sx: [16]%s = [%s]\n", elem, strings.Join(sxElems, ", "))
	g.wf("    var sums4: %s = zeroed()\n", l4.name)
	g.wf("    for b in 0..4 {\n")
	g.wf("        sums4 += load4(sx, b * 4)\n")
	g.wf("    }\n")
	g.wf("    var lsum4: %s = %s\n", elem, zeroLit)
	g.wf("    for k in 0..4 {\n")
	g.wf("        lsum4 += sums4[k]\n")
	g.wf("    }\n")
	g.wf("    var sums8: %s = zeroed()\n", l8.name)
	g.wf("    for b in 0..2 {\n")
	g.wf("        sums8 += load8(sx, b * 8)\n")
	g.wf("    }\n")
	g.wf("    var lsum8: %s = %s\n", elem, zeroLit)
	g.wf("    for k in 0..8 {\n")
	g.wf("        lsum8 += sums8[k]\n")
	g.wf("    }\n")
	g.wf("    var ssum: %s = %s\n", elem, zeroLit)
	g.wf("    for i in 0..sx.len {\n")
	g.wf("        ssum += sx[i]\n")
	g.wf("    }\n")
	g.wf("    assert(lsum4 == ssum)\n")
	g.wf("    assert(lsum8 == ssum)\n")
	if l4.isInt {
		g.wf("    var wsums4: %s = zeroed()\n", l4.name)
		g.wf("    for b in 0..2 {\n")
		g.wf("        wsums4 = wrapping_add(wsums4, load4(xs, b * 4))\n")
		g.wf("    }\n")
		g.wf("    var lwsum4: %s = 0\n", elem)
		g.wf("    for k in 0..4 {\n")
		g.wf("        lwsum4 = wrapping_add(lwsum4, wsums4[k])\n")
		g.wf("    }\n")
		g.wf("    var swsum: %s = 0\n", elem)
		g.wf("    for i in 0..8 {\n")
		g.wf("        swsum = wrapping_add(swsum, xs[i])\n")
		g.wf("    }\n")
		g.wf("    assert(lwsum4 == swsum)\n")
	}
	g.wf("    print(\"LRED_OK:%s\")\n", elem)
	g.wf("    print(lsum4)\n")
	g.wf("}\n\n")
}

// emitLanesMemTryHelpers emits @noalloc load4/load8 and store4/store8 helpers
// plus lanes_mem_run, exercising failing loads and stores (R0201) caught by
// attempt (28.4, 34.4, 34.5) alongside valid boundary accesses.
func (g *structGen) emitLanesMemTryHelpers(elem string) {
	l4 := lanesTypeForElemAndWidth(elem, 4)
	initLit, fillLit, markLit := "1.5", "3.25", "9.5"
	bufAll := []string{"1.5", "2.25", "-0.5", "3.75", "-1.25", "4.5", "-2.75", "0.25", "5.5"}
	if l4.isInt {
		initLit, fillLit, markLit = "7", "19", "43"
		bufAll = []string{"7", "11", "13", "17", "23", "29", "31", "37", "41"}
	}
	for _, w := range []int{4, 8} {
		lt := lanesTypeForElemAndWidth(elem, w)
		g.wf("@noalloc\n")
		g.wf("fn lanes_mem_load_%d(xs: ref []%s, idx: i64) -> %s {\n", w, elem, lt.name)
		g.wf("    return load%d(xs, idx)\n", w)
		g.wf("}\n\n")
		g.wf("@noalloc\n")
		g.wf("fn lanes_mem_store_%d(xs: mut []%s, idx: i64, fill_v: %s, mark: %s) -> i64 {\n", w, elem, elem, elem)
		g.wf("    if xs.len > 0 {\n")
		g.wf("        xs[0] = mark\n")
		g.wf("    }\n")
		g.wf("    let v: %s = filled(fill_v)\n", lt.name)
		g.wf("    store%d(mut xs, idx, v)\n", w)
		g.wf("    return xs.len\n")
		g.wf("}\n\n")
	}

	g.wf("fn lanes_mem_run() {\n")
	g.wf("    arena room(256) {\n")
	for _, w := range []int{4, 8} {
		g.cov[covLanesCaughtLoadOOB]++
		g.cov[covLanesCaughtStoreOOB]++
		badIndices := []string{"-1", "2", "9223372036854775807"}
		useShortLoad := g.rng.chance(1, 4)
		useShortStore := g.rng.chance(1, 4)
		badLoadIdx := badIndices[g.rng.intn(len(badIndices))]
		badStoreIdx := badIndices[g.rng.intn(len(badIndices))]
		bufElems := bufAll[:w+1]
		g.wf("        var buf%d: [%d]%s = [%s]\n", w, w+1, elem, strings.Join(bufElems, ", "))
		g.wf("        var sbuf%d: [%d]%s = filled(%s)\n", w, w-1, elem, initLit)
		loadCall := fmt.Sprintf("lanes_mem_load_%d(buf%d, %s)", w, w, badLoadIdx)
		if useShortLoad {
			loadCall = fmt.Sprintf("lanes_mem_load_%d(sbuf%d, 0)", w, w)
		}
		g.wf("        match attempt(mut room, %s) {\n", loadCall)
		g.wf("            Ok(unused) {\n")
		g.wf("                assert(false)\n")
		g.wf("            }\n")
		g.wf("            Err(stop) {\n")
		g.wf("                assert(stop.code == 201)\n")
		g.wf("                print(\"LMEM_ERR:load:%d\")\n", w)
		g.wf("            }\n")
		g.wf("        }\n")
		g.wf("        match attempt(mut room, lanes_mem_load_%d(buf%d, 1)) {\n", w, w)
		g.wf("            Ok(v) {\n")
		for k := 0; k < w; k++ {
			g.wf("                assert(v[%d] == %s)\n", k, bufElems[k+1])
		}
		g.wf("            }\n")
		g.wf("            Err(unused) {\n")
		g.wf("                assert(false)\n")
		g.wf("            }\n")
		g.wf("        }\n")
		storeTarget := fmt.Sprintf("buf%d", w)
		storeIdx := badStoreIdx
		if useShortStore {
			storeTarget = fmt.Sprintf("sbuf%d", w)
			storeIdx = "0"
		}
		g.wf("        match attempt(mut room, lanes_mem_store_%d(mut %s, %s, %s, %s)) {\n", w, storeTarget, storeIdx, fillLit, markLit)
		g.wf("            Ok(unused) {\n")
		g.wf("                assert(false)\n")
		g.wf("            }\n")
		g.wf("            Err(stop) {\n")
		g.wf("                assert(stop.code == 201)\n")
		g.wf("                assert(%s[0] == %s)\n", storeTarget, initLit)
		g.wf("                print(\"LMEM_ERR:store:%d\")\n", w)
		g.wf("            }\n")
		g.wf("        }\n")
		g.wf("        match attempt(mut room, lanes_mem_store_%d(mut buf%d, 1, %s, %s)) {\n", w, w, fillLit, markLit)
		g.wf("            Ok(n) {\n")
		g.wf("                assert(n == %d)\n", w+1)
		g.wf("                assert(buf%d[0] == %s)\n", w, markLit)
		for k := 1; k <= w; k++ {
			g.wf("                assert(buf%d[%d] == %s)\n", w, k, fillLit)
		}
		g.wf("            }\n")
		g.wf("            Err(unused) {\n")
		g.wf("                assert(false)\n")
		g.wf("            }\n")
		g.wf("        }\n")
	}
	g.wf("    }\n")
	g.wf("}\n\n")
}

// emitLanesIntExtrasHelpers emits @noalloc helpers for competing stops in one
// statement (36.1, 6.17, 6.18) and overflow in an untaken select operand
// (28.5, 36.1), plus lanes_int_extras which runs both under attempt.
func (g *structGen) emitLanesIntExtrasHelpers(elem string) {
	if elem == "f64" {
		return
	}
	g.cov[covLanesSelectUntakenOvf]++

	compW := 4
	if g.rng.chance(1, 2) {
		compW = 8
	}
	selW := 4
	if g.rng.chance(1, 2) {
		selW = 8
	}
	lc := lanesTypeForElemAndWidth(elem, compW)
	ls := lanesTypeForElemAndWidth(elem, selW)

	maxLit, minLit := "2147483647", "-2147483648"
	if !lc.signed {
		maxLit, minLit = "4294967295", "0"
	}

	// Rotate through all 5 single-statement competing-stops shapes so every
	// shape appears in the default run and has its own coverage counter.
	shape := g.intStructOrd % 5
	var compWant int
	g.wf("@noalloc\n")
	g.wf("fn lanes_compete(edge: ref []%s, short: ref []%s, ys: mut []%s, bad_i: i64, bad_sh: u32) -> i64 {\n", elem, elem, elem)
	switch shape {
	case 0:
		// 36.1, 6.17: second load's missing element (R0201) stops before + computes lane 0 overflow (R0101).
		g.cov[covLanesCompLoadOOBBeforeAdd]++
		compWant = 201
		g.wf("    let v: %s = load%d(edge, 0) + load%d(short, 1)\n", lc.name, compW, compW)
		g.wf("    return i64(v[0])\n")
	case 1:
		// 36.1, 6.17, 28.4: 3rd argument overflow (R0101) stops before store checks bad_i (R0201).
		g.cov[covLanesCompArgOvfBeforeStore]++
		compWant = 101
		g.wf("    store%d(mut ys, bad_i, load%d(edge, 0) + filled(1))\n", compW, compW)
		g.wf("    return ys.len\n")
	case 2:
		// 6.18: target index bounds check (R0201) stops before RHS shift >= 32 (R0103).
		g.cov[covLanesCompTargetBeforeShift]++
		compWant = 201
		g.wf("    var slots: [1]%s = zeroed()\n", lc.name)
		g.wf("    slots[bad_i] = load%d(edge, 0) >> bad_sh\n", compW)
		g.wf("    return i64(slots[0][0])\n")
	case 3:
		// 6.17: left operand shift >= 32 (R0103) stops before right operand overflow (R0101).
		g.cov[covLanesCompLeftShiftBeforeAdd]++
		compWant = 103
		g.wf("    let v: %s = (load%d(short, 0) >> bad_sh) + (load%d(edge, 0) + filled(1))\n", lc.name, compW, compW)
		g.wf("    return i64(v[0])\n")
	default:
		// 36.1, 6.17: inner overflow (R0101) stops before outer shift (R0103) and lane index (R0201).
		g.cov[covLanesCompInnerAddBeforeShiftIdx]++
		compWant = 101
		g.wf("    let one: %s = filled(1)\n", lc.name)
		g.wf("    let x: %s = ((load%d(edge, 0) + one) >> bad_sh)[bad_i]\n", elem, compW)
		g.wf("    return i64(x)\n")
	}
	g.wf("}\n\n")

	// 28.5, 36.1: overflow in an operand of select that no lane chooses still stops with R0101.
	selBadLane := g.rng.intn(selW)
	selVariant := g.rng.intn(3)
	useSubMin := selVariant == 1 && g.rng.chance(1, 2)
	g.wf("@noalloc\n")
	g.wf("fn lanes_sel_ovf(base: ref []%s, edge: ref []%s) -> i64 {\n", elem, elem)
	g.wf("    let v: %s = load%d(base, 0)\n", ls.name, selW)
	g.wf("    let ev: %s = load%d(edge, 0)\n", ls.name, selW)
	switch selVariant {
	case 0:
		// Runtime mask v < v is false in every lane; 2nd argument is taken by 0 lanes.
		g.wf("    let r: %s = select(v < v, ev + filled(1), v)\n", ls.name)
	case 1:
		// Runtime mask v == v is true in every lane; 3rd argument is taken by 0 lanes.
		if useSubMin {
			g.wf("    let r: %s = select(v == v, v, ev - filled(1))\n", ls.name)
		} else {
			g.wf("    let r: %s = select(v == v, v, ev + filled(1))\n", ls.name)
		}
	default:
		// Mask is true only where ev < 10 (all lanes except selBadLane, where ev == max).
		g.wf("    let lim: %s = filled(10)\n", ls.name)
		g.wf("    let r: %s = select(ev < lim, ev + filled(1), v)\n", ls.name)
	}
	g.wf("    return i64(r[0])\n")
	g.wf("}\n\n")

	compEdge := make([]string, compW)
	for i := range compEdge {
		compEdge[i] = "1"
	}
	compEdge[0] = maxLit

	selEdge := make([]string, selW)
	for i := range selEdge {
		selEdge[i] = "2"
	}
	if useSubMin {
		selEdge[selBadLane] = minLit
	} else {
		selEdge[selBadLane] = maxLit
	}

	g.wf("fn lanes_int_extras() {\n")
	g.wf("    let c_edge: [%d]%s = [%s]\n", compW, elem, strings.Join(compEdge, ", "))
	g.wf("    let c_short: [%d]%s = filled(2)\n", compW, elem)
	g.wf("    var c_ys: [%d]%s = filled(7)\n", compW, elem)
	g.wf("    let s_base: [%d]%s = filled(5)\n", selW, elem)
	g.wf("    let s_edge: [%d]%s = [%s]\n", selW, elem, strings.Join(selEdge, ", "))
	g.wf("    arena room(256) {\n")
	g.wf("        match attempt(mut room, lanes_compete(c_edge, c_short, mut c_ys, 9, 32)) {\n")
	g.wf("            Ok(unused) {\n")
	g.wf("                assert(false)\n")
	g.wf("            }\n")
	g.wf("            Err(stop) {\n")
	g.wf("                assert(stop.code == %d)\n", compWant)
	g.wf("                assert(c_ys[0] == 7)\n")
	g.wf("                print(\"LCOMP:%d:%d\")\n", shape, compWant)
	g.wf("            }\n")
	g.wf("        }\n")
	g.wf("        match attempt(mut room, lanes_sel_ovf(s_base, s_edge)) {\n")
	g.wf("            Ok(unused) {\n")
	g.wf("                assert(false)\n")
	g.wf("            }\n")
	g.wf("            Err(stop) {\n")
	g.wf("                assert(stop.code == 101)\n")
	g.wf("                print(\"LSEL_OVF:101\")\n")
	g.wf("            }\n")
	g.wf("        }\n")
	g.wf("    }\n")
	g.wf("}\n\n")
}

// lanesTryOp is one integer operation that can stop in a lane (28.2, 28.5),
// with its body for the lanes xs[0..] of the width %[2]d and the type %[1]s.
type lanesTryOp struct {
	name, body string
	low, shift bool // takes the lanes near the least value; stops by the shift amount
}

func lanesTryOps(elem string) []lanesTryOp {
	ops := []lanesTryOp{
		{"add", "    let r: %[1]s = load%[2]d(xs, 0) + filled(d)\n", false, false},
		{"add_to", "    var r: %[1]s = load%[2]d(xs, 0)\n    r += filled(d)\n", false, false},
		{"sub", "    let r: %[1]s = load%[2]d(xs, 0) - filled(d)\n", true, false},
		{"sub_from", "    var r: %[1]s = load%[2]d(xs, 0)\n    r -= filled(d)\n", true, false},
		{"shr", "    let r: %[1]s = load%[2]d(xs, 0) >> d\n", true, true},
		{"shr_by", "    var r: %[1]s = load%[2]d(xs, 0)\n    r >>= d\n", true, true},
		{"shl", "    let r: %[1]s = wrapping_shl(load%[2]d(xs, 0), d)\n", false, true},
	}
	if elem == "i32" {
		ops = append(ops, lanesTryOp{"neg", "    let r: %[1]s = -wrapping_sub(load%[2]d(xs, 0), filled(d))\n", true, false})
	}
	return ops
}

// emitLanesTryHelpers emits a function for each operation and width, plus
// lanes_try_run which calls each in attempts so a stop in any lane is seen and
// the program goes on. Stops that end the program are too rare for that: one
// needs its lane, its operation and its width at once.
func (g *structGen) emitLanesTryHelpers(elem string) {
	if elem == "f64" {
		return
	}
	for _, w := range []int{4, 8} {
		for _, op := range lanesTryOps(elem) {
			dTy := elem
			if op.shift {
				dTy = "u64"
			}
			g.wf("@noalloc\n")
			g.wf("fn lanes_try_%s_%d(xs: ref []%s, d: %s, k: i64) -> i64 {\n", op.name, w, elem, dTy)
			g.wf(op.body, lanesTypeForElemAndWidth(elem, w).name, w)
			g.wf("    return i64(r[k])\n")
			g.wf("}\n\n")
		}
	}
	g.varSeq = 0
	g.wf("fn lanes_try_run() {\n")
	g.emitLanesTryBody(elem)
	g.wf("}\n\n")
}

// emitLanesTryBody puts, for each lane in turn, a number at a distance of 0 to
// 2 from the limit into this lane alone, and calls each operation with the last
// d that fits and the first that does not. Shifts get amounts on both sides of
// 32 and of 2^32.
func (g *structGen) emitLanesTryBody(elem string) {
	least, most := int64(math.MinInt32), int64(math.MaxInt32)
	if elem == "u32" {
		least, most = 0, math.MaxUint32
	}
	room, amounts := g.freshVar(), g.freshVar()
	try := func(ind, opName string, w int, call string) {
		g.wf("%smatch attempt(mut %s, %s) {\n", ind, room, call)
		g.wf("%s    Ok(n) {\n", ind)
		g.wf("%s        print(\"LTRY_OK:%s:%s:%d\")\n", ind, elem, opName, w)
		g.wf("%s        print(k)\n", ind)
		g.wf("%s        print(n)\n", ind)
		g.wf("%s    }\n", ind)
		g.wf("%s    Err(stop) {\n", ind)
		g.wf("%s        print(\"LTRY_ERR:%s:%s:%d\")\n", ind, elem, opName, w)
		g.wf("%s        print(k)\n", ind)
		g.wf("%s        print(stop.code)\n", ind)
		g.wf("%s    }\n", ind)
		g.wf("%s}\n", ind)
	}
	g.wf("    let %s: [6]u64 = [%d, 31, 32, %d, 4294967296, %d]\n", amounts,
		g.rng.intn(31), 33+g.rng.intn(31), 4294967297+int64(g.rng.intn(31)))
	g.wf("    arena %s(64) {\n", room)
	for _, w := range []int{4, 8} {
		up, down := g.rng.intn(3), g.rng.intn(3)
		high, low := g.freshVar(), g.freshVar()
		g.wf("        for k in 0..%d {\n", w)
		g.wf("            var %s: [%d]%s = filled(%d)\n", high, w, elem, 3+g.rng.intn(100))
		g.wf("            %s[k] = %d\n", high, most-int64(up))
		g.wf("            var %s: [%d]%s = filled(%d)\n", low, w, elem, 3+g.rng.intn(100))
		g.wf("            %s[k] = %d\n", low, least+int64(down))
		for _, op := range lanesTryOps(elem) {
			xs, d := high, up
			if op.low {
				xs, d = low, down
			}
			if op.shift {
				continue
			}
			from, to := d, d+2
			if op.name == "neg" {
				// The lane is the least value at d = down, and one more before it.
				from, to = d-1, d+1
			}
			g.wf("            for d in %d..%d {\n", from, to)
			try("                ", op.name, w, fmt.Sprintf("lanes_try_%s_%d(%s, %s(d), k)", op.name, w, xs, elem))
			g.wf("            }\n")
		}
		g.wf("            for i in 0..%s.len {\n", amounts)
		for _, op := range lanesTryOps(elem) {
			if op.shift {
				xs := high
				if op.low {
					xs = low
				}
				try("                ", op.name, w, fmt.Sprintf("lanes_try_%s_%d(%s, %s[i], k)", op.name, w, xs, amounts))
			}
		}
		g.wf("            }\n")
		g.wf("        }\n")
	}
	g.wf("    }\n")
}

func (g *structGen) emitSoaMain(scope []rVar) {
	st := g.structs[g.soaStructIdx]
	elemT := genType{kind: gkStruct, structIdx: g.soaStructIdx}
	eName := st.name
	f0 := st.fields[0]
	nArr := 1 + g.rng.intn(17)
	caLast, caMid := nArr-1, g.randMidIdx(nArr)

	// Column array soa [N]SoaElem and zero-length soa [0]SoaElem (21.1, 21.5).
	ca := g.freshVar()
	if g.rng.chance(1, 2) {
		g.wf("    var %s: soa [%d]%s = zeroed()\n", ca, nArr, eName)
	} else {
		g.wf("    var %s: soa [%d]%s = filled(%s)\n", ca, nArr, eName, g.genExpr(scope, elemT, 1, true).code)
	}
	g.wf("    soa_seed(mut %s, 1)\n", ca)
	cz0 := g.freshVar()
	g.wf("    var %s: soa [0]%s = zeroed()\n", cz0, eName)
	g.wf("    print(%s.len)\n", cz0)
	g.wf("    print(soa_sum_len(%s))\n", cz0)
	g.wf("    soa_step(mut %s, %s)\n", cz0, g.genExpr(scope, elemT, 1, true).code)

	// Optional column array of vectors (21.1).
	if g.rng.chance(1, 2) {
		nVec := 1 + g.rng.intn(17)
		cv := g.freshVar()
		g.wf("    var %s: soa [%d]Vec3 = filled(Vec3{x: 1.0, y: 2.0, z: 3.0})\n", cv, nVec)
		g.wf("    for i in 0..%s.len {\n", cv)
		g.wf("        %s[i].y += f32(i) + 0.5\n", cv)
		g.wf("    }\n")
		g.emitPrintAll(cv, genType{kind: gkVec, vecLen: 3}, true, "    ")
	}

	// Field reads, writes, compound assignments and borrows on column array (21.3, 21.4).
	nv0 := g.distinctExpr(ca+"[0]."+f0.name, f0.typ, scope, "    ")
	g.wf("    %s[0].%s = %s\n", ca, f0.name, nv0)
	g.emitMutFieldBody(fmt.Sprintf("%s[%d].%s", ca, caLast, f0.name), f0.typ, "    ")
	g.wf("    soa_mut_f0(mut %s[%d].%s)\n", ca, caMid, f0.name)
	if len(st.fields) >= 2 {
		f1 := st.fields[1]
		nv1 := g.distinctExpr(fmt.Sprintf("%s[%d].%s", ca, caLast, f1.name), f1.typ, scope, "    ")
		g.wf("    %s[%d].%s = %s\n", ca, caLast, f1.name, nv1)
		g.wf("    soa_borrow_pair(mut %s[0].%s, %s[0].%s)\n", ca, f0.name, ca, f1.name)
		g.wf("    soa_borrow_pair(mut %s[%d].%s, %s[%d].%s)\n", ca, caMid, f0.name, ca, caLast, f1.name)
	}
	g.wf("    soa_col_touch(mut %s.%s)\n", ca, f0.name)
	g.wf("    print(soa_col_read(%s.%s))\n", ca, f0.name)
	g.emitPrintAll(ca, elemT, true, "    ")

	// Whole element read, write, and self-copy (21.3, 9.3).
	w0 := g.freshVar()
	g.wf("    let %s: %s = %s\n", w0, eName, elemT.placeAsValue(fmt.Sprintf("%s[%d]", ca, caMid), g.structs, g.unions...))
	g.emitMutFieldBody(fmt.Sprintf("%s[%d].%s", ca, caMid, f0.name), f0.typ, "    ")
	g.emitPrintFields(fmt.Sprintf("%s[%d].%s", ca, caMid, f0.name), f0.typ, "    ")
	g.emitPrintFields(w0, elemT, "    ")
	g.wf("    %s[%d] = %s\n", ca, caLast, elemT.placeAsValue(w0, g.structs, g.unions...))
	g.wf("    %s[0] = %s\n", ca, elemT.placeAsValue(ca+"[0]", g.structs, g.unions...))
	g.emitPrintAll(ca, elemT, true, "    ")

	// Column slices in an arena: alloc_zeroed, alloc_filled, length 0, and copies between two columns (21.5, 21.6).
	nSl0 := 1 + g.rng.intn(17)
	nSl1 := 1 + g.rng.intn(17)
	cs0Last, cs0Mid := nSl0-1, g.randMidIdx(nSl0)
	cs1Last, cs1Mid := nSl1-1, g.randMidIdx(nSl1)
	_, elemAlign := elemT.layout(g.structs, g.unions...)
	var padLen int64
	if g.rng.chance(1, 2) {
		padLen = int64(1 + g.rng.intn(7))
	}
	used := soaArenaStep(padLen, int64(nSl0), elemT, g.structs, g.unions...)
	used = soaArenaStep(used, int64(nSl1), elemT, g.structs, g.unions...)
	arCap := used
	if g.rng.chance(1, 3) {
		arCap = used + 256
	} else {
		g.cov[covSoaExactArena]++
		if alignUp(padLen, elemAlign) > padLen {
			g.cov[covSoaUnalignedExact]++
		}
	}
	ar := g.freshVar()
	cs0, cs1, csz := g.freshVar(), g.freshVar(), g.freshVar()
	g.wf("    arena %s(%d) {\n", ar, arCap)
	if padLen > 0 {
		pad := g.freshVar()
		g.wf("        let %s: []u8 = alloc_zeroed(mut %s, %d)\n", pad, ar, padLen)
		g.wf("        print(%s.len)\n", pad)
	}
	g.wf("        var %s: soa []%s = alloc_zeroed(mut %s, %d)\n", cs0, eName, ar, nSl0)
	g.wf("        var %s: soa []%s = alloc_filled(mut %s, %d, %s)\n", cs1, eName, ar, nSl1, g.genExpr(scope, elemT, 1, true).code)
	if g.rng.chance(1, 2) {
		g.wf("        let %s: soa []%s = alloc_zeroed(mut %s, 0)\n", csz, eName, ar)
	} else {
		g.wf("        let %s: soa []%s = alloc_filled(mut %s, 0, %s)\n", csz, eName, ar, g.genExpr(scope, elemT, 1, true).code)
	}
	g.wf("        print(%s.len)\n", csz)
	// Observe filled cs1 before mutating it, then seed distinct values per index.
	g.emitPrintSoaElem(cs1, "0", elemT, "        ")
	if cs1Last != 0 {
		g.emitPrintSoaElem(cs1, fmt.Sprintf("%d", cs1Last), elemT, "        ")
	}
	g.wf("        soa_seed(mut %s, 10)\n", cs0)
	g.wf("        soa_seed(mut %s, 20)\n", cs1)
	g.emitMutFieldBody(fmt.Sprintf("%s[%d].%s", cs0, cs0Last, f0.name), f0.typ, "        ")
	g.wf("        soa_mut_f0(mut %s[%d].%s)\n", cs1, cs1Mid, f0.name)
	if len(st.fields) >= 2 {
		f1 := st.fields[1]
		g.wf("        soa_borrow_pair(mut %s[0].%s, %s[%d].%s)\n", cs0, f0.name, cs0, cs0Last, f1.name)
	}

	// Element copies between two columns (21.3); print every element before later overwrites.
	g.wf("        %s[%d] = %s\n", cs0, cs0Mid, elemT.placeAsValue(fmt.Sprintf("%s[%d]", ca, caLast), g.structs, g.unions...))
	g.wf("        %s[0] = %s\n", ca, elemT.placeAsValue(fmt.Sprintf("%s[%d]", cs1, cs1Mid), g.structs, g.unions...))
	g.wf("        %s[%d] = %s\n", cs1, cs1Last, elemT.placeAsValue(cs0+"[0]", g.structs, g.unions...))
	g.emitPrintAll(cs0, elemT, true, "        ")
	g.emitPrintAll(ca, elemT, true, "        ")
	g.emitPrintAll(cs1, elemT, true, "        ")

	g.wf("        soa_step(mut %s, %s)\n", ca, g.genExpr(scope, elemT, 1, true).code)
	g.wf("        soa_copy_between(mut %s, %s)\n", cs0, ca)
	g.wf("        soa_step(mut %s, %s)\n", cs1, g.genExpr(scope, elemT, 1, true).code)
	g.wf("        soa_col_touch(mut %s.%s)\n", cs0, f0.name)
	g.wf("        print(soa_col_read(%s.%s))\n", cs0, f0.name)
	g.wf("        print(soa_sum_len(%s))\n", cs0)
	g.wf("        print(soa_sum_len(%s))\n", cs1)
	g.emitPrintAll(ca, elemT, true, "        ")
	g.emitPrintAll(cs0, elemT, true, "        ")
	g.emitPrintAll(cs1, elemT, true, "        ")
	g.wf("    }\n")
}

func (g *structGen) emitSoaHazardMain(scope []rVar) {
	st := g.structs[g.soaStructIdx]
	elemT := genType{kind: gkStruct, structIdx: g.soaStructIdx}
	eName := st.name
	f0 := st.fields[0]

	g.wf("    defer print(99999)\n")
	g.cov[covDeferFn]++
	switch g.rng.intn(8) { // half of them the last case, which has the rarest shapes
	case 0: // soa [N]T out-of-bounds read
		g.cov[covSoaStopBounds]++
		n := 1 + g.rng.intn(17)
		ca := g.freshVar()
		g.wf("    var %s: soa [%d]%s = zeroed()\n", ca, n, eName)
		idx := []string{ca + ".len", "-1"}[g.rng.intn(2)]
		g.recordStopFirstTok("[", func() {
			g.emitPrintFields(fmt.Sprintf("%s[%s].%s", ca, idx, f0.name), f0.typ, "    ")
		})
	case 1: // soa [N]T out-of-bounds whole-element store
		g.cov[covSoaStopBounds]++
		n := 1 + g.rng.intn(17)
		ca := g.freshVar()
		g.wf("    var %s: soa [%d]%s = zeroed()\n", ca, n, eName)
		idx := []string{fmt.Sprintf("%d", n), "-1"}[g.rng.intn(2)]
		g.recordStopLine(fmt.Sprintf("    %s[%s] = %s\n", ca, idx, g.genExpr(scope, elemT, 1, true).code), "[")
	case 2: // soa [0]T out-of-bounds read
		g.cov[covSoaStopBounds]++
		cz := g.freshVar()
		g.wf("    var %s: soa [0]%s = zeroed()\n", cz, eName)
		g.recordStopFirstTok("[", func() {
			g.emitPrintFields(cz+"[0]."+f0.name, f0.typ, "    ")
		})
	case 3: // soa []T out-of-bounds read or store
		g.cov[covSoaStopBounds]++
		n := 1 + g.rng.intn(17)
		_, elemAlign := elemT.layout(g.structs, g.unions...)
		var padLen int64
		if g.rng.chance(1, 2) {
			padLen = int64(1 + g.rng.intn(7))
		}
		used := soaArenaStep(padLen, int64(n), elemT, g.structs, g.unions...)
		arCap := used
		if g.rng.chance(1, 3) {
			arCap = used + 256
		} else {
			g.cov[covSoaExactArena]++
			if alignUp(padLen, elemAlign) > padLen {
				g.cov[covSoaUnalignedExact]++
			}
		}
		ar := g.freshVar()
		cs := g.freshVar()
		g.wf("    arena %s(%d) {\n", ar, arCap)
		if padLen > 0 {
			pad := g.freshVar()
			g.wf("        let %s: []u8 = alloc_zeroed(mut %s, %d)\n", pad, ar, padLen)
			g.wf("        print(%s.len)\n", pad)
		}
		g.wf("        var %s: soa []%s = alloc_zeroed(mut %s, %d)\n", cs, eName, ar, n)
		idx := []string{cs + ".len", "-1"}[g.rng.intn(2)]
		if g.rng.chance(1, 2) {
			g.recordStopLine(fmt.Sprintf("        %s[%s] = %s\n", cs, idx, g.genExpr(scope, elemT, 1, true).code), "[")
		} else {
			g.recordStopFirstTok("[", func() {
				g.emitPrintFields(fmt.Sprintf("%s[%s].%s", cs, idx, f0.name), f0.typ, "        ")
			})
		}
		g.wf("    }\n")
	default: // soa []T arena capacity used - 1 must stop with R0503 (21.6)
		g.cov[covSoaStopNoFit]++
		n1 := 1 + g.rng.intn(17)
		_, elemAlign := elemT.layout(g.structs, g.unions...)
		var padLen int64
		if g.rng.chance(1, 2) {
			padLen = int64(1 + g.rng.intn(7))
			if alignUp(padLen, elemAlign) > padLen {
				g.cov[covSoaUnalignedNoFit]++
			}
		}
		used := soaArenaStep(padLen, int64(n1), elemT, g.structs, g.unions...)
		twoSlices := g.rng.chance(1, 2)
		var n2 int
		if twoSlices {
			n2 = 1 + g.rng.intn(17)
			used = soaArenaStep(used, int64(n2), elemT, g.structs, g.unions...)
		}
		ar := g.freshVar()
		g.wf("    arena %s(%d) {\n", ar, used-1)
		if padLen > 0 {
			pad := g.freshVar()
			g.wf("        let %s: []u8 = alloc_zeroed(mut %s, %d)\n", pad, ar, padLen)
			g.wf("        print(%s.len)\n", pad)
		}
		if twoSlices {
			cs1, cs2 := g.freshVar(), g.freshVar()
			g.wf("        let %s: soa []%s = alloc_zeroed(mut %s, %d)\n", cs1, eName, ar, n1)
			g.wf("        print(%s.len)\n", cs1)
			if g.rng.chance(1, 2) {
				g.recordStopLine(fmt.Sprintf("        let %s: soa []%s = alloc_zeroed(mut %s, %d)\n", cs2, eName, ar, n2), "alloc_zeroed")
			} else {
				g.recordStopLine(fmt.Sprintf("        let %s: soa []%s = alloc_filled(mut %s, %d, %s)\n", cs2, eName, ar, n2, g.genExpr(scope, elemT, 1, true).code), "alloc_filled")
			}
			g.wf("        print(%s.len)\n", cs2)
		} else {
			cs := g.freshVar()
			if g.rng.chance(1, 2) {
				g.recordStopLine(fmt.Sprintf("        let %s: soa []%s = alloc_zeroed(mut %s, %d)\n", cs, eName, ar, n1), "alloc_zeroed")
			} else {
				g.recordStopLine(fmt.Sprintf("        let %s: soa []%s = alloc_filled(mut %s, %d, %s)\n", cs, eName, ar, n1, g.genExpr(scope, elemT, 1, true).code), "alloc_filled")
			}
			g.wf("        print(%s.len)\n", cs)
		}
		g.wf("    }\n")
	}
}

func (g *structGen) s37ErrLit(seed int) string {
	switch g.s37ErrTyp.kind {
	case gkPrim:
		switch g.s37ErrTyp.prim.name {
		case "u8":
			return fmt.Sprintf("u8(%d)", seed&127)
		case "u16":
			return fmt.Sprintf("u16(%d)", seed&255)
		default:
			return fmt.Sprintf("%d", seed)
		}
	case gkVec:
		return fmt.Sprintf("Vec3{x: %d.0, y: 2.5, z: -1.25}", seed&63)
	case gkArray:
		return fmt.Sprintf("[%d, %d]", seed, seed+1)
	default:
		unhandledKind("s37ErrLit", g.s37ErrTyp.kind)
		return ""
	}
}

func (g *structGen) emitS37PrintErr(expr, ind string) {
	switch g.s37ErrTyp.kind {
	case gkPrim:
		g.wf("%sprint(%s)\n", ind, expr)
	case gkVec:
		g.wf("%sprint(%s.x)\n%sprint(%s.y)\n%sprint(%s.z)\n", ind, expr, ind, expr, ind, expr)
	case gkArray:
		g.wf("%sprint(%s[0])\n%sprint(%s[1])\n", ind, expr, ind, expr)
	default:
		unhandledKind("emitS37PrintErr", g.s37ErrTyp.kind)
	}
}

func (g *structGen) s37ErrEq(expr string, seed int) string {
	switch g.s37ErrTyp.kind {
	case gkPrim:
		switch g.s37ErrTyp.prim.name {
		case "u8":
			return fmt.Sprintf("%s == u8(%d)", expr, seed&127)
		case "u16":
			return fmt.Sprintf("%s == u16(%d)", expr, seed&255)
		default:
			return fmt.Sprintf("%s == %d", expr, seed)
		}
	case gkVec:
		return fmt.Sprintf("%s.x == %d.0", expr, seed&63)
	case gkArray:
		return fmt.Sprintf("%s[0] == %d", expr, seed)
	default:
		unhandledKind("s37ErrEq", g.s37ErrTyp.kind)
		return ""
	}
}

func (g *structGen) emitSec37Helpers() {
	errT := g.s37ErrTyp
	resT := genType{kind: gkResult, errTyp: &errT}
	eName := g.typeName(errT)
	rName := g.typeName(resT)
	rPlace := resT.placeAsValue("r", g.structs, g.unions...)
	errLit1 := g.s37ErrLit(11 + g.rng37.intn(30))
	g.s37ErrSeed2 = 41 + g.rng37.intn(30)
	errLit2 := g.s37ErrLit(g.s37ErrSeed2)
	optStep := 1 + g.rng37.intn(7)
	dropStep := 5 + g.rng37.intn(15)
	g.s37Loop1N = 2 + g.rng37.intn(3)
	g.s37Loop2N = 2 + g.rng37.intn(3)
	tag1 := 1 + g.rng37.intn(9)
	tag2 := 10 + g.rng37.intn(15)
	step1 := 1 + g.rng37.intn(4)
	step2 := 1 + g.rng37.intn(4)

	g.wf(`fn s37_show(r: %s) {
    match %s {
        Ok {
            print(3700)
        }
        Err(e) {
            print(3701)
`, rName, rPlace)
	g.emitS37PrintErr("e", "            ")
	g.wf(`        }
    }
}

fn s37_show_opt(o: Option[i64]) {
    match o {
        Some(v) {
            print(v)
        }
        None {
            print(-1)
        }
    }
}

fn s37_show_opt_arr(o: Option[[2]i64]) {
    match copy(o) {
        Some(v) {
            print(v[0])
            print(v[1])
        }
        None {
            print(-1)
        }
    }
}

fn s37_opt(acc: mut i64, ok: bool) -> Option[i64] {
    acc = wrapping_add(acc, %d)
    if not ok {
        return None
    }
    return Some(acc)
}

fn s37_drop_opt(acc: mut i64, ok: bool) -> Option[i64] {
    drop s37_opt(mut acc, ok)?
    acc = wrapping_add(acc, %d)
    return Some(acc)
}

fn s37_check(n: i64, lim: i64) -> %s {
    if n >= lim {
        return Err(%s)
    }
    return Ok
}

fn s37_loop1(acc: mut i64, lim: i64) -> %s {
    var tag: i64 = %d
    defer print(tag)
    for i in 0..%d {
        tag += 1
        s37_check(i, lim)?
        acc = wrapping_add(acc, i + %d)
    }
    return Ok
}

fn s37_loop2(acc: mut i64, lim: i64, ok: bool) -> Result[i64, %s] {
    var tag: i64 = %d
    defer print(tag)
    drop ok_or(s37_opt(mut acc, ok), %s)?
    print("S37_DROP_RES_OK")
    for i in 0..%d {
        tag += 1
        s37_check(i, lim)?
        acc = wrapping_add(acc, i + %d)
    }
    return Ok(acc)
}

`, optStep, dropStep, rName, errLit1, rName, tag1, g.s37Loop1N, step1, eName, tag2, errLit2, g.s37Loop2N, step2)
}

func (g *structGen) emitSec37Main() {
	errT := g.s37ErrTyp
	resT := genType{kind: gkResult, errTyp: &errT}
	optResT := genType{kind: gkOption, elem: &resT}
	rName := g.typeName(resT)
	boxResPlace := resT.placeAsValue("s37_box.res", g.structs, g.unions...)
	arrIdxPlace := resT.placeAsValue("s37_arr[s37_i]", g.structs, g.unions...)
	optRPlace := optResT.placeAsValue("s37_opt_r", g.structs, g.unions...)
	innerRPlace := resT.placeAsValue("r", g.structs, g.unions...)
	structOrd := g.index/2 - g.index/8
	if structOrd < 0 {
		structOrd = 0
	}

	initAcc := 1 + g.rng37.intn(40)
	dropOk := g.rng37.chance(1, 2)
	dropOptFirst := g.rng37.chance(1, 2)
	lim1Ok := g.s37Loop1N + 1 + g.rng37.intn(4)
	lim1Err := g.rng37.intn(g.s37Loop1N)
	lim1First, lim1Second := lim1Ok, lim1Err
	if g.rng37.chance(1, 2) {
		lim1First, lim1Second = lim1Err, lim1Ok
	}
	lim2Ok := g.s37Loop2N + 1 + g.rng37.intn(4)
	lim2Err := g.rng37.intn(g.s37Loop2N)
	loop2SecondOk := structOrd%2 == 0
	padVal := 1 + g.rng37.intn(200)
	tagVal := 5 + g.rng37.intn(50)
	b0, b1 := 300+g.rng37.intn(50), 400+g.rng37.intn(50)
	a0, a1 := 100+g.rng37.intn(50), 200+g.rng37.intn(50)
	num0, num1 := 10+g.rng37.intn(40), 60+g.rng37.intn(40)
	ov0, ov1, ov2 := 15+g.rng37.intn(30), 50+g.rng37.intn(30), 85+g.rng37.intn(30)
	iv0, iv1 := 20+g.rng37.intn(30), 70+g.rng37.intn(30)
	checkA, checkB := g.rng37.intn(3), 3+g.rng37.intn(4)
	checkC, checkD := 4+g.rng37.intn(4), g.rng37.intn(4)
	arrInit := fmt.Sprintf("[Ok, Err(%s)]", g.s37ErrLit(5+g.rng37.intn(20)))
	if g.rng37.chance(1, 2) {
		arrInit = fmt.Sprintf("[Err(%s), Ok]", g.s37ErrLit(5+g.rng37.intn(20)))
	}
	optRInit := fmt.Sprintf("Some(s37_check(%d, %d))", checkC, checkD)
	if g.rng37.chance(1, 4) {
		optRInit = "None"
	}
	callInit := g.rng37.intn(5)
	callOk1 := g.rng37.chance(2, 3)
	callOk2 := g.rng37.chance(1, 3)
	firstCond1 := "s37_calls < 0"
	if g.rng37.chance(1, 3) {
		firstCond1 = fmt.Sprintf("s37_calls > %d", g.rng37.intn(3))
	}
	firstCond2 := "s37_calls < 0"
	if g.rng37.chance(1, 3) {
		firstCond2 = fmt.Sprintf("s37_calls > %d", g.rng37.intn(3))
	}
	elseOk1 := g.rng37.chance(3, 4)
	elseOk2 := g.rng37.chance(1, 4)
	oSet := "None"
	if g.rng37.chance(1, 3) {
		oSet = fmt.Sprintf("Some(%d)", ov1)
	}
	iarrSet := "None"
	if g.rng37.chance(1, 2) {
		iarrSet = fmt.Sprintf("Some(%d)", iv1)
	}
	numSet := "None"
	if g.rng37.chance(1, 3) {
		numSet = fmt.Sprintf("Some(%d)", num1)
	}
	idx0 := g.rng37.intn(2)
	idx1 := 1 - idx0
	oarrInit := fmt.Sprintf("[Some([%d, %d]), None]", a0, a1)
	if idx0 == 1 {
		oarrInit = fmt.Sprintf("[None, Some([%d, %d])]", a0, a1)
	}

	g.wf(`    var s37_acc: i64 = %d
    drop s37_opt(mut s37_acc, %t)
    print(s37_acc)
    match s37_drop_opt(mut s37_acc, %t) {
        Some(s37_ov) {
            print("S37_DROP_OPT_OK")
            print(s37_ov)
        }
        None {
            print("S37_DROP_OPT_NONE")
        }
    }
    match s37_drop_opt(mut s37_acc, %t) {
        Some(s37_ov) {
            print("S37_DROP_OPT_OK")
            print(s37_ov)
        }
        None {
            print("S37_DROP_OPT_NONE")
        }
    }
    print(s37_acc)
    match s37_loop1(mut s37_acc, %d) {
        Ok {
            print("S37_TRY_STMT_OK")
        }
        Err(e) {
            print("S37_TRY_STMT_ERR")
`, initAcc, dropOk, dropOptFirst, !dropOptFirst, lim1First)
	g.emitS37PrintErr("e", "            ")
	g.wf(`        }
    }
    match s37_loop1(mut s37_acc, %d) {
        Ok {
            print("S37_TRY_STMT_OK")
        }
        Err(e) {
            print("S37_TRY_STMT_ERR")
`, lim1Second)
	g.emitS37PrintErr("e", "            ")
	g.wf(`        }
    }
    print(s37_acc)
    match s37_loop2(mut s37_acc, %d, true) {
        Ok(v) {
            print(v)
        }
        Err(e) {
            print(3702)
`, lim2Ok)
	g.emitS37PrintErr("e", "            ")
	g.wf(`        }
    }
    match s37_loop2(mut s37_acc, %d, %t) {
        Ok(v) {
            print(v)
        }
        Err(e) {
            print(3702)
`, lim2Err, loop2SecondOk)
	g.wf("            if %s {\n                print(\"S37_DROP_RES_ERR\")\n            }\n", g.s37ErrEq("e", g.s37ErrSeed2))
	g.emitS37PrintErr("e", "            ")
	g.wf(`        }
    }
    print(s37_acc)
    var s37_box: S37Box = S37Box{pad: u8(%d), res: s37_check(%d, %d), opt: Some([%d, %d]), num: Some(%d), tag: %d}
    s37_show(%s)
    s37_box.res = s37_check(%d, %d)
    s37_show(%s)
    print(s37_box.pad)
    print(s37_box.tag)
    var s37_arr: [2]%s = %s
    for s37_i in 0..2 {
        s37_show(%s)
    }
    var s37_opt_r: Option[%s] = %s
    match %s {
        Some(r) {
            s37_show(%s)
        }
        None {
            print(3709)
        }
    }
    var s37_o: Option[i64] = Some(%d)
    if s37_o is Some(x) {
        s37_o = %s
        print(x)
    }
    s37_show_opt(s37_o)
    if s37_o is None {
        s37_o = Some(%d)
        print(3720)
    }
    s37_show_opt(s37_o)
    var s37_iarr: [2]Option[i64] = [None, None]
    let s37_idx: i64 = s37_acc & 1
    s37_iarr[s37_idx] = Some(%d)
    if s37_iarr[s37_idx] is Some(x) {
        s37_iarr[s37_idx] = %s
        print(x)
    }
    s37_show_opt(s37_iarr[s37_idx])
    if s37_iarr[1 - s37_idx] is None {
        print(3721)
    }
    if s37_box.num is Some(x) {
        s37_box.num = %s
        print(x)
    }
    s37_show_opt(s37_box.num)
    if s37_box.num is None {
        print(3722)
    }
    var s37_calls: i64 = %d
    if s37_opt(mut s37_calls, %t) is Some(x) {
        print(x)
    }
    if s37_opt(mut s37_calls, %t) is None {
        print(3710)
    }
    if %s {
        print(3712)
    } else if s37_opt(mut s37_calls, %t) is Some(x) {
        print(x)
    }
    if %s {
        print(3713)
    } else if s37_opt(mut s37_calls, %t) is None {
        print(3714)
    }
    print(s37_calls)
    var s37_oarr: [2]Option[[2]i64] = %s
    if copy(s37_oarr[%d]) is Some(x) {
        s37_oarr[%d] = None
        print(x[0])
        print(x[1])
    }
    s37_show_opt_arr(copy(s37_oarr[%d]))
    if copy(s37_oarr[%d]) is None {
        print(3716)
    }
    if copy(s37_box.opt) is Some(x) {
        s37_box.opt = None
        print(x[0])
        print(x[1])
    }
    s37_show_opt_arr(copy(s37_box.opt))
    if copy(s37_box.opt) is None {
        print(3717)
    }
`, padVal, checkA, checkB, b0, b1, num0, tagVal, boxResPlace, checkC, checkD, boxResPlace, rName, arrInit, arrIdxPlace, rName, optRInit, optRPlace, innerRPlace,
		ov0, oSet, ov2, iv0, iarrSet, numSet,
		callInit, callOk1, callOk2, firstCond1, elseOk1, firstCond2, elseOk2,
		oarrInit, idx0, idx0, idx0, idx1)
	if structOrd%2 == 1 {
		p0 := 25 + g.rng37.intn(50)
		pDelta := 20 + g.rng37.intn(50)
		g.wf(`    arena s37_ar(128) {
        var s37_p: Pool[i64] = alloc_pool(mut s37_ar, 2)
        let s37_h = insert(mut s37_p, %d)
        if get(s37_p, s37_h) is Some(x) {
            drop set(mut s37_p, s37_h, x + %d)
            print(x)
        }
        s37_show_opt(get(s37_p, s37_h))
        drop remove(mut s37_p, s37_h)
        if get(s37_p, s37_h) is None {
            print(3718)
        }
    }
`, p0, pDelta)
	}
}
