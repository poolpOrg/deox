package cgen

import (
	"strings"
	"sync"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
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
	generateConcurrently(t, "secretclosure.dx", "import \"task\"\n"+decls+secretClosureStages)
}

// gradAssocSource trains a parameter on a tape over the host,
// grad.Tape[grad.Host[T]], in a generic function called at two types:
// grad.Host[float] and grad.Host[f32] are made only when train's body is
// generated at each, so no bound check records their backend's
// associated types, and Subst infers them as it substitutes B.Elem and
// B.Array there, recording them on the instance (inferAssoc, SetAssoc):
// the C generation does twice, the check once, for Host[T].
const gradAssocSource = `import "tensor"
import "tensor/grad"

fn train[T](init: tensor.Tensor[T]) {
    let mut g = grad.host[T]()
    let p = g.param(init)
    let m = g.mark()
    for _ in 0..3 {
        g.rewind(m)
        match g.backward(g.sum(g.mul(p, p))) {
            Ok(_) => {}
            Err(e) => println(f"{e}"),
        }
    }
}

fn main() {
    train[float](tensor.from[float]([1.0, -2.0, 0.5, 3.0], [2, 2]))
    train[f32](tensor.from[f32]([1.0, -2.0, 0.5, 3.0], [2, 2]))
}
`

// TestGenerateConcurrentlyAssoc: as TestGenerateConcurrently, for the
// third memo of the type graph, an associated type Subst infers and
// records on a named type (#2423, main's review): the map of them was
// written and read by generations at once. Run it with -race too.
func TestGenerateConcurrentlyAssoc(t *testing.T) {
	generateConcurrently(t, "gradassoc.dx", gradAssocSource)
}

// generateConcurrently checks src and generates it from several
// goroutines at once, both backends, in rounds of a fresh check each,
// and holds each generation to one of its own.
func generateConcurrently(t *testing.T, name, src string) {
	t.Helper()
	check := func() *checker.Info {
		info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, name, []byte(src))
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

// TestAssocInferredConcurrently: an associated type Subst infers and
// records on a named type, from several goroutines at once (#2423,
// main's review). grad.Tape's B.Elem is substituted for B bound to a
// fresh grad.Host instance each round, one no bound check has seen, by
// goroutines released together, as two generations of one Info reach
// such an instance; each gets the instance's element type. In the
// generation tests the type graph's other locks order the two writes
// and the race detector sees none, so this holds the map alone. Run it
// with -race.
func TestAssocInferredConcurrently(t *testing.T) {
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "gradassoc.dx", []byte(gradAssocSource))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs)
	}
	var host, tape *types.Named
	for _, p := range info.Packages {
		if p.Path != "tensor/grad" {
			continue
		}
		if tn, ok := p.Scope.Lookup("Host").(*types.TypeName); ok {
			host, _ = tn.Type.(*types.Named)
		}
		if tn, ok := p.Scope.Lookup("Tape").(*types.TypeName); ok {
			tape, _ = tn.Type.(*types.Named)
		}
	}
	if host == nil || tape == nil || len(tape.TypeParams) != 1 {
		t.Fatalf("no grad.Host or grad.Tape[B] in the check")
	}
	ref := &types.AssocRef{Param: tape.TypeParams[0], Name: "Elem"}
	const rounds, each = 200, 8
	for r := 0; r < rounds; r++ {
		elem := &types.Array{Len: int64(r + 1), Elem: types.Typ[types.F32]}
		inst := host.Instantiate([]types.Type{elem})
		m := map[*types.TypeParam]types.Type{tape.TypeParams[0]: inst}
		start := make(chan struct{})
		var wg sync.WaitGroup
		got := make([]types.Type, each)
		for i := 0; i < each; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				got[i] = types.Subst(ref, m)
			}(i)
		}
		close(start)
		wg.Wait()
		for i, g := range got {
			if g == nil || !types.Identical(g, elem) {
				t.Fatalf("round %d, goroutine %d: %s.Elem is %v, want %s", r, i, inst, g, elem)
			}
		}
	}
}
