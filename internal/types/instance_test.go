package types

import (
	"sync"
	"testing"

	"github.com/poolpOrg/deox/internal/token"
)

// TestInstancesConcurrently: a generic type is instantiated, and its
// instances' underlying types read, from many goroutines at once, as
// the parallel subtests of a test do when they generate code from the
// Info they share (#2421: "fatal error: concurrent map writes" in
// Named.Instantiate, CI run 52874404884). Each argument list gives one
// instance whoever asked first, and each instance's underlying type is
// the origin's with that argument. A generation makes few instances, so
// a test of it shows the race once in some runs; this one makes
// thousands. The map's half is caught without the race detector too,
// by the runtime's check of a map's writes ("concurrent map writes",
// every run on main); the underlying type's half, a plain field, only
// under -race (asm's review: Underlying's compare and swap put back to
// a plain write passes without it). Run it with -race.
func TestInstancesConcurrently(t *testing.T) {
	tp := &TypeParam{Name: "T"}
	box := NewNamed(NewTypeName("Box", token.Pos{}, nil), []*TypeParam{tp})
	box.SetUnderlying(&Struct{Fields: []*Field{{Name: "v", Type: tp}}})
	const goroutines, args = 8, 400
	arg := func(i int) []Type { return []Type{&Array{Len: int64(i), Elem: Typ[Int]}} }
	start := make(chan struct{})
	var wg sync.WaitGroup
	got := make([][]*Named, goroutines)
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			<-start
			got[g] = make([]*Named, args)
			// Each goroutine asks for every argument list, from its own
			// end, so that each list is made by one and found by the rest.
			for k := 0; k < args; k++ {
				i := k
				if g%2 == 1 {
					i = args - 1 - k
				}
				inst := box.Instantiate(arg(i))
				if u, ok := inst.Underlying().(*Struct); !ok || len(u.Fields) != 1 {
					t.Errorf("Box[[%d]int]'s underlying type is %v", i, inst.Underlying())
				}
				got[g][i] = inst
			}
		}(g)
	}
	close(start)
	wg.Wait()
	for i := 0; i < args; i++ {
		first := got[0][i]
		a, ok := first.Underlying().(*Struct).Fields[0].Type.(*Array)
		if !ok || a.Len != int64(i) {
			t.Errorf("Box[[%d]int].v is %v", i, first.Underlying().(*Struct).Fields[0].Type)
		}
		for g := 1; g < goroutines; g++ {
			if got[g][i] != first {
				t.Fatalf("Box[[%d]int]: goroutine %d was given another instance than goroutine 0", i, g)
			}
		}
	}
}
