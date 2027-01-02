package cgen

import (
	"embed"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/ast"
	"github.com/chidoli-lang/chidoli/compiler/check"
)

func TestArenaRegionPadding(t *testing.T) {
	// Each open arena costs at least 24 stack bytes and loses at most
	// MaxAlignment-1 bytes when rounding up its base (14.13).
	const needed = (check.StackBudget / 24) * (check.MaxAlignment - 1)
	_, size, _ := strings.Cut(cProcessArena, "#define CHD_REGION_SIZE ")
	var mib int64
	if _, err := fmt.Sscanf(size, "(CHD_ARENA_BUDGET + (INT64_C(%d) << 20))", &mib); err != nil {
		t.Fatal("cannot read CHD_REGION_SIZE padding")
	}
	if mib<<20 < needed {
		t.Errorf("CHD_REGION_SIZE reserves %d MiB for alignment, need %d bytes", mib, needed)
	}
}

func TestRuntimeSharesAlignment(t *testing.T) {
	code := translateConstantData(t, "fn main() {}\n")
	generatedSymbol(t, code, "chd_align_up")
	reserve := generatedSymbol(t, code, "chd_try_reserve")
	if !strings.Contains(reserve, "start = chd_align_up(a->used, align);") {
		t.Fatal("arena reservation must use the shared alignment helper")
	}
}

func TestRuntimeStackCounterArray(t *testing.T) {
	code := translateConstantData(t, "fn main() {}\n")
	if !strings.Contains(code, "\nstatic uint64_t chd_used[1];\n") {
		t.Fatal("the stack counter must use a one-element array so Clang's IPSCCPPass skips tracking it through long call chains")
	}
}

// 12.4, 14.7–14.9, 18.2–18.4, 20.4, 21.8, 23.15, 25.6, 26.7, 27.2–27.5 and 33.6.
func TestRuntimeParts(t *testing.T) {
	const entry = "process.c"
	const scalar = "extern \"step\" fn step(x: i64) -> i64\n\n"
	const resource = "resource File\n\n" +
		"extern \"open_file\" fn open_file() -> Option[File]\n\n" +
		"extern \"close_file\" fn close_file(file: move File, bytes: mut []u8) -> i64\n\n"
	const arena = "fn main() {\n    arena work(64) {\n        "
	const endArena = "\n    }\n}\n"
	lines, files := runtimePartLines(t)
	allocators := map[string]string{"pool": "chd_pool_alloc", "map": "chd_map_alloc"}
	for _, tc := range []struct {
		name, source, before, after string
	}{
		{"ordinary", "", "", entry},
		{"parallel", "fn step() {}\n\nfn main() {\n    parallel p in parts(1, 1) {\n        step()\n    }\n}\n",
			"", "parallel.c parallel_threads.c " + entry},
		{"attempt", "fn step() -> i64 {\n    return 0\n}\n\n" + arena + "let r = attempt(mut work, step())" + endArena, "attempt.c", "attempt.c " + entry},
		{"attempt pool", "fn step(p: mut Pool[u8]) -> i64 {\n    return 0\n}\n\n" + arena + "var p: Pool[u8] = alloc_pool(mut work, 0)\n        let r = attempt(mut work, step(mut p))" + endArena, "handle.c pool.c saves.c attempt.c attempt_pools.c", "pool.c saves.c attempt.c attempt_pools.c " + entry},
		{"fixed bytes", arena + "var data: List[u8] = alloc_list(mut work, 1)\n        append_bytes(mut data, true)" + endArena, "", entry},
		{"cursor bytes", arena + "var data: List[u8] = alloc_list(mut work, 5)\n        let value: Option[bool] = Some(true)\n        append_bytes(mut data, value)" + endArena, "bytes.c", entry},
		{"record", "", "", "trace.c record.c " + entry},
		{"replay", "", "", "trace.c replay.c " + entry},
		{"handle", "fn keep(h: Handle[u8]) {}\n\n", "handle.c", entry},
		{"saves", "fn keep(s: ref Saves[Pool[u8]]) {}\n\n", "handle.c pool.c saves.c", "pool.c saves.c " + entry},
		{"managed saves", "struct World {\n    p: Pool[u8]\n    items: List[u8]\n}\n\nfn keep(s: ref Saves[World]) {}\n\n",
			"handle.c pool.c saves.c saved_views.c saves.c", "pool.c saves.c saved_views.c saves.c " + entry},
		{"pool", arena + "let p: Pool[u8] = alloc_pool(mut work, 1)" + endArena, "handle.c pool.c", "pool.c " + entry},
		{"map", arena + "let m: Map[u8, i64] = alloc_map(mut work, 1)" + endArena, "map.c", "map.c " + entry},
		{"columns", "struct Row {\n    x: u8\n}\n\nfn keep(rows: ref soa []Row) {}\n\n", "", entry},
		{"modules", "import support\n\n", "", entry},
		{"external", scalar, "", entry},
		{"resource", resource, "", entry},
		{"record_external", scalar, "abi_trace.c", "trace.c record.c " + entry},
		{"replay_external", scalar, "abi_trace.c", "trace.c replay.c " + entry},
		{"record_resource", resource, "abi_trace.c resource_bytes.c", "trace.c record.c resource_bytes.c resource_record.c " + entry},
		{"replay_resource", resource, "abi_trace.c resource_bytes.c resource_replay_decls.c",
			"trace.c replay.c replay_more.c replay.c resource_bytes.c resource_replay.c " + entry},
	} {
		wantBefore := strings.Fields("preamble.c abi.c " + tc.before)
		if tc.name == "parallel" {
			wantBefore = strings.Fields("preamble.c abi.c parallel.c abi.c")
		}
		environment := "process_arena.c "
		if tc.name == "parallel" {
			environment += "parallel_threads.c "
		}
		wantAfter := strings.Fields(environment + "preamble.c process_arena.c preamble.c process_arena.c " + tc.after)
		for _, file := range slices.Concat(wantBefore, wantAfter) {
			delete(files, file)
		}
		t.Run(tc.name, func(t *testing.T) {
			const path = "main.chi"
			source := tc.source
			if !strings.Contains(source, "fn main(") {
				source += "fn main() {}\n"
			}
			tree := parse(t, source)
			if tc.name == "modules" {
				// Supply the metadata for the imported, empty module.
				tree.Modules = []ast.Module{{Path: path, Lines: 4}, {Name: "support", Path: "support.chi", Lines: 1}}
				tree.Imports = map[*ast.Import]ast.ImportTarget{tree.Decls[0].(*ast.Import): {File: 1}}
			}
			trace := Recording{Replay: strings.HasPrefix(tc.name, "replay")}
			if trace.Replay || strings.HasPrefix(tc.name, "record") {
				trace.Hash = strings.Repeat("a", 64)
			}
			var out strings.Builder
			if _, diagnostic, err := trace.Translate(tree, path, false, nil, &out); diagnostic != nil || err != nil {
				t.Fatalf("translate: %v, %v", diagnostic, err)
			}
			before, after, ok := strings.Cut(out.String(), "void chdu_main(void) {")
			if !ok {
				t.Fatal("missing generated main body")
			}
			wantBefore = append(wantBefore, "begin_run.c")
			if tc.name == "cursor bytes" {
				wantBefore[len(wantBefore)-2], wantBefore[len(wantBefore)-1] = "begin_run.c", "bytes.c"
			}
			gotBefore, gotAfter := runtimePartNames(before, lines), runtimePartNames(after, lines)
			if !slices.Equal(gotBefore, wantBefore) || !slices.Equal(gotAfter, wantAfter) {
				t.Errorf("got  before %v, after %v\nwant before %v, after %v", gotBefore, gotAfter, wantBefore, wantAfter)
			}
			params, begin, finish := "void", "", ""
			if trace.Replay {
				params = "int argc, char **argv"
				begin = "    if (argc != 2) _Exit(103);\n    chd_begin(argv[1]);\n"
				// Replay cases append fn main after the source prefix, with main in column 4.
				line := strings.Count(tc.source, "\n") + 1
				finish = fmt.Sprintf("    if (chd_next() != EOF) chd_mismatch(\"R0602\", %d, 4, \"unused record lines\");\n", line)
			} else if trace.Hash != "" {
				params = "int argc, char **argv"
				begin = "    if (argc != 2) _Exit(103);\n    (void)argv;\n    chd_begin();\n"
			}
			mainCall := "    chdu_main();\n"
			if tc.name == "parallel" {
				mainCall = "    chd_pool_start();\n" + mainCall
				finish += "    chd_pool_finish();\n"
			}
			for _, part := range []struct {
				name, text string
			}{
				{"main parameters", "\nint main(" + params + ") {\n    if (signal("},
				{"trace beginning after output signals", "        chd_fail(\"internal error: could not ignore output signals\\n\");\n" + begin + "#ifdef __APPLE__\n"},
				{"main and shutdown", mainCall + finish + "    return NULL;\n"},
			} {
				if !strings.Contains(after, part.text) {
					t.Errorf("missing %s in entry point: %q", part.name, part.text)
				}
			}
			if name := allocators[tc.name]; name != "" {
				body := regexp.MustCompile(`(?m)^static void \*?` + name + `\([^;{}]*\)\s*\{`)
				early := len(body.FindAllStringIndex(before, -1))
				late := len(body.FindAllStringIndex(after, -1))
				if early != 0 || late != 1 {
					t.Errorf("%s bodies before/after chdu_main = %d/%d, want 0/1", name, early, late)
				}
			}
		})
	}
	t.Run("library", func(t *testing.T) {
		tree := parse(t, "export \"start\"\n\nexport \"call\" fn call_it() {}\n")
		var out strings.Builder
		if _, diagnostic, err := TranslateLibrary(tree, "main.chi", false, nil, &out); diagnostic != nil || err != nil {
			t.Fatalf("translate library: %v, %v", diagnostic, err)
		}
		parts := runtimePartNames(out.String(), lines)
		for _, want := range []string{"library.c", "begin_run.c", "preamble.c", "abi.c"} {
			if !slices.Contains(parts, want) {
				t.Errorf("library lacks %s: %v", want, parts)
			}
		}
		for _, process := range []string{"process.c", "process_arena.c", "parallel_threads.c"} {
			if slices.Contains(parts, process) {
				t.Errorf("library contains %s: %v", process, parts)
			}
		}
		delete(files, "library.c")
		delete(files, "begin_run.c")
	})
	if len(files) != 0 {
		t.Errorf("runtime files missing from expectations: %v", slices.Sorted(maps.Keys(files)))
	}
}

type runtimePartLine struct {
	file   string
	number int
}

func runtimePartLines(t *testing.T) (map[string]runtimePartLine, map[string]bool) {
	t.Helper()
	entries, err := runtimeFiles.ReadDir("runtime")
	if err != nil {
		t.Fatal(err)
	}
	lines, files := make(map[string]runtimePartLine), make(map[string]bool)
	for _, entry := range entries {
		name := entry.Name()
		files[name] = true
		data, err := runtimeFiles.ReadFile("runtime/" + name)
		if err != nil {
			t.Fatal(err)
		}
		source := string(data)
		// Prefer top-level lines in full sections. Statement fragments
		// start indented, so use indented lines to identify those files.
		fragment := strings.HasPrefix(strings.TrimLeft(source, "\n"), " ")
		for i, line := range strings.Split(source, "\n") {
			if !strings.ContainsAny(line, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") ||
				strings.HasPrefix(line, "#line ") || strings.HasPrefix(line, "#include ") {
				continue
			}
			if _, exists := lines[line]; exists || (!fragment && strings.HasPrefix(line, " ")) {
				lines[line] = runtimePartLine{}
			} else {
				lines[line] = runtimePartLine{name, i}
			}
		}
	}
	return lines, files
}

func runtimePartNames(code string, lines map[string]runtimePartLine) []string {
	var names []string
	var last runtimePartLine
	for line := range strings.SplitSeq(code, "\n") {
		part := lines[line]
		if part.file == "" {
			continue
		}
		// Starting the same file again must count even in adjacent copies.
		if part.file != last.file || part.number <= last.number {
			names = append(names, part.file)
		}
		last = part
	}
	return names
}

func TestRuntimeMarkerPanics(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		run        func()
	}{
		{"missing marker", "runtime marker CHD_MARK occurs 0 times, want 1",
			func() { cutRuntimeMarker("text\n", "CHD_MARK") }},
		{"duplicate marker", "runtime marker CHD_MARK occurs 2 times, want 1",
			func() { cutRuntimeMarker("/* CHD_MARK */\ntext\n/* CHD_MARK */\n", "CHD_MARK") }},
		{"missing placeholder", "runtime placeholder CHD_MARK occurs 0 times, want 1",
			func() { fillRuntimePlaceholder("text", "CHD_MARK", "", 1) }},
		{"duplicate placeholder", "runtime placeholder CHD_MARK occurs 2 times, want 1",
			func() { fillRuntimePlaceholder("CHD_MARK CHD_MARK", "CHD_MARK", "", 1) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if got := recover(); got != tc.want {
					t.Errorf("panic = %v, want %q", got, tc.want)
				}
			}()
			tc.run()
		})
	}
}

func TestRuntimePrototypes(t *testing.T) {
	const signature = `^static (?:inline |__attribute__\(\([a-z_]+\)\) )*([^();{}\n]+?)\b(chd_\w+)\(([^();{}]*)\)\s*`
	prototype := regexp.MustCompile(`(?m)` + signature + `;`)
	definition := regexp.MustCompile(`(?m)` + signature + `\{\n(?:[ \t][^\n]*\n|\n)*}\n`)
	other := regexp.MustCompile(`(?m)^(?://.*|static uint32_t chd_pools_made;)\n`)
	parameterName := regexp.MustCompile(`\b[A-Za-z_]\w*\s*$`)
	normalizeType := func(typ string) string {
		return strings.Join(strings.Fields(strings.ReplaceAll(typ, "*", " * ")), " ")
	}
	for _, tc := range []struct {
		name, prototypes, definitions string
	}{
		{"pool", cABIPool, cPoolRuntime},
		{"map", cABIMap, cMapRuntime},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prototypes := prototype.FindAllStringSubmatch(tc.prototypes, -1)
			if len(prototypes) == 0 || strings.TrimSpace(prototype.ReplaceAllString(tc.prototypes, "")) != "" {
				t.Fatalf("could not read prototypes in %q", tc.prototypes)
			}
			// Every function in this section has a prototype on purpose.
			// Account for the entire section, including indented function bodies.
			matches := definition.FindAllStringSubmatch(tc.definitions, -1)
			leftover := definition.ReplaceAllString(tc.definitions, "")
			if leftover := strings.TrimSpace(other.ReplaceAllString(leftover, "")); leftover != "" {
				t.Fatalf("could not read definitions in %q", leftover)
			}
			definitions := make(map[string][]string)
			for _, match := range matches {
				if _, exists := definitions[match[2]]; exists {
					t.Errorf("duplicate definition for %s", match[2])
				}
				params := strings.Split(match[3], ",")
				types := []string{normalizeType(match[1])}
				for _, param := range params {
					if strings.TrimSpace(param) != "void" {
						param = parameterName.ReplaceAllString(param, "")
					}
					types = append(types, normalizeType(param))
				}
				definitions[match[2]] = types
			}
			for _, match := range prototypes {
				name := match[2]
				want := []string{normalizeType(match[1])}
				for _, param := range strings.Split(match[3], ",") {
					want = append(want, normalizeType(param))
				}
				got, ok := definitions[name]
				if !ok {
					t.Errorf("no matching definition for %s", name)
				} else if !slices.Equal(got, want) {
					t.Errorf("%s definition types = %q, prototype types = %q", name, got, want)
				}
				delete(definitions, name)
			}
			for _, name := range slices.Sorted(maps.Keys(definitions)) {
				t.Errorf("no matching prototype for %s", name)
			}
		})
	}
}

//go:embed runtime/*.c
var runtimeFiles embed.FS

func TestRuntimeClockInline(t *testing.T) {
	for _, line := range strings.Split(cPreamble, "\n") {
		if line == "static inline int64_t chd_clock_ns(void) {" {
			return
		}
	}
	t.Error("chd_clock_ns must be declared static inline")
}

// This compares the filters of lines with the expressions alone.
// TestStackRuntimeSymbols asks the C compiler which names there are.
func TestRuntimeSymbols(t *testing.T) {
	checkSymbols := func(t *testing.T, part string, required ...string) {
		t.Helper()
		got := generator{frames: make(map[string]Frame)}
		got.collectRuntimeSymbols(part)
		want := generator{
			frames:        make(map[string]Frame),
			runtimeMacros: make(map[string]runtimeMacro),
		}
		// Scan with the original expressions, without the line prefilters.
		var macro string
		for line := range strings.Lines(part) {
			line = strings.TrimSuffix(line, "\n")
			if macro != "" {
				trimmed := strings.TrimSpace(line)
				if match := runtimeFunction.FindStringSubmatch(trimmed); match != nil && strings.HasPrefix(trimmed, "static ") {
					def := want.runtimeMacros[macro]
					def.names = append(def.names, match[1])
					want.runtimeMacros[macro] = def
				}
				if !strings.HasSuffix(line, "\\") {
					macro = ""
				}
			} else if head := runtimeMacroHead.FindStringSubmatch(line); head != nil {
				macro = head[1]
				want.runtimeMacros[macro] = runtimeMacro{params: strings.Split(head[2], ",")}
			} else if call := runtimeMacroCall.FindStringSubmatch(line); call != nil {
				want.runtimeMacroSymbols(call[1], strings.Split(call[2], ","))
			} else if match := runtimeFunction.FindStringSubmatch(line); match != nil {
				want.frames[match[1]] = Frame{Kind: FrameRuntime}
			}
		}
		if !reflect.DeepEqual(got.frames, want.frames) {
			t.Errorf("runtime symbols = %v, want %v", got.frames, want.frames)
		}
		if !reflect.DeepEqual(got.runtimeMacros, want.runtimeMacros) {
			t.Errorf("runtime macros = %v, want %v", got.runtimeMacros, want.runtimeMacros)
		}
		for _, name := range required {
			if got.frames[name].Kind != FrameRuntime {
				t.Errorf("runtime symbol %s is missing", name)
			}
		}
	}
	files, err := runtimeFiles.ReadDir("runtime")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		t.Run(file.Name(), func(t *testing.T) {
			contents, err := runtimeFiles.ReadFile("runtime/" + file.Name())
			if err != nil {
				t.Fatal(err)
			}
			checkSymbols(t, string(contents))
		})
	}
	t.Run("inline sections", func(t *testing.T) {
		checkSymbols(t, cABIEnd+"static void chd_init_globals(void) {\n")
	})
	t.Run("static inline functions", func(t *testing.T) {
		part := cPreamble + cPool + cMap + "CHD_DEFINE_POOL(pool, int64_t, CHD_POOL_ASSIGN)\n" +
			"CHD_DEFINE_MAP(map, int64_t, int64_t, CHD_MAP_INTEGER_HOME, CHD_MAP_EQUAL, __builtin_memcpy)\n"
		checkSymbols(t, part, "chd_clock_ns", "chd_pool_take", "pool_insert", "map_get", "map_clear")
	})
}

func TestRuntimeLineEndings(t *testing.T) {
	files, err := runtimeFiles.ReadDir("runtime")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		path := "runtime/" + file.Name()
		contents, err := runtimeFiles.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.ContainsRune(string(contents), '\r') {
			t.Errorf("%s contains a carriage return", path)
		}
	}
}

// Rules 11.3, 11.8 and 32.7. A large managed value contributes only
// pointer costs to the functions that borrow it.
func TestSavesFrames(t *testing.T) {
	const source = `struct World {
    x: [8192]u64
    things: Pool[u8]
}

fn keep(a: mut Arena, w: mut World) {
    var s: Saves[World] = alloc_saves(mut a, w, 1)
    save(mut s, 0, w)
    restore(mut w, s, 0)
}

fn main() {}
`
	var out strings.Builder
	frames, d, err := (Recording{}).Translate(parse(t, source), "world.chi", false, nil, &out)
	if d != nil || err != nil {
		t.Fatalf("translate: %v, %v", d, err)
	}
	const cost = 256 + 2*16 + 2*32 + 3*(2*16+8)
	if got := frames.Symbols["chdu_keep"].Limit / 4; got != cost {
		t.Fatalf("frame = %d, want %d", got, cost)
	}
	for _, name := range []string{"chd_alloc_saves", "chd_save", "chd_restore", "chd_save_world", "chd_world_data", "chd_next_low"} {
		if frames.Symbols[name].Kind != FrameRuntime {
			t.Errorf("unregistered runtime symbol %s", name)
		}
	}
	if strings.Contains(out.String(), "chdu_World chdt_") {
		t.Error("world copied to a temporary")
	}
}
