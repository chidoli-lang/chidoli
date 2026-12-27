package interp

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var readmeSectionRE = regexp.MustCompile(`§+\d+(?:\.\d+)?`)

func checkReadmeTable(readme string, files []string) error {
	if len(files) == 0 {
		return fmt.Errorf("no non-test .go files found")
	}
	want := make(map[string]bool, len(files))
	for _, f := range files {
		want[f] = true
	}

	lines := strings.Split(readme, "\n")
	start := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == "| File | Rules |" {
			start = i
			break
		}
	}
	if start < 0 {
		return fmt.Errorf("README.md has no | File | Rules | table")
	}
	if start+1 >= len(lines) || lines[start+1] != "| --- | --- |" {
		return fmt.Errorf("expected table separator | --- | --- |")
	}

	seen := make(map[string]bool, len(files))
	i := start + 2
	for ; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "|") {
			break
		}
		parts := strings.Split(line, "|")
		if len(parts) != 4 || parts[3] != "" {
			return fmt.Errorf("malformed table row: %q", line)
		}
		fileCell := strings.TrimSpace(parts[1])
		rulesCell := strings.TrimSpace(parts[2])
		if len(fileCell) < 2 || fileCell[0] != '`' || fileCell[len(fileCell)-1] != '`' {
			return fmt.Errorf("file cell not in backquotes: %q", fileCell)
		}
		path := fileCell[1 : len(fileCell)-1]
		if seen[path] {
			return fmt.Errorf("duplicate row for %q", path)
		}
		seen[path] = true
		if !want[path] {
			return fmt.Errorf("row names file that does not exist: %q", path)
		}
		if !readmeSectionRE.MatchString(rulesCell) {
			return fmt.Errorf("row for %q has no section number", path)
		}
	}
	for ; i < len(lines); i++ {
		if line := strings.TrimSpace(lines[i]); strings.HasPrefix(line, "|") {
			return fmt.Errorf("unexpected table line after table: %q", line)
		}
	}

	for _, f := range files {
		if !seen[f] {
			return fmt.Errorf("missing row for %q", f)
		}
	}
	return nil
}

func TestReadmeFileTable(t *testing.T) {
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	err = filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			files = append(files, filepath.ToSlash(path))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := checkReadmeTable(string(readme), files); err != nil {
		t.Fatal(err)
	}
}

func TestCheckReadmeTable(t *testing.T) {
	t.Parallel()
	const valid = `# Title

| File | Rules |
| --- | --- |
| ` + "`a.go`" + ` | A (§1) |
| ` + "`sub/b.go`" + ` | B (§§2.1, 3.2) |
`
	if err := checkReadmeTable(valid, []string{"a.go", "sub/b.go"}); err != nil {
		t.Fatalf("valid table failed: %v", err)
	}

	cases := []struct {
		name   string
		readme string
		files  []string
		want   string
	}{
		{
			name:   "no_files",
			readme: valid,
			files:  nil,
			want:   "no non-test .go files found",
		},
		{
			name:   "missing_row",
			readme: valid,
			files:  []string{"a.go", "sub/b.go", "c.go"},
			want:   `missing row for "c.go"`,
		},
		{
			name:   "nonexistent_file",
			readme: valid,
			files:  []string{"a.go"},
			want:   `does not exist: "sub/b.go"`,
		},
		{
			name: "duplicate_row",
			readme: "| File | Rules |\n| --- | --- |\n" +
				"| `a.go` | A (§1) |\n" +
				"| `a.go` | A again (§2) |\n",
			files: []string{"a.go"},
			want:  `duplicate row for "a.go"`,
		},
		{
			name: "no_section_number",
			readme: "| File | Rules |\n| --- | --- |\n" +
				"| `a.go` | A without section |\n",
			files: []string{"a.go"},
			want:  `no section number`,
		},
		{
			name: "bad_separator",
			readme: "| File | Rules |\n| --- | --- | --- |\n" +
				"| `a.go` | A (§1) |\n",
			files: []string{"a.go"},
			want:  `table separator`,
		},
		{
			name: "extra_cell",
			readme: "| File | Rules |\n| --- | --- |\n" +
				"| `a.go` | A (§1) | extra |\n",
			files: []string{"a.go"},
			want:  `malformed table row`,
		},
		{
			name: "trailing_pipe_line",
			readme: "| File | Rules |\n| --- | --- |\n" +
				"| `a.go` | A (§1) |\n\n" +
				"| `extra.go` | B (§2) |\n",
			files: []string{"a.go"},
			want:  `after table`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkReadmeTable(tc.readme, tc.files)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err %v, want substring %q", err, tc.want)
			}
		})
	}
}
