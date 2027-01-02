package cgen

import (
	_ "embed"
	"fmt"
	"io"
	"strings"

	"github.com/chidoli-lang/chidoli/compiler/check"
	"github.com/chidoli-lang/chidoli/compiler/lexer"
)

//go:embed runtime/preamble.c
var cPreambleSource string

var cFeatureMacros, cPreambleTemplate = cutRuntimeMarker(cPreambleSource, "CHD_FEATURE_MACROS_END")
var cPreamble = fillRuntimePlaceholder(cPreambleTemplate, "CHD_ALIGNMENT_MASK", fmt.Sprint(check.MaxAlignment-1), 2)

//go:embed runtime/parallel.c
var cParallel string

var cParallelState, cParallelStopAndRun = cutRuntimeMarker(cParallel, "CHD_PARALLEL_CAPTURE")
var cParallelStateBeforeThreads, cParallelStateAfterThreads, _ = strings.Cut(cParallelState, " * CHD_THREAD_OBJECTS\n")
var cParallelThreadObjects, cParallelStateTail, _ = strings.Cut(cParallelStateAfterThreads, " * CHD_THREAD_OBJECTS_END\n")
var cParallelStop, cParallelDispatch = cutRuntimeMarker(cParallelStopAndRun, "CHD_PARALLEL_RUN")
var cParallelRun, cParallelSequential = cutRuntimeMarker(cParallelDispatch, "CHD_PARALLEL_SEQUENTIAL")

//go:embed runtime/parallel_threads.c
var cParallelThreadsSource string

var cParallelPlatform, cParallelThreads = cutRuntimeMarker(cParallelThreadsSource, "CHD_THREAD_RUNTIME")

//go:embed runtime/attempt.c
var attemptSource string

//go:embed runtime/attempt_pools.c
var attemptPools string

//go:embed runtime/abi.c
var cABIPrologue string

//go:embed runtime/abi_trace.c
var cABITrace string

//go:embed runtime/trace.c
var cTrace string

//go:embed runtime/record.c
var cRecord string

//go:embed runtime/replay.c
var cReplay string

//go:embed runtime/replay_more.c
var cReplayMore string

//go:embed runtime/resource_replay_decls.c
var cResourceReplayDecls string

//go:embed runtime/resource_record.c
var cResourceRecord string

//go:embed runtime/resource_replay.c
var cResourceReplay string

//go:embed runtime/resource_bytes.c
var cResourceBytes string

var cResourcePrefix, cResourceLayoutAndHelpers = cutRuntimeMarker(cResourceBytes, "CHD_VALUE_LAYOUT")
var cResourceLayout, cResourceHelpers = cutRuntimeMarker(cResourceLayoutAndHelpers, "CHD_VALUE_LAYOUT_END")

//go:embed runtime/begin_run.c
var cBeginRun string

//go:embed runtime/process.c
var cProcess string

//go:embed runtime/process_arena.c
var cProcessArena string

//go:embed runtime/library.c
var cLibrary string

var cLibraryRuntime, cLibraryStart = cutRuntimeMarker(cLibrary, "CHD_LIBRARY_START")

//go:embed runtime/handle.c
var cHandle string

//go:embed runtime/pool.c
var cPool string

var cPoolHead, cPoolFunctions = cutRuntimeMarker(cPool, "CHD_POOL_DECLARATIONS")
var cABIPool, cPoolDefinitions = cutRuntimeMarker(cPoolFunctions, "CHD_POOL_DEFINITIONS")
var cPoolBody, cPoolTyped = cutRuntimeMarker(cPoolDefinitions, "CHD_POOL_TYPED")
var cPoolRuntime = fillRuntimePlaceholder(cPoolBody, "CHD_MAX_ALIGNMENT", fmt.Sprint(check.MaxAlignment), 4)

//go:embed runtime/saves.c
var cSaves string

var cSavesHead, cSavesRuntime = cutRuntimeMarker(cSaves, "CHD_SAVES_DEFINITIONS")

//go:embed runtime/saved_views.c
var cSavedViews string

var cSavedViewType, cSavedViewHelpers = cutRuntimeMarker(cSavedViews, "CHD_SAVED_VIEW_DEFINITIONS")

func optionalRuntime(source string, enabled bool, parts ...string) string {
	for i := 0; i < len(parts); i += 2 {
		value := ""
		if enabled {
			value = parts[i+1]
		}
		source = fillRuntimePlaceholder(source, parts[i], value, 1)
	}
	return source
}

//go:embed runtime/map.c
var cMap string

var cMapHead, cMapFunctions = cutRuntimeMarker(cMap, "CHD_MAP_DECLARATIONS")
var cABIMap, cMapDefinitions = cutRuntimeMarker(cMapFunctions, "CHD_MAP_DEFINITIONS")
var cMapRuntime, cMapTyped = cutRuntimeMarker(cMapDefinitions, "CHD_MAP_TYPED")

const cRecordBegin = `    if (argc != 2) _Exit(103);
    (void)argv;
    chd_begin();
`

const cReplayBegin = `    if (argc != 2) _Exit(103);
    chd_begin(argv[1]);
`

const cReplayFinish = "    if (chd_next() != EOF) chd_mismatch(\"R0602\", %d, %d, \"unused record lines\");\n"

// The program uses the runtime declarations before the system headers (27.5).
// Recording and replay add the trace header, shared helpers and mode-specific
// helpers after the preamble. Both use the argument-taking main and initialize
// tracing after signals. Replay also checks for unused lines before the thread
// returns. The preamble exits on a failed write to any descriptor except stderr
// with --record. Ordinary runs and --replay exit only on a failed write to
// stdout.
func (g *generator) runtime(unoptimized bool) (string, string) {
	writeFails, mainParams := "chd_fd == STDOUT_FILENO", "void"
	var trace, mode, finish, begin string
	if g.Hash != "" {
		header := RecordHeader + "program " + g.Hash + "\n"
		trace = fillRuntimePlaceholder(cTrace, "CHD_RECORD_HEADER", cString(header), 1)
		mainParams = "int argc, char **argv"
		if g.Replay {
			more := "        "
			if g.traceResources {
				more = cReplayMore + more
			}
			mode, begin = fillRuntimePlaceholder(cReplay, "/* CHD_MORE_RESULTS */", more, 1), cReplayBegin
			at := g.program.Main().Name.Position
			finish = fmt.Sprintf(cReplayFinish, g.stopLine(at), at.Column)
		} else {
			mode, begin = cRecord, cRecordBegin
			writeFails = "chd_fd != STDERR_FILENO"
		}
	}
	var layouts string
	if g.traceResources {
		mode += cResourcePrefix
		if g.Hash == "" {
			mode += cResourceLayout
		} else {
			layouts = strings.ReplaceAll(cResourceLayout, "size_t", "uint64_t")
			if g.Replay {
				layouts += cResourceReplayDecls
			} else {
				layouts += "static void chd_opened(const void *);\nstatic void chd_put_resource(const void *, bool);\n"
			}
			layouts += "static void chd_put_value(const void *, const chd_value_layout *);\n"
		}
		mode += cResourceHelpers
		if g.Replay {
			mode += cResourceReplay
		} else {
			mode += cResourceRecord
		}
	}
	preamble := fillRuntimePlaceholder(cPreamble, "CHD_WRITE_FAILS", writeFails, 1)
	path := "const char *chd_source = chd_path;\n    size_t chd_source_size = sizeof chd_path - 1;"
	if len(g.stopBase) != 0 {
		path = `unsigned int chd_file = sizeof chd_files / sizeof chd_files[0] - 1;
    while (chd_line <= chd_files[chd_file].base && chd_file != 0) --chd_file;
    const char *chd_source = chd_files[chd_file].path;
    size_t chd_source_size = strlen(chd_source);
    chd_line -= chd_files[chd_file].base;`
	}
	var handles, stateHeads, maps string
	if g.hasHandle || g.poolCount != 0 {
		handles = cHandle
	}
	var entry, environment, arena, options, decimal string
	threaded := g.program.HasParallel() && !g.library
	arenaBase, outputFailure, stopExit := "chd_region", "_Exit(103)", "    _Exit(101);"
	if g.library {
		environment = cLibraryRuntime
		if g.hasAttempts {
			environment = fillRuntimePlaceholder(environment, "/* CHD_ABANDON_ATTEMPT */", "chd_handler = NULL;", 1)
		} else {
			environment = fillRuntimePlaceholder(environment, "/* CHD_ABANDON_ATTEMPT */", "", 1)
		}
		arenaBase, outputFailure = "chd_work", "chd_abort_export(-103)"
		arena = `    if (chd_start > chd_work_size || chd_cap > chd_work_size - chd_start)
        chd_stop("R0502", chd_line, chd_column, "arena budget exceeded");`
		decimal = `        if (chd_n < 0 || (size_t)chd_n >= sizeof chd_buffer) chd_abort_export(-103);
        chd_n = chd_decimal_point(chd_buffer, chd_n);
`
		stopExit = "    chd_abort_export(code);"
	} else {
		environment, arena = cutRuntimeMarker(cProcessArena, "CHD_PROCESS_ARENA")
		arena, options = cutRuntimeMarker(arena, "CHD_PROCESS_OPTIONS")
		entry = fillRuntimePlaceholder(cProcess, "    /* CHD_REPLAY_FINISH */\n", finish, 1)
		entry = fillRuntimePlaceholder(entry, "CHD_MAIN_PARAMS", mainParams, 1)
		entry = fillRuntimePlaceholder(entry, "    /* CHD_TRACE_BEGIN */\n", begin, 1)
		mask := "sigemptyset"
		guard := "chd_low <= chd_address && chd_address < chd_high"
		if threaded {
			mask = "sigfillset"
			guard = "(" + guard + ") || chd_worker_guard(chd_address)"
			environment += cParallelPlatform
		}
		entry = fillRuntimePlaceholder(entry, "CHD_HANDLER_MASK", mask, 1)
		entry = fillRuntimePlaceholder(entry, "CHD_GUARD_TEST", guard, 1)
		entry = optionalRuntime(entry, threaded,
			"    /* CHD_FATAL_SIGNAL */\n", "    chd_claim_fatal();\n",
			"    /* CHD_WORKER_GUARD_CHECK */\n", "    chd_check_worker_guards();\n",
			"    /* CHD_POOL_START */\n", "    chd_pool_start();\n",
			"    /* CHD_POOL_FINISH */\n", "    chd_pool_finish();\n")
	}
	preamble = optionalRuntime(preamble, threaded, "    /* CHD_FATAL_FAIL */\n", `    sigset_t mask;
    sigfillset(&mask);
    pthread_sigmask(SIG_BLOCK, &mask, NULL);
    chd_claim_fatal();
`)
	preamble = fillRuntimePlaceholder(preamble, "/* CHD_ENVIRONMENT */", environment, 1)
	preamble = fillRuntimePlaceholder(preamble, "    /* CHD_ARENA_CHECK */", strings.TrimRight(arena, "\n"), 1)
	preamble = fillRuntimePlaceholder(preamble, "CHD_ARENA_BASE", arenaBase, 1)
	preamble = fillRuntimePlaceholder(preamble, "CHD_OUTPUT_FAILURE", outputFailure, 2)
	preamble = fillRuntimePlaceholder(preamble, "        /* CHD_DECIMAL_POINT */\n", decimal, 1)
	preamble = fillRuntimePlaceholder(preamble, "/* CHD_PROCESS_OPTIONS */", options, 1)
	// The ABI has already emitted the feature macros. Keep their line slots
	// so cABIEnd still maps the runtime to the same lines.
	preamble = strings.Repeat("\n", strings.Count(cFeatureMacros, "\n")) + preamble
	var stateRuntime, mapRuntime string
	if g.poolCount != 0 {
		stateRuntime = cPoolRuntime
		stateHeads = cPoolHead + cABIPool + cPoolTyped
	}
	if g.hasSaves || len(g.attemptDescriptors) > 0 {
		if g.poolCount == 0 {
			stateHeads += cPoolHead + cPoolTyped
		}
		stateHeads += optionalRuntime(cSavesHead, g.savedViews,
			"/* CHD_SAVED_VIEW_TYPE */\n", cSavedViewType,
			"/* CHD_WORLD_VIEW_MEMBERS */", " int64_t view_count; const chd_saved_view *views;")
		stateRuntime += optionalRuntime(cSavesRuntime, g.savedViews,
			"/* CHD_SAVED_VIEW_HELPERS */\n", cSavedViewHelpers,
			"/* CHD_WORLD_VIEW_ROOM */\n", `    for (int64_t j = 0; j < w->view_count; ++j)
        stride += chd_align_up(chd_view_bytes(src + w->views[j].offset, &w->views[j], true), 8);
`,
			"/* CHD_WORLD_VIEW_DATA */\n", "    chd_world_views(back ? NULL : data, back ? data : NULL, from, w);\n")
	}
	if g.mapCount != 0 {
		mapRuntime = cMapRuntime
		maps = cMapHead + cABIMap + cMapTyped
	}
	if g.hasAttempts {
		attribute := "inline __attribute__((always_inline))"
		if unoptimized {
			// Keep snapshotting many arguments from growing unoptimized frames.
			attribute = "__attribute__((noinline))"
		}
		source := fillRuntimePlaceholder(attemptSource, "CHD_ATTEMPT_INLINE", attribute, 3)
		head, rest := cutRuntimeMarker(source, "CHD_ATTEMPT_STOP")
		stop, defs := cutRuntimeMarker(rest, "CHD_ATTEMPT_RUNTIME")
		stateHeads += head
		stopExit = stop + stopExit
		stateRuntime += defs
		if len(g.attemptDescriptors) > 0 {
			head, defs := cutRuntimeMarker(attemptPools, "CHD_ATTEMPT_POOL_RUNTIME")
			stateHeads += head
			stateRuntime += optionalRuntime(defs, g.savedViews,
				"/* CHD_SNAPSHOT_WORLD_VIEWS */\n", `    for (int64_t j = 0; j < w->view_count; ++j)
        chd_room(s, chd_view_bytes((const uint8_t *)world + w->views[j].offset, &w->views[j], true));
`,
				"/* CHD_SNAPSHOT_SAVED_VIEWS */\n", "        chd_world_views(dst + at, src + at, src, w);\n")
		}
	}
	if g.library || g.hasAttempts {
		stopExit = `    int code = 0;
    for (int i = 1; i <= 4; ++i)
        code = 10 * code + (chd_code[i] - '0');
` + stopExit
	}
	preamble = fillRuntimePlaceholder(preamble, "    _Exit(101);", stopExit, 1)
	abi := cABIPrologue
	stopPath := "    " + path
	if g.program.HasParallel() {
		state := cParallelStateBeforeThreads + cParallelStateTail
		stateRuntime += cParallelRun
		if threaded {
			state = cParallelStateBeforeThreads + cParallelThreadObjects + cParallelStateTail
			state = fillRuntimePlaceholder(state, "static chd_run_state chd_run = { .budget = CHD_INITIAL_BUDGET };",
				fmt.Sprintf(`static chd_run_state chd_main_run = { .budget = %d };
static _Thread_local chd_run_state *chd_current_run = &chd_main_run;
#define chd_run (*chd_current_run)`, check.StackBudget), 1)
			stateRuntime += cParallelThreads
		} else {
			state = fillRuntimePlaceholder(state, "CHD_INITIAL_BUDGET", "0", 1)
			stateRuntime += cParallelSequential
		}
		state = fillRuntimePlaceholder(state, "CHD_PART_BYTES", fmt.Sprintf("UINT64_C(%d)", check.PartBudget), 1)
		abi = fillRuntimePlaceholder(abi, "static uint64_t chd_used[1];\n", state, 1)
		stopPath = cParallelStop + stopPath
	}
	preamble = fillRuntimePlaceholder(preamble, "    CHD_STOP_PATH", stopPath, 1)
	var earlyTrace string
	if g.Hash != "" {
		earlyTrace = "static int64_t chd_trace_clock(int, int);\n"
		if len(g.program.Externals()) != 0 {
			earlyTrace += fillRuntimePlaceholder(cABITrace, "CHD_ABI_REPLAY", fmt.Sprint(g.Replay), 1)
			trace += "\nstatic void chd_literal(const char *s) { chd_add(\"%s\", s); }\n"
		}
	}
	return abi + earlyTrace + layouts + handles + stateHeads + maps,
		cABIEnd + preamble + trace + mode + stateRuntime + mapRuntime + entry
}

const cABIEnd = "\n#line 1 \"<chidoli runtime>\"\n"

func (g *generator) sourcePaths(mainPath string) {
	n := max(1, len(g.tree.Modules))
	g.paths = make([]string, n)
	if n > 1 {
		g.stopBase = make([]int32, n)
	}
	var base int32
	for i := range n {
		g.paths[i] = cString(g.tree.SourcePath(lexer.Position{File: lexer.FileIndex(i)}, mainPath))
		if n > 1 {
			g.stopBase[i] = base
			base += g.tree.Modules[i].Lines
		}
	}
}

func (g *generator) pathAt(file lexer.FileIndex) string {
	if int(file) >= len(g.paths) {
		return g.paths[0]
	}
	return g.paths[file]
}

// The runtime decodes a program-wide line using a table of disjoint
// source line ranges. The lexer byte limit keeps the sum within int.
func (g *generator) stopLine(at lexer.Position) int32 {
	if len(g.stopBase) != 0 {
		return g.stopBase[at.File] + at.Line
	}
	return at.Line
}

func (g *generator) writeSourceTable(out io.Writer) error {
	if len(g.stopBase) == 0 {
		return nil
	}
	var text strings.Builder
	text.WriteString("static const struct { int base; const char *path; } chd_files[] = {\n")
	for i, base := range g.stopBase {
		path := g.paths[i]
		if i == 0 {
			path = "chd_path"
		}
		fmt.Fprintf(&text, "    {%d, %s},\n", base, path)
	}
	text.WriteString("};\n")
	_, err := io.WriteString(out, text.String())
	return err
}

func fillRuntimePlaceholder(source, placeholder, value string, want int) string {
	if count := strings.Count(source, placeholder); count != want {
		panic(fmt.Sprintf("runtime placeholder %s occurs %d times, want %d", placeholder, count, want))
	}
	return strings.Replace(source, placeholder, value, want)
}

// cutRuntimeMarker removes a marker line between two emitted parts.
func cutRuntimeMarker(source, name string) (string, string) {
	marker := "/* " + name + " */\n"
	if count := strings.Count(source, marker); count != 1 {
		panic(fmt.Sprintf("runtime marker %s occurs %d times, want 1", name, count))
	}
	before, after, _ := strings.Cut(source, marker)
	return before, after
}
