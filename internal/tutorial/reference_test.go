package tutorial

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/doc"
	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/token"
)

// referencePage is the page agents are given (docs/agent-reference.md).
const referencePage = docsRoot + "/reference.md"

// libraryLists names the declarations each library block of the page
// shows, one "PKG: NAME..." line per block, so that the page holds only
// a short marker and its readers pay for no list of names twice.
const libraryLists = docsRoot + "/reference/library.txt"

// howToShow is what a failure tells the lane that changes the library
// section: where the names are, and what rewrites the blocks.
const howToShow = "the names a block shows are its package's line in " + libraryLists + " (\"PKG: NAME...\"); edit that line, then go test ./internal/tutorial -run TestReferenceLibrary -update rewrites the block under <!-- std PKG --> on the page"

// referenceBudget is the core's size in bytes: about fifteen pages
// (docs/core-and-chapters.md), and some fourteen thousand tokens at
// 3.5 bytes a token, a ratio to be measured by the eval. The features
// most programs never use are in the chapters, under their own budget.
const referenceBudget = 50_000

// referenceMargin is the room the page keeps under its budget: two
// changes that each fit, merged together, still fit (#1179).
const referenceMargin = 40

// stdOnlyAttributes are refused outside the standard library, where
// they declare its builtin types; a program never writes them.
var stdOnlyAttributes = map[string]bool{"builtin": true, "shareable": true, "copyable": true, "ct": true}

func readReference(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(referencePage)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestReferenceBudget(t *testing.T) {
	n := len(readReference(t))
	switch left := referenceBudget - n; {
	case left < 0:
		t.Errorf("%s is %d bytes, over its budget of %d: cut what no task needs before adding", referencePage, n, referenceBudget)
	case left < referenceMargin:
		t.Errorf("%s is %d bytes, %d left under its budget of %d, less than the margin of %d: trim before merging", referencePage, n, left, referenceBudget, referenceMargin)
	default:
		t.Logf("%s: %d bytes, %d left", referencePage, n, left)
	}
}

var (
	refSpan   = regexp.MustCompile("`[^`]+`")
	fence     = regexp.MustCompile("(?s)```[^\n]*\n.*?```")
	word      = regexp.MustCompile(`@?[A-Za-z_][A-Za-z0-9_]*`)
	specPoint = regexp.MustCompile(`(SPEC|SYNTAX) §(\d+[a-z]?(?:\.\d+)*)`)
)

// TestReferenceClosedSets holds the page to naming, in code, every
// keyword, and every attribute a program may write but those a chapter
// of the reference teaches (docs/core-and-chapters.md), which the
// chapter names instead.
func TestReferenceClosedSets(t *testing.T) {
	page := readReference(t)
	inCode := codeWords(page)
	chapters, err := filepath.Glob(docsRoot + "/chapters/*.md")
	if err != nil {
		t.Fatal(err)
	}
	inChapter := map[string]bool{}
	for _, f := range chapters {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for w := range codeWords(string(data)) {
			inChapter[w] = true
		}
	}
	for _, k := range token.Words() {
		if !inCode[k] {
			t.Errorf("%s does not name the keyword %s in code", referencePage, k)
		}
	}
	for _, a := range checker.Attributes() {
		if !stdOnlyAttributes[a] && !inCode["@"+a] && !inChapter["@"+a] {
			t.Errorf("neither %s nor a chapter names the attribute @%s in code", referencePage, a)
		}
	}
}

// codeWords are the words of a page's code blocks and code spans.
func codeWords(page string) map[string]bool {
	words := map[string]bool{}
	blocks := fence.FindAllString(page, -1)
	spans := refSpan.FindAllString(fence.ReplaceAllString(page, ""), -1)
	for _, code := range append(blocks, spans...) {
		for _, w := range word.FindAllString(code, -1) {
			words[w] = true
		}
	}
	return words
}

// TestReferencePointers checks that every "SPEC §n" and "SYNTAX §n" of
// the page names a heading of that document.
func TestReferencePointers(t *testing.T) {
	if checkPointers(t, referencePage, readReference(t)) == 0 {
		t.Errorf("%s points at no section of SPEC or SYNTAX: the pattern no longer matches", referencePage)
	}
}

// specHeadings are the section numbers of SPEC.md's and SYNTAX.md's
// headings, by document.
func specHeadings(t *testing.T) map[string]map[string]bool {
	t.Helper()
	headings := map[string]map[string]bool{}
	for _, doc := range []string{"SPEC", "SYNTAX"} {
		data, err := os.ReadFile("../../" + doc + ".md")
		if err != nil {
			t.Fatal(err)
		}
		headings[doc] = map[string]bool{}
		for _, line := range strings.Split(string(data), "\n") {
			if !strings.HasPrefix(line, "#") {
				continue
			}
			fields := strings.Fields(strings.TrimLeft(line, "#"))
			if len(fields) > 0 {
				headings[doc][strings.TrimSuffix(fields[0], ".")] = true
			}
		}
	}
	return headings
}

// checkPointers reports each "SPEC §n" or "SYNTAX §n" of a page that
// names no heading, and returns how many the page has.
func checkPointers(t *testing.T, name, page string) int {
	t.Helper()
	headings := specHeadings(t)
	n := 0
	for _, m := range specPoint.FindAllStringSubmatch(page, -1) {
		n++
		if !headings[m[1]][m[2]] {
			t.Errorf("%s points at %s, which %s.md has no heading for", name, m[0], m[1])
		}
	}
	return n
}

// chapterBudget is a chapter's size in bytes (docs/core-and-chapters.md):
// a page a user reads when they first meet the feature.
const chapterBudget = 12_000

// chapterLink is a link from the core to a chapter.
var chapterLink = regexp.MustCompile(`\(chapters/([a-z0-9-]+)\.md\)`)

// TestChapters holds each chapter under docs/chapters/ to its budget
// and to pointers that name a section, and the core to listing every
// chapter that exists and no other. The chapters' programs and errors
// are checked with every other page's, by TestBlocks.
func TestChapters(t *testing.T) {
	files, err := filepath.Glob(docsRoot + "/chapters/*.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("no chapter under %s/chapters", docsRoot)
	}
	listed := map[string]bool{}
	for _, m := range chapterLink.FindAllStringSubmatch(readReference(t), -1) {
		listed[m[1]] = true
	}
	exists := map[string]bool{}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".md")
		exists[name] = true
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if n := len(data); n > chapterBudget {
			t.Errorf("%s is %d bytes, over a chapter's budget of %d", f, n, chapterBudget)
		}
		checkPointers(t, f, string(data))
		if !listed[name] {
			t.Errorf("%s is not listed in %s: add a line (chapters/%s.md) to its list of chapters", f, referencePage, name)
		}
	}
	for name := range listed {
		if !exists[name] {
			t.Errorf("%s lists chapters/%s.md, which does not exist", referencePage, name)
		}
	}
}

// libraryBlock is a marker naming a standard package and the block under
// it, which `deox doc -brief PKG NAME...` writes for the names the
// package's line of libraryLists gives.
var libraryBlock = regexp.MustCompile("(?s)<!-- std ([^ :>]+) -->\n```text\n(.*?)```\n")

// readLibraryLists reads libraryLists: each line that is not blank and
// does not start with # is "PKG: NAME...".
func readLibraryLists(text string) (map[string][]string, []string) {
	lists := map[string][]string{}
	var problems []string
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		pkg, names, ok := strings.Cut(line, ":")
		pkg = strings.TrimSpace(pkg)
		switch {
		case !ok || pkg == "" || strings.ContainsAny(pkg, " \t"):
			problems = append(problems, fmt.Sprintf("%s:%d is not \"PKG: NAME...\"", libraryLists, i+1))
		case lists[pkg] != nil:
			problems = append(problems, fmt.Sprintf("%s:%d: a second line for %s; one block, one line", libraryLists, i+1, pkg))
		default:
			lists[pkg] = strings.Fields(names)
		}
	}
	return lists, problems
}

// regenerateLibrary returns the page with every library block as
// `deox doc -brief` writes it for the names lists gives, the packages
// whose blocks differed, and what went wrong: a marker without a line,
// a line without a marker, or a package or a name the library does not
// have.
func regenerateLibrary(page string, lists map[string][]string) (out string, markers int, stale, problems []string) {
	used := map[string]bool{}
	out = libraryBlock.ReplaceAllStringFunc(page, func(m string) string {
		markers++
		sub := libraryBlock.FindStringSubmatch(m)
		pkg, shown := sub[1], sub[2]
		names, ok := lists[pkg]
		if !ok {
			problems = append(problems, fmt.Sprintf("<!-- std %s --> has no line in %s: add \"%s: NAME...\" there", pkg, libraryLists, pkg))
			return m
		}
		used[pkg] = true
		p, err := doc.Build(filepath.Join("../../std", filepath.FromSlash(pkg)), doc.Options{ImportPath: pkg, StdRoot: "../../std", Target: target.Target{OS: "linux", Arch: "amd64"}})
		if err != nil {
			problems = append(problems, fmt.Sprintf("std %s: %v", pkg, err))
			return m
		}
		var sb strings.Builder
		if err := doc.WriteBrief(&sb, p, names); err != nil {
			problems = append(problems, err.Error()+": take the name out of "+pkg+"'s line in "+libraryLists+", or name what replaced it")
			return m
		}
		if sb.String() == shown {
			return m
		}
		stale = append(stale, pkg)
		return strings.Replace(m, "```text\n"+shown, "```text\n"+sb.String(), 1)
	})
	for pkg := range lists {
		if !used[pkg] {
			problems = append(problems, fmt.Sprintf("%s has a line for %s and the page no <!-- std %s --> marker: add the marker with an empty ```text block, or take the line out", libraryLists, pkg, pkg))
		}
	}
	return out, markers, stale, problems
}

// TestReferenceLibrary regenerates every block of the library section
// from the standard library and fails on a difference, or on a name the
// library no longer declares; -update writes the blocks and logs the
// page's size (-v shows it).
func TestReferenceLibrary(t *testing.T) {
	text, err := os.ReadFile(libraryLists)
	if err != nil {
		t.Fatal(err)
	}
	lists, problems := readLibraryLists(string(text))
	out, markers, stale, more := regenerateLibrary(readReference(t), lists)
	for _, p := range append(problems, more...) {
		t.Errorf("%s: %s (%s)", referencePage, p, howToShow)
	}
	if markers == 0 {
		t.Errorf("%s has no <!-- std PKG --> marker: the pattern no longer matches", referencePage)
	}
	if *update {
		if len(stale) != 0 {
			if err := os.WriteFile(referencePage, []byte(out), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		t.Logf("%s: %d bytes, %d left", referencePage, len(out), referenceBudget-len(out))
		return
	}
	if len(stale) == 0 {
		return
	}
	for _, pkg := range stale {
		t.Errorf("%s: the block under <!-- std %s --> is not what deox doc -brief prints for its line in %s; go test ./internal/tutorial -run TestReferenceLibrary -update rewrites it", referencePage, pkg, libraryLists)
	}
}

// TestReferenceLibraryFails shows the check catching a stale block and
// a name the library does not declare.
func TestReferenceLibraryFails(t *testing.T) {
	page := "<!-- std path -->\n```text\npackage path\nfn base(p: string) -> string\n```\n" +
		"<!-- std strings -->\n```text\n```\n" +
		"<!-- std time -->\n```text\n```\n"
	lists, bad := readLibraryLists("# a comment\npath: base\nstrings: no_such_name\nos: args\nnot a line\npath: dir\n")
	if len(bad) != 2 || !strings.Contains(bad[0], "is not \"PKG: NAME...\"") || !strings.Contains(bad[1], "a second line for path") {
		t.Errorf("a malformed or a second line is not reported: %q", bad)
	}
	out, markers, stale, problems := regenerateLibrary(page, lists)
	if markers != 3 {
		t.Errorf("%d markers, want 3", markers)
	}
	if len(stale) != 1 || stale[0] != "path" || !strings.Contains(out, "fn base(p: string) -> string  // ") {
		t.Errorf("a block without its doc sentence is not stale: %q\n%s", stale, out)
	}
	want := []string{"declares no no_such_name", "<!-- std time --> has no line", "a line for os and the page no <!-- std os --> marker"}
	if len(problems) != len(want) {
		t.Errorf("problems %q, want %d of them", problems, len(want))
	}
	for _, w := range want {
		found := false
		for _, p := range problems {
			found = found || strings.Contains(p, w)
		}
		if !found {
			t.Errorf("%q is not reported: %q", w, problems)
		}
	}
}
