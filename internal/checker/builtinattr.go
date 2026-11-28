package checker

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/parser"
)

// checkBuiltinAttr refuses @builtin outside the standard library (SPEC
// §8.2). A builtin's body is the runtime's, found by the package's name
// and the declaration's: a module package named after a std package
// could otherwise reach the runtime without unsafe, past the std
// package that wraps it, and with a signature of its own choosing.
func (c *Checker) checkBuiltinAttr(p *pkg, d ast.Decl) {
	var attrs []*ast.Attr
	name, recv := "", ""
	switch d := d.(type) {
	case *ast.FuncDecl:
		attrs, name = d.Attrs, d.Name
		switch {
		case d.Receiver != nil:
			recv = receiverName(d.Receiver.Type)
		case d.Owner != nil:
			recv = namedLast(d.Owner)
		}
	case *ast.StructDecl:
		attrs, name = d.Attrs, d.Name
	case *ast.EnumDecl:
		attrs, name = d.Attrs, d.Name
	case *ast.InterfaceDecl:
		attrs, name = d.Attrs, d.Name
	case *ast.TypeDecl:
		attrs, name = d.Attrs, d.Name
	case *ast.ValueDecl:
		attrs, name = d.Attrs, d.Name
	}
	var at *ast.Attr
	for _, a := range attrs {
		if a.Name == "builtin" {
			at = a
		}
	}
	if at == nil || c.dirInStd(p.Dir) {
		return
	}
	what := name
	if recv != "" {
		what = recv + "." + name
	}
	msg := "@builtin is for the standard library alone: its body is the runtime's, which a package outside std reaches only through std or unsafe"
	if std := c.stdBuiltin(p.Name, recv, name); std != "" {
		c.errorf(at.At, "%s; remove @builtin and call %s.%s, imported from \"%s\"", msg, filepath.Base(std), what, std)
		return
	}
	c.errorf(at.At, "%s; remove @builtin and give %s a body", msg, what)
}

// receiverName returns the name of a method's receiver type, through a
// reference.
func receiverName(t ast.Type) string {
	for {
		switch x := t.(type) {
		case *ast.NamedType:
			return namedLast(x)
		case *ast.RefType:
			t = x.Elem
		default:
			return ""
		}
	}
}

// namedLast returns the last part of a type's name.
func namedLast(t *ast.NamedType) string {
	if len(t.Path) == 0 {
		return ""
	}
	return t.Path[len(t.Path)-1]
}

// dirInStd reports whether dir lies under the standard library's root.
func (c *Checker) dirInStd(dir string) bool {
	if c.cfg.StdRoot == "" || dir == "" {
		return false
	}
	root, err := filepath.Abs(c.cfg.StdRoot)
	if err != nil {
		return false
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return false
	}
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	if d, err := filepath.EvalSymlinks(dir); err == nil {
		dir = d
	}
	rel, err := filepath.Rel(root, dir)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// stdBuiltin returns the import path of the std package named pkgName
// that declares the builtin recv.name, or "".
func (c *Checker) stdBuiltin(pkgName, recv, name string) string {
	if c.cfg.StdRoot == "" {
		return ""
	}
	found := ""
	filepath.WalkDir(c.cfg.StdRoot, func(path string, e os.DirEntry, err error) error {
		if err != nil || found != "" || !e.IsDir() || e.Name() != pkgName {
			return nil
		}
		files, _ := os.ReadDir(path)
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".dx") || strings.HasSuffix(f.Name(), "_test.dx") {
				continue
			}
			src, err := os.ReadFile(filepath.Join(path, f.Name()))
			if err != nil {
				continue
			}
			af, _ := parser.ParseFile(f.Name(), src)
			if af == nil {
				continue
			}
			for _, d := range af.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok || fd.Name != name || !hasAttr(fd.Attrs, "builtin") {
					continue
				}
				r := ""
				switch {
				case fd.Receiver != nil:
					r = receiverName(fd.Receiver.Type)
				case fd.Owner != nil:
					r = namedLast(fd.Owner)
				}
				if r == recv {
					rel, _ := filepath.Rel(c.cfg.StdRoot, path)
					found = filepath.ToSlash(rel)
					return filepath.SkipAll
				}
			}
		}
		return nil
	})
	return found
}
