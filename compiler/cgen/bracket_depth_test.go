package cgen

import (
	"maps"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/internal/builtin"
)

// 12.6 and 14.5. Leave exactly enough source bracket depth for each case.
func TestCStatementBracketDepth(t *testing.T) {
	const prefix = `union Choice {
    A(u8)
    B
}

struct World {
    things: Pool[u8]
}

fn step() -> i64 {
    return 1
}

fn main() {
    arena a(1024) {
        var out: List[u8] = alloc_list(mut a, 16)
        var at: i64 = 0
        var p: Pool[u8] = alloc_pool(mut a, 4)
        let h = insert(mut p, u8(1))
        var m: Map[i64, i64] = alloc_map(mut a, 4)
        var w = World { things: alloc_pool(mut a, 4) }
        var s: Saves[World] = alloc_saves(mut a, w, 1)
        var fs: []f32 = alloc_zeroed(mut a, 8)
        let v: Vec3 = zeroed()
        let lanes: f32x8 = zeroed()
        let quad: f32x4 = zeroed()
        let mask: boolx8 = zeroed()
        let n = clock_ns()
        let shift: u64 = 1
        let yes = n >= 0
        let o = Some(n)
        let raw: [1]u8 = filled(u8(1))
`
	statements := map[string]string{
		"binding":               "let value = n",
		"uninitialized binding": "var value: i64",
		"assignment":            "at = n",
		"compound assignment":   "at += n",
		"call":                  "print(n)",
		"if":                    "if yes {} else if yes {} else {}",
		"condition loop":        "for yes {}",
		"lane condition loop":   "for sqrt(lanes)[0] > 0.0 {}",
		"range loop":            "for i in 0..n {}",
		"infinite loop":         "for {\nbreak\n}",
		"arena":                 "arena inner(0) {}",
		"match":                 "match o {\nSome(x) {}\nNone {}\n}",
		"defer":                 "defer print(n)\nreturn",
		"defer bytes":           "defer append_bytes(mut out, n)\nreturn",
		"append_bytes cursor":   "append_bytes(mut out, o)",
		"read_bytes cursor":     "let value: Option[Choice] = read_bytes(out, mut at)",
		"return":                "return",
		"continue":              "for yes {\ncontinue\n}",
		"none":                  "let value: Option[i64] = None",
		"column allocation":     "let value: soa []Vec3 = alloc_filled(mut a, n, v)",
		"filled lanes":          "let value: f32x8 = filled(1.0)",
		"string view":           "let value = \"{([\"",
	}
	args := map[builtin.Operation]string{
		builtin.Attempt:        "mut a, step()",
		builtin.OptionOr:       "o, n",
		builtin.Checked:        "n, n",
		builtin.Saturating:     "n, n",
		builtin.Wrapping:       "n, n",
		builtin.Negate:         "n",
		builtin.Shift:          "n, shift",
		builtin.Print:          "n",
		builtin.Assert:         "yes",
		builtin.Select:         "yes, n, at",
		builtin.Copy:           "raw",
		builtin.Zeroed:         "",
		builtin.Filled:         "n",
		builtin.Clock:          "",
		builtin.AllocateZeroed: "mut a, n",
		builtin.AllocateFilled: "mut a, n, n",
		builtin.AllocateList:   "mut a, n",
		builtin.AllocatePool:   "mut a, n",
		builtin.AllocateMap:    "mut a, n",
		builtin.AllocateSaves:  "mut a, w, n",
		builtin.Save:           "mut s, 0, w",
		builtin.Restore:        "mut w, s, 0",
		builtin.PoolElement:    "mut p, raw[0]",
		builtin.Get:            "p, h",
		builtin.PoolSet:        "mut p, h, raw[0]",
		builtin.Remove:         "mut p, h",
		builtin.PoolIndex:      "p, n",
		builtin.MapPut:         "mut m, n, n",
		builtin.Append:         "mut out, 1",
		builtin.Clear:          "mut out",
		builtin.CopyString:     "mut a, raw",
		builtin.IsUTF8:         "raw",
		builtin.Dot:            "v, v",
		builtin.Cross:          "v, v",
		builtin.Sqrt:           "lanes",
		builtin.MaskReduce:     "mask",
		builtin.AppendBytes:    "mut out, raw",
		builtin.ReadBytes:      "out, mut at",
	}
	typed := map[builtin.Operation]string{
		builtin.Zeroed:         "i64",
		builtin.Filled:         "[2]i64",
		builtin.AllocateZeroed: "[]i64",
		builtin.AllocateFilled: "[]i64",
		builtin.AllocateList:   "List[u8]",
		builtin.AllocatePool:   "Pool[i64]",
		builtin.AllocateMap:    "Map[i64, i64]",
		builtin.AllocateSaves:  "Saves[World]",
		builtin.ReadBytes:      "Option[Vec3]",
	}
	for name := range builtin.Names() {
		b := builtin.Lookup(name)
		arguments, covered := args[b.Op]
		switch b.Op {
		case builtin.Tagged:
			arguments, covered = "n", true
			typ := "Result[i64, i64]"
			if b.Option {
				typ = "Option[i64]"
			}
			typed[b.Op] = typ
		case builtin.LaneLoad:
			arguments, covered = "fs, n", true
		case builtin.LaneStore:
			arguments, covered = "mut fs, n, lanes", true
			if b.LaneWidth == 4 {
				arguments = "mut fs, n, quad"
			}
		}
		if !covered {
			t.Errorf("missing depth-test arguments for builtin %s", name)
			continue
		}
		call := name + "(" + arguments + ")"
		if typ := typed[b.Op]; typ != "" {
			call = "let value: " + typ + " = " + call
		} else if !b.NoResult {
			call = "let value = " + call
		}
		statements[name] = call
	}
	for _, name := range slices.Sorted(maps.Keys(statements)) {
		t.Run(name, func(t *testing.T) {
			stmt := statements[name]
			levels := 254 - scanBracketDepth(t, stmt, false)
			source := prefix + strings.Repeat("if yes {\n", levels) + stmt + "\n" + strings.Repeat("}\n", levels+2)
			code := translateConstantData(t, source)
			scanBracketDepth(t, code, true)
			switch name {
			case "append_bytes", "read_bytes", "append_bytes cursor", "read_bytes cursor", "sqrt", "column allocation", "lane condition loop":
				t.Run("Clang", func(t *testing.T) { compileBracketLimitedC(t, code, false) })
			}
		})
	}
}

// 12.6, 14.5 and 28.5. Evaluate distinct lanes at the source bracket limit.
func TestCLaneConditionAtBracketLimit(t *testing.T) {
	const levels = 254
	var source strings.Builder
	source.WriteString(`fn main() {
    let a: [8]f32 = [1.0, 4.0, 9.0, 16.0, 25.0, 36.0, 49.0, 64.0]
    let x = load8(a, 0)
    let v: i32x4 = filled(2)
    var k: i64 = 0
`)
	for depth := 1; depth <= levels; depth++ {
		source.WriteString(strings.Repeat("    ", depth) + "if true {\n")
	}
	indent := strings.Repeat("    ", levels+1)
	source.WriteString(indent + "for k < 3 and sqrt(x)[7] > 7.0 and (v + v)[0] > 1 {\n")
	source.WriteString(indent + "    k += 1\n")
	source.WriteString(indent + "}\n")
	for depth := levels; depth > 0; depth-- {
		source.WriteString(strings.Repeat("    ", depth) + "}\n")
	}
	source.WriteString(`    print(k)
}
`)
	code := translateConstantData(t, source.String())
	if got := compileBracketLimitedC(t, code, true); got != "3\n" {
		t.Errorf("output = %q, want %q", got, "3\n")
	}
}

func compileBracketLimitedC(t *testing.T, code string, run bool) string {
	t.Helper()
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Skip("Clang is unavailable")
	}
	dir := t.TempDir()
	output := filepath.Join(dir, "program")
	args := []string{"-std=c11", "-pthread", "-Werror=missing-braces", "-fbracket-depth=256", "-x", "c", "-", "-o", output}
	if !run {
		args = append(args, "-c")
	} else {
		args = append(args, "-lm")
		if runtime.GOOS == "darwin" {
			// The emitted main checks the stack size on macOS.
			args = append(args, "-Wl,-stack_size,0x14800000")
		}
	}
	cmd := exec.CommandContext(t.Context(), clang, args...)
	cmd.Stdin = strings.NewReader(code)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Clang: %v\n%s", err, out)
	}
	if run {
		out, err := exec.CommandContext(t.Context(), output).CombinedOutput()
		if err != nil {
			t.Fatalf("run: %v\n%s", err, out)
		}
		return string(out)
	}
	return ""
}
