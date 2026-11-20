package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// What a Mach-O link needs for the executable to be the same bytes
// wherever and under whatever name it is built (trimpath.go).
//
// The linker signs what it writes, as every program on Apple silicon
// must be, and the signature carries an identifier: the name of the
// output file. So two builds of one program under two names differ,
// in the identifier and in the hashes that cover it. The link
// therefore writes a.out, in a directory of its own beside the place
// asked for, and the file is moved there afterwards: every program is
// signed as a.out, which nothing reads from a signature that names no
// signer.
//
// A debug build's executable holds no debug information on macOS, only
// a map of the objects that do: their paths and modification times.
// With -trimpath the link runs in the cache with the objects named
// from there, the linker leaves that directory out of the map
// (-oso_prefix), and the objects carry one time, so that the map says
// the same on every machine. dsymutil is then told where the map's
// paths start (debugBundle).

// machLink is one link step's place and form.
type machLink struct {
	// out is the file the linker writes, dest where it is wanted.
	out, dest string
	// dir is the directory the linker runs in; "" for the driver's own.
	dir string
	// flags follow the objects.
	flags []string
	// tmp is the directory made for out, "" when there is none.
	tmp string
}

// mapTime is the modification time the objects of a -trimpath debug
// build are given before they are linked: the map of a debug build
// records it, and dsymutil checks it against the file.
var mapTime = time.Unix(1000000000, 0)

// newMachLink plans the link of objects into out for tc's target.
// trimmed is a debug build with -trimpath. For a target that is not
// macOS the plan is the plain one: the linker writes out, where the
// driver stands.
func newMachLink(tc toolchain, out, cache string, trimmed bool) machLink {
	l := machLink{out: out, dest: out}
	if tc.target.Resolve().OS != "darwin" {
		return l
	}
	abs, err := filepath.Abs(out)
	if err != nil {
		return l
	}
	// Beside the destination: the move is then a rename, on one file
	// system. Where the directory cannot be made the link writes the
	// file itself, signed under its own name.
	if tmp, err := os.MkdirTemp(filepath.Dir(abs), ".aljuna-link-"); err == nil {
		l.tmp = tmp
		l.out = filepath.Join(tmp, "a.out")
		l.dest = abs
	}
	if trimmed && tc.kind != "zig" {
		if dir, err := filepath.Abs(cache); err == nil {
			l.dir = dir
			if l.tmp == "" {
				l.out, l.dest = abs, abs
			}
			l.flags = []string{"-Wl,-oso_prefix,."}
			// The older linker writes no times in the map when this is
			// set; mapTime is for one that does not know it.
			os.Setenv("ZERO_AR_DATE", "1")
		}
	}
	return l
}

// linkerFlags is flags without what only Apple's linker and lld take,
// when the link is zig's: its own linker for Mach-O folds nothing, and
// refuses an option it does not know. (-oso_prefix is left out above
// for the same reason: a -trimpath debug build made with zig names its
// objects where they are.)
func linkerFlags(tc toolchain, flags []string) []string {
	if tc.kind != "zig" {
		return flags
	}
	var out []string
	for _, f := range flags {
		if f != "-Wl,-no_deduplicate" {
			out = append(out, f)
		}
	}
	return out
}

// objects returns the objects as the link names them: relative to the
// directory it runs in when they are below it, and at the one time
// when the map of a -trimpath build would otherwise tell them apart.
func (l machLink) objects(objs []string) []string {
	if l.dir == "" {
		return objs
	}
	out := make([]string, len(objs))
	for i, o := range objs {
		out[i] = o
		abs, err := filepath.Abs(o)
		if err != nil {
			continue
		}
		out[i] = abs
		if rel, err := filepath.Rel(l.dir, abs); err == nil && !strings.HasPrefix(rel, "..") {
			out[i] = rel
		}
		// Not fatal: the build is then merely not reproducible.
		_ = os.Chtimes(abs, mapTime, mapTime)
	}
	return out
}

// finish moves what the linker wrote to where it is wanted; ok is
// whether the link succeeded. The directory made for it goes either
// way.
func (l machLink) finish(ok bool) error {
	if l.tmp == "" {
		return nil
	}
	defer os.RemoveAll(l.tmp)
	if !ok {
		return nil
	}
	if err := os.Rename(l.out, l.dest); err != nil {
		return fmt.Errorf("moving the linked program into place: %w", err)
	}
	return nil
}
