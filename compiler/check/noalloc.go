package check

import (
	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/internal/builtin"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

func (g callGraph) noAllocCall(fn *ast.Function, name ast.Reference, target CallTarget) {
	if callee, ok := target.Decl.(*ast.Function); ok {
		g.addCaller(callee, fn, name.Position, noAllocRule)
	} else if ext, ok := target.Decl.(*ast.Extern); ok {
		if !ext.NoAlloc {
			g.function(fn).direct(callSite{at: name.Position, name: ext.Name, external: true})
		}
	} else if target.Builtin.Allocation == builtin.TakesMemory {
		g.function(fn).direct(callSite{at: name.Position, name: lexer.Token{Text: name.Text}})
	}
}

const noAllocCode = "E5018"

func (c *checker) checkNoAlloc(program *ast.Program) {
	graph := c.noAllocCalls
	c.noAllocCalls = nil
	if len(graph) == 0 {
		return
	}
	graph.reachSources(noAllocRule)
	reported := 0
	for _, decl := range program.Decls {
		fn, ok := decl.(*ast.Function)
		if !ok {
			continue
		}
		first, hasError := c.diagnostic.problems[fn]
		if fn.NoAlloc {
			if node := graph[fn]; node != nil && node.best.at.Line != 0 {
				site := node.best
				if !hasError || site.at.Before(first.Position) || site.at == first.Position && noAllocCode < first.Code {
					d := lexer.Diagnostic{
						Code: noAllocCode, Position: site.at,
						Message: "function marked `@noalloc` reaches something that takes memory",
					}
					if reported < maxDiagnostics {
						d.Help = site.noAllocHelp(program, fn.Name.File)
					}
					c.diagnostic.problems[fn], hasError = d, true
				}
			}
		}
		if hasError {
			reported++
		}
	}
}

func (site callSite) noAllocHelp(program *ast.Program, file lexer.FileIndex) string {
	if site.callee == nil {
		if site.external {
			return "Mark its declaration with `@noalloc` if the C function takes no memory from the system."
		}
		return "A function marked `@noalloc` takes no memory. Make the storage in a caller and pass it, as `mut List[T]` or `mut []T`, or remove the mark."
	}
	return site.route(program, file, noAllocRule, nil)
}
