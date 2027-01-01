package target

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
)

var (
	ccPathMu sync.Mutex
	ccPaths  = map[string]string{}
)

// shimDir is where macOS keeps its developer tools' shims: /usr/bin's
// cc, clang and gcc are not compilers but small programs that run
// xcrun, which runs the clang of the Xcode that xcode-select,
// $DEVELOPER_DIR or $TOOLCHAINS chose (#2205). "" where there are none.
var shimDir = func() string {
	if runtime.GOOS == "darwin" {
		return "/usr/bin"
	}
	return ""
}()

// shimTools are the names of the shims in shimDir that run a compiler.
var shimTools = map[string]bool{"cc": true, "c++": true, "clang": true, "clang++": true, "gcc": true, "g++": true}

var (
	shimMu sync.Mutex
	// What each shim runs, by the shim, the tool and the variables that
	// choose an Xcode: the path xcrun --find gave, "" when it gave none.
	shimFound = map[string]string{}
)

// CCIdentity names which compiler cc is, for a cache of what it
// compiled: the file the name resolves to on PATH, its links followed,
// with that file's size and modification time. A name alone is not
// enough: `cc` is gcc on one machine and clang on another, or on the
// same machine once PATH or an alternative changes, and an upgrade
// replaces the file under the same path; an object one compiled is not
// the other's. The file is read by a stat, not by running the compiler
// (`cc --version` costs clang about 20 ms, which every build and every
// cached script would pay). Only the search of PATH is remembered, once
// per name in a process; the links are followed and the file is read
// on each call, a few microseconds, so that a compiler switched or
// replaced while a process runs (a long REPL session) is seen. A
// compiler that cannot be found gives its name alone.
//
// A shim of macOS, xcrun or a compiler of shimDir, is the same file
// whichever clang it runs: its identity adds that clang's, as above,
// which xcrun --find names (shimRuns). That is one process the first
// time for each shim and choice of Xcode, kept in the cache directory:
// a warm process reads the answer there and runs none, and a compiler
// that is no shim runs none (#2205).
//
// The SDK, which holds the system's headers and libraries, is chosen
// apart from the compiler: by $SDKROOT, which clang reads, and for a
// shim by the SDKs of the Xcode it runs from, the one xcrun picks for
// it (--sdk NAME, or the macOS SDK). An Xcode or SDK update changes
// them under the same compiler; so the identity adds each such SDK's
// path, its version and when its settings were written (sdkIdentity),
// read with no process (#2426).
func CCIdentity(cc string) string {
	ccPathMu.Lock()
	path, ok := ccPaths[cc]
	if !ok {
		if p, err := exec.LookPath(cc); err == nil {
			if abs, err := filepath.Abs(p); err == nil {
				p = abs
			}
			path = p
		}
		ccPaths[cc] = path
	}
	ccPathMu.Unlock()
	if path == "" {
		return cc
	}
	id := fileIdentity(path)
	xcrun, tool := shimOf(path)
	if xcrun == "" {
		// A link to a shim from elsewhere (a /usr/local/bin/cc to
		// /usr/bin/clang) is that shim.
		if real, err := filepath.EvalSymlinks(path); err == nil && real != path {
			xcrun, tool = shimOf(real)
		}
	}
	if root := os.Getenv("SDKROOT"); root != "" {
		id += "\x00SDKROOT " + sdkIdentity(root)
	}
	if xcrun != "" {
		behind := shimRuns(xcrun, tool)
		if behind == "" {
			// xcrun found none: the compile that follows fails with its
			// words, and nothing is kept under a clang it did not name.
			return id + "\x00xcrun: no " + tool
		}
		id += "\x00" + fileIdentity(behind)
	}
	if xcrun != "" || appleHost {
		for _, sdk := range xcodeSDKs() {
			id += "\x00SDK " + realSDKIdentity(sdk)
		}
	}
	return id
}

// appleHost says that compilers here may take an SDK of their own
// choosing: on macOS a clang that is no shim, Homebrew's, is built with
// the Command Line Tools' SDK as its default sysroot, which their update
// replaces under the same compiler file. There every compiler's identity
// holds the SDKs a shim's does, and the Command Line Tools' too, read
// as for a shim, with no process (asm's review of #2458).
var appleHost = runtime.GOOS == "darwin"

// sdkIdentity is the SDK at dir, its links followed (MacOSX.sdk names
// MacOSX15.2.sdk), with the version its SDKSettings.json gives and when
// that file was last written: an SDK replaced in place, by an update of
// the Command Line Tools, writes it again.
func sdkIdentity(dir string) string {
	id := dir
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		id = real
	}
	return realSDKIdentity(id)
}

// realSDKIdentity is sdkIdentity of an SDK whose path has no links
// left: xcodeSDKs gives them so.
func realSDKIdentity(id string) string {
	settings := filepath.Join(id, "SDKSettings.json")
	st, err := os.Stat(settings)
	if err != nil {
		settings = filepath.Join(id, "SDKSettings.plist")
		st, err = os.Stat(settings)
	}
	if err != nil {
		return id + " (no settings)"
	}
	// The version is read again only when the settings' size, time or
	// change time (which a write sets, and no one sets back) moved since
	// the process last read them: a stat a call, where a read of a macOS
	// SDK's settings, tens of KB, for each of an Xcode's ten or so SDKs,
	// came to every key (syntax's review of #2458).
	stamp := fmt.Sprintf("%d %d", st.Size(), st.ModTime().UnixNano())
	if c, ok := changeTime(st); ok {
		stamp += fmt.Sprintf(" %d", c.UnixNano())
	}
	sdkMu.Lock()
	seen, ok := sdkSeen[settings]
	sdkMu.Unlock()
	if !ok || seen.stamp != stamp {
		seen = sdkRead{stamp: stamp, version: "?"}
		if b, err := os.ReadFile(settings); err == nil {
			if m := sdkVersion.FindSubmatch(b); m != nil {
				seen.version = string(m[1]) + string(m[2])
			}
		}
		sdkMu.Lock()
		sdkSeen[settings] = seen
		sdkMu.Unlock()
	}
	return fmt.Sprintf("%s %s %d", id, seen.version, st.ModTime().UnixNano())
}

// sdkSeen is what sdkIdentity read of each SDK's settings, by the file,
// with the size and time it read them at.
var (
	sdkMu   sync.Mutex
	sdkSeen = map[string]sdkRead{}
)

type sdkRead struct{ stamp, version string }

// sdkVersion finds the SDK's version in SDKSettings.json, or in the
// plist where there is no JSON.
var sdkVersion = regexp.MustCompile(`"Version"\s*:\s*"([^"]+)"|<key>Version</key>\s*<string>([^<]+)</string>`)

// developerDir is the Xcode a shim runs from, as xcrun finds it:
// $DEVELOPER_DIR, else what xcode-select's link names, else the first of
// the defaults that is there; the developer directory within an
// Xcode.app. "" where there is none.
func developerDir() string {
	d := os.Getenv("DEVELOPER_DIR")
	if d == "" && xcodeSelectLink != "" {
		d, _ = os.Readlink(xcodeSelectLink)
	}
	if d == "" {
		for _, x := range xcodeDefaults {
			if x != "" && exists(x) {
				d = x
				break
			}
		}
	}
	if d == "" {
		return ""
	}
	if inner := filepath.Join(d, "Contents", "Developer"); exists(inner) {
		return inner
	}
	return d
}

// xcodeSDKs are the SDKs of the developer directory a shim runs from,
// each platform's in an Xcode and the Command Line Tools' own, and on
// an Apple host the Command Line Tools' wherever they are not that
// directory, the default sysroot of a clang that is no shim: each once
// by its real path, sorted. Every one is in the key, whichever a build
// uses: the key is the compiler's, and the --sdk a compile passes is in
// its flags.
func xcodeSDKs() []string {
	var devs []string
	if dev := developerDir(); dev != "" {
		devs = append(devs, dev)
	}
	if appleHost && commandLineTools != "" {
		devs = append(devs, commandLineTools)
	}
	if len(devs) == 0 {
		return nil
	}
	key := strings.Join(devs, "\x00")
	// The list as this process found it last, while none of the
	// directories it was read from has another time: an SDK or a
	// platform installed, removed, or its link moved, changes its
	// directory's. A stat each, where the globs and links resolved came
	// to some 200 µs a key with an Xcode's ten SDKs (syntax's review of
	// #2458); an SDK updated in place is seen by its settings
	// (realSDKIdentity).
	sdkMu.Lock()
	list, ok := sdkLists[key]
	sdkMu.Unlock()
	if ok && dirsStamp(list.dirs) == list.stamp {
		return list.sdks
	}
	// Each directory's time is taken before it is read: an SDK put
	// there between the two costs a read again, never a list without
	// it (syntax's review).
	var dirs, found []string
	var stamp strings.Builder
	read := func(dir, pattern string) []string {
		dirs = append(dirs, dir)
		stamp.WriteString(dirsStamp([]string{dir}))
		m, _ := filepath.Glob(filepath.Join(dir, pattern))
		return m
	}
	for _, dev := range devs {
		for _, p := range read(filepath.Join(dev, "Platforms"), "*.platform") {
			found = append(found, read(filepath.Join(p, "Developer", "SDKs"), "*.sdk")...)
		}
		found = append(found, read(filepath.Join(dev, "SDKs"), "*.sdk")...)
	}
	seen := map[string]bool{}
	var out []string
	for _, d := range found {
		real := d
		if r, err := filepath.EvalSymlinks(d); err == nil {
			real = r
		}
		if !seen[real] {
			seen[real] = true
			out = append(out, real)
		}
	}
	sort.Strings(out)
	sdkMu.Lock()
	sdkLists[key] = sdkList{dirs: dirs, stamp: stamp.String(), sdks: out}
	sdkMu.Unlock()
	return out
}

// sdkLists is what xcodeSDKs found, by the developer directories it
// looked in: the directories it read and their times then, and the SDKs.
var sdkLists = map[string]sdkList{}

type sdkList struct {
	dirs  []string
	stamp string
	sdks  []string
}

// dirsStamp is the time of each of dirs, "-" for one that is not there.
func dirsStamp(dirs []string) string {
	var b strings.Builder
	for _, d := range dirs {
		if st, err := os.Stat(d); err == nil {
			fmt.Fprintf(&b, "%d ", st.ModTime().UnixNano())
		} else {
			b.WriteString("- ")
		}
	}
	return b.String()
}

// fileIdentity is the file at path, its links followed, with its size
// and modification time.
func fileIdentity(path string) string {
	id := path
	if real, err := filepath.EvalSymlinks(path); err == nil {
		id = real
	}
	if st, err := os.Stat(id); err == nil {
		id += fmt.Sprintf("\x00%d\x00%d", st.Size(), st.ModTime().UnixNano())
	}
	return id
}

// shimOf says whether the compiler at path is a shim of macOS, and if
// so the xcrun to ask and the tool it runs: xcrun itself, which deox
// runs as `xcrun --sdk SDK clang` (the xcode toolchain), or a compiler
// of shimDir, which runs the xcrun beside it. "" for any other: by its
// name and directory, with no process and no read of the file. For
// xcrun the question is `xcrun --find clang`, without the --sdk the
// compile passes: clang comes from the toolchain, not the SDK, in the
// Xcodes of today; the SDK's name is in the key through the flags, and
// its path and version through xcodeSDKs. Were a platform to carry a
// clang of its own again, the twin would be `xcrun --sdk SDK --find
// clang`.
func shimOf(path string) (xcrun, tool string) {
	base := filepath.Base(path)
	if base == "xcrun" {
		return path, "clang"
	}
	if shimDir != "" && shimTools[base] && filepath.Dir(path) == shimDir {
		return filepath.Join(shimDir, "xcrun"), base
	}
	return "", ""
}

// xcodeSelectLink is the link `xcode-select -s` sets, which names the
// Xcode xcrun runs from when $DEVELOPER_DIR does not; "" where there is
// none. xcodeDefaults are the Xcodes xcrun falls back to without either.
var (
	xcodeSelectLink = darwinOnly("/var/db/xcode_select_link")
	xcodeDefaults   = []string{darwinOnly("/Applications/Xcode.app"), commandLineTools}
	// commandLineTools is where the Command Line Tools are installed.
	commandLineTools = darwinOnly("/Library/Developer/CommandLineTools")
)

func darwinOnly(path string) string {
	if runtime.GOOS == "darwin" {
		return path
	}
	return ""
}

// xcodeChoice is what chooses the Xcode a shim runs from, read with no
// process: $DEVELOPER_DIR and $TOOLCHAINS, the target of xcode-select's
// link, and whether each default Xcode is there and when it was last
// replaced.
func xcodeChoice() string {
	c := os.Getenv("DEVELOPER_DIR") + "\x00" + os.Getenv("TOOLCHAINS")
	if xcodeSelectLink != "" {
		to, err := os.Readlink(xcodeSelectLink)
		if err != nil {
			to = "(no link)"
		}
		c += "\x00" + to
	}
	for _, d := range xcodeDefaults {
		if d == "" {
			continue
		}
		if st, err := os.Stat(d); err == nil {
			c += fmt.Sprintf("\x00%s %d", d, st.ModTime().UnixNano())
		} else {
			c += "\x00" + d + " (none)"
		}
	}
	return c
}

// CacheReadOnly, when set, keeps every answer this package would save
// in the cache directory in memory alone: `deox cache why` reads the
// cache and writes nothing to it (#2506).
var CacheReadOnly bool

// shimRuns is the path of the tool xcrun runs, `xcrun --find tool`. The
// answer is kept in memory and in the cache directory, by the shim's
// file, the tool and xcodeChoice: a process that finds it there, its
// clang still where it says, runs no xcrun. What else could make xcrun
// answer otherwise is not in the key: such a change keeps the old
// clang's identity while that clang is there, as every key did before
// #2205; removing the cache's shim directory (deox clean) asks again.
func shimRuns(xcrun, tool string) string {
	key := fileIdentity(xcrun) + "\x00" + tool + "\x00" + xcodeChoice()
	shimMu.Lock()
	defer shimMu.Unlock()
	if p, ok := shimFound[key]; ok && (p == "" || exists(p)) {
		return p
	}
	file := shimCacheFile(key)
	if file != "" {
		if b, err := os.ReadFile(file); err == nil {
			if p := strings.TrimSpace(string(b)); p != "" && exists(p) {
				shimFound[key] = p
				return p
			}
		}
	}
	p := ""
	if out, err := exec.Command(xcrun, "--find", tool).Output(); err == nil {
		p = strings.TrimSpace(string(out))
	}
	shimFound[key] = p
	// Not kept when xcrun found nothing: an Xcode installed later answers.
	// Renamed over what is there, not placed by PlaceCached: a saved path
	// that no longer exists is found again and rewritten here.
	if p != "" && file != "" && !CacheReadOnly {
		tmp := fmt.Sprintf("%s.%d", file, os.Getpid())
		if os.WriteFile(tmp, []byte(p+"\n"), 0o644) == nil {
			if os.Rename(tmp, file) != nil {
				os.Remove(tmp)
			}
		}
	}
	return p
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// shimCacheFile is where shimRuns keeps the answer for key: shim in
// deox's cache directory (OwnCacheDir), which `deox clean` empties; ""
// when there is none of the user's own, or it cannot be made: which
// compiler runs is not read from the shared temporary directory.
func shimCacheFile(key string) string {
	own := OwnCacheDir()
	if own == "" {
		return ""
	}
	dir := filepath.Join(own, "shim")
	if CacheReadOnly {
		// Read where it is, made nowhere.
		sum := sha256.Sum256([]byte(key))
		return filepath.Join(dir, hex.EncodeToString(sum[:16]))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(dir, hex.EncodeToString(sum[:16]))
}

// ForgetCCIdentities drops the paths CCIdentity has found on PATH, and
// what each shim was found to run, as a new process starts without
// them: for a test that changes PATH, or what a shim runs, between two
// keys.
func ForgetCCIdentities() {
	ccPathMu.Lock()
	clear(ccPaths)
	ccPathMu.Unlock()
	shimMu.Lock()
	clear(shimFound)
	shimMu.Unlock()
	sdkMu.Lock()
	clear(sdkSeen)
	clear(sdkLists)
	sdkMu.Unlock()
}

// RuntimeObjectKey is the key of the runtime compiled by cc with flags
// from the sources h and rt (deox.h and deox.c), under which the test
// runner keeps it in the cache (internal/testrun) and internal/cgen's
// tests find it there: which compiler cc is (CCIdentity), the flags and
// the sources.
func RuntimeObjectKey(cc string, flags []string, h, rt string) string {
	sum := sha256.Sum256([]byte(CCIdentity(cc) + "\x00" + strings.Join(flags, " ") + "\x00" + h + "\x00" + rt))
	return hex.EncodeToString(sum[:16])
}
