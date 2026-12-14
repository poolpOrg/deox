package format

import (
	"bytes"
	"strings"
	"testing"
)

// TestCRLF: a file an editor on Windows saved with CRLF line ends is
// the same program, and formatting it writes LF: every line end, in
// code, in comments of each kind and inside a block comment.
func TestCRLF(t *testing.T) {
	lf := "// A program.\n\n/// The entry.\nfn main() {\n    let s = \"a\" // tail\n    /* a block\n       of two lines */\n    println(s)\n}\n"
	crlf := strings.ReplaceAll(lf, "\n", "\r\n")
	want, err := Source("x.dx", []byte(lf))
	if err != nil {
		t.Fatal(err)
	}
	got, err := Source("x.dx", []byte(crlf))
	if err != nil {
		t.Fatalf("a file with CRLF line ends: %v", err)
	}
	if bytes.IndexByte(got, '\r') >= 0 {
		t.Errorf("the formatted text still has carriage returns:\n%q", got)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("CRLF source formats to\n%q\nand the same source with LF to\n%q", got, want)
	}
}
