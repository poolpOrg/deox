package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	stdlib "github.com/poolpOrg/deox"
	"github.com/poolpOrg/deox/internal/target"
)

// deox cache: what the build cache holds, and why a build of a program
// hits or misses it (#2506). It reads the cache and writes nothing to
// it: it lists and explains; deox clean is what removes.
//
// `why` runs a build's front half, the check and the generated C, and
// looks up every key the build would, the runtime's and each unit's
// first, without compiling: a key with no object is a miss, and the
// reason is what the cache keeps to tell it by. A first key in a
// manifest of the dependency cache (#2426) tells which files appeared,
// went or changed since the object was written; one outside it, or in
// no manifest, says that the compiler, a flag or the text differs from
// every build kept, which is all a key's name tells (the inputs of a
// key are not kept: #2506's phase 2). The executable's key is looked up
// when every object it links is a hit, its objects then known; a link
// the search of its libraries left incomplete is never kept, and says
// which library it did not find.
//
// The files a build read are named by their paths, which a -I in
// $DEOX_CFLAGS or $CPATH may have led to, and under -trimpath as the
// build's trimmed paths are; no other value of a flag or of the
// environment, nor anything derived from one, a digest among them, is
// printed (gpu's and the leader's review).

// whyMode is set by `deox cache why`: build looks keys up and compiles
// nothing (whyObject, errWhy).
var whyMode bool

// whyJSON is -json: the report as one JSON object.
var whyJSON bool

// errWhy is what a compile returns under whyMode: the object it would
// make is not in the cache.
var errWhy = errors.New("deox cache why: not compiled")

// A whyEntry is one key a build looks up.
type whyEntry struct {
	What    string   `json:"what"`
	Hit     bool     `json:"hit"`
	Reasons []string `json:"reasons,omitempty"`
}

var (
	whyMu      sync.Mutex
	whyEntries = map[string]whyEntry{}
	whyOrder   []string
)

// whyNote records e under what, the first time.
func whyNote(e whyEntry) {
	whyMu.Lock()
	defer whyMu.Unlock()
	if _, ok := whyEntries[e.What]; !ok {
		whyOrder = append(whyOrder, e.What)
	}
	whyEntries[e.What] = e
}

// whyAddReason adds a line to what's reasons, after the others.
func whyAddReason(what, reason string) {
	whyMu.Lock()
	defer whyMu.Unlock()
	e := whyEntries[what]
	e.Reasons = append(e.Reasons, reason)
	whyEntries[what] = e
}

// whyObject looks up the object a key names, path, its first key under
// the dependency cache, and records whether a build takes it and, when
// not, why.
func whyObject(what, path string) bool {
	e := whyEntry{What: what}
	dir, base := filepath.Dir(path), filepath.Base(path)
	ext := filepath.Ext(base)
	key1 := strings.TrimSuffix(base, ext)
	if depCache == nil {
		if st, err := os.Stat(path); err == nil && st.Size() > 0 {
			e.Hit = true
		} else {
			e.Reasons = []string{"no object under its key: the compiler, a flag or the text differs from every build kept, or none was built"}
		}
		whyNote(e)
		return e.Hit
	}
	sets := depCache.Why(dir, key1, ext)
	for _, s := range sets {
		if s.Holds {
			e.Hit = true
		}
	}
	if !e.Hit {
		if len(sets) == 0 {
			e.Reasons = []string{"its first key is in no manifest: the compiler, a flag or the text differs from every build kept, or none was built"}
		}
		for i, s := range sets {
			set := fmt.Sprintf("set %d of %d (%d files)", i+1, len(sets), s.Files)
			n := len(e.Reasons)
			for _, p := range s.Appeared {
				e.Reasons = append(e.Reasons, fmt.Sprintf("%s: %s appeared, ahead along the search directories of a header it read", set, whyPath(p)))
			}
			for _, p := range s.Gone {
				e.Reasons = append(e.Reasons, fmt.Sprintf("%s: %s is gone", set, whyPath(p)))
			}
			for _, p := range s.Changed {
				e.Reasons = append(e.Reasons, fmt.Sprintf("%s: %s was written after the object was", set, whyPath(p)))
			}
			switch {
			case s.Object == "" && len(e.Reasons) == n:
				e.Reasons = append(e.Reasons, set+": its object is gone from the cache")
			case len(e.Reasons) == n:
				e.Reasons = append(e.Reasons, set+": a file it read differs, which its times do not tell")
			}
		}
	}
	whyNote(e)
	return e.Hit
}

// whyLink records the executable's key, looked up at path; complete is
// the search of its libraries (target.LinkInputs), inputs what it found.
func whyLink(path string, complete bool, inputs string) {
	e := whyEntry{What: "the executable"}
	if !complete {
		var missing []string
		for _, in := range strings.Split(inputs, "\x00") {
			if flag, ok := strings.CutSuffix(in, " not found"); ok {
				missing = append(missing, flag)
			}
		}
		if len(missing) > 0 {
			e.Reasons = []string{"its link is never kept: the search did not find " + strings.Join(missing, ", ") + ", which the linker may"}
		} else {
			e.Reasons = []string{"its link is never kept: an argument the search of its libraries does not read (a response file, or a linker script's member)"}
		}
	} else if st, err := os.Stat(path); err == nil && st.Size() > 0 {
		e.Hit = true
	} else {
		e.Reasons = []string{"no executable under its key: a link flag, a library or an object differs from every build kept"}
	}
	whyNote(e)
}

// whyReport prints the report and ends the process: 0, whatever hit.
func whyReport(program string, stopped string) {
	whyMu.Lock()
	entries := make([]whyEntry, 0, len(whyOrder))
	for _, w := range whyOrder {
		entries = append(entries, whyEntries[w])
	}
	whyMu.Unlock()
	// The runtime, the units by their number, the executable: the same
	// order whichever compile's lookup ran first.
	rank := func(e whyEntry) int {
		var n int
		switch {
		case e.What == "the runtime":
			return -1
		case e.What == "the executable":
			return 1 << 30
		}
		fmt.Sscanf(e.What, "unit %d", &n)
		return n
	}
	sort.SliceStable(entries, func(i, j int) bool { return rank(entries[i]) < rank(entries[j]) })
	if stopped != "" {
		entries = append(entries, whyEntry{What: "the executable", Reasons: []string{stopped}})
	}
	objects, hits := 0, 0
	for _, e := range entries {
		if e.What != "the executable" {
			objects++
			if e.Hit {
				hits++
			}
		}
	}
	if whyJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(struct {
			Program string     `json:"program"`
			Objects int        `json:"objects"`
			Hits    int        `json:"hits"`
			Entries []whyEntry `json:"entries"`
		}{whyPath(program), objects, hits, entries})
		quit(0)
	}
	fmt.Printf("%s:\n", whyPath(program))
	for _, e := range entries {
		verdict := "miss"
		if e.Hit {
			verdict = "hit"
		} else if e.What == "the executable" && stopped != "" {
			verdict = "not looked up"
		}
		fmt.Printf("  %s: %s\n", e.What, verdict)
		for _, r := range e.Reasons {
			fmt.Printf("    %s\n", r)
		}
	}
	fmt.Printf("%d of %d objects hit\n", hits, objects)
	quit(0)
}

// whyPath is p as the report prints it: under -trimpath as a trimmed
// build names it, the cache as $DEOX_CACHE, the standard library as
// std, and a path under where deox runs relative to it; any other
// path by its last two names, never whole.
func whyPath(p string) string {
	if !trimPath || p == "" {
		return p
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Base(p)
	}
	rel := func(root, as string) (string, bool) {
		if root == "" {
			return "", false
		}
		r, err := filepath.Abs(root)
		if err != nil {
			return "", false
		}
		if abs == r {
			return as, true
		}
		if rest, ok := strings.CutPrefix(abs, r+string(filepath.Separator)); ok {
			return filepath.ToSlash(filepath.Join(as, rest)), true
		}
		return "", false
	}
	if s, ok := rel(cacheDir(), "$DEOX_CACHE"); ok {
		return s
	}
	if s, ok := rel(stdRoot(), "std"); ok {
		return s
	}
	if wd, err := os.Getwd(); err == nil {
		if s, ok := rel(wd, "."); ok {
			return s
		}
	}
	return "…/" + filepath.ToSlash(filepath.Join(filepath.Base(filepath.Dir(abs)), filepath.Base(abs)))
}

// whyRefusal is why `deox cache why` does not take a build of these
// flags yet, or "".
func whyRefusal(debug, fast bool, cover bool) string {
	switch {
	case debug:
		return "-g: a debug build writes its sources into the cache before it compiles"
	case fast:
		return "-fast: tcc's objects are not looked up yet"
	case cover:
		return "-cover: a coverage build's units are not looked up yet"
	case backend == "llvm":
		return "-backend=llvm: the IR's objects are not looked up yet"
	case tgt.IsWasm() || tgt.IsFreestanding():
		return "-target " + tgt.String() + ": only a hosted build's keys are looked up"
	case library:
		return "-buildmode: only an executable's keys are looked up"
	}
	return ""
}

// cacheList is `deox cache ls`: each directory of the cache, the files
// it holds, their bytes, and the oldest and newest; for the records of
// deox run, the executables they point to.
func cacheList(args []string, w io.Writer) int {
	asJSON := false
	for _, a := range args {
		switch a {
		case "-json":
			asJSON = true
		default:
			fmt.Fprintf(os.Stderr, "deox cache ls: %s is not a flag of ls; usage: deox cache ls [-json]\n", a)
			return 2
		}
	}
	cache := cacheDir()
	type kind struct {
		Dir    string    `json:"dir"`
		Files  int       `json:"files"`
		Bytes  int64     `json:"bytes"`
		Oldest time.Time `json:"oldest"`
		Newest time.Time `json:"newest"`
	}
	ents, err := os.ReadDir(cache)
	if err != nil {
		fmt.Fprintf(os.Stderr, "deox cache ls: %v\n", err)
		return 1
	}
	var kinds []kind
	for _, d := range ents {
		if !d.IsDir() {
			continue
		}
		k := kind{Dir: d.Name()}
		filepath.WalkDir(filepath.Join(cache, d.Name()), func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() || e.Type()&fs.ModeSymlink != 0 {
				return nil
			}
			info, err := e.Info()
			if err != nil {
				return nil
			}
			k.Files++
			k.Bytes += info.Size()
			if t := info.ModTime(); k.Oldest.IsZero() || t.Before(k.Oldest) {
				k.Oldest = t
			}
			if t := info.ModTime(); t.After(k.Newest) {
				k.Newest = t
			}
			return nil
		})
		kinds = append(kinds, k)
	}
	sort.Slice(kinds, func(i, j int) bool { return kinds[i].Dir < kinds[j].Dir })
	// The executables deox run's records name, by their key.
	var runs []string
	if recs, err := os.ReadDir(filepath.Join(cache, "script")); err == nil {
		for _, r := range recs {
			data, err := os.ReadFile(filepath.Join(cache, "script", r.Name()))
			if err != nil {
				continue
			}
			bin, _, _ := strings.Cut(string(data), "\n")
			if bin != "" && !strings.ContainsAny(bin, "/\\") {
				runs = append(runs, bin)
			}
		}
	}
	sort.Strings(runs)
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		enc.Encode(struct {
			Cache string   `json:"cache"`
			Dirs  []kind   `json:"dirs"`
			Runs  []string `json:"run_records"`
		}{whyPath(cache), kinds, runs})
		return 0
	}
	fmt.Fprintf(w, "%s:\n", whyPath(cache))
	for _, k := range kinds {
		span := ""
		if k.Files > 0 {
			span = fmt.Sprintf(", %s to %s", k.Oldest.Format(time.DateTime), k.Newest.Format(time.DateTime))
		}
		fmt.Fprintf(w, "  %-8s %6d files %10d bytes%s\n", k.Dir+"/", k.Files, k.Bytes, span)
	}
	if len(runs) > 0 {
		fmt.Fprintf(w, "deox run's records point to %d executables of bin/\n", len(runs))
	}
	return 0
}

// cacheCommand reads `deox cache VERB …`: ls is answered here; why
// returns the build arguments it takes, the command then run as build
// is under whyMode.
func cacheCommand(rest []string) (buildArgs []string, code int, done bool) {
	if len(rest) == 0 {
		fmt.Fprint(os.Stderr, usageLine("cache"))
		return nil, 2, true
	}
	// Nothing is made where there is no cache, or no library this deox
	// unpacked: either says no build ran there, and nothing is cached.
	if rest[0] == "ls" || rest[0] == "why" {
		place := target.CachePlace()
		if st, err := os.Stat(place); err != nil || !st.IsDir() {
			fmt.Printf("%s: no cache there yet: no build has run\n", place)
			return nil, 0, true
		}
		if _, ok := stdlib.StdUnpacked(place); rest[0] == "why" && os.Getenv("DEOX_STD") == "" && !ok {
			fmt.Printf("%s: no build of this deox has run there: its standard library is not unpacked, and nothing it builds is cached\n", place)
			return nil, 0, true
		}
	}
	switch rest[0] {
	case "ls":
		return nil, cacheList(rest[1:], os.Stdout), true
	case "why":
		var args []string
		for _, a := range rest[1:] {
			if a == "-json" {
				whyJSON = true
				continue
			}
			args = append(args, a)
		}
		whyMode, target.CacheReadOnly = true, true
		return args, 0, false
	}
	fmt.Fprintf(os.Stderr, "deox cache: %s is not a verb of cache; usage: deox cache ls [-json] | deox cache why [-json] [build flags] PATH\n", rest[0])
	return nil, 2, true
}
