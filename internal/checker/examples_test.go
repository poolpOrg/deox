package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestExamples checks that the examples of a package's doc comments
// are tests of its test build, named after what they document, that
// the package's name qualifies its members in them, that an error in
// one is reported at its line and column in the file, and that a
// block under any other line is not an example.
func TestExamples(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "greet")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	src := `/// Says hello.
///
/// Example:
///
///     assert(greet.hello("ada") == "hello, ada", "plain")
///     assert(f"{greet.hello("x")}!" == "hello, x!", "in an f-string")
///
/// Not an example:
///
///     this is not code
pub fn hello(name: string) -> string {
    return f"hello, {name}"
}

/// Example:
///     let n: string = greet.hello("").len()
fn sized() {}
`
	path := filepath.Join(dir, "greet.dx")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	info, errs := CheckDir(Config{StdRoot: stdRoot, Test: true}, dir)
	if len(errs) != 1 || errs[0].File != path || errs[0].Pos.Line != 16 || !strings.Contains(errs[0].Msg, "cannot use a value of type size as string") {
		t.Fatalf("errors: %v", errs)
	}
	if col := strings.Index(strings.Split(src, "\n")[15], ".len()") + len(".len") + 1; errs[0].Pos.Col != col {
		t.Errorf("the error is at column %d, the call of len at %d", errs[0].Pos.Col, col)
	}
	src = strings.Replace(src, "let n: string =", "let n =", 1)
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	info, errs = CheckDir(Config{StdRoot: stdRoot, Test: true}, dir)
	if len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
	var names []string
	for _, f := range info.Tests {
		names = append(names, f.Name())
	}
	if strings.Join(names, " ") != "example_hello example_sized" {
		t.Errorf("tests: %v", names)
	}
	if _, errs := CheckDir(Config{StdRoot: stdRoot}, dir); len(errs) != 0 {
		t.Errorf("a build that is not the test build checked the examples: %v", errs)
	}
}
