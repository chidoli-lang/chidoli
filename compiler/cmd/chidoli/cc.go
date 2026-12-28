package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

func compilerName() string {
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "clang"
	}
	return cc
}

type cCompilerFamily int

const (
	unknownCompiler cCompilerFamily = iota
	clangCompiler
	gccCompiler
)

func (signals interrupts) cCompilerFamily(cc, dir string, stderr io.Writer) (cCompilerFamily, int, error) {
	if runtime.GOOS == "darwin" && os.Getenv("DEVELOPER_DIR") == "" && os.Getenv("TOOLCHAINS") == "" {
		switch cc {
		case "/usr/bin/cc", "/usr/bin/clang", "/usr/bin/gcc":
			return clangCompiler, 0, nil
		}
	}
	// A driver or wrapper can have any name. --version needs no input,
	// preprocessing or compiler subprocess.
	var output bytes.Buffer
	code, err := signals.invokeCC(cc, dir, &output, []string{"--version"})
	if code != 0 || err != nil {
		output.WriteTo(stderr)
		return unknownCompiler, code, err
	}
	banner := output.String()
	switch {
	case strings.Contains(banner, "clang version"):
		return clangCompiler, 0, nil
	case strings.Contains(banner, "(GCC)") || strings.Contains(banner, "Free Software Foundation"):
		return gccCompiler, 0, nil
	default:
		return unknownCompiler, 0, fmt.Errorf("cannot identify C compiler %q as Clang or GCC from --version", cc)
	}
}

func cCompilerFlags(sanitize bool, family cCompilerFamily, arch string) []string {
	args := []string{
		"-std=c11", "-O2", "-fwrapv", "-fno-strict-aliasing", "-ffp-contract=off",
		"-fno-optimize-sibling-calls", "-fno-finite-loops", "-fstack-usage", "-pthread",
	}
	if arch == "amd64" {
		args = append(args, "-mno-red-zone")
	}
	if runtime.GOOS == "linux" {
		args = append(args, "-fstack-clash-protection")
	}
	if family == gccCompiler {
		// Disabling devirtualization avoids exponential compile time for nested union byte helpers.
		args = append(args, "-fno-partial-inlining", "-fno-ipa-icf", "-fno-devirtualize")
	}
	if family == clangCompiler && arch == "arm64" {
		args = append(args, "-mno-outline")
	}
	if sanitize {
		args = append(args, "-fsanitize=undefined,float-cast-overflow", "-fno-sanitize-recover=all")
	}
	return args
}

func generatedCFlags(linkFlags []string, family cCompilerFamily) []string {
	// Force appends to allocate so compiling a link input cannot overwrite
	// the generated C flags, even when linkFlags has spare capacity.
	flags := linkFlags[:len(linkFlags):len(linkFlags)]
	if family == clangCompiler {
		flags = append(flags, "-mllvm", "-inline-threshold=25", "-mllvm", "-hotcoldsplit-threshold=1000000")
	}
	return flags
}

func userGeneratedCFlags(linkFlags []string, family cCompilerFamily) []string {
	// Stack checks read the .su files. Warnings about generated C would
	// otherwise be mixed with the program's diagnostics.
	return append(generatedCFlags(linkFlags, family), "-w")
}

func (signals interrupts) compileLinkInputs(cc, dir string, stderr io.Writer, args, links []string) ([]string, int, error) {
	inputs := make([]string, 0, len(links))
	for i, path := range links {
		// Preserve symlinks followed by ".." and protect option-like paths.
		if !filepath.IsAbs(path) && !strings.HasPrefix(path, "./") {
			path = "./" + path
		}
		if strings.HasSuffix(path, ".c") {
			// Keep external stack reports outside checkStackReports' directory.
			subdir := filepath.Join(dir, "link")
			if err := os.MkdirAll(subdir, 0700); err != nil {
				return nil, 0, err
			}
			// Avoid shadowing user includes from the source resolved through the alias.
			stem := filepath.Join(subdir, "__chidoli_link_"+strconv.Itoa(i))
			object := stem + ".o"
			compileArgs := args
			if strings.HasPrefix(filepath.Base(path), "@") {
				// Clang can forward the basename to its compile step,
				// where a leading @ introduces a response file.
				if !filepath.IsAbs(path) {
					cwd, err := os.Getwd()
					if err != nil {
						return nil, 0, err
					}
					path = cwd + "/" + path // Preserve symlinks followed by "..".
				}
				include := "\"" + path + "\""
				// Header names are literal. Quotes can use the angle
				// form, and names that fit neither form need an alias.
				if strings.ContainsAny(path, "\r\n") || strings.Contains(path, "??") ||
					strings.Contains(path, "\"") && strings.Contains(path, ">") {
					if err := os.Symlink(path, stem+"-input.c"); err != nil {
						return nil, 0, err
					}
					include = "\"" + filepath.Base(stem) + "-input.c\""
					parent, _ := filepath.Split(path)
					compileArgs = append(compileArgs[:len(compileArgs):len(compileArgs)], "-iquote", parent)
				} else if strings.Contains(path, "\"") {
					include = "<" + path + ">"
				}
				path = stem + ".c"
				if err := os.WriteFile(path, []byte("#include "+include+"\n"), 0600); err != nil {
					return nil, 0, err
				}
			}
			code, err := signals.invokeCC(cc, dir, stderr, append(compileArgs, "-c", path, "-o", object))
			if code != 0 || err != nil {
				return nil, code, err
			}
			path = object
		}
		inputs = append(inputs, path)
	}
	return inputs, 0, nil
}

func (signals interrupts) linkC(cc, program, exe string, stderr io.Writer, args, inputs []string) (int, error) {
	if runtime.GOOS == "darwin" {
		args = append(args, "-Wl,-stack_size,0x14800000")
	}
	args = append(args, program)
	args = append(args, inputs...)
	return signals.invokeCC(cc, filepath.Dir(program), stderr, append(args, "-o", exe, "-lm"))
}

func (signals interrupts) invokeCC(cc, dir string, stderr io.Writer, args []string) (int, error) {
	cmd := exec.Command(cc, args...)
	// The driver can also pass paths for its own temporary files to tools.
	cmd.Env = append(os.Environ(), "TMPDIR="+dir)
	code, err := signals.runCCompiler(cmd, stderr)
	if code != 0 {
		return code, nil
	}
	if err != nil {
		return 0, fmt.Errorf("C compiler %q: %w", cc, err)
	}
	return 0, nil
}
