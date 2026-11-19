package cgen

import (
	"strings"
	"testing"

	"github.com/poolpOrg/aljunalang/internal/checker"
)

// TestNoTrigraphs checks that no string of the program reaches the C
// compiler spelled with two question marks in a row: "??/" is a
// backslash to a compiler that reads trigraphs.
func TestNoTrigraphs(t *testing.T) {
	if got := cString("a??/b???"); strings.Contains(got, "??") {
		t.Errorf("cString leaves a trigraph: %s", got)
	}
	src := []byte("fn main() {\n    print(\"/a/../??/a\")\n}\n")
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "trigraph.aj", src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(c, "??/") {
		t.Errorf("the generated C spells a trigraph")
	}
	if !strings.Contains(c, `/a/../?\?/a`) {
		t.Errorf("the literal is not in the generated C as expected")
	}
}
