package cgen

import (
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestAsmNotCompiledYet: until docs/asm.md's step 2, both backends
// refuse an asm statement the checker accepts, and say which step
// compiles it.
func TestAsmNotCompiledYet(t *testing.T) {
	src := `fn pause() {
    unsafe {
        asm {
            amd64 { "pause" }
            arm64 { "yield" }
        }
    }
}

fn main() { pause() }
`
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "pause.dx", []byte(src))
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	const want = "3:9: inline assembly is checked but not compiled yet (docs/asm.md, step 2)"
	if _, err := Generate(info); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("C backend: %v, want %q", err, want)
	}
	if _, _, err := GenerateLLVM(info); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("LLVM backend: %v, want %q", err, want)
	}
}
