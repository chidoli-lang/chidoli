package tests

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

const libraryNoMainProgram = `export "lib_start"

export "lib_inc" fn inc(n: i64) -> i64 {
    return n + 1
}
`

const libraryNoMainCallsMain = `export "lib_start"

export "lib_call" fn call_it() {
    main()
}
`

// needsLibrary skips tests that require `build --library` while the compiler
// is still one of v0.3.0. compilerVersion takes the version from the tests of
// section 18; the version of the compiler and those tests change together.
func needsLibrary(t *testing.T) {
	t.Helper()
	if v := compilerVersion(t); v == "v0.3.0" {
		t.Skipf("the compiler is still one of %s, without `build --library`", v)
	}
}

// TestCompilerLibraryCommands checks rules 35.4, 15.7, 12.2, 17.1, 17.2 and
// 35.11 for `check`, `build`, `run` and `build --library` on files with
// `export` and no `main`, and on files without `export`. It runs when
// compiler/conformance.txt lists a test of a 35/ section (or CHIDOLI_ALL=1);
// the parts that need `build --library` run once the compiler is one of v0.4.0.
func TestCompilerLibraryCommands(t *testing.T) {
	runner, listed := setupLayoutSectionTest(t, "35")

	t.Run("check_accepts_export_without_main", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "lib.chi"), libraryNoMainProgram)
		res := runner.execCmd(dir, runner.bin, "check", "lib.chi")
		failListed(t, listed, checkCleanSuccess(runner, res, "check"))
	})

	t.Run("build_refuses_export_without_main", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "lib.chi"), libraryNoMainProgram)
		res := runner.execCmd(dir, runner.bin, "build", "lib.chi")
		if err := runner.checkExecOK(res, 1, "build", nil); err != nil {
			failListed(t, listed, err)
			return
		}
		if res.stdout != "" {
			failListed(t, listed, fmt.Errorf("expected empty stdout, got %q", res.stdout))
			return
		}
		hdr := testHeader{
			kind:   expectCompileError,
			errors: []expectedError{{code: "E3006", line: 1, column: 1}},
		}
		failListed(t, listed, checkCompileErrorDiagnostics(res.stderr, "lib.chi", hdr))
	})

	t.Run("run_refuses_export_without_main", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "lib.chi"), libraryNoMainProgram)
		res := runner.execCmd(dir, runner.bin, "run", "lib.chi")
		if err := runner.checkExecOK(res, 1, "run", nil); err != nil {
			failListed(t, listed, err)
			return
		}
		if res.stdout != "" {
			failListed(t, listed, fmt.Errorf("expected empty stdout, got %q", res.stdout))
			return
		}
		hdr := testHeader{
			kind:   expectCompileError,
			errors: []expectedError{{code: "E3006", line: 1, column: 1}},
		}
		failListed(t, listed, checkCompileErrorDiagnostics(res.stderr, "lib.chi", hdr))
	})

	t.Run("check_reports_missing_main_use_when_export_present", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "lib.chi"), libraryNoMainCallsMain)
		res := runner.execCmd(dir, runner.bin, "check", "lib.chi")
		if err := runner.checkExecOK(res, 1, "check", nil); err != nil {
			failListed(t, listed, err)
			return
		}
		if res.stdout != "" {
			failListed(t, listed, fmt.Errorf("expected empty stdout, got %q", res.stdout))
			return
		}
		hdr := testHeader{
			kind:   expectCompileError,
			errors: []expectedError{{code: "E3001", line: 4, column: 5}},
		}
		failListed(t, listed, checkCompileErrorDiagnostics(res.stderr, "lib.chi", hdr))
	})

	t.Run("check_rejects_bad_main_with_export", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "lib.chi"), libraryNoMainProgram+"\nfn main(n: i64) {}\n")
		res := runner.execCmd(dir, runner.bin, "check", "lib.chi")
		if err := runner.checkExecOK(res, 1, "check", nil); err != nil {
			failListed(t, listed, err)
			return
		}
		if res.stdout != "" {
			failListed(t, listed, fmt.Errorf("expected empty stdout, got %q", res.stdout))
			return
		}
		hdr := testHeader{
			kind:   expectCompileError,
			errors: []expectedError{{code: "E3006", line: 7, column: 4}},
		}
		failListed(t, listed, checkCompileErrorDiagnostics(res.stderr, "lib.chi", hdr))
	})

	t.Run("build_reports_only_missing_main_when_call_uses_it", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "lib.chi"), libraryNoMainCallsMain)
		res := runner.execCmd(dir, runner.bin, "build", "lib.chi")
		if err := runner.checkExecOK(res, 1, "build", nil); err != nil {
			failListed(t, listed, err)
			return
		}
		if res.stdout != "" {
			failListed(t, listed, fmt.Errorf("expected empty stdout, got %q", res.stdout))
			return
		}
		hdr := testHeader{
			kind:   expectCompileError,
			errors: []expectedError{{code: "E3006", line: 1, column: 1}},
		}
		failListed(t, listed, checkCompileErrorDiagnostics(res.stderr, "lib.chi", hdr))
	})

	t.Run("run_reports_only_missing_main_when_call_uses_it", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "lib.chi"), libraryNoMainCallsMain)
		res := runner.execCmd(dir, runner.bin, "run", "lib.chi")
		if err := runner.checkExecOK(res, 1, "run", nil); err != nil {
			failListed(t, listed, err)
			return
		}
		if res.stdout != "" {
			failListed(t, listed, fmt.Errorf("expected empty stdout, got %q", res.stdout))
			return
		}
		hdr := testHeader{
			kind:   expectCompileError,
			errors: []expectedError{{code: "E3006", line: 1, column: 1}},
		}
		failListed(t, listed, checkCompileErrorDiagnostics(res.stderr, "lib.chi", hdr))
	})

	t.Run("build_library_reports_missing_main_use", func(t *testing.T) {
		t.Parallel()
		needsLibrary(t)
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "lib.chi"), libraryNoMainCallsMain)
		res := runner.execCmd(dir, runner.bin, "build", "--library", "lib.chi")
		if err := runner.checkExecOK(res, 1, "build --library", nil); err != nil {
			failListed(t, listed, err)
			return
		}
		if res.stdout != "" {
			failListed(t, listed, fmt.Errorf("expected empty stdout, got %q", res.stdout))
			return
		}
		hdr := testHeader{
			kind:   expectCompileError,
			errors: []expectedError{{code: "E3001", line: 4, column: 5}},
		}
		failListed(t, listed, checkCompileErrorDiagnostics(res.stderr, "lib.chi", hdr))
	})

	t.Run("build_library_accepts_undefined_extern", func(t *testing.T) {
		t.Parallel()
		needsLibrary(t)
		dir := t.TempDir()
		const src = `extern "undefined_c_helper" fn helper(n: i64) -> i64

export "lib_start"

export "lib_use" fn use_helper(n: i64) -> i64 {
    return helper(n)
}
`
		writeCLIFile(t, filepath.Join(dir, "lib.chi"), src)
		res := runner.execCmd(dir, runner.bin, "build", "--library", "lib.chi")
		if err := runner.checkBuildOK(res, "build --library", "lib.chi"); err != nil {
			failListed(t, listed, err)
			return
		}
		if !fileExists(filepath.Join(dir, "lib.o")) {
			failListed(t, listed, fmt.Errorf("expected object file lib.o to exist"))
			return
		}
		failListed(t, listed, checkObjectSymbols(runner, dir, "lib.o", []string{"lib_start", "lib_use"}, []string{"undefined_c_helper"}))
	})

	t.Run("build_library_uncalled_extern_retained", func(t *testing.T) {
		t.Parallel()
		needsLibrary(t)
		dir := t.TempDir()
		const src = `extern "uncalled_c_helper" fn unused_helper(n: i64) -> i64

export "lib_start"

export "lib_noop" fn noop() {}
`
		writeCLIFile(t, filepath.Join(dir, "lib.chi"), src)
		res := runner.execCmd(dir, runner.bin, "build", "--library", "lib.chi")
		if err := runner.checkBuildOK(res, "build --library", "lib.chi"); err != nil {
			failListed(t, listed, err)
			return
		}
		failListed(t, listed, checkObjectSymbols(runner, dir, "lib.o", []string{"lib_start", "lib_noop"}, []string{"uncalled_c_helper"}))
	})

	t.Run("build_library_default_and_explicit_output", func(t *testing.T) {
		t.Parallel()
		needsLibrary(t)
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "lib.chi"), libraryNoMainProgram)

		res := runner.execCmd(dir, runner.bin, "build", "--library", "lib.chi")
		if err := runner.checkBuildOK(res, "build --library", "lib.chi"); err != nil {
			failListed(t, listed, err)
			return
		}
		if !fileExists(filepath.Join(dir, "lib.o")) {
			failListed(t, listed, fmt.Errorf("expected default object file lib.o to exist"))
			return
		}

		dir2 := t.TempDir()
		writeCLIFile(t, filepath.Join(dir2, "lib.chi"), libraryNoMainProgram)
		res2 := runner.execCmd(dir2, runner.bin, "build", "--library", "lib.chi", "-o", "custom.o")
		if err := runner.checkBuildOK(res2, "build --library -o", "lib.chi"); err != nil {
			failListed(t, listed, err)
			return
		}
		if !fileExists(filepath.Join(dir2, "custom.o")) {
			failListed(t, listed, fmt.Errorf("expected object file custom.o to exist"))
			return
		}
		if fileExists(filepath.Join(dir2, "lib.o")) {
			failListed(t, listed, fmt.Errorf("expected default object file lib.o not to be written when -o is given"))
		}
	})

	t.Run("build_library_without_export_e3013_and_help", func(t *testing.T) {
		t.Parallel()
		needsLibrary(t)
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "app.chi"), "fn main() {}\n")
		res := runner.execCmd(dir, runner.bin, "build", "--library", "app.chi")
		if err := runner.checkExecOK(res, 1, "build --library", nil); err != nil {
			failListed(t, listed, err)
			return
		}
		if res.stdout != "" {
			failListed(t, listed, fmt.Errorf("expected empty stdout, got %q", res.stdout))
			return
		}
		hdr := testHeader{
			kind:   expectCompileError,
			errors: []expectedError{{code: "E3013", line: 1, column: 1}},
		}
		if err := checkCompileErrorDiagnostics(res.stderr, "app.chi", hdr); err != nil {
			failListed(t, listed, err)
			return
		}
		code, help, err := extractDiagnosticHelp(res.stderr, 0)
		if err != nil {
			failListed(t, listed, err)
			return
		}
		if code != "E3013" {
			failListed(t, listed, fmt.Errorf("got code %s, want E3013", code))
			return
		}
		// 35.11: "--library and no export at all" row goes before "No start line".
		failListed(t, listed, checkHelpContent(help, []string{"export", "fn"}, nil, nil))
	})

	t.Run("build_library_without_export_reported_first", func(t *testing.T) {
		t.Parallel()
		needsLibrary(t)
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "app.chi"), "fn main() {\n    let x = unknown\n}\n")
		res := runner.execCmd(dir, runner.bin, "build", "--library", "app.chi")
		if err := runner.checkExecOK(res, 1, "build --library", nil); err != nil {
			failListed(t, listed, err)
			return
		}
		if res.stdout != "" {
			failListed(t, listed, fmt.Errorf("expected empty stdout, got %q", res.stdout))
			return
		}
		hdr := testHeader{
			kind: expectCompileError,
			errors: []expectedError{
				{code: "E3013", line: 1, column: 1},
				{code: "E3001", line: 2, column: 13},
			},
		}
		failListed(t, listed, checkCompileErrorDiagnostics(res.stderr, "app.chi", hdr))
	})

	t.Run("build_library_invalid_command_combinations", func(t *testing.T) {
		t.Parallel()
		needsLibrary(t)
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "lib.chi"), libraryNoMainProgram)
		writeCLIFile(t, filepath.Join(dir, "extra.c"), "int extra(void) { return 0; }\n")
		writeCLIFile(t, filepath.Join(dir, "other.chi"), "fn main() {}\n")

		cases := []struct {
			name string
			args []string
		}{
			{"sanitize", []string{"build", "--library", "--sanitize", "lib.chi"}},
			{"link", []string{"build", "--library", "--link", "extra.c", "lib.chi"}},
			{"repeated_library", []string{"build", "--library", "--library", "lib.chi"}},
			{"check_library", []string{"check", "--library", "lib.chi"}},
			{"run_library", []string{"run", "--library", "lib.chi"}},
			{"fmt_library", []string{"fmt", "--library", "lib.chi"}},
			{"colliding_default_emit_c", []string{"build", "--library", "--emit-c", "lib.o", "lib.chi"}},
			{"colliding_o_emit_c", []string{"build", "--library", "-o", "out.o", "--emit-c", "out.o", "lib.chi"}},
			{"colliding_o_source", []string{"build", "--library", "-o", "lib.chi", "lib.chi"}},
			{"missing_file", []string{"build", "--library"}},
			{"extra_file", []string{"build", "--library", "lib.chi", "other.chi"}},
		}

		for _, tc := range cases {
			tc := tc
			t.Run(tc.name, func(t *testing.T) {
				res := runner.execCmd(dir, runner.bin, tc.args...)
				if err := runner.checkExecOK(res, 2, strings.Join(tc.args, " "), nil); err != nil {
					failListed(t, listed, err)
					return
				}
				failListed(t, listed, checkUsageStderr(res))
			})
		}
	})

	t.Run("command_matrix_35_4_and_35_5", func(t *testing.T) {
		t.Parallel()
		needsLibrary(t)

		type cmdSpec struct {
			name      string
			args      []string
			wantsMain bool
			isLibrary bool
			isHeader  bool
		}
		cmds := []cmdSpec{
			{name: "check", args: []string{"check", "prog.chi"}},
			{name: "check_c_header", args: []string{"check", "--c-header", "prog.chi"}, isHeader: true},
			{name: "build", args: []string{"build", "prog.chi"}, wantsMain: true},
			{name: "run", args: []string{"run", "prog.chi"}, wantsMain: true},
			{name: "build_library", args: []string{"build", "--library", "prog.chi"}, isLibrary: true},
		}

		for mask := 0; mask < 16; mask++ {
			hasStart := mask&1 != 0
			hasFun := mask&2 != 0
			hasMain := mask&4 != 0
			hasCallMain := mask&8 != 0

			var parts []string
			line := 1
			startLine, funLine, callLine := 0, 0, 0
			addPart := func(p string) int {
				if len(parts) > 0 {
					line++ // blank line separator
				}
				start := line
				parts = append(parts, p)
				line += strings.Count(p, "\n") + 1
				return start
			}
			if hasStart {
				startLine = addPart(`export "a_start"`)
			}
			if hasFun {
				funLine = addPart(`export "a_fun" fn f() {}`)
			}
			if hasMain {
				addPart(`fn main() {}`)
			}
			if hasCallMain {
				gStart := addPart("fn g() {\n    main()\n}")
				callLine = gStart + 1
			}
			src := ""
			if len(parts) > 0 {
				src = strings.Join(parts, "\n\n") + "\n"
			}

			comboName := fmt.Sprintf("start=%t_fun=%t_main=%t_call=%t", hasStart, hasFun, hasMain, hasCallMain)
			hasExport := hasStart || hasFun

			t.Run(comboName, func(t *testing.T) {
				t.Parallel()
				for _, cmd := range cmds {
					dir := t.TempDir()
					writeCLIFile(t, filepath.Join(dir, "prog.chi"), src)

					var wantErrs []expectedError
					needsMain := cmd.wantsMain || (!cmd.isLibrary && !hasExport)
					if cmd.isLibrary && !hasExport {
						wantErrs = append(wantErrs, expectedError{code: "E3013", line: 1, column: 1})
					}
					if needsMain && !hasMain {
						wantErrs = append(wantErrs, expectedError{code: "E3006", line: 1, column: 1})
					}
					if hasStart && !hasFun {
						wantErrs = append(wantErrs, expectedError{code: "E3013", line: startLine, column: 1})
					} else if !hasStart && hasFun {
						wantErrs = append(wantErrs, expectedError{code: "E3013", line: funLine, column: 1})
					}
					if hasCallMain && !hasMain && !needsMain {
						// 35.4, 17.2: missing main that nothing asks for is not doubtful, so calling it is E3001.
						wantErrs = append(wantErrs, expectedError{code: "E3001", line: callLine, column: 5})
					}

					res := runner.execCmd(dir, runner.bin, cmd.args...)
					if len(wantErrs) > 0 {
						if err := runner.checkExecOK(res, 1, cmd.name, nil); err != nil {
							failListed(t, listed, fmt.Errorf("%s/%s: %w", comboName, cmd.name, err))
							continue
						}
						if res.stdout != "" {
							failListed(t, listed, fmt.Errorf("%s/%s: expected empty stdout, got %q", comboName, cmd.name, res.stdout))
							continue
						}
						hdr := testHeader{kind: expectCompileError, errors: wantErrs}
						if err := checkCompileErrorDiagnostics(res.stderr, "prog.chi", hdr); err != nil {
							failListed(t, listed, fmt.Errorf("%s/%s: %w", comboName, cmd.name, err))
						}
						continue
					}

					if err := runner.checkExecOK(res, 0, cmd.name, nil); err != nil {
						failListed(t, listed, fmt.Errorf("%s/%s: %w", comboName, cmd.name, err))
						continue
					}
					if res.stderr != "" {
						failListed(t, listed, fmt.Errorf("%s/%s: expected empty stderr, got %q", comboName, cmd.name, res.stderr))
						continue
					}
					if cmd.isHeader {
						if hasExport {
							wantHdr := "#ifndef CHIDOLI_HEADER_a_start\n#define CHIDOLI_HEADER_a_start\n#include <stdbool.h>\n#include <stdint.h>\nint32_t a_start(void *memory, int64_t memory_len_, int64_t stack);\nint32_t a_fun(void);\n#endif\n"
							if res.stdout != wantHdr {
								failListed(t, listed, fmt.Errorf("%s/%s header mismatch:\n%s", comboName, cmd.name, diffOutput(wantHdr, res.stdout)))
							}
						} else if !strings.Contains(res.stdout, "#ifndef CHIDOLI_HEADER\n") {
							failListed(t, listed, fmt.Errorf("%s/%s: unexpected header %q", comboName, cmd.name, res.stdout))
						}
					} else if res.stdout != "" {
						failListed(t, listed, fmt.Errorf("%s/%s: expected empty stdout, got %q", comboName, cmd.name, res.stdout))
					}
					if cmd.isLibrary {
						if err := checkObjectSymbols(runner, dir, "prog.o", []string{"a_start", "a_fun"}, nil); err != nil {
							failListed(t, listed, fmt.Errorf("%s/%s: %w", comboName, cmd.name, err))
						}
					}
				}
			})
		}
	})
}
