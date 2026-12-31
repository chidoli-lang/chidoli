package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/bench/benchutil"
)

func TestWorkloadChecksPinned(t *testing.T) {
	repoRoot, err := benchutil.FindRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	compilerBin, err := benchutil.BuildCompiler(repoRoot, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	workloadsDir := filepath.Join(repoRoot, "bench", "runtime", "workloads")
	checksDir := filepath.Join(repoRoot, "bench", "runtime", "testdata", "checks")

	expected := make(map[string]bool, len(defaultWorkloads))
	for _, w := range defaultWorkloads {
		expected[w.name+".txt"] = true
	}

	entries, err := os.ReadDir(checksDir)
	if err != nil {
		t.Fatalf("read %s: %v", checksDir, err)
	}
	for _, e := range entries {
		if e.IsDir() || !expected[e.Name()] {
			t.Errorf("pinned checks entry %q belongs to no workload", e.Name())
		}
	}

	for _, w := range defaultWorkloads {
		pinPath := filepath.Join(checksDir, w.name+".txt")
		want, err := os.ReadFile(pinPath)
		if err != nil {
			t.Errorf("%s: missing pinned checks file %s: %v", w.name, pinPath, err)
			continue
		}

		cmd := exec.Command(compilerBin, "check", "--checks", w.name+".chi")
		cmd.Dir = workloadsDir
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			t.Errorf("%s: chidoli check --checks %s.chi failed: %v\n%s", w.name, w.name, err, stderr.String())
			continue
		}

		got := stdout.Bytes()
		if !bytes.Equal(got, want) {
			missing, added := diffCheckLines(want, got)
			var msg strings.Builder
			msg.WriteString(w.name)
			msg.WriteString(": chidoli check --checks output changed\n")
			if len(missing) > 0 {
				msg.WriteString("missing lines:\n")
				for _, l := range missing {
					msg.WriteString("  - ")
					msg.WriteString(l)
					msg.WriteByte('\n')
				}
			}
			if len(added) > 0 {
				msg.WriteString("new lines:\n")
				for _, l := range added {
					msg.WriteString("  + ")
					msg.WriteString(l)
					msg.WriteByte('\n')
				}
			}
			if len(missing) == 0 && len(added) == 0 {
				msg.WriteString("(line order or trailing newline changed)\n")
			}
			msg.WriteString("compare the checked C with section 30 again, update its row in BASELINES.md, then update the file")
			t.Error(msg.String())
		}
	}
}

func diffCheckLines(want, got []byte) (missing, added []string) {
	wantLines := splitCheckLines(want)
	gotLines := splitCheckLines(got)

	gotCount := make(map[string]int, len(gotLines))
	for _, l := range gotLines {
		gotCount[l]++
	}
	for _, l := range wantLines {
		if gotCount[l] > 0 {
			gotCount[l]--
		} else {
			missing = append(missing, l)
		}
	}

	wantCount := make(map[string]int, len(wantLines))
	for _, l := range wantLines {
		wantCount[l]++
	}
	for _, l := range gotLines {
		if wantCount[l] > 0 {
			wantCount[l]--
		} else {
			added = append(added, l)
		}
	}
	return missing, added
}

func splitCheckLines(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	s := strings.TrimSuffix(string(b), "\n")
	return strings.Split(s, "\n")
}
