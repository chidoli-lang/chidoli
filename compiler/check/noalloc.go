package check

import (
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/internal/builtin"
	"github.com/tkakkie/chidoli/compiler/lexer"
)

type memoryGraph map[*ast.Function]*memoryFunction

type memoryFunction struct {
	fn       *ast.Function
	callers  []memoryCaller
	best     memorySite
	distance int             // Sites on the shortest route to a source, including the source.
	tail     *memoryFunction // Start of the last four functions on that route.
}

type memoryCaller struct {
	function *memoryFunction
	at       lexer.Position
}

type memorySite struct {
	at       lexer.Position
	callee   *memoryFunction
	name     lexer.Token // Direct source only.
	external bool
}

func (g memoryGraph) function(fn *ast.Function) *memoryFunction {
	node := g[fn]
	if node == nil {
		node = &memoryFunction{fn: fn}
		g[fn] = node
	}
	return node
}

func (node *memoryFunction) direct(site memorySite) {
	if node.distance == 0 || site.at.Before(node.best.at) {
		node.best, node.distance = site, 1
	}
}

func (node *memoryFunction) addCaller(caller *memoryFunction, at lexer.Position) {
	node.callers = append(node.callers, memoryCaller{caller, at})
}

func (g memoryGraph) call(fn *ast.Function, name ast.Reference, target CallTarget) {
	if callee, ok := target.Decl.(*ast.Function); ok {
		if !callee.NoAlloc {
			g.function(callee).addCaller(g.function(fn), name.Position)
		}
	} else if ext, ok := target.Decl.(*ast.Extern); ok {
		if !ext.NoAlloc {
			g.function(fn).direct(memorySite{at: name.Position, name: ext.Name, external: true})
		}
	} else if target.Builtin.Allocation == builtin.TakesMemory {
		g.function(fn).direct(memorySite{at: name.Position, name: lexer.Token{Text: name.Text}})
	}
}

// Walking backwards from the sources visits each reachable function once.
// Marked sources have no callers in the graph.
// Equal distances can change the chosen call site, but never the queue.
func (g memoryGraph) reachSources(memory bool) {
	var queue []*memoryFunction
	for _, node := range g {
		if node.distance == 1 {
			queue = append(queue, node)
		}
	}
	for i := 0; i < len(queue); i++ {
		callee := queue[i]
		// All shorter routes were processed before this one, so best is final.
		callee.tail = callee
		if callee.distance > 4 {
			callee.tail = callee.best.callee.tail
		}
		distance := callee.distance + 1
		for _, call := range callee.callers {
			node := call.function
			site := memorySite{at: call.at, callee: callee}
			if memory && node.fn.NoAlloc {
				// Within a marked function, phase 6 compares anchors.
				if node.best.at.Line == 0 || site.at.Before(node.best.at) {
					node.best = site
				}
			} else if node.distance == 0 {
				node.best, node.distance = site, distance
				queue = append(queue, node)
			} else if node.distance == distance && site.at.Before(node.best.at) {
				node.best = site
			}
		}
	}
}

const noAllocCode = "E5018"

func (c *checker) checkNoAlloc(program *ast.Program) {
	graph := c.memory
	c.memory = nil
	if len(graph) == 0 {
		return
	}
	graph.reachSources(true)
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
						d.Help = site.help(program, fn.Name.File)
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

func (site memorySite) help(program *ast.Program, file lexer.FileIndex) string {
	if site.callee == nil {
		if site.external {
			return "Mark its declaration with `@noalloc` if the C function takes no memory from the system."
		}
		return "A function marked `@noalloc` takes no memory. Make the storage in a caller and pass it, as `mut List[T]` or `mut []T`, or remove the mark."
	}
	return site.route(program, file, false, nil)
}

func (site memorySite) route(program *ast.Program, file lexer.FileIndex, resources bool, steps *int) string {
	functions := site.callee.distance
	tail := site.callee.tail
	var storage [9]lexer.Token
	names := storage[:0]
	for site.callee != nil {
		if functions > 8 && len(names) == 4 {
			site.callee = tail
		}
		if steps != nil {
			(*steps)++
		}
		names = append(names, site.callee.fn.Name)
		site = site.callee.best
	}
	last := 4
	if !resources {
		if site.name.Text != "arena" {
			functions++
		} else {
			last++ // The arena is printed in addition to the function names.
		}
		names = append(names, site.name)
	}
	truncated := functions > 8
	if truncated {
		names = append(names[:4], names[len(names)-last:]...)
	}

	var help strings.Builder
	for i, name := range names {
		if truncated && i == 4 {
			help.WriteString(", which calls …")
		}
		switch i {
		case 0:
		case 1:
			help.WriteString(" calls ")
		default:
			help.WriteString(", which calls ")
		}
		help.WriteByte('`')
		if (resources || i != len(names)-1 || site.external) && name.File != file {
			help.WriteString(program.QualifiedName(name, "."))
		} else {
			help.WriteString(name.Text)
		}
		help.WriteByte('`')
	}
	help.WriteByte('.')
	return help.String()
}
