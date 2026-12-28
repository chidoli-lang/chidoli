package cgen

import (
	"fmt"
	"strings"

	"github.com/tkakkie/chidoli/compiler/ast"
	"github.com/tkakkie/chidoli/compiler/check"
)

func attemptName(owner string, n *ast.Call) string {
	return fmt.Sprintf("chd_attempt_%d_%s", n.ExprID(), owner)
}

func attemptOwner(name string) string {
	if rest, ok := strings.CutPrefix(name, "chd_attempt_"); ok {
		_, owner, _ := strings.Cut(rest, "_")
		return owner
	}
	return ""
}

func (g *generator) attempted(body *check.Body, n *ast.Call) (*ast.Call, *ast.Function, *check.Body, functionNames) {
	call := n.Args[1].Value.(*ast.Call)
	target := body.Call(call)
	fn := target.Decl.(*ast.Function)
	callee := target.SpecializedBody()
	if callee == nil {
		callee = g.program.Body(fn)
	}
	return call, fn, callee, g.functionNames(fn.Name, callee.UseNumber())
}

func (g *generator) prepareAttempts(fn *ast.Function, body *check.Body, frames *StackFrames, graph inlineGraph) {
	for _, n := range body.Attempts() {
		if !g.hasAttempts {
			frames.Attempts = make(map[string]string)
			g.hasAttempts = true
		}
		owner := g.functionNames(fn.Name, body.UseNumber()).symbol
		frames.Attempts[attemptName(owner, n)] = owner
		_, f, b, names := g.attempted(body, n)
		graph.function(owner).blocked = true
		graph.function(names.symbol).blocked = true
		for _, p := range f.Params {
			if p.Mode.Kind == "mut" {
				t := b.Resolve(p.Type)
				if t.Kind() == check.SavesKind {
					t = t.Elem()
				}
				if t.IsPoolStruct() || t.Kind() == check.PoolKind {
					if g.attemptWorlds == nil {
						g.attemptWorlds = make(map[check.Type]bool)
					}
					g.attemptWorlds[t] = true
				}
			}
		}
	}
}

func (g *generator) attemptCall(n *ast.Call, t check.Type) string {
	a := n.Args[0].Value
	arena := g.borrow(a, "mut", g.body.Expression(a).Type)
	call, fn, b, names := g.attempted(g.body, n)
	arg, _ := g.callArguments(names, fn.Params, b.Resolve, call)
	if arg != "" {
		arg += ", "
	}
	at := n.Callee.Position
	r := g.storage(at, t, "")
	g.emit(at, "%s(%s, %s&%s);", attemptName(g.owner, n), arena, arg, r)
	return r
}

// The cursor is local. Even a failure in the last reservation leaves the
// arena untouched. On discard the same walk restores headers before using
// their lengths. Nothing in this frame is changed between setjmp and a stop.
func (g *generator) emitAttempt(n *ast.Call) {
	call, fn, b, names := g.attempted(g.body, n)
	result := g.body.Expression(n).Type
	params, arg := "", ""
	if len(fn.Params) > 0 {
		params = "const " + names.params + " *args, "
		arg = "args"
	}
	var parts strings.Builder
	for _, p := range fn.Params {
		if p.Mode.Kind == "mut" {
			g.snapshot(&parts, b.Resolve(p.Type), "args->"+user(p.Name.Text))
		}
	}
	g.emitColumnHelpers()
	at := n.Callee.Position
	out := g.code
	fmt.Fprintf(out, noinlinePrefix+"void %s(chd_arena *a, %s%s *out) {\n", attemptName(g.owner, n), params, g.cType(result))
	fmt.Fprintf(out, `chd_snapshot s = {*a, %d, %d, CHD_MEASURE};
int64_t start = a->used, opened = chd_open, top = chd_top;
uint64_t used = chd_used;
jmp_buf here;
jmp_buf *outer = chd_handler;
for (;;) {
s.cursor.used = start;
chd_snapshot_part(&s, 0, 0, 0);
%sif (s.phase == CHD_DISCARD) break;
if (s.phase == CHD_MEASURE) {
    a->used = s.cursor.used;
    s.phase = CHD_COPY;
    continue;
}
chd_handler = &here;
if (_setjmp(here) == 0) {
`, g.stopLine(at), at.Column, parts.String())
	pos := call.Callee.Position
	payload := g.taggedPayload(result, 0).access()
	fmt.Fprintf(out, `    if (chd_used + %[1]s > CHD_BUDGET) chd_stop("R0401", %[2]d, %[3]d, "stack budget exceeded");
    chd_used += %[1]s;
    out->%[4]s = %[5]s(%[6]s);
    chd_used = used;
    out->tag = 0;
`, names.cost, g.stopLine(pos), pos.Column, payload, names.symbol, arg)
	t := result.Elem()
	if t.Kind() == check.OptionKind || t.Kind() == check.ResultKind {
		success := 0
		if t.Kind() == check.OptionKind {
			success = 1
		}
		fmt.Fprintf(out, "    if (out->%s.tag == %d) break;\n", payload, success)
	} else {
		fmt.Fprintln(out, "    break;")
	}
	fmt.Fprintf(out, `} else {
    chd_open = opened;
    chd_top = top;
    chd_used = used;
    out->tag = 1;
    out->%s.%s = chd_caught;
}
s.phase = CHD_DISCARD;
}
chd_handler = outer;
a->used = start;
}
`, g.taggedPayload(result, 1).access(), user("code"))
	g.sourceLine = 0
}

func (g *generator) snapshot(out *strings.Builder, t check.Type, p string) {
	part := func(ptr, bytes, room string) {
		fmt.Fprintf(out, "chd_snapshot_part(&s, %s, %s, %s);\n", ptr, bytes, room)
	}
	fixed := func(ptr string, size int64) { part(ptr, fmt.Sprint(size), fmt.Sprint(size)) }
	data := func(field string, size int64) {
		part(p+"->"+field, fmt.Sprintf("%s->len * %d", p, size), fmt.Sprintf("%s->cap * %d", p, size))
	}
	if t.Kind() == check.PoolKind || t.IsPoolStruct() {
		fmt.Fprintf(out, "chd_snapshot_world(&s, %s, &chd_world_%s);\n", p, g.cType(t))
		return
	}
	// exhaustiveness: omit UnknownKind ResourceKind StringKind PoolKind parameterKind
	switch t.Kind() {
	case check.ListKind:
		fixed(p, t.Size())
		data("p", t.Elem().Size())
	case check.MapKind:
		fixed(p, t.Size())
		slots := "4LL * chd_map_places(" + p + "->cap)"
		part(p+"->table", slots, slots)
		data("keys", t.Key().Size())
		data("values", t.Elem().Size())
	case check.SavesKind:
		fmt.Fprintf(out, "chd_snapshot_saves(&s, %s, &chd_world_%s);\n", p, g.cType(t.Elem()))
	case check.SliceKind:
		bytes := fmt.Sprintf("%s.len * %d", p, t.Elem().Size())
		if t.Columns() {
			bytes = g.useColumnHelper(t, columnOffset) + "(" + p + ".len)"
		}
		part(p+".p", bytes, bytes)
	case check.ArenaKind:
		fixed("&"+p+"->used", 8)
	case check.BoolKind, check.IntegerKind, check.FloatKind, check.ArrayKind, check.StructKind, check.UnionKind, check.DistinctKind, check.OptionKind, check.ResultKind, check.HandleKind, check.LaneKind:
		fixed(p, t.Size())
	default:
		panic("unexpected mutable parameter type")
	}
}
