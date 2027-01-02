package cgen

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/check"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

const loopFunctionPrefix = "static inline __attribute__((always_inline)) void "

func loopColumnName(index int) string {
	return "chd_col" + strconv.Itoa(index)
}

func (g *generator) isLoopSlice(e ast.Expr) bool {
	if name, ok := check.Ungroup(e).(*ast.Name); ok {
		token, _ := g.body.Name(name)
		return token.Position == g.loopSlice
	}
	return false
}

func (g *generator) callLoopFunction(n *ast.For, t check.Type, plan check.ColumnLoop, start, end string) {
	g.loopNumber++
	symbol := g.functionNames(g.body.FunctionName(), g.loopNumber).symbol
	slice := plan.Slices[0]
	base := g.nameAccess(slice)
	sequence := g.body.Expression(slice).Type
	length := base.member("len").load()
	typ := g.cType(t)
	params := []string{typ + " chd_s", typ + " chd_e"}
	args := []string{start, end}
	if plan.Function.Length {
		params = append(params, "int64_t chd_len")
		args = append(args, length)
	}
	captures := make(map[lexer.Position]string, len(plan.Function.Names))
	for i, capture := range plan.Function.Names {
		name, _ := g.body.Name(capture)
		param := "chd_capture" + strconv.Itoa(i)
		captures[name.Position] = param
		params = append(params, g.cType(g.body.Expression(capture).Type)+" "+param)
		args = append(args, g.nameAccess(capture).load())
	}
	for _, column := range plan.Function.Columns {
		_, field := g.program.Field(sequence.Elem(), column)
		typ := g.elementType(field)
		offset := "0"
		if column != 0 {
			offset = g.columnAccessOffset(sequence, length, column, field.Align())
		}
		params = append(params, typ+" *restrict "+loopColumnName(column))
		args = append(args, fmt.Sprintf("(%s *)(void *)(%s + %s)", typ, base.member("p").load(), offset))
	}
	at := n.Position()
	if g.loopDefinitions != nil {
		enclosing := g.bodyState
		name, _ := g.body.Name(slice)
		g.bodyState = bodyState{
			code: enclosing.loopDefinitions, paramAccess: captures,
			loopSlice: name.Position, uncheckedIndices: plan.Indices,
		}
		g.emit(at, "%s%s(%s) {", loopFunctionPrefix, symbol, strings.Join(params, ", "))
		g.endLine()
		counter := user(n.Counter.Text)
		g.emit(at, "for (%s %s = chd_s; %s < chd_e; ++%s) {", typ, counter, counter, counter)
		g.loopBody(n)
		g.emit(n.Body.Close, "}")
		g.endLine()
		g.bodyState = enclosing
	}
	// An empty range must not compute any column address.
	g.emit(at, "{ if (%s < %s) %s(%s); }", start, end, symbol, strings.Join(args, ", "))
}

func (g *generator) borrowColumn(at lexer.Position, field *ast.Field, member int, mode lexer.Kind, want check.Type) string {
	data, length := g.columnView(field, member, mode, want.Elem())
	return g.viewHeader(at, want, data, length)
}

func (g *generator) columnView(field *ast.Field, member int, mode lexer.Kind, elem check.Type) (string, string) {
	sequence := g.body.Expression(field.Base).Type
	base := g.access(field.Base, mode)
	pointer := fmt.Sprintf("(%s *)", g.elementType(elem))
	if sequence.Kind() == check.ArrayKind {
		data := "0"
		if sequence.Length() != 0 {
			data = pointer + base.member(user(field.Name.Text)+"[0]").address()
		}
		return data, strconv.FormatInt(sequence.Length(), 10)
	}
	length := base.member("len").load()
	offset := "0"
	if member != 0 {
		offset = g.columnAccessOffset(sequence, length, member, elem.Align())
	}
	// The conditional guards offset computation and pointer arithmetic for
	// empty slices, whose data pointer can be null.
	data := fmt.Sprintf("%s ? %s(void *)(%s + %s) : 0", length, pointer, base.member("p").load(), offset)
	return data, length
}

func (g *generator) emitColumnArrayType(t check.Type, name string) {
	count := g.program.FieldCount(t.Elem())
	if t.Length() == 0 {
		fmt.Fprintf(&g.types, "typedef struct { char unused[%d]; } %s;\n", count, name)
	} else {
		fmt.Fprintln(&g.types, "typedef struct {")
		for i := range count {
			field, ft := g.program.Field(t.Elem(), i)
			fmt.Fprintf(&g.types, "%s %s[%d];\n", g.elementType(ft), user(field), t.Length())
		}
		fmt.Fprintf(&g.types, "} %s;\n", name)
		for field, offset := range g.program.ColumnOffsets(t) {
			fmt.Fprintf(&g.types, "_Static_assert(__builtin_offsetof(%s, %s) == %d, \"column offset\");\n",
				name, user(field), offset)
		}
	}
}

func (g *generator) columnEntry(p cPlace, field string, ft check.Type, offset string) cPlace {
	if p.sequence.Kind() == check.SliceKind {
		return g.elementPlace(fmt.Sprintf("((%s *)(void *)(%s.p + %s))[%s]",
			g.elementType(ft), p.designator, offset, p.index), ft)
	}
	if p.sequence.Length() == 0 {
		// This element's bounds check always stops.
		return g.elementPlace(fmt.Sprintf("(*(%s *)0)", g.elementType(ft)), ft)
	}
	return g.elementPlace(fmt.Sprintf("%s.%s[%s]", p.designator, user(field), p.index), ft)
}

func (g *generator) holdColumnBase(at lexer.Position, p cPlace) cPlace {
	if p.loopColumn || p.sequence.Kind() == check.ArrayKind && p.sequence.Length() == 0 {
		return p
	}
	ptr := g.temp()
	g.emit(at, "const %s *%s = %s;", g.cType(p.sequence), ptr, cLvalue(p.designator).address())
	p.designator = "(*" + ptr + ")"
	return p
}

func (g *generator) columnMember(p cPlace, index int) cPlace {
	elem := p.sequence.Elem()
	field, ft := g.program.Field(elem, index)
	if p.loopColumn {
		return g.elementPlace(loopColumnName(index)+"["+p.index+"]", ft)
	}
	offset := "0"
	if p.sequence.Kind() == check.SliceKind && index != 0 {
		offset = g.columnAccessOffset(p.sequence, p.designator+".len", index, ft.Align())
	}
	return g.columnEntry(p, field, ft, offset)
}

func (g *generator) columnPrefix(t check.Type, index int) check.ColumnPrefix {
	prefixes := g.columnPrefixes[t]
	if prefixes == nil {
		if g.columnPrefixes == nil {
			g.columnPrefixes = make(map[check.Type][]check.ColumnPrefix)
		}
		prefixes = g.program.ColumnPrefixes(t)
		g.columnPrefixes[t] = prefixes
	}
	return prefixes[index]
}

func (g *generator) columnAccessOffset(t check.Type, length string, index int, align int64) string {
	prefix := g.columnPrefix(t.Elem(), index)
	// The prefix is bounded by the row size (2^24) and the length by
	// 2^30 (21.8). Padding adds at most check.MaxAlignment-1 bytes per field.
	bytes := fmt.Sprintf("%s * %d", length, prefix.BytesPerRow)
	if prefix.Padding == ([check.MaxAlignment]int64{}) {
		return bytes
	}
	if prefix.AlignsTo(align) {
		// A call at -O0 can spill the index and base pointer for each
		// access. The alignment is constant here, so emit the arithmetic.
		return fmt.Sprintf("((%s + %d) & -%d)", bytes, align-1, align)
	}
	helper := columnHelper{sequence: t, op: columnPadding, field: index}
	g.queueColumnHelper(helper)
	return fmt.Sprintf("(%s + %s[%s & %d])", bytes, helper.symbol(g.cType(t)), length, check.MaxAlignment-1)
}

const (
	maxInlineRowBytes = 16
	// The four-field limit keeps column transfers in the lane workload
	// inline while bounding the number of C statements at each site.
	maxInlineRowFields = 4
)

func (g *generator) loadColumnElement(at lexer.Position, p cPlace) string {
	result := g.storage(at, p.sequence.Elem(), "")
	g.transferColumnElement(at, p, result, columnRead)
	return result
}

func (g *generator) swizzleColumns(at lexer.Position, p cPlace, t check.Type, swizzle string) string {
	p = g.holdColumnBase(at, p)
	result := cLvalue(g.storage(at, t, ""))
	for i := range len(swizzle) {
		out, _ := g.program.Field(t, i)
		component := g.columnMember(p, strings.IndexByte("xyzw", swizzle[i]))
		g.emit(at, "%s", result.member(out).store(component.load()))
	}
	return result.load()
}

func (g *generator) transferColumnElement(at lexer.Position, p cPlace, value string, op columnOperation) {
	if p.sequence.Kind() == check.ArrayKind && p.sequence.Length() == 0 {
		return // The preceding bounds check always stops.
	}
	elem := p.sequence.Elem()
	fields := g.program.FieldCount(elem)
	if p.loopColumn || elem.Size() <= maxInlineRowBytes && fields <= maxInlineRowFields {
		// For small rows, spills of the call arguments can cost more
		// than the row itself, especially in the two copies of a loop.
		// The base and index have already been evaluated and checked.
		for i := range fields {
			field, ft := g.program.Field(elem, i)
			entry := g.columnMember(p, i)
			member := g.elementPlace(value+"."+g.fieldName(elem, field), ft)
			switch op {
			case columnRead:
				g.emit(at, "%s", member.copyFrom(entry))
			case columnWrite:
				g.emit(at, "%s", entry.copyFrom(member))
			default:
				panic("unexpected column transfer")
			}
		}
		return
	}
	g.emit(at, "%s(%s, &%s, %s);", g.useColumnHelper(p.sequence, op), cLvalue(p.designator).address(), value, p.index)
}

func (g *generator) fillColumns(at lexer.Position, t check.Type, base, value string) {
	g.emit(at, "%s(&%s, &%s);", g.useColumnHelper(t, columnFill), base, value)
}

func (g *generator) allocateColumns(at lexer.Position, t check.Type, zero bool, args []string) string {
	a, n := args[0], args[1]
	r := g.viewHeader(at, t, "0", n)
	g.emit(at, "if (%s != 0) {", n)
	align := "_Alignof(" + g.cType(t.Elem()) + ")"
	line, column := g.stopLine(at), at.Column
	// Check a lower bound of one byte per row before using signed offsets.
	g.emit(at, "if (%s < 0) chd_stop(\"R0501\", %d, %d, \"negative allocation count\");", n, line, column)
	g.emit(at, "if (%s > (%s)->cap - chd_align_up((%s)->used, %s)) %s(%s, %s, %d, %d);",
		n, a, a, align, g.useColumnHelper(t, columnStop), a, n, line, column)
	bytes := g.temp()
	g.emit(at, "int64_t %s = %s(%s);", bytes, g.useColumnHelper(t, columnOffset), n)
	g.emit(at, "%s.p = chd_alloc(%s, %s, 1, %s, %d, %d);", r, a, bytes, align, line, column)
	if zero {
		g.emit(at, "__builtin_memset(%s.p, 0, (uint64_t)%s);", r, bytes)
	} else {
		g.fillColumns(at, t, r, args[2])
	}
	g.emit(at, "}")
	return r
}

type columnOperation string

const (
	columnRead    columnOperation = "read"
	columnWrite   columnOperation = "write"
	columnFill    columnOperation = "fill"
	columnOffset  columnOperation = "offset"
	columnStop    columnOperation = "stop"
	columnPadding columnOperation = "padding"
)

type columnHelper struct {
	sequence check.Type
	op       columnOperation
	field    int
}

const (
	// Small bodies are left to the C compiler to inline.
	columnInlineLimit = 16
	// Straight code is several times as fast as the table walk, but the time
	// of the C compiler grows faster than the number of fields: from 64 to
	// 128 fields a slice helper takes about three times as long.
	columnStraightLimit = 64
)

func (h columnHelper) straightTransfer(fieldCount int) bool {
	return fieldCount <= columnStraightLimit && (h.op == columnRead || h.op == columnWrite)
}

func (h columnHelper) symbol(sequence string) string {
	if h.op == columnPadding {
		return fmt.Sprintf("%s_padding_%d", sequence, h.field)
	}
	return sequence + "_" + string(h.op)
}

func (g *generator) useColumnHelper(t check.Type, op columnOperation) string {
	helper := columnHelper{sequence: t, op: op}
	g.queueColumnHelper(helper)
	return helper.symbol(g.cType(t))
}

func (g *generator) queueColumnHelper(helper columnHelper) {
	if g.columnHelpers == nil {
		g.columnHelpers = make(map[columnHelper]bool)
		g.columnTables = make(map[check.Type]bool)
	}
	if !g.columnHelpers[helper] {
		g.columnHelpers[helper] = true
		g.pendingColumns = append(g.pendingColumns, helper)
	}
}

func (g *generator) emitColumnHelpers() {
	if len(g.pendingColumns) == 0 {
		return
	}
	fmt.Fprintln(g.code, "#line 1 \"<chidoli columns>\"")
	for _, helper := range g.pendingColumns {
		t := helper.sequence
		name := g.cType(t)
		symbol := helper.symbol(name)
		if helper.op == columnPadding {
			fmt.Fprintf(g.code, "static const int32_t %s[%d] = {", symbol, check.MaxAlignment)
			for _, padding := range g.columnPrefix(t.Elem(), helper.field).Padding {
				fmt.Fprintf(g.code, " %d,", padding)
			}
			fmt.Fprintln(g.code, " };")
			continue
		}
		table := name + "_fields"
		if !helper.straightTransfer(g.program.FieldCount(t.Elem())) && !g.columnTables[t] {
			g.columnTables[t] = true
			g.emitColumnTable(t, table)
		}
		if helper.op == columnStop {
			g.frames[symbol] = Frame{Kind: FrameRuntime}
		} else {
			// Like pools, column helpers use the runtime stack reserve and
			// pass large values by address. Check their fixed frames too.
			limit := int64(fixedHelperLimit)
			if g.library {
				limit = boundaryLimit
			}
			g.frames[symbol] = Frame{Kind: FrameColumn, Limit: limit, Report: AnyReport}
		}
		g.emitColumnHelper(helper, symbol, table)
	}
	g.pendingColumns = g.pendingColumns[:0]
	g.sourceLine = 0
}

// Describe each field once so the operations can loop over the fields even
// for wide rows. The pointers into column storage address individual fields.
func (g *generator) emitColumnTable(t check.Type, table string) {
	row, sequence := g.cType(t.Elem()), g.cType(t)
	slice := t.Kind() == check.SliceKind
	member := "offset"
	if slice {
		member = "align"
	}
	fmt.Fprintf(g.code, "static const struct { int64_t size, row, %s; } %s[] = {\n", member, table)
	for i := range g.program.FieldCount(t.Elem()) {
		field, ft := g.program.Field(t.Elem(), i)
		c := g.cType(ft)
		layout := fmt.Sprintf("__builtin_offsetof(%s, %s)", sequence, user(field))
		if slice {
			layout = "_Alignof(" + c + ")"
		}
		fmt.Fprintf(g.code, "{ sizeof(%s), __builtin_offsetof(%s, %s), %s },\n", c, row, g.fieldName(t.Elem(), field), layout)
	}
	fmt.Fprintln(g.code, "};")
}

func (g *generator) emitColumnHelper(h columnHelper, symbol, table string) {
	t := h.sequence
	sequence, row := g.cType(t), g.cType(t.Elem())
	count := g.program.FieldCount(t.Elem())
	if h.op == columnStop {
		fmt.Fprintf(g.code, "static _Noreturn __attribute__((cold)) __attribute__((noinline)) void %s(const chd_arena *a, uint64_t n, int line, int column) {\n", symbol)
		fmt.Fprintf(g.code, "uint64_t end = chd_align_up(a->used, _Alignof(%s));\n", row)
		fmt.Fprintf(g.code, "for (int f = 0; f < %d; ++f) {\nend = chd_request_end(end, n, %s[f].size, %s[f].align);\n}\n", count, table, table)
		fmt.Fprintf(g.code, "chd_arena_stop(a, chd_request_end(end, 0, 1, _Alignof(%s)), line, column);\n}\n", row)
		return
	}
	if h.op == columnOffset {
		// Allocation walks the fields once to compute the full size.
		fmt.Fprintf(g.code, noinlinePrefix+"int64_t %s(int64_t len) {\n", symbol)
		fmt.Fprintln(g.code, "int64_t offset = 0;")
		fmt.Fprintf(g.code, "for (int f = 0; f < %d; ++f) {\noffset = chd_align_up(offset, %s[f].align) + len * %s[f].size;\n}\n", count, table, table)
		fmt.Fprintf(g.code, "return chd_align_up(offset, _Alignof(%s));\n}\n", row)
		return
	}

	slice := t.Kind() == check.SliceKind
	baseType, valueType := sequence, "const "+row
	if slice || h.op == columnRead {
		baseType = "const " + baseType
	}
	if h.op == columnRead {
		valueType = row
	}
	if h.straightTransfer(count) {
		prefix := noinlinePrefix
		if count <= columnInlineLimit {
			prefix = functionPrefix + "inline "
		}
		fmt.Fprintf(g.code, "%svoid %s(%s *base, %s *value, int64_t i) {\n", prefix, symbol, baseType, valueType)
		g.emitStraightColumnTransfer(h)
		return
	}
	base := "(unsigned char *)(void *)base"
	length, offset := fmt.Sprint(t.Length()), table+"[f].offset"
	if slice {
		base, length, offset = "base->p", "base->len", "offset"
	}
	index := ", int64_t i"
	if h.op == columnFill {
		index = ""
	}
	valueBytes := "(const unsigned char *)(const void *)value"
	if h.op == columnRead {
		valueBytes = "(unsigned char *)(void *)value"
		if !slice {
			base = "(const unsigned char *)(const void *)base"
		}
	}
	fmt.Fprintf(g.code, noinlinePrefix+"void %s(%s *base, %s *value%s) {\n", symbol, baseType, valueType, index)
	if slice {
		fmt.Fprintln(g.code, "int64_t offset = 0;")
	}
	fmt.Fprintf(g.code, "for (int f = 0; f < %d; ++f) {\nint64_t size = %s[f].size;\n", count, table)
	if slice {
		fmt.Fprintf(g.code, "offset = chd_align_up(offset, %s[f].align);\n", table)
	}
	member := valueBytes + " + " + table + "[f].row"
	element := base + " + " + offset + " + i * size"
	dst, src := element, member
	prefix := ""
	switch h.op {
	case columnRead:
		dst, src = member, element
	case columnWrite:
	case columnFill:
		prefix = fmt.Sprintf("for (int64_t i = 0; i < %s; ++i)\n", length)
	default:
		panic("unexpected column operation")
	}
	// Keep array copy sizes constant even in a table-driven transfer.
	hasArrays := false
	for f := range count {
		_, ft := g.program.Field(t.Elem(), f)
		if !arrayStorage(ft) {
			continue
		}
		if !hasArrays {
			fmt.Fprintln(g.code, "switch (f) {")
			hasArrays = true
		}
		fmt.Fprintf(g.code, "case %d:\n%s__builtin_memmove(%s, %s, %d);\nbreak;\n", f, prefix, dst, src, ft.Size())
	}
	if hasArrays {
		fmt.Fprintln(g.code, "default:")
	}
	fmt.Fprintf(g.code, "%s__builtin_memcpy(%s, %s, (uint64_t)size);\n", prefix, dst, src)
	if hasArrays {
		fmt.Fprintln(g.code, "}")
	}
	if slice {
		fmt.Fprintln(g.code, "offset += base->len * size;")
	}
	fmt.Fprintln(g.code, "}\n}")
}

func (g *generator) emitStraightColumnTransfer(h columnHelper) {
	t := h.sequence
	elem := t.Elem()
	count := g.program.FieldCount(elem)
	p := cPlace{sequence: t, designator: "(*base)", index: "i"}
	slice := t.Kind() == check.SliceKind
	if slice {
		// The stores may alias the header, so read it only once.
		p.designator = "columns"
		fmt.Fprintf(g.code, "const %s columns = *base;\n", g.cType(t))
	}
	if slice && count > 1 {
		fmt.Fprintln(g.code, "int64_t offset = 0;")
	}
	for i := range count {
		field, ft := g.program.Field(elem, i)
		offset := "0"
		if slice && i != 0 {
			fmt.Fprintf(g.code, "offset = chd_align_up(offset, _Alignof(%s));\n", g.cType(ft))
			offset = "offset"
		}
		entry := g.columnEntry(p, field, ft, offset)
		member := g.elementPlace("value->"+g.fieldName(elem, field), ft)
		if h.op == columnRead {
			fmt.Fprintln(g.code, member.copyFrom(entry))
		} else {
			fmt.Fprintln(g.code, entry.copyFrom(member))
		}
		if slice && i+1 < count {
			fmt.Fprintf(g.code, "offset += columns.len * (int64_t)sizeof(%s);\n", g.cType(ft))
		}
	}
	fmt.Fprintln(g.code, "}")
}
