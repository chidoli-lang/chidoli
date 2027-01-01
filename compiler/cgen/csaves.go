package cgen

import (
	"fmt"
	"strings"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/check"
	"github.com/chidoli-lang/chidoli/compiler/internal/builtin"
)

// Select the view runtime before emitting managed type descriptors.
func (g *generator) registerDescriptorViews(t check.Type) {
	if g.savedViews || t.Kind() != check.StructKind {
		return
	}
	for i := range g.program.FieldCount(t) {
		_, field := g.program.Field(t, i)
		if field.Kind() == check.ListKind || field.Kind() == check.SliceKind {
			g.savedViews = true
			return
		}
	}
}

// Describe the backing storage in field order for saves and attempts (32.7, 38.8).
// In C it is named chd_world_T, also for a pool and for a struct without pools.
func (g *generator) emitManagedDescriptor(t check.Type) {
	if g.emittedDescriptors == nil {
		g.emittedDescriptors = make(map[check.Type]bool)
	}
	if g.emittedDescriptors[t] {
		return
	}
	g.emittedDescriptors[t] = true
	name := "chd_world_" + g.typeNames[t]
	count := 0
	pool := func(offset int64, p check.Type) {
		if count == 0 {
			fmt.Fprintf(&g.types, "static const chd_saved_pool %s_pools[] = {\n", name)
		}
		fmt.Fprintf(&g.types, "{%d, %d},\n", offset, p.Elem().Size())
		count++
	}
	viewCount := 0
	var views strings.Builder
	if t.Kind() == check.PoolKind {
		pool(0, t)
	} else {
		for i := range g.program.FieldCount(t) {
			_, field := g.program.Field(t, i)
			offset := g.program.FieldOffset(t, i)
			if field.Kind() == check.PoolKind {
				pool(offset, field)
			} else if field.Kind() == check.ListKind || field.Kind() == check.SliceKind {
				fmt.Fprintf(&views, "{%d, %d, %t},\n", offset, field.Elem().Size(), field.Kind() == check.ListKind)
				viewCount++
			}
		}
	}
	pools := "0"
	if count > 0 {
		g.types.WriteString("};\n")
		pools = name + "_pools"
	}
	viewFields := ""
	if g.savedViews {
		viewTable := "0"
		if viewCount > 0 {
			viewTable = name + "_views"
			fmt.Fprintf(&g.types, "static const chd_saved_view %s[] = {\n%s};\n", viewTable, views.String())
		}
		viewFields = fmt.Sprintf(", %d, %s", viewCount, viewTable)
	}
	fmt.Fprintf(&g.types, "static const chd_world %s = {%d, %d, %s%s};\n", name, t.Size(), count, pools, viewFields)
}

func (g *generator) savesCall(n *ast.Call, op builtin.Operation, t check.Type, args []string) string {
	at := n.Callee.Position
	g.calls++
	var saved check.Type
	switch op {
	case builtin.AllocateSaves:
		saved = t.Elem()
	case builtin.Save:
		saved = g.body.Expression(n.Args[2].Value).Type
	case builtin.Restore:
		saved = g.body.Expression(n.Args[0].Value).Type
	default:
		panic("unexpected saves builtin")
	}
	call := fmt.Sprintf("chd_%s(%s, %s, %s, &chd_world_%s, %d, %d)", n.Callee.Text, args[0], args[1], args[2], g.cType(saved), g.stopLine(at), at.Column)
	if op == builtin.AllocateSaves {
		return g.storage(at, t, call)
	}
	g.emit(at, "%s;", call)
	return ""
}
