package tests

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

const cliValidProgram = "fn main() {\n    print(42)\n}\n"

func setupCLITest(t *testing.T, cfg implConfig) testRunner {
	t.Helper()

	requireImplDir(t, cfg.name, cfg.cmdDir)

	bin := buildImpl(t, cfg.cmdDir, cfg.binName)
	return testRunner{kind: cfg.kind, bin: bin, timeout: processTimeout}
}

func writeCLIFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
}

func dirIsCaseInsensitive(t *testing.T, dir string) bool {
	t.Helper()
	lower := filepath.Join(dir, "case_probe")
	upper := filepath.Join(dir, "CASE_PROBE")
	if err := os.WriteFile(lower, []byte("x"), 0o644); err != nil {
		t.Fatalf("case probe write: %v", err)
	}
	defer os.Remove(lower)
	infoL, err := os.Stat(lower)
	if err != nil {
		t.Fatalf("case probe stat lower: %v", err)
	}
	infoU, err := os.Stat(upper)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		t.Fatalf("case probe stat upper: %v", err)
	}
	return os.SameFile(infoL, infoU)
}

func fileExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// TestCompilerCLI checks command-line rules 12.2 and 12.3:
// output write/create errors exit 2, same-file output detection (including
// case-only differences on case-insensitive file systems), and cleanup of
// empty output files created during the check.
func TestCompilerCLI(t *testing.T) {
	runner := setupCLITest(t, implConfig{
		name: "compiler", kind: implCompiler,
		cmdDir: "../compiler/cmd/chidoli", binName: "chidoli",
	})

	// Rule 12.2, 12.3: valid -o and --emit-c paths succeed (exit 0).
	t.Run("rule_12_2/valid_outputs", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "app.chi"), cliValidProgram)
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "out_exe", "--emit-c", "out.c")
		if err := runner.checkBuildOK(res, "build", "app.chi"); err != nil {
			t.Fatal(err)
		}
		if !fileExists(filepath.Join(dir, "out_exe")) {
			t.Fatal("expected executable out_exe to exist")
		}
		if !fileExists(filepath.Join(dir, "out.c")) {
			t.Fatal("expected C file out.c to exist")
		}
	})

	// Rule 12.2, 12.3: unwritable --emit-c path (missing parent directory) exits 2.
	t.Run("rule_12_3/emit_c_missing_dir", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "app.chi"), cliValidProgram)
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "out_exe", "--emit-c", filepath.Join("no_such_dir", "out.c"))
		if err := runner.checkExecOK(res, 2, "build", nil); err != nil {
			t.Fatal(err)
		}
		if err := checkUsageStderr(res); err != nil {
			t.Fatal(err)
		}
		if fileExists(filepath.Join(dir, "out_exe")) {
			t.Fatal("out_exe should be removed after usage error")
		}
	})

	// Rule 12.2, 12.3: unwritable -o path (missing parent directory) exits 2.
	t.Run("rule_12_3/exe_missing_dir", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "app.chi"), cliValidProgram)
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", filepath.Join("no_such_dir", "out_exe"), "--emit-c", "out.c")
		if err := runner.checkExecOK(res, 2, "build", nil); err != nil {
			t.Fatal(err)
		}
		if err := checkUsageStderr(res); err != nil {
			t.Fatal(err)
		}
		if fileExists(filepath.Join(dir, "out.c")) {
			t.Fatal("out.c should be removed after usage error")
		}
	})

	// Rule 12.2, 12.3: --emit-c pointing to an existing directory exits 2.
	t.Run("rule_12_3/emit_c_is_dir", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "app.chi"), cliValidProgram)
		if err := os.Mkdir(filepath.Join(dir, "existing_dir"), 0o755); err != nil {
			t.Fatalf("creating existing_dir: %v", err)
		}
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "--emit-c", "existing_dir")
		if err := runner.checkExecOK(res, 2, "build", nil); err != nil {
			t.Fatal(err)
		}
		if err := checkUsageStderr(res); err != nil {
			t.Fatal(err)
		}
	})

	// Rule 12.2, 12.3: -o pointing to an existing directory exits 2.
	t.Run("rule_12_3/exe_is_dir", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "app.chi"), cliValidProgram)
		if err := os.Mkdir(filepath.Join(dir, "existing_dir"), 0o755); err != nil {
			t.Fatalf("creating existing_dir: %v", err)
		}
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "existing_dir")
		if err := runner.checkExecOK(res, 2, "build", nil); err != nil {
			t.Fatal(err)
		}
		if err := checkUsageStderr(res); err != nil {
			t.Fatal(err)
		}
	})

	// Rule 12.2: identical -o and --emit-c paths exit 2 and leave no empty file behind.
	t.Run("rule_12_2/same_output_exact", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "app.chi"), cliValidProgram)
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "same", "--emit-c", "same")
		if err := runner.checkExecOK(res, 2, "build", nil); err != nil {
			t.Fatal(err)
		}
		if err := checkUsageStderr(res); err != nil {
			t.Fatal(err)
		}
		if fileExists(filepath.Join(dir, "same")) {
			t.Fatal("empty output file 'same' was not removed on error")
		}
	})

	// Rule 12.2: -o or --emit-c matching the source file exits 2 and preserves the source.
	t.Run("rule_12_2/output_same_as_source", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		srcPath := filepath.Join(dir, "app.chi")
		writeCLIFile(t, srcPath, cliValidProgram)
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "app.chi")
		if err := runner.checkExecOK(res, 2, "build", nil); err != nil {
			t.Fatal(err)
		}
		if err := checkUsageStderr(res); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(srcPath)
		if err != nil || string(got) != cliValidProgram {
			t.Fatalf("source file was modified or removed (err=%v)", err)
		}
	})

	// Rule 12.2: two non-existent output paths differing only in case.
	t.Run("rule_12_2/same_output_case_only", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "app.chi"), cliValidProgram)
		caseInsensitive := dirIsCaseInsensitive(t, dir)
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "out", "--emit-c", "OUT")
		if caseInsensitive {
			if err := runner.checkExecOK(res, 2, "build", nil); err != nil {
				t.Fatal(err)
			}
			if err := checkUsageStderr(res); err != nil {
				t.Fatal(err)
			}
			if fileExists(filepath.Join(dir, "out")) || fileExists(filepath.Join(dir, "OUT")) {
				t.Fatal("empty output file created for case-colliding outputs was not removed")
			}
		} else {
			if err := runner.checkBuildOK(res, "build", "app.chi"); err != nil {
				t.Fatal(err)
			}
			if !fileExists(filepath.Join(dir, "out")) || !fileExists(filepath.Join(dir, "OUT")) {
				t.Fatal("expected both out and OUT on case-sensitive file system")
			}
		}
	})

	// Rule 12.2: output path differing from source only in case on a case-insensitive file system.
	t.Run("rule_12_2/output_same_as_source_case_only", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		srcPath := filepath.Join(dir, "app.chi")
		writeCLIFile(t, srcPath, cliValidProgram)
		if !dirIsCaseInsensitive(t, dir) {
			t.Skip("file system is case-sensitive")
		}
		res := runner.execCmd(dir, runner.bin, "build", "app.chi", "-o", "APP.CHI")
		if err := runner.checkExecOK(res, 2, "build", nil); err != nil {
			t.Fatal(err)
		}
		if err := checkUsageStderr(res); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(srcPath)
		if err != nil || string(got) != cliValidProgram {
			t.Fatalf("source file was modified or removed (err=%v)", err)
		}
	})

	// Rule 12.2: empty output files created during the same-file check are removed on compile error.
	t.Run("rule_12_2/cleanup_on_compile_error", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "bad.chi"), "let x = ;\n")
		res := runner.execCmd(dir, runner.bin, "build", "bad.chi", "-o", "out_exe", "--emit-c", "out.c")
		if err := runner.checkExecOK(res, 1, "compile", nil); err != nil {
			t.Fatal(err)
		}
		if fileExists(filepath.Join(dir, "out_exe")) {
			t.Fatal("out_exe was not removed after compile error")
		}
		if fileExists(filepath.Join(dir, "out.c")) {
			t.Fatal("out.c was not removed after compile error")
		}
	})

	checkCLIErrorOrder(t, runner)
}

type cliEntrySnap struct {
	isDir   bool
	content string
}

func snapshotCLIDir(t *testing.T, root string) map[string]cliEntrySnap {
	t.Helper()
	snap := make(map[string]cliEntrySnap)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			snap[rel] = cliEntrySnap{isDir: true}
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		snap[rel] = cliEntrySnap{content: string(raw)}
		return nil
	})
	if err != nil {
		t.Fatalf("snapshotCLIDir(%s): %v", root, err)
	}
	return snap
}

func assertCLIDirUnchanged(t *testing.T, root string, want map[string]cliEntrySnap) {
	t.Helper()
	got := snapshotCLIDir(t, root)
	if !reflect.DeepEqual(got, want) {
		for k, w := range want {
			g, ok := got[k]
			if !ok {
				t.Fatalf("existing entry %q was removed", k)
			}
			if g != w {
				t.Fatalf("existing entry %q changed: got isDir=%v content=%q, want isDir=%v content=%q",
					k, g.isDir, g.content, w.isDir, w.content)
			}
		}
		for k := range got {
			if _, ok := want[k]; !ok {
				t.Fatalf("new entry %q remained after command", k)
			}
		}
	}
}

// checkCLIErrorOrder checks rules 12.2, 12.3, 12.8, 18.1, 23.3 and 23.14
// (revision 3): the order of usage errors (exit code 2) and compile errors
// (exit code 1) across build and run --record, and that existing files stay
// unchanged and no new file remains afterwards.
func checkCLIErrorOrder(t *testing.T, runner testRunner) {
	t.Helper()

	const (
		modScoreValid  = "pub fn value() -> i64 {\n    return 7\n}\n"
		modScoreLex    = "pub let x = ;\n"
		modScoreType4  = "pub let bad: i32 = true\n\npub fn value() -> i64 {\n    return 7\n}\n"
		modScoreType5  = "pub fn value() -> i64 {\n    let bad: i32 = true\n    return 7\n}\n"
		modOtherValid  = "pub fn extra() -> i64 {\n    return 3\n}\n"
		modOtherLex    = "pub let y = ;\n"
		modOtherType4  = "pub let bad: i32 = true\n\npub fn extra() -> i64 {\n    return 3\n}\n"
		modOtherType5  = "pub fn extra() -> i64 {\n    let bad: i32 = true\n    return 3\n}\n"
		mainOneValid   = "import score\n\nfn main() {\n    print(score.value())\n}\n"
		mainOneLex     = "import score\n\nlet x = ;\n\nfn main() {\n    print(score.value())\n}\n"
		mainOneType4   = "import score\n\nlet bad: i32 = true\n\nfn main() {\n    print(score.value())\n}\n"
		mainOneType5   = "import score\n\nfn main() {\n    let bad: i32 = true\n    print(score.value())\n}\n"
		mainTwoSOValid = "import score\nimport other\n\nfn main() {\n    print(score.value() + other.extra())\n}\n"
		mainTwoOSValid = "import other\nimport score\n\nfn main() {\n    print(score.value() + other.extra())\n}\n"
		mainTwoSOLex   = "import score\nimport other\n\nlet x = ;\n\nfn main() {}\n"
		mainTwoSOType4 = "import score\nimport other\n\nlet bad: i32 = true\n\nfn main() {\n    print(score.value() + other.extra())\n}\n"
		mainTwoSOType5 = "import score\nimport other\n\nfn main() {\n    let bad: i32 = true\n    print(score.value() + other.extra())\n}\n"
		helperCSrc     = "int cli_helper_unused(int x) { return x + 1; }\n"
	)

	type progSetup struct {
		name  string
		files map[string]string
	}
	type cmdAction struct {
		name string
		args []string
	}

	runCase := func(t *testing.T, name string, files map[string]string, args []string, wantExit int, wantDiagPrefix string) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "existing_dir"), 0o755); err != nil {
				t.Fatalf("creating existing_dir: %v", err)
			}
			writeCLIFile(t, filepath.Join(dir, "existing_dir", "keep.txt"), "keep\n")
			writeCLIFile(t, filepath.Join(dir, "helper.c"), helperCSrc)
			writeCLIFile(t, filepath.Join(dir, "keep_out"), "prior-out\n")
			writeCLIFile(t, filepath.Join(dir, "keep.rec"), "prior-rec\n")
			for fn, content := range files {
				writeCLIFile(t, filepath.Join(dir, fn), content)
			}
			before := snapshotCLIDir(t, dir)

			res := runner.execCmd(dir, runner.bin, args...)
			if err := runner.checkExecOK(res, wantExit, args[0], nil); err != nil {
				t.Fatal(err)
			}
			if res.stdout != "" {
				t.Fatalf("expected empty stdout, got %q", res.stdout)
			}
			if wantExit == 2 {
				if err := checkUsageStderr(res); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := checkCompileErrorDiagnostic(res.stderr, wantDiagPrefix, false); err != nil {
					t.Fatal(err)
				}
			}
			assertCLIDirUnchanged(t, dir, before)
		})
	}

	// 1. Checks of options, paths and same files found without creating any file
	// and without reading other modules (12.2, 12.8, 18.1, 23.14): exit 2
	// even if main.chi or an imported file has a lexical error.
	preLexProgs := []progSetup{
		{"valid", map[string]string{"main.chi": mainOneValid, "score.chi": modScoreValid}},
		{"main_lex_err", map[string]string{"main.chi": mainOneLex, "score.chi": modScoreValid}},
		{"imported_lex_err", map[string]string{"main.chi": mainOneValid, "score.chi": modScoreLex}},
	}
	preLexActions := []cmdAction{
		{"build_o_source", []string{"build", "main.chi", "-o", "main.chi", "--emit-c", "out.c"}},
		{"build_emit_c_source_default_o", []string{"build", "main.chi", "--emit-c", "main.chi"}},
		{"build_emit_c_source_explicit_o", []string{"build", "main.chi", "-o", "out_exe", "--emit-c", "main.chi"}},
		{"build_equal_outputs_new", []string{"build", "main.chi", "-o", "same_out", "--emit-c", "same_out"}},
		{"build_equal_outputs_existing", []string{"build", "main.chi", "-o", "keep_out", "--emit-c", "./keep_out"}},
		{"build_o_link", []string{"build", "main.chi", "--link", "helper.c", "-o", "helper.c", "--emit-c", "out.c"}},
		{"build_emit_c_link", []string{"build", "main.chi", "--link", "helper.c", "-o", "out_exe", "--emit-c", "helper.c"}},
		{"run_record_source", []string{"run", "main.chi", "--record", "main.chi"}},
		{"run_record_link", []string{"run", "main.chi", "--link", "helper.c", "--record", "helper.c"}},
		{"run_record_dir", []string{"run", "main.chi", "--record", "existing_dir"}},
	}
	for _, p := range preLexProgs {
		for _, a := range preLexActions {
			runCase(t, "rule_23_14/before_lex/"+a.name+"/"+p.name, p.files, a.args, 2, "")
		}
	}
	// Rule 12.3: -o or --emit-c naming an existing directory exits 2 without
	// leaving the sibling output behind (23.14 does not order 12.3 before lexing).
	buildDirActions := []cmdAction{
		{"build_o_dir", []string{"build", "main.chi", "-o", "existing_dir", "--emit-c", "out.c"}},
		{"build_emit_c_dir", []string{"build", "main.chi", "-o", "out_exe", "--emit-c", "existing_dir"}},
	}
	for _, a := range buildDirActions {
		runCase(t, "rule_12_3/dir_output/"+a.name+"/valid", preLexProgs[0].files, a.args, 2, "")
	}

	// 2. Build output in a directory that does not exist (12.2, 12.3, 23.14):
	// outputs that do not exist yet are created after phases 1..3 and before
	// phase 4, so lexical errors (1) come first, and usage errors (2) come
	// before type errors.
	missingDirProgs := []struct {
		name     string
		files    map[string]string
		wantExit int
		wantDiag string
	}{
		{"valid", map[string]string{"main.chi": mainOneValid, "score.chi": modScoreValid}, 2, ""},
		{"main_lex_err", map[string]string{"main.chi": mainOneLex, "score.chi": modScoreValid}, 1, "error[E1005] main.chi:3:9:"},
		{"imported_lex_err", map[string]string{"main.chi": mainOneValid, "score.chi": modScoreLex}, 1, "error[E1005] score.chi:1:13:"},
		{"main_phase4_type_err", map[string]string{"main.chi": mainOneType4, "score.chi": modScoreValid}, 2, ""},
		{"main_phase5_type_err", map[string]string{"main.chi": mainOneType5, "score.chi": modScoreValid}, 2, ""},
		{"imported_phase4_type_err", map[string]string{"main.chi": mainOneValid, "score.chi": modScoreType4}, 2, ""},
		{"imported_phase5_type_err", map[string]string{"main.chi": mainOneValid, "score.chi": modScoreType5}, 2, ""},
	}
	missingDirBuildActions := []cmdAction{
		{"build_o_missing_dir", []string{"build", "main.chi", "-o", filepath.Join("no_such_dir", "out_exe"), "--emit-c", "out.c"}},
		{"build_emit_c_missing_dir", []string{"build", "main.chi", "-o", "out_exe", "--emit-c", filepath.Join("no_such_dir", "out.c")}},
		{"build_emit_c_missing_dir_keep_existing", []string{"build", "main.chi", "-o", "keep_out", "--emit-c", filepath.Join("no_such_dir", "out.c")}},
	}
	for _, p := range missingDirProgs {
		for _, a := range missingDirBuildActions {
			runCase(t, "rule_23_14/missing_dir/"+a.name+"/"+p.name, p.files, a.args, p.wantExit, p.wantDiag)
		}
	}

	// By 18.1 and 23.14, the file of --record is created after the build, so a
	// missing parent directory on --record exits 1 on both lexical and type
	// errors (and an existing record stays unchanged when the build fails).
	recordCreateProgs := []struct {
		name     string
		files    map[string]string
		args     []string
		wantExit int
		wantDiag string
	}{
		{"missing_dir_valid", map[string]string{"main.chi": mainOneValid, "score.chi": modScoreValid}, []string{"run", "main.chi", "--record", filepath.Join("no_such_dir", "out.rec")}, 2, ""},
		{"missing_dir_main_lex_err", map[string]string{"main.chi": mainOneLex, "score.chi": modScoreValid}, []string{"run", "main.chi", "--record", filepath.Join("no_such_dir", "out.rec")}, 1, "error[E1005] main.chi:3:9:"},
		{"missing_dir_imported_lex_err", map[string]string{"main.chi": mainOneValid, "score.chi": modScoreLex}, []string{"run", "main.chi", "--record", filepath.Join("no_such_dir", "out.rec")}, 1, "error[E1005] score.chi:1:13:"},
		{"missing_dir_main_type_err", map[string]string{"main.chi": mainOneType4, "score.chi": modScoreValid}, []string{"run", "main.chi", "--record", filepath.Join("no_such_dir", "out.rec")}, 1, "error[E4001] main.chi:3:16:"},
		{"missing_dir_imported_type_err", map[string]string{"main.chi": mainOneValid, "score.chi": modScoreType4}, []string{"run", "main.chi", "--record", filepath.Join("no_such_dir", "out.rec")}, 1, "error[E4001] score.chi:1:20:"},
		{"existing_rec_main_lex_err", map[string]string{"main.chi": mainOneLex, "score.chi": modScoreValid}, []string{"run", "main.chi", "--record", "keep.rec"}, 1, "error[E1005] main.chi:3:9:"},
		{"existing_rec_main_type_err", map[string]string{"main.chi": mainOneType4, "score.chi": modScoreValid}, []string{"run", "main.chi", "--record", "keep.rec"}, 1, "error[E4001] main.chi:3:16:"},
	}
	for _, tc := range recordCreateProgs {
		runCase(t, "rule_18_1_23_14/record_after_build/"+tc.name, tc.files, tc.args, tc.wantExit, tc.wantDiag)
	}

	// 3. Output or --record that is the file of an imported module (12.2, 18.1,
	// 23.3, 23.14): all files are read and checked for phases 1..3 first, then
	// imported-module aliasing is a usage error (2) before phase 4.
	importedAliasProgs := []struct {
		name     string
		files    map[string]string
		wantExit int
		wantDiag string
	}{
		{"valid", map[string]string{"main.chi": mainTwoSOValid, "score.chi": modScoreValid, "other.chi": modOtherValid}, 2, ""},
		{"main_phase4_type_err", map[string]string{"main.chi": mainTwoSOType4, "score.chi": modScoreValid, "other.chi": modOtherValid}, 2, ""},
		{"main_phase5_type_err", map[string]string{"main.chi": mainTwoSOType5, "score.chi": modScoreValid, "other.chi": modOtherValid}, 2, ""},
		{"other_imported_phase4_type_err", map[string]string{"main.chi": mainTwoOSValid, "score.chi": modScoreValid, "other.chi": modOtherType4}, 2, ""},
		{"other_imported_phase5_type_err", map[string]string{"main.chi": mainTwoSOValid, "score.chi": modScoreValid, "other.chi": modOtherType5}, 2, ""},
		{"lex_err_in_other_imported_before", map[string]string{"main.chi": mainTwoOSValid, "score.chi": modScoreValid, "other.chi": modOtherLex}, 1, "error[E1005] other.chi:1:13:"},
		{"lex_err_in_other_imported_after", map[string]string{"main.chi": mainTwoSOValid, "score.chi": modScoreValid, "other.chi": modOtherLex}, 1, "error[E1005] other.chi:1:13:"},
		{"lex_err_in_main", map[string]string{"main.chi": mainTwoSOLex, "score.chi": modScoreValid, "other.chi": modOtherValid}, 1, "error[E1005] main.chi:4:9:"},
	}
	importedAliasActions := []cmdAction{
		{"build_o", []string{"build", "main.chi", "-o", "score.chi", "--emit-c", "out.c"}},
		{"build_emit_c", []string{"build", "main.chi", "-o", "out_exe", "--emit-c", "score.chi"}},
		{"run_record", []string{"run", "main.chi", "--record", "score.chi"}},
	}
	for _, p := range importedAliasProgs {
		for _, a := range importedAliasActions {
			runCase(t, "rule_23_14/imported_module_alias/"+a.name+"/"+p.name, p.files, a.args, p.wantExit, p.wantDiag)
		}
	}
}

// TestInterpCLI checks reference interpreter command-line rules 12.2 and 12.5:
// .chi file check, option order, repeated/unknown options, missing/extra files,
// unreadable files, and paths containing a byte below 0x20.
func TestInterpCLI(t *testing.T) {
	runner := setupCLITest(t, implConfig{
		name: "interpreter", kind: implInterp,
		cmdDir: "../interp/cmd/interp", binName: "interp",
	})

	okCases := []struct {
		name string
		args []string
	}{
		{"file_only", []string{"ok.chi"}},
		{"file_then_vclock", []string{"ok.chi", "--virtual-clock"}},
		{"vclock_then_file", []string{"--virtual-clock", "ok.chi"}},
	}
	for _, tc := range okCases {
		tc := tc
		t.Run("rule_12_5/valid/"+tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeCLIFile(t, filepath.Join(dir, "ok.chi"), cliValidProgram)
			res := runner.execCmd(dir, runner.bin, tc.args...)
			if err := runner.checkExecOK(res, 0, "run", nil); err != nil {
				t.Fatal(err)
			}
			if res.stdout != "42\n" {
				t.Fatalf("stdout = %q, want %q", res.stdout, "42\n")
			}
		})
	}

	errCases := []struct {
		name  string
		setup func(t *testing.T, dir string)
		args  []string
	}{
		{"no_args", nil, nil},
		{"only_option", nil, []string{"--virtual-clock"}},
		{"two_files", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "a.chi"), cliValidProgram)
			writeCLIFile(t, filepath.Join(dir, "b.chi"), cliValidProgram)
		}, []string{"a.chi", "b.chi"}},
		{"repeated_vclock", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "ok.chi"), cliValidProgram)
		}, []string{"--virtual-clock", "ok.chi", "--virtual-clock"}},
		{"unknown_option", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "ok.chi"), cliValidProgram)
		}, []string{"--sanitize", "ok.chi"}},
		{"unknown_option_record_version", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "ok.chi"), cliValidProgram)
		}, []string{"--record-version", "v0.6.1", "ok.chi"}},
		{"unknown_option_record_version_with_replay", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "ok.chi"), cliValidProgram)
			writeCLIFile(t, filepath.Join(dir, "ok.rec"), recordHead([]byte(cliValidProgram)))
		}, []string{"--record-version", "v0.6.1", "ok.chi", "--replay", "ok.rec"}},
		{"unknown_option_record_version_with_matching_replay", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "ok.chi"), cliValidProgram)
			writeCLIFile(t, filepath.Join(dir, "ok.rec"), recordHeadFor("v0.6.1", []byte(cliValidProgram)))
		}, []string{"--record-version", "v0.6.1", "ok.chi", "--replay", "ok.rec"}},
		{"unknown_short_option", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "ok.chi"), cliValidProgram)
		}, []string{"-o", "ok.chi"}},
		{"non_chi_extension", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "ok.txt"), cliValidProgram)
		}, []string{"ok.txt"}},
		{"bare_dot_chi", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, ".chi"), cliValidProgram)
		}, []string{".chi"}},
		{"unreadable_missing_file", nil, []string{"missing.chi"}},
		{"control_byte_in_path", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "bad\tname.chi"), cliValidProgram)
		}, []string{"bad\tname.chi"}},
		{"control_byte_in_replay_path", func(t *testing.T, dir string) {
			writeCLIFile(t, filepath.Join(dir, "ok.chi"), cliValidProgram)
			writeCLIFile(t, filepath.Join(dir, "bad\trec.rec"), recordHead([]byte(cliValidProgram)))
		}, []string{"--replay", "bad\trec.rec", "ok.chi"}},
	}
	for _, tc := range errCases {
		tc := tc
		t.Run("rule_12_5/usage_error/"+tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tc.setup != nil {
				tc.setup(t, dir)
			}
			res := runner.execCmd(dir, runner.bin, tc.args...)
			if err := runner.checkExecOK(res, 2, "interp", nil); err != nil {
				t.Fatal(err)
			}
			if err := checkUsageStderr(res); err != nil {
				t.Fatal(err)
			}
			if res.stdout != "" {
				t.Fatalf("stdout = %q, want empty", res.stdout)
			}
		})
	}
}
