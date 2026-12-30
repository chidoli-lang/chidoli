package main

import (
	"debug/elf"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/bench/benchutil"
)

// Code after an aligned function stays at one place in all four builds. That
// is accepted only for functions named in the workload, only for Chidoli,
// and only if every build has its own pad and every such function is aligned.
func TestVerifyAligned(t *testing.T) {
	dir := t.TempDir()
	cc := benchutil.CCompiler()
	align, err := prepareAlignFiles(dir, cc)
	if err != nil {
		t.Fatal(err)
	}
	build := func(name, first, second string) (bins [numPlaces]string) {
		src := filepath.Join(dir, name+".c")
		code := "__attribute__((noinline, used)) " + first + " static int f(int x) { return x * 3 + 1; }\n" +
			"__attribute__((noinline, used)) " + second + " static int g(int x) { return f(x) * 5; }\n" +
			"__attribute__((noinline, used)) static int chdu_main(void) { return g(2); }\n" +
			"__attribute__((noinline, used)) static int bench_main(void) { return chdu_main(); }\n" +
			"int main(void) { return bench_main() != 35; }\n"
		if err := os.WriteFile(src, []byte(code), 0o644); err != nil {
			t.Fatal(err)
		}
		for p := range bins {
			bins[p] = filepath.Join(dir, fmt.Sprintf("%s_%d", name, p))
			if out, err := exec.Command(cc, "-std=c11", "-O2", "-include", align.padHeaders[p], src, "-o", bins[p]).CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
		}
		return bins
	}
	const aligned = "__attribute__((aligned(64)))"
	moved, fixed := build("moved", "", ""), build("fixed", aligned, aligned)
	half := build("half", aligned, "")
	w := workloadSpec{name: "w", alignedSymbols: [2]string{"f", "g"}}
	samePad := fixed
	samePad[1] = fixed[0]
	for _, tc := range []struct {
		name string
		bins [3][numPlaces]string
		w    workloadSpec
		want string
	}{
		{"four places", [3][numPlaces]string{moved, moved, moved}, w, ""},
		{"aligned", [3][numPlaces]string{fixed, moved, moved}, w, ""},
		{"second function not aligned", [3][numPlaces]string{half, moved, moved}, w, "g at 0x"},
		{"wrong pad", [3][numPlaces]string{samePad, moved, moved}, w, "pad"},
		{"not named", [3][numPlaces]string{fixed, moved, moved}, workloadSpec{name: "w"}, "duplicate address"},
		{"missing function", [3][numPlaces]string{fixed, moved, moved}, workloadSpec{name: "w", alignedSymbols: [2]string{"f", "h"}}, `h" not found`},
		{"checked C", [3][numPlaces]string{fixed, fixed, moved}, w, "duplicate address"},
		{"unchecked C", [3][numPlaces]string{fixed, moved, fixed}, w, "duplicate address"},
	} {
		err := verifyWorkloadShifts(tc.bins, tc.w)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestCheckELFPadSize(t *testing.T) {
	const text elf.SectionIndex = 14
	start, end := elfLabelSym(padStartSymbol, text, 0x1040), elfLabelSym(padEndSymbol, text, 0x1090)
	for _, tc := range []struct {
		name string
		syms []elf.Symbol
		ok   bool
	}{
		{"right size", []elf.Symbol{end, start}, true},
		{"wrong size", []elf.Symbol{start, elfLabelSym(padEndSymbol, text, 0x1080)}, false},
		{"no start", []elf.Symbol{end}, false},
		{"no end", []elf.Symbol{start}, false},
		{"two sections", []elf.Symbol{start, elfLabelSym(padEndSymbol, text+1, 0x1090)}, false},
		{"undefined end", []elf.Symbol{start, elfLabelSym(padEndSymbol, elf.SHN_UNDEF, 0x1090)}, false},
	} {
		if err := checkELFPadSize(tc.syms, padStartSymbol, padEndSymbol, 0x50); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}
