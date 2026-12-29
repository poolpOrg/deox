package doc

import (
	"fmt"
	"github.com/poolpOrg/deox/internal/checker"
	"io"
	"strings"
)

const textIndent = "    "

// WriteText prints the package as `deox doc PATH` shows it: its name,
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
	group(len(p.Units))
	for _, v := range p.Units {
		sb.WriteString(v.Decl.String() + "\n")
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
		sb.WriteString(lastLine(f.Decl.String()) + usesNote(f) + "\n")
	}
	for _, t := range p.Types {
		sb.WriteString("\n")
		if t.Kind == "" {
			sb.WriteString("// methods on " + t.Name + "\n")
		} else {
			sb.WriteString(t.Summary.String() + typeAsksNote(t) + "\n")
		}
		for _, m := range t.Methods {
			sb.WriteString(textIndent + lastLine(m.Decl.String()) + usesNote(m) + "\n")
		}
	}
	_, err := io.WriteString(w, sb.String())
	return err
}

// WriteItems prints declarations in full, as `deox doc PATH NAME`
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
			full(&sb, it.Decl, withUses(it))
		case *Type:
			if it.Kind == "" {
				sb.WriteString("// methods on " + it.Name + "\n")
			} else {
				full(&sb, it.Decl, withTypeAsks(it))
			}
			for _, m := range it.Methods {
				sb.WriteString("\n")
				full(&sb, m.Decl, withUses(m))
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

// WriteBrief prints the declarations called names, as `deox doc -brief`
// shows them: one a line, the signature and the first sentence of its
// doc comment, a type followed by its methods. A name Find does not
// know is an error naming it, and nothing is printed.
func WriteBrief(w io.Writer, p *Package, names []string) error {
	var sb strings.Builder
	header(&sb, p)
	var missing []string
	for _, name := range names {
		items := p.Find(name)
		if len(items) == 0 {
			missing = append(missing, name)
		}
		for _, it := range items {
			switch it := it.(type) {
			case *Value:
				brief(&sb, "", it.Decl, it.Doc, "", "", nil)
			case *Func:
				brief(&sb, "", it.Decl, it.Doc, liesNote(it), it.Uses, it.Asks, it.Keeps...)
			case *Type:
				if it.Kind == "" {
					sb.WriteString("// methods on " + it.Name + "\n")
				} else {
					brief(&sb, "", it.Summary, it.Doc, "", "", it.Asks)
				}
				for _, m := range it.Methods {
					brief(&sb, textIndent, m.Decl, m.Doc, liesNote(m), m.Uses, m.Asks, m.Keeps...)
				}
			default:
				return fmt.Errorf("doc: cannot print an item of type %T", it)
			}
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("doc: package %s declares no %s", p.ImportPath, strings.Join(missing, ", "))
	}
	_, err := io.WriteString(w, sb.String())
	return err
}

// brief writes a declaration on one line, without its attributes and
// its pub, and the first sentence of its doc as a comment after it,
// with what it uses.
func brief(sb *strings.Builder, indent string, d Decl, doc, lies, uses string, asks []string, keeps ...string) {
	sb.WriteString(indent + strings.TrimPrefix(lastLine(d.String()), "pub "))
	s := FirstSentence(doc)
	if lies != "" {
		s = strings.TrimSpace(s + " " + capital(lies) + ".")
	}
	if len(asks) > 0 {
		s = strings.TrimSpace(s + " " + capital(checker.AsksWord) + " " + strings.Join(asks, ", ") + ".")
	}
	if len(keeps) > 0 {
		s = strings.TrimSpace(s + " Keeps " + strings.Join(keeps, ", ") + ".")
	}
	if uses != "" {
		s = strings.TrimSpace(s + " Uses " + uses + ".")
	}
	if s != "" {
		sb.WriteString("  // " + s)
	}
	sb.WriteString("\n")
}

// usesNote is what a listing writes after a function that uses
// something.
func usesNote(f *Func) string {
	var notes []string
	if note := liesNote(f); note != "" {
		notes = append(notes, note)
	}
	if len(f.Asks) > 0 {
		notes = append(notes, checker.AsksWord+" "+strings.Join(f.Asks, ", "))
	}
	if len(f.Keeps) > 0 {
		notes = append(notes, "keeps "+strings.Join(f.Keeps, ", "))
	}
	if f.Uses != "" {
		notes = append(notes, "uses "+f.Uses)
	}
	if len(notes) == 0 {
		return ""
	}
	return "  // " + strings.Join(notes, "; ")
}

// liesNote is what a listing says of a function whose result is a
// part of a parameter by its body, beside a signature that says -> T
// (#608 step 11): of a value, the cost `-> borrow T` used to tell; of
// a resource or a type parameter's, that it is lent (part 5).
func liesNote(f *Func) string {
	switch {
	case f.Lies == "":
		return ""
	case f.Lent:
		return "lent from " + f.Lies + ": used while " + f.Lies + " stays, not kept"
	}
	return "a part of " + f.Lies + ": no copy unless kept"
}

// liesLine says it as a sentence of the function's doc.
func liesLine(f *Func) string {
	switch {
	case f.Lies == "":
		return ""
	case f.Lent:
		return "Its result is lent from " + f.Lies + ", read from its body: a caller uses it while " + f.Lies + " stays as it is, and does not keep or move it."
	}
	return "Its result is a part of " + f.Lies + ", read from its body: a caller reads it where it lies, with no copy unless it keeps it."
}

// keepsLine says which parameters a function keeps, as a sentence of
// its doc: the declaration is printed as it is written, and a mode
// read from the body is not written.
func keepsLine(f *Func) string {
	switch n := len(f.Keeps); n {
	case 0:
		return ""
	case 1:
		return "Keeps " + f.Keeps[0] + ": the caller's value moves into the call."
	default:
		return "Keeps " + strings.Join(f.Keeps[:n-1], ", ") + " and " + f.Keeps[n-1] + ": the caller's values move into the call."
	}
}

// asksLine says which bounds a function's body asks of its type
// parameters, as a sentence of its doc: the declaration is printed as
// it is written, and a bound read from the body is not written.
func asksLine(f *Func) string {
	if len(f.Asks) == 0 {
		return ""
	}
	from := f.AsksFrom
	if from == "" {
		from = "the body"
	}
	return capital(checker.AsksWord) + " " + strings.Join(f.Asks, ", ") + ": read from " + from + ", and a call's type must meet it."
}

// typeAsksNote is what a listing writes after a private generic type
// whose fields ask its parameters' markers.
func typeAsksNote(t *Type) string {
	if len(t.Asks) == 0 {
		return ""
	}
	return "  // " + checker.AsksWord + " " + strings.Join(t.Asks, ", ")
}

// withTypeAsks is a type's doc with what its fields ask as its last
// paragraph: the declaration is printed as it is written, and a bound
// read from the fields is not written (SPEC §3.1).
func withTypeAsks(t *Type) string {
	if len(t.Asks) == 0 {
		return t.Doc
	}
	line := capital(checker.AsksWord) + " " + strings.Join(t.Asks, ", ") + ": read from " + checker.TypeAsksFrom + ", and an instance's type must meet it."
	if t.Doc == "" {
		return line
	}
	return strings.TrimRight(t.Doc, "\n") + "\n\n" + line
}

// capital is s with its first letter in upper case.
func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// withKeeps is a function's doc with what its body asks and what it
// keeps as its last paragraphs.
func withKeeps(f *Func) string {
	doc := f.Doc
	for _, line := range []string{liesLine(f), asksLine(f), keepsLine(f)} {
		if line == "" {
			continue
		}
		if doc == "" {
			doc = line
			continue
		}
		doc = strings.TrimRight(doc, "\n") + "\n\n" + line
	}
	return doc
}

// withUses is a function's doc with what it uses as its last paragraph.
func withUses(f *Func) string {
	doc := withKeeps(f)
	if f.Uses == "" {
		return doc
	}
	line := "Uses " + f.Uses + " (docs/capabilities.md)."
	if doc == "" {
		return line
	}
	return strings.TrimRight(doc, "\n") + "\n\n" + line
}

// FirstSentence is the doc text up to the first period that ends a
// sentence, on one line; the whole first paragraph when none does. A
// period ends a sentence when a word ends with it and a space or the
// end follows: the dots of `.` and `..` standing alone do not.
func FirstSentence(doc string) string {
	para, _, _ := strings.Cut(strings.TrimSpace(doc), "\n\n")
	s := strings.Join(strings.Fields(para), " ")
	for i := 1; i < len(s); i++ {
		if s[i] == '.' && s[i-1] != ' ' && s[i-1] != '.' && (i+1 == len(s) || s[i+1] == ' ') {
			return s[:i+1]
		}
	}
	return s
}
