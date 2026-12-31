package check

import (
	"strings"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/internal/builtin"
)

func (c *checker) match(n *ast.Match, one bool) {
	e := c.expr(n.Value, nil)
	t := unknown
	if e.known() {
		if one && e.typ.kind != optionKind {
			help := "Only an `Option` can be asked with `is`."
			if e.typ.kind == resultKind || e.typ.kind == unionKind {
				help = "Write `match`, with an arm for each case."
			}
			c.error(anchor(n.Value), "E4040", "is requires an Option", help)
		} else if e.typ.kind == unionKind || e.typ.kind == optionKind || e.typ.kind == resultKind {
			t = e.typ
			c.checkCopy(n.Value, e, nil)
		} else {
			c.error(anchor(n.Value), "E4023", "match requires a union, Option or Result", "")
		}
	}

	// Charge the match once, before its arms. Even without payload types
	// the declaration still determines case names, arity and coverage.
	knownPayloads := t.generic == nil || c.lookInto(t, n.Position())
	// Work proportional to the written arms even for many incomplete
	// matches on the same large union. Expand only the reported help.
	seen := make(map[string]bool, len(n.Arms))
	coverage := t != unknown
	for i := range n.Arms {
		arm := &n.Arms[i]
		payload := unknown
		tag := 0
		var qualified *ast.Union
		validName := true
		if name := arm.Union; name.Qualifier != "" && (!one || t != unknown) {
			validName = c.available(name, unionName)
			if validName {
				qualified, validName = c.lookup(name).(*ast.Union)
				if !validName {
					c.wrongName(name, unionName)
				}
			}
		}
		if !validName {
			coverage = false
		} else if t != unknown {
			var valid bool
			payload, tag, valid = c.pattern(t, arm.Pattern, qualified, knownPayloads)
			if !valid {
				coverage = false
			} else {
				if seen[arm.Case.Text] {
					c.error(arm.Position(), "E4025", "duplicate arm for "+arm.Case.Text, "")
				}
				seen[arm.Case.Text] = true
				if one && tag == 0 {
					c.loss(t, arm.Case.Position, true, false)
				}
				if (payload != nil) != (arm.Binding.Text != "") {
					if t.kind == resultKind && tag == 0 {
						c.okShape(arm.Case.Position, t)
					} else {
						c.argumentCountError(arm.Case.Position, boolNumber(payload != nil), boolNumber(arm.Binding.Text != ""), "")
					}
					payload = unknown
				}
			}
		}
		mark := len(c.localNames)
		if arm.Binding.Text != "" {
			c.declareLocal(&arm.Binding, payload, nil)
		}
		c.function.body.arms[arm.Body] = matchArm{name: &arm.Binding, tag: tag, payload: payload}
		c.block(arm.Body)
		c.leaveScope(mark)
	}
	count := 2
	if t.kind == unionKind {
		count = len(t.cases)
	}
	if !one && coverage && len(seen) < count {
		c.errorWithLazyHelp(n.Position(), "E4026", "missing match arms", func() string {
			return c.missingCases(t, seen)
		})
	}
}

// A nil payload denotes a recognized case without a payload.
func (c *checker) pattern(t *checkedType, p ast.Pattern, qualified *ast.Union, knownPayloads bool) (*checkedType, int, bool) {
	name := p.Case.Text
	help := ""
	// exhaustiveness: omit unknownKind boolKind integerKind floatKind structKind arrayKind stringKind sliceKind listKind arenaKind distinctKind poolKind savesKind mapKind handleKind resourceKind parameterKind laneKind
	switch t.kind {
	case unionKind:
		if name == "" {
			break // A qualified union name alone does not specify a case.
		}
		tag, ok := t.caseByName[name]
		if qualified == t.union || qualified == nil && p.Union.Text == t.union.Name.Text && p.Union.File == t.union.Name.File {
			if !ok {
				c.error(p.Case.Position, "E4005", "unknown case "+name, "")
				return unknown, 0, false
			}
			if !knownPayloads && t.cases[tag].Payload != nil {
				return unknown, tag, true
			}
			return c.payloadType(t, tag), tag, true
		}
		if p.Union.Text != "" {
			break
		}
		if !ok {
			help = "Begin the pattern with the union name `" + t.declaredName + "` followed by a dot."
			break
		}
		pattern := t.declaredName + "." + name
		if t.cases[tag].Payload != nil {
			binding := p.Binding.Text
			if binding == "" {
				binding = "value"
			}
			pattern += "(" + binding + ")"
		}
		help = "Write the case as its value is written: `" + pattern + " {`."
	case optionKind, resultKind:
		if p.Union.Text == "" {
			option := t.kind == optionKind
			payloads := [2]*checkedType{t.elem, t.errType}
			if option {
				payloads = [2]*checkedType{nil, t.elem}
			}
			for tag, caseName := range builtin.CaseNames(option) {
				if name == caseName {
					return payloads[tag], tag, true
				}
			}
		}
	default:
		panic("unexpected match type")
	}
	c.error(p.Position(), "E4024", "pattern does not belong to the matched type", help)
	return unknown, 0, false
}

func (c *checker) missingCases(t *checkedType, seen map[string]bool) string {
	var missing []string
	add := func(name string) {
		if c.testCounts.helpSteps != nil {
			(*c.testCounts.helpSteps)++
		}
		if !seen[name] {
			missing = append(missing, "`"+name+"`")
		}
	}
	if t.kind == unionKind {
		for _, item := range t.cases {
			add(item.Name.Text)
		}
	} else {
		for _, name := range builtin.CaseNames(t.kind == optionKind) {
			add(name)
		}
	}
	return "Write an arm for each missing case: " + strings.Join(missing, ", ") + "."
}
