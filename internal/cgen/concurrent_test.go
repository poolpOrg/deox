package cgen

import (
	"strings"
	"sync"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestGenerateConcurrently: a checked program is generated from several
// goroutines at once, as the parallel subtests of a test do with the one
// Info they share, each its C and its IR, and each gives what a
// generation of its own gives. The type graph memoizes as it is read: a
// generic type's instances, made by Subst, and an instance's underlying
// type. The map of instances was written by two generations at once,
// "fatal error: concurrent map writes" in Named.Instantiate under
// TestSecretClosureScrubbed's c-O2 (#2421, CI run 52874404884); under
// -race, the race detector reports both memos on main. Run it with
// -race too: without the detector, a map's race shows only as often as
// the runtime catches it.
func TestGenerateConcurrently(t *testing.T) {
	decls := secretMoveSource[:strings.Index(secretMoveSource, "@noinline fn stage(")]
	src := "import \"task\"\n" + decls + secretClosureStages
	check := func() *checker.Info {
		info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "secretclosure.dx", []byte(src))
		if len(errs) > 0 {
			t.Fatalf("check: %v", errs)
		}
		return info
	}
	// What each generation must give: those of a check of their own.
	wantC, err := Generate(check())
	if err != nil {
		t.Fatal(err)
	}
	wantBC, wantLL, err := GenerateLLVM(check())
	if err != nil {
		t.Fatal(err)
	}
	// Rounds of generations that start at once, each on a fresh check:
	// the detector keeps a short history of each word, and generations
	// that drift apart hide the pair (on main, TestSecretClosureScrubbed
	// showed it in one -race run of three).
	const rounds, each = 6, 4
	for r := 0; r < rounds; r++ {
		info := check()
		start := make(chan struct{})
		var wg sync.WaitGroup
		got := make([][3]string, 2*each)
		errs := make([]error, 2*each)
		for i := 0; i < 2*each; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				if i%2 == 0 {
					got[i][0], errs[i] = Generate(info)
				} else {
					got[i][1], got[i][2], errs[i] = GenerateLLVM(info)
				}
			}(i)
		}
		close(start)
		wg.Wait()
		for i := range got {
			if errs[i] != nil {
				t.Fatalf("round %d, generation %d: %v", r, i, errs[i])
			}
			switch {
			case i%2 == 0 && got[i][0] != wantC:
				t.Errorf("round %d, generation %d: the C differs from a generation of its own", r, i)
			case i%2 == 1 && (got[i][1] != wantBC || got[i][2] != wantLL):
				t.Errorf("round %d, generation %d: the LLVM backend's C or IR differs from a generation of its own", r, i)
			}
		}
	}
}
