package tutorial

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/token"
)

// referencePage is the page agents are given (docs/agent-reference.md).
const referencePage = docsRoot + "/reference.md"

// referenceBudget is the page's size in bytes: fifteen thousand tokens
// at 3.5 bytes a token, a ratio to be measured by the eval.
const referenceBudget = 52_000

// stdOnlyAttributes are refused outside the standard library, where
// they declare its builtin types; a program never writes them.
var stdOnlyAttributes = map[string]bool{"builtin": true, "shareable": true, "copyable": true}

func readReference(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(referencePage)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestReferenceBudget(t *testing.T) {
	if n := len(readReference(t)); n > referenceBudget {
		t.Errorf("%s is %d bytes, over its budget of %d: cut what no task needs before adding", referencePage, n, referenceBudget)
	}
}

var (
	refSpan   = regexp.MustCompile("`[^`]+`")
	fence     = regexp.MustCompile("(?s)```[^\n]*\n.*?```")
	word      = regexp.MustCompile(`@?[A-Za-z_][A-Za-z0-9_]*`)
	specPoint = regexp.MustCompile(`(SPEC|SYNTAX) §(\d+[a-z]?(?:\.\d+)*)`)
)

// TestReferenceClosedSets holds the page to naming, in code, every
// keyword and every attribute a program may write.
func TestReferenceClosedSets(t *testing.T) {
	page := readReference(t)
	inCode := map[string]bool{}
	blocks := fence.FindAllString(page, -1)
	spans := refSpan.FindAllString(fence.ReplaceAllString(page, ""), -1)
	for _, code := range append(blocks, spans...) {
		for _, w := range word.FindAllString(code, -1) {
			inCode[w] = true
		}
	}
	for _, k := range token.Words() {
		if !inCode[k] {
			t.Errorf("%s does not name the keyword %s in code", referencePage, k)
		}
	}
	for _, a := range checker.Attributes() {
		if !stdOnlyAttributes[a] && !inCode["@"+a] {
			t.Errorf("%s does not name the attribute @%s in code", referencePage, a)
		}
	}
}

// TestReferencePointers checks that every "SPEC §n" and "SYNTAX §n" of
// the page names a heading of that document.
func TestReferencePointers(t *testing.T) {
	page := readReference(t)
	headings := map[string]map[string]bool{}
	for _, doc := range []string{"SPEC", "SYNTAX"} {
		data, err := os.ReadFile("../../" + doc + ".md")
		if err != nil {
			t.Fatal(err)
		}
		headings[doc] = map[string]bool{}
		for _, line := range strings.Split(string(data), "\n") {
			if !strings.HasPrefix(line, "#") {
				continue
			}
			fields := strings.Fields(strings.TrimLeft(line, "#"))
			if len(fields) > 0 {
				headings[doc][strings.TrimSuffix(fields[0], ".")] = true
			}
		}
	}
	n := 0
	for _, m := range specPoint.FindAllStringSubmatch(page, -1) {
		n++
		if !headings[m[1]][m[2]] {
			t.Errorf("%s points at %s, which %s.md has no heading for", referencePage, m[0], m[1])
		}
	}
	if n == 0 {
		t.Errorf("%s points at no section of SPEC or SYNTAX: the pattern no longer matches", referencePage)
	}
}
