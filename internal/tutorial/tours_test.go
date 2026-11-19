package tutorial

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTours checks the pages for readers of other languages: every
// code span in the last column of a table is text of the page's
// companion file, which TestBlocks checks.
func TestTours(t *testing.T) {
	tours, err := filepath.Glob(filepath.Join(docsRoot, "from-*.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(tours) != 4 {
		t.Fatalf("%d tour pages, want 4: %v", len(tours), tours)
	}
	for _, page := range tours {
		rel, ok := companion(t, page)
		if !ok {
			t.Errorf("%s names no companion file in a <!-- snippets: FILE --> comment", page)
			continue
		}
		src, err := os.ReadFile(filepath.Join(filepath.Dir(page), rel))
		if err != nil {
			t.Errorf("%s: %v", page, err)
			continue
		}
		data, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		rows := 0
		for i, line := range strings.Split(string(data), "\n") {
			if !strings.HasPrefix(line, "|") || strings.HasPrefix(line, "| ---") || strings.HasPrefix(line, "|---") {
				continue
			}
			// A cell holds a literal bar as \|; set it aside while the row is split.
			cells := strings.Split(strings.Trim(strings.ReplaceAll(line, `\|`, "\x00"), "| "), "|")
			last := strings.ReplaceAll(cells[len(cells)-1], "\x00", "|")
			spans := codeSpan.FindAllStringSubmatch(last, -1)
			if len(spans) > 0 {
				rows++
			}
			for _, s := range spans {
				if !bytes.Contains(src, []byte(s[1])) {
					t.Errorf("%s:%d: `%s` is not in %s", page, i+1, s[1], rel)
				}
			}
		}
		if rows < 15 {
			t.Errorf("%s: only %d table rows with a checked snippet", page, rows)
		}
	}
}
