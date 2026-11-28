package checker

import (
	"strings"
	"testing"
)

// TestLiteralPub checks that a literal becomes a type of another
// package only through a from_literal declared pub there
// (docs/literals.md): testdata/modules/litpub writes a Money literal in
// its main package, and money's from_literal is not pub.
func TestLiteralPub(t *testing.T) {
	_, errs := CheckDir(Config{StdRoot: stdRoot}, "testdata/modules/litpub")
	want := "money.Money.from_literal is not pub, so a literal becomes a money.Money in its own package only; declare it pub there"
	found := false
	for _, e := range errs {
		if strings.Contains(e.Msg, want) && e.Pos.Line == 4 {
			found = true
			continue
		}
		t.Errorf("unexpected error: %v", e)
	}
	if !found {
		t.Errorf("expected an error containing %q", want)
	}
}
