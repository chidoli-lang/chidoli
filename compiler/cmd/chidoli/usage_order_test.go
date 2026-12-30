package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Rules 12.2, 18.1 and 23.14. These conflicts need no module loading.
func TestUsageBeforeLexing(t *testing.T) {
	for _, bad := range []string{"single", "main", "import"} {
		t.Run(bad, func(t *testing.T) {
			files := map[string]string{"main": "fn main() {}\n\x00\n"}
			switch bad {
			case "main":
				files["main"] = "import a\n" + files["main"]
				files["a"] = ""
			case "import":
				files["main"] = "import a\n\nfn main() {}\n"
				files["a"] = "\x00\n"
			}
			source := writeModules(t, files)
			dir := filepath.Dir(source)
			out, link, loop := filepath.Join(dir, "out"), filepath.Join(dir, "link.c"), filepath.Join(dir, "loop")
			testFile(t, link, "/* link input */\n", 0600)
			if err := os.Symlink("loop", loop); err != nil {
				t.Fatal(err)
			}
			old, hard := testFile(t, filepath.Join(dir, "old"), "old output\n", 0600), filepath.Join(dir, "hard")
			if err := os.Link(old, hard); err != nil {
				t.Fatal(err)
			}
			for _, row := range []struct {
				name, command, diagnostic string
				flags                     []string
			}{
				{"source-exe", "build", "distinct", []string{"-o", source}},
				{"source-c", "build", "distinct", []string{"-o", out, "--emit-c", source}},
				{"equal-outputs", "build", "distinct", []string{"-o", out, "--emit-c", out}},
				{"equal-existing-outputs", "build", "distinct", []string{"-o", old, "--emit-c", hard}},
				{"missing-exe-source-c", "build", "distinct", []string{"-o", filepath.Join(dir, "missing", "out"), "--emit-c", source}},
				{"link-output", "build", "distinct", []string{"-o", out, "--emit-c", link, "--link", link}},
				{"loop-output", "build", "symbolic links", []string{"-o", loop}},
				{"directory-output", "build", "output must be a regular file", []string{"-o", dir}},
				{"source-record", "run", "distinct", []string{"--record", source}},
				{"link-record", "run", "distinct", []string{"--record", link, "--link", link}},
				{"loop-record", "run", "usage error:", []string{"--record", loop}},
			} {
				t.Run(row.name, func(t *testing.T) {
					requireUsageOrderExit(t, 2, row.diagnostic, append([]string{row.command, source}, row.flags...)...)
					for name, contents := range files {
						requireFileContents(t, filepath.Join(dir, name+".chi"), contents)
					}
					requireFileContents(t, link, "/* link input */\n")
					requireFileContents(t, old, "old output\n")
					checkAbsent(t, out)
				})
			}
		})
	}
}

// Rules 12.2, 18.1 and 23.14. Creation errors belong to reservation or recording.
func TestUsageAfterLexing(t *testing.T) {
	for _, bad := range []struct {
		name, main, imported string
		lex                  bool
	}{
		{"single-lex", "fn main() {}\n\x00\n", "", true},
		{"main-lex", "import a\n\nfn main() {}\n\x00\n", " ", true},
		{"import-lex", "import a\n\nfn main() {}\n", "\x00\n", true},
		{"single-type", "fn main() {\n    let x: i32 = true\n}\n", "", false},
		{"import-type", "import a\n\nfn main() {}\n", "let x: i32 = true\n", false},
	} {
		t.Run(bad.name, func(t *testing.T) {
			files := map[string]string{"main": bad.main}
			if bad.imported != "" {
				files["a"] = bad.imported
			}
			source := writeModules(t, files)
			dir := filepath.Dir(source)
			out, upper := filepath.Join(dir, "out"), filepath.Join(dir, "OUT")
			code, diagnostic, compileError := 2, "usage error:", "error[E4001]"
			if bad.lex {
				code, diagnostic, compileError = 1, "error[E1001]", "error[E1001]"
			}
			t.Run("missing-directory", func(t *testing.T) {
				cPath := filepath.Join(dir, "missing", "out.c")
				requireUsageOrderExit(t, code, diagnostic, "build", source, "-o", out, "--emit-c", cPath)
				checkAbsent(t, out)
				checkAbsent(t, cPath)
			})
			t.Run("case-alias", func(t *testing.T) {
				if _, err := os.Stat(filepath.Join(dir, "MAIN.CHI")); os.IsNotExist(err) {
					t.Skip("test directory is on a case-sensitive file system")
				} else if err != nil {
					t.Fatal(err)
				}
				want := diagnostic
				if !bad.lex {
					want = "distinct"
				}
				requireUsageOrderExit(t, code, want, "build", source, "-o", out, "--emit-c", upper)
				checkAbsent(t, out)
				checkAbsent(t, upper)
			})
			t.Run("record-after-build", func(t *testing.T) {
				const contents = "old record\n"
				record := testFile(t, filepath.Join(dir, "record"), contents, 0600)
				for _, path := range []string{record, filepath.Join(dir, "missing", "record"), out} {
					requireUsageOrderExit(t, 1, compileError, "run", source, "--record", path)
				}
				requireFileContents(t, record, contents)
				checkAbsent(t, out)
			})
			t.Run("outputs-preserved", func(t *testing.T) {
				const contents = "old output\n"
				testFile(t, out, contents, 0600)
				cPath := filepath.Join(dir, "out.c")
				requireUsageOrderExit(t, 1, compileError, "build", source, "-o", out, "--emit-c", cPath)
				requireFileContents(t, out, contents)
				checkAbsent(t, cPath)
				testFile(t, cPath, contents, 0600)
				requireUsageOrderExit(t, 1, compileError, "build", source, "-o", out, "--emit-c", cPath)
				requireFileContents(t, out, contents)
				requireFileContents(t, cPath, contents)
			})
		})
	}
}

// Rules 23.3 and 23.14. The third file can stop loading even if the aliased
// module has already been read.
func TestModuleUsageBetweenPhases(t *testing.T) {
	for _, lexical := range []bool{false, true} {
		name, third, code, diagnostic := "type", "", 2, "distinct"
		if lexical {
			name, third, code, diagnostic = "lex", "\x00\n", 1, "error[E1001]"
		}
		t.Run(name, func(t *testing.T) {
			const module = "let x: i32 = true\n"
			source := writeModules(t, map[string]string{
				"main": "import a\nimport b\nimport c\n\nfn main() {}\n",
				"a":    module, "b": third, "c": "",
			})
			dir := filepath.Dir(source)
			if lexical {
				diagnostic += " " + filepath.Join(dir, "b.chi")
			}
			a, out := filepath.Join(dir, "a.chi"), filepath.Join(dir, "out")
			for _, row := range []struct {
				name string
				args []string
			}{
				{"exe", []string{"build", source, "-o", a}},
				{"c", []string{"build", source, "-o", out, "--emit-c", a}},
				{"record", []string{"run", source, "--record", a}},
			} {
				t.Run(row.name, func(t *testing.T) {
					requireUsageOrderExit(t, code, diagnostic, row.args...)
					requireFileContents(t, a, module)
					checkAbsent(t, out)
				})
			}
		})
	}
}

func requireUsageOrderExit(t *testing.T, want int, diagnostic string, args ...string) {
	t.Helper()
	var stderr bytes.Buffer
	if code := run(args, &stderr); code != want || !strings.Contains(stderr.String(), diagnostic) {
		t.Fatalf("%v: exit %d and stderr %q, want exit %d and %q", args, code, &stderr, want, diagnostic)
	}
}
