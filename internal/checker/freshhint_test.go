package checker

import (
	"strings"
	"testing"
)

// TestFreshHintOnlyWhereFresh holds the hint to fresh() (freshOf) to a
// type that has one by borrow giving itself: a type that cannot be
// copied and has no fresh, or one whose fresh consumes it or gives
// something else, is told what it was told before.
func TestFreshHintOnlyWhereFresh(t *testing.T) {
	// main comes first, so that each use is checked before the fresh
	// it asks about: Spent's fresh consumes its receiver by inference
	// alone, which is known only once its body is read.
	const src = `fn main() {
    let p = Plain{ n: 1 }
    discard p.copy()
    let s = Spent{ n: 1 }
    discard s.copy()
    let o = Other{ n: 1 }
    discard o.copy()
}

struct Plain {
    n: int
}

fn (p: own Plain) drop() { }

struct Spent {
    n: int
}

fn (s: own Spent) drop() { }

fn (s: Spent) fresh() -> Spent {
    drop(s)
    return Spent{ n: 0 }
}

struct Other {
    n: int
}

fn (o: own Other) drop() { }

fn (o: Other) fresh() -> int => o.n
`
	_, errs := Check(Config{StdRoot: "../../std"}, "nohint.dx", []byte(src))
	if len(errs) != 3 {
		t.Fatalf("got %d errors, want 3: %v", len(errs), errs)
	}
	for _, e := range errs {
		msg := e.Error()
		if !strings.Contains(msg, "cannot be copied; it owns a unique resource") || strings.Contains(msg, "fresh") {
			t.Errorf("a type with no fresh() by borrow giving itself: %s", msg)
		}
	}
}
