package repl

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestSessionHeaderEdited: a session imports x.h, which includes y.h,
// where struct s's char a[Y] has its length; y.h is edited, and the next
// input sees the new length, in the same session (#2426). Before, the
// binding was kept by x.h's own path, size and time, and the session
// went on with [7741] until it was started again.
func TestSessionHeaderEdited(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang, which reads C headers")
	}
	t.Parallel()
	dir := t.TempDir()
	for name, text := range map[string]string{
		"x.h": "#include \"y.h\"\nstruct s { char a[Y]; };\n",
		"y.h": "#define Y 7741\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	// Past the slack within which a header's change keeps its binding
	// out of the checker's map (target.ChangedSince): the first input's
	// binding is kept, as in a session.
	time.Sleep(2100 * time.Millisecond)
	s := New(checker.Config{StdRoot: root}, dir)
	if r := s.Eval("import \"x.h\"\n", true); len(r.Errors) > 0 {
		t.Fatalf("import: %v", r.Errors)
	}
	field := func() string {
		t.Helper()
		r := s.Type("fn(p: x.s) => p.a")
		if len(r.Errors) > 0 || len(r.Lines) != 1 {
			t.Fatalf("the field's type: %+v", r)
		}
		return r.Lines[0]
	}
	if got := field(); !strings.Contains(got, "[7741]") {
		t.Fatalf("the first input: %q, want [7741]", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "y.h"), []byte("#define Y 7742\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := field(); !strings.Contains(got, "[7742]") {
		t.Errorf("after y.h was edited, the next input: %q, want [7742]", got)
	}
}
