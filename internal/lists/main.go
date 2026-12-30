// Command lists writes the two lists that every pull request used to
// edit by hand: the table of design sketches in docs/README.md and the
// list of standard packages in SPEC.md §8.2. Each is made from the
// files it lists, so a pull request that adds a sketch or a package
// changes only that file and runs this:
//
//	go run ./internal/lists
//
// It rewrites only what lies between a file's markers,
//
//	<!-- generated: NAME, by go run ./internal/lists; do not edit -->
//	...
//	<!-- end generated: NAME -->
//
// and `go test ./internal/lists`, in the prose job, fails when either
// section is not what it would write.
//
// A sketch is a docs/*.md file whose title is "# Topic: a design
// sketch". Its row is the topic, linked; the issue its `Issue:` line
// names; the first sentence of its `Status:` line; and how many of the
// steps under "How it would be built" have a *Done* paragraph, and how
// many a *Deferred* or a *Dropped* one. A package is a directory of std/ that holds a
// .dx file other than a test, outside internal/ and testdata/, and its
// line is its import path and the first sentence of its overview, the
// comment that opens the file named after the package or else the
// first file that has one, as `deox doc` reads it.
//
// Rows are sorted by file name and by import path, so two pull
// requests that each add one touch different lines of the section and
// merge cleanly, unless their rows are neighbours.
//
// A third, in scripts/std-platforms.txt, is for scripts/ci-changes.sh,
// which has no Go where it runs: every .dx file of std, a line each,
// and the targets of the platform jobs a build for which takes it, as
// the checker decides (its name's system and architecture, and its
// @build conditions). Unlike the other two it is held current on a
// pull request too (TestStdPlatformsAreCurrent, and the quick tier's
// lint part), since a pull request's own jobs are chosen by it; a pull
// request writes it alone, with
//
//	go run ./internal/lists platforms
package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
)

func main() {
	changed, err := write(".", os.Args[1:]...)
	if err != nil {
		fmt.Fprintln(os.Stderr, "lists:", err)
		os.Exit(1)
	}
	for _, f := range changed {
		fmt.Println("wrote", f)
	}
}

// A section is one generated list: the file it lives in, the name of
// its markers, and how its body is made from the tree at root.
type section struct {
	file string
	name string
	make func(root string) (string, error)
}

var sections = []section{
	{"docs/README.md", "sketches", sketches},
	{"SPEC.md", "packages", packages},
	{"scripts/std-platforms.txt", "platforms", platforms},
}

// platformTargets: the host a pull request's quick tier tests on, then
// the targets of the jobs ci-changes.sh runs by what a file is built
// for (arm64, android, ios, windows_cross). A change ci-changes.sh
// reads is the file's line naming one of the four and not the host, or
// the host and not it.
var platformTargets = []string{"linux/amd64", "linux/arm64", "android/arm64", "ios/arm64", "windows/amd64"}

// platforms makes scripts/std-platforms.txt's section: each .dx file
// under std/, sorted by path, and the platformTargets that build it, in
// that order; "-" when none does.
func platforms(root string) (string, error) {
	var targets []target.Target
	for _, s := range platformTargets {
		t, err := target.Parse(s)
		if err != nil {
			return "", err
		}
		targets = append(targets, t)
	}
	var files []string
	err := filepath.WalkDir(filepath.Join(root, "std"), func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".dx") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	var lines []string
	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return "", err
		}
		line := filepath.ToSlash(rel)
		n := 0
		for i, t := range targets {
			if checker.FileBuiltFor(t, path, src) {
				line += " " + platformTargets[i]
				n++
			}
		}
		if n == 0 {
			line += " -"
		}
		lines = append(lines, line)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n") + "\n", nil
}

// write rewrites the sections under root that names names, every one
// when it names none, and returns the files it changed. A pull request
// writes "platforms" alone: the other two are main's to write.
func write(root string, names ...string) ([]string, error) {
	for _, n := range names {
		found := false
		for _, s := range sections {
			found = found || s.name == n
		}
		if !found {
			return nil, fmt.Errorf("no section %q: sketches, packages or platforms", n)
		}
	}
	var changed []string
	for _, s := range sections {
		if len(names) > 0 && !contains(names, s.name) {
			continue
		}
		path := filepath.Join(root, s.file)
		old, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		body, err := s.make(root)
		if err != nil {
			return nil, err
		}
		updated, err := replace(old, s.name, body)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", s.file, err)
		}
		if !bytes.Equal(old, updated) {
			if err := os.WriteFile(path, updated, 0o644); err != nil {
				return nil, err
			}
			changed = append(changed, s.file)
		}
	}
	return changed, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func markers(name string) (string, string) {
	return "<!-- generated: " + name + ", by go run ./internal/lists; do not edit -->\n",
		"<!-- end generated: " + name + " -->\n"
}

// replace puts body between the markers of name in text.
func replace(text []byte, name, body string) ([]byte, error) {
	begin, end := markers(name)
	i := bytes.Index(text, []byte(begin))
	if i < 0 {
		return nil, fmt.Errorf("no line %q", strings.TrimSpace(begin))
	}
	start := i + len(begin)
	j := bytes.Index(text[start:], []byte(end))
	if j < 0 {
		return nil, fmt.Errorf("no line %q after its opening marker", strings.TrimSpace(end))
	}
	var out bytes.Buffer
	out.Write(text[:start])
	out.WriteString(body)
	out.Write(text[start+j:])
	return out.Bytes(), nil
}

// current returns what lies between the markers of name in text.
func current(text []byte, name string) (string, bool) {
	begin, end := markers(name)
	_, rest, ok := bytes.Cut(text, []byte(begin))
	if !ok {
		return "", false
	}
	body, _, ok := bytes.Cut(rest, []byte(end))
	return string(body), ok
}

var (
	sketchTitle = regexp.MustCompile(`^# (.+): a design sketch\n`)
	issueLine   = regexp.MustCompile(`(?m)^Issue: \[#([0-9]+)\]\(https://github\.com/poolpOrg/deox/issues/([0-9]+)\)\.?$`)
	stepLine    = regexp.MustCompile(`^([0-9]+)\. `)
	doneLine    = regexp.MustCompile(`^\s+\*Done\b`)
	deferLine   = regexp.MustCompile(`^\s+\*Deferred\b`)
	dropLine    = regexp.MustCompile(`^[0-9]+\. \*Dropped\b|^\s+\*Dropped\b`)
)

func sketches(root string) (string, error) {
	paths, err := filepath.Glob(filepath.Join(root, "docs", "*.md"))
	if err != nil {
		return "", err
	}
	sort.Strings(paths)
	var sb strings.Builder
	sb.WriteString("| Sketch | Issue | Status | Steps done |\n|---|---|---|---|\n")
	for _, path := range paths {
		src, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		text := string(src)
		m := sketchTitle.FindStringSubmatch(text)
		if m == nil {
			continue
		}
		name := filepath.Base(path)
		status, err := statusOf(text)
		if err != nil {
			return "", fmt.Errorf("docs/%s: %w", name, err)
		}
		issue := ""
		if im := issueLine.FindStringSubmatch(text); im != nil {
			if im[1] != im[2] {
				return "", fmt.Errorf("docs/%s: its Issue line names #%s and links #%s", name, im[1], im[2])
			}
			issue = fmt.Sprintf("[#%s](https://github.com/poolpOrg/deox/issues/%s)", im[1], im[1])
		}
		fmt.Fprintf(&sb, "| [%s](%s) | %s | %s | %s |\n", cell(m[1]), name, issue, cell(status), steps(text))
	}
	return sb.String(), nil
}

// statusOf is the first sentence of the sketch's Status line, without
// the word Status.
func statusOf(text string) (string, error) {
	for _, para := range strings.Split(text, "\n\n") {
		if rest, ok := strings.CutPrefix(para, "Status: "); ok {
			return firstSentence(rest), nil
		}
	}
	return "", fmt.Errorf("no Status: line opens a paragraph")
}

// steps counts the numbered steps of "How it would be built" and those
// of them that have a *Done*, a *Deferred* or a *Dropped* paragraph.
func steps(text string) string {
	_, rest, ok := strings.Cut(text, "\n## How it would be built\n")
	if !ok {
		return ""
	}
	if i := strings.Index(rest, "\n## "); i >= 0 {
		rest = rest[:i]
	}
	total, done, deferred, dropped := 0, 0, 0, 0
	state := ""
	count := func() {
		switch state {
		case "done":
			done++
		case "deferred":
			deferred++
		case "dropped":
			dropped++
		}
	}
	for _, line := range strings.Split(rest, "\n") {
		switch {
		case stepLine.MatchString(line):
			count()
			total++
			state = "open"
			if dropLine.MatchString(line) {
				state = "dropped"
			}
		case state == "open" && doneLine.MatchString(line):
			state = "done"
		case state == "open" && deferLine.MatchString(line):
			state = "deferred"
		case state == "open" && dropLine.MatchString(line):
			state = "dropped"
		}
	}
	count()
	if total == 0 {
		return ""
	}
	s := fmt.Sprintf("%d of %d", done, total)
	if deferred > 0 {
		s += fmt.Sprintf(", %d deferred", deferred)
	}
	if dropped > 0 {
		s += fmt.Sprintf(", %d dropped", dropped)
	}
	return s
}

func packages(root string) (string, error) {
	std := filepath.Join(root, "std")
	dirs := map[string][]string{}
	err := filepath.WalkDir(std, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "internal" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".dx") && !strings.HasSuffix(d.Name(), "_test.dx") {
			dir := filepath.Dir(path)
			dirs[dir] = append(dirs[dir], d.Name())
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	var paths []string
	for dir := range dirs {
		rel, err := filepath.Rel(std, dir)
		if err != nil {
			return "", err
		}
		paths = append(paths, filepath.ToSlash(rel))
	}
	sort.Strings(paths)
	var sb strings.Builder
	for _, p := range paths {
		dir := filepath.Join(std, filepath.FromSlash(p))
		synopsis, err := synopsisOf(dir, dirs[dir])
		if err != nil {
			return "", err
		}
		if synopsis == "" {
			return "", fmt.Errorf("std/%s: no file opens with a comment that says what the package is", p)
		}
		fmt.Fprintf(&sb, "- `%s`: %s\n", p, synopsis)
	}
	return sb.String(), nil
}

// synopsisOf reads a package's overview as internal/doc does: the file
// named after the directory first, then the others in name order, each
// one's opening `//` comment; the first sentence of the first.
func synopsisOf(dir string, names []string) (string, error) {
	base := filepath.Base(dir) + ".dx"
	sort.SliceStable(names, func(i, j int) bool {
		if (names[i] == base) != (names[j] == base) {
			return names[i] == base
		}
		return names[i] < names[j]
	})
	for _, name := range names {
		src, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return "", err
		}
		if o := overview(string(src)); o != "" {
			return firstSentence(o), nil
		}
	}
	return "", nil
}

// overview is the `//` comment that opens a file, up to its first
// blank comment line: its first paragraph. A script's #! line is
// passed over.
func overview(src string) string {
	lines := strings.Split(src, "\n")
	if len(lines) > 0 && strings.HasPrefix(lines[0], "#!") {
		lines = lines[1:]
	}
	var para []string
	for _, line := range lines {
		text, ok := strings.CutPrefix(line, "//")
		if !ok {
			break
		}
		text = strings.TrimSpace(text)
		if text == "" {
			if len(para) > 0 {
				break
			}
			continue
		}
		para = append(para, text)
	}
	return strings.Join(para, " ")
}

// firstSentence is text up to and with its first full stop that ends
// it or is followed by a space, on one line, as internal/doc's
// Synopsis has it.
func firstSentence(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	for i := 0; i < len(text); i++ {
		if text[i] == '.' && (i+1 == len(text) || text[i+1] == ' ') {
			return text[:i+1]
		}
	}
	return text
}

// cell keeps a table cell in its column.
func cell(s string) string {
	return strings.ReplaceAll(s, "|", `\|`)
}
