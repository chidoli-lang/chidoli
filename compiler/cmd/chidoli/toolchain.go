package main

import (
	"hash"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The native Apple driver uses its integrated assembler and sibling ld.
// Cover the search trees, including directories, so a previously missing
// header or library appearing earlier in the search invalidates the key.
func appleToolchain(h hash.Hash, cc string, cutoff time.Time) bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	version, err := os.ReadFile("/System/Library/CoreServices/SystemVersion.plist")
	if err != nil {
		return false
	}
	h.Write(version)
	roots, ok := appleRoots(cc)
	return ok && toolchain(h, roots, rootOwner, cutoff)
}

// The links that hold the selected developer directory, in the shim's order.
var xcodeSelectors = []string{"/var/select/developer_dir", "/var/db/xcode_select_link"}

func appleRoots(cc string) (toolchainRoots, bool) {
	const xcode = "/Applications/Xcode.app/Contents/Developer"
	const clt = "/Library/Developer/CommandLineTools"
	dev := xcode
	var tools []string
	var absent []string
	if cc == "/usr/bin/clang" {
		// The shim reads the first link that exists. Both must name one place.
		selected := ""
		for _, link := range xcodeSelectors {
			target, err := os.Readlink(link)
			if os.IsNotExist(err) {
				absent = append(absent, link)
				continue
			}
			if err != nil || selected != "" && target != selected {
				return toolchainRoots{}, false
			}
			selected = target
			tools = append(tools, link)
		}
		if selected != xcode && selected != clt {
			return toolchainRoots{}, false
		}
		dev = selected
		tools = append(tools, "/usr/bin/xcrun", "/usr/bin/xcode-select", "/usr/bin/xcodebuild")
		if dev == xcode {
			tools = append(tools, dev+"/usr/bin/xcodebuild")
		}
	} else if cc == clt+"/usr/bin/clang" {
		dev = clt
	}
	usr, sdk := dev+"/usr", dev+"/SDKs/MacOSX.sdk"
	xcodeSDKs := xcode + "/Platforms/MacOSX.platform/Developer/SDKs"
	cltSDKs := clt + "/SDKs"
	if dev == xcode {
		usr = dev + "/Toolchains/XcodeDefault.xctoolchain/usr"
		sdk = xcodeSDKs + "/MacOSX.sdk"
	}
	if cc != "/usr/bin/clang" && cc != usr+"/bin/clang" {
		return toolchainRoots{}, false
	}
	if root := os.Getenv("SDKROOT"); root != sdk && (root != "" || cc != "/usr/bin/clang") {
		return toolchainRoots{}, false
	}
	for _, e := range os.Environ() {
		name, _, _ := strings.Cut(e, "=")
		for _, prefix := range []string{
			"DYLD_", "LD_", "CCC_", "CLANG_", "LLVM_", "XCRUN_", "DEVELOPER_DIR", "TOOLCHAINS",
			"CPATH", "C_INCLUDE_PATH", "LIBRARY_PATH", "COMPILER_PATH", "GCC_EXEC_PREFIX",
			"MACOSX_DEPLOYMENT_TARGET", "DEPENDENCIES_OUTPUT", "RC_", "SDK_VARIANT", "XDG_CONFIG_HOME",
		} {
			if strings.HasPrefix(name, prefix) {
				return toolchainRoots{}, false
			}
		}
	}
	tools = append(tools, cc, "/System/Library/CoreServices/SystemVersion.plist", "/System/Library/Kernels/kernel",
		"/usr/lib/dyld", usr+"/bin", usr+"/bin/clang", usr+"/bin/ld", usr+"/lib")
	libs, err := filepath.Glob(usr + "/lib/*.dylib")
	if err != nil || len(libs) == 0 {
		return toolchainRoots{}, false
	}
	roots := toolchainRoots{
		files: append(tools, libs...),
		trees: []string{usr + "/lib/clang", usr + "/include"},
		absent: append(absent,
			"/usr/local/include", "/usr/local/lib",
			os.Getenv("HOME")+"/.config/clang", "/etc/clang", usr+"/etc/clang", usr+"/bin/clang.cfg",
		),
	}
	if cc == "/usr/bin/clang" {
		if !roots.addShimSDKs(xcodeSDKs, cltSDKs) {
			return toolchainRoots{}, false
		}
		db := os.Getenv("xcrun_db")
		if db == "" {
			temp, err := exec.Command("/usr/bin/getconf", "DARWIN_USER_TEMP_DIR").Output()
			if err != nil {
				return toolchainRoots{}, false
			}
			db = filepath.Join(strings.TrimSuffix(string(temp), "\n"), "xcrun_db")
		}
		if !filepath.IsAbs(db) {
			return toolchainRoots{}, false
		}
		roots.database = db
	} else {
		roots.files = append(roots.files, filepath.Dir(sdk))
		if !roots.addSDK(sdk, true) {
			return toolchainRoots{}, false
		}
	}
	return roots, true
}

type toolchainRoots struct {
	files, trees, absent []string
	database             string
}

// Shims can use an SDK from either installation independently of the
// selected toolchain. Keep the SDK directories in the inventory so changes
// to the candidates or their aliases invalidate the result.
func (r *toolchainRoots) addShimSDKs(dirs ...string) bool {
	seen := make(map[string]bool)
	for _, dir := range dirs {
		if _, err := os.Lstat(dir); os.IsNotExist(err) {
			r.absent = append(r.absent, dir)
			continue
		} else if err != nil {
			return false
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return false
		}
		r.files = append(r.files, dir)
		for _, entry := range entries {
			name := entry.Name()
			// The shim goes by what an SDK says of itself, not by its name.
			if !strings.HasSuffix(name, ".sdk") {
				continue
			}
			sdk := filepath.Join(dir, name)
			target, err := filepath.EvalSymlinks(sdk)
			if err != nil || !r.addSDK(sdk, !seen[target]) {
				return false
			}
			seen[target] = true
		}
	}
	return len(seen) != 0
}

func (r *toolchainRoots) addSDK(sdk string, walk bool) bool {
	r.files = append(r.files, sdk, sdk+"/SDKSettings.json", sdk+"/usr/lib",
		sdk+"/usr/lib/libSystem.tbd", sdk+"/usr/lib/libm.tbd")
	for _, suffix := range []string{"/SDKSettings.plist", "/System/Library/Frameworks",
		"/System/Library/SubFrameworks", "/Library/Frameworks", "/usr/lib/swift"} {
		path := sdk + suffix
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			r.absent = append(r.absent, path)
		} else if err != nil {
			return false
		} else {
			r.files = append(r.files, path)
		}
	}
	for _, suffix := range []string{"/usr/include", "/usr/lib/system"} {
		path := sdk + suffix
		if walk {
			if st, err := os.Lstat(path); err != nil || !st.IsDir() {
				return false
			}
			r.trees = append(r.trees, path)
		} else {
			r.files = append(r.files, path)
		}
	}
	r.absent = append(r.absent, sdk+"/usr/local/include", sdk+"/usr/local/lib",
		sdk+"/usr/lib/libSystem.dylib", sdk+"/usr/lib/libm.dylib")
	return true
}

func rootOwner(uid uint32) bool { return uid == 0 }

func toolchain(h hash.Hash, roots toolchainRoots, owner func(uint32) bool, cutoff time.Time) bool {
	for _, path := range roots.absent {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			return false
		}
	}
	var buf []byte
	stamp := func(path string, st fs.FileInfo) bool {
		s := st.Sys().(*syscall.Stat_t)
		ctime := changed(st)
		if path == roots.database {
			if !st.Mode().IsRegular() || !private(st) {
				return false
			}
		} else if !owner(s.Uid) {
			return false
		}
		if st.ModTime().After(cutoff) || time.Unix(0, ctime).After(cutoff) {
			return false
		}
		buf = fileStamp(buf, path, st, ctime)
		h.Write(buf)
		return true
	}
	if roots.database != "" {
		st, err := os.Lstat(roots.database)
		if err != nil || !stamp(roots.database, st) {
			return false
		}
	}
	for _, path := range roots.files {
		st, err := os.Lstat(path)
		if err != nil || !stamp(path, st) {
			return false
		}
		if st.Mode()&os.ModeSymlink != 0 {
			target, err := os.Stat(path)
			if err != nil || !stamp(path, target) {
				return false
			}
		}
	}
	// Read independent file metadata concurrently, then hash in walk order.
	type entry struct {
		path string
		d    fs.DirEntry
		info fs.FileInfo
	}
	var entries []entry
	for _, root := range roots.trees {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err == nil {
				entries = append(entries, entry{path: path, d: d})
			}
			return err
		})
		if err != nil {
			return false
		}
	}
	const workers = 4
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() {
			for j := i; j < len(entries); j += workers {
				if st, err := entries[j].d.Info(); err == nil {
					entries[j].info = st
				}
			}
		})
	}
	wg.Wait()
	for _, e := range entries {
		if e.info == nil || !stamp(e.path, e.info) {
			return false
		}
		if e.d.Type()&os.ModeSymlink != 0 {
			target, err := os.Stat(e.path)
			if err != nil || !stamp(e.path, target) {
				return false
			}
		}
	}
	return true
}
