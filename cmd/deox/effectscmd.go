package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// The commands of the checked effects (docs/effects.md, step 8): deox
// check -why prints why a function does not keep an effect, as the
// tree of what it reaches that breaks it; deox fix -effects writes on a
// package's pub functions the effects the checker infers for them.

// checkPackage checks the package at path, a directory or a file alone.
func checkPackage(path string) (*checker.Info, []*checker.Error, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	dir := path
	if !st.IsDir() {
		dir = filepath.Dir(path)
	}
	cfg := checker.Config{StdRoot: stdRootFor(dir)}
	if st.IsDir() {
		info, errs := checker.CheckDir(cfg, path)
		return info, errs, nil
	}
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	info, errs := checker.Check(cfg, path, src)
	return info, errs, nil
}

// effectName is a function as -why names it: Type.method, or pkg.fn.
func effectName(fn *types.Func) string {
	if fn.Recv != nil {
		return fn.Recv.Obj.Name() + "." + fn.Name()
	}
	if fn.Pkg != nil && fn.Pkg.Name != "" && !fn.Pkg.IsMain {
		return fn.Pkg.Name + "." + fn.Name()
	}
	return fn.Name()
}

// whyCommand is `deox check -why EFFECT PATH NAME`: every operation in
// NAME's reach that breaks EFFECT, under the calls that reach it.
func whyCommand(args []string, stdout, stderr io.Writer) int {
	const use = "usage: deox check -why noblock|noalloc|nopanic|realtime PATH NAME"
	if len(args) != 3 {
		fmt.Fprintln(stderr, use)
		return 2
	}
	eff, ok := checker.EffectNames[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "deox check -why: %s is not an effect: noblock, noalloc, nopanic or realtime\n", args[0])
		return 2
	}
	info, errs, err := checkPackage(args[1])
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	var fn *types.Func
	var names []string
	for _, f := range info.Funcs {
		if f.Pkg == nil || !f.Pkg.IsMain || f.Decl == nil || f.Decl.Body == nil {
			continue
		}
		n := effectName(f)
		names = append(names, n)
		if n == args[2] {
			fn = f
		}
	}
	if fn == nil {
		for _, e := range errs {
			fmt.Fprintln(stderr, e)
		}
		sort.Strings(names)
		fmt.Fprintf(stderr, "deox check -why: no function %s with a body in %s; there are %s\n", args[2], args[1], strings.Join(names, ", "))
		return 1
	}
	if info.Effects[fn]&eff != 0 {
		fmt.Fprintf(stdout, "%s keeps @%s\n", effectName(fn), args[0])
		return 0
	}
	at := func(file string, line int) string { return fmt.Sprintf("%s:%d", relPath(file), line) }
	seen := map[*types.Func]bool{}
	var walk func(f *types.Func, depth int, where string)
	walk = func(f *types.Func, depth int, where string) {
		indent := strings.Repeat("  ", depth)
		fmt.Fprintf(stdout, "%s%s  %s\n", indent, effectName(f), where)
		if seen[f] {
			return
		}
		seen[f] = true
		for _, s := range info.EffectSteps[f] {
			switch {
			case s.Callee != nil:
				if info.Effects[s.Callee]&eff == 0 {
					walk(s.Callee, depth+1, at(s.File, s.Pos.Line))
				}
			case s.Breaks&eff != 0:
				fmt.Fprintf(stdout, "%s  %s  %s\n", indent, at(s.File, s.Pos.Line), s.What)
			}
		}
	}
	walk(fn, 0, at(info.FuncFiles[fn], fn.Decl.At.Line))
	return 0
}

// effectsAttrs is what deox fix -effects writes for what a function
// keeps: the strongest that hold, since @realtime says the other three
// and @nopanic says @noalloc.
func effectsAttrs(keeps checker.Effect) []string {
	if keeps&checker.Realtime != 0 {
		return []string{"realtime"}
	}
	var out []string
	switch {
	case keeps&checker.NoPanic != 0:
		out = append(out, "nopanic")
	case keeps&checker.NoAlloc != 0:
		out = append(out, "noalloc")
	}
	if keeps&checker.NoBlock != 0 {
		out = append(out, "noblock")
	}
	return out
}

// fixEffects is deox fix -effects for one unit: the attributes the
// checker infers, written before each pub function of the package with
// a body that does not already declare them.
func fixEffects(u fixUnit) (map[string]*fixedFile, []string, error) {
	path := u.dir
	if u.file != "" {
		path = u.file
	}
	info, errs, err := checkPackage(path)
	if err != nil {
		return nil, nil, err
	}
	if len(errs) > 0 {
		return nil, nil, fmt.Errorf("%s does not check: %v; deox fix -effects writes effects on a package that does", path, errs[0])
	}
	type insert struct {
		off  int
		text string
		line int
		name string
	}
	byFile := map[string][]insert{}
	for d, f := range info.Funcs {
		if f.Pkg == nil || !f.Pkg.IsMain || !d.Pub || d.Body == nil || d.Name == "main" {
			continue
		}
		file := info.FuncFiles[f]
		if file == "" || strings.HasSuffix(file, "_test.dx") {
			continue
		}
		have := checker.DeclaredEffects(d.Attrs)
		want := info.Effects[f]
		if want&^have == 0 {
			continue
		}
		var attrs []string
		for _, a := range effectsAttrs(want) {
			// What the attribute says, implications included, unless
			// what is written says it already.
			if says := checker.DeclaredEffects([]*ast.Attr{{Name: a}}); says&^have != 0 {
				attrs = append(attrs, "@"+a)
			}
		}
		if len(attrs) == 0 {
			continue
		}
		start := d.At
		for _, a := range d.Attrs {
			if a.At.Offset < start.Offset {
				start = a.At
			}
		}
		byFile[file] = append(byFile[file], insert{off: start.Offset - (start.Col - 1), text: strings.Join(attrs, " "), line: start.Line, name: effectName(f)})
	}
	files := map[string]*fixedFile{}
	type note struct {
		file string
		line int
		text string
	}
	var made []note
	for file, ins := range byFile {
		old, err := os.ReadFile(file)
		if err != nil {
			return nil, nil, err
		}
		sort.Slice(ins, func(i, j int) bool { return ins[i].off > ins[j].off })
		text := string(old)
		for _, in := range ins {
			// The declaration's own indentation, which is the line's.
			indent := ""
			for i := in.off; i < len(text) && (text[i] == ' ' || text[i] == '\t'); i++ {
				indent += string(text[i])
			}
			text = text[:in.off] + indent + in.text + "\n" + text[in.off:]
			made = append(made, note{file, in.line, fmt.Sprintf("%s:%d: %s is %s", relPath(file), in.line, in.name, in.text)})
		}
		files[file] = &fixedFile{old: old, new: []byte(text)}
	}
	sort.Slice(made, func(i, j int) bool {
		if made[i].file != made[j].file {
			return made[i].file < made[j].file
		}
		return made[i].line < made[j].line
	})
	var notes []string
	for _, n := range made {
		notes = append(notes, n.text)
	}
	return files, notes, nil
}
