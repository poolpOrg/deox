package deoxlang

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// GitHub reads @word in Markdown as a mention of the user named word,
// and an attribute such as @noblock or @builtin is somebody's login: a
// page quoted into a pull request, an issue or a commit message would
// notify them. Inside a code span or a fenced block it is code, and
// GitHub leaves it alone, so an attribute in prose is written `@name`.

// A bareMention is an @word outside code, at a line of its file.
type bareMention struct {
	line int
	word string
}

// bareMentions returns the @words of a Markdown text that GitHub would
// take for mentions: outside fenced blocks and code spans (a span may
// run over the lines of its paragraph), and not part of an email
// address or a URL, which GitHub does not read as one. It reads the
// Markdown the repository writes, not every corner of CommonMark: an
// indented block is prose to it, so code goes in a fence.
func bareMentions(src string) []bareMention {
	var found []bareMention
	var para []string
	start := 0
	flush := func() {
		if len(para) > 0 {
			found = append(found, mentionsIn(para, start)...)
		}
		para = para[:0]
	}
	fence := ""
	for i, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		indent := len(line) - len(trimmed)
		if fence != "" {
			if indent <= 3 && strings.HasPrefix(trimmed, fence) && strings.Trim(strings.TrimRight(trimmed, " \t"), fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		if f := fenceOpening(trimmed); indent <= 3 && f != "" {
			flush()
			fence = f
			continue
		}
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		if len(para) == 0 {
			start = i + 1
		}
		para = append(para, line)
	}
	flush()
	return found
}

// fenceOpening returns the run of three or more backticks or tildes a
// line opens a fenced block with, or "".
func fenceOpening(line string) string {
	for _, c := range "`~" {
		n := 0
		for n < len(line) && rune(line[n]) == c {
			n++
		}
		if n >= 3 && !(c == '`' && strings.ContainsRune(line[n:], '`')) {
			return line[:n]
		}
	}
	return ""
}

// mentionsIn finds the mentions of a paragraph whose first line is the
// file's line start, blanking its code spans first.
func mentionsIn(lines []string, start int) []bareMention {
	text := []byte(strings.Join(lines, "\n"))
	for i := 0; i < len(text); {
		if text[i] != '`' {
			i++
			continue
		}
		j := i
		for j < len(text) && text[j] == '`' {
			j++
		}
		end := closingRun(text, j, j-i)
		if end < 0 {
			i = j
			continue
		}
		for k := i; k < end; k++ {
			if text[k] != '\n' {
				text[k] = ' '
			}
		}
		i = end
	}
	var found []bareMention
	for n, line := range strings.Split(string(text), "\n") {
		for i := 0; i < len(line); i++ {
			if line[i] != '@' || i+1 >= len(line) || !isWordByte(line[i+1]) || line[i+1] == '-' || line[i+1] == '_' {
				continue
			}
			if i > 0 && strings.IndexByte("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.+-%/:\\@", line[i-1]) >= 0 {
				continue // an email address, a URL, or an escaped @
			}
			j := i + 1
			for j < len(line) && isWordByte(line[j]) {
				j++
			}
			found = append(found, bareMention{start + n, line[i:j]})
			i = j - 1
		}
	}
	return found
}

// closingRun returns the end of the run of exactly n backticks at or
// after from that closes a code span, or -1.
func closingRun(text []byte, from, n int) int {
	for i := from; i < len(text); {
		if text[i] != '`' {
			i++
			continue
		}
		j := i
		for j < len(text) && text[j] == '`' {
			j++
		}
		if j-i == n {
			return j
		}
		i = j
	}
	return -1
}

func isWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_'
}

func TestBareMentions(t *testing.T) {
	for _, c := range []struct {
		src  string
		want []bareMention
	}{
		{"## @nopanic and the checks", []bareMention{{1, "@nopanic"}}},
		{"a function marked @noblock, or\n@builtin, parks", []bareMention{{1, "@noblock"}, {2, "@builtin"}}},
		{"## `@nopanic` and the checks", nil},
		{"`@c @packed`, ``@a ` b``, and `@kernel(workgroup:\nN)` too", nil},
		{"```\n@builtin pub fn name(s: string) -> size\n```\n", nil},
		{"  ~~~~ dx\n@test fn t() { }\n  ~~~~\n@after", []bareMention{{4, "@after"}}},
		{"| attr | meaning |\n|---|---|\n| @mmio | registers |", []bareMention{{3, "@mmio"}}},
		{"| `@mmio` | registers |", nil},
		{"mail gilles@example.com or https://example.com/@user, or \\@x", nil},
		{"a lone @ and @-1 and an @_x", nil},
		{"text `@unclosed and @real", []bareMention{{1, "@unclosed"}, {1, "@real"}}},
		{"para\n\n```\nfence\n```\n\n- item @here", []bareMention{{7, "@here"}}},
	} {
		if got := bareMentions(c.src); !reflect.DeepEqual(got, c.want) {
			t.Errorf("bareMentions(%q) = %v, want %v", c.src, got, c.want)
		}
	}
}

// TestMarkdownMentions fails on every @word of the repository's
// Markdown that GitHub would take for a mention, at its file and line.
// Agent worktrees, vendored code and what htdocs/build.py writes are
// not ours.
func TestMarkdownMentions(t *testing.T) {
	var bad []string
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".claude", ".git", "vendor", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".md") {
			return nil
		}
		if strings.HasPrefix(path, "htdocs"+string(filepath.Separator)) && path != filepath.Join("htdocs", "README.md") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range bareMentions(string(src)) {
			bad = append(bad, fmt.Sprintf("%s:%d: %s", filepath.ToSlash(path), m.line, m.word))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking the repository: %v", err)
	}
	if len(bad) > 0 {
		t.Errorf("GitHub reads these as mentions of a user; write each in backticks, `@name`:\n%s", strings.Join(bad, "\n"))
	}
}
