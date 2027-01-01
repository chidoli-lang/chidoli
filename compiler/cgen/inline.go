package cgen

import (
	"bufio"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/check"
)

// Rule 11.8, item 3.
const (
	inlineMaxTokens       = 100
	inlineMaxCallerTokens = 4000
	inlineSingleCallBound = 4
	inlineMultiCallBound  = 2
)

type inlineGraph map[string]*inlineFunction

type inlineFunction struct {
	blocked           bool
	name              string
	cost, need        int64
	parts             int64
	tokens            int
	places            int
	sources           map[*ast.Call]struct{}
	repeated          bool
	smallCalleeTokens int
	unmarked          int // Distinct callees that have yet to earn the mark.
	callers           []inlineCaller
}

type inlineCaller struct {
	fn     *inlineFunction
	places int
}

type inlineCall struct {
	symbol string
	source *ast.Call
}

func (graph inlineGraph) function(name string) *inlineFunction {
	fn := graph[name]
	if fn == nil {
		fn = &inlineFunction{name: name}
		graph[name] = fn
	}
	return fn
}

func (graph inlineGraph) add(name string, tokens int, cost, parts int64, calls []inlineCall) {
	fn := graph.function(name)
	fn.parts = parts
	fn.cost, fn.need, fn.tokens = cost, cost, min(tokens, inlineMaxTokens+1)
	for _, call := range calls {
		callee := graph.function(call.symbol)
		if !callee.repeated {
			if callee.sources == nil {
				callee.sources = make(map[*ast.Call]struct{})
			}
			if _, seen := callee.sources[call.source]; seen {
				callee.repeated = true
				callee.sources = nil
			} else {
				callee.sources[call.source] = struct{}{}
			}
		}
		callee.places++
		n := len(callee.callers)
		if n != 0 && callee.callers[n-1].fn == fn {
			callee.callers[n-1].places++
		} else {
			callee.callers = append(callee.callers, inlineCaller{fn: fn, places: 1})
			fn.unmarked++
		}
	}
}

func (graph inlineGraph) mark(marked map[string]bool) {
	// Start with leaves in symbol order. Marking a function makes its
	// callers eligible in emission order as their last unmarked callee clears.
	var ready []*inlineFunction
	for _, name := range slices.Sorted(maps.Keys(graph)) {
		fn := graph[name]
		if fn.unmarked == 0 && fn.places != 0 {
			ready = append(ready, fn)
		}
	}
	for i := 0; i < len(ready); i++ {
		fn := ready[i]
		small := fn.tokens <= inlineMaxTokens
		// Marking both copies of one call in a doubled loop slowed particles_columns.
		if fn.blocked || fn.name == mainSymbol || (fn.places > 1 && (fn.repeated || !small)) {
			continue
		}
		addedNeed := fn.need
		if small {
			addedNeed -= check.FixedFrameCost
		}
		bound := int64(inlineMultiCallBound)
		if fn.places == 1 {
			bound = inlineSingleCallBound
		}
		if slices.ContainsFunc(fn.callers, func(caller inlineCaller) bool {
			g := caller.fn
			return g.need+addedNeed > bound*g.cost ||
				(fn.places > 2 && g.smallCalleeTokens+caller.addedTokens(fn.tokens) > inlineMaxCallerTokens) ||
				g.parts+int64(caller.places)*fn.parts > maxInlineParts
		}) {
			continue
		}
		marked[fn.name] = true
		for _, caller := range fn.callers {
			g := caller.fn
			// Frame storage can be reused across sites.
			g.need += addedNeed
			g.parts += int64(caller.places) * fn.parts
			addedTokens := caller.addedTokens(fn.tokens)
			g.tokens = min(g.tokens+addedTokens, inlineMaxTokens+1)
			if small {
				g.smallCalleeTokens = min(g.smallCalleeTokens+addedTokens, inlineMaxCallerTokens+1)
			}
			g.unmarked--
			if g.unmarked == 0 && g.places != 0 {
				ready = append(ready, g)
			}
		}
	}
}

func (caller inlineCaller) addedTokens(tokens int) int {
	// Bound the product before adding it to either saturated total.
	return min(caller.places, inlineMaxCallerTokens+1) * tokens
}

// WriteInline copies generated C with the selected functions marked for inlining.
func WriteInline(in io.Reader, out io.Writer, functions map[string]bool) error {
	return rewriteC(in, out, "", func(line string) string {
		name, tail := functionHeader(line)
		if !functions[name] {
			return line
		}
		prefix := "static "
		if strings.HasPrefix(name, "chd_bytes_") {
			prefix = functionPrefix
		}
		if strings.HasSuffix(tail, ") {\n") {
			return prefix + "__attribute__((always_inline)) inline " + tail
		}
		if strings.HasSuffix(tail, ");\n") {
			return prefix + tail
		}
		return line
	})
}

// WriteStackRetry copies generated C with inlining disabled for Chidoli
// functions and optimization disabled for the marked functions.
// Missing reports an absent definition after a successful rewrite.
func WriteStackRetry(in io.Reader, out io.Writer, frames StackFrames, marked map[string]bool) (missing bool, err error) {
	preamble := ""
	if len(marked) != 0 {
		// Clang also defines __GNUC__.
		preamble = `#if defined(__clang__)
#define CHD_STACK_UNOPTIMIZED __attribute__((optnone))
#elif defined(__GNUC__)
#define CHD_STACK_UNOPTIMIZED __attribute__((optimize("O0")))
#else
#define CHD_STACK_UNOPTIMIZED
#endif
`
	}
	seen := make(map[string]bool)
	err = rewriteC(in, out, preamble, func(line string) string {
		name, definition := stackRetryDefinition(line)
		frame := frames.Symbols[name]
		if frame.Kind == FrameAttempt {
			if marked[frame.Owner] {
				return "CHD_STACK_UNOPTIMIZED " + definition
			}
			return line
		}
		if frame.Kind != FrameUser {
			return line
		}
		seen[name] = true
		if marked[name] {
			return "CHD_STACK_UNOPTIMIZED " + definition
		}
		return definition
	})
	if err != nil {
		return false, err
	}
	for name, frame := range frames.Symbols {
		if frame.Kind == FrameUser && !seen[name] {
			return true, nil
		}
	}
	return false, nil
}

// stackRetryDefinition returns the symbol and non-inline form of a definition.
func stackRetryDefinition(line string) (string, string) {
	name, tail := functionHeader(line)
	if !strings.HasSuffix(tail, ") {\n") {
		return "", line
	}
	return name, noinlinePrefix + tail
}

// functionHeader finds the symbol and strips attributes from a generated header.
func functionHeader(line string) (name, tail string) {
	tail, ok := strings.CutPrefix(line, functionPrefix)
	if !ok {
		return "", ""
	}
	tail = strings.TrimPrefix(tail, noinlineAttribute)
	head, _, ok := strings.Cut(tail, "(")
	if !ok {
		return "", ""
	}
	return head[strings.LastIndexByte(head, ' ')+1:], tail
}

// rewriteC copies the C from in, after preamble, with each line changed by rewrite.
func rewriteC(in io.Reader, out io.Writer, preamble string, rewrite func(line string) string) error {
	reader, writer := bufio.NewReader(in), bufio.NewWriter(out)
	if _, err := writer.WriteString(preamble); err != nil {
		return err
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		if _, err := writer.WriteString(rewrite(line)); err != nil {
			return err
		}
		if err == io.EOF {
			return writer.Flush()
		}
	}
}
