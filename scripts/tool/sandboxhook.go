package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
)

// sandboxHook is the hook that Claude Code runs before each shell command
// (.claude/settings.json). It refuses, with status 2 and a reason that the
// session reads, a command that would run a branch's code outside the sandbox
// of scripts/isolate.sh ("Running the agents" in docs/workflow.md).
//
// It guards against mistakes, not against intent: it sees the text of the
// command only, not what a script or a program with another name starts.
func sandboxHook(in io.Reader) (int, error) {
	var call struct {
		Input struct {
			Command *string `json:"command"`
		} `json:"tool_input"`
	}
	text, err := io.ReadAll(in)
	if err != nil {
		return 2, err
	}
	if err := json.Unmarshal(text, &call); err != nil {
		return 2, err
	}
	if call.Input.Command == nil {
		return 2, errors.New("sandbox-hook: no command in the input")
	}
	if found := unsandboxed(*call.Input.Command); found != "" {
		return 2, fmt.Errorf("`%s` may run code that is not merged, so it must run in the sandbox, also for merged code: "+
			"scripts/isolate.sh check <worktree> -- <command>, from the main checkout (docs/workflow.md, \"Running the agents\")", found)
	}
	return 0, nil
}

var (
	assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+?=`)
	// The compiler and the interpreter, also as chidoli-old or interp.bin.
	builtProgram = regexp.MustCompile(`^(chidoli|interp)([-._].*)?$`)
	// The arguments of command when it only looks a name up.
	lookup = regexp.MustCompile(`^(-p )*-p*[vV]`)
	// An option of a wrapper, a number or duration, or the {} of xargs.
	wrapperOption = regexp.MustCompile(`^(-.*|[0-9.]+[smhd]?|\{\})$`)

	goRuns   = []string{"build", "generate", "install", "run", "test"}
	keywords = []string{"!", "{", "do", "elif", "else", "if", "then", "time", "until", "while"}
	shells   = []string{"bash", "dash", "sh", "zsh"}
	// Commands that run the command after their options.
	wrappers = []string{"builtin", "caffeinate", "command", "env", "exec", "gtimeout", "nice", "nohup",
		"stdbuf", "sudo", "timeout", "xargs"}
)

// unsandboxed returns the first command in the text that must be in the
// sandbox and is not, or "".
func unsandboxed(text string) string {
	p := shellParser{text: text}
	p.commands(false)
	for _, c := range p.found {
		if s := c.unsandboxed(); s != "" {
			return s
		}
	}
	return ""
}

// A shellCommand is one simple command: its words without their quotes, and
// the here-documents it reads.
type shellCommand struct {
	words []string
	input []string
}

func (c *shellCommand) unsandboxed() string {
	w := c.words
	for len(w) > 0 && (assignment.MatchString(w[0]) || slices.Contains(keywords, w[0])) {
		w = w[1:]
	}
	if len(w) == 0 {
		return ""
	}
	name := path.Base(w[0])
	switch {
	case name == "isolate.sh":
		return ""
	case name == "check.sh", builtProgram.MatchString(name):
		return w[0]
	case name == "go":
		args := w[1:]
		if len(args) > 1 && args[0] == "-C" {
			args = args[2:]
		}
		if len(args) > 0 && slices.Contains(goRuns, args[0]) {
			return "go " + args[0]
		}
	case name == "eval":
		return unsandboxed(strings.Join(w[1:], " "))
	case slices.Contains(shells, name):
		for i, a := range w[1:] {
			if !strings.HasPrefix(a, "-") {
				return (&shellCommand{words: w[i+1:]}).unsandboxed() // a script
			}
			if !strings.HasPrefix(a, "--") && strings.HasSuffix(a, "c") && i+2 < len(w) {
				return unsandboxed(w[i+2])
			}
		}
		for _, text := range c.input {
			if s := unsandboxed(text); s != "" {
				return s
			}
		}
	case name == "find":
		for i, a := range w {
			if strings.HasPrefix(a, "-exec") || strings.HasPrefix(a, "-ok") {
				if s := (&shellCommand{words: w[i+1:]}).unsandboxed(); s != "" {
					return s
				}
			}
		}
	case name == "orchestrate-lock.sh":
		if i := slices.Index(w, "--"); i >= 0 {
			return (&shellCommand{words: w[i+1:], input: c.input}).unsandboxed()
		}
	case name == "command" && len(w) > 1 && lookup.MatchString(strings.Join(w[1:], " ")): // runs nothing
	case slices.Contains(wrappers, name):
		w = w[1:]
		for len(w) > 0 && wrapperOption.MatchString(w[0]) {
			w = w[1:]
		}
		return (&shellCommand{words: w, input: c.input}).unsandboxed()
	}
	return ""
}

// A shellParser splits a text into its simple commands, those inside $(...)
// and backquotes too. It knows only as much of the shell's grammar as that
// needs, and takes a text that is no correct shell as far as it can.
type shellParser struct {
	text  string
	at    int
	found []*shellCommand
	docs  []hereDoc // announced, their text not reached yet
}

type hereDoc struct {
	end  string
	tabs bool
	to   *shellCommand
}

func (p *shellParser) has(prefix string) bool { return strings.HasPrefix(p.text[p.at:], prefix) }

// commands reads commands up to the end of the text or, if nested, past the
// closing parenthesis.
func (p *shellParser) commands(nested bool) {
	c := &shellCommand{}
	end := func() {
		if len(c.words) > 0 {
			p.found = append(p.found, c)
		}
		c = &shellCommand{}
	}
	defer func() { end() }()
	for p.at < len(p.text) {
		switch ch := p.text[p.at]; {
		case ch == ' ' || ch == '\t' || ch == '\r' || p.has("\\\n"):
			p.at++
			if ch == '\\' {
				p.at++
			}
		case ch == '\n':
			p.at++
			end()
			p.hereDocs()
		case ch == '#':
			for p.at < len(p.text) && p.text[p.at] != '\n' {
				p.at++
			}
		case ch == '(':
			p.at++
			end()
			p.commands(true)
		case ch == ')':
			p.at++
			if nested {
				return
			}
			end()
		case p.has("&>"):
			p.at++
		case ch == ';' || ch == '&' || ch == '|':
			p.at++
			end()
		case p.has("<<") && !p.has("<<<"):
			p.at += 2
			d := hereDoc{to: c}
			if p.has("-") {
				d.tabs = true
				p.at++
			}
			p.blanks()
			d.end = p.word()
			p.docs = append(p.docs, d)
		case ch == '<' || ch == '>':
			for p.at < len(p.text) && strings.IndexByte("<>&|", p.text[p.at]) >= 0 {
				p.at++
			}
			if !p.has("(") { // else a command: <(...)
				p.blanks()
				p.word() // the file is no word of the command
			}
		default:
			c.words = append(c.words, p.word())
		}
	}
}

func (p *shellParser) blanks() {
	for p.has(" ") || p.has("\t") {
		p.at++
	}
}

func (p *shellParser) hereDocs() {
	docs := p.docs
	p.docs = nil
	for _, d := range docs {
		var body strings.Builder
		for p.at < len(p.text) {
			line, _, _ := strings.Cut(p.text[p.at:], "\n")
			p.at = min(p.at+len(line)+1, len(p.text))
			if d.tabs {
				line = strings.TrimLeft(line, "\t")
			}
			if line == d.end {
				break
			}
			body.WriteString(line + "\n")
		}
		d.to.input = append(d.to.input, body.String())
	}
}

// word reads one word and returns it without its quotes. It stops at once at
// a character that begins no word.
func (p *shellParser) word() string {
	var w strings.Builder
	for p.at < len(p.text) {
		switch ch := p.text[p.at]; {
		case strings.IndexByte(" \t\r\n;&|()<>", ch) >= 0:
			return w.String()
		case ch == '\'':
			p.at++
			s, _, _ := strings.Cut(p.text[p.at:], "'")
			w.WriteString(s)
			p.at = min(p.at+len(s)+1, len(p.text))
		case ch == '"':
			p.at++
			for p.at < len(p.text) && p.text[p.at] != '"' {
				p.char(&w, true)
			}
			p.at = min(p.at+1, len(p.text))
		default:
			p.char(&w, false)
		}
	}
	return w.String()
}

// char reads one character of a word, or an expansion that begins with it.
func (p *shellParser) char(w *strings.Builder, quoted bool) {
	switch ch := p.text[p.at]; {
	case ch == '\\' && p.at+1 < len(p.text):
		next := p.text[p.at+1]
		p.at += 2
		if quoted && strings.IndexByte("$`\"\\\n", next) < 0 {
			w.WriteByte('\\')
		}
		if next != '\n' {
			w.WriteByte(next)
		}
	case p.has("$("):
		p.at += 2
		p.commands(true)
		w.WriteString("$()")
	case p.has("${"):
		s, _, _ := strings.Cut(p.text[p.at:], "}")
		w.WriteString(s + "}")
		p.at = min(p.at+len(s)+1, len(p.text))
	case ch == '`':
		p.at++
		s, _, _ := strings.Cut(p.text[p.at:], "`")
		p.at = min(p.at+len(s)+1, len(p.text))
		inner := shellParser{text: s}
		inner.commands(false)
		p.found = append(p.found, inner.found...)
		w.WriteString("$()")
	default:
		w.WriteByte(ch)
		p.at++
	}
}
