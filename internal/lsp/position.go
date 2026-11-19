package lsp

import (
	"fmt"
	"net/url"
	"path/filepath"
	"sort"
	"unicode/utf8"

	"github.com/poolpOrg/aljunalang/internal/token"
)

// text is a file's bytes with the offsets of its line starts. The
// compiler counts columns in bytes and the protocol in UTF-16 code
// units; every conversion between the two goes through here.
type text struct {
	src    []byte
	starts []int
}

func newText(src []byte) *text {
	t := &text{src: src, starts: []int{0}}
	for i, b := range src {
		if b == '\n' {
			t.starts = append(t.starts, i+1)
		}
	}
	return t
}

// lineEnd is the offset just past the last byte of a line, its line
// terminator excluded.
func (t *text) lineEnd(line int) int {
	end := len(t.src)
	if line+1 < len(t.starts) {
		end = t.starts[line+1] - 1
	}
	if end > t.starts[line] && t.src[end-1] == '\r' {
		end--
	}
	return end
}

// position converts a byte offset to a protocol position.
func (t *text) position(off int) Position {
	if off < 0 {
		off = 0
	}
	if off > len(t.src) {
		off = len(t.src)
	}
	line := sort.Search(len(t.starts), func(i int) bool { return t.starts[i] > off }) - 1
	return Position{Line: line, Character: utf16Len(t.src[t.starts[line]:off])}
}

// offset converts a protocol position to a byte offset. A position past
// the end of its line is the end of the line, and one past the last line
// the end of the text, as the protocol asks.
func (t *text) offset(p Position) int {
	if p.Line < 0 {
		return 0
	}
	if p.Line >= len(t.starts) {
		return len(t.src)
	}
	off, end := t.starts[p.Line], t.lineEnd(p.Line)
	units := 0
	for off < end && units < p.Character {
		r, size := utf8.DecodeRune(t.src[off:end])
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if units+w > p.Character {
			break // inside a surrogate pair: stay before the character
		}
		units += w
		off += size
	}
	return off
}

// offsetOf converts a compiler position, a one-based line and a
// one-based byte column, to a byte offset.
func (t *text) offsetOf(p token.Pos) int {
	if p.Line <= 0 {
		return 0
	}
	if p.Line > len(t.starts) {
		return len(t.src)
	}
	off := t.starts[p.Line-1] + p.Col - 1
	if off < t.starts[p.Line-1] {
		off = t.starts[p.Line-1]
	}
	if end := t.lineEnd(p.Line - 1); off > end {
		off = end
	}
	return off
}

// span is the protocol range of the bytes from lo to hi.
func (t *text) span(lo, hi int) Range {
	return Range{Start: t.position(lo), End: t.position(hi)}
}

// utf16Len counts the UTF-16 code units of UTF-8 bytes. A byte that is
// not valid UTF-8 counts as one unit, the replacement character an
// editor would show for it.
func utf16Len(b []byte) int {
	n := 0
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		if r >= 0x10000 {
			n++
		}
		n++
		b = b[size:]
	}
	return n
}

func isIdentByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// wordEnd is the end of the identifier that starts at off, or of the one
// character there when it starts none, so a diagnostic always covers
// something visible.
func (t *text) wordEnd(off int) int {
	end := off
	for end < len(t.src) && isIdentByte(t.src[end]) {
		end++
	}
	if end == off && off < len(t.src) && t.src[off] != '\n' && t.src[off] != '\r' {
		_, size := utf8.DecodeRune(t.src[off:])
		end = off + size
	}
	return end
}

// pathOf turns a file URI into a file path.
func pathOf(uri string) (string, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return "", fmt.Errorf("document URI %q: %w", uri, err)
	}
	if u.Scheme != "file" || u.Path == "" {
		return "", fmt.Errorf("document URI %q is not a file URI", uri)
	}
	return filepath.Clean(filepath.FromSlash(u.Path)), nil
}

// uriOf turns a file path into a file URI.
func uriOf(path string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
}
