package doc

import (
	"fmt"
	"html"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// The pages are static and carry no script. They are written as
// well-formed XML (every element closed, the five predefined entities
// only), which HTML parsers read the same way and which lets a test
// parse them back strictly.

const style = `
:root { color-scheme: light dark; --fg: #1c1c1c; --bg: #ffffff; --dim: #5f6368; --box: #f4f4f5; --link: #0b57d0; --rule: #dcdcdc; }
@media (prefers-color-scheme: dark) {
  :root { --fg: #e3e3e3; --bg: #15171a; --dim: #9aa0a6; --box: #20242a; --link: #8ab4f8; --rule: #34383e; }
}
body { margin: 0 auto; padding: 1.5rem; max-width: 56rem; color: var(--fg); background: var(--bg); font: 1rem/1.5 system-ui, sans-serif; }
a { color: var(--link); text-decoration: none; }
a:hover { text-decoration: underline; }
nav { color: var(--dim); font-size: 0.9rem; }
h1 { font-size: 1.6rem; }
h2 { font-size: 1.25rem; margin-top: 2rem; border-bottom: 1px solid var(--rule); }
h3 { font-size: 1.05rem; margin-top: 1.6rem; }
h4 { font-size: 1rem; margin: 1.2rem 0 0 1.5rem; }
h3 a, h4 a { color: inherit; }
code, pre { font: 0.9rem/1.45 ui-monospace, monospace; }
pre { background: var(--box); padding: 0.6rem 0.8rem; border-radius: 4px; overflow-x: auto; }
.method { margin-left: 1.5rem; }
.index { list-style: none; padding-left: 0; }
.index ul { list-style: none; padding-left: 1.5rem; }
td { padding: 0.15rem 1rem 0.15rem 0; vertical-align: top; }
`

// esc escapes text for HTML and replaces what no XML or HTML document
// may contain: control characters and bytes that are not UTF-8.
func esc(s string) string {
	s = strings.Map(func(r rune) rune {
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f || r == 0xfffe || r == 0xffff {
			return '�'
		}
		return r
	}, s)
	return html.EscapeString(s)
}

// site resolves type references between the packages documented together.
type site struct {
	pages map[string]string          // import path -> page file
	types map[string]map[string]bool // import path -> declared type names
}

// pageName is the file a package's page is written to: its import path
// with dots for slashes, so the site is one flat directory.
func pageName(importPath string) string {
	name := strings.NewReplacer("/", ".", "\\", ".").Replace(importPath)
	if name == "index" {
		// index.html is the list of packages.
		name = "index_"
	}
	return name + ".html"
}

func newSite(pkgs []*Package) (*site, error) {
	s := &site{pages: map[string]string{}, types: map[string]map[string]bool{}}
	taken := map[string]string{}
	for _, p := range pkgs {
		page := pageName(p.ImportPath)
		if other, ok := taken[page]; ok {
			return nil, fmt.Errorf("doc: packages %s and %s would both be written to %s", other, p.ImportPath, page)
		}
		taken[page] = p.ImportPath
		s.pages[p.ImportPath] = page
		names := map[string]bool{}
		for _, t := range p.Types {
			if t.Kind != "" {
				names[t.Name] = true
			}
		}
		s.types[p.ImportPath] = names
	}
	return s, nil
}

// target returns the link for a type reference made in package from, or
// "" when its declaration is not in the generated set.
func (s *site) target(from *Package, pc Piece) string {
	if pc.Name == "" {
		return ""
	}
	if pc.Pkg == "" {
		if s.types[from.ImportPath][pc.Name] {
			return "#" + url.PathEscape(pc.Name)
		}
		// An unqualified name that the package does not declare is the
		// prelude's, or a built-in type, which has no declaration.
		pc.Pkg = "prelude"
	}
	if s.types[pc.Pkg][pc.Name] {
		return url.PathEscape(s.pages[pc.Pkg]) + "#" + url.PathEscape(pc.Name)
	}
	return ""
}

func (s *site) decl(sb *strings.Builder, from *Package, d Decl) {
	for _, pc := range d {
		if href := s.target(from, pc); href != "" {
			fmt.Fprintf(sb, `<a href="%s">%s</a>`, esc(href), esc(pc.Text))
		} else {
			sb.WriteString(esc(pc.Text))
		}
	}
}

func pageHead(sb *strings.Builder, title string) {
	sb.WriteString("<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\"/>\n")
	sb.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\"/>\n")
	sb.WriteString("<title>" + esc(title) + "</title>\n<style>" + style + "</style>\n</head>\n<body>\n")
}

// anchor writes a heading that is its own link target.
func anchor(sb *strings.Builder, tag, id, text string) {
	fmt.Fprintf(sb, "<%s id=\"%s\"><a href=\"#%s\">%s</a></%s>\n", tag, esc(id), esc(url.PathEscape(id)), esc(text), tag)
}

func (s *site) declBlock(sb *strings.Builder, from *Package, d Decl, doc string) {
	sb.WriteString("<pre>")
	s.decl(sb, from, d)
	sb.WriteString("</pre>\n")
	docHTML(sb, doc)
}

// page renders one package.
func (s *site) page(p *Package) string {
	var sb strings.Builder
	pageHead(&sb, p.ImportPath)
	sb.WriteString("<nav><a href=\"index.html\">Packages</a></nav>\n<main>\n")
	sb.WriteString("<h1>package " + esc(p.Name) + "</h1>\n")
	sb.WriteString("<p><code>import &quot;" + esc(p.ImportPath) + "&quot;</code></p>\n")
	docHTML(&sb, p.Doc)

	if len(p.Units)+len(p.Consts)+len(p.Vars)+len(p.Funcs)+len(p.Types) > 0 {
		sb.WriteString("<h2>Index</h2>\n<ul class=\"index\">\n")
		entry := func(id, text string) {
			fmt.Fprintf(&sb, "<li><a href=\"#%s\"><code>%s</code></a>", esc(url.PathEscape(id)), esc(text))
		}
		for _, v := range p.Units {
			entry(v.Name, v.Decl.String())
			sb.WriteString("</li>\n")
		}
		for _, v := range p.Consts {
			entry(v.Name, lastLine(v.Decl.String()))
			sb.WriteString("</li>\n")
		}
		for _, v := range p.Vars {
			entry(v.Name, lastLine(v.Decl.String()))
			sb.WriteString("</li>\n")
		}
		for _, f := range p.Funcs {
			entry(f.Name, lastLine(f.Decl.String()))
			sb.WriteString("</li>\n")
		}
		for _, t := range p.Types {
			if t.Kind == "" {
				entry(t.Name, "methods on "+t.Name)
			} else {
				entry(t.Name, t.Summary.String())
			}
			if len(t.Methods) > 0 {
				sb.WriteString("\n<ul>\n")
				for _, m := range t.Methods {
					entry(t.Name+"."+m.Name, lastLine(m.Decl.String()))
					sb.WriteString("</li>\n")
				}
				sb.WriteString("</ul>\n")
			}
			sb.WriteString("</li>\n")
		}
		sb.WriteString("</ul>\n")
	}

	values := func(title string, vs []*Value) {
		if len(vs) == 0 {
			return
		}
		sb.WriteString("<h2>" + title + "</h2>\n")
		for _, v := range vs {
			kw := "let "
			switch title {
			case "Variables":
				kw = "let mut "
			case "Units":
				kw = "unit "
			}
			anchor(&sb, "h3", v.Name, kw+v.Name)
			s.declBlock(&sb, p, v.Decl, v.Doc)
		}
	}
	values("Units", p.Units)
	values("Constants", p.Consts)
	values("Variables", p.Vars)
	if len(p.Funcs) > 0 {
		sb.WriteString("<h2>Functions</h2>\n")
		for _, f := range p.Funcs {
			anchor(&sb, "h3", f.Name, "fn "+f.Name)
			s.declBlock(&sb, p, f.Decl, f.Doc)
		}
	}
	if len(p.Types) > 0 {
		sb.WriteString("<h2>Types</h2>\n")
		for _, t := range p.Types {
			if t.Kind == "" {
				anchor(&sb, "h3", t.Name, "methods on "+t.Name)
			} else {
				anchor(&sb, "h3", t.Name, t.Kind+" "+t.Name)
				s.declBlock(&sb, p, t.Decl, t.Doc)
			}
			for _, m := range t.Methods {
				if m.OnType {
					anchor(&sb, "h4", t.Name+"."+m.Name, "fn "+t.Name+"."+m.Name)
				} else {
					anchor(&sb, "h4", t.Name+"."+m.Name, "fn ("+t.Name+") "+m.Name)
				}
				sb.WriteString("<div class=\"method\">\n")
				s.declBlock(&sb, p, m.Decl, m.Doc)
				sb.WriteString("</div>\n")
			}
		}
	}
	sb.WriteString("</main>\n</body>\n</html>\n")
	return sb.String()
}

// index renders the list of packages.
func (s *site) index(pkgs []*Package) string {
	var sb strings.Builder
	pageHead(&sb, "Packages")
	sb.WriteString("<main>\n<h1>Packages</h1>\n<table>\n")
	for _, p := range pkgs {
		fmt.Fprintf(&sb, "<tr><td><a href=\"%s\">%s</a></td><td>", esc(url.PathEscape(s.pages[p.ImportPath])), esc(p.ImportPath))
		inline(&sb, p.Synopsis())
		sb.WriteString("</td></tr>\n")
	}
	sb.WriteString("</table>\n</main>\n</body>\n</html>\n")
	return sb.String()
}

// Site renders the packages as a static site: a page per package and an
// index.html, by file name. Type names in signatures link to their
// declarations when those are among the packages.
func Site(pkgs []*Package) (map[string]string, error) {
	sorted := append([]*Package(nil), pkgs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].ImportPath < sorted[j].ImportPath })
	s, err := newSite(sorted)
	if err != nil {
		return nil, err
	}
	files := map[string]string{"index.html": s.index(sorted)}
	for _, p := range sorted {
		files[s.pages[p.ImportPath]] = s.page(p)
	}
	return files, nil
}

// WriteSite writes the site for pkgs into dir, creating it if needed.
// It writes its own pages and touches nothing else there.
func WriteSite(dir string, pkgs []*Package) error {
	files, err := Site(pkgs)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("doc: %w", err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			return fmt.Errorf("doc: %w", err)
		}
	}
	return nil
}
