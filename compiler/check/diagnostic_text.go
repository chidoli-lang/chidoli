package check

import (
	"fmt"
	"iter"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/internal/builtin"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

const diagnosticTypeLimit = 120 // Bytes, including the ellipsis.

var typeConstructors = map[typeKind]string{
	arenaKind: "Arena", stringKind: "str", listKind: "List", poolKind: "Pool",
	savesKind: "Saves", mapKind: "Map", handleKind: "Handle", optionKind: "Option", resultKind: "Result",
}

func typeText(t *checkedType) string {
	return inferenceTypeText(t, nil)
}

func inferenceTypeText(t *checkedType, settled []*checkedType) string {
	const capacity = diagnosticTypeLimit + 1
	var out strings.Builder
	write := func(text string) {
		out.WriteString(text[:min(len(text), capacity-out.Len())])
	}
	var render func(*checkedType, []*checkedType) bool
	render = func(t *checkedType, bindings []*checkedType) bool {
		if t == nil || t == unknown || t.array() && t.length < 0 {
			return false
		}
		if out.Len() == capacity {
			return true
		}
		if bindings != nil && t.kind == parameterKind {
			if bound := bindings[t.parameter]; bound != nil {
				return render(bound, nil)
			}
			write("?")
		}
		if t.columns {
			write("soa ")
		}
		if t.array() {
			write("[" + strconv.FormatInt(t.length, 10) + "]")
			return render(t.elem, bindings)
		}
		if t.kind == sliceKind {
			write("[]")
			return render(t.elem, bindings)
		}
		name := t.declaredName
		if t.vector() {
			name = t.record.Name.Text
		}
		if name == "" {
			name = typeConstructors[t.kind]
		}
		write(name)
		if count := t.argumentCount(); count != 0 {
			write("[")
			for i := 0; i < count && out.Len() < capacity; i++ {
				if i != 0 {
					write(", ")
				}
				if !render(t.argument(i), bindings) {
					return false
				}
			}
			write("]")
		}
		return name != ""
	}
	if !render(t, settled) {
		return ""
	}
	text := out.String()
	const ellipsis = "..."
	if len(text) > diagnosticTypeLimit {
		return text[:diagnosticTypeLimit-len(ellipsis)] + ellipsis
	}
	return text
}

func (c *checker) typeError(at lexer.Position, needed string, found *checkedType, help string) {
	c.typeDiagnostic(at, needed, typeText(found), help)
}

func (c *checker) typeMismatch(at lexer.Position, needed, found *checkedType, help string) {
	c.typeDiagnostic(at, typeText(needed), typeText(found), help)
}

func (c *checker) contextTypeError(at lexer.Position, want *checkedType, actual string) {
	c.typeDiagnostic(at, typeText(want), actual, "")
}

func (c *checker) typeDiagnostic(at lexer.Position, needed, found, help string) {
	if needed == "" {
		needed = "a matching type"
	}
	message := "expected " + needed
	if found != "" {
		message += ", found " + found
	}
	c.error(at, "E4001", message, help)
}

func (c *checker) argumentCountError(at lexer.Position, needed, given int, detail string) {
	count := func(n int) string {
		if n == 1 {
			return "1 argument"
		}
		return strconv.Itoa(n) + " arguments"
	}
	c.error(at, "E4007", "expected "+count(needed)+", got "+count(given)+detail, "")
}

// Allow one edit per four characters, between one and three edits for
// names of three or more characters. Two-letter names only allow a swap.
func (c *checker) nearNameHelp(name ast.Reference, candidates iter.Seq[string]) string {
	best, choice := len(name.Text)+1, ""
	for candidate := range candidates {
		if c.testCounts.helpSteps != nil {
			(*c.testCounts.helpSteps)++
		}
		shorter, longer := min(len(name.Text), len(candidate)), max(len(name.Text), len(candidate))
		limit := min(3, max(1, shorter/4))
		if candidate == name.Text || longer-shorter > limit || longer < 2 {
			continue
		}
		if longer == 2 && (shorter < 2 || name.Text[0] != candidate[1] || name.Text[1] != candidate[0]) {
			continue
		}
		distance := nameDistance(name.Text, candidate, limit)
		if distance > limit || distance > best {
			continue
		}
		if distance == best {
			choice = ""
		} else {
			best, choice = distance, candidate
		}
	}
	if choice == "" {
		return ""
	}
	name.Text = choice
	return "Did you mean `" + name.Spelling() + "`?"
}

func nameDistance(a, b string, limit int) int {
	// Identifiers are ASCII and at most 255 bytes. Keep three rows for swaps.
	var rows [3][256]int
	for j := 0; j <= len(b); j++ {
		rows[0][j] = j
	}
	for i := 1; i <= len(a); i++ {
		row, prev := &rows[i%3], &rows[(i-1)%3]
		row[0] = i
		lo, hi := max(1, i-limit), min(len(b), i+limit)
		if lo > 1 {
			row[lo-1] = limit + 1
		}
		for j := lo; j <= hi; j++ {
			cost := 0
			if a[i-1] != b[j-1] {
				cost = 1
			}
			row[j] = min(prev[j]+1, row[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				row[j] = min(row[j], rows[(i-2)%3][j-2]+1)
			}
		}
		if hi < len(b) {
			row[hi+1] = limit + 1
		}
	}
	return rows[len(a)%3][len(b)]
}

type nameRole int

const (
	valueName nameRole = iota
	callName
	attemptedName
	typeName
	appliedName
	primitiveName
	structName
	unionName
)

func (c *checker) candidateNames(name ast.Reference, role nameRole, arity []int, current ast.Decl, locals map[string]*local) iter.Seq[string] {
	return func(yield func(string) bool) {
		file := name.File
		if name.Qualifier != "" {
			target, ok := c.importTarget(name)
			if !ok {
				return
			}
			file = target.File
		} else {
			for candidate := range c.unqualifiedCandidates(role, arity, current, locals) {
				if !yield(candidate) {
					return
				}
			}
		}
		for key, decl := range c.names {
			if key.file != file || c.doubtful[key] {
				continue
			}
			if name.Qualifier != "" {
				if !c.syntax.Public[decl] {
					continue
				}
			}
			if _, binding := decl.(*ast.Binding); binding && (decl == current ||
				c.cyclic[decl] || slices.Contains(c.preparation.dependencies[decl], current)) {
				continue
			}
			g := c.generics[decl]
			if role == appliedName {
				if g != nil && g.fn == nil && len(g.params) == arity[0] && !yield(key.name) {
					return
				}
				continue
			}
			if role == typeName && g != nil {
				continue
			}
			if nameRoleMatches(decl, role) && !yield(key.name) {
				return
			}
		}
	}
}

func (c *checker) unqualifiedCandidates(role nameRole, arity []int, current ast.Decl, locals map[string]*local) iter.Seq[string] {
	return func(yield func(string) bool) {
		switch role {
		case valueName:
			maps.Keys(locals)(yield)
		case structName:
			for candidate, t := range namedBuiltinTypes {
				if t.record != nil && !yield(candidate) {
					return
				}
			}
		case appliedName:
			for candidate, t := range builtin.Types {
				if t.Arity > 0 && t.AcceptsArity(arity[0]) && !yield(candidate) {
					return
				}
			}
		case typeName, primitiveName, callName:
			for candidate := range primitives {
				if !yield(candidate) {
					return
				}
			}
			if role == callName {
				builtin.Names()(yield)
			} else if role == typeName {
				for candidate := range namedBuiltinTypes {
					if !yield(candidate) {
						return
					}
				}
				if g := c.generics[current]; g != nil {
					maps.Keys(g.names)(yield)
				}
			}
		}
	}
}

func nameRoleMatches(decl ast.Decl, role nameRole) bool {
	switch decl.(type) {
	case *ast.Binding:
		return role == valueName
	case *ast.Function:
		return role == callName || role == attemptedName
	case *ast.Extern:
		return role == callName
	case *ast.Distinct:
		return role == typeName || role == callName
	case *ast.Resource:
		return role == typeName
	case *ast.Struct:
		return role == typeName || role == structName
	case *ast.Union:
		return role == typeName || role == unionName
	case *ast.Import, *ast.Export:
		return false
	default:
		panic("unexpected declaration kind")
	}
}

func (c *checker) unknownField(name lexer.Token, t *checkedType, help string) {
	if help == "" {
		c.errorWithLazyHelp(name.Position, "E4005", "unknown field "+name.Text, func() string {
			return c.nearNameHelp(ast.Reference{Text: name.Text}, maps.Keys(c.fieldIndex[t.record]))
		})
		return
	}
	c.error(name.Position, "E4005", "unknown field "+name.Text, help)
}

func (c *checker) allocationHelp(n *ast.Call, kind typeKind, elem *checkedType) string {
	binding := c.stmt.initializer
	if literal := c.stmt.inferredStruct; literal != nil {
		for i, field := range literal.Fields {
			if ungroup(field.Value) == n {
				record := c.lookup(literal.Name).(*ast.Struct)
				declared := c.types[c.fields[record][i].Type]
				if declared.kind != listKind && declared.kind != sliceKind && declared.kind != poolKind {
					return ""
				}
				variable, keyword := "t", "var"
				if binding != nil && ungroup(binding.Value) == literal {
					variable, keyword = binding.Name.Text, string(binding.Keyword)
				}
				name := literal.Name.Spelling()
				return fmt.Sprintf("Write the type: `%s %s: %s[...] = %s{...}`.", keyword, variable, name, name)
			}
		}
	}
	variable, keyword := "x", "var"
	if binding != nil && ungroup(binding.Value) == n {
		variable, keyword = binding.Name.Text, string(binding.Keyword)
	}
	return fmt.Sprintf("Write the type: `%s %s: %s = %s(...)`.", keyword, variable, allocationTypeText(kind, elem), n.Callee.Spelling())
}

func allocationTypeText(kind typeKind, elem *checkedType) string {
	if typeText(elem) == "" {
		elem = &checkedType{kind: parameterKind, declaredName: "T"}
	}
	t := &checkedType{kind: kind, elem: elem}
	if kind == mapKind {
		t.keyType = &checkedType{kind: parameterKind, declaredName: "K"}
		t.elem = &checkedType{kind: parameterKind, declaredName: "V"}
	}
	return typeText(t)
}
