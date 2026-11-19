package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/poolpOrg/aljunalang/internal/format"
)

// maxStdinSource bounds what `aljuna fmt -` reads: a source file, not a
// stream.
const maxStdinSource = 64 << 20

// formatCommand is `aljuna fmt`. It rewrites every .aj file under the
// given paths in the canonical style (internal/format). -l, or -check,
// only lists the files that would change, and -d prints the changes as
// unified diffs; both exit 1 when there are any. A lone `-` formats
// standard input to standard output.
func formatCommand(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	const use = "usage: aljuna fmt [-l|-check|-d] PATH...\n       aljuna fmt -"
	list, diff := false, false
	for len(args) > 0 && len(args[0]) > 1 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "-l", "-check", "--check":
			list = true
		case "-d":
			diff = true
		default:
			fmt.Fprintf(stderr, "aljuna fmt: unknown flag %s\n%s\n", args[0], use)
			return 2
		}
		args = args[1:]
	}
	if len(args) == 0 {
		fmt.Fprintln(stderr, use)
		return 2
	}
	if len(args) == 1 && args[0] == "-" {
		return formatStdin(list, diff, stdin, stdout, stderr)
	}
	var files []string
	for _, a := range args {
		if a == "-" {
			fmt.Fprintln(stderr, "aljuna fmt: - is standard input and goes alone, without files")
			return 2
		}
		st, err := os.Stat(a)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if !st.IsDir() {
			files = append(files, a)
			continue
		}
		filepath.Walk(a, func(path string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() && strings.HasSuffix(path, ".aj") {
				files = append(files, path)
			}
			return nil
		})
	}
	status := 0
	for _, path := range files {
		src, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintln(stderr, err)
			status = 1
			continue
		}
		out, err := format.Source(path, src)
		if err != nil {
			fmt.Fprintln(stderr, err)
			status = 1
			continue
		}
		if string(out) == string(src) {
			continue
		}
		if list || diff {
			if list {
				fmt.Fprintln(stdout, path)
			}
			if diff {
				io.WriteString(stdout, unifiedDiff(path+".orig", path, string(src), string(out)))
			}
			status = 1
			continue
		}
		if err := os.WriteFile(path, out, 0o644); err != nil {
			fmt.Fprintln(stderr, err)
			status = 1
		}
	}
	return status
}

// formatStdin formats one file read from standard input. Nothing is
// written unless the whole of it formatted: an editor that pipes a
// buffer through must never get half of it back.
func formatStdin(list, diff bool, stdin io.Reader, stdout, stderr io.Writer) int {
	src, err := io.ReadAll(io.LimitReader(stdin, maxStdinSource+1))
	if err != nil {
		fmt.Fprintf(stderr, "aljuna fmt: reading standard input: %v\n", err)
		return 1
	}
	if len(src) > maxStdinSource {
		fmt.Fprintf(stderr, "aljuna fmt: standard input is larger than %d MiB, which is no source file\n", maxStdinSource>>20)
		return 1
	}
	out, err := format.Source("<stdin>", src)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if !list && !diff {
		if _, err := stdout.Write(out); err != nil {
			fmt.Fprintf(stderr, "aljuna fmt: %v\n", err)
			return 1
		}
		return 0
	}
	if string(out) == string(src) {
		return 0
	}
	if list {
		fmt.Fprintln(stdout, "<stdin>")
	}
	if diff {
		io.WriteString(stdout, unifiedDiff("<stdin>.orig", "<stdin>", string(src), string(out)))
	}
	return 1
}

// unifiedDiff is the change from a to b as `diff -u` writes it, with
// three lines of context; "" when they are equal.
func unifiedDiff(aName, bName, a, b string) string {
	if a == b {
		return ""
	}
	x, y := splitLines(a), splitLines(b)
	ops := diffLines(x, y)
	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s\n", aName, bName)
	const ctx = 3
	for i := 0; i < len(ops); {
		if ops[i].kind == ' ' {
			i++
			continue
		}
		// A hunk runs from ctx lines before this change to ctx lines
		// after the last change that is within 2*ctx lines of the one
		// before it.
		start := max(i-ctx, 0)
		end, gap := i, 0
		for j := i; j < len(ops) && gap <= 2*ctx; j++ {
			if ops[j].kind == ' ' {
				gap++
			} else {
				gap, end = 0, j
			}
		}
		end = min(end+ctx+1, len(ops))
		na, nb := 0, 0
		for _, op := range ops[start:end] {
			if op.kind != '+' {
				na++
			}
			if op.kind != '-' {
				nb++
			}
		}
		la, lb := ops[start].a+1, ops[start].b+1
		if na == 0 {
			la--
		}
		if nb == 0 {
			lb--
		}
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", la, na, lb, nb)
		for _, op := range ops[start:end] {
			out.WriteByte(op.kind)
			out.WriteString(op.text)
			if !strings.HasSuffix(op.text, "\n") {
				out.WriteString("\n\\ No newline at end of file\n")
			}
		}
		i = end
	}
	return out.String()
}

// diffOp is one line of a diff: kept (' '), removed ('-') or added
// ('+'), with the index it has, or would have, in each file.
type diffOp struct {
	kind byte
	text string
	a, b int
}

// splitLines cuts s after each newline.
func splitLines(s string) []string {
	var lines []string
	for s != "" {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			lines = append(lines, s)
			break
		}
		lines = append(lines, s[:i+1])
		s = s[i+1:]
	}
	return lines
}

// diffLines is a shortest edit script from x to y: the longest common
// subsequence of what is left once the common head and tail are set
// aside, which for a reformatted file is most of it.
func diffLines(x, y []string) []diffOp {
	head := 0
	for head < len(x) && head < len(y) && x[head] == y[head] {
		head++
	}
	tail := 0
	for tail < len(x)-head && tail < len(y)-head && x[len(x)-1-tail] == y[len(y)-1-tail] {
		tail++
	}
	mx, my := x[head:len(x)-tail], y[head:len(y)-tail]
	var ops []diffOp
	for k := 0; k < head; k++ {
		ops = append(ops, diffOp{' ', x[k], k, k})
	}
	if len(mx)*len(my) > 1<<24 {
		// Too much differs to align in reasonable memory: the middle
		// is shown as replaced whole, which is still a correct diff.
		for i, l := range mx {
			ops = append(ops, diffOp{'-', l, head + i, head})
		}
		for j, l := range my {
			ops = append(ops, diffOp{'+', l, head + len(mx), head + j})
		}
		mx, my = nil, nil
	}
	// lcs[i][j] is the length of the longest common subsequence of
	// mx[i:] and my[j:].
	w := len(my) + 1
	lcs := make([]int32, (len(mx)+1)*w)
	for i := len(mx) - 1; i >= 0; i-- {
		for j := len(my) - 1; j >= 0; j-- {
			switch {
			case mx[i] == my[j]:
				lcs[i*w+j] = lcs[(i+1)*w+j+1] + 1
			case lcs[(i+1)*w+j] >= lcs[i*w+j+1]:
				lcs[i*w+j] = lcs[(i+1)*w+j]
			default:
				lcs[i*w+j] = lcs[i*w+j+1]
			}
		}
	}
	i, j := 0, 0
	for i < len(mx) || j < len(my) {
		switch {
		case i < len(mx) && j < len(my) && mx[i] == my[j]:
			ops = append(ops, diffOp{' ', mx[i], head + i, head + j})
			i++
			j++
		case j == len(my) || (i < len(mx) && lcs[(i+1)*w+j] >= lcs[i*w+j+1]):
			ops = append(ops, diffOp{'-', mx[i], head + i, head + j})
			i++
		default:
			ops = append(ops, diffOp{'+', my[j], head + i, head + j})
			j++
		}
	}
	for k := 0; k < tail; k++ {
		ops = append(ops, diffOp{' ', x[len(x)-tail+k], len(x) - tail + k, len(y) - tail + k})
	}
	return ops
}
