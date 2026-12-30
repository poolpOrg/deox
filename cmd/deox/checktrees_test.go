package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// sweptTrees are the trees of programs TestCheckTrees checks for every
// target it sweeps: the examples, the docs' programs and the
// benchmarks.
var sweptTrees = []string{"examples", "docs", "bench"}

// treeNotFor are the programs of the swept trees that do not check for
// some targets the sweep names, each with its reason (#2344). A program
// in a directory of its own says so by an @build line instead; these
// are files of a directory of programs (examples/), where a condition
// would take the file out of every check (checker.ProgramFiles, #2366:
// once a lone conditioned program is checked as one, they take a
// constraint instead), docs'
// code files, which a page shows whole, and examples/grid, which reads
// the host's SDL3 header.
var treeNotFor = []struct {
	file    string
	targets []string
	reason  string
}{
	{"examples/chat.dx", []string{"wasi/wasm32"}, "std/net is not built for wasi"},
	{"examples/kv.dx", []string{"wasi/wasm32"}, "std/net is not built for wasi"},
	{"examples/fetch.dx", []string{"wasi/wasm32"}, "std/net/http is not built for wasi"},
	{"examples/http.dx", []string{"wasi/wasm32"}, "std/net/http is not built for wasi"},
	{"examples/mk.dx", []string{"wasi/wasm32"}, "std/os/process is not built for wasi"},
	{"examples/tone.dx", []string{"wasi/wasm32"}, "std/audio is not built for wasi"},
	{"examples/grid/main.dx", []string{"wasi/wasm32"}, "SDL3 and runtime.main_thread are not on wasi"},
	{"docs/tutorial/code/14_urlcheck.dx", []string{"wasi/wasm32"}, "std/net/http is not built for wasi"},
	{"docs/chapters/code/kernels_saxpy.dx", []string{"linux/arm", "linux/386", "wasi/wasm32"}, "std/gpu is built for 64-bit hosted targets only"},
}

// TestCheckTrees checks the examples, the docs' programs and the
// benchmarks for every hosted target and wasi/wasm32 (#2344): a program
// that stops checking for a target it is meant for is seen. The none
// targets are not swept: these are hosted programs, and the programs
// written for none live in cmd/deox's testdata and boot tests. What is
// passed over is said, a line each (checkTreesLeft): the docs' programs
// that must not check (their pages' fails= blocks, which
// internal/tutorial holds them to), a program whose C header or module
// this host does not have, a host's C header read for another target,
// and treeNotFor's programs. Anything else fails the test.
func TestCheckTrees(t *testing.T) {
	if testing.Short() {
		t.Skip("checks the trees for every target")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	fails, err := docsFails(root)
	if err != nil {
		t.Fatal(err)
	}
	cache := sharedCache(t)
	for _, tg := range target.All() {
		if tg.IsFreestanding() {
			continue
		}
		t.Run(tg.String(), func(t *testing.T) {
			t.Parallel()
			for _, tree := range sweptTrees {
				_, errs, code := cli(t, cache, root, "", "check", "-target", tg.String(), "./"+tree+"/...")
				passed, refused := checkTreesLeft(errs, root, tg.String(), fails)
				for _, l := range passed {
					t.Log(l)
				}
				for _, l := range refused {
					t.Errorf("deox check -target %s ./%s/...:\n%s", tg, tree, l)
				}
				if code != 0 && len(passed) == 0 && len(refused) == 0 {
					t.Errorf("deox check -target %s ./%s/...: exit %d with nothing left to say:\n%s", tg, tree, code, errs)
				}
			}
		})
	}
}

// docsFails are the docs' programs that must not check, by path from
// the repository's root: each a page's ```dx fails= block names
// (internal/tutorial's doc.go), the list the docs' tests keep.
func docsFails(root string) (map[string]bool, error) {
	fence := regexp.MustCompile("(?m)^```dx fails=(\\S+)")
	fails := map[string]bool{}
	err := filepath.WalkDir(filepath.Join(root, "docs"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".md") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range fence.FindAllStringSubmatch(string(src), -1) {
			rel, err := filepath.Rel(root, filepath.Join(filepath.Dir(path), m[1]))
			if err != nil {
				return err
			}
			fails[filepath.ToSlash(rel)] = true
		}
		return nil
	})
	return fails, err
}

// checkTreeLine is a deox check error line: FILE:LINE:COL: message,
// FILE being a C header's "PATH (as deox)" too.
var checkTreeLine = regexp.MustCompile(`^(.+?):\d+:\d+: (.*)$`)

// checkTreesLeft sorts what deox check -target tg said on stderr, an
// entry for each error line and the indented lines that continue it (a
// C compiler's words), its file made relative to root. Passed over,
// with the reason: a file that fails= names (or one inside a directory
// it names); every entry of a package whose module is not in this
// host's cache; in a file whose own import of a C header failed on
// this host, the import and each entry that names the header's binding
// (the base of its name: llama for llama.h, SDL for SDL3/SDL.h); an
// entry of a C header outside root, read for a target other than this
// host (its layout is the host's); and treeNotFor's files for their
// targets. The rest are refused.
func checkTreesLeft(errs, root, tg string, fails map[string]bool) (passed, refused []string) {
	type entry struct{ file, msg, text string }
	var entries []entry
	for _, line := range strings.Split(strings.TrimRight(errs, "\n"), "\n") {
		if m := checkTreeLine.FindStringSubmatch(line); m != nil {
			file := m[1]
			if rel, err := filepath.Rel(root, file); err == nil && !strings.HasPrefix(rel, "..") {
				file = filepath.ToSlash(rel)
			}
			entries = append(entries, entry{file, m[2], line})
		} else if len(entries) > 0 && (strings.HasPrefix(line, " ") || line == "1 error generated.") {
			entries[len(entries)-1].text += "\n" + line
		}
	}
	failsFile := func(f string) bool {
		for p := f; p != "." && p != "/" && p != ""; p = filepath.ToSlash(filepath.Dir(p)) {
			if fails[p] {
				return true
			}
		}
		return false
	}
	// The header a file could not import, and its binding.
	headers := map[string][2]string{}
	missingHeader := regexp.MustCompile(`^cannot import "([^"]+\.h)": no header `)
	for _, e := range entries {
		if m := missingHeader.FindStringSubmatch(e.msg); m != nil {
			headers[e.file] = [2]string{m[1], strings.TrimSuffix(filepath.Base(m[1]), ".h")}
		}
	}
	notFor := func(f string) string {
		for _, n := range treeNotFor {
			if n.file != f {
				continue
			}
			for _, x := range n.targets {
				if x == tg {
					return n.reason
				}
			}
		}
		return ""
	}
	said := map[string]bool{}
	pass := func(key, words string) {
		if !said[key] {
			said[key] = true
			passed = append(passed, words)
		}
	}
	for _, e := range entries {
		switch h, ok := headers[e.file]; {
		case failsFile(e.file):
			pass(e.file, fmt.Sprintf("%s: passed over: a docs program that must not check (fails=)", e.file))
		case strings.Contains(e.msg, " is not in the module cache"):
			pass(e.file, fmt.Sprintf("%s: passed over for %s: a module it needs is not in this host's cache", e.file, tg))
		case ok && (missingHeader.MatchString(e.msg) || regexp.MustCompile(`\b`+regexp.QuoteMeta(h[1])+`\b`).MatchString(e.msg)):
			pass(e.file, fmt.Sprintf("%s: passed over for %s: %s is not on this host", e.file, tg, h[0]))
		case strings.HasSuffix(e.file, ".h (as deox)") && strings.HasPrefix(e.file, "/") && tg != target.Host().String():
			pass(e.file, fmt.Sprintf("%s: passed over for %s: this host's C header, whose layout is the host's", strings.TrimSuffix(e.file, " (as deox)"), tg))
		case notFor(e.file) != "":
			pass(e.file, fmt.Sprintf("%s: passed over for %s: %s", e.file, tg, notFor(e.file)))
		default:
			refused = append(refused, e.text)
		}
	}
	sort.Strings(passed)
	return passed, refused
}

// TestCheckTreesLeft: what TestCheckTrees passes over, and that a real
// error beside one it passes over is still refused (#2344): llamacpp's
// missing llama.h passes its own import and every line naming llama,
// and not an error of the same file that names something else.
func TestCheckTreesLeft(t *testing.T) {
	root := "/r"
	errs := strings.Join([]string{
		`/r/examples/llamacpp/main.dx:21:1: cannot import "llama.h": no header llama.h, beside the package or where clang looks: <stdin>:1:10: fatal error: 'llama.h' file not found`,
		`    1 | #include <llama.h>`,
		`      |          ^~~~~~~~~`,
		`1 error generated.`,
		`/r/examples/llamacpp/main.dx:27:15: undefined llama`,
		`/r/examples/llamacpp/main.dx:32:27: undefined: llama`,
		`/r/examples/llamacpp/main.dx:40:9: undefined: lama_typo`,
		`1 error(s)`,
		`FAIL  examples/llamacpp`,
		`/r/examples/gtk:0:0: github.com/poolpOrg/deox-gtk at commit 90fc9a2e2 is not in the module cache (/c/mod/x): run deox get`,
		`/r/docs/reference/code/mistakes/m1.dx:3:5: cannot assign to x`,
		`/r/docs/course/code/11_relay/relay.dx:4:1: undefined: y`,
		`/usr/include/SDL3/SDL.h (as deox):1060:4: SDL_alignment_test is 8 bytes as C lays it out, and @size(16) says 16`,
		`/r/examples/chat.dx:227:30: package net has no exported type Conn`,
		`/r/examples/sum.dx:3:3: undefined: z`,
		`ok    examples/todo`,
		`FAIL: 3 of 12 packages failed for wasi/wasm32, 0 not built`,
	}, "\n") + "\n"
	fails := map[string]bool{"docs/reference/code/mistakes/m1.dx": true, "docs/course/code/11_relay": true}
	passed, refused := checkTreesLeft(errs, root, "wasi/wasm32", fails)
	wantPassed := []string{
		"/usr/include/SDL3/SDL.h: passed over for wasi/wasm32: this host's C header, whose layout is the host's",
		"docs/course/code/11_relay/relay.dx: passed over: a docs program that must not check (fails=)",
		"docs/reference/code/mistakes/m1.dx: passed over: a docs program that must not check (fails=)",
		"examples/chat.dx: passed over for wasi/wasm32: std/net is not built for wasi",
		"examples/gtk: passed over for wasi/wasm32: a module it needs is not in this host's cache",
		"examples/llamacpp/main.dx: passed over for wasi/wasm32: llama.h is not on this host",
	}
	if strings.Join(passed, "\n") != strings.Join(wantPassed, "\n") {
		t.Errorf("passed:\n%s\nwant:\n%s", strings.Join(passed, "\n"), strings.Join(wantPassed, "\n"))
	}
	wantRefused := []string{"/r/examples/llamacpp/main.dx:40:9: undefined: lama_typo", "/r/examples/sum.dx:3:3: undefined: z"}
	if strings.Join(refused, "\n") != strings.Join(wantRefused, "\n") {
		t.Errorf("refused:\n%s\nwant:\n%s", strings.Join(refused, "\n"), strings.Join(wantRefused, "\n"))
	}
	// The host's own target reads its header as it is: an error there
	// is refused, and a treeNotFor file is refused on another target.
	if _, refused := checkTreesLeft(`/usr/include/SDL3/SDL.h (as deox):1:1: bad`+"\n", root, target.Host().String(), nil); len(refused) != 1 {
		t.Errorf("the host's header read for the host: refused %q, want it", refused)
	}
	if _, refused := checkTreesLeft(`/r/examples/chat.dx:1:1: bad`+"\n", root, "linux/arm", nil); len(refused) != 1 {
		t.Errorf("examples/chat.dx on linux/arm: refused %q, want it", refused)
	}
}
