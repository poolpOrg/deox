package cgen

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
)

// ownKey is one decision's place: a node and the part of it decided.
// Instances of a generic function share the place; their decisions are
// merged (a unit-generic function is one body under LLVM and one per
// units under C, so its types would not pair).
type ownKey struct {
	node ast.Node
	what string
}

// ownPlace is a decision's place in a report: its file and position.
type ownPlace struct {
	file string
	typ  string
}

// ownDecisions are the decisions a generator recorded, by place: the
// set of hows taken there, sorted. A branch of type never, an arm that
// leaves, is left out: there is no value to hold, and the C backend
// records its arm where the LLVM backend does not store it.
func ownDecisions(rec *ownRecorder) (map[ownKey]string, map[ownKey]ownPlace) {
	sets := map[ownKey]map[string]bool{}
	places := map[ownKey]ownPlace{}
	for _, e := range rec.events {
		if e.typ == "never" {
			continue
		}
		k := ownKey{e.node, e.what}
		if sets[k] == nil {
			sets[k] = map[string]bool{}
		}
		sets[k][e.how] = true
		if _, ok := places[k]; !ok || places[k].file == "" {
			places[k] = ownPlace{file: e.file, typ: e.typ}
		}
	}
	out := map[ownKey]string{}
	for k, s := range sets {
		var hows []string
		for h := range s {
			hows = append(hows, h)
		}
		sort.Strings(hows)
		out[k] = strings.Join(hows, "+")
	}
	return out, places
}

// oneSided reports whether a decision one backend recorded and the
// other did not is only where the two build differently, with nothing
// to disagree on: a result held owned, which the other holds the same
// way without a result temporary of its own (a match written straight
// into its destination); a subject read for a tag test or a comparison,
// which the C backend does not take as a match subject.
func oneSided(what, how string) bool {
	switch what {
	case "result":
		return how == "owned"
	case "subject":
		return true
	}
	return false
}

// ownDiff is where the two backends' decisions over one program differ:
// a place one decided and the other did not, or decided otherwise.
func ownDiff(name string, c, ll map[ownKey]string, places map[ownKey]ownPlace) []string {
	var diffs []string
	at := func(k ownKey) string {
		p := places[k]
		f := p.file
		if f == "" {
			f = name
		}
		return fmt.Sprintf("%s:%s: %s of %s", filepath.Base(f), k.node.Pos(), k.what, p.typ)
	}
	for k, hc := range c {
		hl, ok := ll[k]
		switch {
		case !ok && oneSided(k.what, hc):
		case !ok:
			diffs = append(diffs, fmt.Sprintf("%s: C %s, LLVM nothing", at(k), hc))
		case hl != hc:
			diffs = append(diffs, fmt.Sprintf("%s: C %s, LLVM %s", at(k), hc, hl))
		}
	}
	for k, hl := range ll {
		if _, ok := c[k]; !ok && !oneSided(k.what, hl) {
			diffs = append(diffs, fmt.Sprintf("%s: C nothing, LLVM %s", at(k), hl))
		}
	}
	sort.Strings(diffs)
	return diffs
}

// recordBoth generates info with each backend, recording, and returns
// the two sets of decisions.
func recordBoth(info *checker.Info, tests bool) (c, ll map[ownKey]string, places map[ownKey]ownPlace, err error) {
	rec, stop := recordOwnership(info)
	if tests {
		_, err = GenerateTests(info)
	} else {
		_, err = Generate(info)
	}
	stop()
	if err != nil {
		return nil, nil, nil, err
	}
	c, places = ownDecisions(rec)
	rec, stop = recordOwnership(info)
	if tests {
		_, _, err = GenerateLLVMTests(info)
	} else {
		_, _, err = GenerateLLVM(info)
	}
	stop()
	if err != nil {
		return nil, nil, nil, err
	}
	ll, lp := ownDecisions(rec)
	for k, p := range lp {
		if _, ok := places[k]; !ok {
			places[k] = p
		}
	}
	return c, ll, places, nil
}

// TestOwnershipAgrees holds the two backends to the same ownership
// decisions (own.go) over every program of the C backend's and the
// checker's test programs that both backends generate, and over std's
// packages with their tests: at each node, whether a value taken is
// copied, whether the result of an if, a match, a block, a ? or an or
// is owned, lent or decided at run time, how a subject and a branch's
// value are held. #2013, #2020 and #2021 were each such a node, decided
// otherwise by one backend than by the other on a fact of the checker's.
func TestOwnershipAgrees(t *testing.T) {
	var files []string
	for _, pat := range []string{"testdata/*.dx", "../checker/testdata/ok/*.dx"} {
		m, err := filepath.Glob(pat)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	stdDirs, err := stdTestDirs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var all []string
	programs, compared, pkgs, ran := 0, 0, 0, 0
	// Each program and package in a subtest of its own, side by side;
	// the group returns once they all have.
	t.Run("each", func(t *testing.T) {
		for _, f := range files {
			t.Run(filepath.Base(f), func(t *testing.T) {
				t.Parallel()
				mu.Lock()
				ran++
				mu.Unlock()
				src, err := os.ReadFile(f)
				if err != nil {
					t.Fatal(err)
				}
				info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, f, src)
				if len(errs) > 0 || info == nil {
					return
				}
				c, ll, places, err := recordBoth(info, false)
				mu.Lock()
				defer mu.Unlock()
				programs++
				if err != nil {
					// A program one backend does not build: nothing to
					// compare.
					return
				}
				compared++
				all = append(all, ownDiff(f, c, ll, places)...)
			})
		}
		for _, d := range stdDirs {
			t.Run(d, func(t *testing.T) {
				t.Parallel()
				mu.Lock()
				ran++
				mu.Unlock()
				info, errs := checker.CheckDir(checker.Config{StdRoot: "../../std", Test: true}, d)
				if len(errs) > 0 || info == nil {
					return
				}
				c, ll, places, err := recordBoth(info, true)
				if err != nil {
					return
				}
				mu.Lock()
				defer mu.Unlock()
				pkgs++
				all = append(all, ownDiff(d, c, ll, places)...)
			})
		}
	})
	sort.Strings(all)
	// The differences known and explained: where the two backends hold
	// a value by different routes that are both right. Each listed one
	// must still occur, so that the list does not outlive its reason.
	known := map[string]bool{}
	var unexplained []string
	for _, d := range all {
		if r := ownKnown[ownKnownKey(d)]; r != "" {
			known[ownKnownKey(d)] = true
			continue
		}
		unexplained = append(unexplained, d)
	}
	for k := range ownKnown {
		// Only where every program ran: -run may pick some.
		if ran == len(files)+len(stdDirs) && !known[k] {
			t.Errorf("%s is listed in ownKnown and no longer differs: take it out", k)
		}
	}
	t.Logf("%d programs checked, %d compared; %d std packages compared; %d differences, %d of them known", programs, compared, pkgs, len(all), len(all)-len(unexplained))
	all = unexplained
	if os.Getenv("DEOX_OWN_REPORT") != "" {
		for _, d := range all {
			t.Log(d)
		}
		return
	}
	for _, d := range all {
		t.Error(d)
	}
}

// stdTestDirs are the directories under root that hold a package with
// tests.
func stdTestDirs(root string) ([]string, error) {
	var dirs []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if m, _ := filepath.Glob(filepath.Join(p, "*_test.dx")); len(m) > 0 {
				dirs = append(dirs, p)
			}
		}
		return nil
	})
	return dirs, err
}

// ownKnown are the differences explained, by place and part (file:line:
// col: what), with why both backends are right there.
var ownKnown = map[string]string{
	// The fallback of an or whose value is lent and is copied where it
	// is taken: the C backend copies the fallback into a value the or
	// owns under a run-time flag (genOr), and copies the or's value again
	// where it is taken; the LLVM backend keeps the fallback by its bits,
	// as it keeps the payload, and makes the one copy where the or's
	// value is taken (orExpr, consume). Both clean under AddressSanitizer
	// on both backends, with the source cleared after.
	"letvia.dx:30:41: copy":     "or fallback, copied where the or is taken",
	"orfallback.dx:41:33: copy": "or fallback, copied where the or is taken",
}

// ownKnownKey is a difference's entry in ownKnown: its place and part.
func ownKnownKey(d string) string {
	i := strings.Index(d, " of ")
	if i < 0 {
		return d
	}
	return d[:i]
}
