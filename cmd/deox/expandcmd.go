package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/expand"
	"github.com/poolpOrg/deox/internal/types"
)

// expandCommand is `deox expand PATH NAME[TYPE, ...]`: a function that
// walks the fields of a type, as it is for those types, printed as
// source and checked beside the package it came from (docs/reflection.md).
// `deox expand PATH NAME` of a const prints the value the compiler
// computed for it, as the literal of a declaration that deox check
// accepts (docs/consteval.md).
func expandCommand(args []string, stdout, stderr io.Writer) int {
	const use = "usage: deox expand PATH NAME[TYPE, ...], or deox expand PATH CONST"
	if len(args) != 2 {
		fmt.Fprintln(stderr, use)
		return 2
	}
	path, call := args[0], args[1]
	open := strings.IndexByte(call, '[')
	if open < 0 {
		return expandConst(path, call, stdout, stderr)
	}
	if open == 0 || !strings.HasSuffix(call, "]") {
		fmt.Fprintf(stderr, "deox expand: %s names no type arguments; write NAME[TYPE], describe[Point]\n", call)
		return 2
	}
	name, typeArgs := call[:open], splitTop(call[open+1:len(call)-1])
	st, err := os.Stat(path)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	var src []byte
	if !st.IsDir() {
		if src, err = os.ReadFile(path); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	checkWith := func(overlay map[string][]byte) (*checker.Info, []*checker.Error) {
		cfg := checker.Config{StdRoot: stdRoot(), Target: tgt, Overlay: overlay}
		if src != nil {
			if text, ok := overlay[absPath(path)]; ok {
				return checker.Check(cfg, path, text)
			}
			return checker.Check(cfg, path, src)
		}
		return checker.CheckDir(cfg, path)
	}
	info, errs := checkWith(nil)
	if len(errs) > 0 {
		for _, e := range errs {
			fmt.Fprintln(stderr, e)
		}
		return 1
	}
	pkg := info.Packages[len(info.Packages)-1]
	var decl *checker.DeclInfo
	for _, d := range info.Decls[pkg] {
		if d.Func != nil && d.Func.Recv == nil && d.Func.Name() == name {
			decl = d
		}
	}
	if decl == nil {
		fmt.Fprintf(stderr, "deox expand: package %s has no function %s\n", pkg.Name, name)
		return 1
	}
	var targs []types.Type
	for _, a := range typeArgs {
		t, err := resolveType(info, pkg, a)
		if err != nil {
			fmt.Fprintf(stderr, "deox expand: %v\n", err)
			return 1
		}
		targs = append(targs, t)
	}
	file := decl.File
	text := src
	if text == nil {
		if text, err = os.ReadFile(file); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	_, out, err := expand.Func(info, pkg, text, decl.Decl.(*ast.FuncDecl), targs)
	if err != nil {
		fmt.Fprintf(stderr, "deox expand: %v\n", err)
		return 1
	}
	fmt.Fprint(stdout, out)
	// The second check: the expansion, beside the source it came from,
	// checked as any code is. What it finds is reported at its line in
	// what was printed.
	lines := strings.Count(string(text), "\n")
	if !strings.HasSuffix(string(text), "\n") {
		lines++
	}
	joined := append(append(append([]byte{}, text...), '\n'), out...)
	if !strings.HasSuffix(string(text), "\n") {
		lines--
	}
	_, errs = checkWith(map[string][]byte{absPath(file): joined})
	bad := 0
	for _, e := range errs {
		if absPath(e.File) == absPath(file) && e.Pos.Line > lines+1 {
			fmt.Fprintf(stderr, "expansion:%d:%d: %s\n", e.Pos.Line-lines-1, e.Pos.Col, e.Msg)
		} else {
			fmt.Fprintln(stderr, e)
		}
		bad++
	}
	if bad > 0 {
		fmt.Fprintf(stderr, "%d error(s) in the expansion\n", bad)
		return 1
	}
	return 0
}

func absPath(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return a
}

// splitTop splits a list of types at the commas outside brackets.
func splitTop(s string) []string {
	var out []string
	depth, at := 0, 0
	for i, r := range s {
		switch r {
		case '[':
			depth++
		case ']':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[at:i]))
				at = i + 1
			}
		}
	}
	return append(out, strings.TrimSpace(s[at:]))
}

// resolveType reads a type as the package would write it: Point,
// shape.Shape, Pair[int, string].
func resolveType(info *checker.Info, pkg *types.Package, s string) (types.Type, error) {
	base, args := s, []string(nil)
	if i := strings.IndexByte(s, '['); i > 0 && strings.HasSuffix(s, "]") {
		base, args = s[:i], splitTop(s[i+1:len(s)-1])
	}
	var obj types.Object
	if dot := strings.IndexByte(base, '.'); dot > 0 {
		for _, p := range info.Packages {
			if p.Name == base[:dot] {
				obj = p.Scope.LookupLocal(base[dot+1:])
			}
		}
	} else {
		obj = pkg.Scope.Lookup(base)
	}
	tn, ok := obj.(*types.TypeName)
	if !ok {
		return nil, fmt.Errorf("no type %s in package %s", base, pkg.Name)
	}
	if len(args) == 0 {
		return tn.Type, nil
	}
	n, ok := tn.Type.(*types.Named)
	if !ok || len(n.TypeParams) != len(args) {
		return nil, fmt.Errorf("%s does not take %d type argument(s)", base, len(args))
	}
	var targs []types.Type
	for _, a := range args {
		t, err := resolveType(info, pkg, a)
		if err != nil {
			return nil, err
		}
		targs = append(targs, t)
	}
	return n.Instantiate(targs), nil
}

// expandConst prints `const NAME: T = LITERAL`, the value the compiler
// computed for the const NAME of the package at path.
func expandConst(path, name string, stdout, stderr io.Writer) int {
	st, err := os.Stat(path)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	cfg := checker.Config{StdRoot: stdRoot(), Target: tgt}
	var info *checker.Info
	var errs []*checker.Error
	if st.IsDir() {
		info, errs = checker.CheckDir(cfg, path)
	} else {
		src, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		info, errs = checker.Check(cfg, path, src)
	}
	if len(errs) > 0 {
		for _, e := range errs {
			fmt.Fprintln(stderr, e)
		}
		return 1
	}
	pkg := info.Packages[len(info.Packages)-1]
	for _, d := range info.Decls[pkg] {
		vd, ok := d.Decl.(*ast.ValueDecl)
		if !ok || d.Var == nil || vd.Name != name {
			continue
		}
		if !vd.Const {
			fmt.Fprintf(stderr, "deox expand: %s is a let; only a const has a value the compiler must compute: declare it const %s\n", name, name)
			return 1
		}
		val := info.Values[vd.Value]
		if val == nil {
			fmt.Fprintf(stderr, "deox expand: %s is a constant the checker folds, written as it is: %s\n", name, name)
			return 1
		}
		lit, err := expand.ConstLiteral(d.Var.Type, val)
		if err != nil {
			fmt.Fprintf(stderr, "deox expand: %s cannot be written out: %v\n", name, err)
			return 1
		}
		fmt.Fprintf(stdout, "const %s: %s = %s\n", name, d.Var.Type, lit)
		return 0
	}
	for _, d := range info.Decls[pkg] {
		if d.Func != nil && d.Func.Recv == nil && d.Func.Name() == name {
			fmt.Fprintf(stderr, "deox expand: %s names no type arguments; write NAME[TYPE], describe[Point]\n", name)
			return 2
		}
	}
	fmt.Fprintf(stderr, "deox expand: package %s has no const %s\n", pkg.Name, name)
	return 1
}
