package check

import (
	"slices"
	"strings"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

func (c *checker) exported(fn *ast.Function) bool {
	return fn.Export != nil && fn.Name.File == c.syntax.Position().File
}

func exportSymbol(s string) bool {
	switch s {
	case "bcmp", "bzero", "clock_gettime", "memchr", "memcmp", "memcpy", "memmove", "memset", "memset_pattern16", "snprintf", "sprintf", "sqrt", "sqrtf", "strcpy", "strlen", "trunc", "truncf", "write", "writev":
		return false
	}
	return validSymbol(s) && !strings.HasPrefix(s, "_") && !strings.HasPrefix(s, "CHIDOLI_HEADER_")
}

// All externs reserve their names, even those in later modules (35.1).
func (c *checker) checkExports(p *ast.Program) bool {
	names := make(map[string]bool)
	for _, d := range p.Decls {
		if ext, ok := d.(*ast.Extern); ok {
			names[string(ext.Symbol.Value)] = true
		}
	}
	var start *ast.Export
	var first *ast.Function
	for _, d := range p.Decls {
		e, line := d.(*ast.Export)
		fn, function := d.(*ast.Function)
		if function {
			e = fn.Export
		}
		if e == nil {
			continue
		}
		c.current = d
		if function {
			c.declared[d] = keyFor(fn.Name)
		}
		if e.Position().File != p.Position().File {
			c.error(e.Position(), "E3012", "export outside the main module", "")
			continue
		}
		if line {
			if start != nil {
				c.error(e.Position(), "E3013", "duplicate start line", "")
			} else {
				start = e
			}
		} else if first == nil {
			first = fn
		}
		s := string(e.Symbol.Value)
		if !exportSymbol(s) || names[s] {
			c.error(e.Symbol.Position, "E3007", "invalid or repeated C export name", "")
		}
		names[s] = true
	}
	if start == nil && first != nil {
		c.current = first
		c.error(first.Position(), "E3013", "missing start line", "Add a line `export \"name_start\"`: C calls this function first, with memory and the size of the stack.")
	} else if start != nil && first == nil {
		c.current = start
		c.error(start.Position(), "E3013", "missing exported function", "")
	}
	return start != nil || first != nil
}

func (c *checker) exportSignature(fn *ast.Function, publicTypes *map[ast.Type]*checkedType) {
	b := c.function.body
	public := c.syntax.Public[fn]
	if public && *publicTypes == nil {
		*publicTypes = make(map[ast.Type]*checkedType)
	}
	checkType := func(node ast.Type, mode lexer.Kind, result bool) {
		t := c.external(node, mode, result)
		if public {
			(*publicTypes)[node] = t
		}
	}
	if fn.Result != nil {
		checkType(fn.Result, "", true)
	}
	world := c.opening(fn)
	for i := range fn.Params {
		p := &fn.Params[i]
		checkType(p.Type, p.Mode.Kind, false)
		if world && b.types[p.Type] == arenaType {
			if b.blockParam != nil {
				c.error(p.Type.Position(), "E4037", "a world needs just one block", "")
			} else {
				b.blockParam = &p.Name
			}
		}
	}
	if world && b.blockParam == nil {
		c.error(fn.Result.Position(), "E4037", "opening a world requires a mut Arena parameter", "")
	}
}

// mayOpenWorld also allows an unknown result during diagnostic recovery.
// The signature and return literal cannot rule out a world in that case (17.2).
func (c *checker) mayOpenWorld(fn *ast.Function) bool {
	return c.opening(fn) || c.exported(fn) && c.bodies[fn].types[fn.Result] == unknown
}

// opening requires a known managed struct result to enforce the opener rules (35.3, 38.7).
func (c *checker) opening(fn *ast.Function) bool {
	if !c.exported(fn) {
		return false
	}
	result := c.bodies[fn].types[fn.Result]
	return result != nil && result.managedStruct
}

// An unknown result suppresses the discarded-result diagnostic only if
// the export has a block parameter and could therefore be an opener (17.2).
func (c *checker) unknownOpening(fn *ast.Function) bool {
	if !c.exported(fn) {
		return false
	}
	types := c.bodies[fn].types
	return types[fn.Result] == unknown && slices.ContainsFunc(fn.Params, func(p ast.Member) bool {
		return types[p.Type] == arenaType
	})
}
