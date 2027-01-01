package cgen

import (
	"maps"
	"math"
	"slices"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/ast"
)

func distinctInlineCalls(symbol string, places int) []inlineCall {
	calls := make([]inlineCall, places)
	for i := range calls {
		calls[i] = inlineCall{symbol: symbol, source: new(ast.Call)}
	}
	return calls
}

func requireInlineMarks(t *testing.T, graph inlineGraph, want ...string) {
	t.Helper()
	marked := make(map[string]bool)
	graph.mark(marked)
	if got := slices.Sorted(maps.Keys(marked)); !slices.Equal(got, want) {
		t.Fatalf("marked %v, want %v", got, want)
	}
}

// Rule 11.8 counts expanded declaration tokens for the small-function limit.
func TestInlineGraphSmall(t *testing.T) {
	for _, tc := range []struct {
		name           string
		tokens, places int
		want           []string
	}{
		{"unused", 100, 0, nil},
		{"one-large", 101, 1, []string{"leaf"}},
		{"two-small", 100, 2, []string{"leaf"}},
		{"two-large", 101, 2, nil},
		{"three-small", 100, 3, []string{"leaf"}},
		{"three-large", 101, 3, nil},
		{"many-small", 100, 40, []string{"leaf"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := make(inlineGraph)
			graph.add("leaf", tc.tokens, 256, 0, nil)
			graph.add(mainSymbol, 6, 1024, 0, distinctInlineCalls("leaf", tc.places))
			requireInlineMarks(t, graph, tc.want...)
		})
	}
	for _, tc := range []struct {
		name                          string
		leafTokens, midTokens, places int
		want                          []string
	}{
		{"expanded-100", 40, 20, 2, []string{"leaf", "mid"}},
		{"expanded-101", 40, 21, 2, []string{"leaf"}},
		{"expanded-with-large-callee", 101, 6, 1, []string{"leaf"}},
		{"expanded-with-large-declaration", 100, math.MaxInt, 1, []string{"leaf"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := make(inlineGraph)
			graph.add("leaf", tc.leafTokens, 256, 0, nil)
			graph.add("mid", tc.midTokens, 256, 0, distinctInlineCalls("leaf", tc.places))
			graph.add(mainSymbol, 6, 1024, 0, distinctInlineCalls("mid", 2))
			requireInlineMarks(t, graph, tc.want...)
		})
	}
}

// Rule 11.8 rejects any repeated source call, even across C definitions.
func TestInlineGraphRepeatedSource(t *testing.T) {
	a, b := new(ast.Call), new(ast.Call)
	for _, tc := range []struct {
		name    string
		sources []*ast.Call
		split   bool
	}{
		{"bb", []*ast.Call{b, b}, false},
		{"abb", []*ast.Call{a, b, b}, false},
		{"bab", []*ast.Call{b, a, b}, false},
		{"bba", []*ast.Call{b, b, a}, false},
		{"generic-uses", []*ast.Call{b, b}, true},
		{"generic-uses-with-another-call", []*ast.Call{b, a, b}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := make(inlineGraph)
			graph.add("leaf", 6, 256, 0, nil)
			var calls []inlineCall
			for _, source := range tc.sources {
				calls = append(calls, inlineCall{symbol: "leaf", source: source})
			}
			if tc.split {
				graph.add("generic", 6, 256, 0, calls[:1])
				calls = calls[1:]
			}
			graph.add(mainSymbol, 6, 256, 0, calls)
			requireInlineMarks(t, graph)
		})
	}
}

// Rule 11.8 limits only the small callees' tokens and only for a callee
// with more than two places across the compilation.
func TestInlineGraphCallerTokens(t *testing.T) {
	for _, tc := range []struct {
		name                                string
		baseTokens, basePlaces, otherPlaces int
		candidateTokens, candidatePlaces    int
		large                               bool
		want                                []string
	}{
		{"4000", 50, 2, 0, 100, 39, false, []string{"base", "candidate"}},
		{"4001", 70, 2, 0, 99, 39, false, []string{"base"}},
		{"4001-two-places", 85, 47, 1, 6, 1, false, []string{"base", "candidate"}},
		{"4001-three-places", 85, 47, 2, 6, 1, false, []string{"base"}},
		{"full-second-caller", 85, 47, 1, 6, 2, false, []string{"base"}},
		{"exclude-large", 50, 2, 0, 100, 39, true, []string{"base", "big", "candidate"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := make(inlineGraph)
			graph.add("base", tc.baseTokens, 256, 0, nil)
			graph.add("candidate", tc.candidateTokens, 256, 0, nil)
			calls := append(distinctInlineCalls("base", tc.basePlaces), distinctInlineCalls("candidate", tc.candidatePlaces)...)
			if tc.large {
				graph.add("big", 101, 256, 0, nil)
				calls = append(calls, distinctInlineCalls("big", 1)...)
			}
			if tc.otherPlaces != 0 {
				graph.add("other", 6, 1024, 0, distinctInlineCalls("candidate", tc.otherPlaces))
			}
			graph.add(mainSymbol, math.MaxInt, 1024, 0, calls)
			requireInlineMarks(t, graph, tc.want...)
		})
	}
	for _, tc := range []struct {
		name       string
		baseTokens int
		want       []string
	}{
		{"expanded-4000", 40, []string{"base", "leaf", "mid"}},
		{"expanded-4001", 41, []string{"base", "leaf"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := make(inlineGraph)
			graph.add("base", tc.baseTokens, 256, 0, nil)
			graph.add("leaf", 40, 256, 0, nil)
			graph.add("mid", 59, 256, 0, distinctInlineCalls("leaf", 1))
			// Each of the 40 calls to mid adds 59 + 40 tokens.
			calls := append(distinctInlineCalls("base", 1), distinctInlineCalls("mid", 40)...)
			graph.add(mainSymbol, 6, 1024, 0, calls)
			requireInlineMarks(t, graph, tc.want...)
		})
	}
	t.Run("multiplication-cannot-overflow", func(t *testing.T) {
		graph := make(inlineGraph)
		graph.add("leaf", 100, 256, 0, nil)
		graph.add(mainSymbol, 6, 256, 0, distinctInlineCalls("leaf", 3))
		graph["leaf"].places = math.MaxInt
		graph["leaf"].callers[0].places = math.MaxInt
		requireInlineMarks(t, graph)
	})
}

// Rule 11.8 charges need once per distinct callee and discounts small ones.
func TestInlineGraphNeed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tokens int
		cost   int64
		places int
		want   []string
	}{
		{"small-at-limit", 100, 512, 3, []string{"leaf"}},
		{"small-over-limit", 100, 513, 3, nil},
		{"large-at-limit", 101, 256, 1, []string{"leaf"}},
		{"large-over-limit", 101, 257, 1, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := make(inlineGraph)
			graph.add("leaf", tc.tokens, tc.cost, 0, nil)
			graph.add(mainSymbol, 6, 256, 0, distinctInlineCalls("leaf", tc.places))
			requireInlineMarks(t, graph, tc.want...)
		})
	}
	for _, tight := range []string{"first", "second"} {
		t.Run("full-"+tight+"-caller", func(t *testing.T) {
			graph := make(inlineGraph)
			graph.add("base", 100, 512, 0, nil)
			graph.add("leaf", 100, 257, 0, nil)
			for _, caller := range []string{"first", "second"} {
				calls := distinctInlineCalls("leaf", 1)
				if caller == tight {
					calls = append(calls, distinctInlineCalls("base", 1)...)
				}
				graph.add(caller, 6, 256, 0, calls)
			}
			requireInlineMarks(t, graph, "base")
		})
	}
	t.Run("charge-once-to-the-next-callee", func(t *testing.T) {
		graph := make(inlineGraph)
		graph.add("base", 40, 511, 0, nil)
		graph.add("leaf", 40, 257, 0, nil)
		graph.add(mainSymbol, 6, 256, 0, append(distinctInlineCalls("base", 2), distinctInlineCalls("leaf", 1)...))
		requireInlineMarks(t, graph, "base", "leaf")
	})
}
