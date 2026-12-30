package doc

import (
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/checker"
	platform "github.com/poolpOrg/deox/internal/target"
)

const usageText = `usage: deox doc [-all] [-target OS/ARCH] PATH [NAME]
       deox doc [-all] [-target OS/ARCH] -brief PATH NAME...
       deox doc [-all] [-target OS/ARCH] -html -o DIR PATH...

PATH is a package directory, a .dx file, or a standard library package
by its import path (strings, net); std is the whole standard library.
NAME is a declaration, or Type.method; PATH.NAME is the same in one word.
-brief prints each NAME on one line, its signature and the first
sentence of its doc, a type with its methods below it.
-all includes what is not exported. -target documents the files another
platform builds (default: this machine, or $DEOX_OS/$DEOX_ARCH).
A function is followed by the capabilities it uses (fs, net, ...;
docs/capabilities.md) and by the parameters it keeps, which its body
says and its declaration does not: the caller's value moves into the
call. Both when the package checks; -html does not check.
`

// Main runs `deox doc` with the arguments after the subcommand and
// returns the exit status. stdRoot locates the standard library; it is
// only called when an argument names a standard library package.
func Main(args []string, stdRoot func() string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("doc", flag.ContinueOnError)
	fl.SetOutput(stderr)
	fl.Usage = func() { fmt.Fprint(stderr, usageText) }
	all := fl.Bool("all", false, "")
	asHTML := fl.Bool("html", false, "")
	asBrief := fl.Bool("brief", false, "")
	out := fl.String("o", "", "")
	targetName := fl.String("target", "", "")
	if err := fl.Parse(args); err != nil {
		return 2
	}
	rest := fl.Args()
	tg, err := targetFor(*targetName, os.Getenv)
	if err != nil {
		fmt.Fprintln(stderr, "doc:", err)
		return 2
	}
	c := &cli{opts: Options{All: *all, Target: tg}, stdRoot: stdRoot, stderr: stderr}
	switch {
	case *asHTML && *asBrief:
		fl.Usage()
		return 2
	case *asBrief:
		if *out != "" || len(rest) < 2 {
			fl.Usage()
			return 2
		}
		err = c.brief(rest[0], rest[1:], stdout)
	case *asHTML:
		if *out == "" || len(rest) == 0 {
			fl.Usage()
			return 2
		}
		err = c.html(*out, rest, stdout)
	case *out != "" || len(rest) < 1 || len(rest) > 2:
		fl.Usage()
		return 2
	default:
		err = c.text(rest, stdout)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if c.incomplete {
		return 1
	}
	return 0
}

// targetFor is the platform to document: the one named, else the one
// $DEOX_OS and $DEOX_ARCH name, each standing for the host's when
// unset, else the host.
func targetFor(name string, getenv func(string) string) (platform.Target, error) {
	if name != "" {
		t, err := platform.Parse(name)
		if err != nil {
			return platform.Target{}, fmt.Errorf("-target: %w", err)
		}
		return t, nil
	}
	o, a := getenv("DEOX_OS"), getenv("DEOX_ARCH")
	if o == "" && a == "" {
		// The zero value, which is the host's, and lets a package with
		// no files of the host's be documented for a freestanding
		// target instead (freestandingDocs).
		return platform.Target{}, nil
	}
	h := platform.Host()
	if o == "" {
		o = h.OS
	}
	if a == "" {
		a = h.Arch
	}
	t, err := platform.Parse(o + "/" + a)
	if err != nil {
		return platform.Target{}, fmt.Errorf("$DEOX_OS/$DEOX_ARCH: %w", err)
	}
	return t, nil
}

type cli struct {
	opts       Options
	stdRoot    func() string
	stderr     io.Writer
	incomplete bool // a declaration was not printed in full
}

// target is one package to document.
type target struct {
	path       string
	importPath string // "" lets Build derive it
}

// resolve turns an argument into packages: `std`, a path that exists,
// or a standard library import path, in that order. A directory named
// std is reached as ./std.
func (c *cli) resolve(arg string) ([]target, error) {
	if arg == "std" {
		return c.stdPackages()
	}
	if st, err := os.Stat(arg); err == nil {
		t := target{path: arg}
		if st.IsDir() {
			// A package inside a standard library source tree is named
			// as the compiler names it there.
			if abs, err := filepath.Abs(arg); err == nil {
				if root, ok := stdTreeOf(abs); ok {
					if rel, err := filepath.Rel(root, abs); err == nil {
						t.importPath = filepath.ToSlash(rel)
					}
				}
			}
		}
		return []target{t}, nil
	}
	if arg != "" && !filepath.IsAbs(arg) && !strings.Contains(arg, "\\") && filepath.IsLocal(filepath.FromSlash(arg)) {
		dir := filepath.Join(c.stdRoot(), filepath.FromSlash(arg))
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			return []target{{path: dir, importPath: arg}}, nil
		}
	}
	return nil, fmt.Errorf("doc: %s is not a file, a directory or a standard library package", arg)
}

// stdPackages lists every directory of the standard library that holds
// source for this platform.
func (c *cli) stdPackages() ([]target, error) {
	root := c.stdRoot()
	var targets []target
	seen := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// A test file is no package's reason to be listed: FileBuiltFor
		// takes one as its build would.
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".dx") || strings.HasSuffix(d.Name(), "_test.dx") {
			return nil
		}
		// A package for freestanding targets alone is listed too, as
		// Build documents it (freestandingDocs). A file counts as the
		// build reads it: its name and its @build conditions.
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !checker.FileBuiltFor(c.opts.Target.Resolve(), path, src) && (c.opts.Target != (platform.Target{}) || !checker.FileBuiltFor(freestandingDocs, path, src)) {
			return nil
		}
		dir := filepath.Dir(path)
		if seen[dir] {
			return nil
		}
		seen[dir] = true
		rel, err := filepath.Rel(root, dir)
		if err != nil {
			return err
		}
		targets = append(targets, target{path: dir, importPath: filepath.ToSlash(rel)})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("doc: reading the standard library: %w", err)
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].importPath < targets[j].importPath })
	return targets, nil
}

func (c *cli) build(t target, opts Options) (*Package, error) {
	opts.ImportPath = t.importPath
	p, err := Build(t.path, opts)
	if err != nil {
		return nil, err
	}
	for _, problem := range p.Problems {
		fmt.Fprintf(c.stderr, "doc: %s: %s\n", p.ImportPath, problem)
		c.incomplete = true
	}
	return p, nil
}

func (c *cli) buildAll(targets []target) ([]*Package, error) {
	var pkgs []*Package
	for _, t := range targets {
		p, err := c.build(t, c.opts)
		if err != nil {
			return nil, err
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

func (c *cli) text(args []string, stdout io.Writer) error {
	arg, name := args[0], ""
	if len(args) == 2 {
		name = args[1]
	}
	targets, err := c.resolve(arg)
	if err != nil && name == "" {
		// PATH.NAME in one word: the name is what follows the last dot,
		// or the last two for Type.method.
		rest := arg
		for i := 0; i < 2 && targets == nil; i++ {
			dot := strings.LastIndexByte(rest, '.')
			if dot <= 0 || strings.ContainsAny(arg[dot+1:], `/\`) {
				// What follows the dot is part of a path, not a name.
				break
			}
			rest = rest[:dot]
			if ts, rerr := c.resolve(rest); rerr == nil {
				targets, name, err = ts, arg[dot+1:], nil
			}
		}
	}
	if err != nil {
		return err
	}
	if len(targets) != 1 {
		if name != "" {
			return fmt.Errorf("doc: std is every package; name one to look up %s in it", name)
		}
		pkgs, err := c.buildAll(targets)
		if err != nil {
			return err
		}
		return WriteList(stdout, pkgs)
	}
	opts := c.opts
	opts.StdRoot = c.stdRoot()
	p, err := c.build(targets[0], opts)
	if err != nil {
		return err
	}
	if name == "" {
		return WriteText(stdout, p)
	}
	items := p.Find(name)
	if len(items) == 0 {
		if !c.opts.All {
			if q, err := Build(targets[0].path, Options{All: true, ImportPath: targets[0].importPath}); err == nil && len(q.Find(name)) > 0 {
				return fmt.Errorf("doc: %s is not exported from package %s; -all shows it", name, p.ImportPath)
			}
		}
		return fmt.Errorf("doc: package %s declares no %s", p.ImportPath, name)
	}
	return WriteItems(stdout, p, items)
}

func (c *cli) brief(arg string, names []string, stdout io.Writer) error {
	targets, err := c.resolve(arg)
	if err != nil {
		return err
	}
	if len(targets) != 1 {
		return fmt.Errorf("doc: std is every package; name one to look up %s in it", names[0])
	}
	opts := c.opts
	opts.StdRoot = c.stdRoot()
	p, err := c.build(targets[0], opts)
	if err != nil {
		return err
	}
	return WriteBrief(stdout, p, names)
}

func (c *cli) html(dir string, args []string, stdout io.Writer) error {
	var pkgs []*Package
	seen := map[string]bool{}
	for _, arg := range args {
		targets, err := c.resolve(arg)
		if err != nil {
			return err
		}
		built, err := c.buildAll(targets)
		if err != nil {
			return err
		}
		for _, p := range built {
			// The same package named twice is written once.
			if !seen[p.ImportPath+"\x00"+p.Dir] {
				seen[p.ImportPath+"\x00"+p.Dir] = true
				pkgs = append(pkgs, p)
			}
		}
	}
	if err := WriteSite(dir, pkgs); err != nil {
		return err
	}
	_, err := fmt.Fprintln(stdout, filepath.Join(dir, "index.html"))
	return err
}

// stdTreeOf returns the standard library source tree dir is inside: the
// nearest ancestor that holds prelude/prelude.dx, as crypto/sha256 is two
// levels below it.
func stdTreeOf(dir string) (string, bool) {
	for d := filepath.Dir(dir); ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "prelude", "prelude.dx")); err == nil {
			return d, true
		}
		if filepath.Dir(d) == d {
			return "", false
		}
	}
}
