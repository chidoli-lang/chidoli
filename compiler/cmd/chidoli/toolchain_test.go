package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"hash"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Rules 12.9 and 15.7. Move the build start forward instead of sleeping
// until the test files are old enough to stamp.
func TestResultInventory(t *testing.T) {
	for _, change := range []string{"rewrite", "writable", "target", "file-target", "walk", "absent", "recent", "owner", "xcrun_db", "SDKs"} {
		t.Run(change, func(t *testing.T) {
			dir := setupResults(t)
			tree := t.TempDir()
			sdks := t.TempDir()
			temp := t.TempDir()
			db := testFile(t, filepath.Join(temp, "xcrun_db"), "data", 0600)
			header := testFile(t, filepath.Join(tree, "stdio.h"), "header", 0600)
			target := testFile(t, filepath.Join(temp, "outside.h"), "outside", 0600)
			roots := toolchainRoots{files: []string{sdks}, trees: []string{tree}, absent: []string{"clang.cfg"}, database: db}
			if change == "file-target" {
				link := filepath.Join(t.TempDir(), "ld")
				linkResultsTestPath(t, target, link)
				roots.files = append(roots.files, link)
			} else {
				linkResultsTestPath(t, target, filepath.Join(tree, "link.h"))
			}
			owner := func(uid uint32) bool { return uid == uint32(os.Geteuid()) }
			inventory = func(h hash.Hash, _ string, cutoff time.Time) bool {
				return toolchain(h, roots, owner, cutoff)
			}
			buildResult(t, "first")
			buildResult(t, "second")
			requireFileContents(t, "calls", "x")
			resultEntries(t, dir, 1)
			switch change {
			case "rewrite":
				testFile(t, header, "HEADER", 0600)
				old := time.Unix(1, 0)
				if err := os.Chtimes(header, old, old); err != nil {
					t.Fatal(err)
				}
			case "writable":
				if err := os.Chmod(db, 0620); err != nil {
					t.Fatal(err)
				}
			case "target", "file-target":
				testFile(t, target, "new target", 0600)
			case "walk":
				testFile(t, filepath.Join(tree, "new.h"), "new", 0600)
			case "absent":
				testFile(t, "clang.cfg", "config", 0600)
			case "recent":
				future := time.Now().Add(2 * time.Hour)
				if err := os.Chtimes(header, future, future); err != nil {
					t.Fatal(err)
				}
			case "owner":
				owner = func(uint32) bool { return rootOwner(501) }
			case "xcrun_db":
				testFile(t, db, "changed", 0600)
			case "SDKs":
				testFile(t, filepath.Join(sdks, "new.sdk"), "sdk", 0600)
			}
			buildResult(t, "third")
			requireFileContents(t, "calls", "xx")
			switch change {
			case "writable", "absent", "recent", "owner":
				resultEntries(t, dir, 1)
			default:
				resultEntries(t, dir, 2)
			}
		})
	}
}

// Rule 12.9. A direct compiler invocation watches the SDK directory as
// well as the chosen SDK, since a new sibling may affect SDK selection.
func TestResultAppleDirectRoots(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Apple driver")
	}
	const dev = "/Library/Developer/CommandLineTools"
	cc, sdks := dev+"/usr/bin/clang", dev+"/SDKs"
	sdk := sdks + "/MacOSX.sdk"
	if _, err := os.Stat(cc); os.IsNotExist(err) {
		t.Skip("needs Apple Command Line Tools")
	} else if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CC", cc)
	t.Setenv("SDKROOT", sdk)
	roots, ok := appleRoots(compilerName())
	if !ok {
		t.Fatal("direct Apple driver has no inventory")
	}
	if !slices.Contains(roots.files, sdks) {
		t.Errorf("SDK directory %s is missing from the inventory", sdks)
	}
	if roots.database != "" || !slices.Contains(roots.trees, sdk+"/usr/include") {
		t.Errorf("direct driver must watch the chosen SDK, with no shim database: %+v", roots)
	}
}

// Rule 12.9. A target outside the searched tree can appear without changing
// the tree or the link itself.
func TestResultInventoryDanglingSymlink(t *testing.T) {
	dir := setupResults(t)
	tree := t.TempDir()
	target := filepath.Join(t.TempDir(), "missing.h")
	linkResultsTestPath(t, target, filepath.Join(tree, "header.h"))
	roots := toolchainRoots{trees: []string{tree}}
	inventory = func(h hash.Hash, _ string, cutoff time.Time) bool {
		return toolchain(h, roots, func(uid uint32) bool { return uid == uint32(os.Geteuid()) }, cutoff)
	}

	buildResult(t, "first")
	buildResult(t, "second")
	requireFileContents(t, "calls", "xx")
	resultEntries(t, dir, 0)
}

func TestResultRecentStatus(t *testing.T) {
	path := testFile(t, filepath.Join(t.TempDir(), "clang"), "driver", 0700)
	old := time.Unix(1, 0)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if toolchain(sha256.New(), toolchainRoots{files: []string{path}}, func(uint32) bool { return true }, old.Add(time.Second)) {
		t.Fatal("accepted recent status change")
	}
}

// Rule 12.9. A rewrite also updates ctime, so check each field independently
// of whether the digest changes.
func TestResultInventoryRecord(t *testing.T) {
	path := testFile(t, filepath.Join(t.TempDir(), "file"), "contents", 0600)
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	s := st.Sys().(*syscall.Stat_t)
	want := sha256.New()
	want.Write([]byte(path + "\x00"))
	for _, v := range []uint64{uint64(s.Dev), s.Ino, uint64(st.Size()), uint64(st.ModTime().UnixNano()), uint64(changed(st))} {
		if err := binary.Write(want, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	got := sha256.New()
	if !toolchain(got, toolchainRoots{files: []string{path}}, func(uint32) bool { return true }, time.Now().Add(time.Hour)) || !bytes.Equal(got.Sum(nil), want.Sum(nil)) {
		t.Fatal("inventory must record path, device, inode, size, mtime and ctime")
	}
}

// Rule 12.9. The shim can use SDK files outside the selected developer
// directory. Exercise both installations without depending on host versions.
func TestResultAppleSDKInventory(t *testing.T) {
	dir := t.TempDir()
	xcode, clt := filepath.Join(dir, "Xcode", "SDKs"), filepath.Join(dir, "CLT", "SDKs")
	sdkFiles := []string{"usr/include/stdio.h", "usr/lib/system/libc.tbd",
		"usr/lib/libSystem.tbd", "usr/lib/libm.tbd", "SDKSettings.json", "SDKSettings.plist"}
	makeSDK := func(dir, name string) string {
		sdk := filepath.Join(dir, name)
		for _, path := range sdkFiles {
			file := filepath.Join(sdk, path)
			makeResultsTestDir(t, filepath.Dir(file))
			testFile(t, file, path, 0600)
		}
		return sdk
	}
	digest := func(want bool) []byte {
		t.Helper()
		var roots toolchainRoots
		h := sha256.New()
		ok := roots.addShimSDKs(xcode, clt) &&
			toolchain(h, roots, func(uid uint32) bool { return uid == uint32(os.Geteuid()) }, time.Now().Add(time.Hour))
		if ok != want {
			t.Fatalf("SDK inventory usable = %v, want %v", ok, want)
		}
		return h.Sum(nil)
	}
	digest(false)
	xcodeSDK := makeSDK(xcode, "MacOSX.sdk")
	xcodeOnly := digest(true)
	cltSDK := makeSDK(clt, "MacOSX27.2.sdk")
	linkResultsTestPath(t, "MacOSX27.2.sdk", filepath.Join(clt, "MacOSX.sdk"))
	linkResultsTestPath(t, "MacOSX.sdk", filepath.Join(clt, "MacOSX27.sdk"))
	both := digest(true)
	if bytes.Equal(xcodeOnly, both) || !bytes.Equal(both, digest(true)) {
		t.Fatal("adding the CLT SDK must change the stable inventory")
	}
	for _, path := range sdkFiles {
		testFile(t, filepath.Join(cltSDK, path), "updated", 0600)
		updated := digest(true)
		if bytes.Equal(both, updated) {
			t.Fatalf("CLT SDK change not tracked for %s", path)
		}
		both = updated
	}
	// The shim can choose an SDK of any name.
	other := filepath.Join(makeSDK(clt, "Aoo.sdk"), "usr/include/stdio.h")
	both = digest(true)
	testFile(t, other, "updated", 0600)
	if bytes.Equal(both, digest(true)) {
		t.Fatal("a change in an SDK with another name must change the inventory")
	}
	newSDK := makeSDK(clt, "MacOSX27.3.sdk")
	beforeRetarget := digest(true)
	alias := filepath.Join(clt, "MacOSX.sdk")
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	linkResultsTestPath(t, filepath.Base(newSDK), alias)
	if bytes.Equal(beforeRetarget, digest(true)) {
		t.Fatal("retargeting the default SDK must change the inventory")
	}
	local := filepath.Join(cltSDK, "usr/local/include")
	makeResultsTestDir(t, local)
	digest(false)
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	both = digest(true)
	if err := os.RemoveAll(filepath.Dir(xcode)); err != nil {
		t.Fatal(err)
	}
	cltOnly := digest(true)
	if bytes.Equal(both, cltOnly) {
		t.Fatal("removing the Xcode SDK must change the inventory")
	}
	if err := os.RemoveAll(newSDK); err != nil {
		t.Fatal(err)
	}
	digest(false) // The current default points at a missing SDK.
	if err := os.RemoveAll(filepath.Dir(clt)); err != nil {
		t.Fatal(err)
	}
	makeResultsTestDir(t, xcodeSDK)
	digest(false) // An incomplete SDK cannot establish a usable inventory.
}

// Rule 12.9. The shim's two links are watched, and must agree.
func TestResultAppleSelectors(t *testing.T) {
	if _, ok := appleRoots("/usr/bin/clang"); runtime.GOOS != "darwin" || !ok {
		t.Skip("needs the Apple tools")
	}
	real, dir := xcodeSelectors, t.TempDir()
	t.Cleanup(func() { xcodeSelectors = real })
	target, err := os.Readlink(real[0])
	if err != nil {
		target, err = os.Readlink(real[1])
	}
	if err != nil {
		t.Fatal(err)
	}
	first, second := filepath.Join(dir, "first"), filepath.Join(dir, "second")
	xcodeSelectors = []string{first, second}
	if _, ok := appleRoots("/usr/bin/clang"); ok {
		t.Error("tools without a selection must not be used")
	}
	linkResultsTestPath(t, target, second)
	roots, ok := appleRoots("/usr/bin/clang")
	if !ok || !slices.Contains(roots.absent, first) || !slices.Contains(roots.files, second) {
		t.Errorf("one link: usable %v, absent %q", ok, roots.absent)
	}
	linkResultsTestPath(t, "/elsewhere", first)
	if _, ok := appleRoots("/usr/bin/clang"); ok {
		t.Error("links that differ must not be used")
	}
}

// Rule 12.9. Compare the shim's roots with the driver's actual search lists.
func TestResultAppleRoots(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Apple driver")
	}
	const cc = "/usr/bin/clang"
	roots, ok := appleRoots(cc)
	if !ok {
		t.Fatal("missing Apple roots")
	}
	db := os.Getenv("xcrun_db")
	if db == "" {
		temp, err := exec.Command("/usr/bin/getconf", "DARWIN_USER_TEMP_DIR").Output()
		if err != nil {
			t.Fatal(err)
		}
		db = filepath.Join(strings.TrimSpace(string(temp)), "xcrun_db")
	}
	for _, dir := range []string{"/Applications/Xcode.app/Contents/Developer/Platforms/MacOSX.platform/Developer/SDKs",
		"/Library/Developer/CommandLineTools/SDKs"} {
		if !slices.Contains(roots.files, dir) && !slices.Contains(roots.absent, dir) {
			t.Errorf("SDKs of %s not watched", dir)
		}
	}
	if roots.database != db {
		t.Errorf("shim database %q, want %q", roots.database, db)
	}
	cmd := exec.Command(cc, "-v", "-Wl,-v", "-x", "c", "-", "-o", filepath.Join(t.TempDir(), "program"))
	cmd.Stdin = strings.NewReader("int main(void) { return 0; }\n")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, section := range [][2]string{{"#include <...> search starts here:", "End of search list."}, {"Library search paths:", "Framework search paths:"}} {
		_, tail, ok := strings.Cut(string(out), section[0])
		list, _, found := strings.Cut(tail, section[1])
		if !ok || !found || strings.TrimSpace(list) == "" {
			t.Fatalf("missing %s in %s", section[0], out)
		}
		for line := range strings.SplitSeq(strings.TrimSpace(list), "\n") {
			path := strings.TrimSuffix(strings.TrimSpace(line), " (framework directory)")
			if !slices.Contains(roots.files, path) && !slices.ContainsFunc(roots.trees, func(tree string) bool { return path == tree || strings.HasPrefix(path, tree+"/") }) {
				t.Errorf("uncovered directory %s", path)
			}
			if sdk, _, ok := strings.Cut(path, "/MacOSX.sdk/"); ok && !slices.Contains(roots.files, sdk) {
				t.Errorf("missing SDKs directory %s", sdk)
			}
		}
	}
}
