package cgen

import (
	"fmt"
	"strconv"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/check"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

type cPayload struct {
	typ     check.Type
	field   string
	wrapped bool
}

func (g *generator) taggedPayload(t check.Type, tag int) cPayload {
	p := cPayload{typ: g.program.Payload(t, tag), field: "e" + strconv.Itoa(tag)}
	if p.typ != (check.Type{}) {
		p.wrapped = g.payloadNeedsWrapper(p.typ)
	}
	return p
}

// Clang's const-member search reaches tagged types through struct fields
// and stops at C arrays, including those used to store arrays and lanes.
func (g *generator) payloadNeedsWrapper(t check.Type) bool {
	t = t.Underlying()
	// exhaustiveness: omit UnknownKind DistinctKind StringKind SliceKind ListKind ArenaKind PoolKind SavesKind MapKind parameterKind
	switch t.Kind() {
	case check.BoolKind, check.IntegerKind, check.FloatKind, check.ResourceKind,
		check.ArrayKind, check.LaneKind, check.HandleKind:
		return false
	case check.UnionKind, check.OptionKind, check.ResultKind:
		return true
	case check.StructKind:
		if wrapped, ok := g.payloadWrappers[t]; ok {
			return wrapped
		}
		wrapped := false
		for i := range g.program.FieldCount(t) {
			_, field := g.program.Field(t, i)
			if g.payloadNeedsWrapper(field) {
				wrapped = true
				break
			}
		}
		if g.payloadWrappers == nil {
			g.payloadWrappers = make(map[check.Type]bool)
		}
		g.payloadWrappers[t] = wrapped
		return wrapped
	default:
		panic("unexpected C payload type")
	}
}

func (p cPayload) member() string {
	return "u." + p.field
}

func (p cPayload) access() string {
	if p.wrapped {
		return p.member() + "[0]"
	}
	return p.member()
}

func (g *generator) emitTaggedType(t check.Type, name string) {
	g.types.WriteString("typedef struct { uint32_t tag;")
	hasPayload := false
	for tag := range t.CaseCount() {
		if p := g.taggedPayload(t, tag); p.typ != (check.Type{}) {
			if !hasPayload {
				g.types.WriteString(" union {\n")
				hasPayload = true
			}
			suffix := ""
			if p.wrapped {
				suffix = "[1]"
			}
			fmt.Fprintf(&g.types, "%s %s%s;\n", g.typeNames[p.typ], p.field, suffix)
		}
	}
	if hasPayload {
		g.types.WriteString("} u;")
	}
	fmt.Fprintf(&g.types, " } %s;\n", name)
}

func (g *generator) caseCode(at lexer.Position, t check.Type, tag int, value string) string {
	r := g.storage(at, t, "")
	result := cLvalue(r)
	g.emit(at, "%s", result.member("tag").store(strconv.Itoa(tag)))
	if value != "" {
		g.emit(at, "%s", result.member(g.taggedPayload(t, tag).access()).store(value))
	}
	return r
}

// The dispatch and normal exit leave two forward jumps pending across the
// arm scopes. A shared exit adds one if its target is later. The arms stay
// outside the switch so break still targets the enclosing loop.
func (g *generator) matchCode(n *ast.Match) {
	x := g.expression(n.Value)
	t := g.body.Expression(n.Value).Type
	dispatch, exit, end := g.temp(), g.temp(), g.temp()
	close := n.Arms[len(n.Arms)-1].Body.Close
	labels := make([]string, len(n.Arms))
	g.emit(n.Position(), "goto %s;", dispatch)
	g.emit(n.Position(), "%s: goto %s;", exit, end)
	key := matchCopy{n, g.uncheckedIndices != nil}
	if exit, ok := g.matchExits[key]; ok {
		g.emit(n.Position(), "%s: goto %s;", exit.label, exit.target)
	}
	g.matches = append(g.matches, activeMatch{key, len(g.blocks)})
	for i, arm := range n.Arms {
		labels[i] = g.temp()
		g.emit(arm.Position(), "%s: {", labels[i])
		g.bindPayload(arm.Body, arm.Binding, x, t)
		g.blockCode(arm.Body, "")
		g.emit(arm.Body.Close, "goto %s; }", exit)
	}
	g.matches = g.matches[:len(g.matches)-1]
	g.emit(n.Position(), "%s: switch (%s.tag) {", dispatch, x)
	for i, arm := range n.Arms {
		if i == len(n.Arms)-1 {
			g.emit(arm.Position(), "default: goto %s;", labels[i])
		} else {
			tag, _ := g.body.MatchArm(arm.Body)
			g.emit(arm.Position(), "case %d: goto %s;", tag, labels[i])
		}
	}
	g.emit(close, "}")
	g.emit(close, "%s: ;", end)
}
func (g *generator) bindPayload(body *ast.Block, binding lexer.Token, x string, t check.Type) {
	if tag, p := g.body.MatchArm(body); p != (check.Type{}) {
		value := cLvalue(x).member(g.taggedPayload(t, tag).access()).load()
		name := user(binding.Text)
		g.emit(binding.Position, "const %s %s = %s;", g.cType(p), name, value)
		g.emit(binding.Position, "(void)%s;", name)
	}
}
