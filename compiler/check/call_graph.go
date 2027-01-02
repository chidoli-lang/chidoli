package check

import (
	"strings"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

type reachRule uint8

const (
	noAllocRule reachRule = iota
	resourceRule
	parallelRule
)

type callGraph map[*ast.Function]*callNode

type callNode struct {
	fn       *ast.Function
	callers  []callerEdge
	best     callSite
	distance int       // Sites on the shortest route to a source, including the source.
	tail     *callNode // Start of the last four functions on that route.
}

type callerEdge struct {
	function *callNode
	at       lexer.Position
}

type callSite struct {
	at       lexer.Position
	callee   *callNode
	name     lexer.Token // Direct source only.
	external bool
}

func (g callGraph) function(fn *ast.Function) *callNode {
	node := g[fn]
	if node == nil {
		node = &callNode{fn: fn}
		g[fn] = node
	}
	return node
}

func (node *callNode) direct(site callSite) {
	if node.distance == 0 || site.at.Before(node.best.at) {
		node.best, node.distance = site, 1
	}
}

func (g callGraph) addCaller(callee, caller *ast.Function, at lexer.Position, rule reachRule) {
	// Rule 29 stops at marked callees. Rule 34.7 follows their calls too.
	if rule == noAllocRule && callee.NoAlloc {
		return
	}
	node := g.function(callee)
	node.callers = append(node.callers, callerEdge{g.function(caller), at})
}

// Walking backwards from the sources visits each reachable function once.
// Equal distances can change the chosen call site, but never the queue.
func (g callGraph) reachSources(rule reachRule) {
	var queue []*callNode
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
			site := callSite{at: call.at, callee: callee}
			if rule == noAllocRule && node.fn.NoAlloc {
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

func (site callSite) route(program *ast.Program, file lexer.FileIndex, rule reachRule, steps *int) string {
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
	if rule != resourceRule {
		// An extern may be called `parallel`, which is no keyword (39.1).
		if site.external || site.name.Text != "arena" && site.name.Text != "parallel" {
			functions++
		} else {
			last++ // The statement is printed in addition to the function names.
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
		if (rule == resourceRule || i != len(names)-1 || site.external) && name.File != file {
			help.WriteString(program.QualifiedName(name, "."))
		} else {
			help.WriteString(name.Text)
		}
		help.WriteByte('`')
	}
	help.WriteByte('.')
	return help.String()
}
