package doc

import (
	"strings"
)

// Doc text is read as a small subset of Markdown, chosen so that a
// comment written as plain prose renders as it reads:
//
//   - blocks are separated by blank lines;
//   - a block whose first line is indented by two spaces or a tab is
//     code, up to the next line that is not indented;
//   - lines between ``` fences are code;
//   - a block whose first line starts with "- ", "* " or "1. " is a
//     list, one item per marker, other lines continuing the item;
//   - anything else is a paragraph, in which `x` is a code span.
//
// Nothing else is markup, and no HTML passes through: every character
// of the text is escaped.

type blockKind int

const (
	paragraph blockKind = iota
	codeBlock
	listBlock
)

type block struct {
	kind    blockKind
	lines   []string // of a paragraph or of code
	items   []string // of a list
	ordered bool
}

func isFence(line string) bool {
	return strings.HasPrefix(strings.TrimLeft(line, " "), "```")
}

func isIndented(line string) bool {
	return strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t")
}

// listMarker reports whether line starts a list item, and returns the
// item's text and whether the marker is a number.
func listMarker(line string) (text string, ordered, ok bool) {
	if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") {
		return strings.TrimSpace(line[2:]), false, true
	}
	i := 0
	for i < len(line) && i < 9 && line[i] >= '0' && line[i] <= '9' {
		i++
	}
	if i > 0 && i+1 < len(line) && (line[i] == '.' || line[i] == ')') && line[i+1] == ' ' {
		return strings.TrimSpace(line[i+2:]), true, true
	}
	return "", false, false
}

func parseBlocks(text string) []block {
	lines := strings.Split(text, "\n")
	var blocks []block
	i := 0
	for i < len(lines) {
		line := lines[i]
		switch {
		case strings.TrimSpace(line) == "":
			i++
		case isFence(line):
			b := block{kind: codeBlock}
			i++
			for i < len(lines) && !isFence(lines[i]) {
				b.lines = append(b.lines, lines[i])
				i++
			}
			i++ // the closing fence, or the end of the text
			blocks = append(blocks, b)
		case isIndented(line):
			b := block{kind: codeBlock}
			for i < len(lines) && (isIndented(lines[i]) || strings.TrimSpace(lines[i]) == "") {
				b.lines = append(b.lines, lines[i])
				i++
			}
			for len(b.lines) > 0 && strings.TrimSpace(b.lines[len(b.lines)-1]) == "" {
				b.lines = b.lines[:len(b.lines)-1]
			}
			b.lines = dedent(b.lines)
			blocks = append(blocks, b)
		default:
			if item, ordered, ok := listMarker(line); ok {
				b := block{kind: listBlock, ordered: ordered, items: []string{item}}
				i++
				for i < len(lines) && strings.TrimSpace(lines[i]) != "" && !isFence(lines[i]) {
					if item, _, ok := listMarker(lines[i]); ok {
						b.items = append(b.items, item)
					} else {
						b.items[len(b.items)-1] += "\n" + strings.TrimSpace(lines[i])
					}
					i++
				}
				blocks = append(blocks, b)
				continue
			}
			b := block{kind: paragraph}
			for i < len(lines) && strings.TrimSpace(lines[i]) != "" && !isFence(lines[i]) {
				b.lines = append(b.lines, strings.TrimSpace(lines[i]))
				i++
			}
			blocks = append(blocks, b)
		}
	}
	return blocks
}

// dedent removes the indentation the lines share.
func dedent(lines []string) []string {
	common := -1
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		n := len(l) - len(strings.TrimLeft(l, " \t"))
		if common < 0 || n < common {
			common = n
		}
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		if len(l) >= common && common > 0 {
			out[i] = l[common:]
		} else {
			out[i] = strings.TrimLeft(l, " \t")
		}
	}
	return out
}

// inline escapes text and turns `x` into a code span. A backquote with
// no partner stays a backquote.
func inline(sb *strings.Builder, text string) {
	for {
		open := strings.IndexByte(text, '`')
		if open < 0 {
			break
		}
		end := strings.IndexByte(text[open+1:], '`')
		if end <= 0 {
			if end == 0 {
				// An empty pair is two backquotes, not a span.
				sb.WriteString(esc(text[:open+2]))
				text = text[open+2:]
				continue
			}
			break
		}
		sb.WriteString(esc(text[:open]))
		sb.WriteString("<code>" + esc(text[open+1:open+1+end]) + "</code>")
		text = text[open+end+2:]
	}
	sb.WriteString(esc(text))
}

// docHTML renders doc text. Every tag it writes is its own; the text
// only ever appears escaped.
func docHTML(sb *strings.Builder, text string) {
	for _, b := range parseBlocks(text) {
		switch b.kind {
		case paragraph:
			sb.WriteString("<p>")
			inline(sb, strings.Join(b.lines, "\n"))
			sb.WriteString("</p>\n")
		case codeBlock:
			sb.WriteString("<pre><code>")
			sb.WriteString(esc(strings.Join(b.lines, "\n")))
			sb.WriteString("</code></pre>\n")
		case listBlock:
			tag := "ul"
			if b.ordered {
				tag = "ol"
			}
			sb.WriteString("<" + tag + ">\n")
			for _, item := range b.items {
				sb.WriteString("<li>")
				inline(sb, item)
				sb.WriteString("</li>\n")
			}
			sb.WriteString("</" + tag + ">\n")
		}
	}
}
