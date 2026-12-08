package irharden

import (
	"strings"
	"testing"
)

// TestMissing: under a sanitizer that is a pass, a probe's answer with
// no sanitize_ attribute, or no answer, is an error; with one, or with
// no such sanitizer (none, or undefined alone), it is not.
func TestMissing(t *testing.T) {
	for _, c := range []struct {
		flags, attrs string
		err          bool
	}{
		{"-fsanitize=address", "", true},
		{"-fsanitize=address", "sspstrong", true},
		{"-fsanitize=thread -g", "sanitize_thread", false},
		{"-fsanitize=address,undefined", "sanitize_address sspstrong", false},
		{"-fsanitize=undefined", "", false},
		{"-O2", "", false},
	} {
		err := Missing("clang", strings.Fields(c.flags), strings.Fields(c.attrs))
		if (err != nil) != c.err {
			t.Errorf("Missing(%q, %q) = %v, want an error %v", c.flags, c.attrs, err, c.err)
		}
		if err != nil && !strings.Contains(err.Error(), "uninstrumented") {
			t.Errorf("Missing(%q, %q): %v does not say the IR would run uninstrumented", c.flags, c.attrs, err)
		}
	}
}

// TestIRFlags: the IR's compile takes the sanitizers' flags, the
// placement ones and -g, and nothing else of the C unit's.
func TestIRFlags(t *testing.T) {
	got := strings.Join(IRFlags(strings.Fields("-O1 -g -fsanitize=address -fno-sanitize=leak -fPIE -DX=1 -Wall")), " ")
	if want := "-g -fsanitize=address -fno-sanitize=leak -fPIE"; got != want {
		t.Errorf("IRFlags = %q, want %q", got, want)
	}
}
