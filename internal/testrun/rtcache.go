package testrun

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/poolpOrg/deox/internal/framesplit"
	"github.com/poolpOrg/deox/internal/irharden"
	"github.com/poolpOrg/deox/internal/target"
)

// The runtime is the larger half of every test binary and the same
// text for all of them: a run over the standard library compiled it
// once per package, eighty times, which on Windows, where starting a
// compiler is slow, was most of seven minutes. It is compiled once per
// compiler, flags and runtime text, into the user's cache directory,
// and linked from there.

var (
	runtimeMu   sync.Mutex
	runtimeObjs = map[string]runtimeResult{}
)

// runtimeCacheDir is where compiled runtimes are kept: rt-test in
// deox's cache directory (target.OwnCacheDir), as the driver's are,
// which `deox clean` empties; "" when there is none of the user's own,
// or it cannot be made: an object to link is not looked for in the
// shared temporary directory.
func runtimeCacheDir() string {
	own := target.OwnCacheDir()
	if own == "" {
		return ""
	}
	dir := filepath.Join(own, "rt-test")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	return dir
}

// runtimeObject returns the runtime compiled by cc with flags, from
// the sources in srcDir (deox.h and deox.c, whose texts are h and rt), or
// "" when it cannot be cached here: the caller then compiles deox.c with
// the rest, as it always did. A compiler that fails is not an error
// here either: compiling the source with the rest shows its words.
//
// deps is a run whose $DEOX_CFLAGS name a file or a directory
// (Options.DepKeyed): the object is then keyed by what its compile read
// too (target.DepCache, #2426).
func runtimeObject(cc string, flags []string, srcDir, h, rt string, deps bool, named, dirs []string) string {
	obj, _ := runtimeObjectErr(cc, flags, srcDir, h, rt, deps, named, dirs)
	return obj
}

// runtimeObjectErr is runtimeObject, with what went wrong when it
// returns "": the compiler's first line, for a fast build to say why
// tcc did not compile the runtime. A failure is remembered for the run
// as an object is.
func runtimeObjectErr(cc string, flags []string, srcDir, h, rt string, deps bool, named, dirs []string) (string, error) {
	// By which compiler cc is, not its name alone (target.CCIdentity).
	key := target.RuntimeObjectKey(cc, flags, h, rt)
	runtimeMu.Lock()
	defer runtimeMu.Unlock()
	if r, ok := runtimeObjs[key]; ok {
		return r.obj, r.err
	}
	var r runtimeResult
	defer func() { runtimeObjs[key] = r }()
	dir := runtimeCacheDir()
	if dir == "" {
		r.err = errors.New("the runtime: no cache directory")
		return "", r.err
	}
	cached := filepath.Join(dir, key+".o")
	var dc *target.DepCache
	if deps {
		dc = target.NewDepCache(dir, srcDir, named...).Dirs(dirs...)
		if hit := dc.Object(dir, key, ".o"); hit != "" {
			r.obj = hit
			return r.obj, nil
		}
	} else if st, err := os.Stat(cached); err == nil && st.Size() > 0 {
		r.obj = cached
		return r.obj, nil
	}
	// Put into place whole, so that another process never links half of
	// one, and never over another's (target.PlaceCached).
	tmp := fmt.Sprintf("%s.%d.o", cached, os.Getpid())
	args := append(append([]string{}, flags...), "-c", "-I", srcDir, "-o", tmp, filepath.Join(srcDir, "deox.c"))
	var compile target.Compile
	if dc != nil {
		args = append(args, target.DepFlags(tmp+".d")...)
		compile = dc.Begin()
	}
	if msg, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		os.Remove(tmp)
		os.Remove(tmp + ".d")
		r.err = fmt.Errorf("the runtime: %s", firstLine(msg, err))
		return "", r.err
	}
	measured := false
	for _, f := range flags {
		measured = measured || f == "-fstack-usage"
	}
	if measured {
		// Every frame of the runtime within the prologue check's half of
		// the margin (#2358): it is never split. The report is kept
		// beside the object, placed as the object is (target.PlaceCached):
		// before it, or under DepKeyed after it, once the object's name,
		// which holds the digest, is known (rename's review of #2430).
		err := framesplit.CheckObject(tmp, framesplit.HostedMargin/2)
		if err == nil {
			// Kept in the cache, without the run's directory (#2453).
			err = framesplit.Portable(framesplit.SU(tmp))
		}
		if err != nil {
			os.Remove(tmp)
			os.Remove(tmp + ".d")
			os.Remove(framesplit.SU(tmp))
			r.err = err
			return "", err
		}
	}
	if dc != nil {
		placed, err := dc.Place(dir, key, ".o", tmp, tmp+".d", "", compile)
		if err != nil {
			os.Remove(framesplit.SU(tmp))
			r.err = err
			return "", err
		}
		if placed == tmp {
			// Its list unread: not cached, and the caller compiles
			// deox.c with the rest, as with no cache.
			os.Remove(tmp)
			os.Remove(framesplit.SU(tmp))
			return "", nil
		}
		if measured {
			// Its name known once the object is placed.
			if target.PlaceCached(framesplit.SU(tmp), framesplit.SU(placed)) != nil {
				os.Remove(framesplit.SU(tmp))
			}
		}
		r.obj = placed
		return r.obj, nil
	}
	if measured {
		if err := target.PlaceCached(framesplit.SU(tmp), framesplit.SU(cached)); err != nil {
			os.Remove(tmp)
			os.Remove(framesplit.SU(tmp))
			r.err = err
			return "", err
		}
	}
	if err := target.PlaceCached(tmp, cached); err != nil {
		os.Remove(tmp)
		r.err = err
		return "", err
	}
	r.obj = cached
	return r.obj, nil
}

// runtimeResult is what compiling one runtime came to.
type runtimeResult struct {
	obj string
	err error
}

// probeCacheFile is where the IR hardening probe of clang under flags
// is kept (internal/irharden): beside the compiled runtimes, by the
// clang and the arguments it is given; "" when there is no cache.
func probeCacheFile(clang string, flags []string) string {
	dir := runtimeCacheDir()
	if dir == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(target.CCIdentity(clang) + "\x00" + strings.Join(irharden.Args([]string{clang}, flags), "\x00") + "\x00" + irharden.Source))
	return filepath.Join(dir, "probe-"+hex.EncodeToString(sum[:16])+".ll")
}
