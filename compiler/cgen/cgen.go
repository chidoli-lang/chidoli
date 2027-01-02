package cgen

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/check"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

// Translate checks program and, on success, writes its standalone C translation.
// The functions in singleLoops, by their C names, have each loop over column
// slices once: the last build of rule 11.8 does not optimize them, and there
// each copy would have its own storage for temporary values.
func (trace Recording) Translate(program *ast.Program, path string, virtualClock bool, singleLoops map[string]bool, out io.Writer) (StackFrames, *check.Diagnostics, error) {
	checked, diagnostic := check.AnalyzeForTranslation(program)
	if diagnostic != nil {
		return StackFrames{}, diagnostic, nil
	}
	frames, err := trace.generateC(program, checked, path, virtualClock, false, singleLoops, out)
	return frames, nil, err
}

func (trace Recording) generateC(tree *ast.Program, checked check.Program, path string, virtualClock, library bool, singleLoops map[string]bool, out io.Writer) (StackFrames, error) {
	frames := StackFrames{
		Symbols: make(map[string]Frame),
		Inline:  make(map[string]bool),
	}
	if library {
		frames.ExportLabels = make(map[string]string)
	}
	g := generator{
		library:    library,
		globalInit: fillerBody{name: GlobalInit, params: "void"},
		byteDepth:  -1,
		program:    checked, tree: tree, Recording: trace,
		frames:        frames.Symbols,
		inlineBytes:   frames.Inline,
		maxAlignment:  check.MaxAlignment,
		typeNames:     make(map[check.Type]string),
		constants:     make(map[check.Constant]string),
		externSymbols: make(map[string]bool),
		staticBytes:   staticBytesPerToken * tree.TokenCount,
		literalBytes:  literalBytesPerToken * tree.TokenCount,
	}
	g.sourcePaths(path)
	g.prepareABI()
	if checked.HasParallel() {
		g.prepareParallel()
	}
	type function struct {
		fn   *ast.Function
		body *check.Body
	}
	var functions []function
	add := func(fn *ast.Function, body *check.Body) {
		names := g.functionNames(fn.Name, body.UseNumber())
		g.frames[names.symbol] = Frame{Kind: FrameUser, Limit: 4 * body.FrameCost(), Report: ExactReport}
		g.functionDecl(fn, body, names)
		functions = append(functions, function{fn, body})
	}
	for _, decl := range tree.Decls {
		switch n := decl.(type) {
		case *ast.Import, *ast.Export:
		case *ast.Extern:
			names := g.functionNames(n.Name, 0)
			g.frames[names.symbol] = Frame{Kind: FrameExternal, Limit: boundaryLimit, Report: AnyReport}
			g.externalDecl(n, names)
		case *ast.Resource:
			// Introduce the C tag before any system header can define a macro for it.
			t := checked.DeclType(n)
			alias := resourceTag(g.topName(n.Name))
			tag := alias
			if g.abi.seen[t] {
				tag = g.abi.tag(t)
			}
			fmt.Fprintf(&g.resources, "typedef struct %s %s;\n", tag, alias)
			g.cType(t)
		case *ast.Struct, *ast.Union, *ast.Distinct:
			g.cType(checked.DeclType(n))
		case *ast.Binding:
			g.emitGlobal(n)
		case *ast.Function:
			if len(n.TypeParams) == 0 {
				add(n, checked.Body(n))
			}
		default:
			panic("unexpected declaration")
		}
	}
	if library {
		g.finishFiller(&g.globalInit)
		frames.Fillers = g.fillers
	}
	for fn, body := range checked.FunctionUses() {
		add(fn, body)
		g.lastLoopNumber = max(g.lastLoopNumber, body.UseNumber())
	}
	for t := range checked.GenericUses() {
		g.cType(t)
		g.lastLoopNumber = max(g.lastLoopNumber, t.UseNumber())
	}
	// Register composite types constructed in function bodies in
	// construction order so their typedefs precede all function bodies.
	for i := range checked.CompositeCount() {
		g.cType(checked.Composite(i))
	}
	g.cType(checked.ByteSlice())
	inline := make(inlineGraph, len(functions))
	for _, f := range functions {
		g.prepareAttempts(f.fn, f.body, inline)
	}
	clock := 0
	if virtualClock {
		clock = 1
	}
	g.bodyState = bodyState{code: bufio.NewWriterSize(out, 32<<10)}
	var budget string
	if checked.HasParallel() {
		if !library {
			budget = fmt.Sprintf("#define CHD_MAIN_COST %d\n", checked.Body(checked.Main()).FrameCost())
		}
	} else if library {
		budget = "#define CHD_BUDGET chd_budget\n"
		g.resources.WriteString("static uint64_t chd_budget;\n")
	} else {
		budget = fmt.Sprintf("#define CHD_BUDGET %d\n#define CHD_MAIN_COST %d\n", check.StackBudget, checked.Body(checked.Main()).FrameCost())
	}
	_, err := fmt.Fprintf(out, "%s#define CHD_VIRTUAL_CLOCK %d\nstatic const char chd_path[] = %s;\n", budget, clock, g.paths[0])
	if err != nil {
		return frames, err
	}
	if err := g.writeSourceTable(out); err != nil {
		return frames, err
	}
	// Registration selects the optional runtime sections, which must
	// precede the streamed typedefs.
	runtime, entry := g.runtime(len(singleLoops) != 0)
	const initGlobals = "static void " + GlobalInit + "(void) {\n"
	g.collectRuntimeSymbols(runtime, entry, cBeginRun)
	if !library {
		g.frames[GlobalInit] = Frame{Kind: FrameRuntime}
	}
	for _, part := range []string{g.resources.String(), runtime, operationMacros} {
		if _, err := io.WriteString(out, part); err != nil {
			return frames, err
		}
	}
	g.types.Reset(out)
	for _, t := range g.typeOrder {
		g.emitType(t)
		if g.attemptDescriptors[t] {
			g.emitManagedDescriptor(t)
		}
	}
	if err := g.types.Flush(); err != nil {
		return frames, err
	}
	g.typeOrder = nil
	for _, part := range []string{g.traceTypes.String(), g.declarations.String(), g.initializers.String(),
		initGlobals, g.globalInit.String(), "}\n", cBeginRun} {
		if _, err := io.WriteString(out, part); err != nil {
			return frames, err
		}
	}
	g.declarations.Reset()
	g.initializers.Reset()
	g.globalInit.Reset()
	var body functionBuffer
	var pass bodyState
	buffered := bufio.NewWriter(&body)
	for _, function := range functions {
		fn := function.fn
		g.body = function.body
		names := g.functionNames(fn.Name, g.body.UseNumber())
		g.singleLoops = singleLoops[names.symbol]
		g.owner = names.symbol
		for _, n := range g.body.Attempts() {
			g.emitAttempt(n)
		}
		for _, n := range g.body.ParallelSites() {
			g.emitPart(n)
		}
		// Buffer one body to learn which shared storage and exits it needs.
		// The storage declarations use the signature's source line,
		// leaving the same starting position for either body pass.
		pass = g.functionBody(fn, buffered, pass, nil, false)
		overflow := buffered.Flush() != nil
		if g.declarations.Len() != 0 {
			// Outlined column loops exclude array literals. Only the
			// enclosing function needs these declarations before use.
			g.endLine()
			g.code.WriteString(g.declarations.String())
			g.declarations.Reset()
			g.sourceLine = 0
		}
		if pass.loopNumber != g.lastLoopNumber {
			g.sourceLine = 0
		}
		g.emitColumnHelpers()
		g.emitByteHelpers()
		g.emit(fn.Position(), "%s {", g.signature(fn, g.body.Resolve(fn.Result), names, false))
		g.endLine()
		g.emitBodyStorage(fn.Position(), pass)
		sharedReturn := pass.returnSites >= minSharedReturnSites
		if overflow || len(pass.matchExits) != 0 || sharedReturn {
			// Stream with the shared storage and exit plans from the first pass.
			buffered.Reset(&body)
			pass = g.functionBody(fn, g.code, pass, pass.matchExits, sharedReturn)
		} else {
			g.code.Write(body.Bytes())
		}
		inline.add(names.symbol, fn.DeclTokens, g.body.FrameCost(), pass.inlineParts, pass.callees)
		if library && fn.Export != nil || g.parallelNoinline[names.symbol] {
			inline.function(names.symbol).blocked = true
		}
		g.sourceLine = pass.sourceLine
		g.sourceFile = pass.sourceFile
		g.tempBase = pass.next
		g.lastLoopNumber = pass.loopNumber
		clear(g.literalTables)
		body.Reset()
	}
	if err := g.code.Flush(); err != nil {
		return frames, err
	}
	inline.mark(frames.Inline)
	if _, err = io.WriteString(out, entry); err == nil && library {
		err = g.writeExports(out, &frames)
	}
	return frames, err
}

type generator struct {
	library            bool
	byteDepth          int                 // -1 means no byte operation.
	hasAttempts        bool                // At least one emitted function uses attempt.
	attemptDescriptors map[check.Type]bool // Managed types that need snapshot descriptors.
	savedViews         bool
	emittedDescriptors map[check.Type]bool // Managed types whose descriptor is already written.
	owner              string
	attempts           map[attemptPair]*attemptHelper
	sharedSites        bool
	program            check.Program
	tree               *ast.Program
	body               *check.Body
	parallelNoinline   map[string]bool
	Recording
	bodyState
	lastLoopNumber int
	singleLoops    bool // The loops of the current function over column slices are not doubled.
	abi            cABI
	fragment       [cLineLimit]byte
	directive      [32]byte
	paths          []string
	stopBase       []int32
	externSymbols  map[string]bool
	frames         map[string]Frame
	runtimeMacros  map[string]runtimeMacro
	// Temporary names run across functions. Advance only after the final pass.
	tempBase                              int
	maxAlignment                          int64
	typeNames                             map[check.Type]string
	payloadWrappers                       map[check.Type]bool
	arrayCount, viewCount, taggedCount    int
	hasSaves                              bool
	poolCount                             int
	mapCount                              int
	columnSliceCount                      int
	columnHelpers                         map[columnHelper]bool
	columnTables                          map[check.Type]bool
	columnPrefixes                        map[check.Type][]check.ColumnPrefix
	pendingColumns                        []columnHelper
	byteHelpers                           map[check.Type]string
	byteEncodings                         map[check.Type]byteEncoding
	inlineBytes                           map[string]bool
	byteRuntime                           bool
	pendingBytes                          strings.Builder
	traceResources                        bool
	traceLayouts                          map[check.Type]string
	traceTypes                            strings.Builder
	hasHandle                             bool
	constants                             map[check.Constant]string
	fillers                               []ConstantFiller
	globalInit                            fillerBody
	staticBytes                           int
	literalBytes                          int
	literalTables                         map[*ast.ArrayLiteral]string
	literalTableCount                     int
	typeOrder                             []check.Type
	types                                 bufio.Writer
	resources, declarations, initializers strings.Builder
}

type bodyState struct {
	sourceFile               lexer.FileIndex
	sourceLine               int32
	lineBytes                int
	code                     *bufio.Writer
	next                     int
	calls, userCalls         int
	callees                  []inlineCall // One for each place in the C that calls a Chidoli function.
	live, peak               placeSlots
	vectorUpdates            [5]string
	compoundScratch          map[string]string
	laneScratchUsed          [len(laneForms)]int
	byteCursor               bool
	inlineParts              int64 // Of the calls of functions for bytes so far.
	callSlots                map[string]*parameterSlots
	paramAccess              map[lexer.Position]string
	blocks                   []exitBlock
	matches                  []activeMatch
	matchExits               map[matchCopy]matchExit
	nextMatchExit            int
	destination, returnValue string
	worldResult              string
	returnSites              int // C returns of returnValue, counted in the first pass.
	sharedReturn             bool
	loopDepth                int
	uncheckedIndices         map[lexer.Position]bool
	listHeaders              map[lexer.Position]listHeader
	loopSlice                lexer.Position
	loopDefinitions          *bufio.Writer
	loopNumber               int

	stackCounterAlias bool
	part              *ast.Parallel
	fixedPartElements map[*ast.Index]cPlace
	fixedPartPieces   map[*ast.Index]string
}

func (g *generator) emitBodyStorage(at lexer.Position, pass bodyState) {
	if pass.peak.mut != 0 {
		g.emit(at, "void *volatile chd_mut[%d];", pass.peak.mut)
	}
	if pass.peak.ref != 0 {
		g.emit(at, "const void *volatile chd_ref[%d];", pass.peak.ref)
	}
	if pass.stackCounterAlias {
		if g.program.HasParallel() && !g.library {
			g.emit(at, "chd_run_state *chd_local_run = chd_current_run;")
		} else {
			g.emit(at, "uint64_t *chd_used_ptr = chd_used;")
		}
	}
	for width, typ := range pass.vectorUpdates {
		if typ != "" {
			g.emit(at, "%s chd_vec_update%d;", typ, width)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(pass.compoundScratch)) {
		g.emit(at, "%s %s;", pass.compoundScratch[name], name)
	}
	for i, scratch := range laneForms {
		for _, name := range scratch.names[:pass.laneScratchUsed[i]] {
			g.emit(at, "%s %s __attribute__((vector_size(%d)));", scratch.cType, name, laneVectorBytes)
		}
	}
	if pass.laneScratchUsed[wideMaskLaneForm] == 3 {
		g.emit(at, "int32_t chd_mask2 __attribute__((vector_size(8)));")
	}
	if pass.byteCursor {
		g.emit(at, "chd_bytes %s;", byteCursorName)
	}
	for _, callee := range slices.Sorted(maps.Keys(pass.callSlots)) {
		for _, slot := range pass.callSlots[callee].names {
			g.emit(at, "%s %s;", callee, slot)
		}
	}
	g.endLine()
}

const userPrefix = "chdu_"
const mainSymbol = userPrefix + "main"

// Where the used part of the stack budget is counted: in the program's
// array, through a pointer to it, and in the run of one thread. A call is
// charged by CHD_ENTER and its two other forms, and released by this text.
const (
	stackCounterElement = "chd_used[0]"
	stackCounterPointer = "*chd_used_ptr"
	stackCounterLocal   = "chd_local_run->used[0]"
)

func user(name string) string { return userPrefix + name }

func cString(s string) string {
	var result strings.Builder
	result.WriteByte('"')
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch == '\\' || ch == '"':
			result.WriteByte('\\')
			result.WriteByte(ch)
		case ch == '?' || ch < 0x20 || ch > 0x7e:
			fmt.Fprintf(&result, "\\%03o", ch)
		default:
			result.WriteByte(ch)
		}
	}
	result.WriteByte('"')
	return result.String()
}

// Keep packed lines below C's minimum supported logical line length of
// 4095 bytes. A single fragment (such as a string literal) stays intact.
const cLineLimit = 4000

// emit appends a C fragment to its logical source line. Only these fragments
// are packed. Directives, runtime code and global declarations stay separate.
func (g *generator) emit(at lexer.Position, format string, args ...any) {
	g.emitFragment(at, fmt.Appendf(g.fragment[:0], format, args...))
}

func (g *generator) emitFragment(at lexer.Position, fragment []byte) {
	newFile := g.sourceFile != at.File
	if newFile || g.sourceLine != at.Line || g.lineBytes+1+len(fragment) > cLineLimit {
		g.endLine()
	}
	if g.sourceLine == 0 || newFile {
		fmt.Fprintf(g.code, "#line %d %s\n", at.Line, g.pathAt(at.File))
	} else if g.sourceLine != at.Line {
		directive := append(g.directive[:0], "#line "...)
		directive = strconv.AppendInt(directive, int64(at.Line), 10)
		directive = append(directive, '\n')
		gap := at.Line - g.sourceLine
		if gap > 0 && int(gap) < len(directive) {
			for range gap {
				g.code.WriteByte('\n')
			}
		} else {
			g.code.Write(directive)
		}
	}
	if g.lineBytes != 0 {
		g.code.WriteByte(' ')
		g.lineBytes++
	}
	g.code.Write(fragment) // Flush returns the first write error.
	g.sourceLine = at.Line
	g.sourceFile = at.File
	g.lineBytes += len(fragment)
}

func (g *generator) endLine() {
	if g.lineBytes != 0 {
		g.code.WriteByte('\n')
		g.sourceLine++
		g.lineBytes = 0
	}
}

func (g *generator) cType(t check.Type) string {
	if t == (check.Type{}) {
		return "void"
	}
	if name := g.typeNames[t]; name != "" {
		return name
	}
	// Register each typedef after its dependencies, visiting fields in order.
	type frame struct {
		typ  check.Type
		next int
	}
	var inline [8]frame
	stack := append(inline[:0], frame{typ: t})
	for len(stack) != 0 {
		i := len(stack) - 1
		f := &stack[i]
		var child check.Type
		// exhaustiveness: omit UnknownKind parameterKind
		switch f.typ.Kind() {
		case check.UnionKind, check.OptionKind, check.ResultKind:
			for f.next < f.typ.CaseCount() {
				child = g.program.Payload(f.typ, f.next)
				if child != (check.Type{}) {
					break
				}
				f.next++
			}
		case check.DistinctKind:
			if f.next == 0 {
				child = f.typ.Underlying()
			}
		case check.StructKind:
			if f.next < g.program.FieldCount(f.typ) {
				_, child = g.program.Field(f.typ, f.next)
			}
		case check.ArrayKind, check.StringKind, check.SliceKind, check.ListKind, check.PoolKind, check.SavesKind:
			if f.next == 0 {
				child = f.typ.Elem()
			}
		case check.MapKind:
			switch f.next {
			case 0:
				child = f.typ.Key()
			case 1:
				child = f.typ.Elem()
			}
		case check.ResourceKind, check.BoolKind, check.IntegerKind, check.FloatKind, check.ArenaKind, check.HandleKind, check.LaneKind:
			// The handle layout does not depend on its element type.
		default:
			panic("unexpected C type dependency")
		}
		if child != (check.Type{}) {
			f.next++
			if g.typeNames[child] == "" {
				stack = append(stack, frame{typ: child})
			}
			continue
		}
		name := g.nameType(f.typ)
		// Builtins and ABI types can bypass the generated layout assertions.
		g.checkAlignment(name, f.typ.Align())
		g.typeNames[f.typ] = name
		if g.code == nil {
			g.typeOrder = append(g.typeOrder, f.typ)
		}
		stack = stack[:i]
	}
	return g.typeNames[t]
}

func (g *generator) checkAlignment(name string, align int64) {
	if align > g.maxAlignment {
		panic(fmt.Sprintf("unsupported C alignment %d for %s", align, name))
	}
}

func (g *generator) assertLayout(name string, size, align int64) {
	g.checkAlignment(name, align)
	fmt.Fprintf(&g.types, "_Static_assert(sizeof(%s) == %d && _Alignof(%s) == %d, \"layout of %s\");\n",
		name, size, name, align, name)
}

func (g *generator) nameType(t check.Type) string {
	if n := t.UseNumber(); n != 0 {
		return fmt.Sprintf("chdg_%d_%s", n, g.topName(t.NameToken()))
	}
	var name string
	// exhaustiveness: omit UnknownKind parameterKind
	switch t.Kind() {
	case check.LaneKind:
		name = "chd_" + t.LaneName()
		if g.code != nil {
			panic("missing C lane typedef")
		}
	case check.ResourceKind:
		name = g.topName(t.NameToken())
	case check.DistinctKind:
		if len(g.paths) > 1 && t.NameToken().File != 0 {
			name = g.topName(t.NameToken())
		} else {
			name = g.typeNames[t.Underlying()]
		}
	case check.UnionKind, check.OptionKind, check.ResultKind:
		if g.code != nil {
			panic("missing tagged typedef")
		}
		if t.Kind() == check.UnionKind {
			name = g.topName(t.NameToken())
		} else {
			prefix := "opt"
			if t.Kind() == check.ResultKind {
				prefix = "res"
			}
			name = fmt.Sprintf("chd_%s_%d", prefix, g.taggedCount)
			g.taggedCount++
		}
	case check.StringKind:
		name = "chd_str" // Defined and checked by the runtime.
	case check.ArenaKind:
		name = "chd_arena"
	case check.HandleKind:
		if g.code != nil && !g.hasHandle && g.poolCount == 0 {
			panic("handle type first encountered during C body generation without the handle runtime")
		}
		name = "chd_handle" // Defined and checked by the runtime.
		g.hasHandle = true
	case check.PoolKind:
		if g.code != nil {
			panic("missing C pool typedef")
		}
		name = fmt.Sprintf("chd_pool_%d", g.poolCount)
		g.poolCount++
	case check.SavesKind:
		g.hasSaves = true
		g.registerDescriptorViews(t.Elem())
		name = "chd_saves"
	case check.MapKind:
		if g.code != nil {
			panic("missing C map typedef")
		}
		name = fmt.Sprintf("chd_map_%d", g.mapCount)
		g.mapCount++
	case check.SliceKind, check.ListKind:
		if g.code != nil {
			panic("missing C view typedef")
		}
		if t.Columns() {
			name = fmt.Sprintf("chd_cols_%d", g.columnSliceCount)
			g.columnSliceCount++
		} else {
			kind := "slice"
			if t.Kind() == check.ListKind {
				kind = "list"
			}
			name = fmt.Sprintf("chd_%s_%d", kind, g.viewCount)
			g.viewCount++
		}
	case check.StructKind:
		if width := t.VectorWidth(); width != 0 {
			name = fmt.Sprintf("chd_vec%d", width)
			break
		}
		if g.code != nil {
			panic("missing C record typedef")
		}
		name = g.topName(t.NameToken())
	case check.ArrayKind:
		if g.code != nil {
			panic("missing C array typedef")
		}
		prefix := "arr"
		if t.Columns() {
			prefix = "soa"
		}
		name = fmt.Sprintf("chd_%s_%d", prefix, g.arrayCount)
		g.arrayCount++
	case check.IntegerKind, check.BoolKind, check.FloatKind:
		name = primitiveCType(t)
	default:
		panic("unexpected checked type")
	}
	return name
}

func (g *generator) emitType(t check.Type) {
	name := g.typeNames[t]
	// exhaustiveness: omit UnknownKind parameterKind
	switch t.Kind() {
	case check.LaneKind:
		elem := laneForms[laneFormFor(t)].cType
		fmt.Fprintf(&g.types, "typedef struct { %s e[%d]; } %s;\n", elem, t.Length(), name)
	case check.ResourceKind:
		base := resourceTag(name) + " *"
		if g.Replay {
			base = "uint64_t"
		}
		fmt.Fprintf(&g.types, "typedef %s %s;\n", base, name)
	case check.DistinctKind:
		if base := g.typeNames[t.Underlying()]; name != base {
			fmt.Fprintf(&g.types, "typedef %s %s;\n", base, name)
		}
	case check.UnionKind, check.OptionKind, check.ResultKind:
		g.emitTaggedType(t, name)
	case check.PoolKind:
		copyElement := "CHD_POOL_ASSIGN"
		if arrayStorage(t.Elem()) {
			copyElement = "__builtin_memmove"
		}
		g.emitRuntimeMacro("CHD_DEFINE_POOL", name, g.elementType(t.Elem()), copyElement)
	case check.SavesKind:
		g.emitManagedDescriptor(t.Elem())
		return
	case check.MapKind:
		g.emitMapType(t, name)
	case check.SliceKind, check.ListKind:
		elem, capacity := g.elementType(t.Elem()), ""
		if t.Columns() {
			elem = "unsigned char"
		} else if t.Kind() == check.ListKind {
			capacity = " int64_t cap;"
		}
		fmt.Fprintf(&g.types, "typedef struct { %s *p; int64_t len;%s } %s;\n", elem, capacity, name)
	case check.StructKind:
		// A world's ABI declaration is opaque. Emit its internal layout here.
		if g.abi.seen[t] && !t.IsManagedStruct() {
			return
		}
		tag := name
		if !strings.Contains(tag, "__") {
			tag = "chdu__" + strings.TrimPrefix(name, userPrefix)
		}
		fmt.Fprintf(&g.types, "typedef struct %s {\n", tag)
		for i := range g.program.FieldCount(t) {
			field, typ := g.program.Field(t, i)
			fmt.Fprintf(&g.types, "%s %s;\n", g.elementType(typ), user(field))
		}
		fmt.Fprintf(&g.types, "} %s;\n", name)
	case check.ArrayKind:
		if t.Columns() {
			g.emitColumnArrayType(t, name)
		} else if t.Length() == 0 {
			fmt.Fprintf(&g.types, "typedef struct { char unused; } %s;\n", name)
		} else {
			storage := g.elementType(t)
			fmt.Fprintf(&g.types, "typedef %s %s[%d];\n", g.elementType(t.Elem()), storage, t.Length())
			g.assertLayout(storage, t.Size(), t.Align())
			fmt.Fprintf(&g.types, "typedef struct { %s e; } %s;\n", storage, name)
		}
	case check.StringKind, check.ArenaKind, check.HandleKind, check.IntegerKind, check.BoolKind, check.FloatKind:
		return
	default:
		panic("unexpected checked type")
	}
	g.assertLayout(name, t.Size(), t.Align())
}

func (g *generator) formatScalarConstant(t check.Type, v check.Constant) string {
	t = t.Underlying()
	// exhaustiveness: omit UnknownKind StructKind ArrayKind StringKind SliceKind ListKind ArenaKind UnionKind DistinctKind OptionKind ResultKind PoolKind SavesKind MapKind HandleKind ResourceKind parameterKind LaneKind
	switch t.Kind() {
	case check.IntegerKind:
		return g.scalar(t, v.IntegerBits())
	case check.FloatKind:
		return g.scalar(t, math.Float64bits(v.Float()))
	case check.BoolKind:
		return strconv.FormatBool(v.Bool())
	default:
		panic("expected scalar constant")
	}
}

func (g *generator) scalar(t check.Type, bits uint64) string {
	t = t.Underlying()
	// exhaustiveness: omit UnknownKind BoolKind StructKind ArrayKind StringKind SliceKind ListKind ArenaKind UnionKind DistinctKind OptionKind ResultKind PoolKind SavesKind MapKind HandleKind ResourceKind parameterKind LaneKind
	switch t.Kind() {
	case check.IntegerKind:
		if t.Unsigned() {
			return fmt.Sprintf("(%s)UINT64_C(%d)", g.cType(t), bits)
		}
		n := int64(bits)
		if n == math.MinInt64 {
			return "INT64_MIN"
		}
		if n < 0 {
			return fmt.Sprintf("(%s)(-INT64_C(%d))", g.cType(t), -n)
		}
		return fmt.Sprintf("(%s)INT64_C(%d)", g.cType(t), n)
	case check.FloatKind:
		f := math.Float64frombits(bits)
		var special string
		switch {
		case math.IsNaN(f):
			special = `__builtin_nanf("")`
		case math.IsInf(f, 1):
			special = "__builtin_inff()"
		case math.IsInf(f, -1):
			special = "-__builtin_inff()"
		}
		if special != "" {
			if t.Bits() == 64 {
				return "(double)(" + special + ")"
			}
			return special
		}
		s := strconv.FormatFloat(f, 'x', -1, t.Bits())
		if t.Bits() == 32 {
			s += "f"
		}
		return s
	default:
		panic("expected numeric scalar")
	}
}

type functionNames struct{ symbol, params, cost string }

func (g *generator) topName(name lexer.Token) string {
	return user(g.tree.QualifiedName(name, "__"))
}

func (g *generator) functionNames(token lexer.Token, use int) functionNames {
	name := g.tree.QualifiedName(token, "__")
	if use == 0 {
		return functionNames{user(name), "chd_params_" + name, "chd_cost_" + name}
	}
	symbol := fmt.Sprintf("chdg_%d_%s", use, user(name))
	return functionNames{symbol, "chd_gen_params_" + symbol, "chd_gen_cost_" + symbol}
}

func resourceTag(name string) string { return "chd_resource__" + name }

func pointerParam(mode lexer.Kind, t check.Type) bool {
	// exhaustiveness: omit parameterKind
	switch t.Kind() {
	case check.ResourceKind, check.SliceKind, check.StringKind:
		return false
	case check.UnknownKind, check.BoolKind, check.IntegerKind, check.FloatKind, check.StructKind, check.ArrayKind, check.ListKind, check.ArenaKind, check.UnionKind, check.DistinctKind, check.OptionKind, check.ResultKind, check.PoolKind, check.HandleKind, check.MapKind, check.SavesKind, check.LaneKind:
		return mode != "" && mode != "move"
	default:
		panic("unexpected parameter type")
	}
}

func (g *generator) paramType(mode lexer.Kind, t check.Type) string {
	name := g.cType(t)
	if pointerParam(mode, t) {
		name = g.elementType(t)
		if mode == "ref" {
			name = "const " + name
		}
		name += " *"
	}
	return name
}

// Keep even uncalled static functions in the stack report.
const functionPrefix = "static __attribute__((used)) "
const noinlineAttribute = "__attribute__((noinline)) "
const noinlinePrefix = functionPrefix + noinlineAttribute
const attemptAlignment = "__attribute__((aligned(64)))"

// 35.10. Keep larger calls out of the C stack argument area (14.7).
func (g *generator) directParams(fn *ast.Function) bool {
	if !g.library || fn.Export == nil {
		return false
	}
	body := g.program.Body(fn)
	words := len(fn.Params)
	for _, p := range fn.Params {
		k := body.Resolve(p.Type).Kind()
		if k == check.SliceKind || k == check.StringKind {
			words++
		}
	}
	if g.worldReturn(body.Resolve(fn.Result)) {
		words++
	}
	return words <= 6
}

func (g *generator) signature(fn *ast.Function, result check.Type, names functionNames, external bool) string {
	params := "void"
	if g.directParams(fn) {
		body := g.program.Body(fn)
		var list []string
		for i, p := range fn.Params {
			list = append(list, g.paramType(p.Mode.Kind, body.Resolve(p.Type))+" "+exportParam(i, p))
		}
		if g.worldReturn(result) {
			list = append(list, g.cType(result)+" *chd_world_result")
		}
		if len(list) != 0 {
			params = strings.Join(list, ", ")
		}
	} else if len(fn.Params) != 0 {
		params = "const " + names.params + " *chd_args"
	}
	prefix := functionPrefix
	if external || names.symbol == mainSymbol || g.library && fn.Export != nil || g.parallelNoinline[names.symbol] {
		prefix = noinlinePrefix
	}
	if g.worldReturn(result) {
		result = check.Type{}
	}
	return fmt.Sprintf(prefix+"%s %s(%s)", g.cType(result), names.symbol, params)
}

func (g *generator) worldReturn(result check.Type) bool {
	return g.library && result != (check.Type{}) && result.IsManagedStruct()
}

func (g *generator) parameterStruct(fn *ast.Function, resolve func(ast.Type) check.Type, name string) {
	if len(fn.Params) != 0 {
		// Only C can open a world. All other calls still stage arguments.
		result := resolve(fn.Result)
		if g.worldReturn(result) && g.directParams(fn) {
			return
		}
		fmt.Fprintln(&g.declarations, "typedef struct {")
		for _, p := range fn.Params {
			fmt.Fprintf(&g.declarations, "%s %s;\n", g.paramType(p.Mode.Kind, resolve(p.Type)), user(p.Name.Text))
		}
		if g.worldReturn(result) {
			fmt.Fprintf(&g.declarations, "%s *chd_world_result;\n", g.cType(result))
		}
		fmt.Fprintf(&g.declarations, "} %s;\n", name)
	}
}

func (g *generator) functionDecl(fn *ast.Function, body *check.Body, names functionNames) {
	g.parameterStruct(fn, body.Resolve, names.params)
	fmt.Fprintf(&g.declarations, "enum { %s = %d };\n%s;\n", names.cost, body.FrameCost(), g.signature(fn, body.Resolve(fn.Result), names, false))
}

func (g *generator) externalDecl(e *ast.Extern, names functionNames) {
	fn := e.Head()
	g.parameterStruct(fn, g.program.Resolve, names.params)
	var args []string
	for _, p := range fn.Params {
		t := g.program.Resolve(p.Type)
		arg := "chd_args->" + user(p.Name.Text)
		if t.Kind() == check.StringKind || t.Kind() == check.SliceKind {
			data := arg + ".p"
			if p.Mode.Kind == "ref" && arrayStorage(t.Elem()) {
				data = "(const " + g.elementType(t.Elem()) + " *)" + data
			}
			args = append(args, data, arg+".len")
			continue
		}
		args = append(args, arg)
	}
	resultType := g.program.Resolve(fn.Result)
	cResult, opening := abiResult(resultType)
	symbol := string(e.Symbol.Value)
	out := &g.declarations
	if !g.Replay && !g.externSymbols[symbol] {
		g.externSymbols[symbol] = true
		params := g.abi.parameters(e, false)
		prototype := g.abi.declaration(cResult, "chdx_"+symbol+"("+params+")", opening, false)
		fmt.Fprintf(&g.resources, "extern %s __asm__(chd_stringify(__USER_LABEL_PREFIX__) %q);\n", prototype, symbol)
		keep := g.abi.declaration(cResult, "(*const chd_keep_"+symbol+")("+params+")", opening, false)
		fmt.Fprintf(&g.resources, "static %s __attribute__((used)) = &chdx_%s;\n", keep, symbol)
	}
	if g.Hash != "" {
		g.traceWrapper(fn, names, symbol, args)
		return
	}
	if opening {
		fmt.Fprintf(out, "%s { %s p = chdx_%s(%s); return (%s){ .tag = p != 0, .u.e1 = p }; }\n", g.signature(fn, resultType, names, true), g.cType(cResult), symbol, strings.Join(args, ", "), g.cType(resultType))
		return
	}
	ret := ""
	if fn.Result != nil {
		ret = "return "
	}
	fmt.Fprintf(out, "%s { %schdx_%s(%s); }\n", g.signature(fn, resultType, names, true), ret, symbol, strings.Join(args, ", "))
}

// Keep generated C within a fixed memory budget even for a single huge
// expression. On overflow bufio stops writing, but generation continues
// to count the remaining live addresses and parameter structs.
type functionBuffer struct{ bytes.Buffer }

func (b *functionBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 1<<20 {
		return 0, io.ErrShortBuffer
	}
	return b.Buffer.Write(p)
}

type placeSlots struct{ ref, mut int }

type parameterSlots struct {
	names []string
	live  int
}

// The next pass reuses the parameter and call-slot maps and the block and
// match stacks from prev. A second pass also takes the first pass's match exits.
func (g *generator) functionBody(fn *ast.Function, code *bufio.Writer, prev bodyState, matchExits map[matchCopy]matchExit, sharedReturn bool) bodyState {
	program := g.bodyState
	clear(prev.paramAccess)
	clear(prev.callSlots)
	g.bodyState = bodyState{
		code: code, sourceFile: fn.Position().File, sourceLine: fn.Position().Line + 1, next: g.tempBase,
		paramAccess: prev.paramAccess, callSlots: prev.callSlots, blocks: prev.blocks[:0],
		matches: prev.matches[:0], matchExits: matchExits, callees: prev.callees[:0],
		loopNumber: g.lastLoopNumber, sharedReturn: sharedReturn,
	}
	if code != program.code {
		// Helpers precede their enclosing function and are emitted only
		// while buffering its body, even if that body must be streamed later.
		g.loopDefinitions = program.code
	}
	if len(fn.Params) != 0 {
		g.copyParams(fn)
	}
	hasDefer, propagates := g.body.Exits()
	if hasDefer {
		g.destination = g.temp()
		g.emit(fn.Position(), "int %s;", g.destination)
	}
	if fn.Result != nil && (hasDefer || propagates) {
		g.returnValue = g.storage(fn.Position(), g.body.Resolve(fn.Result), "")
	}
	if sharedReturn {
		// Keep the return before the body. The initial jump skips just the
		// return, and exits jump backwards out of any match or local scope.
		g.emit(fn.Position(), "goto %s; %s: return %s; %s: ;",
			returnBodyLabel, sharedReturnLabel, g.returnValue, returnBodyLabel)
	}
	g.blockCode(fn.Body, "")
	if fn.Result != nil {
		// The checker has proved that control cannot reach this point.
		g.emit(fn.Body.Close, "__builtin_unreachable();")
	}
	g.emit(fn.Body.Close, "}")
	g.endLine()
	pass := g.bodyState
	g.bodyState = program
	return pass
}

func (g *generator) copyParams(fn *ast.Function) {
	if g.paramAccess == nil {
		g.paramAccess = make(map[lexer.Position]string)
	}
	if g.directParams(fn) {
		for i, p := range fn.Params {
			name := exportParam(i, p)
			g.emit(p.Position(), "(void)%s;", name)
			if pointerParam(p.Mode.Kind, g.body.Resolve(p.Type)) {
				name = "(*" + name + ")"
			}
			g.paramAccess[p.Name.Position] = name
		}
		if g.worldReturn(g.body.Resolve(fn.Result)) {
			g.worldResult = "chd_world_result"
			g.emit(fn.Position(), "(void)chd_world_result;")
		}
		return
	}
	if g.worldReturn(g.body.Resolve(fn.Result)) {
		g.worldResult = "chd_args->chd_world_result"
	}
	copied := false
	for _, p := range fn.Params {
		t, name := g.body.Resolve(p.Type), user(p.Name.Text)
		member := "chd_args->" + name
		// exhaustiveness: omit DistinctKind parameterKind
		switch t.Underlying().Kind() {
		case check.ResourceKind, check.BoolKind, check.ArrayKind, check.StructKind, check.UnionKind, check.OptionKind, check.ResultKind, check.HandleKind, check.LaneKind:
			if !pointerParam(p.Mode.Kind, t) {
				g.paramAccess[p.Name.Position] = member
				continue
			}
		case check.UnknownKind, check.IntegerKind, check.FloatKind, check.StringKind, check.SliceKind, check.ListKind, check.ArenaKind, check.PoolKind, check.SavesKind, check.MapKind:
		default:
			panic("unexpected parameter type")
		}
		g.emit(p.Position(), "%s const %s = %s;", g.paramType(p.Mode.Kind, t), name, member)
		if pointerParam(p.Mode.Kind, t) {
			g.paramAccess[p.Name.Position] = "(*" + name + ")"
		}
		g.emit(p.Position(), "(void)%s;", name)
		copied = true
	}
	if !copied {
		g.emit(fn.Position(), "(void)chd_args;")
	}
}

func (g *generator) temp() string {
	g.next++
	return "chdt_" + strconv.FormatInt(int64(g.next), 36)
}

func (g *generator) storage(at lexer.Position, t check.Type, init string) string {
	name := g.temp()
	typ := g.cType(t)
	fragment := append(g.fragment[:0], typ...)
	fragment = append(fragment, ' ')
	fragment = append(fragment, name...)
	if init != "" {
		fragment = append(fragment, " = "...)
		fragment = append(fragment, init...)
	}
	g.emitFragment(at, append(fragment, ';'))
	return name
}

func (g *generator) guard(cond, code string, at lexer.Position, message string) {
	g.emit(at, "if (%s) chd_stop(\"%s\", %d, %d, %s);", cond, code, g.stopLine(at), at.Column, cString(message))
}

func (g *generator) guardOverflow(cond string, at lexer.Position) {
	g.emit(at, "if (%s) chd_stop(\"R0101\", %d, %d, chd_ovf);", cond, g.stopLine(at), at.Column)
}

func (g *generator) blockCode(block *ast.Block, mark string) {
	depth := len(g.blocks)
	g.blocks = append(g.blocks, exitBlock{mark: mark})
	for _, stmt := range block.Stmts {
		at := stmt.Position()
		switch n := stmt.(type) {
		case *ast.Match:
			g.matchCode(n)
		case *ast.Binding:
			t, name := g.body.Binding(n), user(n.Name.Text)
			if t.IsManagedStruct() && n.Value != nil {
				literal, ok := check.Ungroup(n.Value).(*ast.StructLiteral)
				if !ok {
					panic("expected a struct literal initializer for a binding of a managed struct")
				}
				g.emit(at, "%s %s;", g.cType(t), name)
				g.structFields(literal, name)
				continue
			}
			var init string
			if n.Value != nil {
				init = " = " + g.expression(n.Value)
			}
			g.emit(at, "%s %s%s;", g.cType(t), name, init)
		case *ast.Assign:
			live := g.live
			place := g.access(n.Target, "mut")
			op := n.BinaryOp()
			t := g.body.Expression(n.Target).Type
			if n.Op.Kind != "=" && t.Kind() == check.LaneKind {
				g.laneCompound(op, t, place, n.Value)
				g.live = live
				continue
			}
			right := g.operand(n.Value, t.VectorWidth() == 0 && (n.Op.Kind == "=" || inlineBinaryLiteral(op.Kind)))
			if n.Op.Kind != "=" {
				rightType := g.body.Expression(n.Value).Type
				if width := t.VectorWidth(); width != 0 {
					// The snapshot is live only after the RHS is evaluated
					// and each component needs only its own old value.
					update := fmt.Sprintf("chd_vec_update%d", width)
					if g.loopSlice.Line != 0 {
						update = g.storage(n.Op.Position, t, "")
					} else {
						g.vectorUpdates[width] = g.cType(t)
					}
					if place.kind == check.ColumnElementPlace {
						g.transferColumnElement(n.Op.Position, place, update, columnRead)
					} else {
						g.emit(n.Op.Position, "%s", cLvalue(update).store(place.load()))
					}
					g.vectorComponents(op, t, update, update, right, true, rightType.VectorWidth() != 0)
					right = update
				} else {
					right = g.compoundCode(op, t, rightType, place, right)
				}
			}
			if place.kind == check.ColumnElementPlace {
				// The RHS is already materialized, including every field.
				g.transferColumnElement(at, place, right, columnWrite)
			} else {
				g.emit(at, "%s", place.copyFrom(cLvalue(right)))
			}
			g.live = live
		case *ast.CallStmt:
			var unused string
			if n.Try != nil {
				unused = g.propagate(n.Try)
			} else if n.Drop && !g.functionCall(n.Call) {
				unused = g.expression(n.Call)
			} else {
				g.callCode(n.Call, check.Type{})
			}
			if unused != "" {
				g.emit(at, "(void)%s;", unused)
			}
		case *ast.If:
			g.ifCode(n)
		case *ast.Parallel:
			g.parallelCode(n)
		case *ast.For:
			g.loopCode(n)
		case *ast.Defer:
			b := &g.blocks[depth]
			b.calls = append(b.calls, deferredCall{n.Call, g.temp()})
		case *ast.Jump:
			var value string
			if n.Value != nil {
				value = g.expression(n.Value)
			}
			g.leave(at, n.Keyword, value)
		case *ast.Arena:
			g.arenaCode(n)
		default:
			panic("unexpected statement syntax")
		}
	}
	g.leave(block.Close, "", "")
	g.finishBlock(block.Close)
}

func (g *generator) arenaCode(n *ast.Arena) {
	at := n.Position()
	g.emit(at, "{")
	capacity := g.expression(n.Capacity)
	mark := g.temp()
	g.emit(at, "chd_arena_mark %s;", mark)
	g.emit(at, "%s.chd_open = chd_open; %s.chd_top = chd_top;", mark, mark)
	g.emit(at, "chd_arena %s = chd_begin_arena(%s, %d, %d);", user(n.Name.Text), capacity, g.stopLine(at), at.Column)
	g.blockCode(n.Body, mark)
	g.emit(n.Body.Close, "}")
}

func (g *generator) functionCall(call *ast.Call) bool {
	decl := g.body.Call(call).Decl
	_, fn := decl.(*ast.Function)
	_, ext := decl.(*ast.Extern)
	return fn || ext
}

func (g *generator) ifCode(n *ast.If) {
	var end string
	if n.ElseIf != nil {
		end = g.temp()
	}
	for n.ElseIf != nil {
		cond := g.expression(n.Cond)
		g.emit(n.Position(), "if (%s) {", cond)
		g.blockCode(n.Then, "")
		g.emit(n.Then.Close, "goto %s;", end)
		g.emit(n.Then.Close, "}")
		n = n.ElseIf
	}
	cond := g.expression(n.Cond)
	if n.Is != nil {
		tag, _ := g.body.MatchArm(n.Then)
		g.emit(n.Position(), "if (%s.tag == %d) {", cond, tag)
		g.bindPayload(n.Then, n.Is.Binding, cond, g.body.Expression(n.Cond).Type)
	} else {
		g.emit(n.Position(), "if (%s) {", cond)
	}
	g.blockCode(n.Then, "")
	close := n.Then.Close
	if n.Else != nil {
		g.emit(close, "} else {")
		g.blockCode(n.Else, "")
		close = n.Else.Close
	}
	g.emit(close, "}")
	if end != "" {
		g.emit(close, "%s: ;", end)
	}
}

func (g *generator) loopCode(n *ast.For) {
	at := n.Position()
	if n.Start != nil {
		start, end := g.expression(n.Start), g.expression(n.End)
		counter := user(n.Counter.Text)
		t := g.body.Counter(n)
		header := fmt.Sprintf("for (%s %s = %s; %s < %s; ++%s) {", g.cType(t), counter, start, counter, end, counter)
		plan := g.body.ColumnLoop(n)
		if len(plan.Slices) != 0 && !g.singleLoops {
			g.columnRangeCode(n, t, plan, start, end, header)
			return
		}
		g.emit(at, "%s", header)
	} else {
		g.emit(at, "for (;;) {")
		if n.Cond != nil {
			g.emit(at, "if (!%s) break;", g.expression(n.Cond))
		}
	}
	g.loopBody(n)
}

type listHeader struct{ length, data string }

func (g *generator) listHeader(e ast.Expr) listHeader {
	if g.listHeaders == nil {
		return listHeader{}
	}
	if name, ok := check.Ungroup(e).(*ast.Name); ok {
		decl, _ := g.body.Name(name)
		return g.listHeaders[decl.Position]
	}
	return listHeader{}
}

func (g *generator) columnRangeCode(n *ast.For, t check.Type, plan check.ColumnLoop, start, end, header string) {
	at := n.Position()
	if len(plan.Lists) != 0 {
		g.listHeaders = make(map[lexer.Position]listHeader, len(plan.Lists))
		defer func() { g.listHeaders = nil }()
		for _, list := range plan.Lists {
			decl, _ := g.body.Name(list)
			base := g.nameAccess(list).load()
			elem := g.elementType(g.body.Expression(list).Type.Elem())
			h := listHeader{g.temp(), g.temp()}
			g.emit(at, "const int64_t %s = %s.len; %s *const %s = %s.p; (void)%s; (void)%s;", h.length, base, elem, h.data, base, h.length, h.data)
			g.listHeaders[decl.Position] = h
		}
	}
	g.emit(at, "if (")
	cast := "int64_t"
	if t.Unsigned() {
		cast = "uint64_t"
	} else {
		g.emit(at, "%s >= 0 &&", start)
	}
	for i, slice := range plan.Slices {
		if i != 0 {
			g.emit(at, "&&")
		}
		g.emit(at, "(%s)%s <= (%s)%s.len", cast, end, cast, g.nameAccess(slice).load())
	}
	// Each loop is one substatement, keeping the C brace depth within 14.5.
	g.emit(at, ")")
	if plan.Function != nil {
		g.callLoopFunction(n, t, plan, start, end)
	} else {
		g.emit(at, "%s", header)
		g.uncheckedIndices = plan.Indices
		calls, userCalls := g.calls, g.userCalls
		g.loopBody(n)
		// Both copies use the same source call count to select parameter slots.
		g.calls, g.userCalls = calls, userCalls
		g.uncheckedIndices = nil
	}
	g.emit(n.Body.Close, "else")
	g.emit(at, "%s", header)
	g.loopBody(n)
}

func (g *generator) loopBody(n *ast.For) {
	oldDepth := g.loopDepth
	g.loopDepth = len(g.blocks)
	g.blockCode(n.Body, "")
	g.loopDepth = oldDepth
	g.emit(n.Body.Close, "}")
}
