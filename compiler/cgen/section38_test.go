package cgen

import (
	"strings"
	"testing"
)

func TestManagedFieldsInGeneratedSnapshots(t *testing.T) {
	code := translateConstantData(t, `struct World {
    items: List[u8]
    pool: Pool[u8]
    marks: []u8
}

fn change(w: mut World, s: mut Saves[World]) -> Result[bool] {
    clear(mut w.items)
    append(mut w.items, 50)
    w.marks[0] = 60
    save(mut s, 0, w)
    return Err(true)
}

fn main() {
    arena data(160) {
        arena scratch(272) {
            var w = World{items: alloc_list(mut data, 3), pool: alloc_pool(mut data, 1), marks: alloc_zeroed(mut data, 1)}
            var s: Saves[World] = alloc_saves(mut data, w, 1)
            append(mut w.items, 1)
            w.marks[0] = 2
            save(mut s, 0, w)
            w.items[0] = 3
            w.marks[0] = 4
            let result = attempt(mut scratch, change(mut w, mut s))
            print(w.items[0])
            print(w.marks[0])
            restore(mut w, s, 0)
            print(w.items[0])
            print(w.marks[0])
        }
    }
}
`)
	for _, want := range []string{
		"{0, 1, true},\n{64, 1, false},",
		"chd_world_views(back ? NULL : data, back ? data : NULL, from, w);",
		"chd_world_views(dst + at, src + at, src, w);",
		"memcpy(dst ? dst + at : live, src ? src + at : live, bytes);",
		"at += chd_align_up(chd_view_bytes(view, field, true), 8);",
	} {
		if !strings.Contains(code, want) {
			t.Errorf("missing snapshot C %q", want)
		}
	}
	if got := compileBracketLimitedC(t, code, true); got != "3\n4\n1\n2\n" {
		t.Errorf("output = %q", got)
	}
}

func TestManagedSnapshotAllocationOverflow(t *testing.T) {
	code := translateConstantData(t, `struct World {
    pool: Pool[u8]
    items: List[u8]
    marks: []u8
}

fn too_many(a: mut Arena, w: ref World) {
    let saves: Saves[World] = alloc_saves(mut a, w, 9223372036854775807)
}

fn main() {
    arena data(64) {
        arena scratch(8) {
            var w = World{pool: alloc_pool(mut data, 0), items: alloc_list(mut data, 1), marks: alloc_zeroed(mut data, 1)}
            match attempt(mut scratch, too_many(mut data, w)) {
                Ok {}
                Err(s) {
                    print(s.code)
                }
            }
        }
    }
}
`)
	const want = "stop[R0503] constants.chi:8:31: allocation request does not fit in i64\n503\n"
	if got := compileBracketLimitedC(t, code, true); got != want {
		t.Errorf("oversized allocation output = %q", got)
	}
}

func TestPoolOnlyGeneratedCHasNoViews(t *testing.T) {
	code := translateConstantData(t, `struct World {
    pool: Pool[u8]
    frame: i64
}

struct Log {
    items: List[i64]
}

fn step(w: mut World) {
    w.frame += 1
}

fn main() {
    arena a(512) {
        var w = World{pool: alloc_pool(mut a, 1), frame: 0}
        var s: Saves[World] = alloc_saves(mut a, w, 1)
        save(mut s, 0, w)
        let r = attempt(mut a, step(mut w))
        restore(mut w, s, 0)
        print(w.frame)
    }
}
`)
	// 38.8. The parts for lists and slices are left out, markers included.
	for _, unwanted := range []string{"chd_saved_view", "view_count", "chd_world_views", "CHD_SAVED_VIEW", "CHD_WORLD_VIEW", "CHD_SNAPSHOT"} {
		if strings.Contains(code, unwanted) {
			t.Errorf("C for pool-only snapshots contains %q", unwanted)
		}
	}
}

func TestWorldWithViewsEmitsViewRuntime(t *testing.T) {
	for _, tc := range []struct {
		name, source string
	}{
		{"saved list", `struct World {
    pool: Pool[u8]
    items: List[i64]
}

fn main() {
    arena a(512) {
        var w = World{pool: alloc_pool(mut a, 1), items: alloc_list(mut a, 1)}
        var s: Saves[World] = alloc_saves(mut a, w, 1)
        save(mut s, 0, w)
    }
}
`},
		{"attempted slice", `struct World {
    items: []i64
}

fn step(w: mut World) {
    w.items[0] = 1
}

fn main() {
    arena data(64) {
        arena scratch(64) {
            var w = World{items: alloc_zeroed(mut data, 1)}
            let r = attempt(mut scratch, step(mut w))
        }
    }
}
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := translateConstantData(t, tc.source)
			if !strings.Contains(code, "view_count") {
				t.Error("C for a world with views is missing view_count")
			}
		})
	}
}
