package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestListsAreCurrent fails when a generated section of the tree is not
// what `go run ./internal/lists` would write: a sketch or a package was
// added, renamed or changed without it.
//
// Not on a pull request: two of them that each add a package would each
// change the same lines, and conflict. The lists are brought up to date
// on main after merges, and the test runs there.
func TestListsAreCurrent(t *testing.T) {
	if os.Getenv("GITHUB_EVENT_NAME") == "pull_request" {
		t.Skip("on a pull request: the lists are made on main after it merges")
	}
	root := filepath.Join("..", "..")
	for _, s := range sections {
		text, err := os.ReadFile(filepath.Join(root, s.file))
		if err != nil {
			t.Fatal(err)
		}
		have, ok := current(text, s.name)
		if !ok {
			t.Errorf("%s has no generated section %q between its markers", s.file, s.name)
			continue
		}
		want, err := s.make(root)
		if err != nil {
			t.Errorf("%s: %v", s.file, err)
			continue
		}
		if have != want {
			t.Errorf("%s: the %s section is not what the files it lists say; run\n\n\tgo run ./internal/lists\n\nfrom the repository's root and commit what it writes.\n%s",
				s.file, s.name, firstDifference(have, want))
		}
	}
}

// TestStdPlatformsAreCurrent: scripts/std-platforms.txt is what
// `go run ./internal/lists` would write, on a pull request too, unlike
// the lists of TestListsAreCurrent: ci-changes.sh chooses the pull
// request's platform jobs by it, so a stale line would skip the job
// the change needs. A line two pull requests both change conflicts,
// which is the point; a file each adds is a line of its own.
func TestStdPlatformsAreCurrent(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, s := range sections {
		if s.name != "platforms" {
			continue
		}
		text, err := os.ReadFile(filepath.Join(root, s.file))
		if err != nil {
			t.Fatal(err)
		}
		have, ok := current(text, s.name)
		if !ok {
			t.Fatalf("%s has no generated section %q between its markers", s.file, s.name)
		}
		want, err := s.make(root)
		if err != nil {
			t.Fatal(err)
		}
		if have != want {
			t.Errorf("%s is not what std's files say; run\n\n\tgo run ./internal/lists platforms\n\nfrom the repository's root and commit what it writes.\n%s",
				s.file, firstDifference(have, want))
		}
		return
	}
	t.Fatal("no platforms section")
}

// TestListsCanBeMade holds every pull request to what the lists are made
// from, though not to the lists themselves (TestListsAreCurrent, which
// skips on a pull request): each sketch and package the lists would
// show has what its row needs, its title, its Issue and Status lines,
// its package overview, so that the lists written after the merge
// cannot fail on the change.
func TestListsCanBeMade(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, s := range sections {
		if _, err := s.make(root); err != nil {
			t.Errorf("%s's %s section cannot be made: %v", s.file, s.name, err)
		}
	}
}

// firstDifference shows the first line where two sections part.
func firstDifference(have, want string) string {
	h, w := strings.Split(have, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(h) || i < len(w); i++ {
		var a, b string
		if i < len(h) {
			a = h[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if a != b {
			return "first difference, line " + strconv.Itoa(i+1) + " of the section:\n  has:   " + a + "\n  wants: " + b
		}
	}
	return ""
}

func TestReplace(t *testing.T) {
	begin, end := markers("x")
	text := "before\n" + begin + "old\nrows\n" + end + "after\n"
	got, err := replace([]byte(text), "x", "new\n")
	if err != nil {
		t.Fatal(err)
	}
	if want := "before\n" + begin + "new\n" + end + "after\n"; string(got) != want {
		t.Errorf("replace = %q, want %q", got, want)
	}
	if _, err := replace([]byte("no markers\n"), "x", ""); err == nil {
		t.Error("replace found markers in a text without them")
	}
	if _, err := replace([]byte(begin+"rows\n"), "x", ""); err == nil {
		t.Error("replace took a section with no end marker")
	}
}

func TestSteps(t *testing.T) {
	text := `# T: a design sketch

## How it would be built

1. **One.** Test: it.

   *Done.* It was.
2. **Two.** Test: it.

   *Done,* in a module.
3. *Dropped* (see above). **Three.**
4. **Four.**

   *Deferred.* Until asked.
5. **Five.** Not yet; its test names *Done* in passing,
   on a line that does not start a paragraph.

## Open questions

1. Not a step.
`
	if got, want := steps(text), "2 of 5, 1 deferred, 1 dropped"; got != want {
		t.Errorf("steps = %q, want %q", got, want)
	}
	if got := steps("# T: a design sketch\n\nNo steps.\n"); got != "" {
		t.Errorf("steps of a sketch without the section = %q", got)
	}
}

func TestFirstSentence(t *testing.T) {
	for in, want := range map[string]string{
		"built. Steps 1 to 6 are done.":      "built.",
		"a sketch\nnot a decision. More.":    "a sketch not a decision.",
		"version 1.2 of it, and more. Then.": "version 1.2 of it, and more.",
		"no full stop":                       "no full stop",
		"ends at the end.":                   "ends at the end.",
	} {
		if got := firstSentence(in); got != want {
			t.Errorf("firstSentence(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOverview(t *testing.T) {
	src := "#!/usr/bin/env deox\n// The package. It does\n// things.\n//\n//   example()\nimport \"os\"\n"
	if got, want := overview(src), "The package. It does things."; got != want {
		t.Errorf("overview = %q, want %q", got, want)
	}
	if got := overview("import \"os\"\n// late\n"); got != "" {
		t.Errorf("overview of a file that opens with code = %q", got)
	}
}

func TestSketchRow(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, "docs", name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("b.md", "# Bees | wasps: a design sketch\n\nStatus: built. All of it.\n\nIssue: [#5](https://github.com/poolpOrg/deox/issues/5).\n\n## How it would be built\n\n1. **One.**\n\n   *Done.*\n")
	write("a.md", "# Ants: a design sketch\n\nStatus: a sketch.\n")
	write("notes.md", "# Notes\n\nNot a sketch.\n")
	got, err := sketches(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := "| Sketch | Issue | Status | Steps done |\n|---|---|---|---|\n" +
		"| [Ants](a.md) |  | a sketch. |  |\n" +
		"| [Bees \\| wasps](b.md) | [#5](https://github.com/poolpOrg/deox/issues/5) | built. | 1 of 1 |\n"
	if got != want {
		t.Errorf("sketches =\n%s\nwant\n%s", got, want)
	}
	write("c.md", "# Cats: a design sketch\n\nIssue: [#5](https://github.com/poolpOrg/deox/issues/6).\n")
	if _, err := sketches(dir); err == nil || !strings.Contains(err.Error(), "c.md") {
		t.Errorf("a sketch without a Status line, whose Issue line disagrees with its link: err = %v", err)
	}
}
