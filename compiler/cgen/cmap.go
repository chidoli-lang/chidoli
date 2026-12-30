package cgen

import (
	"fmt"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/check"
	"github.com/chidoli-lang/chidoli/compiler/internal/builtin"
)

func (g *generator) emitMapType(t check.Type, name string) {
	key, elem := t.Key(), t.Elem()
	home, equal := "CHD_MAP_INTEGER_HOME", "CHD_MAP_EQUAL"
	if key.Kind() == check.HandleKind {
		home, equal = "CHD_MAP_HANDLE_HOME", "chd_handle_equal"
	} else if key.Size() <= 4 {
		home = "chd_map_short_home"
	}
	copyElement := "__builtin_memcpy"
	if arrayStorage(elem) {
		copyElement = "__builtin_memmove"
	}
	g.emitRuntimeMacro("CHD_DEFINE_MAP",
		name, g.typeNames[key], g.elementType(elem), home, equal, copyElement)
}

func (g *generator) mapCall(n *ast.Call, op builtin.Operation, t check.Type, args []string) string {
	at := n.Callee.Position
	g.calls++
	if op == builtin.AllocateMap {
		return g.storage(at, t, fmt.Sprintf("%s_alloc(%s, %s, %d, %d)",
			g.cType(t), args[0], args[1], g.stopLine(at), at.Column))
	}
	mapType := g.body.Expression(n.Args[0].Value).Type
	m := g.cType(mapType)
	if op == builtin.Clear {
		g.emit(at, "%s_clear(%s);", m, args[0])
		return ""
	}
	result := g.storage(at, t, "")
	elem := mapType.Elem()
	payload := g.elementAddress(elem, cLvalue(result).member(g.taggedPayload(t, 1).access()), false)
	var extra string
	if op == builtin.MapPut {
		src := g.elementAddress(elem, cLvalue(args[2]), true)
		extra = fmt.Sprintf(", %s, %d, %d", src, g.stopLine(at), at.Column)
	}
	g.emit(at, "%s.tag = %s_%s(%s, %s, %s%s);",
		result, m, n.Callee.Text, args[0], args[1], payload, extra)
	return result
}
