package check

import (
	"fmt"
	"iter"
	"maps"
	"strings"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

const maxDiagnostics = 20

// Diagnostics holds the first error and the rest of the report (17.3).
type Diagnostics struct {
	lexer.Diagnostic
	Rest    []lexer.Diagnostic
	More    int
	program *ast.Program
}

func FileDiagnostic(p *ast.Program, d *lexer.Diagnostic) *Diagnostics {
	return &Diagnostics{Diagnostic: *d, program: p}
}

func (ds *Diagnostics) Format(path string) string {
	var out strings.Builder
	format := func(d lexer.Diagnostic) string {
		if ds.program != nil {
			return d.Format(ds.program.SourcePath(d.Position, path))
		}
		return d.Format(path)
	}
	out.WriteString(format(ds.Diagnostic))
	for _, d := range ds.Rest {
		out.WriteByte('\n')
		out.WriteString(format(d))
	}
	if ds.More > 0 {
		fmt.Fprintf(&out, "\nmore errors: %d", ds.More)
	}
	return out.String()
}

func (c *checker) errorWithLazyHelp(at lexer.Position, code, message string, help func() string) {
	if _, reported := c.diagnostic.problems[c.current]; !reported {
		if c.diagnostic.help == nil {
			c.diagnostic.help = make(map[ast.Decl]func() string)
		}
		c.diagnostic.help[c.current] = help
	}
	c.error(at, code, message, "")
}

// Locals are removed on scope exit. Only the first error in a function
// can need this snapshot, so the copies cost at most one pass over its locals.
// They are kept until the report, and their total size follows the source.
func (c *checker) diagnosticLocals() map[string]*local {
	if _, reported := c.diagnostic.problems[c.current]; reported {
		return nil
	}
	return maps.Clone(c.function.locals)
}

func (c *checker) orderedDiagnostics(p *ast.Program) iter.Seq2[ast.Decl, lexer.Diagnostic] {
	return func(yield func(ast.Decl, lexer.Diagnostic) bool) {
		// Missing main precedes every declaration.
		if d, ok := c.diagnostic.problems[nil]; ok && !yield(nil, d) {
			return
		}
		for _, decl := range p.Decls {
			if d, ok := c.diagnostic.problems[decl]; ok && !yield(decl, d) {
				return
			}
		}
	}
}

func resolveHelp(d *lexer.Diagnostic, help func() string) {
	if help != nil && d.Help == "" {
		d.Help = help()
	}
}

func (c *checker) diagnostics(p *ast.Program) *Diagnostics {
	if len(c.diagnostic.problems) == 0 {
		return nil
	}
	ds := &Diagnostics{More: max(0, len(c.diagnostic.problems)-maxDiagnostics)}
	for decl, d := range c.orderedDiagnostics(p) {
		resolveHelp(&d, c.diagnostic.help[decl])
		if ds.Code == "" {
			ds.Diagnostic = d
		} else {
			ds.Rest = append(ds.Rest, d)
		}
		if len(ds.Rest) == maxDiagnostics-1 {
			break
		}
	}
	return ds
}

func (c *checker) hidden(name ast.Reference) bool {
	key := declarationKey{name.File, name.Text}
	if name.Qualifier != "" {
		if c.doubtful[declarationKey{name.File, name.Qualifier}] {
			return true
		}
		target, found := c.importTarget(name)
		return found && c.doubtful[declarationKey{target.File, name.Text}]
	}
	return c.doubtful[key] && c.declared[c.current] != key && c.function.locals[name.Text] == nil
}

func (c *checker) hiddenUse(name ast.Reference) bool {
	if !c.hidden(name) {
		return false
	}
	c.diagnostic.hiddenUses++
	c.noteExpressionError()
	return true
}

func (c *checker) noteExpressionError() {
	if c.diagnostic.typeErrors == nil {
		c.diagnostic.typeErrors = make(map[ast.Decl]int)
	}
	c.diagnostic.typeErrors[c.current]++
}

// Count errors and doubtful uses in this declaration. Checking an expression
// can also trigger layout checks owned by a different declaration.
func (c *checker) expressionTypeErrors() int {
	return c.diagnostic.typeErrors[c.current]
}

// Exclude a just-reported error that preserves the expression's type (13.3).
func (c *checker) keepExpressionType() {
	c.diagnostic.typeErrors[c.current]--
}

func (c *checker) expressionErrors() int {
	// A doubtful reference is an error in the expression even when
	// it does not add a diagnostic to the report (17.2).
	return c.diagnostic.errorCount + c.diagnostic.hiddenUses
}

// Values needed for lengths are computed before the size limit is known.
// Propagate that need backwards and the cutoff forwards, so speculative
// evaluation cannot introduce an E7001 after the cutoff (13.3).
func (c *checker) reportStops(order []ast.Decl) {
	for i := len(order) - 1; i >= 0; i-- {
		if d, ok := order[i].(*ast.Binding); ok && c.globals[d].needed {
			for _, input := range c.globals[d].inputs {
				input.needed = true
			}
		}
	}
	for _, decl := range order {
		if d, ok := decl.(*ast.Binding); ok {
			g := c.globals[d]
			for _, input := range g.inputs {
				g.blocked = g.blocked || input.blocked
			}
			if g.stop != nil && (g.needed || !g.blocked) {
				c.current = d
				c.diagnostic.report(*g.stop)
			}
		}
	}
}

// checkTypes runs the declaration and body checks before flow analysis.
func (c *checker) checkTypes(p *ast.Program, neededStops []*ast.Binding) {
	c.declare(p)
	for _, d := range neededStops {
		c.globals[d].needed = true
	}
	order := c.cycles(p.Decls)
	c.prepare(order)
	c.sizeDeclarations(p)
	c.checkModuleInterfaces(p)
	c.checkNamedUses(0)
	c.checkBodies(p)
	c.reportStops(order)
}

type analysisMode uint8

const (
	checkMode analysisMode = iota
	programMode
	libraryMode
)

func analyzeAll(p *ast.Program) (*checker, *Diagnostics) {
	return analyzeMode(p, checkMode)
}

func analyzeMode(p *ast.Program, mode analysisMode) (_ *checker, diagnostic *Diagnostics) {
	defer func() {
		if diagnostic != nil {
			diagnostic.program = p
		}
	}()
	// Freeze the set before rechecking any use (17.2). Only phase 4
	// contributes names, but a body may supply the fallback diagnostic.
	doubtful := make(map[declarationKey]bool)
	var neededStops []*ast.Binding
	var fallback *Diagnostics
	for {
		c := newChecker(p, nil)
		c.mode = mode
		if fallback != nil {
			c.doubtful = doubtful
		}
		c.diagnostic.problems = make(map[ast.Decl]lexer.Diagnostic)
		c.diagnostic.report = func(d lexer.Diagnostic) {
			if fallback == nil && c.function.locals == nil && d.Code != "E9001" {
				if c.current == nil && d.Code == "E3006" {
					doubtful[declarationKey{p.Position().File, "main"}] = true
				} else if key, named := c.declared[c.current]; named {
					doubtful[key] = true
				}
			}
			if _, ok := c.diagnostic.problems[c.current]; !ok {
				c.diagnostic.problems[c.current] = d
			}
		}
		c.checkTypes(p, neededStops)
		if fallback == nil {
			maps.Copy(doubtful, c.importCycles)
		}
		if fallback == nil && len(doubtful) > 0 {
			// Hiding a stopped constant can erase the length's dependency
			// on it. Keep that need, but recheck the stop itself (13.3).
			for d, g := range c.globals {
				if g.needed && g.stop != nil {
					neededStops = append(neededStops, d)
				}
			}
			for decl := range c.cyclic {
				doubtful[c.declared[decl]] = true
			}
			for decl, d := range c.orderedDiagnostics(p) {
				resolveHelp(&d, c.diagnostic.help[decl])
				fallback = &Diagnostics{Diagnostic: d}
				break
			}
			continue
		}
		if len(c.diagnostic.problems) == 0 {
			if fallback != nil {
				return c, fallback
			}
			c.literals = nil
			c.checkFlow(p)
			c.checkNoAlloc(p)
		}
		if len(c.diagnostic.problems) == 0 {
			if ds := c.growingFunctionCycle(p.Decls); ds != nil {
				return c, ds
			}
			if ds := c.collectUses(); ds != nil {
				return c, ds
			}
			if ds := c.columnLimit(); ds != nil {
				return c, ds
			}
			for _, decl := range p.Decls {
				if d, ok := decl.(*ast.Binding); ok {
					if t := c.globals[d].typ; t == nil || t == unknown {
						panic("unknown type for global constant " + d.Name.Text)
					}
				}
			}
			return c, nil
		}
		return c, c.diagnostics(p)
	}
}
