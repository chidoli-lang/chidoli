package cgen

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/internal/builtin"
)

func TestLaneCLayouts(t *testing.T) {
	for name, info := range builtin.Types {
		if info.Lanes == 0 {
			continue
		}
		t.Run(name, func(t *testing.T) {
			source := fmt.Sprintf("fn keep(v: %s) -> %s {\n    return v\n}\n\nfn main() {}\n", name, name)
			var out strings.Builder
			frames, ds, err := Translate(parse(t, source), "lanes.chi", false, &out)
			if ds != nil || err != nil {
				t.Fatalf("translate: %v, %v", ds, err)
			}
			elem := map[string]string{"f32": "float", "i32": "int32_t", "u32": "uint32_t", "f64": "double", "": "int32_t"}[info.LaneElement]
			align := int64(4)
			if info.LaneElement == "f64" {
				align = 8
			}
			ctype := "chd_" + name
			for _, want := range []string{
				fmt.Sprintf("typedef struct { %s e[%d]; } %s;", elem, info.Lanes, ctype),
				fmt.Sprintf("_Static_assert(sizeof(%s) == %d && _Alignof(%s) == %d", ctype, align*info.Lanes, ctype, align),
				"= chd_args->chdu_v;",
			} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("missing C %q", want)
				}
			}
			if got, want := frames["chdu_keep"], 256+3*align*info.Lanes; got != want {
				t.Errorf("frame cost = %d, want %d", got, want)
			}
		})
	}
}

func TestLaneCOperations(t *testing.T) {
	code := translateConstantData(t, `fn compute(a: f32x8, b: f32x8) -> f32x8 {
    return -(a * b + a - b) / b
}

fn blend(xs: ref []f32, i: u64, a: f32x8, b: f32x8) -> f32x8 {
    let x = load8(xs, i)
    let m = (x < a) & (x <= b) | ~(a == b)
    let n = (x > a) | (x >= b) & (a != b)
    return select(m & n, a, b)
}

fn main() {}
`)
	// 28.2 and 28.6. Neither function needs a loop or a pointer cast.
	loop := regexp.MustCompile(`\b(for|while)\s*\(`)
	pointerCast := regexp.MustCompile(`\(\s*(const\s+)?\w+\s*\*\s*\)`)
	for _, tc := range []struct {
		name    string
		vectors int
	}{{"compute", 2}, {"blend", 5}, {"main", 0}} {
		body := generatedFunction(t, code, tc.name)
		if strings.Count(body, "vector_size(16)") != tc.vectors || loop.MatchString(body) || pointerCast.MatchString(body) {
			t.Errorf("expected %d local vectors without loops or pointer casts in %s:\n%s", tc.vectors, tc.name, body)
		}
	}
	// Form the data pointer only after the span check.
	body := generatedFunction(t, code, "blend")
	before, after, ok := strings.Cut(body, ".len - 8) chd_stop(\"R0201\"")
	if !ok || !strings.Contains(before, ".len < 8 || ") || strings.Contains(before, ".p +") ||
		!strings.Contains(after, "__builtin_memcpy(") || !strings.Contains(after, ".p + (uint64_t)") {
		t.Error("missing checked load")
	}
	for _, expr := range []string{"chd_fx * chd_fy", "chd_fx + chd_fy", "chd_fx < chd_fy", "(chd_im & chd_ix) | (~chd_im & chd_iy)"} {
		if got := strings.Count(code, "= "+expr+";"); got != 2 {
			t.Errorf("got %d groups for %q, want 2", got, expr)
		}
	}
	for _, forbidden := range []string{"vector_size(32)", "fmaf("} {
		if strings.Contains(code, forbidden) {
			t.Errorf("found %q in generated C", forbidden)
		}
	}
}

// 28.6. Each pair of doubles needs two widened mask lanes. Reuse the
// scratch vectors across selects without scalarizing the result.
func TestDoubleLaneSelectGroups(t *testing.T) {
	load := regexp.MustCompile(`__builtin_memcpy\(&chd_mask2, &\w+\.e\[(\d+)\], sizeof\(chd_mask2\)\);`)
	for _, width := range []int{4, 8} {
		code := translateConstantData(t, fmt.Sprintf(`fn blend(a: f64x%[1]d, b: f64x%[1]d, m: boolx%[1]d) -> f64x%[1]d {
    let x = select(m, a, b)
    return select(m, b, x)
}

fn main() {}
`, width))
		body := generatedFunction(t, code, "blend")
		if strings.Count(body, "vector_size(8)") != 1 || strings.Count(body, "vector_size(16)") != 3 {
			t.Errorf("f64x%d: expected one shared mask pair and three wide vectors", width)
		}
		checkMaskPairOffsets(t, body, load, width, 2)
		for _, expr := range []string{
			"__builtin_memcpy(&chd_mask2, ",
			"chd_lm = __builtin_convertvector(chd_mask2, __typeof__(chd_lm));",
			"chd_lx = (chd_lm & chd_lx) | (~chd_lm & chd_ly);",
		} {
			if got := strings.Count(body, expr); got != width {
				t.Errorf("f64x%d: got %d groups for %q, want %d", width, got, expr, width)
			}
		}
	}
}

// 28.6. Narrow each pair of comparison results together. Arithmetic alone
// needs no mask storage.
func TestDoubleLaneComparisonGroups(t *testing.T) {
	store := regexp.MustCompile(`__builtin_memcpy\(&\w+\.e\[(\d+)\], &chd_mask2, sizeof\(chd_mask2\)\);`)
	scalar := regexp.MustCompile(`\.e\[\d+\] =`)
	for _, width := range []int{4, 8} {
		code := translateConstantData(t, fmt.Sprintf(`fn less(a: f64x%[1]d, b: f64x%[1]d) -> boolx%[1]d {
    return a < b
}

fn add(a: f64x%[1]d, b: f64x%[1]d) -> f64x%[1]d {
    return a + b
}

fn main() {}
`, width))
		body := generatedFunction(t, code, "less")
		if strings.Count(body, "int32_t chd_mask2 __attribute__((vector_size(8)));") != 1 {
			t.Errorf("f64x%d: expected one shared mask pair", width)
		}
		if got := strings.Count(body, "chd_mask2 = __builtin_convertvector(chd_lx, __typeof__(chd_mask2));"); got != width/2 {
			t.Errorf("f64x%d: got %d mask conversions, want %d", width, got, width/2)
		}
		checkMaskPairOffsets(t, body, store, width, 1)
		if scalar.MatchString(body) {
			t.Errorf("f64x%d: found a scalar lane store in comparison", width)
		}
		if strings.Contains(generatedFunction(t, code, "add"), "chd_mask2") {
			t.Errorf("f64x%d: unexpected mask pair in arithmetic", width)
		}
	}
}

func checkMaskPairOffsets(t *testing.T, body string, transfer *regexp.Regexp, width, operations int) {
	t.Helper()
	matches := transfer.FindAllStringSubmatch(body, -1)
	if want := operations * width / 2; len(matches) != want {
		t.Errorf("f64x%d: got %d mask pair copies matching %s, want %d", width, len(matches), transfer, want)
	}
	for i, match := range matches {
		if want := fmt.Sprint(2 * i % width); match[1] != want {
			t.Errorf("f64x%d: mask pair copy %d has offset %s, want %s", width, i, match[1], want)
		}
	}
}

// 28.5 and 28.6. Count every lane of a mask exactly once with a signed sum.
func TestCountOfLaneComparisonC(t *testing.T) {
	const source = `fn count(a: %[1]s, b: %[1]s) -> i64 {
    return count_of((a < b))
}

fn count_mask(m: boolx%[2]d) -> i64 {
    return count_of(m)
}

fn count_let(a: %[1]s, b: %[1]s) -> i64 {
    let m = (a < b)
    return count_of(m)
}

fn count_var(a: %[1]s, b: %[1]s) -> i64 {
    var m = a < b
    return count_of(m)
}

fn main() {}
`
	sum := regexp.MustCompile(`int64_t chdt_\w+ = (-\((chdt_\w+)\.e\[0\][^;\n]*\));`)
	for _, width := range []int{4, 8} {
		for _, elem := range []string{"f32", "i32", "u32", "f64"} {
			typ := fmt.Sprintf("%sx%d", elem, width)
			t.Run(typ, func(t *testing.T) {
				code := translateConstantData(t, fmt.Sprintf(source, typ, width))
				for _, name := range []string{"count", "count_let", "count_var", "count_mask"} {
					body := generatedFunction(t, code, name)
					match := sum.FindStringSubmatch(body)
					if match == nil {
						t.Errorf("missing signed sum in %s for %s:\n%s", name, typ, body)
						continue
					}
					lanes := make([]string, width)
					for k := range lanes {
						lanes[k] = fmt.Sprintf("%s.e[%d]", match[2], k)
					}
					want := "-(" + strings.Join(lanes, " + ") + ")"
					if match[1] != want || strings.Contains(body, " != 0);") {
						t.Errorf("%s for %s: count expression = %s, want %s", name, typ, match[1], want)
					}
				}
			})
		}
	}
}

// 28.6. Finish every group and reduce overflow before copying any result.
func TestCheckedLaneCOperations(t *testing.T) {
	code := translateConstantData(t, `fn add(a: mut i32x8, b: i32x8) {
    a += b
}

fn sub(a: mut u32x8, b: u32x8) {
    a -= b
}

fn main() {}
`)
	for _, name := range []string{"add", "sub"} {
		body := generatedFunction(t, code, name)
		before, after, ok := strings.Cut(body, `chd_stop("R0101"`)
		if !ok || strings.Contains(after, `chd_stop("R0101"`) ||
			strings.Count(before, " |= ") != 1 || strings.Count(after, "__builtin_memcpy(") != 2 {
			t.Errorf("expected two groups, one check and then two copies in %s:\n%s", name, body)
		}
	}
}

// 28.6 emits a separate sign test for signed indices.
func TestLaneTransferSignedGuard(t *testing.T) {
	code := translateConstantData(t, `fn load_at(xs: ref []f32, i: i64) -> f32x4 {
    return load4(xs, i)
}

fn store_at(xs: mut []f32, i: i64, v: f32x8) {
    store8(mut xs, i, v)
}

fn main() {}
`)
	pattern := regexp.MustCompile(`if \(\w+ < 0 \|\| \(uint64_t\)\w+\.len < [48] \|\| .*chd_stop\("R0201"`)
	for _, name := range []string{"load_at", "store_at"} {
		body := generatedFunction(t, code, name)
		if !pattern.MatchString(body) {
			t.Errorf("missing signed span guard in %s:\n%s", name, body)
		}
	}
}

// 28.6 and 11.8. Repeating lane expressions adds straight-line work
// without adding C loops, assignments of single lanes, whose subscripts a
// sanitizer checks, or growing the function's vector scratch.
func TestLaneCRepeatedExpressions(t *testing.T) {
	for _, count := range []int{8, 64} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			code := translateConstantData(t, "fn work(a: mut f32x8, b: f32x8) {\n"+
				strings.Repeat("    a = sqrt(a) + filled(b[1])\n", count)+
				"}\n\nfn main() {}\n")
			body := generatedFunction(t, code, "work")
			loop := regexp.MustCompile(`\b(for|while)\s*\(`)
			if got := len(loop.FindAllStringIndex(body, -1)); got != 0 {
				t.Errorf("got %d C loops, want 0", got)
			}
			// A designator starts at the dot, without a base expression.
			if got := len(regexp.MustCompile(`[\w)\]]\.e\[\w+\] = `).FindAllString(body, -1)); got != 0 {
				t.Errorf("got %d assignments of single lanes, want 0", got)
			}
			if got := strings.Count(body, "vector_size(16)"); got != 2 {
				t.Errorf("got %d vector scratch declarations, want 2", got)
			}
			if got := strings.Count(body, "__builtin_sqrtf("); got != 8*count {
				t.Errorf("got %d scalar square roots, want %d", got, 8*count)
			}
		})
	}
}

// 21.9 items 1, 2 and 4 exclude lanes fields, calls producing lanes and
// reads of lanes parameters from loop functions.
func TestLaneColumnLoop(t *testing.T) {
	for _, tc := range []struct {
		typ, rhs, field string
		loopFunction    bool
	}{
		{"f32x4", "(v + w)[0]", "f32", false},
		{"f32", "(make_lanes(v) + make_lanes(w))[0]", "f32", false},
		{"f32", "v + w", "f32", true},
		{"f32", "v + w", "f32x4", false},
		{"f32", "v + w", "boolx8", false},
	} {
		t.Run(tc.typ+" "+tc.field+" "+tc.rhs, func(t *testing.T) {
			code := translateConstantData(t, fmt.Sprintf(`struct P {
    x: f32
    y: %[3]s
}

fn make_lanes(x: f32) -> f32x4 {
    return filled(x)
}

fn step(ps: mut soa []P, n: i64, v: %[1]s, w: %[1]s) {
    for i in 0..n {
        ps[i].x = %[2]s
    }
}

fn main() {}
`, tc.typ, tc.rhs, tc.field))
			body := generatedFunction(t, code, "step")
			if strings.Count(code, "for (int64_t chdu_i = ") != 2 || (len(loopFunctionNames(code, "step")) != 0) != tc.loopFunction {
				t.Fatalf("want two loop copies with loop function = %t:\n%s", tc.loopFunction, body)
			}
		})
	}
}
