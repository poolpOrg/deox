package target

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

var (
	ccPathMu sync.Mutex
	ccPaths  = map[string]string{}
)

// shimDir is where macOS keeps its developer tools' shims (#2205): not
// yet read.
var shimDir = ""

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
	id := path
	if real, err := filepath.EvalSymlinks(path); err == nil {
		id = real
	}
	if st, err := os.Stat(id); err == nil {
		id += fmt.Sprintf("\x00%d\x00%d", st.Size(), st.ModTime().UnixNano())
	}
	return id
}

// ForgetCCIdentities drops the paths CCIdentity has found on PATH, as a
// new process starts without them: for a test that changes PATH
// between two keys.
func ForgetCCIdentities() {
	ccPathMu.Lock()
	clear(ccPaths)
	ccPathMu.Unlock()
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
