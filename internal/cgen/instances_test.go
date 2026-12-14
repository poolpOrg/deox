package cgen

import (
	"regexp"
	"sort"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// TestInstanceOncePerBinding: a generic function called from several
// generic functions with the same type has one instance. The checker
// records a call made in a generic body with the caller's own type
// parameters beside the callee's; with them in the instance's key each
// caller had a copy, std/ui's el once for each element function
// (docs/web-page-size.md). An instance for another type is still its
// own.
func TestInstanceOncePerBinding(t *testing.T) {
	src := `fn wrap[T](x: T) -> List[T] {
    let mut l = [T][]
    l.push(x)
    return l
}

fn first[T](x: T) -> List[T] => wrap(x)

fn second[T](x: T) -> List[T] => wrap(x)

fn nested[T](x: T) -> List[List[T]] => wrap(wrap(x))

fn main() {
    let a = first(1)
    let b = second(2)
    let c = nested(3)
    let d = first("s")
    println(f"{a.len()} {b.len()} {c.len()} {d.len()}")
}
`
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "instances.dx", []byte(src))
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatal(err)
	}
	llc, ll, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	names := func(text string, re *regexp.Regexp) []string {
		seen := map[string]bool{}
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			seen[m[1]] = true
		}
		var out []string
		for n := range seen {
			out = append(out, n)
		}
		sort.Strings(out)
		return out
	}
	// wrap for int, for List[int] and for string: three, whatever calls
	// them. The LLVM backend writes some functions as C beside its IR.
	re := regexp.MustCompile(`(?:\b|@ll_)(dxf_\w*wrap\w*)\(`)
	for backend, text := range map[string]string{"C": c, "LLVM": llc + ll} {
		if got := names(text, re); len(got) != 3 {
			t.Errorf("%s: wrap has %d instances, want 3 (int, List[int], string): %v", backend, len(got), got)
		}
	}
}
