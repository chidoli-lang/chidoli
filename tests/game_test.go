package tests

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const (
	// Expected output when screen_open returns NULL (Appendices H and I).
	gameNoScreen = "4\nno screen\n"

	// Exact line in screen.c (Appendix I) that triggers going back.
	backLine = `    if ((frame == 150 && s->backs == 0) || (frame == 200 && s->backs == 1)) { in->back = s->backs == 0 ? 60 : 25; s->backs++; }`

	// Program checking Appendix J refused bytes, target handles and round-trip
	// writing without needing draw.chi or screen.c.
	refusedBytesMain = `import game
import saved

// Byte offsets in saved.write output (5.5 sizes, 33.1 no padding; Vec2 holds two f32 = 8 bytes):
// Header: version (i64, 8) at 0, player (at Vec2 8, facing Vec2 8, health i64 8, cooldown i64 8) at 8..40,
// random (u32, 4) at 40, score (i64, 8) at 44, frame (i64, 8) at 52,
// enemies (i64, 8) at 60, shots (i64, 8) at 68; total 76 bytes.
let off_version: i64 = 0

let off_frame: i64 = 52

let off_enemies: i64 = 60

let off_shots: i64 = 68

// Enemy 0 (Mood.Hunt: 4-byte tag, no payload) is 8 + 4 + 8 = 20 bytes (76..96).
// Enemy 1 (Mood.Stunned(i64): 4-byte tag + 8-byte payload) is 8 + 12 + 8 = 28 bytes (96..124).
// SavedShot 0 starts at 124: at (8), speed (8), life (8), target (i64, 8) at 148.
let off_shot0_target: i64 = 148

fn put_i64(buf: mut List[u8], off: i64, v: i64) {
    arena tmp(8) {
        var bytes: List[u8] = alloc_list(mut tmp, 8)
        append_bytes(mut bytes, v)
        for i in 0..8 {
            buf[off + i] = bytes[i]
        }
    }
}

fn same_bytes(a: ref []u8, b: ref []u8) -> bool {
    if a.len != b.len {
        return false
    }
    for i in 0..a.len {
        if a[i] != b[i] {
            return false
        }
    }
    return true
}

fn check_read(data: ref []u8) {
    arena mem(65536) {
        var world = game.World{
            player: zeroed(),
            enemies: alloc_pool(mut mem, game.max_enemies),
            shots: alloc_pool(mut mem, game.max_shots),
            random: 0,
            score: 0,
            frame: 0,
        }
        match saved.read(mut world, data) {
            Some(size) {
                print(size)
            }
            None {
                print("none")
            }
        }
    }
}

fn check_i64(base: ref []u8, off: i64, v: i64) {
    arena mem(4096) {
        var buf: List[u8] = alloc_list(mut mem, base.len)
        for i in 0..base.len {
            append(mut buf, base[i])
        }
        put_i64(mut buf, off, v)
        check_read(buf)
    }
}

fn check_short(base: ref []u8) {
    arena mem(4096) {
        let n = base.len - 1
        var buf: List[u8] = alloc_list(mut mem, n)
        for i in 0..n {
            append(mut buf, base[i])
        }
        check_read(buf)
    }
}

fn check_long(base: ref []u8) {
    arena mem(4096) {
        var buf: List[u8] = alloc_list(mut mem, base.len + 1)
        for i in 0..base.len {
            append(mut buf, base[i])
        }
        append(mut buf, 0)
        check_read(buf)
    }
}

// Reads a world of zero bytes but for the version and the two counts. A zero enemy
// (Mood.Wander, 4-byte tag + 8-byte payload) is 8 + 12 + 8 = 28 bytes, and a zero shot,
// with the enemy of row 0 as its target, 32. All the bytes that the counts ask for are
// there, so that only the counts can be refused.
fn check_counts(enemies: i64, shots: i64, size: i64) {
    arena mem(8192) {
        var buf: List[u8] = alloc_list(mut mem, size)
        for i in 0..size {
            append(mut buf, 0)
        }
        put_i64(mut buf, off_version, 1)
        put_i64(mut buf, off_enemies, enemies)
        put_i64(mut buf, off_shots, shots)
        check_read(buf)
    }
}

fn main() {
    arena mem(65536) {
        var world = game.World{
            player: game.Player{at: Vec2{x: 16.0, y: 24.0}, facing: Vec2{x: 1.0, y: 0.0}, health: 15, cooldown: 2},
            enemies: alloc_pool(mut mem, game.max_enemies),
            shots: alloc_pool(mut mem, game.max_shots),
            random: 123456,
            score: 30,
            frame: 7,
        }
        let h0 = insert(mut world.enemies, game.Enemy{at: Vec2{x: 32.0, y: 40.0}, mood: game.Mood.Hunt, health: 2})
        let h1 = insert(mut world.enemies, game.Enemy{at: Vec2{x: 48.0, y: 56.0}, mood: game.Mood.Stunned(5), health: 1})
        let s0 = insert(mut world.shots, game.Shot{at: Vec2{x: 20.0, y: 20.0}, speed: Vec2{x: 3.0, y: 0.0}, life: 10, target: Some(h1)})
        let s1 = insert(mut world.shots, game.Shot{at: Vec2{x: 22.0, y: 20.0}, speed: Vec2{x: 0.0, y: 3.0}, life: 12, target: None})
        let h2 = insert(mut world.enemies, game.Enemy{at: Vec2{x: 64.0, y: 40.0}, mood: game.Mood.Hunt, health: 1})
        let s2 = insert(mut world.shots, game.Shot{at: Vec2{x: 24.0, y: 20.0}, speed: Vec2{x: 3.0, y: 0.0}, life: 14, target: Some(h2)})
        let gone = remove(mut world.enemies, h2)

        var rows: Map[Handle[game.Enemy], i64] = alloc_map(mut mem, game.max_enemies)
        var data: List[u8] = alloc_list(mut mem, 1024)
        saved.write(world, mut rows, mut data)
        print(data.len)

        var loaded = game.World{
            player: zeroed(),
            enemies: alloc_pool(mut mem, game.max_enemies),
            shots: alloc_pool(mut mem, game.max_shots),
            random: 0,
            score: 0,
            frame: 0,
        }
        match saved.read(mut loaded, data) {
            Some(size) {
                print(size)
                match loaded.shots.rows[0].target {
                    Some(h) {
                        match get(loaded.enemies, h) {
                            Some(e) {
                                print(e.health)
                                print(e.at.x == 48.0)
                            }
                            None {
                                print("missing")
                            }
                        }
                    }
                    None {
                        print("no target")
                    }
                }
                for i in 1..3 {
                    match loaded.shots.rows[i].target {
                        Some(h) {
                            print("unexpected")
                        }
                        None {
                            print("none")
                        }
                    }
                }
                var again: List[u8] = alloc_list(mut mem, 1024)
                saved.write(loaded, mut rows, mut again)
                print(same_bytes(data, again))
            }
            None {
                print("none")
            }
        }

        check_i64(data, off_version, 1)
        check_i64(data, off_version, 2)
        check_i64(data, off_frame, 0)
        check_i64(data, off_frame, -1)
        check_i64(data, off_shot0_target, -1)
        check_i64(data, off_shot0_target, 0)
        check_i64(data, off_shot0_target, 1)
        check_i64(data, off_shot0_target, -2)
        check_i64(data, off_shot0_target, 2)
        check_short(data)
        check_long(data)

        check_counts(0, 0, 76)
        check_counts(-1, 0, 76)
        check_counts(0, -1, 76)
        check_counts(game.max_enemies, 0, 76 + game.max_enemies * 28)
        check_counts(game.max_enemies + 1, 0, 76 + (game.max_enemies + 1) * 28)
        check_counts(1, game.max_shots, 76 + 28 + game.max_shots * 32)
        check_counts(1, game.max_shots + 1, 76 + 28 + (game.max_shots + 1) * 32)
    }
}
`

	// Expected stdout of refusedBytesMain (Appendix J, rules 5.5 and 33.1):
	// 220 bytes written and read, shot 0 targets enemy 1 (health 1, at.x == 48.0),
	// the target None of shot 1 and the gone enemy of shot 2 are read as None, and the
	// re-written bytes match. Then the version, the frame and the target of shot 0, each
	// with accepted values beside the refused ones, and a byte too few and too many.
	// Then the counts at both sides of their limits: 0 and 0 (76 bytes), -1 of each,
	// 64 enemies (76 + 64 * 28 = 1868) and 65, 128 shots (76 + 28 + 128 * 32 = 4200) and 129.
	refusedBytesWant = "220\n220\n1\ntrue\nnone\nnone\ntrue\n" +
		"220\nnone\n220\nnone\n" +
		"220\n220\n220\nnone\nnone\n" +
		"none\nnone\n" +
		"76\nnone\nnone\n1868\nnone\n4200\nnone\n"
)

type gameSampleFile struct {
	name     string
	appendix string
}

type gameSampleSpec struct {
	version      string
	files        []gameSampleFile
	wantStdout   string
	wantPictures int
	// If dupShift > 0, saved picture indices in [dupFirst, dupLast] must equal
	// the picture dupShift lower, and all other saved pictures must be unique.
	dupFirst int
	dupLast  int
	dupShift int
}

// Game sample specification from Appendices H, I and J; TestGameSample sets
// version to the newest version whose 27/ section compiler/conformance.txt
// names (or the current version under CHIDOLI_ALL=1).
var gameSamples = []gameSampleSpec{
	{
		files: []gameSampleFile{
			{name: "level.chi", appendix: "appendix-h-game-sample.md"},
			{name: "game.chi", appendix: "appendix-h-game-sample.md"},
			{name: "draw.chi", appendix: "appendix-i-game-sample-screen.md"},
			{name: "screen.c", appendix: "appendix-i-game-sample-screen.md"},
			{name: "saved.chi", appendix: "appendix-j-game-sample-saves.md"},
			{name: "main.chi", appendix: "appendix-j-game-sample-saves.md"},
		},
		// Appendices H, I and J: 1200 + 85 = 1285 screen_show calls,
		// every tenth saved -> (1285-1)/10 + 1 = 129 files. Going back 60 at frame
		// 150 makes 0150.ppm..0200.ppm equal 0090.ppm..0140.ppm; going back 25 at
		// frame 200 shifts by 25 (not a multiple of 10), so no other files match.
		wantStdout:   "4\n277\n85\n85\n792\n1200\n960\n11\n24\n301222018\n",
		wantPictures: 129,
		dupFirst:     150,
		dupLast:      200,
		dupShift:     60,
	},
}

var gameFuncNames = []string{
	"screen_open",
	"screen_draw",
	"screen_text",
	"screen_show",
	"screen_input",
	"screen_close",
}

// loadGameSample reads the sample files of spec from their appendices.
func loadGameSample(t *testing.T, sample gameSampleSpec) (files map[string]string, appHText string) {
	t.Helper()
	appHPath := filepath.Join("..", "spec", sample.version, "appendix-h-game-sample.md")
	rawH, err := os.ReadFile(appHPath)
	if err != nil {
		t.Fatalf("reading %s: %v", appHPath, err)
	}
	appHText = string(rawH)

	blocksByApp := map[string]map[string]string{}
	files = make(map[string]string, len(sample.files))
	for _, f := range sample.files {
		blocks, ok := blocksByApp[f.appendix]
		if !ok {
			p := filepath.Join("..", "spec", sample.version, f.appendix)
			blocks = extractMarkdownBlocks(t, p)
			blocksByApp[f.appendix] = blocks
		}
		if blocks[f.name] == "" {
			t.Fatalf("missing code block for %s in spec/%s/%s", f.name, sample.version, f.appendix)
		}
		files[f.name] = blocks[f.name]
	}
	return files, appHText
}

// replaceOnce replaces old with new in src and fails loudly if old does not
// appear exactly once (Appendices H, I and J).
func replaceOnce(t *testing.T, label, src, old, new string) string {
	t.Helper()
	if n := strings.Count(src, old); n != 1 {
		t.Fatalf("%s: expected 1 occurrence of %q, found %d", label, old, n)
	}
	return strings.Replace(src, old, new, 1)
}

// checkPPMFrame checks a picture of the game (Appendix I): its size is that of
// draw.open in main.chi, and its last pixel is the outer corner of the wall,
// which nothing covers: the text is at the top, and a shot in a wall is gone
// before it is drawn.
func checkPPMFrame(name string, data []byte) error {
	pixels, ok := bytes.CutPrefix(data, []byte("P6 160 96 255\n"))
	if !ok {
		return fmt.Errorf("%s: wrong header in %q", name, data[:min(len(data), 20)])
	}
	if len(pixels) != 160*96*3 {
		return fmt.Errorf("%s: %d bytes of pixels, want %d", name, len(pixels), 160*96*3)
	}
	if last := pixels[len(pixels)-3:]; !bytes.Equal(last, []byte{0x60, 0x60, 0x70}) {
		return fmt.Errorf("%s: last pixel %x, want the wall 606070", name, last)
	}
	return nil
}

// sampleVersion chooses the version whose appendix sample a compiler test
// reads, and reports whether that version is listed in compiler/conformance.txt.
// Under runAll (CHIDOLI_ALL=1), it picks currentVersion(); otherwise it picks
// the newest version in suiteVersions for which listed(v) holds.
func sampleVersion(runAll bool, listed func(version string) bool) (string, bool) {
	if runAll {
		v := currentVersion()
		return v, listed(v)
	}
	for i := len(suiteVersions) - 1; i >= 0; i-- {
		v := suiteVersions[i]
		if listed(v) {
			return v, true
		}
	}
	return "", false
}

// It changes suiteVersions, so it is not parallel.
func TestGameSampleVersion(t *testing.T) {
	saved := suiteVersions
	prev := currentVersion()
	suiteVersions = append(append([]string{}, saved...), laterVersionDir)
	defer func() { suiteVersions = saved }()

	for _, tc := range []struct {
		name       string
		runAll     bool
		listedVers map[string]bool
		wantVer    string
		wantListed bool
	}{
		{"prev_only", false, map[string]bool{prev: true}, prev, true},
		{"prev_only_all", true, map[string]bool{prev: true}, laterVersionDir, false},
		{"prev_and_later", false, map[string]bool{prev: true, laterVersionDir: true}, laterVersionDir, true},
		{"prev_and_later_all", true, map[string]bool{prev: true, laterVersionDir: true}, laterVersionDir, true},
		{"none", false, map[string]bool{}, "", false},
		{"none_all", true, map[string]bool{}, laterVersionDir, false},
	} {
		ver, listed := sampleVersion(tc.runAll, func(v string) bool { return tc.listedVers[v] })
		if ver != tc.wantVer || listed != tc.wantListed {
			t.Errorf("%s: sampleVersion = (%q, %v), want (%q, %v)", tc.name, ver, listed, tc.wantVer, tc.wantListed)
		}
	}
}

// TestGameSample tests the Appendices H, I and J game sample, per
// rules 15.5, 15.8, 27.6, 29, 32 and 33:
//   - extracts the sample files by name, checks fmt --check and check --c-header prefix
//   - checks expected output numbers match the Appendix H prose
//   - builds and runs with --link screen.c, with --sanitize, and records/replays
//   - checks strict C11 at -O0/-O2/-O3 and C23 compatibility
//   - checks @noalloc marks, and that an arena in a function that update calls is E5018
//   - checks screen_open returning NULL prints 4 and no screen
//   - checks CHIDOLI_FRAMES writes every tenth picture as a valid P6 PPM file
//   - checks going-back limits and Appendix J refused bytes
func TestGameSample(t *testing.T) {
	r, _, recVer := setupCHeaderTest(t)
	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	req, err := loadCompilerConformanceList("../compiler/conformance.txt", allTests)
	if err != nil {
		t.Fatalf("reading compiler conformance list: %v", err)
	}
	ver, listed := sampleVersion(os.Getenv("CHIDOLI_ALL") == "1", func(v string) bool {
		return anySectionTestListed(allTests, req, []string{v}, "27")
	})
	if ver == "" {
		t.Skip("no test of a 27/ section listed in ../compiler/conformance.txt; set CHIDOLI_ALL=1 to run")
	}

	for _, sample := range gameSamples {
		sample := sample
		sample.version = ver
		t.Run(sample.version, func(t *testing.T) {
			t.Parallel()
			files, appHText := loadGameSample(t, sample)
			want := testHeader{kind: expectRun, stdout: sample.wantStdout}

			stage := func(t *testing.T) (string, string, string) {
				t.Helper()
				dir := t.TempDir()
				for name, src := range files {
					writeCLIFile(t, filepath.Join(dir, name), src)
				}
				return dir, "main.chi", "screen.c"
			}

			recordAndReplay := func(t *testing.T, dir string, want testHeader) {
				t.Helper()
				if r.sanitize == sanitizeAddress {
					return
				}
				recRes := r.recordRun(dir, "main.chi", "--link", "screen.c")
				checkCHeaderResult(t, r, listed, r.checkRuntime(recRes, "main.chi", want))
				for _, rp := range r.replayersFor(recVer) {
					repRes := r.replay(rp, dir, "main.chi", recordName)
					if err := r.checkRuntime(repRes, "main.chi", want); err != nil {
						checkCHeaderResult(t, r, listed, fmt.Errorf("%s --replay: %w", rp.name, err))
					}
				}
			}

			t.Run("appendix_expected_numbers", func(t *testing.T) {
				t.Parallel()
				rest := appHText
				for _, line := range strings.Split(strings.TrimSuffix(sample.wantStdout, "\n"), "\n") {
					_, after, ok := strings.Cut(rest, "`"+line+"`")
					if !ok {
						t.Fatalf("Appendix H (%s) does not name %q after the output before it", sample.version, line)
					}
					rest = after
				}
				if !strings.Contains(appHText, "`no screen`") {
					t.Errorf("Appendix H (%s) no longer names %q", sample.version, "no screen")
				}
			})

			dir, _, _ := stage(t)
			for _, f := range sample.files {
				if !strings.HasSuffix(f.name, ".chi") {
					continue
				}
				fmtRes := r.execCmd(dir, r.bin, "fmt", "--check", f.name)
				checkCHeaderResult(t, r, listed, r.checkBuildOK(fmtRes, "fmt --check", f.name))
			}

			hdrRes := r.execCmd(dir, r.bin, "check", "--c-header", "main.chi")
			checkCHeaderResult(t, r, listed, r.checkExecOK(hdrRes, 0, "check --c-header", nil))
			if hdrRes.stderr != "" {
				checkCHeaderResult(t, r, listed, fmt.Errorf("expected empty stderr, got %q", hdrRes.stderr))
			}
			if !strings.HasSuffix(hdrRes.stdout, "#endif\n") {
				checkCHeaderResult(t, r, listed, fmt.Errorf("expected header to end with #endif\\n, got %q", hdrRes.stdout))
			}
			if !strings.HasPrefix(files["screen.c"], hdrRes.stdout) {
				checkCHeaderResult(t, r, listed, fmt.Errorf("Appendix I (%s) screen.c does not start with check --c-header output:\ngot:\n%s", sample.version, hdrRes.stdout))
			}

			t.Run("build_run_and_record_replay", func(t *testing.T) {
				t.Parallel()
				gdir, _, _ := stage(t)

				exePath := filepath.Join(gdir, "game")
				buildRes := r.execCmd(gdir, r.bin, "build", "main.chi", "--link", "screen.c", "-o", exePath, "--virtual-clock")
				checkCHeaderResult(t, r, listed, r.checkBuildOK(buildRes, "build --link", "main.chi"))
				runExeRes := r.execCmd(gdir, exePath)
				checkCHeaderResult(t, r, listed, r.checkRuntime(runExeRes, "main.chi", want))

				runSanRes := r.execCmd(gdir, r.bin, "run", "main.chi", "--link", "screen.c", "--virtual-clock", "--sanitize")
				checkCHeaderResult(t, r, listed, r.checkRuntime(runSanRes, "main.chi", want))

				recordAndReplay(t, gdir, want)
			})

			t.Run("strict_c11_opt_levels", func(t *testing.T) {
				t.Parallel()
				checkStrictC11OptLevels(t, r, listed, stage, want)
			})

			t.Run("c23_compatibility", func(t *testing.T) {
				t.Parallel()
				checkC23Compatibility(t, r, listed, stage, hdrRes.stdout, gameFuncNames, nil)
			})

			t.Run("noalloc_check", func(t *testing.T) {
				t.Parallel()
				if !strings.Contains(files["game.chi"], "@noalloc\npub fn update(") {
					t.Fatal("game.chi is missing @noalloc mark on pub fn update")
				}
				for _, mark := range []string{
					"@noalloc\nextern \"screen_draw\"",
					"@noalloc\nextern \"screen_text\"",
					"@noalloc\nextern \"screen_show\"",
					"@noalloc\npub fn frame(",
				} {
					if !strings.Contains(files["draw.chi"], mark) {
						t.Fatalf("draw.chi is missing %q", mark)
					}
				}

				gdir, _, _ := stage(t)
				okRes := r.execCmd(gdir, r.bin, "check", "main.chi")
				checkCHeaderResult(t, r, listed, r.checkExecOK(okRes, 0, "check main.chi", nil))

				// An arena in spawn, which has no mark itself: the error stands at the
				// call in the marked update (29.3).
				const (
					spawnHead = "\nfn spawn(world: mut World, room: ref level.Room, commands: mut List[Command]) {\n"
					spawnCall = "\n    spawn(mut world, room, mut commands)\n"
				)
				game := files["game.chi"]
				if strings.Count(game, spawnHead) != 1 || strings.Count(game, spawnCall) != 1 {
					t.Fatal("game.chi: the function spawn or its call in update is not where the test changes it")
				}
				mutGame := strings.Replace(game, spawnHead, spawnHead+"    arena tmp(64) {\n        var extra: List[i64] = alloc_list(mut tmp, 1)\n    }\n", 1)
				writeCLIFile(t, filepath.Join(gdir, "game.chi"), mutGame)
				line := strings.Count(mutGame[:strings.Index(mutGame, spawnCall)+1], "\n") + 1
				badRes := r.execCmd(gdir, r.bin, "check", "main.chi")
				checkCHeaderResult(t, r, listed, r.checkExecOK(badRes, 1, "check of an arena in spawn", nil))
				if badRes.stdout != "" {
					checkCHeaderResult(t, r, listed, fmt.Errorf("check of an arena in spawn: stdout %q, want none", badRes.stdout))
				}
				checkCHeaderResult(t, r, listed, checkCompileErrorDiagnostics(badRes.stderr, "main.chi", testHeader{
					kind:   expectCompileError,
					errors: []expectedError{{file: "game.chi", code: "E5018", line: line, column: callColumn(t, mutGame, line, "spawn(")}},
				}))
			})

			t.Run("no_screen", func(t *testing.T) {
				t.Parallel()
				const (
					oldOpen = "    if (width <= 0 || height <= 0 || width > INT32_MAX / height) return NULL;\n"
					newOpen = "    (void)width; (void)height; return NULL;\n"
				)
				mutC := replaceOnce(t, "screen.c open guard", files["screen.c"], oldOpen, newOpen)
				gdir, _, _ := stage(t)
				writeCLIFile(t, filepath.Join(gdir, "screen.c"), mutC)
				res := r.execCmd(gdir, r.bin, "run", "main.chi", "--link", "screen.c", "--virtual-clock")
				wantNone := testHeader{kind: expectRun, stdout: gameNoScreen}
				checkCHeaderResult(t, r, listed, r.checkRuntime(res, "main.chi", wantNone))
				recordAndReplay(t, gdir, wantNone)
			})

			t.Run("frames_ppm", func(t *testing.T) {
				t.Parallel()
				gdir, _, _ := stage(t)
				exePath := filepath.Join(gdir, "game")
				buildRes := r.execCmd(gdir, r.bin, "build", "main.chi", "--link", "screen.c", "-o", exePath, "--virtual-clock")
				checkCHeaderResult(t, r, listed, r.checkBuildOK(buildRes, "build --link", "main.chi"))

				framesDir := t.TempDir()
				runRes := r.execCmdEnv(gdir, []string{"CHIDOLI_FRAMES=" + framesDir}, exePath)
				checkCHeaderResult(t, r, listed, r.checkRuntime(runRes, "main.chi", want))

				entries, err := os.ReadDir(framesDir)
				if err != nil {
					t.Fatalf("reading frames dir: %v", err)
				}
				names := make([]string, 0, len(entries))
				for _, e := range entries {
					names = append(names, e.Name())
				}
				sort.Strings(names)

				if len(names) != sample.wantPictures {
					t.Fatalf("got %d frame files, want %d: %v", len(names), sample.wantPictures, names)
				}
				seen := map[string]string{}
				byName := map[string][]byte{}
				for i, name := range names {
					idx := i * 10
					wantName := fmt.Sprintf("%04d.ppm", idx)
					if name != wantName {
						t.Errorf("frame[%d]: got %q, want %q", i, name, wantName)
					}
					fullPath := filepath.Join(framesDir, name)
					data, err := os.ReadFile(fullPath)
					if err != nil {
						t.Fatalf("reading %s: %v", fullPath, err)
					}
					if err := checkPPMFrame(name, data); err != nil {
						t.Error(err)
					}
					byName[name] = data
					// Appendix I and J: replayed frames in [dupFirst, dupLast] match
					// the picture dupShift lower; otherwise no two pictures are alike.
					if sample.dupShift > 0 && idx >= sample.dupFirst && idx <= sample.dupLast {
						earlier := fmt.Sprintf("%04d.ppm", idx-sample.dupShift)
						if !bytes.Equal(data, byName[earlier]) {
							t.Errorf("%s does not equal %s", name, earlier)
						}
						continue
					}
					if other, ok := seen[string(data)]; ok {
						t.Errorf("%s is the same picture as %s", name, other)
					}
					seen[string(data)] = name
				}
			})

			// Appendix J: going back further than the kept frames reach changes nothing.
			// First go-back at frame 30 by 60 (only 30 kept) is ignored, leaving only
			// the second go-back of 25 at frame 200.
			t.Run("back_past_kept", func(t *testing.T) {
				t.Parallel()
				const newLine = `    if ((frame == 30 && s->backs == 0) || (frame == 200 && s->backs == 1)) { in->back = s->backs == 0 ? 60 : 25; s->backs++; }`
				mutC := replaceOnce(t, sample.version+" screen.c back line", files["screen.c"], backLine, newLine)
				gdir, _, _ := stage(t)
				writeCLIFile(t, filepath.Join(gdir, "screen.c"), mutC)
				res := r.execCmd(gdir, r.bin, "run", "main.chi", "--link", "screen.c", "--virtual-clock")
				wantPast := testHeader{kind: expectRun, stdout: "4\n277\n25\n25\n792\n1200\n960\n11\n24\n301222018\n"}
				checkCHeaderResult(t, r, listed, r.checkRuntime(res, "main.chi", wantPast))
			})

			// Appendix J: going back by exactly kept (40 at frame 40) works (40 + 25 = 65
			// replayed), while one more (41 at frame 40) changes nothing (25 replayed).
			// Only the last 60 frames are kept (Appendix H), and going back uses them up:
			// after 60 at frame 150, nothing is kept at frame 90 (60 replayed).
			t.Run("back_at_kept_limit", func(t *testing.T) {
				t.Parallel()
				cases := []struct {
					name    string
					newLine string
					stdout  string
				}{
					{
						name:    "exact_40",
						newLine: `    if ((frame == 40 && s->backs == 0) || (frame == 200 && s->backs == 1)) { in->back = s->backs == 0 ? 40 : 25; s->backs++; }`,
						stdout:  "4\n277\n65\n65\n792\n1200\n960\n11\n24\n301222018\n",
					},
					{
						name:    "one_more_41",
						newLine: `    if ((frame == 40 && s->backs == 0) || (frame == 200 && s->backs == 1)) { in->back = s->backs == 0 ? 41 : 25; s->backs++; }`,
						stdout:  "4\n277\n25\n25\n792\n1200\n960\n11\n24\n301222018\n",
					},
					{
						name:    "past_the_60_kept",
						newLine: `    if ((frame == 150 && s->backs == 0) || (frame == 200 && s->backs == 1)) { in->back = s->backs == 0 ? 61 : 25; s->backs++; }`,
						stdout:  "4\n277\n25\n25\n792\n1200\n960\n11\n24\n301222018\n",
					},
					{
						name:    "nothing_kept_after_60",
						newLine: `    if ((frame == 150 && s->backs == 0) || (frame == 90 && s->backs == 1)) { in->back = s->backs == 0 ? 60 : 1; s->backs++; }`,
						stdout:  "4\n277\n60\n60\n792\n1200\n960\n11\n24\n301222018\n",
					},
				}
				for _, tc := range cases {
					tc := tc
					t.Run(tc.name, func(t *testing.T) {
						t.Parallel()
						mutC := replaceOnce(t, sample.version+" screen.c back line", files["screen.c"], backLine, tc.newLine)
						gdir, _, _ := stage(t)
						writeCLIFile(t, filepath.Join(gdir, "screen.c"), mutC)
						res := r.execCmd(gdir, r.bin, "run", "main.chi", "--link", "screen.c", "--virtual-clock")
						checkCHeaderResult(t, r, listed, r.checkRuntime(res, "main.chi", testHeader{kind: expectRun, stdout: tc.stdout}))
					})
				}
			})

			// Appendix J (and rules 5.5, 33.1, 16): refused bytes, target row lookup,
			// -1 target as None, and identical re-written bytes, without screen.c.
			t.Run("saved_refused_bytes", func(t *testing.T) {
				t.Parallel()
				gdir := t.TempDir()
				for _, name := range []string{"level.chi", "game.chi", "saved.chi"} {
					writeCLIFile(t, filepath.Join(gdir, name), files[name])
				}
				writeCLIFile(t, filepath.Join(gdir, "main.chi"), refusedBytesMain)

				fmtRes := r.execCmd(gdir, r.bin, "fmt", "--check", "main.chi")
				checkCHeaderResult(t, r, listed, r.checkBuildOK(fmtRes, "fmt --check", "main.chi"))

				res := r.execCmd(gdir, r.bin, "run", "main.chi", "--virtual-clock")
				checkCHeaderResult(t, r, listed, r.checkRuntime(res, "main.chi", testHeader{kind: expectRun, stdout: refusedBytesWant}))
			})
		})
	}
}

func extractSingleCodeBlock(t *testing.T, path string) (src string, prose string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	prose = string(raw)
	const openFence = "```text\n"
	const closeFence = "\n```\n"
	i := strings.Index(prose, openFence)
	if i < 0 {
		t.Fatalf("missing ```text block in %s", path)
	}
	rest := prose[i+len(openFence):]
	j := strings.Index(rest, "\n```")
	if j < 0 {
		t.Fatalf("unterminated ```text block in %s", path)
	}
	return rest[:j] + "\n", prose
}

func orderBookExpectations(t *testing.T, src string) (wantRun testHeader, wantShort testHeader) {
	t.Helper()
	assertCol := callColumn(t, src, 39, "assert(")
	insertCol := callColumn(t, src, 37, "insert(")
	attemptCol := callColumn(t, src, 117, "attempt(")
	wantRun = testHeader{
		kind: expectRun,
		caught: []expectedError{
			{code: "R0301", line: 39, column: assertCol},
			{code: "R0506", line: 37, column: insertCol},
			{code: "R0101", line: 47, column: 30},
			{code: "R0301", line: 39, column: assertCol},
			{code: "R0506", line: 37, column: insertCol},
			{code: "R0101", line: 47, column: 30},
		},
		stdout: "40\n0\n0\n40\n4\n6\n13387340002287522798\ntrue\n",
	}
	wantShort = testHeader{
		kind:   expectStop,
		code:   "R0503",
		line:   117,
		column: attemptCol,
	}
	return wantRun, wantShort
}

// TestOrderBookSampleInterp tests Appendix K (book.chi) on the reference interpreter.
func TestOrderBookSampleInterp(t *testing.T) {
	requireImplDir(t, "interpreter", "../interp/cmd/interp")
	bin := buildInterp(t)
	r := testRunner{kind: implInterp, bin: bin}

	src, prose := extractSingleCodeBlock(t, filepath.Join("..", "spec", currentVersion(), "appendix-k-order-book-sample.md"))
	if !strings.Contains(prose, "13387340002287522798") {
		t.Fatalf("Appendix K prose does not state expected checksum")
	}
	wantRun, wantShort := orderBookExpectations(t, src)

	t.Run("run", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "book.chi"), src)
		res := r.execCmd(dir, r.bin, "book.chi", "--virtual-clock")
		if err := r.checkRuntime(res, "book.chi", wantRun); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("room_one_byte_short", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		shortSrc := replaceOnce(t, "Appendix K room arena", src, "arena room(1656) {", "arena room(1655) {")
		writeCLIFile(t, filepath.Join(dir, "book.chi"), shortSrc)
		res := r.execCmd(dir, r.bin, "book.chi", "--virtual-clock")
		if err := r.checkRuntime(res, "book.chi", wantShort); err != nil {
			t.Fatal(err)
		}
	})
}

// TestOrderBookSampleCompiler tests Appendix K (book.chi) on the compiler:
// fmt --check, run with checksum and caught stops, and 1655-byte R0503.
func TestOrderBookSampleCompiler(t *testing.T) {
	r, _, _ := setupCHeaderTest(t)
	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	req, err := loadCompilerConformanceList("../compiler/conformance.txt", allTests)
	if err != nil {
		t.Fatalf("reading compiler conformance list: %v", err)
	}
	ver, listed := sampleVersion(os.Getenv("CHIDOLI_ALL") == "1", func(v string) bool {
		return req[v+"/34/order_book_run.chi"]
	})
	if ver == "" {
		t.Skip("34/order_book_run.chi not listed in compiler/conformance.txt")
	}

	src, _ := extractSingleCodeBlock(t, filepath.Join("..", "spec", ver, "appendix-k-order-book-sample.md"))
	wantRun, wantShort := orderBookExpectations(t, src)

	t.Run("fmt_and_run", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeCLIFile(t, filepath.Join(dir, "book.chi"), src)
		fmtRes := r.execCmd(dir, r.bin, "fmt", "--check", "book.chi")
		checkCHeaderResult(t, r, listed, r.checkBuildOK(fmtRes, "fmt --check", "book.chi"))
		res := r.execCmd(dir, r.bin, "run", "book.chi", "--virtual-clock")
		checkCHeaderResult(t, r, listed, r.checkRuntime(res, "book.chi", wantRun))
	})

	t.Run("room_one_byte_short", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		shortSrc := replaceOnce(t, "Appendix K room arena", src, "arena room(1656) {", "arena room(1655) {")
		writeCLIFile(t, filepath.Join(dir, "book.chi"), shortSrc)
		res := r.execCmd(dir, r.bin, "run", "book.chi", "--virtual-clock")
		checkCHeaderResult(t, r, listed, r.checkRuntime(res, "book.chi", wantShort))
	})
}

var screenSample = gameSampleSpec{
	version: currentVersion(),
	files: []gameSampleFile{
		{name: "level.chi", appendix: "appendix-h-game-sample.md"},
		{name: "game.chi", appendix: "appendix-h-game-sample.md"},
		{name: "play.chi", appendix: "appendix-l-screen-sample.md"},
		{name: "play.h", appendix: "appendix-l-screen-sample.md"},
		{name: "test.c", appendix: "appendix-l-screen-sample.md"},
	},
	wantStdout: "1200\n960\n11\n24\n3664240265\n",
}

// TestScreenSampleInterp tests Appendix L (play.chi with Appendix H's level.chi
// and game.chi) on the reference interpreter (15.5, Appendix L).
func TestScreenSampleInterp(t *testing.T) {
	requireImplDir(t, "interpreter", "../interp/cmd/interp")
	bin := buildInterp(t)
	r := testRunner{kind: implInterp, bin: bin}

	files, _ := loadGameSample(t, screenSample)
	dir := t.TempDir()
	for _, name := range []string{"level.chi", "game.chi", "play.chi"} {
		writeCLIFile(t, filepath.Join(dir, name), files[name])
	}
	want := testHeader{kind: expectRun, stdout: screenSample.wantStdout}
	res := r.execCmd(dir, r.bin, "play.chi", "--virtual-clock")
	if err := r.checkRuntime(res, "play.chi", want); err != nil {
		t.Fatal(err)
	}
}

// TestScreenSampleCompiler tests Appendix L (play.chi, play.h, test.c with
// Appendix H's level.chi and game.chi) on the compiler: fmt --check, exact
// check --c-header match against play.h, standalone program execution matching
// the interpreter, and build --library linked with test.c at -O0, -O2 and -O3
// with stop R0301 at play.chi:107:5 and world reopening (15.5, 35.5, Appendix L).
func TestScreenSampleCompiler(t *testing.T) {
	r, _ := setupLayoutSectionTest(t, "35")
	allTests, err := discoverTests(suiteVersions...)
	if err != nil {
		t.Fatalf("discovering tests: %v", err)
	}
	req, err := loadCompilerConformanceList("../compiler/conformance.txt", allTests)
	if err != nil {
		t.Fatalf("reading compiler conformance list: %v", err)
	}
	ver, listed := sampleVersion(os.Getenv("CHIDOLI_ALL") == "1", func(v string) bool {
		return anySectionTestListed(allTests, req, []string{v}, "35")
	})
	if ver == "" {
		t.Skip("no test of a 35/ section listed in ../compiler/conformance.txt; set CHIDOLI_ALL=1 to run")
	}
	ccs := requireCCompilers(t)

	sample := screenSample
	sample.version = ver
	files, _ := loadGameSample(t, sample)

	t.Run("fmt_header_and_program", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		for _, name := range []string{"level.chi", "game.chi", "play.chi"} {
			writeCLIFile(t, filepath.Join(dir, name), files[name])
			fmtRes := r.execCmd(dir, r.bin, "fmt", "--check", name)
			failListed(t, listed, r.checkBuildOK(fmtRes, "fmt --check", name))
		}

		hdrRes := r.execCmd(dir, r.bin, "check", "--c-header", "play.chi")
		if err := r.checkExecOK(hdrRes, 0, "check --c-header play.chi", nil); err != nil {
			failListed(t, listed, err)
			return
		}
		if hdrRes.stderr != "" {
			failListed(t, listed, fmt.Errorf("check --c-header play.chi wrote stderr: %q", hdrRes.stderr))
			return
		}
		if hdrRes.stdout != files["play.h"] {
			failListed(t, listed, fmt.Errorf("check --c-header play.chi mismatch:\n%s", diffOutput(files["play.h"], hdrRes.stdout)))
			return
		}

		wantProg := testHeader{kind: expectRun, stdout: screenSample.wantStdout}
		runRes := r.execCmd(dir, r.bin, "run", "play.chi", "--virtual-clock")
		failListed(t, listed, r.checkRuntime(runRes, "play.chi", wantProg))
	})

	wantTestCStdout := screenSample.wantStdout + "301\n1\n-7\n0\n0\n1\n"
	wantTestCStops := []expectedError{{code: "R0301", line: 107, column: 5}}

	for _, cc := range ccs {
		cc := cc
		for _, opt := range []string{"-O0", "-O2", "-O3"} {
			opt := opt
			t.Run("library_"+cc.name+"_"+strings.TrimPrefix(opt, "-"), func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				for name, src := range files {
					writeCLIFile(t, filepath.Join(dir, name), src)
				}
				buildRes := r.execCmdEnv(dir, []string{"CC=" + cc.path}, r.bin, "build", "--library", "play.chi")
				if err := r.checkBuildOK(buildRes, "build --library ("+cc.name+")", "play.chi"); err != nil {
					failListed(t, listed, err)
					return
				}
				if err := checkObjectSymbols(r, dir, "play.o", []string{"play_start", "play_open", "play_step"}, nil); err != nil {
					failListed(t, listed, err)
					return
				}
				ccRes := r.execCmd(dir, cc.path, "-std=c11", "-Wall", "-Wextra", "-Werror", opt, "test.c", "play.o", "-lm", "-o", "test_prog")
				if err := r.checkBuildOK(ccRes, cc.name+" "+opt+" test.c", "test.c"); err != nil {
					failListed(t, listed, err)
					return
				}
				runRes := r.execCmd(dir, filepath.Join(dir, "test_prog"))
				if err := r.checkExecOK(runRes, 0, "test_prog ("+cc.name+" "+opt+")", nil); err != nil {
					failListed(t, listed, err)
					return
				}
				if runRes.stdout != wantTestCStdout {
					failListed(t, listed, fmt.Errorf("%s %s stdout mismatch:\n%s", cc.name, opt, diffOutput(wantTestCStdout, runRes.stdout)))
					return
				}
				failListed(t, listed, checkStopDiagnostics(runRes.stderr, "play.chi", wantTestCStops))
			})
		}
	}
}
