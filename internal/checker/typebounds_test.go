package checker

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestPrivateTypeCycleOrder checks that which written markers of private
// types are refused as their fields' does not depend on the order the
// types are declared in, nor on the files that hold them (#608 step
// 14): two types that hold each other, with a field that asks or none,
// declared A then B, B then A, and each in a file of its own.
func TestPrivateTypeCycleOrder(t *testing.T) {
	a := "struct A[T: hashable] {\n    b: Option[B[T]]\nASK}\n"
	b := "struct B[T: hashable] {\n    a: Option[A[T]]\n}\n"
	main := "fn main() {\n    let x = A[int]{ b: None ASKV}\n    println(f\"{x.b.is_none()}\")\n}\n"
	refused := regexp.MustCompile(`^(\w+) is not pub, so it writes no marker bound its fields ask: (\w+: [\w +]+) is read`)
	outcome := func(errs []*Error) string {
		var out []string
		for _, e := range errs {
			if m := refused.FindStringSubmatch(e.Msg); m != nil {
				out = append(out, m[1]+" "+m[2])
			} else {
				out = append(out, "other: "+e.Msg)
			}
		}
		sort.Strings(out)
		return strings.Join(out, "; ")
	}
	for _, tc := range []struct {
		name, ask, askv, want string
	}{
		{"none", "", "", ""},
		{"asked", "    s: Set[T]\n", ", s: [int]{} ", "A T: hashable; B T: hashable"},
	} {
		ra := strings.Replace(a, "ASK", tc.ask, 1)
		rm := strings.Replace(main, "ASKV", tc.askv, 1)
		var got []string
		for _, src := range []string{ra + "\n" + b + "\n" + rm, b + "\n" + ra + "\n" + rm} {
			_, errs := Check(Config{StdRoot: stdRoot}, "cycle.dx", []byte(src))
			got = append(got, outcome(errs))
		}
		dir := t.TempDir()
		for name, text := range map[string]string{"a.dx": ra, "b.dx": b, "main.dx": rm} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		_, errs := CheckDir(Config{StdRoot: stdRoot}, dir)
		got = append(got, outcome(errs))
		for i, g := range got {
			if g != tc.want {
				t.Errorf("%s, form %d (A then B, B then A, two files): %q, want %q", tc.name, i, g, tc.want)
			}
		}
	}
}

// TestPrivateTypeRefusalField checks the field a refusal names: in a
// cycle one of whose fields asks, the field whose ask stands with every
// refused marker gone, s, and not b, which asks only through B's
// marker, refused too; whichever type is declared first (#608 step 14).
func TestPrivateTypeRefusalField(t *testing.T) {
	a := "struct A[T: hashable] {\n    b: Option[B[T]]\n    s: Set[T]\n}\n"
	b := "struct B[T: hashable] {\n    a: Option[A[T]]\n}\n"
	for i, src := range []string{a + "\n" + b + "\nfn main() {\n}\n", b + "\n" + a + "\nfn main() {\n}\n"} {
		_, errs := Check(Config{StdRoot: stdRoot}, "cycle.dx", []byte(src))
		found := false
		for _, e := range errs {
			if strings.HasPrefix(e.Msg, "A is not pub") {
				found = true
				if !strings.Contains(e.Msg, "is read from its field s at line") {
					t.Errorf("order %d: %s", i, e.Msg)
				}
			}
		}
		if !found {
			t.Errorf("order %d: A's marker is not refused: %v", i, errs)
		}
	}
}

// TestPrivateTypeAcrossTestFiles checks a private type of a test file
// holding one of the package's own files, which are resolved apart: an
// instance that lacks what the held type's field asks names it, as in
// one file (#608 step 14).
func TestPrivateTypeAcrossTestFiles(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"lib.dx":      "struct Inner[T] { s: Set[T] }\n\npub fn count() -> int => 0\n",
		"lib_test.dx": "struct Loose[T] { i: Inner[T] }\n\nfn bad(l: Loose[fn() -> int]) -> int => 0\n\n@test fn holds() {\n    assert(count() == 0, \"zero\")\n}\n",
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_, errs := CheckDir(Config{StdRoot: stdRoot, Test: true}, dir)
	const want = "Loose asks T: hashable at lib_test.dx:1, holding it in Inner, which asks it at lib.dx:1, and fn() -> int cannot be hashed"
	found := false
	var msgs []string
	for _, e := range errs {
		msgs = append(msgs, e.Msg)
		if strings.Contains(e.Msg, want) {
			found = true
		}
	}
	if !found || len(errs) != 1 {
		t.Errorf("want one error containing %q, got %q", want, msgs)
	}
}
