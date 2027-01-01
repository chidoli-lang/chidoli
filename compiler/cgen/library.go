package cgen

import (
	"bufio"
	"fmt"
	"io"
	"strings"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/check"
)

// TranslateLibrary checks and translates a library with the C interface of section 35.
func TranslateLibrary(tree *ast.Program, path string, virtualClock bool, singleLoops map[string]bool, out io.Writer) (StackFrames, *check.Diagnostics, error) {
	checked, diagnostic := check.AnalyzeForLibrary(tree)
	if diagnostic != nil {
		return StackFrames{}, diagnostic, nil
	}
	frames, err := (Recording{}).generateC(tree, checked, path, virtualClock, true, singleLoops, out)
	return frames, nil, err
}

func exportParam(i int, _ ast.Member) string { return fmt.Sprintf("chd_p%d", i) }

func (g *generator) writeExports(out io.Writer, frames *StackFrames) error {
	code := bufio.NewWriter(out)
	code.WriteString("\n#line 1 \"<chidoli exports>\"\n")
	var largest int64
	worlds := make(map[check.Type]bool)
	for _, decl := range g.tree.Decls {
		fn, ok := decl.(*ast.Function)
		if !ok || fn.Export == nil {
			continue
		}
		body := g.program.Body(fn)
		largest = max(largest, body.FrameCost())
		token := func(t check.Type) {
			if t != (check.Type{}) && t.IsManagedStruct() && !worlds[t] {
				worlds[t] = true
				fmt.Fprintf(code, "static const unsigned char %s_type = 0;\n", g.cType(t))
			}
		}
		for _, p := range fn.Params {
			token(body.Resolve(p.Type))
		}
		token(body.Resolve(fn.Result))
	}
	reserve := 65536
	if g.byteDepth >= 0 {
		reserve += 4096 * (g.byteDepth + 2)
	}
	fmt.Fprintf(code, "#define CHD_LIBRARY_RESERVE INT64_C(%d)\n#define CHD_EXPORT_COST INT64_C(%d)\n#define CHD_STACK_LIMIT UINT64_C(%d)\n",
		reserve, largest, check.StackBudget)
	for _, decl := range g.tree.Decls {
		switch d := decl.(type) {
		case *ast.Export:
			exportLabel(code, frames, LibraryStart, string(d.Symbol.Value), "void *, int64_t, int64_t")
			code.WriteString(cLibraryStart)
		case *ast.Function:
			if d.Export != nil {
				g.writeExport(code, frames, d)
			}
		case *ast.Binding, *ast.Distinct, *ast.Extern, *ast.Import, *ast.Resource, *ast.Struct, *ast.Union:
		default:
			panic("unexpected declaration in library")
		}
	}
	return code.Flush()
}

func exportLabel(out io.Writer, frames *StackFrames, name, symbol, params string) {
	fmt.Fprintf(out, "int32_t %s(%s) __asm__(chd_stringify(__USER_LABEL_PREFIX__) %q);\n", name, params, symbol)
	// Clang can report the assembly label, while GCC can report the C name.
	frames.Symbols[name] = Frame{Kind: FrameExport, Limit: boundaryLimit, Report: AnyReport}
	frames.ExportLabels[symbol] = name
}

func (g *generator) writeExport(out *bufio.Writer, frames *StackFrames, fn *ast.Function) {
	body := g.program.Body(fn)
	names := g.functionNames(fn.Name, 0)
	result := body.Resolve(fn.Result)
	opening := result != (check.Type{}) && result.IsManagedStruct()
	name := "chd_export_" + names.symbol
	const resultName = "chd_result"
	abi := g.abi
	abi.structAliases = true
	params := abi.exportSignature(fn, exportParam, resultName)
	exportLabel(out, frames, name, string(fn.Export.Symbol.Value), params)
	fmt.Fprintf(out, "int32_t %s(%s) {\n", name, params)
	out.WriteString(`    if (!chd_lock()) return -1;
    if (!chd_started) return chd_unlock(-2);
`)
	var count int
	var close strings.Builder
	var values []string
	direct := g.directParams(fn)
	addArgument := func(field, value string) {
		if !direct {
			value = "." + field + " = " + value
		}
		values = append(values, value)
	}
	var block string
	ranges := 1 // Work block.
	for _, p := range fn.Params {
		if p.Mode.Kind != "" {
			ranges++
		}
	}
	if fn.Result != nil {
		ranges++
	}
	if ranges > 1 {
		fmt.Fprintf(out, "    chd_range ranges[%d];\n    int32_t status;\n", ranges)
	}
	rangeCheck := func(ptr, length string, size, minimum, alignment int64, writable bool) string {
		slot := fmt.Sprintf("&ranges[%d]", count)
		count++
		fmt.Fprintf(out, "    status = chd_check_range(%s, %s, %s, %d, %d, %d, %t);\n    if (status != 0) return chd_unlock(status);\n",
			slot, ptr, length, size, minimum, alignment, writable)
		return slot
	}
	for i, p := range fn.Params {
		t, param := body.Resolve(p.Type), exportParam(i, p)
		arg := param
		readOnly := p.Mode.Kind == "ref"
		if p.Mode.Kind != "" {
			switch {
			case t.Kind() == check.ArenaKind:
				block = param
				rangeCheck(param, param+"_len_", 1, 32+result.Size(), 16, true)
				arg = "&chd_storage"
			case t.Kind() == check.StringKind || t.Kind() == check.SliceKind:
				length := param + "_len_"
				element := g.elementType(t.Elem())
				rangeCheck(param, length, t.Elem().Size(), 0, t.Elem().Align(), !readOnly)
				if t.Kind() == check.StringKind {
					fmt.Fprintf(out, "    if (!chd_is_utf8(%s, %s)) return chd_unlock(-5);\n", param, length)
					element = "const " + element
				}
				fallback := element
				if readOnly && t.Kind() == check.SliceKind {
					fallback = "const " + fallback
				}
				// Match the ABI pointer in the conditional, including for C11 arrays.
				arg = fmt.Sprintf("(%s){(%s *)(%s != NULL ? %s : (%s *)chd_empty), %s}", g.cType(t), element, param, param, fallback, length)
			case t.IsManagedStruct():
				slot := rangeCheck(param, "1", 32+t.Size(), 0, 16, !readOnly)
				fmt.Fprintf(out, "    if (!chd_check_world(%s, (const struct chd_world_head *)%s, &%s_type)) return chd_unlock(-7);\n",
					slot, param, g.cType(t))
				qualifier := "const "
				if !readOnly {
					qualifier = ""
					fmt.Fprintf(&close, "        ((struct chd_world_head *)%s)->open = 0;\n", param)
				}
				arg = fmt.Sprintf("(%s)((%sunsigned char *)%s + 32)", g.paramType(p.Mode.Kind, t), qualifier, param)
			default:
				rangeCheck(param, "1", t.Size(), 0, t.Align(), !readOnly)
			}
		}
		addArgument(user(p.Name.Text), arg)
	}
	if fn.Result != nil {
		size, align := result.Size(), result.Align()
		if opening {
			size, align = 8, 8
		}
		rangeCheck(resultName, "1", size, 0, align, true)
	}
	if count != 0 {
		fmt.Fprintf(out, "    ranges[%d] = (chd_range){(uintptr_t)chd_work, (uintptr_t)chd_work + (uintptr_t)chd_work_size, true};\n", count)
		fmt.Fprintf(out, "    if (!chd_disjoint(ranges, %d)) return chd_unlock(-6);\n", ranges)
	}
	fmt.Fprintf(out, "    chd_begin_run(%s);\n", names.cost)
	out.WriteString("    if (_setjmp(chd_export_jump) != 0) {\n")
	out.WriteString(close.String())
	out.WriteString("        return chd_unlock(chd_export_status);\n    }\n")
	if opening {
		fmt.Fprintf(out, "    struct chd_world_head *head = %s;\n    head->open = 0;\n", block)
		fmt.Fprintf(out, "    %s *world = (void *)((unsigned char *)%s + 32);\n", g.cType(result), block)
		fmt.Fprintf(out, "    chd_arena chd_storage = {(uint8_t *)%s + %d, %s_len_ - %d, 0};\n",
			block, 32+result.Size(), block, 32+result.Size())
		addArgument("chd_world_result", "world")
	}
	var args string
	if direct {
		args = strings.Join(values, ", ")
	} else {
		fmt.Fprintf(out, "    const %s args = {\n        %s,\n    };\n", names.params, strings.Join(values, ",\n        "))
		args = "&args"
	}
	switch {
	case opening:
		fmt.Fprintf(out, "    %s(%s);\n", names.symbol, args)
		fmt.Fprintf(out, "    head->type = (uintptr_t)&%s_type;\n    head->address = (uintptr_t)%s;\n    head->bytes = %s_len_;\n    head->open = 1;\n    *%s = %s;\n",
			g.cType(result), block, block, resultName, block)
	case fn.Result != nil:
		fmt.Fprintf(out, "    *%s = %s(%s);\n", resultName, names.symbol, args)
	default:
		fmt.Fprintf(out, "    %s(%s);\n", names.symbol, args)
	}
	out.WriteString("    return chd_unlock(0);\n}\n")
}
