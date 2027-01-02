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
	var startName string
	for _, d := range tree.Decls {
		if start, ok := d.(*ast.Export); ok {
			startName = string(start.Symbol.Value)
			guard += "_" + startName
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
	if startName != "" && program.HasParallel() {
		largest, circle := parallelStack(tree, &program)
		if circle {
			fmt.Fprintf(out, "/* CHIDOLI_PARALLEL_%s: no largest value, functions call each other in a circle */\n", startName)
		} else if largest != 0 {
			fmt.Fprintf(out, "#define CHIDOLI_PARALLEL_%s %d\n", startName, largest)
		}
	}
	out.WriteString("#endif\n")
	return nil, out.Flush()
}

// Intersect the functions reachable from exports with those that can reach
// a parallel statement. Only a cycle in that intersection makes U unbounded.
func parallelStack(tree *ast.Program, program *check.Program) (largest int64, circle bool) {
	type node struct {
		callers         []*check.Body
		reachesParallel bool
		pending         int
		cost            int64
	}
	graph := make(map[*check.Body]*node)
	var reachable, parallel []*check.Body
	add := func(body *check.Body) *node {
		entry := graph[body]
		if entry == nil {
			entry = &node{}
			graph[body] = entry
			reachable = append(reachable, body)
		}
		return entry
	}
	for _, d := range tree.Decls {
		if fn, ok := d.(*ast.Function); ok && fn.Export != nil {
			add(program.Body(fn))
		}
	}
	for i := 0; i < len(reachable); i++ {
		body := reachable[i]
		entry := graph[body]
		if len(body.ParallelSites()) != 0 {
			entry.reachesParallel = true
			parallel = append(parallel, body)
		}
		for target := range body.OrdinaryCalls() {
			if fn, ok := target.Decl.(*ast.Function); ok {
				callee := target.SpecializedBody()
				if callee == nil {
					callee = program.Body(fn)
				}
				next := add(callee)
				next.callers = append(next.callers, body)
			}
		}
	}
	for i := 0; i < len(parallel); i++ {
		for _, caller := range graph[parallel[i]].callers {
			entry := graph[caller]
			entry.pending++
			if !entry.reachesParallel {
				entry.reachesParallel = true
				parallel = append(parallel, caller)
			}
		}
	}
	// Work backwards. A function's cost is its frame plus the largest
	// suffix cost, or just its own frame if it ends the chain.
	var ready []*check.Body
	for _, body := range parallel {
		if graph[body].pending == 0 {
			ready = append(ready, body)
		}
	}
	for i := 0; i < len(ready); i++ {
		body := ready[i]
		entry := graph[body]
		cost := entry.cost + body.FrameCost()
		largest = max(largest, cost)
		for _, caller := range entry.callers {
			prev := graph[caller]
			prev.cost = max(prev.cost, cost)
			prev.pending--
			if prev.pending == 0 {
				ready = append(ready, caller)
			}
		}
	}
	return largest, len(ready) != len(parallel)
}
