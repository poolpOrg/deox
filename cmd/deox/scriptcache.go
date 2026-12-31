package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

// The script cache (docs/startup.md, step 2). A file built on its own
// that imports nothing but the standard library is decided by its
// bytes, the compiler and what the build is told, so `deox run FILE`
// keys its executable by those and, on a hit, runs it without parsing
// anything. A miss builds as before and records the key.

// lastInfo is the program build last checked, for runCommand to see
// what it imports.
var lastInfo *checker.Info

// scriptEnv are the variables a build of this machine reads. PATH is
// among them: it decides which cc, tcc and clang are found; SDKROOT,
// DEVELOPER_DIR and TOOLCHAINS decide, on macOS, which SDK and which
// Xcode's clang a compile takes (#2426, syntax's review of #2458);
// CPATH and C_INCLUDE_PATH add directories the compiler searches
// (#2426, part 2); DEOX_PROVEN_GUARD keeps the checks of the
// operations the checker proved (cgen.ProvenGuard, #2473).
var scriptEnv = []string{"CC", "DEOX_CFLAGS", "DEOX_CLANG", "DEOX_SYSROOT", "DEOX_TCC", "DEOX_OPENSSL_DIR", "DEOX_STD", "PATH", "CPATH", "C_INCLUDE_PATH", "SDKROOT", "DEVELOPER_DIR", "TOOLCHAINS", "DEOX_PROVEN_GUARD"}

// scriptKey is the key of the file at abs, whose bytes are src, built
// for t in mode by the current backend; "" when it cannot be made.
func scriptKey(abs string, src []byte, t fmt.Stringer, mode string) string {
	self, err := selfHash()
	if err != nil {
		return ""
	}
	h := sha256.New()
	fmt.Fprintf(h, "deox script 1\x00%s\x00%s\x00%s\x00%s\x00with %s\x00", self, t, mode, backend, strings.Join(withNames, ","))
	for _, v := range scriptEnv {
		val := os.Getenv(v)
		if v == "DEOX_CFLAGS" {
			// As the build reads them, each relative path resolved where
			// deox runs (userCFlags): -include rel.h names another file
			// in another directory, and a key of the flags as written
			// handed the second the first one's program (#2420, syntax's
			// review).
			val = strings.Join(userCFlags(), " ")
		}
		fmt.Fprintf(h, "%s=%s\x00", v, val)
	}
	if std := os.Getenv("DEOX_STD"); std != "" {
		th, err := treeHash(std)
		if err != nil {
			return ""
		}
		fmt.Fprintf(h, "std %s\x00", th)
	}
	// The path is in the program: a panic names its file.
	fmt.Fprintf(h, "%s\x00%d\x00", abs, len(src))
	h.Write(src)
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// scriptLookup returns the cached executable recorded under key, ""
// when there is none.
func scriptLookup(key string) string {
	cache := cacheDir()
	data, err := os.ReadFile(filepath.Join(cache, "script", key))
	if err != nil {
		return ""
	}
	name, deps, _ := strings.Cut(string(data), "\n")
	if depKeyed() {
		// Under flags that name files, the record holds what the build
		// read, which must read the same now (#2426): a record without
		// it, or files that changed, are a build again.
		depsLine := ""
		for _, line := range strings.Split(deps, "\n") {
			if strings.HasPrefix(line, "deps ") {
				depsLine = line
			}
		}
		digest, files, ok := strings.Cut(depsLine, "\t")
		if !strings.HasPrefix(digest, "deps ") || !ok {
			return ""
		}
		if !target.NewDepCache(cache, "").Holds(strings.TrimPrefix(digest, "deps "), strings.Split(files, "\t")) {
			return ""
		}
	}
	// The libraries the program was linked from, found again as they
	// are now: an archive replaced, or one put ahead of it, is a build
	// again (#2475). A record without the line is one from before.
	links := ""
	for _, line := range strings.Split(deps, "\n") {
		if rest, ok := strings.CutPrefix(line, "links "); ok {
			links = rest
		}
	}
	if links == "" {
		return ""
	}
	parts := strings.Split(links, "\t")
	if len(parts) != 4 {
		return ""
	}
	split := func(s string) []string {
		if s == "" {
			return nil
		}
		return strings.Split(s, "\x1f")
	}
	if now, complete := target.LinkInputs(split(parts[1]), split(parts[2]), parts[0]); !complete || now != unhex(parts[3]) {
		return ""
	}
	bin := filepath.Join(cache, "bin", filepath.Base(strings.TrimSpace(name)))
	if st, err := os.Stat(bin); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	return bin
}

// unhex is s decoded from hex, "" when it is not hex.
func unhex(s string) string {
	b, err := hex.DecodeString(s)
	if err != nil {
		return ""
	}
	return string(b)
}

// scriptRecord records bin, a file in the cache's bin/, under key when
// info is a program of one file and the standard library.
func scriptRecord(key, bin string, info *checker.Info) {
	cache := cacheDir()
	if key == "" || info == nil || len(info.Embeds) > 0 || filepath.Dir(bin) != filepath.Join(cache, "bin") {
		return
	}
	std, err := filepath.Abs(stdRoot())
	if err != nil {
		return
	}
	for _, p := range info.Packages {
		if p.IsMain {
			continue
		}
		if rel, err := filepath.Rel(std, p.Dir); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return
		}
	}
	rec := filepath.Base(bin) + "\n"
	if depCache != nil {
		// What the build's objects were compiled from, for the next
		// lookup to read again (#2426).
		digest, files := depCache.Used()
		if digest == "" || len(files) == 0 {
			return
		}
		for _, f := range files {
			if strings.ContainsAny(f, "\t\n") {
				return
			}
		}
		rec += "deps " + digest + "\t" + strings.Join(files, "\t") + "\n"
	}
	// What the link read, to be found again (#2475); none when the
	// link was not modelled whole, whose executable is not kept either
	// (gpu's review of #2480).
	if !lastLink.complete {
		return
	}
	for _, f := range append(append([]string{lastLink.goos}, lastLink.args...), lastLink.sys...) {
		if strings.ContainsAny(f, "\t\n\x1f") {
			return
		}
	}
	rec += "links " + lastLink.goos + "\t" + strings.Join(lastLink.args, "\x1f") + "\t" + strings.Join(lastLink.sys, "\x1f") + "\t" + hex.EncodeToString([]byte(lastLink.inputs)) + "\n"
	writeAtomic(filepath.Join(cache, "script", key), []byte(rec))
}

// selfHash is the hash of the deox executable that runs, recorded in
// the cache beside its path, size and time so that it is read once per
// install.
func selfHash() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return "", err
	}
	st, err := os.Stat(exe)
	if err != nil {
		return "", err
	}
	stamp := fmt.Sprintf("%s\x00%d\x00%d", exe, st.Size(), st.ModTime().UnixNano())
	sum := sha256.Sum256([]byte(stamp))
	rec := filepath.Join(cacheDir(), "script", "self-"+hex.EncodeToString(sum[:])[:16])
	if data, err := os.ReadFile(rec); err == nil {
		if s, h, ok := strings.Cut(strings.TrimSpace(string(data)), "\n"); ok && s == strings.ReplaceAll(stamp, "\x00", " ") {
			return h, nil
		}
	}
	f, err := os.Open(exe)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hh := sha256.New()
	if _, err := io.Copy(hh, f); err != nil {
		return "", err
	}
	h := hex.EncodeToString(hh.Sum(nil))
	writeAtomic(rec, []byte(strings.ReplaceAll(stamp, "\x00", " ")+"\n"+h+"\n"))
	return h, nil
}

// treeHash is the hash of every file under root, by path and content.
func treeHash(root string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		fmt.Fprintf(h, "%s\x00%d\x00", filepath.ToSlash(rel), len(data))
		h.Write(data)
		return nil
	})
	return hex.EncodeToString(h.Sum(nil)), err
}

// writeAtomic writes data to name by renaming a whole file into place;
// a failure leaves the cache as it was.
func writeAtomic(name string, data []byte) {
	if os.MkdirAll(filepath.Dir(name), 0o755) != nil {
		return
	}
	tmp := fmt.Sprintf("%s.%d", name, os.Getpid())
	if os.WriteFile(tmp, data, 0o644) != nil || os.Rename(tmp, name) != nil {
		os.Remove(tmp)
	}
}
