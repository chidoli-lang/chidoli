package tests

import (
	"fmt"
	"path/filepath"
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
		}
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

	t.Run("build_library_rejects_sanitize_and_link", func(t *testing.T) {
		t.Parallel()
		needsLibrary(t)
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "lib.chi"), libraryNoMainProgram)
		writeCLIFile(t, filepath.Join(dir, "extra.c"), "int extra(void) { return 0; }\n")

		resSan := runner.execCmd(dir, runner.bin, "build", "--library", "--sanitize", "lib.chi")
		if err := runner.checkExecOK(resSan, 2, "build --library --sanitize", nil); err != nil {
			failListed(t, listed, err)
			return
		}
		if err := checkUsageStderr(resSan); err != nil {
			failListed(t, listed, err)
			return
		}

		resLink := runner.execCmd(dir, runner.bin, "build", "--library", "--link", "extra.c", "lib.chi")
		if err := runner.checkExecOK(resLink, 2, "build --library --link", nil); err != nil {
			failListed(t, listed, err)
			return
		}
		failListed(t, listed, checkUsageStderr(resLink))
	})
}
