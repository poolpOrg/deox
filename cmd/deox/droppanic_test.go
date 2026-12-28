package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestDropPanicOnce runs testdata/droppanic under AddressSanitizer on
// both backends: a value whose drop panics is dropped once (#2080), at
// every place either backend drops one. A local's drop flag is cleared
// before its drop is called, and an assignment, a clear or a remove
// takes the old value out of its place before it drops it, so no
// unwind finds it again; a drop method's receiver is a local of that
// method's frame whose unwind drops its fields, so a value whose own
// drop body panics still has its fields dropped (SPEC §11.14). Before,
// a scope's end, a return, ?, an assignment over a local, a field, an
// element, a map slot or a place through mut or a box, and a list's or
// a map's clear or remove dropped such a value again, a heap use after
// free.
func TestDropPanicOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the runtime under a sanitizer")
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	src, err := filepath.Abs("testdata/droppanic/droppanic.dx")
	if err != nil {
		t.Fatal(err)
	}
	// What each run says, in order: the lines of drops, scope ends and
	// the panic, the rest left out.
	want := map[string][]string{
		"plain":    {"plain ends", "drop P true", "panic: a drop panics"},
		"field":    {"field ends", "drop P true", "panic: a drop panics"},
		"loop":     {"loop 0", "drop P false", "loop 1", "drop P true", "panic: a drop panics"},
		"moved":    {"moved ends", "drop P true", "panic: a drop panics"},
		"early":    {"drop P true", "panic: a drop panics"},
		"question": {"drop P true", "panic: a drop panics"},
		"chain":    {"drop Item false", "drop Item false", "drop Item false", "drop Item false", "drop Item false", "drop Item true", "panic: an item's drop panics"},
		// Every other place either backend drops a value (the table in
		// #2085). An assignment takes the old value out, stores the new
		// one, then drops the old one: the unwind drops the new one.
		"break":       {"drop P true", "panic: a drop panics"},
		"continue":    {"drop P true", "panic: a drop panics"},
		"reassign":    {"drop P true", "panic: a drop panics", "drop P false"},
		"option":      {"drop P true", "panic: a drop panics"},
		"assignfield": {"drop P true", "panic: a drop panics", "drop P false", "drop P false"},
		"element":     {"drop P true", "panic: a drop panics", "drop P false"},
		"mapslot":     {"drop P true", "panic: a drop panics", "drop P false"},
		"mutparam":    {"drop P true", "panic: a drop panics", "drop P false"},
		"boxfield":    {"drop P true", "panic: a drop panics", "drop P false"},
		// A clear lets its elements go before it drops them.
		"clear":     {"drop P true", "panic: a drop panics"},
		"mapclear":  {"drop P true", "panic: a drop panics"},
		"mapremove": {"drop K true", "panic: a key's drop panics"},
		"condtemp":  {"drop P true", "panic: a drop panics"},
		"iftemp":    {"drop P true", "panic: a drop panics"},
		"loopvar":   {"loop body", "loop body", "drop P false", "drop P true", "panic: a drop panics"},
		"match":     {"arm ends", "drop P true", "panic: a drop panics"},
		"closure":   {"closure ends true", "drop P true", "panic: a drop panics"},
		"ownarg":    {"take ends", "drop P true", "panic: a drop panics"},
		"chan":      {"drop P true", "panic: a drop panics"},
		// The new value is in place when the replaced one's drop runs
		// (SPEC §11.14): read through a shared handle, the place holds
		// it. No panic.
		"order": {"drop W first", "drop W old sees new", "order ends", "drop W new"},
		// A map's structure is whole before any drop: a destructor the
		// unwind runs finds the key past a removed one's slot; a clear's
		// map it cannot read, the clear's hold still live.
		"removelookup": {"drop K true", "panic: a key's drop panics", "drop K false", "watcher len 1 finds true", "drop K false"},
		"clearlookup":  {"drop P true", "panic: a drop panics", "panic: exclusivity violation: the object is modified through a shared handle while a borrow through another handle is live"},
		// rename's probes: a destructor the unwind runs reads a cleared
		// map through contains and len, and finds it empty, where a
		// Map's clear left holes and an OrderedMap's a root naming a
		// node it had lost ("ordered map: index").
		"clearread": {"panic: a value's drop panics", "watcher len 0 finds 0"},
		"omapclear": {"panic: a value's drop panics", "watcher len 0 finds 0"},
		// An OrderedMap's clear empties the tree before its nodes drop.
		"orderedclear": {"drop P true", "panic: a drop panics"},
		// The value's own drop body panics: its fields drop, once.
		"stage1": {"stage1 ends", "drop S1", "panic: S1's drop panics", "drop G g1", "drop G g2"},
		// A field's drop panics: the value is touched no more, and the
		// field after it is not dropped.
		"stage2": {"stage2 ends", "drop G before", "drop Boom", "panic: a field's drop panics"},
	}
	keep := regexp.MustCompile(`^(drop |panic: |loop |closure |watcher |[a-z0-9]+ ends$)`)
	dir := t.TempDir()
	for _, backend := range []string{"c", "llvm"} {
		t.Run(backend, func(t *testing.T) {
			bin := filepath.Join(dir, "droppanic-"+backend)
			build := exec.Command(driver(t), "build", "-backend="+backend, "-o", bin, src)
			build.Env = append(os.Environ(), "DEOX_CACHE="+sharedCache(t), "DEOX_STD="+std, "DEOX_CFLAGS=-fsanitize=address,undefined -g")
			if out, err := build.CombinedOutput(); err != nil {
				if strings.Contains(string(out), "asan") || strings.Contains(string(out), "sanitize") {
					t.Skipf("this C compiler has no AddressSanitizer to link:\n%s", out)
				}
				t.Fatalf("build: %v\n%s", err, out)
			}
			for shape, lines := range want {
				out, err := exec.Command(bin, shape).CombinedOutput()
				text := string(out)
				// A row panics when one of its lines is the panic's; the
				// unwind's drops may follow it.
				panics := false
				for _, l := range lines {
					panics = panics || strings.HasPrefix(l, "panic: ")
				}
				if panics && err == nil {
					t.Errorf("%s: the program did not fail on its panic:\n%s", shape, text)
					continue
				}
				if !panics && err != nil {
					t.Errorf("%s: %v\n%s", shape, err, text)
					continue
				}
				if strings.Contains(text, "Sanitizer") || strings.Contains(text, "runtime error:") {
					t.Errorf("%s: a value was dropped again:\n%s", shape, text)
					continue
				}
				var got []string
				for _, l := range strings.Split(text, "\n") {
					if keep.MatchString(l) {
						got = append(got, l)
					}
				}
				if strings.Join(got, "\n") != strings.Join(lines, "\n") {
					t.Errorf("%s:\n%s\nwant\n%s\n(the whole output:\n%s)", shape, strings.Join(got, "\n"), strings.Join(lines, "\n"), text)
				}
			}
		})
	}
}
