package cgen

import (
	"fmt"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/check"
	"github.com/chidoli-lang/chidoli/compiler/internal/builtin"
)

// Each concrete Saves type contributes one table, in field order (32.7).
func (g *generator) emitWorld(t check.Type) {
	if g.worlds == nil {
		g.worlds = make(map[check.Type]bool)
	}
	if g.worlds[t] {
		return
	}
	g.worlds[t] = true
	name := "chd_world_" + g.typeNames[t]
	fmt.Fprintf(&g.types, "static const chd_saved_pool %s_pools[] = {\n", name)
	count := 0
	pool := func(offset int64, p check.Type) {
		fmt.Fprintf(&g.types, "{%d, %d},\n", offset, p.Elem().Size())
		count++
	}
	if t.Kind() == check.PoolKind {
		pool(0, t)
	} else {
		for i := range g.program.FieldCount(t) {
			_, field := g.program.Field(t, i)
			if field.Kind() == check.PoolKind {
				pool(g.program.FieldOffset(t, i), field)
			}
		}
	}
	fmt.Fprintf(&g.types, "};\nstatic const chd_world %s = {%d, %d, %s_pools};\n", name, t.Size(), count, name)
}

func (g *generator) savesCall(n *ast.Call, op builtin.Operation, t check.Type, args []string) string {
	at := n.Callee.Position
	g.calls++
	var world check.Type
	switch op {
	case builtin.AllocateSaves:
		world = t.Elem()
	case builtin.Save:
		world = g.body.Expression(n.Args[2].Value).Type
	case builtin.Restore:
		world = g.body.Expression(n.Args[0].Value).Type
	default:
		panic("unexpected saves builtin")
	}
	call := fmt.Sprintf("chd_%s(%s, %s, %s, &chd_world_%s, %d, %d)", n.Callee.Text, args[0], args[1], args[2], g.cType(world), g.stopLine(at), at.Column)
	if op == builtin.AllocateSaves {
		return g.storage(at, t, call)
	}
	g.emit(at, "%s;", call)
	return ""
}
