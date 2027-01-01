package check

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/compiler/lexer"
	"github.com/chidoli-lang/chidoli/compiler/parser"
)

const gameStart = "export \"game_start\"\n"
const gameTypes = `struct Shot {
    at: Vec2
    speed: Vec2
}

struct World {
    shots: Pool[Shot]
    frame: i64
}

`
const gameOpen = `export "game_open" fn open(storage: mut Arena, shots: i64) -> World {
    return World{shots: alloc_pool(mut storage, shots), frame: 0}
}
`
const gameStep = `export "game_step" fn step(world: mut World, fire: bool) -> i64 {
    world.frame += 1
    if fire {
        let h = insert(mut world.shots, Shot{at: Vec2{x: 0.0, y: 0.0}, speed: Vec2{x: 1.0, y: 0.5}})
    }
    for i in 0..world.shots.rows.len {
        world.shots.rows[i].at += world.shots.rows[i].speed
    }
    return world.shots.rows.len
}
`

// A caret precedes the exact anchor. A positive case must survive flow checks.
func frontCase(t *testing.T, src, code, help string) {
	t.Helper()
	before, after, marked := strings.Cut(src, "^")
	if marked != (code != "") {
		t.Fatal("bad test anchor")
	}
	tokens, d := lexer.Scan([]byte(before + after))
	if d != nil {
		t.Fatal(d)
	}
	tree, d := parser.Parse(tokens)
	if d == nil {
		_, ds := analyzeAll(tree)
		if ds != nil {
			if len(ds.Rest) != 0 {
				t.Fatalf("extra diagnostics: %s", ds.Format("a.chi"))
			}
			d = &ds.Diagnostic
		}
	}
	if code == "" && d == nil {
		return
	}
	at := lexer.Position{Line: int32(strings.Count(before, "\n") + 1), Column: int32(len(before) - strings.LastIndex(before, "\n"))}
	if d == nil || d.Code != code || d.Position != at || help != "" && help != d.Help {
		t.Fatalf("%s\ngot %+v, want %s at %v, help %q", src, d, code, at, help)
	}
}

func TestExportDeclarations(t *testing.T) {
	const game = gameTypes + gameStart + gameOpen
	const f = "export \"a_f\" fn f() {}\n"
	const load = `resource File

extern "open_file" fn open_file(path: ref str) -> Option[File]

extern "close_file" fn close_file(file: move File)

export "a_load" fn ^load(path: ref str) -> i64 {
    match open_file(path) {
        Some(file) {
            close_file(move file)
            return 1
        }
        None {
            return 0
        }
    }
}
`
	const resourceHelp = "A stop runs no `defer`, so a resource opened here would stay open. Let C open it."
	const callHelp = "Write the literal in a `let` or `var` in the program: this function is for C."
	for _, tc := range []struct{ name, src, code, help string }{
		{"game", game + gameStep, "", ""},
		{"marked", game + "@noalloc\n" + gameStep, "", ""},
		{"public", gameStart + "@noalloc\npub " + f, "", ""},
		{"split", "export\n^\"a_start\"\n", "E2006", ""},
		{"missing name", "export ^fn f() {}", "E2001", ""},
		{"generic", "export \"a_f\" fn f^[T](x: T) {}", "E2001", ""},
		{"pub start", "pub export \"a_start\"\n^" + f, "E2001", ""},
		{"marked start", "@noalloc\nexport \"a_start\"\n^" + f, "E2001", ""},
		{"no start", "^" + f, "E3013", "Add a line `export \"name_start\"`: C calls this function first, with memory and the size of the stack."},
		{"no function", "^" + gameStart, "E3013", ""},
		{"two starts", game + "^export \"next_start\"\n", "E3013", ""},
		{"export main", gameStart + "export \"a_main\" fn ^main() {}", "E3006", ""},
		{"later extern", gameStart + "export ^\"other\" fn f() {}\nextern \"other\" fn g()", "E3007", ""},
		{"resource", gameStart + load, "E5019", resourceHelp},
		{"resource before allocation", gameStart + strings.Replace(strings.Replace(load, "export", "@noalloc\nexport", 1), "    match", "    arena a(16) {}\n    match", 1), "E5019", resourceHelp},
		{"indirect", gameStart + strings.Replace(load, "export \"a_load\" fn ^", "fn ", 1) + "export \"outer\" fn ^outer() {\n    print(load(\"x\"))\n}", "E5019", resourceHelp},
		{"no allocation", gameTypes + gameStart + "@noalloc\n" + strings.Replace(gameOpen, "alloc_pool", "^alloc_pool", 1), "E5018", ""},
		{"ordinary result", game + "fn copy_of() -> ^World {}", "E4020", "Let the caller make it, and pass it as `mut`."},
		{"no block", game + "export \"game_new\" fn make(shots: i64) -> ^World {}", "E4037", ""},
		{"second block", gameTypes + gameStart + strings.Replace(gameOpen, "shots: i64", "other: mut ^Arena, shots: i64", 1), "E4037", ""},
		{"wrong arena", gameTypes + gameStart + `export "game_open" fn open(storage: mut Arena, shots: i64) -> World {
    arena other(4096) {
        return World{shots: alloc_pool(mut ^other, shots), frame: 0}
    }
}`, "E4037", ""},
		{"place", game + "export \"another\" fn make(a: mut Arena, w: ref World) -> World {\n    return ^w\n}", "E6003", ""},
		{"two pools", gameStart + `struct Pair {
    a: Pool[i64]
    b: Pool[i64]
}

export "pair" fn pair(mem: mut Arena) -> Pair {
    return (Pair{a: (alloc_pool(mut mem, 1)), b: alloc_pool(mut mem, 2)})
}`, "", ""},
		{"missing main use", game + "fn caller() {\n    ^main()\n}", "E3001", ""},
	} {
		t.Run(tc.name, func(t *testing.T) { frontCase(t, tc.src, tc.code, tc.help) })
	}
	for _, stmt := range []string{"let w = ^open(mut a, 4)", "^open(mut a, 4)", "defer ^open(mut a, 4)", "let w = attempt(mut a, ^open(mut a, 4))"} {
		frontCase(t, game+"fn main() {\n    arena a(4096) {\n        "+stmt+"\n    }\n}", "E4038", callHelp)
	}
	for _, s := range strings.Fields("write _f CHIDOLI_HEADER_a game_start main chd_x bcmp bzero clock_gettime memchr memcmp memcpy memmove memset memset_pattern16 snprintf sprintf sqrt sqrtf strcpy strlen trunc truncf writev") {
		frontCase(t, gameStart+"export ^\""+s+"\" fn f() {}", "E3007", "")
	}
}

func TestExportReports(t *testing.T) {
	const missing = "Write `export \"c_name\" fn` for each function that C calls, and one start line."
	const caller = "fn caller() {\n    main()\n}\n"
	const bad = "export \"f\" fn f(x: ref bool) {}\n"
	checkDiagnostics(t, "export \"one\"\nexport \"two\"\nexport \"three\"\n", "E3013@1:1 E3013@2:1 E3013@3:1")
	checkDiagnostics(t, gameStart+bad+"fn caller() {\n    f(missing)\n}", "E4020@2:24 E3001@4:7")
	for _, tc := range []struct {
		mode          analysisMode
		source, codes string
	}{
		{libraryMode, gameTypes + gameStart + gameOpen + gameStep, ""},
		{libraryMode, "fn main() {}", "E3013"},
		{libraryMode, caller, "E3013 E3001"},
		{programMode, gameStart + bad + caller, "E3006 E4020"},
		{checkMode, gameStart + bad + caller, "E4020 E3001"},
		{checkMode, gameStart + gameStart + bad + "fn caller() {\n    f()\n}\n", "E3013 E4020"},
		{checkMode, gameStart + bad + "@noalloc\nfn other() {\n    arena a(1) {}\n}", "E4020"},
		{checkMode, "struct Bad {\n    x: Missing\n}\n" + gameStart + "export \"a\" fn a(x: Bad) {}\nexport \"b\" fn b() -> Bad {}", "E3001 E4020"},
	} {
		_, ds := analyzeMode(parse(t, tc.source), tc.mode)
		var got []string
		if ds != nil {
			for _, d := range append([]lexer.Diagnostic{ds.Diagnostic}, ds.Rest...) {
				got = append(got, d.Code)
			}
			if tc.mode == libraryMode && (ds.Line != 1 || ds.Column != 1 || ds.Help != missing) {
				t.Fatalf("missing exports: %+v", ds)
			}
		}
		if strings.Join(got, " ") != tc.codes {
			t.Errorf("%s: got %v, want %s", tc.source, got, tc.codes)
		}
	}
}

// 35.2 and 17.2: rejecting move in an export needs no type information.
func TestExportMoveUnknown(t *testing.T) {
	const bad = "struct Bad {\n    x: Missing\n}\n\n"
	checkDiagnostics(t, bad+gameStart+`export "a_f" fn f(b: move Bad) {}`, "E3001@2:8 E4020@6:27")
	checkDiagnostics(t, bad+"extern \"a_f\" fn f(b: move Bad)\n\nfn main() {}", "E3001@2:8")
	// 13.3: both errors are in one declaration. Keep the name error.
	checkDiagnostics(t, gameStart+`export "a_f" fn f(b: move Missing) {}`, "E3001@2:27")
}

// 35.11: the work block advice applies only when the export opens no world.
func TestExportArenaHelp(t *testing.T) {
	const advice = "Use an `arena` statement: its memory comes from the work block."
	for _, typ := range []string{"Arena", "ref Arena"} {
		for _, params := range []string{"storage: ^TYPE", "storage: mut Arena, extra: ^TYPE"} {
			markedType := strings.Replace(typ, "Arena", "^Arena", 1)
			params = strings.Replace(params, "^TYPE", markedType, 1)
			src := gameTypes + gameStart + strings.Replace(gameOpen, "storage: mut Arena", params, 1)
			frontCase(t, src, "E4020", "")
			_, ds := analyzeAll(parse(t, strings.Replace(src, "^", "", 1)))
			if ds.Help != "" {
				t.Errorf("opening with %s: unexpected help %q", params, ds.Help)
			}
		}
		frontCase(t, gameStart+"export \"a_f\" fn f(a: "+strings.Replace(typ, "Arena", "^Arena", 1)+") {}", "E4020", advice)
	}
}

func TestExportTypes(t *testing.T) {
	const prefix = gameTypes + "resource Font\n" + gameStart
	const hit = "export \"game_hit\" fn hit(world: mut World, at: ref Vec2, power: i32) -> bool {\n    return true\n}"
	const columns = "C cannot use it. Pass each column as a slice of its own, with `ref` to read it or `mut` to write it. Convert fields that C cannot take."
	const structure = "Pass it with `ref`, or let C give a place as `mut`."
	const pools = "Put pools into a struct, and let C open it as a world. Pass elements as a slice."
	const list = "Put it into a struct, and let C open it as a world. Pass elements as a slice."
	const bits = "C could have left a byte that is no `bool`. Pass numbers and compare them."
	frontCase(t, prefix+hit, "", "")
	for _, tc := range []struct{ typ, help string }{
		{"^Vec2", structure}, {"ref ^[]bool", bits}, {"mut ^bool", bits}, {"ref ^soa []Vec2", columns},
		{"mut ^List[i64]", list}, {"ref ^Map[i64, i64]", pools}, {"ref ^Saves[World]", pools}, {"ref ^Pool[Shot]", pools},
		{"^Handle[Shot]", ""}, {"ref ^Font", ""}, {"move ^Font", ""}, {"ref []^Font", ""}, {"move ^i64", ""},
		{"mut ^Arena", "Use an `arena` statement: its memory comes from the work block."},
	} {
		frontCase(t, prefix+strings.Replace(strings.Replace(hit, "ref Vec2", tc.typ, 1), "-> bool", "-> i64", 1), "E4020", tc.help)
	}
	for _, tc := range []struct{ typ, help string }{{"Option[i64]", ""}, {"Shot", structure}, {"List[i64]", list}, {"str", "A string cannot be returned. Let the caller pass a list of `u8` as `mut` to fill."}} {
		frontCase(t, prefix+"export \"f\" fn f() -> ^"+tc.typ+" {}", "E4020", tc.help)
	}
	for _, kind := range []string{"extern", "export"} {
		start, end := "fn main() {}\n", ""
		if kind == "export" {
			start, end = gameStart, " {}"
		}
		for _, sig := range []string{"(p: mut ^soa []Vec2)", "(p: ^soa [4]Vec2)", "() -> ^soa []Vec2", "(p: move ^soa [4]Vec2)"} {
			frontCase(t, start+kind+" \"f\" fn f"+sig+end, "E4020", columns)
		}
	}
	var params []string
	for i := 0; i < 127; i++ {
		params = append(params, fmt.Sprintf("p%d: i64", i))
	}
	head := gameStart + "export \"f\" fn f(" + strings.Join(params, ", ")
	frontCase(t, head+") {}", "", "")
	frontCase(t, head+", ^last: i64) {}", "E9001", "")
}

// 17.2 and 35.3. The bad struct hides the result type of the export.
func TestUnknownExportWorld(t *testing.T) {
	const bad = "struct Bad {\n    x: Missing\n    items: Pool[i64]\n}\n\n" + gameStart
	const opener = "export \"open_bad\" fn open(a: mut Arena%s) -> Bad {}\n"
	for _, tc := range []struct{ name, params, caller string }{
		{"let", "", "    let w = open(mut a)\n"},
		{"statement", "", "    open(mut a)\n"},
		{"two blocks", ", b: mut Arena", ""},
		{"one block", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := bad + fmt.Sprintf(opener, tc.params)
			if tc.caller != "" {
				src += "fn use(a: mut Arena) {\n" + tc.caller + "}\n"
			}
			checkDiagnostics(t, src, "E3001@2:8")
		})
	}
}

// 17.2 and 35.3. The literal may be the world that the function opens.
func TestUnknownExportWorldLiteral(t *testing.T) {
	const src = "struct Bad {\n    x: Missing\n    items: Pool[i64]\n}\n\nstruct Good {\n    items: Pool[i64]\n}\n\n" + gameStart
	const open = `export "open_bad" fn open(a: mut Arena) -> Bad {
    return Good{items: alloc_pool(mut a, 3)}
}
`
	checkDiagnostics(t, src+open, "E3001@2:8")
	noBlock := strings.Replace(open, "a: mut Arena", "", 1) // then a is not defined either
	checkDiagnostics(t, src+noBlock, "E3001@2:8 E3001@12:39")
}

// 7.4, 13.3 and 17.2. Without a block the export opens no world, so its
// result is discarded whatever its type is, and arguments are not checked.
func TestUnknownExportResultDiscarded(t *testing.T) {
	const id = "type Id = distinct Missing\n"
	const number = "struct i64 {\n    x: i32\n}\n"
	for _, tc := range []struct{ name, head, result, call, want string }{
		{"distinct", id, "Id", "f(1)", "E3001@1:20 E4017@%d:5"},
		{"doubtful name", number, "i64", "f(1)", "E3002@1:8 E4017@%d:5"},
		{"defer", id, "Id", "defer f(1)", "E3001@1:20 E4017@%d:11"},
		{"argument", id, "Id", "f(true + 1)", "E3001@1:20 E4017@%d:5"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := tc.head + gameStart + "export \"f\" fn f(x: i32) -> " + tc.result + " {}\nfn use() {\n    "
			line := strings.Count(src, "\n") + 1
			checkDiagnostics(t, src+tc.call+"\n}\n", fmt.Sprintf(tc.want, line))
		})
	}
}

func TestExportGenericWorldResultHelp(t *testing.T) {
	const world = "struct World[T] {\n    shots: Pool[T]\n}\n\n"
	frontCase(t, world+gameStart+`export "open_world" fn open(a: mut Arena) -> ^World[i64] {}`,
		"E4020", "Return a non-generic managed struct, allocating its fields in the `mut Arena` parameter.")
}

func TestExportInvalidBorrowDoesNotGetBoolHelp(t *testing.T) {
	for _, typ := range []string{"mut ^[]Handle[Shot]", "ref ^Option[i64]"} {
		src := gameTypes + gameStart + `export "take_value" fn take(x: ` + typ + ") {}"
		frontCase(t, src, "E4020", "")
		_, ds := analyzeAll(parse(t, strings.Replace(src, "^", "", 1)))
		if strings.Contains(ds.Help, "a byte that is no `bool`") {
			t.Errorf("%s: unexpected bool help %q", typ, ds.Help)
		}
	}
}
