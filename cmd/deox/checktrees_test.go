package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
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
// says so by an @build line instead, a program in a directory of its
// own or a file of a directory of programs alike (see treeSkips; the
// latter since #2366, which made checker.ProgramFiles keep a lone
// conditioned program); these are docs' code files, which a page shows
// whole, and examples/grid, which reads the host's SDL3 header.
var treeNotFor = []struct {
	file    string
	targets []string
	reason  string
}{
	{"examples/grid/main.dx", []string{"wasi/wasm32"}, "SDL3 and runtime.main_thread are not on wasi"},
	{"docs/tutorial/code/14_urlcheck.dx", []string{"wasi/wasm32"}, "std/net/http is not built for wasi"},
	{"docs/chapters/code/kernels_saxpy.dx", []string{"linux/arm", "linux/386", "wasi/wasm32"}, "std/gpu is built for 64-bit hosted targets only"},
}

// thirtyTwo are the 32-bit targets TestCheckTrees sweeps.
var thirtyTwo = []string{"linux/arm", "linux/386", "wasi/wasm32"}

// notWasi are the targets TestCheckTrees sweeps but wasi/wasm32: every
// hosted one.
var notWasi = func() []string {
	var out []string
	for _, tg := range target.All() {
		if !tg.IsFreestanding() && !tg.IsWasm() {
			out = append(out, tg.String())
		}
	}
	return out
}()

// treeSkips pin the packages of the swept trees that deox check says
// are not built for a target ("skip  PKG (not built for T)"), each
// with the targets (nil: all of them) and the reason its conditions
// give (#2344). A skip not pinned here, a wrong @build taking a program
// off a target it is meant for, fails TestCheckTrees, and so does a
// pinned one that is checked after all.
var treeSkips = []struct {
	pkg     string
	targets []string
	reason  string
}{
	{"bench/micro", nil, "a test file alone, which deox test -bench runs"},
	{"bench/matmul/gpu", thirtyTwo, "std/gpu's condition: 64-bit hosted targets"},
	{"bench/quantum", thirtyTwo, "std/gpu's condition: 64-bit hosted targets"},
	{"bench/train", thirtyTwo, "std/gpu's condition: 64-bit hosted targets"},
	{"bench/reap", []string{"wasi/wasm32"}, "it runs processes, which wasi has not"},
	{"examples/clap", thirtyTwo, "its @size and @offset figures are a 64-bit target's"},
	{"examples/mobile/greet", []string{"wasi/wasm32"}, "an export is JavaScript's there and may not park, as total's scope does"},
	// Files of examples/, a directory of programs, each a program of
	// its own with its condition (#2366).
	{"examples/chat.dx", []string{"wasi/wasm32"}, "std/net is not built for wasi"},
	{"examples/kv.dx", []string{"wasi/wasm32"}, "std/net is not built for wasi"},
	{"examples/fetch.dx", []string{"wasi/wasm32"}, "std/net/http is not built for wasi"},
	{"examples/http.dx", []string{"wasi/wasm32"}, "std/net/http is not built for wasi"},
	{"examples/mk.dx", []string{"wasi/wasm32"}, "std/os/process is not built for wasi"},
	{"examples/tone.dx", []string{"wasi/wasm32"}, "std/audio is not built for wasi"},
	// The web chapter's two programs for wasi, in docs' directory of
	// programs, named for it (#2366: read on wasi alone now, where
	// before on no target).
	{"docs/chapters/code/web_fetch_wasi.dx", notWasi, "a program for wasi, by its name"},
	{"docs/chapters/code/web_page_wasi.dx", notWasi, "a program for wasi, by its name"},
}

// TestCheckTrees checks the examples, the docs' programs and the
// benchmarks for every hosted target and wasi/wasm32 (#2344): a program
// that stops checking for a target it is meant for is seen. The none
// targets are not swept: these are hosted programs, and the programs
// written for none live in cmd/deox's testdata and boot tests. Every
// line deox check prints is read (checkTreesLeft), its standard output
// and error in one stream, in the order written; what is passed over
// is said, a line each: the docs' programs that must not check (their
// pages' fails= blocks, which internal/tutorial holds them to), a
// program whose C header or module this host does not have, a host's C
// header read for another target, treeNotFor's programs and treeSkips'
// packages. Anything else fails the test.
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
				cmd := exec.Command(driver(t), "check", "-target", tg.String(), "./"+tree+"/...")
				cmd.Dir = root
				cmd.Env = append(os.Environ(), "DEOX_CACHE="+cache)
				// One writer: os/exec then keeps the order of the two
				// streams, each package's errors before its FAIL line.
				var both bytes.Buffer
				cmd.Stdout, cmd.Stderr = &both, &both
				code := 0
				if err := cmd.Run(); err != nil {
					ee, ok := err.(*exec.ExitError)
					if !ok {
						t.Fatalf("deox check -target %s ./%s/...: %v", tg, tree, err)
					}
					code = ee.ExitCode()
				}
				passed, refused := checkTreesLeft(both.String(), root, tree, tg.String(), code, fails)
				for _, l := range passed {
					t.Log(l)
				}
				for _, l := range refused {
					t.Errorf("deox check -target %s ./%s/...:\n%s", tg, tree, l)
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

// The lines of deox check's output, besides the indented lines that
// continue an error (a C compiler's words) and "1 error generated.":
// an error, FILE:LINE:COL: message, FILE being a C header's
// "PATH (as deox)" too; a package's result; the count of its errors
// before its FAIL; and the last line.
var (
	checkTreeLine    = regexp.MustCompile(`^(.+?):(\d+):\d+: (.*)$`)
	checkTreePackage = regexp.MustCompile(`^(ok|FAIL) +(\S+)$`)
	checkTreeSkip    = regexp.MustCompile(`^skip  (\S+) \(not built for (\S+)\)$`)
	checkTreeCount   = regexp.MustCompile(`^(\d+) error\(s\)$`)
	checkTreeSummary = regexp.MustCompile(`^(?:ok: \d+ packages for (\S+)|FAIL: (\d+) of \d+ packages failed for (\S+)), \d+ not built$`)
)

// checkTreesLeft reads what deox check -target tg ./tree/... printed,
// both streams in order, and sorts it. Passed over, with the reason: an
// error of a file that fails= names (or of a file inside a directory
// it names); every error of a package whose module is not in this
// host's cache; in a file whose own import of a C header failed on
// this host (headerCascade), the import and what follows from it: each
// error that names the header's binding (the base of its name: llama
// for llama.h, SDL for SDL3/SDL.h), names the invalid type the
// failed names became, or is on a line of the file that names the
// binding; an
// error of a C header outside root, read for a target other than this
// host (its layout is the host's); treeNotFor's files for their
// targets; and treeSkips' packages for theirs. Refused: any other
// error; a line of no form deox check prints; a FAIL with no error of
// its own, or one whose count says more errors than were read; a skip
// treeSkips does not pin; one it pins that did not come; and a run
// the last line does not close: no summary line (a driver killed
// partway, by a signal, the memory's limit or a timeout, which may
// have said a FAIL first), an exit status that is not the summary's
// (1 for "FAIL: N of M", 0 for "ok:"), or a FAIL summary whose N is
// not the count of FAIL lines read.
func checkTreesLeft(output, root, tree, tg string, code int, fails map[string]bool) (passed, refused []string) {
	type entry struct {
		file, msg, text string
		line            int
	}
	var entries []entry // the errors of the package being read
	counted := -1       // what its "N error(s)" line said, if it came
	failsFile := func(f string) bool {
		for p := f; p != "." && p != "/" && p != ""; p = filepath.ToSlash(filepath.Dir(p)) {
			if fails[p] {
				return true
			}
		}
		return false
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
	missingHeader := regexp.MustCompile(`^cannot import "([^"]+\.h)": no header `)
	// closePackage sorts the errors read since the last package line.
	closePackage := func(result, pkg string) {
		if result == "FAIL" && len(entries) == 0 {
			refused = append(refused, fmt.Sprintf("FAIL  %s, with no error of its own", pkg))
		}
		if counted >= 0 && counted != len(entries) {
			refused = append(refused, fmt.Sprintf("%s: %d error(s) said, %d read", pkg, counted, len(entries)))
		}
		headers := map[string][2]string{}
		for _, e := range entries {
			if m := missingHeader.FindStringSubmatch(e.msg); m != nil {
				headers[e.file] = [2]string{m[1], strings.TrimSuffix(filepath.Base(m[1]), ".h")}
			}
		}
		for _, e := range entries {
			switch h, ok := headers[e.file]; {
			case failsFile(e.file):
				pass(e.file, fmt.Sprintf("%s: passed over: a docs program that must not check (fails=)", e.file))
			case strings.Contains(e.msg, " is not in the module cache"):
				pass(e.file, fmt.Sprintf("%s: passed over for %s: a module it needs is not in this host's cache", e.file, tg))
			case ok && (missingHeader.MatchString(e.msg) || headerCascade(root, e.file, e.line, e.msg, h[1])):
				pass(e.file, fmt.Sprintf("%s: passed over for %s: %s is not on this host", e.file, tg, h[0]))
			case strings.HasSuffix(e.file, ".h (as deox)") && strings.HasPrefix(e.file, "/") && tg != target.Host().String():
				pass(e.file, fmt.Sprintf("%s: passed over for %s: this host's C header, whose layout is the host's", strings.TrimSuffix(e.file, " (as deox)"), tg))
			case notFor(e.file) != "":
				pass(e.file, fmt.Sprintf("%s: passed over for %s: %s", e.file, tg, notFor(e.file)))
			default:
				refused = append(refused, e.text)
			}
		}
		entries, counted = nil, -1
	}
	skipped := map[string]bool{}
	failed := 0      // the FAIL lines read
	summary := false // the last line was read
	sumFailed := -1  // its N, for a FAIL summary
	for _, line := range strings.Split(strings.TrimRight(output, "\n"), "\n") {
		if m := checkTreeLine.FindStringSubmatch(line); m != nil {
			file := m[1]
			if rel, err := filepath.Rel(root, file); err == nil && !strings.HasPrefix(rel, "..") {
				file = filepath.ToSlash(rel)
			}
			n, _ := strconv.Atoi(m[2])
			entries = append(entries, entry{file, m[3], line, n})
			continue
		}
		if len(entries) > 0 && counted < 0 && (strings.HasPrefix(line, " ") || line == "1 error generated.") {
			entries[len(entries)-1].text += "\n" + line
			continue
		}
		if m := checkTreeCount.FindStringSubmatch(line); m != nil && counted < 0 {
			counted, _ = strconv.Atoi(m[1])
			continue
		}
		if m := checkTreePackage.FindStringSubmatch(line); m != nil {
			if m[1] == "FAIL" {
				failed++
			}
			closePackage(m[1], strings.TrimPrefix(m[2], "./"))
			continue
		}
		if m := checkTreeSkip.FindStringSubmatch(line); m != nil && m[2] == tg {
			pkg := strings.TrimPrefix(m[1], "./")
			skipped[pkg] = true
			if r, ok := treeSkipFor(pkg, tg); ok {
				pass("skip "+pkg, fmt.Sprintf("%s: not built for %s: %s", pkg, tg, r))
			} else {
				refused = append(refused, fmt.Sprintf("%s is not built for %s, and treeSkips does not say it may not be", pkg, tg))
			}
			continue
		}
		if line == "" {
			continue
		}
		if m := checkTreeSummary.FindStringSubmatch(line); m != nil && (m[1] == tg || m[3] == tg) && !summary {
			summary = true
			if m[2] != "" {
				sumFailed, _ = strconv.Atoi(m[2])
			}
			continue
		}
		refused = append(refused, "a line deox check does not print: "+line)
	}
	if len(entries) > 0 {
		closePackage("", "the last package")
	}
	switch {
	case !summary:
		refused = append(refused, fmt.Sprintf("exit %d with no summary line: the run was cut short", code))
	case sumFailed >= 0 && code != 1:
		refused = append(refused, fmt.Sprintf("exit %d after a FAIL summary", code))
	case sumFailed < 0 && code != 0:
		refused = append(refused, fmt.Sprintf("exit %d after an ok summary", code))
	case sumFailed >= 0 && sumFailed != failed:
		refused = append(refused, fmt.Sprintf("the summary says %d packages failed, and %d FAIL lines were read", sumFailed, failed))
	case sumFailed < 0 && failed > 0:
		refused = append(refused, fmt.Sprintf("an ok summary after %d FAIL lines", failed))
	}
	for _, s := range treeSkips {
		if _, ok := treeSkipFor(s.pkg, tg); ok && strings.HasPrefix(s.pkg, tree+"/") && !skipped[s.pkg] {
			refused = append(refused, fmt.Sprintf("%s: treeSkips says it is not built for %s, and it was checked", s.pkg, tg))
		}
	}
	sort.Strings(passed)
	return passed, refused
}

// invalidType matches the invalid type as the checker prints it in a
// message, inside another type or as a value's: "(invalid, invalid)",
// "*mut invalid", "of type invalid", "[invalid]", "invalid has no
// method key". The bare word is not enough: the lexer's own errors say
// "invalid \x escape" and "invalid \u escape", which are real errors of
// the file (syntax's and rename's reviews, rename's probe at a43af32a8).
var invalidType = regexp.MustCompile(`(\(|\[|\*|, |mut |type |of )invalid\b|\binvalid( has no\b|[,)\]])`)

// headerCascade says whether an error at file:line, in a file whose own
// import of a C header failed on this host, follows from that import,
// binding being the name the header would have had (#2370's red: CI's
// runner has no SDL3). It does when it names the binding, as llamacpp's
// "undefined: llama" do; when it names the invalid type, which every
// name the header would have given becomes (grid's "cannot use a value
// of type (invalid, invalid)", "invalid has no method key"), in the
// forms invalidType knows; or when the line it is
// on names the binding (grid's "expected a type argument" in
// ffi.as_ptr[SDL.SDL_KeyboardEvent]). Any other error of the file is
// its own, and refused.
func headerCascade(root, file string, line int, msg, binding string) bool {
	word := regexp.MustCompile(`\b` + regexp.QuoteMeta(binding) + `\b`)
	if word.MatchString(msg) || invalidType.MatchString(msg) {
		return true
	}
	src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
	if err != nil {
		return false
	}
	lines := strings.Split(string(src), "\n")
	return line >= 1 && line <= len(lines) && word.MatchString(lines[line-1])
}

// treeSkipFor is treeSkips' reason pkg is not built for tg, if it pins
// that.
func treeSkipFor(pkg, tg string) (string, bool) {
	for _, s := range treeSkips {
		if s.pkg != pkg {
			continue
		}
		if s.targets == nil {
			return s.reason, true
		}
		for _, x := range s.targets {
			if x == tg {
				return s.reason, true
			}
		}
	}
	return "", false
}

// TestCheckTreesLeft: what TestCheckTrees passes over, and that each
// way a failure could go unseen is refused (#2344): a real error beside
// llamacpp's missing llama.h (syntax's and rename's reviews: an error
// that names something else), a FAIL with no error of its own, a line
// of no form deox check prints (a directory that cannot be read), a
// count that says more errors than were read, a skip treeSkips does
// not pin (a wrong @build), a pinned skip that did not come, and an
// exit status the lines do not account for (syntax's review).
func TestCheckTreesLeft(t *testing.T) {
	root := "/r"
	output := strings.Join([]string{
		`ok    examples/todo`,
		`/r/examples/llamacpp/main.dx:21:1: cannot import "llama.h": no header llama.h, beside the package or where clang looks: <stdin>:1:10: fatal error: 'llama.h' file not found`,
		`    1 | #include <llama.h>`,
		`      |          ^~~~~~~~~`,
		`1 error generated.`,
		`/r/examples/llamacpp/main.dx:27:15: undefined llama`,
		`/r/examples/llamacpp/main.dx:32:27: undefined: llama`,
		`/r/examples/llamacpp/main.dx:40:9: undefined: lama_typo`,
		`4 error(s)`,
		`FAIL  examples/llamacpp`,
		`/r/examples/gtk:0:0: github.com/poolpOrg/deox-gtk at commit 90fc9a2e2 is not in the module cache (/c/mod/x): run deox get`,
		`1 error(s)`,
		`FAIL  examples/gtk`,
		`/usr/include/SDL3/SDL.h (as deox):1060:4: SDL_alignment_test is 8 bytes as C lays it out, and @size(16) says 16`,
		`/r/examples/grid/main.dx:53:12: package runtime has no exported main_thread`,
		`2 error(s)`,
		`FAIL  examples/grid`,
		`skip  examples/chat.dx (not built for wasi/wasm32)`,
		`skip  examples/fetch.dx (not built for wasi/wasm32)`,
		`skip  examples/http.dx (not built for wasi/wasm32)`,
		`skip  examples/kv.dx (not built for wasi/wasm32)`,
		`skip  examples/mk.dx (not built for wasi/wasm32)`,
		`skip  examples/tone.dx (not built for wasi/wasm32)`,
		`/r/examples/sum.dx:3:3: undefined: z`,
		`1 error(s)`,
		`FAIL  ./examples`,
		`skip  examples/mobile/greet (not built for wasi/wasm32)`,
		`skip  examples/wrong (not built for wasi/wasm32)`,
		`examples/foo: reading the directory: permission denied`,
		`FAIL  examples/foo`,
		`/r/examples/bar/bar.dx:1:1: undefined: q`,
		`3 error(s)`,
		`FAIL  examples/bar`,
		`FAIL: 6 of 12 packages failed for wasi/wasm32, 2 not built`,
	}, "\n") + "\n"
	passed, refused := checkTreesLeft(output, root, "examples", "wasi/wasm32", 1, nil)
	wantPassed := []string{
		"/usr/include/SDL3/SDL.h: passed over for wasi/wasm32: this host's C header, whose layout is the host's",
		"examples/chat.dx: not built for wasi/wasm32: std/net is not built for wasi",
		"examples/fetch.dx: not built for wasi/wasm32: std/net/http is not built for wasi",
		"examples/grid/main.dx: passed over for wasi/wasm32: SDL3 and runtime.main_thread are not on wasi",
		"examples/gtk: passed over for wasi/wasm32: a module it needs is not in this host's cache",
		"examples/http.dx: not built for wasi/wasm32: std/net/http is not built for wasi",
		"examples/kv.dx: not built for wasi/wasm32: std/net is not built for wasi",
		"examples/llamacpp/main.dx: passed over for wasi/wasm32: llama.h is not on this host",
		"examples/mk.dx: not built for wasi/wasm32: std/os/process is not built for wasi",
		"examples/mobile/greet: not built for wasi/wasm32: an export is JavaScript's there and may not park, as total's scope does",
		"examples/tone.dx: not built for wasi/wasm32: std/audio is not built for wasi",
	}
	if strings.Join(passed, "\n") != strings.Join(wantPassed, "\n") {
		t.Errorf("passed:\n%s\nwant:\n%s", strings.Join(passed, "\n"), strings.Join(wantPassed, "\n"))
	}
	wantRefused := []string{
		"/r/examples/llamacpp/main.dx:40:9: undefined: lama_typo",
		"/r/examples/sum.dx:3:3: undefined: z",
		"examples/wrong is not built for wasi/wasm32, and treeSkips does not say it may not be",
		"a line deox check does not print: examples/foo: reading the directory: permission denied",
		"FAIL  examples/foo, with no error of its own",
		"examples/bar: 3 error(s) said, 1 read",
		"/r/examples/bar/bar.dx:1:1: undefined: q",
		"examples/clap: treeSkips says it is not built for wasi/wasm32, and it was checked",
	}
	if strings.Join(refused, "\n") != strings.Join(wantRefused, "\n") {
		t.Errorf("refused:\n%s\nwant:\n%s", strings.Join(refused, "\n"), strings.Join(wantRefused, "\n"))
	}
	// The docs' fails= programs, a file and a directory of them, on wasi,
	// where treeSkips pins no docs program.
	fails := map[string]bool{"docs/reference/code/mistakes/m1.dx": true, "docs/course/code/11_relay": true}
	passed, refused = checkTreesLeft("/r/docs/reference/code/mistakes/m1.dx:3:5: cannot assign to x\n/r/docs/course/code/11_relay/relay.dx:4:1: undefined: y\n2 error(s)\nFAIL  docs/x\nFAIL: 1 of 1 packages failed for wasi/wasm32, 0 not built\n", root, "docs", "wasi/wasm32", 1, fails)
	if len(passed) != 2 || len(refused) != 0 {
		t.Errorf("the docs' fails= programs: passed %q, refused %q", passed, refused)
	}
	// The host's own target reads its header as it is: an error there
	// is refused, and a treeNotFor file is refused on another target.
	if _, refused := checkTreesLeft("/usr/include/SDL3/SDL.h (as deox):1:1: bad\n1 error(s)\nFAIL  examples/grid\nFAIL: 1 of 1 packages failed for "+target.Host().String()+", 0 not built\n", root, "examples", target.Host().String(), 1, nil); len(refused) != 1 {
		t.Errorf("the host's header read for the host: refused %q, want it alone", refused)
	}
	if _, refused := checkTreesLeft("/r/examples/chat.dx:1:1: bad\n1 error(s)\nFAIL  ./examples\nFAIL: 1 of 1 packages failed for linux/arm, 0 not built\n", root, "examples", "linux/arm", 1, nil); len(refused) != 2 {
		t.Errorf("examples/chat.dx on linux/arm: refused %q, want it and clap's pinned skip", refused)
	}
	// grid on a host with no SDL3 (#2370's red, CI's lines at
	// eb76af937), read against the tree's examples/grid/main.dx: the
	// errors that follow from the failed import pass, by the binding in
	// the message (59), by the invalid type (82, 156, 157) or by a line
	// that names SDL (101, 105); a real error of the file on a line that
	// does not (50), the lexer's escape error there among them, is still
	// refused.
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	grid := strings.Join([]string{
		repo + `/examples/grid/main.dx:14:1: cannot import "SDL3/SDL.h": no header SDL3/SDL.h, beside the package or where clang looks: <stdin>:1:10: fatal error: 'SDL3/SDL.h' file not found`,
		repo + `/examples/grid/main.dx:59:34: undefined SDL`,
		repo + `/examples/grid/main.dx:82:16: cannot use a value of type (invalid, invalid) as (*mut invalid, *mut invalid) in return`,
		repo + `/examples/grid/main.dx:101:60: expected a type argument`,
		repo + `/examples/grid/main.dx:105:100: invalid has no method key`,
		repo + `/examples/grid/main.dx:157:15: invalid has no method down`,
		repo + `/examples/grid/main.dx:50:13: undefined: exitt`,
		repo + `/examples/grid/main.dx:50:20: invalid \x escape`,
		`8 error(s)`,
		`FAIL  examples/grid`,
		`FAIL: 1 of 1 packages failed for linux/amd64, 0 not built`,
	}, "\n") + "\n"
	passed, refused = checkTreesLeft(grid, repo, "examples", "linux/amd64", 1, nil)
	if strings.Join(passed, "\n") != "examples/grid/main.dx: passed over for linux/amd64: SDL3/SDL.h is not on this host" {
		t.Errorf("grid with no SDL3: passed %q", passed)
	}
	if strings.Join(refused, "\n") != repo+"/examples/grid/main.dx:50:13: undefined: exitt\n"+repo+"/examples/grid/main.dx:50:20: invalid \\x escape" {
		t.Errorf("grid with no SDL3: refused %q, want line 50's two errors, the lexer's escape among them", refused)
	}
	// The last line closes the run (rename's and the leader's reviews):
	// a driver killed after llamacpp's FAIL, which is passed over, and
	// one that died saying nothing; an exit status that is not the
	// summary's; a FAIL summary whose count is not the FAIL lines read;
	// and a clean run.
	llama := "/r/examples/llamacpp/main.dx:21:1: cannot import \"llama.h\": no header llama.h, beside the package or where clang looks\n1 error(s)\nFAIL  examples/llamacpp\n"
	clap := "skip  examples/clap (not built for linux/arm)\n"
	for _, c := range []struct {
		name, output string
		code         int
		want         string
	}{
		{"a run killed after a FAIL", llama + clap, -1, "exit -1 with no summary line: the run was cut short"},
		{"a run that said nothing", clap, 2, "exit 2 with no summary line: the run was cut short"},
		{"exit 0 after a FAIL summary", llama + clap + "FAIL: 1 of 3 packages failed for linux/arm, 1 not built\n", 0, "exit 0 after a FAIL summary"},
		{"a FAIL summary of more packages than FAILs", llama + clap + "FAIL: 2 of 3 packages failed for linux/arm, 1 not built\n", 1, "the summary says 2 packages failed, and 1 FAIL lines were read"},
		{"a clean run", "ok    examples/todo\n" + clap + "ok: 1 packages for linux/arm, 1 not built\n", 0, ""},
	} {
		if _, refused := checkTreesLeft(c.output, root, "examples", "linux/arm", c.code, nil); strings.Join(refused, "\n") != c.want {
			t.Errorf("%s: refused %q, want %q", c.name, refused, c.want)
		}
	}
}
