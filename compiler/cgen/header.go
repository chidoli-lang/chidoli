package cgen

import (
	"bufio"
	"fmt"
	"io"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/check"
)

// WriteHeader checks the program and writes its C declarations (27.6, 35.5).
func WriteHeader(tree *ast.Program, dst io.Writer) (*check.Diagnostics, error) {
	program, diagnostic := check.AnalyzeForHeader(tree)
	if diagnostic != nil {
		return diagnostic, nil
	}
	abi := newCABI(tree, &program)
	out := bufio.NewWriter(dst)
	guard := "CHIDOLI_HEADER"
	for _, d := range tree.Decls {
		if start, ok := d.(*ast.Export); ok {
			guard += "_" + string(start.Symbol.Value)
			break
		}
	}
	fmt.Fprintf(out, "#ifndef %[1]s\n#define %[1]s\n#include <stdbool.h>\n#include <stdint.h>\n", guard)

	seen := make(map[string]bool)
	var externs []*ast.Extern
	emit := func(t check.Type) { abi.emitType(out, t) }
	for _, e := range program.Externals() {
		symbol := string(e.Symbol.Value)
		if seen[symbol] {
			continue
		}
		seen[symbol] = true
		externs = append(externs, e)
		abi.collectExternal(e, emit)
	}
	for _, d := range tree.Decls {
		if fn, ok := d.(*ast.Function); ok && fn.Export != nil {
			abi.collectExport(fn, emit)
		}
	}
	for _, e := range externs {
		result, pointer := abiResult(program.Resolve(e.Result))
		name := string(e.Symbol.Value) + "(" + abi.parameters(e, true) + ")"
		fmt.Fprintf(out, "%s;\n", abi.declaration(result, name, pointer, false))
	}
	for _, d := range tree.Decls {
		switch n := d.(type) {
		case *ast.Export:
			fmt.Fprintf(out, "int32_t %s(void *memory, int64_t memory_len_, int64_t stack);\n", n.Symbol.Value)
		case *ast.Function:
			if n.Export != nil {
				fmt.Fprintf(out, "int32_t %s(%s);\n", n.Export.Symbol.Value, abi.exportParameters(n))
			}
		case *ast.Binding, *ast.Distinct, *ast.Extern, *ast.Import, *ast.Resource, *ast.Struct, *ast.Union:
		default:
			panic("unexpected declaration in C header")
		}
	}
	out.WriteString("#endif\n")
	return nil, out.Flush()
}
