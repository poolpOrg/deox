package frontend_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// The parser's table of what is written between the brackets after an
// expression (internal/parser TestBracketArgs, #2151): dxfront reads
// every cell, accepted or refused, as the Go parser does, tree and
// errors.
func TestBracketArgsMatchTheGoParser(t *testing.T) {
	bin := build(t)
	golden, err := os.ReadFile(filepath.Join(root, "internal/parser/testdata/bracketargs.golden"))
	if err != nil {
		t.Fatal(err)
	}
	var cells []string
	for _, line := range strings.Split(strings.TrimSpace(string(golden)), "\n") {
		cell, _, ok := strings.Cut(line, "\t")
		if !ok {
			t.Fatalf("a golden line with no tab: %q", line)
		}
		cells = append(cells, cell)
	}
	if len(cells) < 500 {
		t.Fatalf("only %d cells", len(cells))
	}
	dir := t.TempDir()
	var mu sync.Mutex
	failed := 0
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, cell := range cells {
		name := filepath.Join(dir, fmt.Sprintf("cell%04d.dx", i))
		// As TestBracketArgs parses a cell.
		src := []byte("fn f() {\n    " + cell + "\n}\n")
		if err := os.WriteFile(name, src, 0o644); err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			wantTree, wantErrs := goDump(name, src)
			gotTree, gotErrs := run(t, bin, "dump", name)
			if gotTree != wantTree || gotErrs != wantErrs {
				mu.Lock()
				defer mu.Unlock()
				failed++
				if failed <= 20 {
					t.Errorf("%s: the tree differs at %s; errors: Go %q, deox %q", cell, firstDiff(wantTree, gotTree), wantErrs, gotErrs)
				}
			}
		}()
	}
	wg.Wait()
	if failed > 20 {
		t.Errorf("%d cells differ in all", failed)
	}
}
