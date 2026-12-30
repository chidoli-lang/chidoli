package main

import (
	"debug/elf"
	"debug/macho"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	numPlaces         = 4
	padBaseBytes      = 64
	padStartSymbol    = "chidoli_bench_pad"
	padEndSymbol      = "chidoli_bench_pad_end"
	libPadStartSymbol = "chidoli_bench_lib_pad"
	libPadEndSymbol   = "chidoli_bench_lib_pad_end"
)

var (
	placeShifts    = [numPlaces]int{0, 16, 32, 48}
	versionSymbols = [3]string{"chdu_main", "bench_main", "bench_main"}
)

type alignFiles struct {
	padHeaders [numPlaces]string
	ccWrappers [numPlaces]string
}

func prepareAlignFiles(tmpDir, cc string, skipFiles ...string) (alignFiles, error) {
	return prepareAlignFilesNamed(tmpDir, cc, "", padStartSymbol, padEndSymbol, skipFiles...)
}

func prepareAlignFilesNamed(tmpDir, cc, prefix, startSym, endSym string, skipFiles ...string) (alignFiles, error) {
	var af alignFiles
	for p, shift := range placeShifts {
		hdr, err := writePadHeaderNamed(tmpDir, prefix, shift, startSym, endSym)
		if err != nil {
			return af, err
		}
		wrapper, err := writeCCWrapperNamed(tmpDir, cc, prefix, hdr, shift, skipFiles...)
		if err != nil {
			return af, err
		}
		af.padHeaders[p] = hdr
		af.ccWrappers[p] = wrapper
	}
	return af, nil
}

func padHeaderContent(shift int) (string, error) {
	return padHeaderContentNamed(shift, padStartSymbol, padEndSymbol)
}

func padHeaderContentNamed(shift int, startSym, endSym string) (string, error) {
	if shift < 0 || shift%4 != 0 {
		return "", fmt.Errorf("invalid shift %d: must be a non-negative multiple of 4", shift)
	}
	arm64Nops := (padBaseBytes + shift) / 4
	x86Nops := padBaseBytes + shift
	return fmt.Sprintf(`#if defined(__APPLE__)
#if defined(__aarch64__)
__asm__(
    ".text\n"
    ".p2align 6\n"
    ".globl _%s\n"
    "_%s:\n"
    ".rept %d\n"
    "nop\n"
    ".endr\n"
    ".globl _%s\n"
    "_%s:\n"
);
#elif defined(__x86_64__)
__asm__(
    ".text\n"
    ".p2align 6\n"
    ".globl _%s\n"
    "_%s:\n"
    ".rept %d\n"
    "nop\n"
    ".endr\n"
    ".globl _%s\n"
    "_%s:\n"
);
#else
#error "unsupported architecture for code alignment pad"
#endif
#else
#if defined(__aarch64__)
__asm__(
    ".pushsection .text\n"
    ".p2align 6\n"
    ".globl %s\n"
    "%s:\n"
    ".rept %d\n"
    "nop\n"
    ".endr\n"
    ".globl %s\n"
    "%s:\n"
    ".popsection\n"
);
#elif defined(__x86_64__)
__asm__(
    ".pushsection .text\n"
    ".p2align 6\n"
    ".globl %s\n"
    "%s:\n"
    ".rept %d\n"
    "nop\n"
    ".endr\n"
    ".globl %s\n"
    "%s:\n"
    ".popsection\n"
);
#else
#error "unsupported architecture for code alignment pad"
#endif
#endif
`,
		startSym, startSym, arm64Nops, endSym, endSym,
		startSym, startSym, x86Nops, endSym, endSym,
		startSym, startSym, arm64Nops, endSym, endSym,
		startSym, startSym, x86Nops, endSym, endSym,
	), nil
}

func writePadHeader(dir string, shift int) (string, error) {
	return writePadHeaderNamed(dir, "", shift, padStartSymbol, padEndSymbol)
}

func writePadHeaderNamed(dir, prefix string, shift int, startSym, endSym string) (string, error) {
	content, err := padHeaderContentNamed(shift, startSym, endSym)
	if err != nil {
		return "", err
	}
	name := fmt.Sprintf("pad_%d.h", shift)
	if prefix != "" {
		name = fmt.Sprintf("%s_pad_%d.h", prefix, shift)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func writeCCWrapper(dir, cc, padHeader string, shift int, skipFiles ...string) (string, error) {
	return writeCCWrapperNamed(dir, cc, "", padHeader, shift, skipFiles...)
}

func writeCCWrapperNamed(dir, cc, prefix, padHeader string, shift int, skipFiles ...string) (string, error) {
	var body strings.Builder
	body.WriteString("#!/bin/sh\nhas_c=0\nfor arg in \"$@\"; do\n    case \"$arg\" in\n        *.c|-)\n")
	if len(skipFiles) > 0 {
		quoted := make([]string, len(skipFiles))
		for i, f := range skipFiles {
			quoted[i] = shQuote(f)
		}
		fmt.Fprintf(&body, "            case \"$arg\" in\n                %s) continue ;;\n            esac\n",
			strings.Join(quoted, "|"))
	}
	body.WriteString("            has_c=1\n            break\n            ;;\n    esac\ndone\nif [ \"$has_c\" -eq 1 ]; then\n")
	fmt.Fprintf(&body, "    exec %s -include %s \"$@\"\nfi\nexec %s \"$@\"\n",
		shQuote(cc), shQuote(padHeader), shQuote(cc))
	name := fmt.Sprintf("cc_pad_%d.sh", shift)
	if prefix != "" {
		name = fmt.Sprintf("cc_%s_pad_%d.sh", prefix, shift)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body.String()), 0o755); err != nil {
		return "", err
	}
	return path, nil
}

func withEnv(env []string, key, val string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			if !replaced {
				out = append(out, prefix+val)
				replaced = true
			}
			continue
		}
		out = append(out, kv)
	}
	if !replaced {
		out = append(out, prefix+val)
	}
	return out
}

func machoSymbolAddr(syms []macho.Symbol, name string) (uint64, error) {
	want := "_" + name
	for _, sym := range syms {
		if sym.Type&0xe0 != 0 || sym.Sect == 0 {
			continue
		}
		if sym.Name == want {
			return sym.Value, nil
		}
	}
	return 0, fmt.Errorf("symbol %q not found in Mach-O symbol table", want)
}

// elfShiftTarget returns the first function symbol (STT_FUNC) at or above the
// end of the alignment pad in the same section, and the address of mainName
// itself, verifying that mainName exists in that section at or after the pad end.
func elfShiftTarget(syms []elf.Symbol, mainName string) (string, uint64, uint64, error) {
	return elfShiftTargetWithPad(syms, mainName, padStartSymbol, padEndSymbol)
}

func elfShiftTargetWithPad(syms []elf.Symbol, mainName, padStart, padEndSym string) (string, uint64, uint64, error) {
	var padEnd elf.Symbol
	foundPadEnd := false
	for _, sym := range syms {
		if sym.Section == elf.SHN_UNDEF {
			continue
		}
		if sym.Name == padEndSym {
			padEnd = sym
			foundPadEnd = true
			break
		}
	}
	if !foundPadEnd {
		return "", 0, 0, fmt.Errorf("pad end symbol %q not found in ELF symbol table", padEndSym)
	}

	var mainSym elf.Symbol
	foundMain := false
	for _, sym := range syms {
		if sym.Section == elf.SHN_UNDEF {
			continue
		}
		if sym.Name == mainName {
			mainSym = sym
			foundMain = true
			break
		}
	}
	if !foundMain {
		return "", 0, 0, fmt.Errorf("symbol %q not found in ELF symbol table", mainName)
	}
	if mainSym.Section != padEnd.Section {
		return "", 0, 0, fmt.Errorf("symbol %q is in section %d, expected pad section %d", mainName, mainSym.Section, padEnd.Section)
	}
	if mainSym.Value < padEnd.Value {
		return "", 0, 0, fmt.Errorf("symbol %q at 0x%x lies before pad end %q at 0x%x", mainName, mainSym.Value, padEndSym, padEnd.Value)
	}

	var first elf.Symbol
	foundFirst := false
	for _, sym := range syms {
		if sym.Section != padEnd.Section {
			continue
		}
		if elf.ST_TYPE(sym.Info) != elf.STT_FUNC {
			continue
		}
		if sym.Name == "" || sym.Name == padStart || sym.Name == padEndSym {
			continue
		}
		if sym.Value < padEnd.Value {
			continue
		}
		if !foundFirst || sym.Value < first.Value || (sym.Value == first.Value && sym.Name < first.Name) {
			first = sym
			foundFirst = true
		}
	}
	if !foundFirst {
		return "", 0, 0, fmt.Errorf("no function symbol found at or after pad end %q (0x%x) in section %d", padEndSym, padEnd.Value, padEnd.Section)
	}
	return first.Name, first.Value, mainSym.Value, nil
}

func checkELFPadSize(syms []elf.Symbol, padStart, padEnd string, want uint64) error {
	var start, end *elf.Symbol
	for i, sym := range syms {
		if sym.Section == elf.SHN_UNDEF {
			continue
		}
		switch sym.Name {
		case padStart:
			start = &syms[i]
		case padEnd:
			end = &syms[i]
		}
	}
	if start == nil || end == nil || start.Section != end.Section || end.Value-start.Value != want {
		return fmt.Errorf("no pad %q..%q of size %d", padStart, padEnd, want)
	}
	return nil
}

func shiftTargetAddr(binPath, mainName string) (string, uint64, error) {
	name, addr, _, err := shiftTargetAddrWithPad(binPath, mainName, padStartSymbol, padEndSymbol, -1)
	return name, addr, err
}

func shiftTargetAddrWithPad(binPath, mainName, padStart, padEnd string, wantShift int) (string, uint64, uint64, error) {
	mf, mErr := macho.Open(binPath)
	if mErr == nil {
		defer mf.Close()
		if mf.Symtab == nil {
			return "", 0, 0, fmt.Errorf("%s: missing Mach-O symbol table", filepath.Base(binPath))
		}
		if wantShift >= 0 {
			startAddr, err := machoSymbolAddr(mf.Symtab.Syms, padStart)
			if err != nil {
				return "", 0, 0, fmt.Errorf("%s: %w", filepath.Base(binPath), err)
			}
			endAddr, err := machoSymbolAddr(mf.Symtab.Syms, padEnd)
			if err != nil {
				return "", 0, 0, fmt.Errorf("%s: %w", filepath.Base(binPath), err)
			}
			wantSize := uint64(padBaseBytes + wantShift)
			if endAddr < startAddr || endAddr-startAddr != wantSize {
				return "", 0, 0, fmt.Errorf("%s: pad %q..%q has size %d, want %d",
					filepath.Base(binPath), padStart, padEnd, endAddr-startAddr, wantSize)
			}
		}
		addr, err := machoSymbolAddr(mf.Symtab.Syms, mainName)
		if err != nil {
			return "", 0, 0, fmt.Errorf("%s: %w", filepath.Base(binPath), err)
		}
		return mainName, addr, addr, nil
	}

	ef, eErr := elf.Open(binPath)
	if eErr == nil {
		defer ef.Close()
		syms, err := ef.Symbols()
		if err != nil {
			return "", 0, 0, fmt.Errorf("%s: read ELF symbols: %w", filepath.Base(binPath), err)
		}
		if wantShift >= 0 {
			if err := checkELFPadSize(syms, padStart, padEnd, uint64(padBaseBytes+wantShift)); err != nil {
				return "", 0, 0, fmt.Errorf("%s: %w", filepath.Base(binPath), err)
			}
		}
		name, addr, symAddr, err := elfShiftTargetWithPad(syms, mainName, padStart, padEnd)
		if err != nil {
			return "", 0, 0, fmt.Errorf("%s: %w", filepath.Base(binPath), err)
		}
		return name, addr, symAddr, nil
	}

	return "", 0, 0, fmt.Errorf("%s: cannot read symbol table (Mach-O: %v; ELF: %v)", filepath.Base(binPath), mErr, eErr)
}

// checkShiftAddrs verifies that four code addresses occupy four distinct
// positions modulo 64, spaced 16 bytes apart (that is, equal modulo 16).
func checkShiftAddrs(addrs [numPlaces]uint64) error {
	baseMod16 := addrs[0] % 16
	var seen [numPlaces]bool
	for i, addr := range addrs {
		if addr%16 != baseMod16 {
			return fmt.Errorf("addresses not 16 bytes apart modulo 64: shift +%d at 0x%x (mod 64 = %d, mod 16 = %d), expected mod 16 = %d (all: %s)",
				placeShifts[i], addr, addr%64, addr%16, baseMod16, formatAddrs(addrs))
		}
		slot := (addr % 64) / 16
		if seen[slot] {
			return fmt.Errorf("duplicate address modulo 64: shift +%d at 0x%x (mod 64 = %d) collides with another shift (all: %s)",
				placeShifts[i], addr, addr%64, formatAddrs(addrs))
		}
		seen[slot] = true
	}
	return nil
}

func formatAddrs(addrs [numPlaces]uint64) string {
	parts := make([]string, numPlaces)
	for i, a := range addrs {
		parts[i] = fmt.Sprintf("+%d:0x%x(mod64=%d)", placeShifts[i], a, a%64)
	}
	return strings.Join(parts, ", ")
}

func formatNames(names [numPlaces]string) string {
	parts := make([]string, numPlaces)
	for i, n := range names {
		parts[i] = fmt.Sprintf("+%d:%s", placeShifts[i], n)
	}
	return strings.Join(parts, ", ")
}

func checkShiftTargets(names [numPlaces]string, addrs [numPlaces]uint64) error {
	for i := 1; i < numPlaces; i++ {
		if names[i] != names[0] {
			return fmt.Errorf("first function after pad differs across builds: %s", formatNames(names))
		}
	}
	if err := checkShiftAddrs(addrs); err != nil {
		return fmt.Errorf("%s: %w", names[0], err)
	}
	return nil
}

func checkELFShiftSyms(places [numPlaces][]elf.Symbol, mainName string) error {
	return checkELFShiftSymsWithPad(places, mainName, padStartSymbol, padEndSymbol, false)
}

func checkELFShiftSymsWithPad(places [numPlaces][]elf.Symbol, mainName, padStart, padEnd string, checkMainShift bool) error {
	var names [numPlaces]string
	var addrs [numPlaces]uint64
	var symAddrs [numPlaces]uint64
	for p := 0; p < numPlaces; p++ {
		name, addr, symAddr, err := elfShiftTargetWithPad(places[p], mainName, padStart, padEnd)
		if err != nil {
			return fmt.Errorf("shift +%d: %w", placeShifts[p], err)
		}
		names[p] = name
		addrs[p] = addr
		symAddrs[p] = symAddr
	}
	if err := checkShiftTargets(names, addrs); err != nil {
		return err
	}
	if checkMainShift {
		if err := checkShiftAddrs(symAddrs); err != nil {
			return fmt.Errorf("%s: %w", mainName, err)
		}
	}
	return nil
}

func verifyWorkloadShifts(bins [3][numPlaces]string, w workloadSpec) error {
	for v := 0; v < 3; v++ {
		if w.hostFile != "" {
			if err := verifyBinSetShifts(bins[v], "bench_main", padStartSymbol, padEndSymbol, true, false); err != nil {
				return fmt.Errorf("%s (%s host): %w", w.name, versionNames[v], err)
			}
			if err := verifyBinSetShifts(bins[v], w.libSymbol, libPadStartSymbol, libPadEndSymbol, true, true); err != nil {
				return fmt.Errorf("%s (%s library): %w", w.name, versionNames[v], err)
			}
			continue
		}
		if v == 0 && w.alignedSymbols[0] != "" {
			for _, sym := range w.alignedSymbols {
				if err := verifyAligned(bins[v], sym); err != nil {
					return fmt.Errorf("%s (%s): %w", w.name, versionNames[v], err)
				}
			}
			continue
		}
		if err := verifyBinSetShifts(bins[v], versionSymbols[v], padStartSymbol, padEndSymbol, false, false); err != nil {
			return fmt.Errorf("%s (%s): %w", w.name, versionNames[v], err)
		}
	}
	return nil
}

// verifyAligned checks builds whose code after an aligned function cannot
// move: each has the pad of its own size, and sym still starts a block.
func verifyAligned(bins [numPlaces]string, sym string) error {
	for p, bin := range bins {
		_, _, addr, err := shiftTargetAddrWithPad(bin, sym, padStartSymbol, padEndSymbol, placeShifts[p])
		if err != nil {
			return fmt.Errorf("shift +%d: %w", placeShifts[p], err)
		}
		if addr%64 != 0 {
			return fmt.Errorf("shift +%d: %s at 0x%x is not aligned to 64 bytes", placeShifts[p], sym, addr)
		}
	}
	return nil
}

func verifyBinSetShifts(bins [numPlaces]string, sym, padStart, padEnd string, checkPadSize, checkSymShift bool) error {
	var names [numPlaces]string
	var addrs [numPlaces]uint64
	var symAddrs [numPlaces]uint64
	for p := 0; p < numPlaces; p++ {
		wantShift := -1
		if checkPadSize {
			wantShift = placeShifts[p]
		}
		name, addr, symAddr, err := shiftTargetAddrWithPad(bins[p], sym, padStart, padEnd, wantShift)
		if err != nil {
			return fmt.Errorf("shift +%d: %w", placeShifts[p], err)
		}
		names[p] = name
		addrs[p] = addr
		symAddrs[p] = symAddr
	}
	if err := checkShiftTargets(names, addrs); err != nil {
		return err
	}
	if checkSymShift {
		if err := checkShiftAddrs(symAddrs); err != nil {
			return fmt.Errorf("%s: %w", sym, err)
		}
	}
	return nil
}
