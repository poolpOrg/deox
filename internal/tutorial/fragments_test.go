package tutorial

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/format"
)

// specPages are the two reference texts whose code blocks are tied to
// no file: SPEC.md and SYNTAX.md. The tutorial's and the reference's
// blocks are compiled from files (TestBlocks); these were checked by
// nothing, and seven examples of SYNTAX stayed in a form deox fmt no
// longer writes from #848 until an audit found them.
var specPages = []string{"SPEC.md", "SYNTAX.md"}

// fragmentAllow lists the blocks that are not meant to parse: a
// signature with no body, a piece of grammar, a table of types, the
// spelling of a step of #608 that is not built. One per line, as
// PAGE: the block's first line; a line that starts with # is a comment.
const fragmentAllow = "testdata/spec-fragments.allow"

var specFence = regexp.MustCompile("(?ms)^```([^\n]*)\n(.*?)^```")

// codeOf is a line without its comment and with its runs of spaces
// made one: the formatter aligns comments, and a page may not.
func codeOf(line string) string {
	if i := strings.Index(line, "//"); i >= 0 {
		line = line[:i]
	}
	return strings.Join(strings.Fields(line), " ")
}

func codeLines(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if c := codeOf(l); c != "" {
			out = append(out, c)
		}
	}
	return out
}

// TestSpecFragments: every code block of SPEC.md and SYNTAX.md that
// parses, as a file or as the statements of a function, is what deox
// fmt writes, comments' alignment aside; and every block that does not
// parse is one the allow-list names. So an example cannot go stale
// when the language or the formatter changes: either it is still the
// formatter's output, or the test names it.
//
// A `...` in a block stands for what is left out and is read as a call.
func TestSpecFragments(t *testing.T) {
	allowed := map[string]bool{}
	data, err := os.ReadFile(fragmentAllow)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(data), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			allowed[l] = false
		}
	}
	parsed := 0
	for _, page := range specPages {
		src, err := os.ReadFile(filepath.Join("..", "..", page))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range specFence.FindAllSubmatchIndex(src, -1) {
			info := strings.TrimSpace(string(src[m[2]:m[3]]))
			if info != "" && info != "dx" && info != "dx fragment" {
				continue // output, shell, C, a file's tree
			}
			body := string(src[m[4]:m[5]])
			line := strings.Count(string(src[:m[4]]), "\n") + 1
			first := ""
			for _, l := range strings.Split(body, "\n") {
				if strings.TrimSpace(l) != "" {
					first = strings.TrimSpace(l)
					break
				}
			}
			key := page + ": " + first
			text := strings.ReplaceAll(strings.ReplaceAll(body, "{ ... }", "{ todo() }"), "...", "todo()")
			out, err := format.Source(page, []byte(text))
			if err != nil {
				// Statements: the body of a function.
				var sb strings.Builder
				sb.WriteString("fn fragment_() {\n")
				for _, l := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
					if strings.TrimSpace(l) != "" {
						sb.WriteString("    " + l)
					}
					sb.WriteString("\n")
				}
				sb.WriteString("}\n")
				text = sb.String()
				out, err = format.Source(page, []byte(text))
			}
			if err != nil {
				if _, ok := allowed[key]; !ok {
					t.Errorf("%s:%d: this block does not parse, as a file or as statements (%v).\nIf it is meant to be partial, add this line to %s:\n%s", page, line, err, fragmentAllow, key)
				} else {
					allowed[key] = true
				}
				continue
			}
			if _, ok := allowed[key]; ok {
				t.Errorf("%s:%d: this block parses now: remove its line from %s:\n%s", page, line, fragmentAllow, key)
				allowed[key] = true
			}
			parsed++
			want, have := codeLines(string(out)), codeLines(text)
			if strings.Join(want, "\n") == strings.Join(have, "\n") {
				continue
			}
			// The first line that differs says enough to find it.
			n := 0
			for n < len(want) && n < len(have) && want[n] == have[n] {
				n++
			}
			h, w := "(nothing)", "(nothing)"
			if n < len(have) {
				h = have[n]
			}
			if n < len(want) {
				w = want[n]
			}
			t.Errorf("%s:%d: this block is not what deox fmt writes; it has\n    %s\nand deox fmt writes\n    %s", page, line, h, w)
		}
	}
	var stale []string
	for k, seen := range allowed {
		if !seen {
			stale = append(stale, k)
		}
	}
	sort.Strings(stale)
	for _, k := range stale {
		t.Errorf("%s names a block that is no longer in its page: remove the line\n%s", fragmentAllow, k)
	}
	if parsed < 40 {
		t.Errorf("only %d blocks of %v parsed: has the pages' layout changed?", parsed, specPages)
	}
}
