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
		// Each sanitizer asked for needs its own attribute (#1376).
		{"-fsanitize=thread", "sanitize_address", true},
		{"-fsanitize=address -fsanitize=thread", "sanitize_address", true},
		{"-fsanitize=hwaddress", "sanitize_hwaddress", false},
		// One turned off again asks for nothing (#1376).
		{"-fsanitize=address -fno-sanitize=address", "", false},
		{"-fsanitize=address,thread -fno-sanitize=thread", "sanitize_address", false},
		{"-fsanitize=address -fno-sanitize=all", "", false},
		{"-fno-sanitize=address -fsanitize=address", "", true},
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

// TestPassSanitizers: which pass sanitizers flags leave on, clang's
// way, left to right.
func TestPassSanitizers(t *testing.T) {
	for flags, want := range map[string]string{
		"-fsanitize=thread":                                     "thread",
		"-O2 -fsanitize=address,undefined":                      "address",
		"-fsanitize=address -fno-sanitize=address":              "",
		"-fsanitize=address,memory -fno-sanitize=address":       "memory",
		"-fsanitize=address -fno-sanitize=leak":                 "address",
		"-fsanitize=thread -fno-sanitize=all -fsanitize=memory": "memory",
		"-fsanitize-recover=address":                            "",
	} {
		if got := strings.Join(PassSanitizers(strings.Fields(flags)), ","); got != want {
			t.Errorf("PassSanitizers(%q) = %q, want %q", flags, got, want)
		}
	}
}
