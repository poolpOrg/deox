package doc

import (
	"fmt"
	"io"
	"strings"
)

const textIndent = "    "

// WriteText prints the package as `aljuna doc PATH` shows it: its name,
// its overview, then one line per declaration, methods under their type.
func WriteText(w io.Writer, p *Package) error {
	var sb strings.Builder
	header(&sb, p)
	if p.Doc != "" {
		sb.WriteString("\n")
		indented(&sb, p.Doc)
	}
	group := func(n int) {
		if n > 0 {
			sb.WriteString("\n")
		}
	}
	group(len(p.Consts))
	for _, v := range p.Consts {
		sb.WriteString(lastLine(v.Decl.String()) + "\n")
	}
	group(len(p.Vars))
	for _, v := range p.Vars {
		sb.WriteString(lastLine(v.Decl.String()) + "\n")
	}
	group(len(p.Funcs))
	for _, f := range p.Funcs {
		sb.WriteString(lastLine(f.Decl.String()) + "\n")
	}
	for _, t := range p.Types {
		sb.WriteString("\n")
		if t.Kind == "" {
			sb.WriteString("// methods on " + t.Name + "\n")
		} else {
			sb.WriteString(t.Summary.String() + "\n")
		}
		for _, m := range t.Methods {
			sb.WriteString(textIndent + lastLine(m.Decl.String()) + "\n")
		}
	}
	_, err := io.WriteString(w, sb.String())
	return err
}

// WriteItems prints declarations in full, as `aljuna doc PATH NAME`
// shows them: each as source with its doc text below, a type followed
// by its methods.
func WriteItems(w io.Writer, p *Package, items []Item) error {
	var sb strings.Builder
	header(&sb, p)
	for _, it := range items {
		sb.WriteString("\n")
		switch it := it.(type) {
		case *Value:
			full(&sb, it.Decl, it.Doc)
		case *Func:
			full(&sb, it.Decl, it.Doc)
		case *Type:
			if it.Kind == "" {
				sb.WriteString("// methods on " + it.Name + "\n")
			} else {
				full(&sb, it.Decl, it.Doc)
			}
			for _, m := range it.Methods {
				sb.WriteString("\n")
				full(&sb, m.Decl, m.Doc)
			}
		default:
			return fmt.Errorf("doc: cannot print an item of type %T", it)
		}
	}
	_, err := io.WriteString(w, sb.String())
	return err
}

// WriteList prints one line per package, its import path and synopsis.
func WriteList(w io.Writer, pkgs []*Package) error {
	width := 0
	for _, p := range pkgs {
		if len(p.ImportPath) > width {
			width = len(p.ImportPath)
		}
	}
	var sb strings.Builder
	for _, p := range pkgs {
		line := fmt.Sprintf("%-*s  %s", width, p.ImportPath, p.Synopsis())
		sb.WriteString(strings.TrimRight(line, " ") + "\n")
	}
	_, err := io.WriteString(w, sb.String())
	return err
}

func header(sb *strings.Builder, p *Package) {
	sb.WriteString("package " + p.Name)
	if p.ImportPath != p.Name {
		fmt.Fprintf(sb, " // import %q", p.ImportPath)
	}
	sb.WriteString("\n")
}

func full(sb *strings.Builder, d Decl, doc string) {
	sb.WriteString(d.String() + "\n")
	if doc != "" {
		indented(sb, doc)
	}
}

func indented(sb *strings.Builder, text string) {
	for _, line := range strings.Split(text, "\n") {
		if line == "" {
			sb.WriteString("\n")
		} else {
			sb.WriteString(textIndent + line + "\n")
		}
	}
}

// lastLine drops the attribute line a printed declaration may start with.
func lastLine(s string) string {
	return s[strings.LastIndexByte(s, '\n')+1:]
}
