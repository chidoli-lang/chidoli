package parser

import (
	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

func stmtStart(kind lexer.Kind) bool {
	return statementParser(kind) != nil
}

func statementParser(kind lexer.Kind) func(*parser) ast.Stmt {
	switch kind {
	case lexer.Identifier:
		return (*parser).exprStmt
	case "let", "var":
		return func(p *parser) ast.Stmt { return p.binding(true) }
	case "if":
		return func(p *parser) ast.Stmt { return p.ifStmt() }
	case "for":
		return func(p *parser) ast.Stmt { return p.forStmt() }
	case "arena":
		return func(p *parser) ast.Stmt { return p.arenaStmt() }
	case "match":
		return (*parser).matchStmt
	case "drop":
		return (*parser).dropStmt
	case "defer":
		return (*parser).deferStmt
	case "break", "continue", "return":
		return (*parser).jumpStmt
	default:
		return nil
	}
}

type bodyKind uint8

const (
	blockBody bodyKind = iota
	structBody
	unionBody
	matchBody
)

func hasKind(kind lexer.Kind, choices ...lexer.Kind) bool {
	for _, choice := range choices {
		if kind == choice {
			return true
		}
	}
	return false
}

func (p *parser) checkLeadingOperator() {
	t := p.peek()
	if t.Kind == "?" {
		fail(t, "E2007", "line starts with ?", helpQuestion)
	}
	if binaryPrecedence[t.Kind] != 0 || hasKind(t.Kind, "~", ".") {
		fail(t, "E2007", "statement starts with an operator", helpOperator)
	}
}

func (p *parser) openBody(kind bodyKind) lexer.Token {
	t := p.afterNL()
	if t.Kind == "{" {
		if p.peek().Kind == lexer.NL || p.prev().Line != t.Line {
			fail(t, "E2006", "opening brace must end the header line", helpOpen)
		}
		p.mark(p.next, BodyOpen)
		return p.take()
	}
	if kind == blockBody && stmtStart(t.Kind) {
		fail(t, "E2004", "expected a block", "")
	}
	p.expected("expected {")
	panic("unreachable")
}

func (p *parser) firstInBody(open lexer.Token, kind bodyKind) {
	next := p.peek()
	if next.Line != open.Line || hasKind(next.Kind, "}", lexer.EOF) {
		return
	}
	switch {
	case kind == structBody && next.Kind == ",":
		fail(next, "E2006", "unexpected comma in struct body", helpField)
	case kind != blockBody && hasKind(next.Kind, lexer.Identifier, ","):
		fail(next, "E2006", "body item must start on a new line", "")
	case kind == blockBody && stmtStart(next.Kind):
		fail(next, "E2006", "statement must start on a new line", helpStmt)
	case kind == blockBody && next.Kind == "else":
		fail(next, "E2003", "unexpected else", helpElse)
	case kind == matchBody && next.Kind == "else":
		fail(next, "E2001", "expected a match arm", helpArm)
	case kind == matchBody && p.numericMatchArm():
		p.expectedWithHelp("expected a new line after {", helpNumberArm)
	default:
		p.expected("expected a new line after {")
	}
}

func (p *parser) endItem(kind bodyKind) {
	if p.accept(lexer.NL) {
		return
	}
	t := p.peek()
	switch {
	case t.Kind == "}":
		fail(t, "E2006", "closing brace must start its line", "")
	case kind == structBody && t.Kind == ",":
		fail(t, "E2006", "unexpected comma after field", helpField)
	case (kind == structBody || kind == unionBody) && hasKind(t.Kind, lexer.Identifier, ","):
		fail(t, "E2006", "body item must start on a new line", "")
	case kind == blockBody && stmtStart(t.Kind) && p.prev().Kind != "?":
		fail(t, "E2006", "statement must start on a new line", helpStmt)
	default:
		p.expected("expected a statement terminator")
	}
}

func (p *parser) closeBody(allowElse bool) lexer.Token {
	p.mark(p.next, BodyClose)
	close := p.expect("}")
	next := p.peek()
	if next.Line == close.Line && !hasKind(next.Kind, lexer.NL, lexer.EOF) && !(allowElse && next.Kind == "else") {
		fail(next, "E2006", "unexpected token after closing brace", "")
	}
	return close
}

func (p *parser) block(allowElse bool) *ast.Block {
	return p.blockAfterOpen(p.openBody(blockBody), allowElse, nil)
}

func (p *parser) blockAfterOpen(open lexer.Token, allowElse bool, checkItem func(ast.Stmt, int)) *ast.Block {
	b := &ast.Block{At: ast.At(open.Position)}
	p.firstInBody(open, blockBody)
	for p.peek().Kind != "}" {
		stmt := p.statement()
		p.endItem(blockBody)
		if checkItem != nil {
			checkItem(stmt, len(b.Stmts))
		}
		b.Stmts = append(b.Stmts, stmt)
	}
	b.Close = p.closeBody(allowElse).Position
	return b
}

func (p *parser) statement() ast.Stmt {
	p.mark(p.next, Item)
	p.checkLeadingOperator()
	t := p.peek()
	if t.Kind == "else" {
		fail(t, "E2003", "unexpected else", helpElse)
	}
	if t.Kind == lexer.Identifier && t.Text == "parallel" {
		next := p.tokens[p.next+1]
		if next.Line == t.Line {
			switch next.Kind {
			case "for":
				fail(next, "E2006", "unexpected for after parallel", "Write `parallel part in parts(n, size) {` and one call in the block.")
			case lexer.Identifier:
				return p.parallelStmt()
			}
		}
	}
	if parse := statementParser(t.Kind); parse != nil {
		return parse(p)
	}
	return p.exprStmt()
}

func (p *parser) parallelStmt() ast.Stmt {
	p.hasParallel = true
	n := &ast.Parallel{At: ast.At(p.take().Position), Part: p.expect(lexer.Identifier)}
	p.expect("in")
	if t := p.peek(); t.Kind != lexer.Identifier || t.Text != "parts" {
		p.expected("expected parts")
	}
	p.take()
	p.mark(p.next, TightBefore)
	open := p.expect("(")
	count := 0
	args := list(p, open, ")", 0, func() ast.Expr {
		if count == 2 {
			p.expected("expected ) after the second parts expression")
		}
		count++
		return p.expression(false)
	})
	if len(args) != 2 {
		fail(p.prev(), "E2001", "parts requires two expressions", "")
	}
	n.Count, n.Size = args[0], args[1]
	bodyOpen := p.openBody(blockBody)
	n.Body = p.blockAfterOpen(bodyOpen, false, checkParallelItem)
	if len(n.Body.Stmts) == 0 {
		fail(bodyOpen, "E2013", "parallel block must contain one plain call", helpParallelBlock)
	}
	return n
}

const helpParallelBlock = "Write a function that does the work of one part, and call only that."

func checkParallelItem(stmt ast.Stmt, index int) {
	call, ok := stmt.(*ast.CallStmt)
	if index != 0 || !ok || call.Drop || call.Try != nil {
		fail(lexer.Token{Position: stmt.Position()}, "E2013", "parallel block must contain one plain call", helpParallelBlock)
	}
	for _, arg := range call.Call.Args {
		var first lexer.Position
		ast.WalkExpr(arg.Value, func(e ast.Expr) bool {
			var at lexer.Position
			// exhaustiveness: omit *ArrayLiteral *Binary *Field *Group *Index *Literal *StructLiteral *Unary
			switch n := e.(type) {
			case *ast.Call:
				at = n.Position()
			case *ast.CaseValue:
				if n.Open.Line != 0 {
					at = n.Position()
				}
			case *ast.Name:
				at = n.Move
			case *ast.Propagate:
				at = n.Question
			default:
				return true
			}
			if at.Line != 0 && (first.Line == 0 || at.Before(first)) {
				first = at
			}
			return true
		})
		if first.Line != 0 {
			fail(lexer.Token{Position: first}, "E2013", "call, move or ? in parallel argument", "Do it before the statement, with `let`, or in the function.")
		}
	}
}

func (p *parser) jumpStmt() ast.Stmt {
	t := p.take()
	jump := &ast.Jump{At: ast.At(t.Position), Keyword: t.Kind}
	if next := p.peek().Kind; t.Kind == "return" && (startsExpr(next) || hasKind(next, "if", "match", "move")) {
		jump.Value = p.moveExpression(false)
	}
	return jump
}

func (p *parser) ifStmt() *ast.If {
	// Else-if chains can be long without increasing bracket nesting.
	var root *ast.If
	tail := &root
	for {
		at := ast.At(p.expect("if").Position)
		p.conditionStart = p.next
		move := p.peek().Kind == "move"
		branch := &ast.If{At: at, Cond: p.moveExpression(true)}
		if p.peek().Kind == lexer.NL && p.afterNL().Kind == "is" {
			p.misplacedIs()
		}
		if move || p.peek().Kind == "is" {
			is := p.expect("is")
			if b, ok := branch.Cond.(*ast.Binary); ok && binaryPrecedence[b.Op.Kind] <= comparePrec {
				fail(is, "E2012", "expected one operand before is", p.conditionHelp(p.next-1))
			}
			if u, ok := branch.Cond.(*ast.Unary); ok && u.Op.Kind == "not" {
				fail(is, "E2012", "unexpected not before is", helpLogic)
			}
			pattern := p.pattern(p.expect(lexer.Identifier))
			branch.Is = &pattern
			if hasKind(p.peek().Kind, "and", "or") {
				fail(p.peek(), "E2012", "unexpected condition after pattern", helpLogic)
			}
		}
		open := p.openBody(blockBody)
		p.conditionStart = 0
		branch.Then = p.blockAfterOpen(open, true, nil)
		if branch.Is != nil && p.peek().Kind == "else" {
			fail(p.peek(), "E2012", "unexpected else after is", "Write `match`, with one arm for each case.")
		}
		*tail = branch
		if p.peek().Kind != "else" {
			return root
		}
		otherwise := p.take()
		next := p.peek()
		if hasKind(next.Kind, "{", "if") && next.Line != otherwise.Line {
			fail(next, "E2003", "else and its body must start on the same line", helpElse)
		}
		if next.Kind != "if" {
			branch.Else = p.block(false)
			return root
		}
		tail = &branch.ElseIf
	}
}

func (p *parser) forStmt() *ast.For {
	f := &ast.For{At: ast.At(p.take().Position)}
	t := p.peek()
	switch {
	case t.Kind == "{":
	case t.Kind == lexer.Identifier && p.tokens[p.next+1].Kind == "in":
		f.Counter = p.take()
		p.take() // in
		f.Start = p.expression(true)
		if !p.accept("..") {
			p.expectedWithHelp("expected .. in the range loop", helpRange)
		}
		f.End = p.expression(true)
	case stmtStart(t.Kind) && t.Kind != lexer.Identifier:
		fail(t, "E2004", "expected a loop header or block", "")
	default:
		p.conditionStart = p.next
		f.Cond = p.expression(true)
		if p.afterNL().Kind == "is" {
			p.misplacedIs()
		}
		p.conditionStart = 0
	}
	f.Body = p.block(false)
	return f
}

func (p *parser) arenaStmt() *ast.Arena {
	a := &ast.Arena{At: ast.At(p.take().Position), Name: p.expect(lexer.Identifier)}
	if p.afterNL().Kind == "{" {
		p.expectedWithHelp("expected an arena capacity", helpArena)
	}
	p.mark(p.next, TightBefore)
	p.expect("(")
	a.Capacity = p.delimitedExpr(")")
	a.Body = p.block(false)
	return a
}

func (p *parser) numericMatchArm() bool {
	kind := p.peek().Kind
	if kind == "-" {
		kind = p.tokens[p.next+1].Kind
	}
	return hasKind(kind, lexer.Integer, lexer.Float)
}

func (p *parser) matchStmt() ast.Stmt {
	start := p.take()
	m := &ast.Match{At: ast.At(start.Position), Value: p.moveExpression(true)}
	open := p.openBody(matchBody)
	p.firstInBody(open, matchBody)
	for p.peek().Kind != "}" {
		p.mark(p.next, Item)
		if p.peek().Kind == "else" {
			fail(p.peek(), "E2001", "expected a match arm", helpArm)
		}
		if p.numericMatchArm() {
			p.expectedWithHelp("expected identifier", helpNumberArm)
		}
		name := p.expect(lexer.Identifier)
		checkCount(name, len(m.Arms), maxMembers, "arms")
		pattern := p.pattern(name)
		m.Arms = append(m.Arms, ast.Arm{Pattern: pattern, Body: p.block(false)})
		p.expect(lexer.NL)
	}
	p.closeBody(false)
	return m
}

const helpIs = "`is` stands only in an `if`: `if e is Some(x) {`."
const helpLogic = "`e is Some(x)` is a whole condition. Write a second `if` around it or inside."

// A misplaced is inside parentheses may fail before the condition is built.
func (p *parser) misplacedIs() {
	index := p.next
	if p.peek().Kind == lexer.NL {
		index++
	}
	fail(p.tokens[index], "E2012", "misplaced is", p.conditionHelp(index))
}

// Scan once on failure. Only the NL directly before the reported is can
// continue the search, even when there are unclosed brackets.
func (p *parser) conditionHelp(isIndex int) string {
	start := p.conditionStart
	if p.tokens[start-1].Kind == "for" {
		return "Write `for {` with a `match` in it, and `break` in one arm."
	}
	var closes []lexer.Kind
	for i := start; i < len(p.tokens); i++ {
		switch k := p.tokens[i].Kind; k {
		case "and", "or", "not":
			return helpLogic
		case lexer.NL:
			if i+1 != isIndex {
				return helpIs
			}
		case "(":
			closes = append(closes, ")")
		case "[":
			closes = append(closes, "]")
		case "{":
			// Only a nested literal can continue the condition.
			prev := p.tokens[i-1]
			if len(closes) == 0 || prev.Kind != lexer.Identifier || !typeName(prev.Text) {
				return helpIs
			}
			if p.tokens[i+1].Kind != "}" && (p.tokens[i+1].Kind != lexer.Identifier || p.tokens[i+2].Kind != ":") {
				return helpIs
			}
			closes = append(closes, "}")
		case ")", "]", "}":
			if len(closes) == 0 || closes[len(closes)-1] != k {
				return helpIs
			}
			closes = closes[:len(closes)-1]
		}
	}
	return helpIs
}

func (p *parser) pattern(name lexer.Token) ast.Pattern {
	pattern := ast.Pattern{At: ast.At(name.Position)}
	ref := p.qualify(name)
	if p.accept(".") {
		pattern.Union = ref
		pattern.Case = p.expect(lexer.Identifier)
	} else if ref.Qualifier != "" {
		pattern.Union = ref
	} else {
		pattern.Case = name
	}
	if p.accept("(") {
		p.mark(p.next-1, TightBefore)
		pattern.Binding = p.expect(lexer.Identifier)
		p.expectInside(")")
	}
	return pattern
}

func (p *parser) deferStmt() ast.Stmt {
	start := p.take()
	if p.peek().Kind == "drop" {
		fail(p.peek(), "E2001", "expected a call after defer", "Write a function without a result that makes the call, and put `defer` before a call of that one.")
	}
	fallback, message := p.next, "expected identifier"
	outerError := false
	defer func() {
		if err := recover(); err != nil {
			// A generic syntax failure in the receiver cannot displace
			// the missing call. Keep specific diagnostics inside a
			// receiver that is followed by method syntax.
			if f, ok := err.(parseFailure); ok && fallback >= 0 && !outerError &&
				(f.diagnostic.Code == "E2001" || !p.outerMethodAfter(fallback, f.diagnostic.Position)) {
				p.next = fallback
				p.expected(message)
			}
			panic(err)
		}
	}()

	first := p.peek()
	if first.Kind == lexer.Identifier {
		fallback = -1
		ref := p.qualify(p.take())
		at := p.exprAt(first.Position)
		if p.peek().Kind == "(" {
			call := p.call(ref, at)
			fallback, message = p.next, "expected a call after defer"
			if p.postfix(call, &outerError, false) == call {
				return &ast.Defer{At: ast.At(start.Position), Call: call}
			}
		} else {
			fallback, message = p.next, "expected ("
			p.postfix(p.namedOperand(ref, at, false), &outerError, false)
		}
	} else if startsExpr(first.Kind) {
		p.postfix(p.primary(false), &outerError, false)
	}
	p.next = fallback
	fallback = -1
	p.expected(message)
	panic("unreachable")
}

// Match brackets around the error anchor, even if the parser already
// consumed the closing token. Only fields and indices may follow outside.
func (p *parser) outerMethodAfter(start int, anchor lexer.Position) bool {
	var closes []lexer.Kind
	for i := start; i < len(p.tokens); i++ {
		t := p.tokens[i]
		k := t.Kind
		if len(closes) == 0 && t.Position == anchor {
			return false
		}
		if len(closes) == 0 && anchor.Before(t.Position) && k != "[" {
			if k != "." || i+2 >= len(p.tokens) || p.tokens[i+1].Kind != lexer.Identifier {
				return false
			}
			if p.tokens[i+2].Kind == "(" {
				return true
			}
			i++ // Skip the field name.
			continue
		}
		switch k {
		case "(":
			closes = append(closes, ")")
		case "[":
			closes = append(closes, "]")
		case "{":
			closes = append(closes, "}")
		case ")", "]", "}":
			if len(closes) == 0 || closes[len(closes)-1] != k {
				return false
			}
			closes = closes[:len(closes)-1]
		}
	}
	return false
}

func callStatement(start lexer.Token, e ast.Expr) *ast.CallStmt {
	try, _ := e.(*ast.Propagate)
	if try != nil {
		e = try.Value
	}
	call, ok := e.(*ast.Call)
	if !ok {
		return nil
	}
	return &ast.CallStmt{At: ast.At(start.Position), Call: call, Try: try, Drop: start.Kind == "drop"}
}

func (p *parser) dropStmt() ast.Stmt {
	start := p.take()
	at := p.peek()
	stmt := callStatement(start, p.binary(1, 0, false, true))
	if stmt == nil {
		fail(at, "E2011", "expected a call after drop", "`drop` stands before one call, as in `drop f(x)` or `drop f(x)?`.")
	}
	if stmt.Try != nil {
		checkAfterQuestion(p.peek())
	}
	return stmt
}

func (p *parser) exprStmt() ast.Stmt {
	start := p.peek()
	e := p.expression(false)
	if assignmentOps[p.peek().Kind] {
		if !isTarget(e) {
			fail(start, "E5008", "invalid assignment target", "")
		}
		return &ast.Assign{At: ast.At(start.Position), Target: e, Op: p.take(), Value: p.expression(false)}
	}
	if stmt := callStatement(start, e); stmt != nil {
		return stmt
	}
	if hasKind(p.peek().Kind, lexer.NL, lexer.EOF) {
		fail(start, "E2008", "expression used as a statement", helpValue)
	}
	p.endItem(blockBody)
	panic("unreachable")
}

var assignmentOps = map[lexer.Kind]bool{
	"=": true, "+=": true, "-=": true, "*=": true, "/=": true, "%=": true,
	"&=": true, "|=": true, "^=": true, "<<=": true, ">>=": true,
}

func isTarget(e ast.Expr) bool {
	for {
		switch n := e.(type) {
		case *ast.Name:
			return true
		case *ast.Field:
			e = n.Base
		case *ast.Index:
			e = n.Base
		case *ast.Literal, *ast.Group, *ast.Unary, *ast.Binary, *ast.Call, *ast.ArrayLiteral, *ast.StructLiteral,
			*ast.CaseValue, *ast.Propagate:
			return false
		default:
			panic("unexpected assignment target node")
		}
	}
}
