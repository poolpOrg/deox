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
	ccIdentMu sync.Mutex
	ccIdents  = map[string]string{}
)

// CCIdentity names which compiler cc is, for a cache of what it
// compiled: the file the name resolves to on PATH, its links followed,
// with that file's size and modification time. A name alone is not
// enough: `cc` is gcc on one machine and clang on another, or on the
// same machine once PATH or an alternative changes, and an upgrade
// replaces the file under the same path; an object one compiled is not
// the other's. The file is read by a stat, not by running the compiler
// (`cc --version` costs clang about 20 ms, which every build and every
// cached script would pay). Asked once per name in a process; a
// compiler that cannot be found gives its name alone.
func CCIdentity(cc string) string {
	ccIdentMu.Lock()
	defer ccIdentMu.Unlock()
	if id, ok := ccIdents[cc]; ok {
		return id
	}
	id := cc
	if path, err := exec.LookPath(cc); err == nil {
		if real, err := filepath.EvalSymlinks(path); err == nil {
			path = real
		}
		id = path
		if abs, err := filepath.Abs(path); err == nil {
			id = abs
		}
		if st, err := os.Stat(path); err == nil {
			id += fmt.Sprintf("\x00%d\x00%d", st.Size(), st.ModTime().UnixNano())
		}
	}
	ccIdents[cc] = id
	return id
}

// ForgetCCIdentities drops what CCIdentity has found, as a new process
// starts without it: for a test that changes PATH between two keys.
func ForgetCCIdentities() {
	ccIdentMu.Lock()
	clear(ccIdents)
	ccIdentMu.Unlock()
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
