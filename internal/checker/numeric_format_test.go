package checker

import (
	"strings"
	"testing"
)

// TestNumericFormats checks that a type parameter bounded by numeric
// formats in an f-string, since every type the bound admits does,
// and that one without a bound is still refused, with the fix.
func TestNumericFormats(t *testing.T) {
	src := `fn show[T: numeric](x: T) -> string {
    return f"{x}"
}
fn bare[T](x: T) -> string {
    return f"{x}"
}
fn main() {
    print(show(1) + show(2.5))
}
`
	_, errs := checkSource(t, src)
	if len(errs) != 1 || errs[0].Pos.Line != 5 || !strings.Contains(errs[0].Msg, "cannot format a value of type T") {
		t.Fatalf("want one error on line 5, the bare T; got %v", errs)
	}
}
