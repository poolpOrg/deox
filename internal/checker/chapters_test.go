package checker

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// chapteredFiles are the checker's sources that implement a feature
// with a chapter of the reference (docs/core-and-chapters.md), and the
// chapter: every error they make links to it.
var chapteredFiles = map[string]string{
	"arena.go":   chapterArenas,
	"units.go":   chapterUnits,
	"bits.go":    chapterLayout,
	"layout.go":  chapterLayout,
	"mmio.go":    chapterLayout,
	"wire.go":    chapterLayout,
	"secret.go":  chapterSecrets,
	"ctinstr.go": chapterSecrets,
	"simd.go":    chapterSimd,
	"kernel.go":  chapterKernels,
	"effects.go": chapterEffects,
	"nopanic.go": chapterEffects,
}

// TestErrorChapter checks that an error about a chaptered feature names
// its chapter, which the command line prints after the message.
func TestErrorChapter(t *testing.T) {
	src := "import \"arena\"\n\n@arena struct Cell {\n    n: int\n}\n\nfn main() {\n    let c = Cell{ n: 1 }\n    println(f\"{c.n}\")\n}\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "main.dx")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	_, errs := Check(Config{StdRoot: stdRoot}, path, []byte(src))
	if len(errs) != 1 {
		t.Fatalf("errors %v, want one", errs)
	}
	e := errs[0]
	if e.Chapter != chapterArenas {
		t.Errorf("%v: chapter %q, want %q", e, e.Chapter, chapterArenas)
	}
	if !strings.HasSuffix(e.Error(), "; see docs/chapters/arenas.md") {
		t.Errorf("%q does not end with the chapter", e.Error())
	}
	if strings.Contains(e.Msg, "docs/") {
		t.Errorf("%q names a page in its message as well as in its chapter", e.Msg)
	}
}

var (
	plainError  = regexp.MustCompile(`c\.(errorf|fixf)\(`)
	chapterName = regexp.MustCompile(`(?m)^\s*chapter[A-Z]\w*\s*=\s*"([a-z0-9-]+)"`)
)

// TestChapteredSources holds the sources of a chaptered feature to
// making every error through chapterf with the feature's chapter, no
// message to pointing at a chaptered feature's design sketch, and every
// chapter the checker names to existing.
func TestChapteredSources(t *testing.T) {
	sketches := map[string]string{
		chapterArenas:  "docs/arenas.md",
		chapterUnits:   "docs/units.md",
		chapterLayout:  "docs/layout.md",
		chapterSecrets: "docs/secrets.md",
		chapterSimd:    "docs/simd.md",
		chapterKernels: "docs/gpu.md",
		chapterEffects: "docs/effects.md",
	}
	for file, chapter := range chapteredFiles {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			if plainError.MatchString(line) {
				t.Errorf("%s:%d: an error of %s's feature is made without its chapter: use c.chapterf(%q, ...)", file, i+1, file, chapter)
			}
		}
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(data), "\n") {
			if !plainError.MatchString(line) {
				continue
			}
			for chapter, sketch := range sketches {
				if strings.Contains(line, "("+sketch+")") {
					t.Errorf("%s:%d: an error points at %s; make it with c.chapterf(%q, ...), which links to the chapter", f, i+1, sketch, chapter)
				}
			}
		}
	}
	src, err := os.ReadFile("checker.go")
	if err != nil {
		t.Fatal(err)
	}
	names := chapterName.FindAllStringSubmatch(string(src), -1)
	if len(names) == 0 {
		t.Fatal("checker.go names no chapter: the pattern no longer matches")
	}
	for _, m := range names {
		if _, err := os.Stat(filepath.Join("..", "..", ChapterPath(m[1]))); err != nil {
			t.Errorf("chapter %q: %v", m[1], err)
		}
	}
}
