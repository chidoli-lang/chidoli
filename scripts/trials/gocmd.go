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
	wrong    string            // the first of them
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
			if e.wrong == "" {
				e.wrong = event.ImportPath
			}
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

// atLimit is the outcome of tests with a fault that were ended at the limit on
// memory. A package that does not compile goes first, as without the limit, also
// if the go command was ended before it said that the build failed. One that
// could not be built for another reason was ended with the rest.
func (e *events) atLimit() (outcome, string) {
	if e.wrong != "" {
		return notBuilt, e.wrong + "\n" + tail(e.output)
	}
	return failed, errMemory.Error()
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
		outcome, by := e.atLimit()
		return outcome, by, nil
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
// context if the time is over, errMemory at the limit on memory, and another
// error if the memory could not be watched or a process could not be ended.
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
	if err := adoptOrphans(); err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	ended, watched := make(chan struct{}), make(chan error)
	go func() { watched <- g.watch(cmd.Process.Pid, mark, ended) }()
	err = cmd.Wait()
	close(ended)
	stopped := <-watched
	if s := cmd.ProcessState; s != nil {
		g.cpu += s.UserTime() + s.SystemTime()
	}
	left := cleanUp(mark)
	if stopped == nil || errors.Is(stopped, errMemory) && left != nil {
		stopped = left
	}
	return errOut.Bytes(), first(err, stopped, g.ctx.Err())
}

// first chooses among the error of the command, of its watch and of the time.
// A watch that failed goes first: the end of the time would hide it.
func first(ended, stopped, over error) error {
	switch {
	case stopped != nil && !errors.Is(stopped, errMemory):
		return stopped
	case over != nil:
		return over
	case stopped != nil:
		return stopped
	}
	return ended
}

// watch looks ten times a second at how much memory the processes of the
// command take. It ends them all, and returns an error, at the limit or if it
// cannot look three times in a row (a process that starts a program may not be
// readable for a moment): without a limit one fault could end the whole run
// (#1078). The group of the command is ended also if /proc cannot be read.
func (g *goCommand) watch(group int, mark string, ended <-chan struct{}) error {
	if runtime.GOOS != "linux" {
		return nil // Only the tests of this package run there; main refuses.
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for unread := 0; ; {
		err := g.look(mark)
		switch {
		case err == errMemory:
			unread = 3
		case err != nil:
			unread++
		default:
			unread = 0
		}
		if unread == 3 {
			select {
			case <-ended: // Its number may belong to another one now.
			default:
				_ = syscall.Kill(-group, syscall.SIGKILL)
			}
			killMarked(mark) // run does it again and tells what is left.
			return err
		}
		select {
		case <-ended:
			if unread == 0 {
				return nil
			}
			time.Sleep(10 * time.Millisecond) // Look again, up to three times.
		case <-tick.C:
		}
	}
}

// look returns errMemory if the processes that can be read are over the limit,
// whatever the others take, and otherwise the error of those that cannot.
func (g *goCommand) look(mark string) error {
	used, err := memoryOf(mark)
	g.peak = max(g.peak, used)
	if g.memory > 0 && used > g.memory {
		return errMemory
	}
	return err
}

// memoryOf adds up the memory of the processes of a command, in bytes, those
// that it can read also with an error. What two of them share counts twice;
// what is swapped out does not count.
func memoryOf(mark string) (int64, error) {
	pids, unread := marked(mark)
	var sum int64
	// This process is there for certain, so if it cannot be read, none can.
	for i, pid := range append([]int{os.Getpid()}, pids...) {
		resident, err := statm(filepath.Join(proc, strconv.Itoa(pid)))
		if err == nil && i > 0 && resident == 0 {
			// If the first thread has ended, only the others show the memory.
			resident, err = memoryOfThreads(filepath.Join(proc, strconv.Itoa(pid), "task"))
		}
		if i > 0 && gone(err) {
			continue // It has ended.
		}
		if err != nil {
			unread = err
		} else if i > 0 {
			sum += resident * int64(os.Getpagesize())
		}
	}
	if unread != nil {
		return sum, fmt.Errorf("the memory of a process: %w", unread)
	}
	return sum, nil
}

// killMarked ends the processes of a command, also those in process groups of
// their own, and says how many it found. It takes no results, so a command may
// still run.
func killMarked(mark string) (found int, err error) {
	pids, err := marked(mark)
	for _, pid := range pids {
		// The handle stays that of this process, also if it ends now and
		// another one gets its number, so look at the process once more.
		p, gotten := os.FindProcess(pid)
		if gotten != nil {
			err = gotten
			continue
		}
		// Without a handle, as when no file can be opened, Kill would take the number.
		failed := p.WithHandle(func(uintptr) {})
		if ours, _ := belongs(pid, mark); ours && failed == nil {
			failed = p.Kill()
		}
		if failed != nil && !errors.Is(failed, os.ErrProcessDone) {
			err = failed
		}
		_ = p.Release()
	}
	return len(pids), err
}

// cleanUp ends what a command left running, also one that passed, and takes the
// results. No command may run meanwhile: it would lose its result. All that a
// command started comes from this process (adoptOrphans), so when the system
// says that this process has no child, nothing is left, whatever /proc shows. If
// something is left, it would take memory beside the next command, and nothing
// would watch it: an error.
func cleanUp(mark string) error {
	for began := time.Now(); ; time.Sleep(10 * time.Millisecond) {
		// Again and again: one may start another one meanwhile, and the
		// system can take a while to free much memory.
		found, err := killMarked(mark)
		if !childLeft() && found == 0 {
			return nil
		}
		if time.Since(began) > killWait {
			return errors.Join(fmt.Errorf("a process that a command started does not end, %d found", found), err)
		}
	}
}

// killWait is how long cleanUp waits. Only a test changes it.
var killWait = 10 * time.Second

// memoryOfThreads reads how many pages the threads of a process share, and
// returns an error if none shows any and one cannot be read.
func memoryOfThreads(dir string) (resident int64, err error) {
	threads, err := os.ReadDir(dir)
	if gone(err) {
		err = nil
	}
	for _, thread := range threads {
		pages, unread := statm(filepath.Join(dir, thread.Name()))
		if unread != nil && !gone(unread) {
			err = unread
		}
		resident = max(resident, pages)
	}
	if resident > 0 {
		return resident, nil
	}
	return 0, err
}

// statm reads how many pages of a process or a thread are in memory.
func statm(dir string) (resident int64, err error) {
	text, err := os.ReadFile(filepath.Join(dir, "statm"))
	if err != nil {
		return 0, err
	}
	var size int64
	if _, err := fmt.Sscan(string(text), &size, &resident); err != nil {
		return 0, fmt.Errorf("%q: %w", text, err)
	}
	return resident, nil
}

// gone says whether reading failed because the process has ended.
func gone(err error) bool { return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) }

// marked lists the processes of a command: those with the mark in their
// environment and those that come from this process, those that it can tell also
// with an error. A program can clear its environment, or change its user or its
// settings so that no other can read it, so the mark alone is not enough. This
// process starts nothing but commands, one at a time. It looks in /proc, so
// main refuses to run on other systems. A process whose origin is unknown is an
// error, but not in the list: it could be another program of the system.
func marked(mark string) (pids []int, err error) {
	entries, err := os.ReadDir(proc)
	for _, entry := range entries {
		pid, notNumber := strconv.Atoi(entry.Name())
		if notNumber != nil || pid == os.Getpid() {
			continue
		}
		ours, unread := belongs(pid, mark)
		if unread != nil {
			err = unread
		}
		if ours {
			pids = append(pids, pid)
		}
	}
	return pids, err
}

// belongs says whether a process has the mark or comes from this one.
func belongs(pid int, mark string) (bool, error) {
	environment, _ := os.ReadFile(filepath.Join(proc, strconv.Itoa(pid), "environ"))
	if slices.Contains(strings.Split(string(environment), "\x00"), mark) {
		return true, nil
	}
	return descends(pid)
}

// descends says whether a process comes from this one. If an ancestor ends, its
// children become those of this process (adoptOrphans), so it looks again from
// the start, up to three times: an ancestor of another user can stay hidden, and
// then the process most likely is of another program (if not, cleanUp says so).
// One that has ended itself does not count.
func descends(pid int) (bool, error) {
	at, tries := pid, 0
	for range 1000 { // Numbers used again meanwhile could make a circle.
		above, err := parent(at)
		switch {
		case gone(err) && at != pid && tries < 3:
			above, tries = pid, tries+1
		case gone(err) || err == nil && above == 0:
			return false, nil
		case err != nil:
			return false, err
		case above == os.Getpid():
			return true, nil
		}
		at = above
	}
	return false, fmt.Errorf("the ancestors of process %d make a circle", pid)
}

// parent reads the number of the parent of a process, the second entry after
// its name, which is in brackets and can have any text. One that has ended and
// waits for its parent has no memory any more: as if not there. If only its
// first thread has ended, it goes on: the 18th entry is the number of threads.
func parent(pid int) (int, error) {
	text, err := os.ReadFile(filepath.Join(proc, strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(string(text[bytes.LastIndexByte(text, ')')+1:]))
	if len(fields) < 2 {
		return 0, fmt.Errorf("the parent of a process: %q", text)
	}
	if (fields[0] == "Z" || fields[0] == "X") && (len(fields) < 18 || fields[17] == "1" || fields[17] == "0") {
		return 0, fs.ErrNotExist
	}
	return strconv.Atoi(fields[1])
}
