package checker

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
)

// lentDisagrees lists where info's Lent does not say what Borrowed,
// ValueCopies and TupleViews say today:
//   - a value marked Borrowed lies in another's storage, or may;
//   - a value Lent says lies elsewhere and Borrowed does not mark is one
//     the checker copied where it is taken (markCopied cleared Borrowed);
//   - a tuple written as a view of borrows lies elsewhere.
func lentDisagrees(name string, info *Info) []string {
	var out []string
	for e := range info.Borrowed {
		if k := info.Lent[e]; k != LentYes && k != LentMaybe {
			out = append(out, fmt.Sprintf("%s:%s: Borrowed, and Lent says %d", name, e.Pos(), k))
		}
	}
	for e, k := range info.Lent {
		if k != LentYes && k != LentMaybe {
			out = append(out, fmt.Sprintf("%s:%s: Lent recorded as %d", name, e.Pos(), k))
			continue
		}
		if !info.Borrowed[e] && !info.ValueCopies[e] {
			out = append(out, fmt.Sprintf("%s:%s: Lent, neither Borrowed nor copied", name, e.Pos()))
		}
	}
	for e := range info.TupleViews {
		if info.Lent[e] != LentYes {
			out = append(out, fmt.Sprintf("%s:%s: a tuple view, and Lent says %d", name, e.Pos(), info.Lent[e]))
		}
	}
	sort.Strings(out)
	return out
}

// TestLentAgrees holds Info.Lent to the marks the backends read today,
// over the checker's programs and std's packages with their tests: Lent
// is set where Borrowed is and kept where a copy clears Borrowed, so
// that a backend can read where a value lies from a fact no copy
// changes (the plan of #2034). Nothing reads Lent yet.
func TestLentAgrees(t *testing.T) {
	// In parallel (#2352): a Check shares no state (TestConcurrent), and it sets none.
	t.Parallel()
	files, err := filepath.Glob("testdata/ok/*.dx")
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	err = filepath.WalkDir("../../std", func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if m, _ := filepath.Glob(filepath.Join(p, "*.dx")); len(m) > 0 {
				dirs = append(dirs, p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var bad []string
	checked, lent, maybe := 0, 0, 0
	t.Run("each", func(t *testing.T) {
		for _, f := range files {
			t.Run(filepath.Base(f), func(t *testing.T) {
				t.Parallel()
				src, err := os.ReadFile(f)
				if err != nil {
					t.Fatal(err)
				}
				info, errs := Check(Config{StdRoot: "../../std"}, f, src)
				if len(errs) > 0 || info == nil {
					return
				}
				d := lentDisagrees(f, info)
				mu.Lock()
				defer mu.Unlock()
				checked++
				for _, k := range info.Lent {
					lent++
					if k == LentMaybe {
						maybe++
					}
				}
				bad = append(bad, d...)
			})
		}
		for _, dir := range dirs {
			t.Run(dir, func(t *testing.T) {
				t.Parallel()
				info, errs := CheckDir(Config{StdRoot: "../../std", Test: true}, dir)
				if len(errs) > 0 || info == nil {
					return
				}
				d := lentDisagrees(dir, info)
				mu.Lock()
				defer mu.Unlock()
				checked++
				for _, k := range info.Lent {
					lent++
					if k == LentMaybe {
						maybe++
					}
				}
				bad = append(bad, d...)
			})
		}
	})
	t.Logf("%d programs and packages checked; %d values lent, %d of them on some paths only; %d disagreements", checked, lent, maybe, len(bad))
	sort.Strings(bad)
	for _, b := range bad {
		t.Error(b)
	}
}
