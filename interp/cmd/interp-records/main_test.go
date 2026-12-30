package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chidoli-lang/chidoli/interp"
)

func TestInterpRecordsVersion(t *testing.T) {
	// 18.2, 18.4, 23.14: interp-records takes the expected record version as its
	// first argument, replays records of that version, and checks the program hash.
	dir := t.TempDir()
	src := "extern \"c_fn\" fn c_fn(a: i64) -> i64\nfn main() {\n    print(clock_ns())\n    print(c_fn(2))\n}\n"
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	programHash := func(body string) string {
		// 18.2, 23.14: SHA-256 of "<sha256(file)>\n" for a single-module program.
		fileSum := sha256.Sum256([]byte(body))
		progSum := sha256.Sum256([]byte(fmt.Sprintf("%x\n", fileSum)))
		return fmt.Sprintf("%x", progSum)
	}
	write("a.chi", src)
	bSrc := "fn main() {\n    print(1)\n}\n"
	write("b.chi", bSrc)
	hash := programHash(src)
	recBody := "program " + hash + "\nclock 1\ncall c_fn 2 = 3\n"
	write("a.rec", "chidoli-record v0.4.0\n"+recBody)
	write("old.rec", "chidoli-record v0.3.0\n"+recBody)
	write("v1.rec", "chidoli-record v0.2.0\n"+recBody)
	write("next.rec", "chidoli-record v0.4.1\n"+recBody)
	bHash := programHash(bSrc)
	write("b.rec", "chidoli-record v0.4.0\nprogram "+bHash+"\n")
	write("bad_same.rec", "chidoli-record v0.4.0\nprogram "+hash+"\nclock 1\ncall c_fn 9 = 3\n")
	write("bad_other.rec", "chidoli-record v0.4.0\nprogram "+bHash+"\nclock 1\ncall c_fn 9 = 3\n")

	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(wd) }()

	const usage = "usage error: "
	cases := []struct {
		args           []string
		code           int
		stdout, stderr string
		exactStderr    bool
	}{
		{[]string{"v0.3.0", "a.chi", "--replay", "old.rec"}, 0, "1\n3\n", "", false},
		{[]string{"v0.3.0", "--replay", "old.rec", "a.chi"}, 0, "1\n3\n", "", false},
		{[]string{"v0.4.0", "a.chi", "--replay", "a.rec"}, 0, "1\n3\n", "", false},
		{[]string{"v0.4.0", "a.chi", "--replay", "bad_same.rec"}, 101, "1\n", "stop[R0601] a.chi:4:11: line 4 of the record does not fit this call: call c_fn\n", true},
		{[]string{"v0.4.0", "a.chi", "--replay", "bad_other.rec"}, 101, "1\n", "stop[R0601] a.chi:4:11: line 4 of the record does not fit this call: call c_fn (this program is not the one that was recorded)\n", true},
		{[]string{"v0.3.0", "a.chi", "--replay", "a.rec"}, 2, "", usage, false},
		{[]string{"v0.4.0", "a.chi", "--replay", "old.rec"}, 2, "", usage, false},
		{[]string{"v0.2.0", "a.chi", "--replay", "v1.rec"}, 2, "", usage, false},
		{[]string{"v0.4.1", "a.chi", "--replay", "next.rec"}, 2, "", usage, false},
		{nil, 2, "", usage, false},
		{[]string{""}, 2, "", usage, false},
		{[]string{"", "a.chi"}, 2, "", usage, false},
		{[]string{"", "a.chi", "--replay", "a.rec"}, 2, "", usage, false},
		{[]string{"v0.3.0"}, 2, "", usage, false},
		{[]string{"v0.3.0", "a.chi", "--replay", "old.rec", "--record-version", "v0.3.0"}, 2, "", usage, false},
		{[]string{"v0.4.0", "b.chi", "--replay", "b.rec"}, 0, "1\n", "", false},
		{[]string{"v0.4.0", "b.chi"}, 2, "", usage, false},
		{[]string{"v0.3.0", "b.chi"}, 2, "", usage, false},
		{[]string{"nonsense", "b.chi", "--replay", "b.rec"}, 2, "", usage, false},
		{[]string{"nonsense", "b.chi"}, 2, "", usage, false},
	}
	for _, tc := range cases {
		var stdout, stderr bytes.Buffer
		code := run(tc.args, interp.RunOptions{
			WriteLine: func(b []byte) error {
				_, err := stdout.Write(b)
				return err
			},
		}, &stderr)
		stderrOK := strings.HasPrefix(stderr.String(), tc.stderr) && (tc.stderr == "") == (stderr.Len() == 0)
		if tc.exactStderr {
			stderrOK = stderr.String() == tc.stderr
		}
		if code != tc.code || stdout.String() != tc.stdout || !stderrOK {
			t.Errorf("%q: exit code %d, stdout %q, stderr %q, want %d, %q, %q", tc.args, code, stdout.String(), stderr.String(), tc.code, tc.stdout, tc.stderr)
		}
	}
}
