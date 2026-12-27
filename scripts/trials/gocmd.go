package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type outcome int

const (
	passed   outcome = iota
	failed           // a test failed
	notBuilt         // the code or a test does not compile
)

// goCommand runs the go command with the current overlay. Tests that build the
// compiler themselves get the overlay too, through GOFLAGS.
type goCommand struct {
	ctx     context.Context
	root    string
	overlay string
	cpu     time.Duration
	memory  int64    // no command may take more, with all it starts (0: no limit)
	peak    int64    // the most that a command took
	ran     []string // packages with a test that passed without a fault
}

// files lists the source files of the packages that are built on this system,
// without tests.
func (g *goCommand) files(packages []string) ([]string, error) {
	const format = `{{$d := .Dir}}{{range .GoFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}`
	var stdout bytes.Buffer
	stderr, err := g.run(&stdout, append([]string{"list", "-f", format}, packages...)...)
	if err != nil {
		return nil, fmt.Errorf("go list: %w: %s", err, stderr)
	}
	var files []string
	for path := range strings.Lines(stdout.String()) {
		path = strings.TrimSuffix(path, "\n")
		if path == "" {
			continue
		}
		name, err := filepath.Rel(g.root, path)
		if err != nil {
			return nil, err
		}
		files = append(files, filepath.ToSlash(name))
	}
	slices.Sort(files)
	return files, nil
}

func (g *goCommand) build() (outcome, string, error) {
	stderr, err := g.run(io.Discard, "build", "./...")
	var exit *exec.ExitError
	// Any other failure than an error in the source says nothing about the fault.
	if errors.As(err, &exit) && exit.ExitCode() == 1 && onlyInSource(string(stderr)) {
		return notBuilt, tail(stderr), nil
	}
	if err != nil {
		return passed, "", fmt.Errorf("go build: %w: %s", err, tail(stderr))
	}
	return passed, "", nil
}

// crashed matches what a test program prints if it ends itself outside of a
// test: a panic, also that of the time limit, or an error of the Go runtime.
var crashed = regexp.MustCompile(`(?m)^(panic: |fatal error: |SIG[A-Z]+: )`)

// place matches the start of an error of the compiler at a place in a file. A
// message about a compiler or linker that failed itself names no line.
var place = regexp.MustCompile(`^[^:\n]+:\d+(:\d+)?: `)

// inSource says whether a line of the output is an error in the source. A
// package that could not be read is named at its import, but is no such error.
func inSource(output string) bool {
	for line := range strings.Lines(output) {
		if at := place.FindString(line); at != "" && !strings.HasPrefix(line[len(at):], "could not import ") {
			return true
		}
	}
	return false
}

// onlyInSource says whether every package that go build names has an error in
// its source. The part of each package begins with a line "# <package>".
func onlyInSource(output string) bool {
	parts := strings.Split("\n"+output, "\n# ")
	if strings.TrimSpace(parts[0]) == "" {
		parts = parts[1:]
	}
	return len(parts) > 0 && !slices.ContainsFunc(parts, func(part string) bool { return !inSource(part) })
}

// events reads the output of go test -json while the tests run. Of the text it
// keeps only the end: a fault can make a test print without end.
type events struct {
	line     []byte            // the start of an event that is not complete yet
	output   []byte            // the end of what the tests and the compiler printed
	starts   map[string]string // the start of the line that a package prints now
	crashed  map[string]bool   // packages whose program ended itself
	ran      map[string]bool   // packages with a test that ran and passed
	first    string            // the first test or package that failed
	inSource map[string]bool   // packages with an error at a place in the source
	broken   []string          // packages that could not be built
}

func newEvents() *events {
	return &events{starts: make(map[string]string), crashed: make(map[string]bool), ran: make(map[string]bool), inSource: make(map[string]bool)}
}

func (e *events) Write(data []byte) (int, error) {
	for rest := data; len(rest) > 0; {
		part, after, whole := bytes.Cut(rest, []byte("\n"))
		e.line, rest = append(e.line, part...), after
		if whole {
			e.read(e.line)
			e.line = e.line[:0]
		}
	}
	return len(data), nil
}

func (e *events) read(line []byte) {
	var event struct{ Action, Package, Test, ImportPath, FailedBuild, Output string }
	if json.Unmarshal(line, &event) != nil {
		return
	}
	switch event.Action {
	case "build-fail":
		e.broken = append(e.broken, event.ImportPath)
	case "build-output":
		if inSource(event.Output) {
			e.inSource[event.ImportPath] = true
		}
		e.output = keepEnd(e.output, event.Output)
	case "output":
		// An event can hold a part of a line.
		text := e.starts[event.Package] + event.Output
		if crashed.MatchString(text) {
			e.crashed[event.Package] = true
		}
		start := text[strings.LastIndexByte(text, '\n')+1:]
		if len(start) > 40 {
			start = start[:40] + "\x00" // What follows does not belong to it.
		}
		e.starts[event.Package] = start
		e.output = keepEnd(e.output, event.Output)
	case "pass":
		if event.Test != "" {
			e.ran[event.Package] = true
		}
	case "fail":
		// A package can also fail because the system ended its program or
		// could not start it. That says nothing about the fault.
		if event.FailedBuild == "" && e.first == "" && (event.Test != "" || e.crashed[event.Package]) {
			e.first = strings.TrimSpace(event.Package + " " + event.Test)
		}
	}
}

// test runs the tests of the packages and names the first one that failed.
func (g *goCommand) test(packages []string) (outcome, string, error) {
	// The go command does not know that some tests build the compiler, so a
	// stored result would say nothing (-count=1). A fault can make a loop
	// endless; no package needs ten minutes without one.
	e := newEvents()
	stderr, err := g.run(e, append([]string{"test", "-json", "-count=1", "-vet=off", "-failfast", "-timeout=10m"}, packages...)...)
	if g.overlay == "" {
		for name := range e.ran {
			g.ran = append(g.ran, name)
		}
	}
	if err == nil {
		return passed, "", nil
	}
	// A fault can make a loop take memory without end, as one can make it
	// run without end.
	if errors.Is(err, errMemory) && g.overlay != "" {
		return failed, errMemory.Error(), nil
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return passed, "", fmt.Errorf("go test: %w: %s", err, tail(stderr))
	}
	switch {
	case slices.ContainsFunc(e.broken, func(name string) bool { return !e.inSource[name] }):
		return passed, "", fmt.Errorf("go test: %s", tail(e.output))
	// A package can fail before another one turns out not to compile.
	case len(e.broken) > 0:
		return notBuilt, e.broken[0] + "\n" + tail(e.output), nil
	case e.first == "":
		return passed, "", fmt.Errorf("go test failed, but no test: %w: %s", err, tail(append(e.output, stderr...)))
	case g.overlay == "":
		return failed, e.first + "\n" + tail(e.output), nil
	}
	return failed, e.first, nil
}

// untested names the first directory of the module without a package in which
// a test passed without a fault. Its tests could notice nothing.
func (g *goCommand) untested(directories []string) (string, error) {
	var module bytes.Buffer
	if stderr, err := g.run(&module, "list", "-m"); err != nil {
		return "", fmt.Errorf("go list: %w: %s", err, stderr)
	}
	for _, directory := range directories {
		within := strings.TrimSpace(module.String()) + "/" + directory + "/"
		if !slices.ContainsFunc(g.ran, func(name string) bool { return strings.HasPrefix(name+"/", within) }) {
			return directory, nil
		}
	}
	return "", nil
}

// most is how many bytes of an output are shown.
const most = 4000

// keepEnd adds text, and drops from the start what is not needed any more.
func keepEnd(output []byte, text string) []byte {
	output = append(output, text...)
	if len(output) > 16*most {
		output = append([]byte(nil), output[len(output)-most:]...)
	}
	return output
}

func tail(output []byte) string {
	return string(output[max(0, len(output)-most):])
}

// proc has a directory for each process. Only a test changes it.
var proc = "/proc"

// marker is in the environment of every process that a command starts.
const marker = "CHIDOLI_TRIALS_PID"

// errMemory is the error of a command that was ended at the limit on memory.
var errMemory = errors.New("the limit on memory")

// run writes the output of the command to stdout. It returns an
// *exec.ExitError if the command ended with a failure, the error of the
// context if the time is over, and errMemory at the limit on memory.
func (g *goCommand) run(stdout io.Writer, args ...string) (stderr []byte, err error) {
	cmd := exec.CommandContext(g.ctx, "go", args...)
	cmd.Dir = g.root
	// With and without a fault the settings are the same: an inherited flag
	// such as -run would hide failures.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool {
		return strings.HasPrefix(v, "GOFLAGS=") || strings.HasPrefix(v, "GOENV=") || strings.HasPrefix(v, "GOWORK=")
	})
	flags := ""
	if g.overlay != "" {
		flags = "-overlay=" + g.overlay
	}
	mark := fmt.Sprintf("%s=%d", marker, os.Getpid())
	cmd.Env = append(cmd.Env, "GOENV=off", "GOWORK=off", "GOFLAGS="+flags, mark)
	var errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = stdout, &errOut
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 10 * time.Second
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	ended, watched := make(chan struct{}), make(chan error)
	go func() { watched <- g.watch(mark, ended) }()
	err = cmd.Wait()
	close(ended)
	stopped := <-watched
	if s := cmd.ProcessState; s != nil {
		g.cpu += s.UserTime() + s.SystemTime()
	}
	killMarked(mark)
	if stopped != nil {
		err = stopped
	}
	if g.ctx.Err() != nil {
		err = g.ctx.Err()
	}
	return errOut.Bytes(), err
}

// watch looks ten times a second at how much memory the processes with the
// mark take. It ends them all, and returns an error, at the limit or if it
// cannot look: without a limit one fault could end the whole run (#1078).
func (g *goCommand) watch(mark string, ended <-chan struct{}) error {
	if runtime.GOOS != "linux" {
		return nil // Only the tests of this package run there; main refuses.
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		used, err := memoryOf(marked(mark))
		g.peak = max(g.peak, used)
		if err == nil && g.memory > 0 && used > g.memory {
			err = errMemory
		}
		if err != nil {
			killMarked(mark)
			return err
		}
		select {
		case <-ended:
			return nil
		case <-tick.C:
		}
	}
}

// memoryOf adds up the memory of the processes, in bytes. What two of them
// share counts twice, so the sum is never too low.
func memoryOf(pids []int) (int64, error) {
	var sum int64
	// This process is there for certain, so if it cannot be read, none can.
	for i, pid := range append([]int{os.Getpid()}, pids...) {
		text, err := os.ReadFile(filepath.Join(proc, strconv.Itoa(pid), "statm"))
		if i > 0 && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH)) {
			continue // It has ended.
		}
		if err != nil {
			return 0, fmt.Errorf("the memory of a process: %w", err)
		}
		var size, resident int64
		if _, err := fmt.Sscan(string(text), &size, &resident); err != nil {
			return 0, fmt.Errorf("the memory of a process: %q: %w", text, err)
		}
		if i > 0 {
			sum += resident * int64(os.Getpagesize())
		}
	}
	return sum, nil
}

// killMarked ends what a command left running, also one that passed. The tests
// start programs in process groups of their own, so the group of the go
// command is not enough.
func killMarked(mark string) {
	for range 100 {
		found := false
		for _, pid := range marked(mark) {
			// Again and again, since it may start another one meanwhile.
			found = syscall.Kill(pid, syscall.SIGKILL) == nil || found
		}
		if !found {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// marked lists the other processes with the mark in their environment. It
// looks in /proc, so main refuses to run on other systems.
func marked(mark string) []int {
	var pids []int
	environments, _ := filepath.Glob(filepath.Join(proc, "[0-9]*", "environ"))
	for _, path := range environments {
		environment, err := os.ReadFile(path)
		if err != nil || !slices.Contains(strings.Split(string(environment), "\x00"), mark) {
			continue
		}
		if pid, err := strconv.Atoi(filepath.Base(filepath.Dir(path))); err == nil && pid != os.Getpid() {
			pids = append(pids, pid)
		}
	}
	return pids
}
