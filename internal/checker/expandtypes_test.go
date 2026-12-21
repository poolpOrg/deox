package checker

import (
	"strings"
	"testing"
	"time"
)

// TestExpandingTypesEnd holds #1986: a generic type that holds itself
// at a larger instance made the check run without end, each walk over
// its fields meeting a new instance. It must end, with the error, for
// the issue's two programs used as they were met. The limit is generous:
// what is held is that the check ends, not how fast.
func TestExpandingTypesEnd(t *testing.T) {
	cases := []struct{ name, src string }{
		{"handle", "struct H[T] { s: Option[shared H[List[T]]] }\n\nfn main() {\n    let h = H[int]{ s: None }\n    discard h\n}\n"},
		{"tuple", "struct G[T] { s: Option[shared (Option[G[List[T]]], int)] }\n\nfn main() {\n    let g = G[int]{ s: None }\n    discard g\n}\n"},
		{"value", "struct V[T] { s: Option[V[(T, int)]] }\n\nfn mk[T]() -> V[T] => V[T]{ s: None }\n\nfn main() {\n    discard mk[int]()\n}\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			done := make(chan []*Error, 1)
			go func() {
				_, errs := Check(Config{StdRoot: stdRoot}, c.name+".dx", []byte(c.src))
				done <- errs
			}()
			select {
			case errs := <-done:
				found := false
				for _, e := range errs {
					if strings.Contains(e.Msg, "holds itself with ever larger types") {
						found = true
					}
				}
				if !found {
					t.Fatalf("no expansion error: %v", errs)
				}
			case <-time.After(2 * time.Minute):
				t.Fatal("the check did not end in two minutes")
			}
		})
	}
}
