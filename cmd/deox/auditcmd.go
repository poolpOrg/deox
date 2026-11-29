package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/types"
)

// auditCommand is `deox audit [-json] DIR` (docs/capabilities.md): for
// each module of the build of the package in DIR, the capabilities its
// code uses and where, its unsafe regions, its foreign declarations and
// the calls to them, over every hosted target.
func auditCommand(args []string, stdout, stderr io.Writer) int {
	asJSON := false
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "-json", "--json":
			asJSON = true
		default:
			fmt.Fprintf(stderr, "deox audit: unknown flag %s; `deox help audit` lists its flags\n", args[0])
			return 2
		}
		args = args[1:]
	}
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: deox audit [-json] DIR")
		return 2
	}
	return audit(stdRoot(), args[0], asJSON, stdout, stderr)
}

// auditUse is one line of the report: a capability used at a place, an
// unsafe region, a foreign declaration or a call to one.
type auditUse struct {
	Module  string   `json:"module"`
	Version string   `json:"version,omitempty"`
	Cap     string   `json:"cap"` // a capability, or calls
	File    string   `json:"file"`
	Line    int      `json:"line"`
	Col     int      `json:"col"`
	What    string   `json:"what"`
	Targets []string `json:"targets,omitempty"` // empty when every target that builds has it
	order   int
	seen    map[string]bool
}

// auditKinds is the order of a module's lines: the capabilities, then
// the calls to foreign functions.
var auditKinds = func() []string {
	var kinds []string
	for _, c := range checker.AllCaps() {
		kinds = append(kinds, c.String())
	}
	return append(kinds, "calls")
}()

// audit checks the package in dir for each hosted target and writes the
// report.
func audit(std, dir string, asJSON bool, stdout, stderr io.Writer) int {
	st, err := os.Stat(dir)
	if err != nil {
		fmt.Fprintln(stderr, "deox audit:", err)
		return 1
	}
	if !st.IsDir() {
		fmt.Fprintf(stderr, "deox audit: %s is a file; name the directory of the package to audit\n", dir)
		return 2
	}
	mod, err := checker.LoadModule(dir)
	if err != nil {
		fmt.Fprintln(stderr, "deox audit:", err)
		return 1
	}
	if mod == nil {
		fmt.Fprintf(stderr, "deox audit: %s is in no module (no deox.mod above it); the audit is per module\n", dir)
		return 2
	}
	var built, failed []string
	var refused []string // the grants exceeded, each once
	seenRefusal := map[string]bool{}
	uses := map[string]*auditUse{}
	modules := map[string]bool{}
	for _, tgt := range target.All() {
		if tgt.IsFreestanding() {
			continue
		}
		info, errs := checker.CheckDir(checker.Config{StdRoot: std, Target: tgt, IgnoreGrants: true}, dir)
		if len(errs) > 0 {
			if tgt == target.Host() {
				for _, e := range errs {
					fmt.Fprintln(stderr, e)
				}
				fmt.Fprintf(stderr, "%d error(s)\n", len(errs))
				return 1
			}
			failed = append(failed, tgt.String())
			continue
		}
		built = append(built, tgt.String())
		for _, e := range checker.GrantErrors(info, mod, std) {
			if msg := e.Error(); !seenRefusal[msg] {
				seenRefusal[msg] = true
				refused = append(refused, msg)
			}
		}
		auditTarget(info, mod, std, tgt.String(), uses, modules)
	}
	if len(built) == 0 {
		fmt.Fprintf(stderr, "deox audit: %s builds for no hosted target\n", dir)
		return 1
	}
	list := make([]*auditUse, 0, len(uses))
	for _, u := range uses {
		if len(u.seen) < len(built) {
			u.Targets = targetNames(u.seen, built)
		}
		list = append(list, u)
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		switch {
		case a.Module != b.Module:
			return moduleLess(a.Module, b.Module, mod.Prefix)
		case a.order != b.order:
			return a.order < b.order
		case a.File != b.File:
			return a.File < b.File
		case a.Line != b.Line:
			return a.Line < b.Line
		case a.Col != b.Col:
			return a.Col < b.Col
		}
		return a.What < b.What
	})
	if asJSON {
		enc := json.NewEncoder(stdout)
		for _, u := range list {
			if err := enc.Encode(u); err != nil {
				fmt.Fprintln(stderr, "deox audit:", err)
				return 1
			}
		}
		return refusals(refused, stderr)
	}
	names := make([]string, 0, len(modules))
	for m := range modules {
		names = append(names, m)
	}
	sort.Slice(names, func(i, j int) bool { return moduleLess(names[i], names[j], mod.Prefix) })
	for i, m := range names {
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		head := m
		if v := moduleVersion(mod, m); v != "" {
			head += " " + v
		}
		switch line, checked := mod.GrantOf(m); {
		case len(mod.Allow) == 0:
			if m == mod.Prefix {
				head += " (the root)"
			}
		case !checked:
			head += " (the root, not checked)"
		case line == nil:
			head += " (allowed: none)"
		case m == mod.Prefix:
			head += " (the root, allowed: " + line.Set.String() + ")"
		default:
			head += " (allowed: " + line.Set.String() + ")"
		}
		fmt.Fprintln(stdout, head)
		tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		kind := ""
		any := false
		for _, u := range list {
			if u.Module != m {
				continue
			}
			any = true
			label := ""
			if u.Cap != kind {
				label, kind = u.Cap, u.Cap
			}
			what := u.What
			if len(u.Targets) > 0 {
				what += " (" + strings.Join(u.Targets, ", ") + ")"
			}
			fmt.Fprintf(tw, "  %-7s %s:%d:%d\t%s\n", label, u.File, u.Line, u.Col, what)
		}
		tw.Flush()
		if !any {
			fmt.Fprintln(stdout, "  uses nothing")
		}
	}
	if len(failed) > 0 {
		fmt.Fprintf(stdout, "\nnot audited for %s, for which it does not build\n", strings.Join(failed, ", "))
	}
	return refusals(refused, stderr)
}

// refusals writes the grants of deox.mod that the build exceeds, and
// is the audit's exit status: 1 when there is one.
func refusals(refused []string, stderr io.Writer) int {
	sort.Strings(refused)
	for _, r := range refused {
		fmt.Fprintln(stderr, r)
	}
	if len(refused) > 0 {
		fmt.Fprintf(stderr, "%d grant(s) of %s exceeded\n", len(refused), checker.ManifestName)
		return 1
	}
	return 0
}

// auditTarget adds what one target's build uses to uses, and the
// modules of its packages to modules.
func auditTarget(info *checker.Info, mod *checker.Module, std, tgt string, uses map[string]*auditUse, modules map[string]bool) {
	stdAbs, _ := filepath.Abs(std)
	inStd := func(p *types.Package) bool {
		rel, err := filepath.Rel(stdAbs, p.Dir)
		return err == nil && !strings.HasPrefix(rel, "..")
	}
	moduleOf := map[*types.Package]string{}
	for _, p := range info.Packages {
		if !inStd(p) {
			m := modulePrefix(mod, p.Path)
			moduleOf[p] = m
			modules[m] = true
		}
	}
	add := func(m, kind, file string, line, col int, what string) {
		u := &auditUse{Module: m, Version: moduleVersion(mod, m), Cap: kind, File: moduleRel(mod, m, file), Line: line, Col: col, What: what}
		key := strings.Join([]string{u.Module, u.Cap, u.File, fmt.Sprint(u.Line, ":", u.Col), u.What}, "\x00")
		if old := uses[key]; old != nil {
			u = old
		} else {
			for i, k := range auditKinds {
				if k == kind {
					u.order = i
				}
			}
			u.seen = map[string]bool{}
			uses[key] = u
		}
		u.seen[tgt] = true
	}
	// What a module's code names outside the module, with what that
	// brings; and its own sites.
	report := func(m string, fc *checker.FuncCaps, in *types.Func) {
		for _, n := range fc.Names {
			callee := info.Caps.Funcs[n.Fn]
			if callee == nil || n.Fn.Pkg == nil {
				continue
			}
			if moduleOf[n.Fn.Pkg] == m {
				if n.Fn.Extern != "" {
					add(m, "calls", n.File, n.Pos.Line, n.Pos.Col, auditFuncName(n.Fn))
				}
				continue
			}
			for _, c := range checker.AllCaps() {
				if callee.Charged()&c != 0 {
					add(m, c.String(), n.File, n.Pos.Line, n.Pos.Col, auditFuncName(n.Fn))
				}
			}
		}
		for _, s := range fc.Own {
			what := s.What
			if s.What == "unsafe" && in != nil {
				what = "in " + auditFuncName(in)
				if lines := s.End.Line - s.Pos.Line + 1; s.End.Line > 0 {
					what += fmt.Sprintf(", %d line%s", lines, map[bool]string{true: "", false: "s"}[lines == 1])
				}
			} else if strings.HasPrefix(s.What, "asm") && in != nil {
				what += ", in " + auditFuncName(in)
			}
			add(m, s.Cap.String(), s.File, s.Pos.Line, s.Pos.Col, what)
		}
	}
	for fn, fc := range info.Caps.Funcs {
		if m, ok := moduleOf[fn.Pkg]; ok {
			report(m, fc, fn)
		}
	}
	for p, pc := range info.Caps.Packages {
		if m, ok := moduleOf[p]; ok {
			report(m, pc, nil)
		}
	}
}

// auditFuncName is a function as a caller writes it: pkg.name, or
// pkg.Type.name for a method or an associated function.
func auditFuncName(fn *types.Func) string {
	name := fn.Name()
	if fn.Recv != nil {
		name = fn.Recv.Obj.Name() + "." + name
	} else if fn.Decl != nil && fn.Decl.Owner != nil && len(fn.Decl.Owner.Path) > 0 {
		name = fn.Decl.Owner.Path[len(fn.Decl.Owner.Path)-1] + "." + name
	}
	if fn.Pkg != nil {
		name = fn.Pkg.Name + "." + name
	}
	return name
}

// modulePrefix is the module a package path belongs to: the longest
// prefix of the build's that matches it, as imports resolve.
func modulePrefix(mod *checker.Module, path string) string {
	best := ""
	try := func(prefix string) {
		if (path == prefix || strings.HasPrefix(path, prefix+"/")) && len(prefix) > len(best) {
			best = prefix
		}
	}
	try(mod.Prefix)
	for p := range mod.Deps {
		try(p)
	}
	if best == "" {
		return path
	}
	return best
}

// moduleVersion is what the report says of a dependency's version: the
// version deox.lock pins, or the directory of a local require.
func moduleVersion(mod *checker.Module, m string) string {
	if m == mod.Prefix {
		return ""
	}
	if e := mod.Lock[m]; e != nil {
		return e.Version
	}
	if dir, ok := mod.Deps[m]; ok {
		if rel, err := filepath.Rel(mod.Root, dir); err == nil {
			return filepath.ToSlash(rel)
		}
		return dir
	}
	return ""
}

// moduleRel is a file of module m relative to the module's root.
func moduleRel(mod *checker.Module, m, file string) string {
	root := mod.Root
	if m != mod.Prefix {
		root = mod.Deps[m]
	}
	if rel, err := filepath.Rel(root, file); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(file)
}

// moduleLess orders the root module first, then the others by prefix.
func moduleLess(a, b, root string) bool {
	if (a == root) != (b == root) {
		return a == root
	}
	return a < b
}

// targetNames writes the targets a line is seen on: an OS alone when it
// is seen on every architecture of that OS that builds.
func targetNames(seen map[string]bool, built []string) []string {
	byOS := map[string][]string{}
	for _, t := range built {
		os, _, _ := strings.Cut(t, "/")
		byOS[os] = append(byOS[os], t)
	}
	var out []string
	done := map[string]bool{}
	for _, t := range built {
		os, _, _ := strings.Cut(t, "/")
		if done[os] {
			continue
		}
		all := true
		for _, u := range byOS[os] {
			all = all && seen[u]
		}
		if all {
			out = append(out, os)
			done[os] = true
			continue
		}
		if seen[t] {
			out = append(out, t)
		}
	}
	return out
}
