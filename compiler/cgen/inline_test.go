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

// Rule 11.8 limits the total tokens contributed by small callees.
func TestInlineGraphCallerTokens(t *testing.T) {
	for _, tc := range []struct {
		name                                string
		baseTokens, basePlaces, otherPlaces int
		candidateTokens, candidatePlaces    int
		large                               bool
		want                                []string
	}{
		{"4000-one-place", 85, 47, 0, 5, 1, false, []string{"base", "candidate"}},
		{"4001-one-place", 85, 47, 0, 6, 1, false, []string{"base"}},
		{"4000-two-places", 85, 46, 0, 45, 2, false, []string{"base", "candidate"}},
		{"4001-two-places", 89, 43, 0, 87, 2, false, []string{"base"}},
		{"4000-three-places", 80, 47, 0, 80, 3, false, []string{"base", "candidate"}},
		{"4001-three-places", 85, 44, 0, 87, 3, false, []string{"base"}},
		{"4001-split-places", 85, 47, 1, 6, 1, false, []string{"base"}},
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
	t.Run("large-after-full-caller", func(t *testing.T) {
		graph := make(inlineGraph)
		graph.add("base", 100, 256, 0, nil)
		graph.add("zbig", 101, 256, 0, nil)
		calls := append(distinctInlineCalls("base", 40), distinctInlineCalls("zbig", 1)...)
		graph.add(mainSymbol, 6, 1024, 0, calls)
		requireInlineMarks(t, graph, "base", "zbig")
	})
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
		{"small-once-at-limit", 100, 1024, 1, []string{"leaf"}},
		{"small-once-over-limit", 100, 1025, 1, nil},
		{"small-twice-at-limit", 100, 512, 2, []string{"leaf"}},
		{"small-twice-over-limit", 100, 513, 2, nil},
		{"large-at-limit", 101, 768, 1, []string{"leaf"}},
		{"large-over-limit", 101, 769, 1, nil},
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
			// Base adds 256, taking this caller to leaf's 512-byte bound.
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
		graph.add("leaf", 40, 769, 0, nil)
		graph.add(mainSymbol, 6, 256, 0, append(distinctInlineCalls("base", 2), distinctInlineCalls("leaf", 1)...))
		requireInlineMarks(t, graph, "base", "leaf")
	})
	for _, tc := range []struct {
		name string
		over int64
	}{
		{"at-limit", 0},
		{"over-limit", 1},
	} {
		t.Run("two-callers/"+tc.name, func(t *testing.T) {
			graph := make(inlineGraph)
			graph.add("leaf", 6, 512+tc.over, 0, nil)
			graph.add("other", 6, 256, 0, distinctInlineCalls("leaf", 1))
			graph.add(mainSymbol, 6, 256, 0, distinctInlineCalls("leaf", 1))
			var want []string
			if tc.over == 0 {
				want = []string{"leaf"}
			}
			requireInlineMarks(t, graph, want...)
		})
		t.Run("expanded-large/"+tc.name, func(t *testing.T) {
			graph := make(inlineGraph)
			// The leaf adds 257; mid grows to 101 tokens and needs 768.
			graph.add("leaf", 6, 513+tc.over, 0, nil)
			graph.add("mid", 95, 511, 0, distinctInlineCalls("leaf", 1))
			graph.add(mainSymbol, 6, 256, 0, distinctInlineCalls("mid", 1))
			want := []string{"leaf", "mid"}
			if tc.over != 0 {
				want = want[:1]
			}
			requireInlineMarks(t, graph, want...)
		})
		t.Run("once-before-twice/"+tc.name, func(t *testing.T) {
			graph := make(inlineGraph)
			graph.add("first", 6, 511+tc.over, 0, nil)
			graph.add("leaf", 6, 257, 0, nil)
			calls := append(distinctInlineCalls("first", 1), distinctInlineCalls("leaf", 2)...)
			graph.add(mainSymbol, 6, 256, 0, calls)
			want := []string{"first", "leaf"}
			if tc.over != 0 {
				want = want[:1]
			}
			requireInlineMarks(t, graph, want...)
		})
		t.Run("doubled-source/"+tc.name, func(t *testing.T) {
			graph := make(inlineGraph)
			graph.add("leaf", 6, 512+tc.over, 0, nil)
			calls := distinctInlineCalls("leaf", 2)
			calls[1].source = calls[0].source
			graph.add(mainSymbol, 6, 256, 0, calls)
			requireInlineMarks(t, graph)
		})
	}
}

// Equal-cost callers stop absorbing whole frames once the expanded callee is
// large. All chain lengths beyond that point have the same set of marks.
func TestInlineGraphChainNeed(t *testing.T) {
	// Leaf through k have 6 to 96 tokens and add zero. l through n add
	// 256, 512 and 768 respectively. Adding o would bring its caller to 1280.
	want := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m", "n"}
	for _, tc := range []struct {
		name   string
		length int
	}{
		{"at-limit", 14},
		{"over-limit", 15},
		{"longer", 26},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := make(inlineGraph)
			graph.add("a", 6, 256, 0, nil)
			for name := byte('b'); name < 'a'+byte(tc.length); name++ {
				graph.add(string(name), 9, 256, 0, distinctInlineCalls(string(name-1), 1))
			}
			graph.add(mainSymbol, 6, 256, 0, distinctInlineCalls(string('a'+byte(tc.length)-1), 1))
			requireInlineMarks(t, graph, want...)
		})
	}
}
