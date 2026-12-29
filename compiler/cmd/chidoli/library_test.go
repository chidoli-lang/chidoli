package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestLibraryC(t *testing.T) {
	bin := testCLI(t)
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	sources, err := filepath.Abs("testdata/library")
	if err != nil {
		t.Fatal(err)
	}
	run := func(tool string, args ...string) string {
		t.Helper()
		cmd := testCommand(t, tool, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", tool, args, err, out)
		}
		return string(out)
	}
	for _, name := range []string{"stack", "game", "other"} {
		source := filepath.Join(sources, name+".chi")
		testFile(t, filepath.Join(dir, name+".h"), run(bin, "check", "--c-header", source), 0600)
		run(bin, "build", "--library", "--virtual-clock", "--no-cache", "--emit-c", name+".generated.c", source)
	}
	flags := []string{"-std=c11", "-Wall", "-Wextra", "-Werror", "-pthread", "-I", dir}
	host := func(name, image string, objects ...string) {
		t.Helper()
		args := slices.Concat(flags, []string{filepath.Join(sources, name+".c"), "-o", image}, objects)
		if runtime.GOOS == "linux" {
			args = append(args, "-lm")
		}
		run(clang, args...)
	}
	host("stack", "deep", "stack.o")
	var stderr bytes.Buffer
	deep := testCommand(t, filepath.Join(dir, "deep"))
	deep.Stderr = &stderr
	if err := deep.Run(); err != nil || strings.Count(stderr.String(), "stop[R0401] ") != 2 {
		t.Fatalf("35.6 stack: %v, stderr %s", err, &stderr)
	}
	down, err := os.ReadFile(filepath.Join(sources, "stack.chi"))
	if err != nil {
		t.Fatal(err)
	}
	const byteFunctions = `
fn decode[T](data: ref []u8, value: T) {
    var at = 0
    let result: Option[[1][1][1]u8] = read_bytes(data, mut at)
}

fn unused_generic[T](data: ref []u8, value: T) {
    var at = 0
    let result: Option[[1][1][1][1][1]u8] = read_bytes(data, mut at)
}

fn unused(data: ref []u8) {
    decode(data, 0)
}
`
	byteLibrary := testFile(t, filepath.Join(dir, "bytes.chi"), string(down)+byteFunctions, 0600)
	run(bin, "build", "--library", "--no-cache", byteLibrary)
	host("stack", "bytes", "-DCHD_TEST_BYTE_RESERVE", "bytes.o")
	run(filepath.Join(dir, "bytes"))
	checkRun := func(image string) {
		t.Helper()
		var diagnostics bytes.Buffer
		cmd := testCommand(t, filepath.Join(dir, image))
		cmd.Stderr = &diagnostics
		out, err := cmd.Output()
		const want = "1.25\n-2.5\n3.0517578125e-05\n1e+20\n"
		if err != nil || string(out) != want {
			t.Fatalf("%s: %v, stdout %q, stderr %s", image, err, out, &diagnostics)
		}
		for code, count := range map[string]int{"0301": 2, "0501": 2, "0502": 6, "0503": 1, "0506": 1} {
			if got := strings.Count(diagnostics.String(), "stop[R"+code+"] "); got != count {
				t.Errorf("%s: R%s count %d, want %d\n%s", image, code, got, count, &diagnostics)
			}
		}
		if strings.Contains(diagnostics.String(), "decimal comma tested") {
			t.Log("35.10 decimal-comma locale exercised")
		}
	}
	host("game", "linked", "game.o", "other.o")
	checkRun("linked")
	allowed := strings.Fields("bcmp bzero clock_gettime memchr memcmp memcpy memmove memset snprintf sprintf sqrt sqrtf strcpy strlen trunc truncf write writev")
	for _, library := range []struct {
		name, external, exports string
	}{
		{"game", "host_call", "game_big game_big_check game_border game_clock game_frame game_host game_inspect game_oops game_open game_other game_output game_print game_room game_start game_step game_try game_twice"},
		{"other", "", "EOF other_open other_start"},
		{"stack", "", "demo_down demo_start"},
	} {
		symbols := run("nm", "-g", "-P", library.name+".o")
		var defined, undefined []string
		for _, line := range strings.Split(strings.TrimSpace(symbols), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				t.Fatalf("unexpected nm line %q", line)
			}
			name := fields[0]
			if runtime.GOOS == "darwin" {
				name = strings.TrimPrefix(name, "_")
			}
			if fields[1] == "U" {
				undefined = append(undefined, name)
				if !strings.HasPrefix(name, "_") && name != library.external && !slices.Contains(allowed, name) {
					t.Errorf("35.4 %s needs %s", library.name, name)
				}
			} else {
				defined = append(defined, name)
			}
		}
		slices.Sort(defined)
		if strings.Join(defined, " ") != library.exports || library.external != "" && !slices.Contains(undefined, library.external) {
			t.Errorf("35.4 %s symbols:\n%s", library.name, symbols)
		}
		t.Logf("%s undefined symbols on %s: %v", library.name, runtime.GOOS, undefined)
	}

	generatedFlags := generatedCFlags(cCompilerFlags(false, clangCompiler, runtime.GOARCH), clangCompiler)
	for _, variant := range []struct {
		name  string
		flags []string
	}{
		{name: "standalone"},
		{name: "sanitized", flags: []string{"-fsanitize=address,undefined", "-fno-sanitize-recover=all", "-DCHD_TEST_ASAN"}},
	} {
		game, other := variant.name+"-game.o", variant.name+"-other.o"
		args := slices.Concat(generatedFlags, variant.flags, []string{"-fPIC", "-c"})
		run(clang, slices.Concat(args, []string{"game.generated.c", "-o", game})...)
		run(clang, slices.Concat(args, []string{"other.generated.c", "-o", other})...)
		host("game", variant.name, slices.Concat(variant.flags, []string{game, other})...)
		checkRun(variant.name)
	}
}

func TestLibraryOptions(t *testing.T) {
	for _, args := range [][]string{
		{"run", "--library"}, {"check", "--library"}, {"fmt", "--library"},
		{"build", "--library", "--library"}, {"build", "--library", "--sanitize"},
		{"build", "--link", "external.c", "--library"}, {"build", "--library", "--c-header"},
		{"build", "--library", "--record", "trace"}, {"build", "--library", "--replay", "trace"},
	} {
		if _, err := parseOptions(append(args, "a.chi")); err == nil {
			t.Errorf("12.2 accepted %v", args)
		}
	}
	dir := t.TempDir()
	source := testFile(t, filepath.Join(dir, "bad.chi"), "fn call() {\n    main()\n}\n", 0600)
	output := filepath.Join(dir, "output.o")
	generated := filepath.Join(dir, "output.c")
	var diagnostics bytes.Buffer
	if code := run([]string{"build", "--library", "-o", output, "--emit-c", generated, source}, &diagnostics); code != 1 ||
		!strings.HasPrefix(diagnostics.String(), "error[E3013] "+source+":1:1:") ||
		!strings.Contains(diagnostics.String(), "Write `export \"c_name\" fn`") ||
		!strings.Contains(diagnostics.String(), "error[E3001]") {
		t.Fatalf("35.4 missing exports: %d, %s", code, &diagnostics)
	}
	checkAbsent(t, output)
	checkAbsent(t, generated)
	good := testFile(t, filepath.Join(dir, "good.chi"), exports, 0600)
	diagnostics.Reset()
	if code := run([]string{"build", "--library", "-o", output, "--emit-c", output, good}, &diagnostics); code != 2 {
		t.Fatalf("12.2 output conflict: %d, %s", code, &diagnostics)
	}
	checkAbsent(t, output)
	diagnostics.Reset()
	if code := run([]string{"build", "--library", "--no-cache", "-o", output, good}, &diagnostics); code != 0 {
		t.Fatalf("35.4 -o: %d, %s", code, &diagnostics)
	}
	if info, err := os.Stat(output); err != nil || info.Size() == 0 || info.Mode()&0111 != 0 {
		t.Fatalf("object output: %v, %v", info, err)
	}
}

func TestLibraryStackRetryAndStoredObject(t *testing.T) {
	const source = `export "retry_start"

fn leaf(n: i64) -> i64 {
    return n + 1
}

export "retry_body" fn body(n: i64) -> i64 {
    let input = n
    return leaf(input)
}
`
	clang, err := exec.LookPath("clang")
	if err != nil {
		t.Fatal(err)
	}
	cache := setupResults(t)
	t.Setenv("REAL_CC", clang)
	testFile(t, "p.chi", source, 0600)
	testFile(t, os.Getenv("CC"), `#!/bin/sh
set -eu
if [ "$1" = --version ]; then exec "$REAL_CC" "$@"; fi
compile=no
pic=no
for arg do
    case "$arg" in
        -c) compile=yes ;;
        -fPIC) pic=yes ;;
        -lm|-Wl,-stack_size*) exit 1 ;;
        *.c) file=$arg ;;
        *.o) image=$arg ;;
    esac
done
test "$compile/$pic" = yes/yes
"$REAL_CC" "$@"
case "$TMPDIR" in
    */retry/retry)
        grep -q '^CHD_STACK_UNOPTIMIZED .*noinline.* chdu_body(' "$file"
        printf 4 >> calls
        exit 0
        ;;
    */retry)
        grep -q '^static .*noinline.* chdu_leaf(' "$file"
        printf 3 >> calls
        ;;
    */inline)
        grep -q '^static .*always_inline.* chdu_leaf(' "$file"
        grep -q '^static .*noinline.* chdu_body(' "$file"
        printf 1 >> calls
        ;;
    *)
        cp "$file" first.c
        printf 2 >> calls
        ;;
esac
printf 'p.chi:1:chdu_body.cold\t65536\tstatic\n' >> "${image%.o}.su"
`, 0700)
	buildResult(t, "first.o", "--library")
	buildResult(t, "second.o", "--library")
	requireFileContents(t, "calls", "1234")
	resultEntries(t, cache, 1)
	original, err := os.ReadFile("first.c")
	if err != nil {
		t.Fatal(err)
	}
	requireFileContents(t, "first.o.c", string(original))
	requireFileContents(t, "second.o.c", string(original))
	object, err := os.ReadFile("first.o")
	if err != nil || len(object) == 0 {
		t.Fatalf("first object: %v, %d bytes", err, len(object))
	}
	requireFileContents(t, "second.o", string(object))
}
