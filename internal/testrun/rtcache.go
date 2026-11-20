package testrun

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

// The runtime is the larger half of every test binary and the same
// text for all of them: a run over the standard library compiled it
// once per package, eighty times, which on Windows, where starting a
// compiler is slow, was most of seven minutes. It is compiled once per
// compiler, flags and runtime text, into the user's cache directory,
// and linked from there.

var (
	runtimeMu   sync.Mutex
	runtimeObjs = map[string]string{}
)

// runtimeCacheDir is where compiled runtimes are kept: under
// $ALJUNA_CACHE when that is set, as the driver's are, else under the
// user's cache directory; "" when neither can be had.
func runtimeCacheDir() string {
	dir := os.Getenv("ALJUNA_CACHE")
	if dir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(base, "aljuna")
	}
	dir = filepath.Join(dir, "rt-test")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	return dir
}

// runtimeObject returns the runtime compiled by cc with flags, from
// the sources in srcDir (aj.h and aj.c, whose texts are h and rt), or
// "" when it cannot be cached here: the caller then compiles aj.c with
// the rest, as it always did. A compiler that fails is not an error
// here either: compiling the source with the rest shows its words.
func runtimeObject(cc string, flags []string, srcDir, h, rt string) string {
	sum := sha256.Sum256([]byte(cc + "\x00" + strings.Join(flags, " ") + "\x00" + h + "\x00" + rt))
	key := hex.EncodeToString(sum[:16])
	runtimeMu.Lock()
	defer runtimeMu.Unlock()
	if obj, ok := runtimeObjs[key]; ok {
		return obj
	}
	obj := ""
	defer func() { runtimeObjs[key] = obj }()
	dir := runtimeCacheDir()
	if dir == "" {
		return ""
	}
	cached := filepath.Join(dir, key+".o")
	if st, err := os.Stat(cached); err == nil && st.Size() > 0 {
		obj = cached
		return obj
	}
	// Renamed into place, so that another process never links half of
	// one.
	tmp := fmt.Sprintf("%s.%d.o", cached, os.Getpid())
	args := append(append([]string{}, flags...), "-c", "-I", srcDir, "-o", tmp, filepath.Join(srcDir, "aj.c"))
	if err := exec.Command(cc, args...).Run(); err != nil {
		os.Remove(tmp)
		return ""
	}
	if err := os.Rename(tmp, cached); err != nil {
		os.Remove(tmp)
		return ""
	}
	obj = cached
	return obj
}
