package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestHelpersEitherOrder builds the collector's programs twice, with
// the drops of every cycle-candidate type the program names made before
// anything else, the collector's shallow ones in one build and the
// ordinary ones in the other (helperOrder), and requires the same
// output. A helper cached by its type alone whose body depends on the
// drop mode, #2022's List and Map jobs and a cell's release, is made in
// whichever mode first asks for it: in one of the two orders it released
// what the other left, and printed otherwise. Not parallel: helperOrder
// is the generator's, for the time of the test.
func TestHelpersEitherOrder(t *testing.T) {
	needCC(t)
	for _, name := range []string{"listjobs.dx", "cellmodes.dx", "cellnodes.dx", "ifacecycles.dx", "ifacechains.dx", "ifacereleases.dx", "ifacenodes.dx", "ifacefinder.dx", "ifacetake.dx", "movedcycles.dx", "refcycles.dx", "tuplecycles.dx", "offerstore.dx", "sharedcycles.dx", "backlinkdrop.dx"} {
		t.Run(name, func(t *testing.T) {
			src, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			var outs [3]string
			for _, order := range []int{1, 2} {
				bin := func() string {
					helperOrder = order
					defer func() { helperOrder = 0 }()
					return compile(t, name, src)
				}()
				out, err := exec.Command(bin).CombinedOutput()
				if err != nil {
					t.Fatalf("order %d: %v\n%s", order, err, out)
				}
				outs[order] = string(out)
			}
			if outs[1] != outs[2] {
				t.Errorf("the shallow drops made first printed:\n%s\nthe ordinary ones first:\n%s", outs[1], outs[2])
			}
		})
	}
}
