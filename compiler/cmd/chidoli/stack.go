package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/tkakkie/chidoli/compiler/cgen"
)

var errMissingRetryDefinition = errors.New("missing C function definition for stack frame retry")

func (signals interrupts) compileCheckedC(cc, source, exe string, generatedFlags, linkFlags []string, stderr io.Writer,
	frames cgen.StackFrames, translateSingle func(path string, functions map[string]bool) (cgen.StackFrames, error), links ...string) (interrupted int, err, stackErr error) {
	dir := filepath.Dir(source)
	inputs, interrupted, err := signals.compileLinkInputs(cc, dir, stderr, linkFlags, links)
	if interrupted != 0 || err != nil {
		return interrupted, err, nil
	}
	diagnostics, _ := stderr.(*compilerDiagnostics)
	var output, linkOutput bytes.Buffer
	defer func() {
		if interrupted != 0 || err != nil || stackErr != nil {
			output.WriteTo(stderr)
		}
		if _, writeErr := linkOutput.WriteTo(stderr); writeErr != nil && interrupted == 0 && err == nil {
			err = fmt.Errorf("C compiler %q: %w", cc, writeErr)
		}
	}()
	// compile compiles source and checks its frames. With link inputs it makes
	// only an object, which finish links; otherwise it makes image.
	compile := func(source, image string, stderr io.Writer) (object string, failures []stackFrameFailure, interrupted int, err, stackErr error) {
		reportBase := image
		if frames.Library {
			reportBase = strings.TrimSuffix(image, ".o")
			args := append(generatedFlags, source, "-o", image)
			interrupted, err = signals.invokeCC(cc, filepath.Dir(source), stderr, args)
		} else if len(inputs) == 0 {
			interrupted, err = signals.linkC(cc, source, image, stderr, generatedFlags, nil)
		} else {
			// LTO can write a report at the executable's report path.
			// Check the generated object's reports before starting the linker.
			reportBase = filepath.Join(filepath.Dir(source), "generated")
			object = reportBase + ".o"
			args := append(generatedFlags, "-c", source, "-o", object)
			interrupted, err = signals.invokeCC(cc, filepath.Dir(source), stderr, args)
		}
		if interrupted != 0 || err != nil {
			return object, nil, interrupted, err, nil
		}
		// Clang uses the output name. GCC can append the source stem.
		stem := strings.TrimSuffix(filepath.Base(source), ".c")
		failures, stackErr = checkStackReports(frames, source, reportBase+".su", reportBase+"-"+stem+".su")
		return object, failures, 0, nil, stackErr
	}
	// The last step with --link is not part of the compilation whose diagnostics
	// 11.8 speaks of: it is the same with and without the marks.
	finish := func(object, image string) (int, error, error) {
		if object != "" {
			linkDiagnostics := stderr
			if output.Len() != 0 {
				// On failure, the generated C warnings must precede the link output.
				linkDiagnostics = &linkOutput
			}
			interrupted, err := signals.linkC(cc, object, exe, linkDiagnostics, linkFlags, inputs)
			return interrupted, err, nil
		}
		if image != exe {
			return 0, os.Rename(image, exe), nil
		}
		return 0, nil, nil
	}
	if len(frames.Inline) != 0 {
		// Whatever fails here, the builds below decide, and only they report.
		inlineDir := filepath.Join(dir, "inline")
		inlined, image := filepath.Join(inlineDir, filepath.Base(source)), filepath.Join(inlineDir, filepath.Base(exe))
		var output bytes.Buffer
		var object string
		var failures []stackFrameFailure
		var stackErr error
		err := os.Mkdir(inlineDir, 0700)
		if err == nil {
			err = writeInline(source, inlined, frames.Inline)
		}
		if err == nil {
			object, failures, interrupted, err, stackErr = compile(inlined, image, &output)
			if interrupted != 0 {
				return interrupted, nil, nil
			}
		}
		if err == nil && stackErr == nil && len(failures) == 0 && output.Len() == 0 {
			return finish(object, image)
		}
		// Make room: the space for temporary files may be what was missing.
		_ = os.RemoveAll(inlineDir)
		missing := slices.ContainsFunc(failures, func(f stackFrameFailure) bool { return f.missing })
		if err != nil || stackErr != nil || output.Len() != 0 || missing {
			// The next build may not have this failure, so this one stores
			// no result (12.9), as after a diagnostic.
			if diagnostics != nil {
				diagnostics.written = true
			}
		}
	}
	original, image := source, exe
	for attempt := range 3 {
		output.Reset()
		object, failures, interrupted, err, stackErr := compile(source, image, &output)
		if interrupted != 0 || err != nil || stackErr != nil {
			return interrupted, err, stackErr
		}
		// Keep generated C warnings out of successful builds and runs.
		if diagnostics != nil && output.Len() != 0 {
			diagnostics.written = true
		}
		if len(failures) == 0 {
			return finish(object, image)
		}
		marked := make(map[string]bool)
		for _, failure := range failures {
			// Only Chidoli functions can be retried (11.8).
			if frames.Costs[failure.name] <= 0 {
				return 0, nil, failure.err
			}
			marked[failure.name] = true
		}
		if attempt == 2 {
			return 0, nil, failures[0].err
		}
		if attempt == 0 {
			clear(marked)
		}
		// Keep the first C for output and the result key. Use a fresh
		// directory so the reports are only from the current compilation.
		dir = filepath.Join(dir, "retry")
		if err := os.Mkdir(dir, 0700); err != nil {
			return 0, err, nil
		}
		source = filepath.Join(dir, filepath.Base(original))
		unmarked := original
		if len(marked) != 0 {
			unmarked = filepath.Join(dir, "single.c")
			// Removing loop copies can change which byte helpers are emitted.
			frames, err = translateSingle(unmarked, marked)
			if err != nil {
				return 0, err, nil
			}
		}
		if err := writeStackRetry(unmarked, source, frames, marked); err != nil {
			if errors.Is(err, errMissingRetryDefinition) {
				return 0, nil, err
			}
			return 0, err, nil
		}
		image = filepath.Join(dir, filepath.Base(exe))
	}
	panic("unreachable stack check")
}

// writeInline copies the C at source with functions marked to be always inlined.
func writeInline(source, marked string, functions map[string]bool) error {
	return rewriteCFile(source, marked, func(in io.Reader, out io.Writer) error {
		return cgen.WriteInline(in, out, functions)
	})
}

func writeStackRetry(source, retry string, frames cgen.StackFrames, marked map[string]bool) error {
	var missing bool
	err := rewriteCFile(source, retry, func(in io.Reader, out io.Writer) error {
		var err error
		missing, err = cgen.WriteStackRetry(in, out, frames, marked)
		return err
	})
	if err == nil && missing {
		return errMissingRetryDefinition
	}
	return err
}

// rewriteCFile opens source and creates target for rewrite, then checks the output close.
func rewriteCFile(source, target string, rewrite func(io.Reader, io.Writer) error) (err error) {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(target)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	return rewrite(in, out)
}

type stackFrameFailure struct {
	name    string
	err     error
	missing bool
}

type stackUsage struct {
	exact, seen bool
	total       int64
	err         error
}

const (
	libraryStart      = "chd_library_start"
	globalInit        = "chd_init_globals"
	startAndFillLimit = 48 << 10
)

func checkStackReports(frames cgen.StackFrames, source string, paths ...string) ([]stackFrameFailure, error) {
	usage := make(map[string]stackUsage)
	for _, path := range paths {
		if err := checkStackReport(path, source, frames, usage); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	var failures []stackFrameFailure
	add := func(name string, exact bool) {
		u := usage[name]
		missing := exact && !u.exact || !u.seen
		if missing {
			u.err = fmt.Errorf("missing C stack usage report for %s", name)
		}
		if u.err != nil {
			failures = append(failures, stackFrameFailure{name, u.err, missing})
		}
	}
	for name, cost := range frames.Costs {
		add(name, cost > 0)
	}
	for name, owner := range frames.Attempts {
		if !usage[name].exact {
			failures = append(failures, stackFrameFailure{owner, fmt.Errorf("missing C stack usage report for %s", name), true})
		}
	}
	for name := range frames.HelperFrames {
		add(name, false)
	}
	if frames.Library {
		if err := checkConstantFrames(frames.Fillers, usage); err != nil {
			failures = append(failures, stackFrameFailure{libraryStart, err, false})
		}
	}
	slices.SortFunc(failures, func(a, b stackFrameFailure) int {
		if a.name == b.name {
			return strings.Compare(a.err.Error(), b.err.Error())
		}
		return strings.Compare(a.name, b.name)
	})
	return failures, nil
}

// 35.10. Definitions follow their callees. A missing report contributes
// zero but still passes on the longest chain below it. The start also
// has its separate 16 KiB check through ExportFrames.
func checkConstantFrames(fillers []cgen.ConstantFiller, usage map[string]stackUsage) error {
	longest := make(map[string]int64, len(fillers))
	for _, f := range fillers {
		u := usage[f.Name]
		if u.err != nil {
			return u.err
		}
		var below int64
		for _, name := range f.Calls {
			below = max(below, longest[name])
		}
		longest[f.Name] = u.total + below
	}
	start, fills := usage[libraryStart].total, longest[globalInit]
	if start+fills > startAndFillLimit {
		return fmt.Errorf("C stack frames for %s and constant fillers exceed their limit (%d + %d bytes, limit %d)", libraryStart, start, fills, startAndFillLimit)
	}
	return nil
}

func checkStackReport(path, source string, frames cgen.StackFrames, usage map[string]stackUsage) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	fillers := make(map[string]bool, len(frames.Fillers))
	for _, f := range frames.Fillers {
		fillers[f.Name] = true
	}
	lines := bufio.NewScanner(file)
	if strings.ContainsAny(source, "\t\n") {
		lines.Split(stackReportLines(source))
	}
	for lines.Scan() {
		fields := strings.Split(lines.Text(), "\t")
		location := fields[0]
		symbol := location[strings.LastIndexByte(location, ':')+1:]
		// Copies and pieces have a nonempty suffix after the first dot.
		name, suffix, copy := strings.Cut(symbol, ".")
		label := strings.TrimPrefix(name, "\x01")
		if runtime.GOOS == "darwin" {
			label = strings.TrimPrefix(label, "_")
		}
		if export := frames.ExportLabels[label]; export != "" {
			name = export
		}
		owner := frames.Attempts[name]
		if owner != "" {
			if !copy {
				usage[name] = stackUsage{exact: true}
			}
			name = owner
		}
		cost, checked := frames.Costs[name]
		helper := frames.HelperFrames[name]
		if copy && suffix == "" || !checked && !helper && !frames.Runtime[name] {
			return fmt.Errorf("unknown C stack usage symbol %s", symbol)
		}
		filler := fillers[name]
		if !filler && !checked && !helper {
			continue
		}
		if len(fields) != 3 {
			return fmt.Errorf("invalid C stack usage record for %s", symbol)
		}
		size, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || size < 0 {
			return fmt.Errorf("invalid C stack frame size %q for %s", fields[1], symbol)
		}
		u := usage[name]
		u.exact = u.exact || !copy && owner == ""
		u.seen = true
		limit := 4 * cost
		switch {
		case filler:
			limit = startAndFillLimit
		case helper:
			limit = 4 << 10
			if frames.Library && frames.ColumnFrames[name] {
				limit = 16 << 10
			}
		case cost == 0:
			limit = 16 << 10 // External wrapper (19.2).
		}
		var failure error
		switch fields[2] {
		case "static", "dynamic,bounded":
			if cost > 0 || helper || frames.ExportFrames[name] || filler {
				// Compare before adding so oversized reports cannot overflow.
				if size > limit-u.total-16 {
					failure = fmt.Errorf("C stack frames for %s exceed their limit (adding %s: %d bytes plus 16 to %d bytes, limit %d)", name, symbol, size, u.total, limit)
				} else {
					u.total += size + 16
				}
			} else if size > limit {
				failure = fmt.Errorf("C stack frame for %s exceeds its limit (%d bytes, limit %d)", symbol, size, limit)
			}
		case "dynamic":
			failure = fmt.Errorf("C stack frame for %s is unbounded", symbol)
		default:
			failure = fmt.Errorf("unknown C stack usage qualifier %q for %s", fields[2], symbol)
		}
		if u.err == nil {
			u.err = failure
		}
		usage[name] = u
	}
	return lines.Err()
}

// Drivers can copy TMPDIR verbatim. Clang can omit the directory prefix
// shared with the working directory.
// Only skip the known path at the start of a record, keeping its final colon.
func stackReportLines(source string) bufio.SplitFunc {
	prefixes := [][]byte{[]byte(source + ":")}
	if cwd, err := os.Getwd(); err == nil {
		if rel, err := filepath.Rel(cwd, source); err == nil {
			for strings.HasPrefix(rel, "../") {
				rel = rel[3:]
			}
			prefixes = append(prefixes, []byte(rel+":"))
		}
	}
	return func(data []byte, atEOF bool) (int, []byte, error) {
		for _, prefix := range prefixes {
			if !atEOF && len(data) < len(prefix) && bytes.HasPrefix(prefix, data) {
				return 0, nil, nil
			}
			if bytes.HasPrefix(data, prefix) {
				skip := len(prefix) - 1
				n, line, err := bufio.ScanLines(data[skip:], atEOF)
				return skip + n, line, err
			}
		}
		return bufio.ScanLines(data, atEOF)
	}
}
