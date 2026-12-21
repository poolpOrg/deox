package checker

import (
	"strings"
	"testing"
)

// funcMutation is a change a test makes to one function of a standard
// library file read as data (TestSecretsMLKEM, TestSecretsMLDSA): the
// function is found by its header, so that an edit elsewhere in it, or
// in the file, does not break the test (#1951).
type funcMutation struct {
	// header is the start of the function's header line, its name and
	// receiver: "fn compress(" or "fn (dk: Dk[K]) decaps(".
	header string
	// old, when set, is a text the body must hold once, replaced by new;
	// when empty, the whole body is replaced by new, which is then all
	// the case needs of the function: its parameters.
	old, new string
}

// mutateFunc applies m to src, the text of file. It fails the test
// saying which of the two went wrong: the function is gone, or the
// mutation no longer applies to its body.
func mutateFunc(t *testing.T, file, src string, m funcMutation) string {
	t.Helper()
	start := -1
	for off := 0; off < len(src); {
		i := strings.Index(src[off:], m.header)
		if i < 0 {
			break
		}
		i += off
		if i == 0 || src[i-1] == '\n' {
			if start >= 0 {
				t.Fatalf("%s holds two functions whose header starts %q: the case cannot tell which to change", file, m.header)
			}
			start = i
		}
		off = i + len(m.header)
	}
	if start < 0 {
		t.Fatalf("%s has no function whose header starts %q: the function this case changes is gone or renamed", file, m.header)
	}
	open := strings.Index(src[start:], "{\n")
	if open < 0 {
		t.Fatalf("%s: %q has no body opening on its header's line", file, m.header)
	}
	bodyStart := start + open + 2
	close := strings.Index(src[bodyStart:], "\n}\n")
	if close < 0 {
		t.Fatalf("%s: %q has no closing brace at the start of a line", file, m.header)
	}
	bodyEnd := bodyStart + close + 1
	body := src[bodyStart:bodyEnd]
	if m.old == "" {
		body = m.new
	} else {
		if n := strings.Count(body, m.old); n != 1 {
			t.Fatalf("%s: the body of %q holds the text this case changes %d times, not once: the mutation no longer applies to the function as it is\n%s", file, m.header, n, m.old)
		}
		body = strings.Replace(body, m.old, m.new, 1)
	}
	return src[:bodyStart] + body + src[bodyEnd:]
}
