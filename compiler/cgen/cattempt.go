package cgen

import (
	"fmt"
	"strings"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/check"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

type attemptPair struct{ owner, target string }

type attemptHelper struct {
	name   string
	first  *ast.Call
	shared bool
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

func (g *generator) prepareAttempts(fn *ast.Function, body *check.Body, graph inlineGraph) {
	if len(body.Attempts()) == 0 {
		return
	}
	if !g.hasAttempts {
		g.attempts = make(map[attemptPair]*attemptHelper)
		g.hasAttempts = true
	}
	owner := g.functionNames(fn.Name, body.UseNumber()).symbol
	graph.function(owner).blocked = true
	for _, n := range body.Attempts() {
		_, f, b, names := g.attempted(body, n)
		pair := attemptPair{owner, names.symbol}
		if helper := g.attempts[pair]; helper != nil {
			helper.shared = true
			if !g.sharedSites {
				g.sharedSites = true
				g.declarations.WriteString(`typedef struct { int line, column, call_line, call_column; } chd_attempt_site;
typedef struct { const void *args; const chd_attempt_site *site; } chd_attempt_failure;
`)
			}
			continue
		}
		// Number pairs in first occurrence order, independently of loop copies.
		name := fmt.Sprintf("chd_attempt_%d_%s", len(g.attempts), owner)
		g.attempts[pair] = &attemptHelper{name: name, first: n}
		graph.function(names.symbol).blocked = true
		// Align the operation and the helper (emitAttempt): Clang for arm64
		// aligns functions to 4 bytes only, and an attempt is up to 5 %
		// slower when the size of the code before them is unlucky.
		fmt.Fprintf(&g.declarations, "%s "+attemptAlignment+";\n", g.signature(f, b.Resolve(f.Result), names, false))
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
	helper := g.attempts[attemptPair{g.owner, names.symbol}]
	extra := ""
	if helper.shared {
		site := g.temp()
		c := call.Callee.Position
		g.emit(at, "static const chd_attempt_site %s = {%d, %d, %d, %d};", site, g.stopLine(at), at.Column, g.stopLine(c), c.Column)
		extra = ", &" + site
	}
	g.emit(at, "%s(%s, %s&%s%s);", helper.name, arena, arg, r, extra)
	return r
}

// The cursor is local. A failed reservation leaves used unchanged, and
// earlier copies are in the unused tail where no live view can reach them.
// On discard the same walk restores headers before using their lengths.
// Nothing in this frame is changed between setjmp and a stop.
func (g *generator) emitAttempt(n *ast.Call) {
	call, fn, b, names := g.attempted(g.body, n)
	helper := g.attempts[attemptPair{g.owner, names.symbol}]
	if helper.first != n {
		return
	}
	result := g.body.Expression(n).Type
	params, arg := "", ""
	if len(fn.Params) > 0 {
		params = "const " + names.params + " *args, "
		arg = "args"
	}
	var parts, sizing strings.Builder
	for _, p := range fn.Params {
		if p.Mode.Kind == "mut" {
			g.snapshot(&parts, &sizing, b.Resolve(p.Type), "args->"+user(p.Name.Text))
		}
	}
	walk := parts.String()
	if walk == "" {
		walk = "chd_snapshot_part(&s, 0, 0, 0);\n"
	}
	g.emitColumnHelpers()
	at := n.Callee.Position
	out := g.code
	stop := helper.name + "_stop"
	g.frames[stop] = Frame{Kind: FrameRuntime}
	fmt.Fprintf(out, "static _Noreturn __attribute__((cold)) __attribute__((noinline)) void %s(const chd_arena *arena, const void *raw_args) {\n", stop)
	snapshotArgs := arg
	if snapshotArgs == "" {
		snapshotArgs = "0"
	}
	raw, extra := "raw_args", ""
	var line, column any = g.stopLine(at), at.Column
	c := call.Callee.Position
	var callLine, callColumn any = g.stopLine(c), c.Column
	if helper.shared {
		// Carry the site through the snapshot's opaque failure argument.
		// The compound literal lives for this invocation, even on reentry.
		snapshotArgs = "&(const chd_attempt_failure){" + snapshotArgs + ", site}"
		fmt.Fprintln(out, "const chd_attempt_failure *failure = raw_args;")
		raw, extra = "failure->args", ", const chd_attempt_site *site"
		line, column = "failure->site->line", "failure->site->column"
		callLine, callColumn = "site->call_line", "site->call_column"
	}
	if sizing.Len() != 0 {
		fmt.Fprintf(out, "const %s *args = %s;\n", names.params, raw)
	}
	fmt.Fprintf(out, "uint64_t end = chd_align_up(arena->used, 8);\n%schd_arena_stop(arena, end, %v, %v);\n}\n", sizing.String(), line, column)
	fmt.Fprintf(out, "static void %s(chd_arena *a, %s%s *out%s) "+attemptAlignment+";\n", helper.name, params, g.cType(result), extra)
	fmt.Fprintln(out, "#line 1 \"<chidoli attempts>\"")
	g.frames[helper.name] = Frame{Kind: FrameAttempt, Report: ExactReport, Owner: g.owner}
	fmt.Fprintf(out, noinlinePrefix+"void %s(chd_arena *a, %s%s *out%s) {\n", helper.name, params, g.cType(result), extra)
	fmt.Fprintf(out, `chd_snapshot s = {*a, a, %s, %s, CHD_COPY};
int64_t start = a->used, opened = chd_open, top = chd_top;
uint64_t used = %s;
jmp_buf here;
jmp_buf *outer = chd_handler;
for (;;) {
s.cursor.used = chd_align_up(start, 8);
%sif (s.phase == CHD_DISCARD) break;
a->used = s.cursor.used;
chd_handler = &here;
if (_setjmp(here) == 0) {
`, snapshotArgs, stop, stackCounterElement, walk)
	chargeCall(c, stackCounterElement, names.cost, callLine, callColumn, func(_ lexer.Position, format string, args ...any) {
		fmt.Fprint(out, "    ")
		fmt.Fprintf(out, format, args...)
		fmt.Fprintln(out)
	})
	payload := g.taggedPayload(result, 0).access()
	lhs := ""
	if fn.Result != nil {
		lhs = "out->" + payload + " = "
	}
	fmt.Fprintf(out, `    %s%s(%s);
    %s = used;
    out->tag = 0;
`, lhs, names.symbol, g.bodyArguments(fn, arg), stackCounterElement)
	t := result.Elem()
	if fn.Result != nil && (t.Kind() == check.OptionKind || t.Kind() == check.ResultKind) {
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
    %s = used;
    out->tag = 1;
    out->%s.%s = chd_caught;
}
s.phase = CHD_DISCARD;
}
chd_handler = outer;
a->used = start;
}
`, stackCounterElement, g.taggedPayload(result, 1).access(), user("code"))
	g.sourceLine = 0
}

func (g *generator) snapshot(out, sizing *strings.Builder, t check.Type, p string) {
	measure := func(room string) {
		fmt.Fprintf(sizing, "end += chd_align_up(%s, 8);\n", room)
	}
	part := func(ptr, bytes, room string) {
		measure(room)
		fmt.Fprintf(out, "chd_snapshot_part(&s, %s, %s, %s);\n", ptr, bytes, room)
	}
	fixed := func(ptr string, size int64) { part(ptr, fmt.Sprint(size), fmt.Sprint(size)) }
	data := func(field string, size int64) {
		part(p+"->"+field, fmt.Sprintf("%s->len * %d", p, size), fmt.Sprintf("%s->cap * %d", p, size))
	}
	if t.Kind() == check.PoolKind || t.IsPoolStruct() {
		fmt.Fprintf(out, "chd_snapshot_world(&s, %s, &chd_world_%s);\n", p, g.cType(t))
		measure(fmt.Sprintf("chd_world_room(%s, &chd_world_%s)", p, g.cType(t)))
		return
	}
	// exhaustiveness: omit UnknownKind ResourceKind StringKind PoolKind parameterKind
	switch t.Kind() {
	case check.ListKind:
		fixed(p, t.Size())
		data("p", t.Elem().Size())
	case check.MapKind:
		fmt.Fprintf(out, "{\nint64_t live_len = %s->len;\n", p)
		fixed(p, t.Size())
		slots := "4LL * chd_map_places(" + p + "->cap)"
		measure(slots)
		// The header now has the original length in either phase. An empty
		// map has a zeroed table, even after removing its last entry.
		fmt.Fprintf(out, `int64_t table_bytes = %[2]s;
chd_snapshot_part(&s, %[1]s->table, %[1]s->len ? table_bytes : 0, table_bytes);
if (s.phase == CHD_DISCARD && %[1]s->len == 0 && live_len != 0)
    __builtin_memset(%[1]s->table, 0, table_bytes);
}
`, p, slots)
		data("keys", t.Key().Size())
		data("values", t.Elem().Size())
	case check.SavesKind:
		fmt.Fprintf(out, "chd_snapshot_saves(&s, %s, &chd_world_%s);\n", p, g.cType(t.Elem()))
		measure("sizeof(chd_saves) + " + p + "->count * " + p + "->stride")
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
