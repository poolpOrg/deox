package main

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// sandbox is build -sandbox (docs/hardening.md, step 4): on OpenBSD
// the program pledges, before its first line, the promises of what it
// can reach. Experimental: the promises are checked against a golden
// list per capability, and no program has been run so on OpenBSD yet.
var sandbox bool

// sandboxPromises are the pledge(2) promises of the capabilities, on
// top of stdio, which the runtime needs (memory, threads, the poller,
// signals, the clock and getentropy are all in it). The environment,
// the clock and the system's entropy need none: getenv reads memory,
// and the local zone is read before the pledge (dx_sandbox_enter).
var sandboxPromises = []struct {
	c        checker.Cap
	promises string
}{
	{checker.CapFS, "rpath wpath cpath dpath fattr chown flock"},
	{checker.CapNet, "inet dns unix"},
	{checker.CapProcess, "proc exec"},
}

// sandboxTTY are the packages whose terminal calls (window size, raw
// mode, a pseudo-terminal) need the tty promise, which no capability
// says: they work on a descriptor the program was given.
var sandboxTTY = []string{"os/term", "os/pty"}

// programCaps is what a program can reach: what main uses, and what
// the initialisers of every package of the build use, which run before
// it.
func programCaps(info *checker.Info) (checker.Cap, *types.Func) {
	var set checker.Cap
	var main *types.Func
	if len(info.Packages) > 0 {
		for _, d := range info.Decls[info.Packages[len(info.Packages)-1]] {
			if d.Func != nil && d.Func.Recv == nil && d.Func.Name() == "main" {
				main = d.Func
			}
		}
	}
	if fc := info.Caps.Funcs[main]; fc != nil {
		set |= fc.Set
	}
	for p, pc := range info.Caps.Packages {
		for _, s := range pc.Own {
			set |= s.Cap
		}
		for _, n := range pc.Names {
			if callee := info.Caps.Funcs[n.Fn]; callee != nil {
				if n.Fn.Pkg == p {
					set |= callee.Set
				} else {
					set |= callee.Charged()
				}
			}
		}
	}
	return set, main
}

// pledgeOf returns the promises for the program, or why it cannot be
// pledged: C declared outside the standard library can make any call.
func pledgeOf(info *checker.Info) (string, error) {
	set, main := programCaps(info)
	if main == nil {
		return "", fmt.Errorf("-sandbox is for a program; this package has no main")
	}
	if set&checker.CapFFI != 0 {
		// The first site, by file and line, whichever map holds it.
		var sites []string
		add := func(own []checker.CapSite) {
			for _, s := range own {
				if s.Cap == checker.CapFFI {
					sites = append(sites, fmt.Sprintf("%s:%d: %s", s.File, s.Pos.Line, s.What))
				}
			}
		}
		for _, fc := range info.Caps.Funcs {
			add(fc.Own)
		}
		for _, pc := range info.Caps.Packages {
			add(pc.Own)
		}
		slices.Sort(sites)
		where := ""
		if len(sites) > 0 {
			where = " (" + sites[0] + ")"
		}
		return "", fmt.Errorf("-sandbox: the program calls C of its own%s, and what C does cannot be pledged; build without -sandbox, or call pledge(2) through the C yourself", where)
	}
	promises := []string{"stdio"}
	for _, p := range sandboxPromises {
		if set&p.c != 0 {
			promises = append(promises, p.promises)
		}
	}
	for _, p := range info.Packages {
		for _, tty := range sandboxTTY {
			if p.Path == tty {
				promises = append(promises, "tty")
				return strings.Join(dedup(promises), " "), nil
			}
		}
	}
	return strings.Join(dedup(promises), " "), nil
}

// sandboxCFlags are what the runtime is compiled with for -sandbox:
// DX_SANDBOX, the promises it pledges. It refuses, exiting, what
// cannot be pledged.
func sandboxCFlags(info *checker.Info, cover bool) []string {
	refuse := func(msg string) {
		fmt.Fprintln(os.Stderr, "deox build -sandbox: "+msg)
		os.Exit(2)
	}
	switch {
	case tgt.Resolve().OS != "openbsd":
		refuse(fmt.Sprintf("it pledges, and only OpenBSD has pledge(2) (Landlock on Linux is docs/hardening.md, step 6); build with -target openbsd/%s, or without -sandbox", tgt.Resolve().Arch))
	case library:
		refuse("a library runs in its caller's process, which pledges for itself; build the program with -sandbox instead")
	case cover:
		refuse("a -cover build writes its profile where $DEOX_COVERDIR says when it ends, which the promises leave out; build without one of them")
	}
	promises, err := pledgeOf(info)
	if err != nil {
		refuse(strings.TrimPrefix(err.Error(), "-sandbox: "))
	}
	return []string{`-DDX_SANDBOX="` + promises + `"`}
}

// dedup keeps the first of each word.
func dedup(groups []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, g := range groups {
		for _, w := range strings.Fields(g) {
			if !seen[w] {
				seen[w] = true
				out = append(out, w)
			}
		}
	}
	return out
}
