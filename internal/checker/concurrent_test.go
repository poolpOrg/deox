package checker

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

// subject is one thing to check: a file alone, or a package directory
// in its test build.
type subject struct {
	name string
	dir  bool
	src  []byte
}

func (s subject) check() (*Info, []*Error) {
	if s.dir {
		return CheckDir(Config{StdRoot: stdRoot, Test: true}, s.name)
	}
	return Check(Config{StdRoot: stdRoot}, s.name, s.src)
}

// fingerprint renders what a check found in a form two runs can be
// compared by: the errors, the packages in order, and the type, the
// selection and the call recorded at every position. Objects differ from
// one check to the next, so everything is compared by its text.
func fingerprint(info *Info, errs []*Error) string {
	var b strings.Builder
	for _, e := range errs {
		fmt.Fprintf(&b, "error %v\n", e)
	}
	if info == nil {
		return b.String()
	}
	for _, p := range info.Packages {
		fmt.Fprintf(&b, "package %s %d decls\n", p.Path, len(info.Decls[p]))
	}
	var lines []string
	for e, t := range info.Types {
		if t != nil {
			lines = append(lines, fmt.Sprintf("type %s %s", e.Pos(), t))
		}
	}
	for e, s := range info.Selections {
		lines = append(lines, fmt.Sprintf("sel %s %s %d %s", e.Pos(), e.Sel, s.Kind, s.Builtin))
	}
	for e, c := range info.Calls {
		sig := ""
		if c.Sig != nil {
			sig = c.Sig.String()
		}
		lines = append(lines, fmt.Sprintf("call %s %d %s %s", e.Pos(), c.Kind, c.Builtin, sig))
	}
	sort.Strings(lines)
	for _, l := range lines {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "%d uses, %d defs, %d tests\n", len(info.Uses), len(info.Defs), len(info.Tests))
	return b.String()
}

// TestConcurrent checks that checks do not share state: programs that
// pass, programs that fail and standard library packages are checked
// from many goroutines at once, several times over, and each result
// must be the one the same check gave alone. Run it under -race.
func TestConcurrent(t *testing.T) {
	// In parallel (#2352): a Check shares no state (TestConcurrent), and it sets none.
	t.Parallel()
	var subjects []subject
	// A sample of the passing programs and of the examples keeps the
	// run short under the race detector; the failing programs are few.
	for _, set := range []struct {
		pattern string
		every   int
	}{{"testdata/ok/*.dx", 3}, {"testdata/err/*.dx", 1}, {"../../examples/*.dx", 4}} {
		files, err := filepath.Glob(set.pattern)
		if err != nil || len(files) == 0 {
			t.Fatalf("no files match %s (%v)", set.pattern, err)
		}
		for i := 0; i < len(files); i += set.every {
			src, err := os.ReadFile(files[i])
			if err != nil {
				t.Fatal(err)
			}
			subjects = append(subjects, subject{name: files[i], src: src})
		}
	}
	// Packages that declare methods on basic types (prelude, strings),
	// generic ones, and ones that import others.
	for _, pkg := range []string{"prelude", "strings", "json", "time", "sha256", "gzip", "http", "regex"} {
		subjects = append(subjects, subject{name: filepath.Join(stdRoot, pkg), dir: true})
	}

	want := make([]string, len(subjects))
	for i, s := range subjects {
		want[i] = fingerprint(s.check())
	}
	// Alone, a check is deterministic: otherwise the comparison below
	// would say nothing about concurrency.
	for i, s := range subjects {
		if got := fingerprint(s.check()); got != want[i] {
			t.Fatalf("%s: two sequential checks differ:\n%s", s.name, firstDiff(want[i], got))
		}
	}

	const workers, rounds = 8, 2
	for round := 0; round < rounds; round++ {
		var wg sync.WaitGroup
		got := make([][]string, workers)
		for w := 0; w < workers; w++ {
			got[w] = make([]string, len(subjects))
			wg.Add(1)
			go func(w int) {
				defer wg.Done()
				// Each worker starts elsewhere, so that different
				// subjects overlap.
				for k := range subjects {
					i := (k + w*len(subjects)/workers) % len(subjects)
					got[w][i] = fingerprint(subjects[i].check())
				}
			}(w)
		}
		wg.Wait()
		for w := range got {
			for i, s := range subjects {
				if got[w][i] != want[i] {
					t.Errorf("round %d, worker %d, %s: the concurrent check differs from the sequential one:\n%s",
						round, w, s.name, firstDiff(want[i], got[w][i]))
				}
			}
		}
		if t.Failed() {
			return
		}
	}
}

// TestConcurrentBasicMethods checks the table of prelude methods on
// basic types, which was once package-level. The shipped prelude
// declares none, so two preludes are made that each give int a method
// of the same name and a different result: a check must see its own.
func TestConcurrentBasicMethods(t *testing.T) {
	prelude, err := os.ReadFile(filepath.Join(stdRoot, "prelude", "prelude.dx"))
	if err != nil {
		t.Fatal(err)
	}
	type variant struct {
		std, method, want string
	}
	variants := []variant{
		{method: "pub fn (n: int) describe() -> int {\n    return n\n}\n", want: "int"},
		{method: "pub fn (n: int) describe() -> string {\n    return \"n\"\n}\n", want: "string"},
	}
	for i := range variants {
		v := &variants[i]
		v.std = t.TempDir()
		dir := filepath.Join(v.std, "prelude")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		src := append(append([]byte{}, prelude...), "\n"+v.method...)
		if err := os.WriteFile(filepath.Join(dir, "prelude.dx"), src, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	src := []byte("fn main() {\n    let n = 7\n    let d = n.describe()\n    println(f\"{d}\")\n}\n")
	describe := func(v variant) (string, error) {
		info, errs := Check(Config{StdRoot: v.std}, "t.dx", src)
		if len(errs) > 0 {
			return "", fmt.Errorf("%v", errs)
		}
		for e, c := range info.Calls {
			if c.Kind == CallMethod && c.Fn != nil && c.Fn.Name() == "describe" {
				return info.Types[e].String(), nil
			}
		}
		return "", fmt.Errorf("no call to describe recorded")
	}
	for _, v := range variants {
		if got, err := describe(v); err != nil || got != v.want {
			t.Fatalf("alone: describe() is %q (%v), want %s", got, err, v.want)
		}
	}
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(v variant) {
			defer wg.Done()
			for i := 0; i < 5; i++ {
				if got, err := describe(v); err != nil || got != v.want {
					t.Errorf("concurrently: describe() is %q (%v), want %s", got, err, v.want)
				}
			}
		}(variants[w%len(variants)])
	}
	wg.Wait()
}

// firstDiff shows the first line on which two fingerprints differ.
func firstDiff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := 0; i < len(w) || i < len(g); i++ {
		var wl, gl string
		if i < len(w) {
			wl = w[i]
		}
		if i < len(g) {
			gl = g[i]
		}
		if wl != gl {
			return fmt.Sprintf("line %d:\n  sequential: %s\n  concurrent: %s", i+1, wl, gl)
		}
	}
	return "no difference"
}
