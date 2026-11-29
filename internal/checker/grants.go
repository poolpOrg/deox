package checker

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Grants (docs/capabilities.md): an allow line of the root manifest
// grants the packages under its prefix capabilities, and a package that
// uses more is refused, with the chain to what it reaches and the line
// that would allow it.

// Allow is `allow PREFIX CAP...` of a manifest.
type Allow struct {
	Prefix string
	Set    Cap
	Line   int
}

// parseAllow reads the fields of an allow line.
func parseAllow(fields []string, line int) (*Allow, error) {
	if len(fields) < 3 {
		return nil, fmt.Errorf("allow takes an import prefix and the capabilities it grants: %s, or none", capList())
	}
	a := &Allow{Prefix: strings.TrimSuffix(fields[1], "/"), Line: line}
	for _, name := range fields[2:] {
		if name == "none" {
			if len(fields) != 3 {
				return nil, fmt.Errorf("none grants nothing and stands alone; drop it, or the capabilities beside it")
			}
			continue
		}
		c, ok := capByName(name)
		if !ok {
			return nil, fmt.Errorf("unknown capability %q; allow takes %s, or none", name, capList())
		}
		if a.Set&c != 0 {
			return nil, fmt.Errorf("%s is listed twice", name)
		}
		a.Set |= c
	}
	return a, nil
}

func capByName(name string) (Cap, bool) {
	for _, n := range capNames {
		if n.name == name {
			return n.c, true
		}
	}
	return 0, false
}

func capList() string {
	var names []string
	for _, n := range capNames {
		names = append(names, n.name)
	}
	return strings.Join(names, ", ")
}

// capWhat is what a capability reaches, as a refusal says it.
var capWhat = map[Cap]string{
	CapFS:      "the file system",
	CapNet:     "the network",
	CapEnv:     "the environment",
	CapProcess: "processes and signals",
	CapClock:   "the wall clock",
	CapRandom:  "the system's entropy",
	CapFFI:     "C code",
	CapUnsafe:  "unsafe code",
}

// GrantOf returns the allow line that grants the package path, the
// longest whose prefix matches it, and whether the package is checked
// at all. Nothing is checked when the manifest has no allow line. A
// package of a dependency is always checked, and granted nothing when
// no line matches; a package of the root module is checked only when a
// line at or below the root's prefix matches it.
func (m *Module) GrantOf(path string) (*Allow, bool) {
	if m == nil || len(m.Allow) == 0 {
		return nil, false
	}
	under := func(path, prefix string) bool { return path == prefix || strings.HasPrefix(path, prefix+"/") }
	root := under(path, m.Prefix)
	var best *Allow
	for _, a := range m.Allow {
		if !under(path, a.Prefix) || (root && !under(a.Prefix, m.Prefix)) {
			continue
		}
		if best == nil || len(a.Prefix) > len(best.Prefix) {
			best = a
		}
	}
	return best, best != nil || !root
}

// ModuleOf returns the prefix of the module of the build that holds the
// package path: the longest that matches it, as imports resolve.
func (m *Module) ModuleOf(path string) string {
	best := ""
	try := func(prefix string) {
		if (path == prefix || strings.HasPrefix(path, prefix+"/")) && len(prefix) > len(best) {
			best = prefix
		}
	}
	try(m.Prefix)
	for p := range m.Deps {
		try(p)
	}
	return best
}

// checkGrants refuses the packages of the build that use more than the
// root manifest grants them.
func (c *Checker) checkGrants() {
	if c.cfg.IgnoreGrants || c.module == nil || len(c.module.Allow) == 0 {
		return
	}
	c.errors = append(c.errors, GrantErrors(c.info, c.module, c.cfg.StdRoot)...)
}

// GrantErrors compares what each package of a checked build uses with
// what the module's allow lines grant it, and returns an error for each
// capability a package uses beyond its grant, at the first place the
// package's code names what brings it.
func GrantErrors(info *Info, mod *Module, stdRoot string) []*Error {
	if mod == nil || len(mod.Allow) == 0 || info.Caps == nil {
		return nil
	}
	g := &granter{info: info, mod: mod, std: &Checker{cfg: Config{StdRoot: stdRoot}}}
	var errs []*Error
	for _, p := range info.Packages {
		pc := info.Caps.Packages[p]
		if pc == nil || g.inStd(p) {
			continue
		}
		line, checked := mod.GrantOf(p.Path)
		if !checked {
			continue
		}
		var granted Cap
		if line != nil {
			granted = line.Set
		}
		for _, n := range capNames {
			if pc.Set&^granted&n.c != 0 {
				if e := g.refuse(p, pc, n.c, line, granted|pc.Set); e != nil {
					errs = append(errs, e)
				}
			}
		}
	}
	return errs
}

type granter struct {
	info *Info
	mod  *Module
	std  *Checker // for dirInStd
}

func (g *granter) inStd(p *types.Package) bool { return p != nil && g.std.dirInStd(p.Dir) }

// exit is where code of one package names what brings a capability: a
// function outside the package, or a site of its own.
type exit struct {
	file string
	pos  token.Pos
	from *types.Func // nil for the package's own code
	to   *types.Func // nil for a site
	site *CapSite
}

// refuse builds the error for package p using c beyond its grant.
func (g *granter) refuse(p *types.Package, pc *FuncCaps, c Cap, line *Allow, want Cap) *Error {
	var exits []exit
	add := func(from *types.Func, fc *FuncCaps) {
		for _, n := range fc.Names {
			callee := g.info.Caps.Funcs[n.Fn]
			if callee == nil || n.Fn.Pkg == nil || n.Fn.Pkg == p || callee.Charged()&c == 0 {
				continue
			}
			exits = append(exits, exit{file: n.File, pos: n.Pos, from: from, to: n.Fn})
		}
		for i := range fc.Own {
			if s := &fc.Own[i]; s.Cap == c {
				exits = append(exits, exit{file: s.File, pos: s.Pos, from: from, site: s})
			}
		}
	}
	for fn, fc := range g.info.Caps.Funcs {
		if fn.Pkg == p && fc.Set&c != 0 {
			add(fn, fc)
		}
	}
	add(nil, pc)
	if len(exits) == 0 {
		return nil
	}
	sort.Slice(exits, func(i, j int) bool {
		a, b := exits[i], exits[j]
		switch {
		case a.file != b.file:
			return a.file < b.file
		case a.pos.Line != b.pos.Line:
			return a.pos.Line < b.pos.Line
		}
		return a.pos.Col < b.pos.Col
	})
	first := exits[0]
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s reaches %s, and %s ", p.Path, capWhat[c], ManifestName)
	switch {
	case line == nil:
		fmt.Fprintf(&sb, "allows it nothing: no allow line names it")
	case line.Set == 0:
		fmt.Fprintf(&sb, "allows it nothing (line %d)", line.Line)
	default:
		fmt.Fprintf(&sb, "allows it %s only (line %d)", line.Set, line.Line)
	}
	for _, hop := range g.chain(p, first, c) {
		sb.WriteString("\n    " + hop)
	}
	module := g.mod.ModuleOf(p.Path)
	if line == nil {
		fmt.Fprintf(&sb, "\n  if %s may use %s, add to %s\n    allow %s %s", module, capWhat[c], ManifestName, module, want)
	} else {
		fmt.Fprintf(&sb, "\n  if %s may use %s, change line %d of %s to\n    allow %s %s", line.Prefix, capWhat[c], line.Line, ManifestName, line.Prefix, want)
	}
	if module == g.mod.Prefix {
		sb.WriteString("\n  else remove the use")
	} else {
		fmt.Fprintf(&sb, "\n  else use a version of %s that does not, or remove the import", module)
	}
	return &Error{File: first.file, Pos: first.pos, Msg: sb.String()}
}

// chain writes the way from the package's first exit to what acquires
// the capability: each function called, by the shortest way, until one
// of the standard library or a site of a package's own.
func (g *granter) chain(p *types.Package, first exit, c Cap) []string {
	hops := []string{g.hop(first.from, p, first.file, first.pos, first.to, first.site)}
	if first.to == nil || g.inStd(first.to.Pkg) {
		return hops
	}
	type step struct {
		fn     *types.Func
		parent int
		hop    string
	}
	steps := []step{{fn: first.to, parent: -1}}
	seen := map[*types.Func]bool{first.to: true}
	end := -1
	var endHop string
	for i := 0; i < len(steps) && end < 0; i++ {
		u := steps[i].fn
		fc := g.info.Caps.Funcs[u]
		if fc == nil {
			continue
		}
		for j := range fc.Own {
			if s := &fc.Own[j]; s.Cap == c {
				end, endHop = i, g.hop(u, nil, s.File, s.Pos, nil, s)
				break
			}
		}
		if end >= 0 {
			break
		}
		if fc.Trust != nil && fc.Set&^trustCaps&c == 0 {
			// What the line trusts the C or unsafe code with.
			end, endHop = i, fmt.Sprintf("%s uses %s, and line %d of %s trusts %s with %s", capFuncName(u), fc.Set&fc.Trust.trusted(), fc.Trust.Line, ManifestName, fc.Trust.Prefix, fc.Trust.Set)
			break
		}
		for _, n := range fc.Names {
			callee := g.info.Caps.Funcs[n.Fn]
			if callee == nil || seen[n.Fn] {
				continue
			}
			set := callee.Set
			if n.Fn.Pkg != u.Pkg {
				set = callee.Charged()
			}
			if set&c == 0 {
				continue
			}
			seen[n.Fn] = true
			steps = append(steps, step{fn: n.Fn, parent: i, hop: g.hop(u, nil, n.File, n.Pos, n.Fn, nil)})
			if g.inStd(n.Fn.Pkg) {
				end = len(steps) - 1
				break
			}
		}
	}
	if end < 0 {
		return hops
	}
	var rest []string
	if endHop != "" {
		rest = append(rest, endHop)
	}
	for i := end; steps[i].parent >= 0; i = steps[i].parent {
		rest = append(rest, steps[i].hop)
	}
	for i := len(rest) - 1; i >= 0; i-- {
		hops = append(hops, rest[i])
	}
	return hops
}

// hop is one line of a chain: from names to at a place, or has a site.
func (g *granter) hop(from *types.Func, p *types.Package, file string, pos token.Pos, to *types.Func, site *CapSite) string {
	where := fmt.Sprintf("(%s:%s)", g.rel(file), pos)
	who := ""
	switch {
	case from != nil:
		who = capFuncName(from)
	case p != nil:
		who = "a package-level value of " + p.Path
	}
	if site != nil {
		if from == nil && p != nil {
			who = p.Path
		}
		what := site.What
		if what == "unsafe" {
			what = "an unsafe block"
		}
		return fmt.Sprintf("%s has %s %s", who, what, where)
	}
	return fmt.Sprintf("%s calls %s %s", who, capFuncName(to), where)
}

// rel writes a file relative to the root module's directory.
func (g *granter) rel(file string) string {
	if r, err := filepath.Rel(g.mod.Root, file); err == nil {
		return filepath.ToSlash(r)
	}
	return filepath.ToSlash(file)
}

// capFuncName is a function as a caller writes it: pkg.name, or
// pkg.Type.name for a method or an associated function.
func capFuncName(fn *types.Func) string {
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
