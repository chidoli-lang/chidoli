package cgen

import (
	"fmt"
	"strings"
	"testing"
)

func TestParallelGenericFramesAndRetry(t *testing.T) {
	const source = `fn work[T](xs: ref []T, opt: Option[T]) {}

fn drive[T](xs: ref []T) {
    parallel p in parts(xs.len, 1) {
        work(xs, None)
    }
}

fn main() {
    let small: [2]u8 = zeroed()
    let large: [2]i64 = zeroed()
    drive(small)
    drive(large)
}
`
	var code strings.Builder
	frames, diagnostic, err := (Recording{}).Translate(parse(t, source), "test.chi", false, nil, &code)
	if diagnostic != nil || err != nil {
		t.Fatalf("translate: %v, %v", diagnostic, err)
	}
	var small, large int
	debug := make(map[string]bool)
	for name, frame := range frames.Symbols {
		if strings.HasPrefix(name, "chd_part_") && strings.Contains(name, "drive") {
			if frame.Kind != FrameUser || frame.Report != ExactReport {
				t.Errorf("%s frame: %+v", name, frame)
			}
			switch frame.Limit / 4 {
			case 280 + 16 + 8:
				small++
			case 280 + 16 + 16:
				large++
			default:
				t.Errorf("%s has unexpected cost %d", name, frame.Limit/4)
			}
			debug[name] = true
		}
		if frame.Kind == FrameUser && (strings.Contains(name, "drive") || strings.Contains(name, "work")) {
			if frames.Inline[name] || !strings.Contains(code.String(), noinlinePrefix+"void "+name+"(") {
				t.Errorf("%s should be noinline", name)
			}
		}
	}
	if small != 1 || large != 1 {
		t.Fatalf("part frames: %d small, %d large", small, large)
	}
	var retry strings.Builder
	missing, err := WriteStackRetry(strings.NewReader(code.String()), &retry, frames, debug)
	if missing || err != nil {
		t.Fatalf("rewrite missed a function: %t, %v", missing, err)
	}
	for name := range debug {
		if !strings.Contains(retry.String(), "CHD_STACK_UNOPTIMIZED "+noinlinePrefix+"void "+name+"(") {
			t.Errorf("retry did not disable optimization for %s", name)
		}
	}
}

func TestParallelHeaderChains(t *testing.T) {
	const source = `export "demo_start"

fn work(x: ref i64) {}

fn step[T](x: ref T) {
    parallel p in parts(1, 1) {
        work(p.index)
    }
    %s
}

fn circle() {
    circle()
}

export "demo_step" fn run() {
    circle()
    step(0)
}
`
	for _, tc := range []struct{ name, extra, line string }{
		{"longest", "", "#define CHIDOLI_PARALLEL_demo_start 824"},
		{"circle", "step(x)", "/* CHIDOLI_PARALLEL_demo_start: no largest value, functions call each other in a circle */"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var header strings.Builder
			diagnostic, err := WriteHeader(parse(t, fmt.Sprintf(source, tc.extra)), &header)
			if diagnostic != nil || err != nil {
				t.Fatalf("header: %v, %v", diagnostic, err)
			}
			if !strings.HasSuffix(header.String(), tc.line+"\n#endif\n") {
				t.Fatalf("header: %s", &header)
			}
		})
	}
}
