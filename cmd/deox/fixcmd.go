package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/lsp"
	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/token"
)

// fixRounds bounds how many times a package is checked again after a
// round of fixes: a fix may let the check go further and find the next.
const fixRounds = 8

// fixCommand is `deox fix`. It checks each package named, makes the
// fixes the errors spell out (lsp.Fix: the one change the message calls
// for, never a choice between several), and checks again, until a round
// fixes nothing. The rounds run on the text in memory, through the
// checker's overlay; the files are written once, at the end. -n lists
// the fixes and -d prints them as a diff, writing nothing; both exit 1
// when there is anything to fix.
func fixCommand(args []string, stdout, stderr io.Writer) int {
	const use = "usage: deox fix [-n|-d] [-target OS/ARCH|all] [-only TITLE] [-effects] PATH...\n       deox fix [-n|-d] [-target OS/ARCH|all] [-only TITLE] [-effects] DIR/..."
	list, diff, effects := false, false, false
	only := ""
	targets := []target.Target{target.Host()}
	for len(args) > 0 && len(args[0]) > 1 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "-n":
			list = true
		case "-d":
			diff = true
		case "-effects":
			effects = true
		case "-only", "-target":
			if len(args) < 2 {
				fmt.Fprintf(stderr, "deox fix: %s takes a value\n%s\n", args[0], use)
				return 2
			}
			if args[0] == "-only" {
				only = args[1]
			} else if args[1] == "all" {
				targets = target.All()
			} else {
				targets = nil
				for _, s := range strings.Split(args[1], ",") {
					t, err := target.Parse(s)
					if err != nil {
						fmt.Fprintf(stderr, "deox fix: -target %s: %v\n", s, err)
						return 2
					}
					targets = append(targets, t)
				}
			}
			args = args[1:]
		default:
			fmt.Fprintf(stderr, "deox fix: unknown flag %s\n%s\n", args[0], use)
			return 2
		}
		args = args[1:]
	}
	if len(args) == 0 {
		fmt.Fprintln(stderr, use)
		return 2
	}
	var units []fixUnit
	for _, a := range args {
		if root, ok := strings.CutSuffix(a, "/..."); ok || a == "..." {
			if a == "..." {
				root = "."
			}
			dirs, err := packageDirs(root)
			if err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
			for _, d := range dirs {
				units = append(units, dirUnits(d)...)
			}
			continue
		}
		st, err := os.Stat(a)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if st.IsDir() {
			units = append(units, dirUnits(a)...)
		} else {
			units = append(units, fixUnit{dir: filepath.Dir(a), file: a, named: true})
		}
	}
	status, changed, noFix := 0, false, false
	for _, u := range units {
		fix := func() (map[string]*fixedFile, []string, error) { return u.fixFor(targets, only, stderr, &noFix) }
		if effects {
			fix = func() (map[string]*fixedFile, []string, error) { return fixEffects(u) }
		}
		files, notes, err := fix()
		if err != nil {
			fmt.Fprintf(stderr, "deox fix: %v\n", err)
			status = 1
			continue
		}
		for _, n := range notes {
			fmt.Fprintln(stdout, n)
		}
		paths := make([]string, 0, len(files))
		for p := range files {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		for _, p := range paths {
			changed = true
			f := files[p]
			switch {
			case diff:
				fmt.Fprint(stdout, unifiedDiff(relPath(p)+".orig", relPath(p), string(f.old), string(f.new)))
			case list:
			default:
				if err := os.WriteFile(p, f.new, 0o644); err != nil {
					fmt.Fprintln(stderr, err)
					status = 1
				}
			}
		}
	}
	if (list || diff) && changed && status == 0 {
		return 1
	}
	if noFix && status == 0 {
		// An error left that no fix spells: the package still does not
		// check, which a script or an editor reads from the status
		// (#2331).
		return 1
	}
	return status
}

// fixUnit is what one check covers: a package directory, or a file
// checked alone as `deox check FILE` does.
type fixUnit struct {
	dir, file string
	// named is a file given on the command line, not found in a
	// directory of programs: one the target does not build is fixed
	// all the same, so that the checker's refusal is said, as deox
	// check FILE says it (#2366).
	named bool
}

// dirUnits is what fixing dir covers: its package, or, for a directory
// of programs as examples/ is, each program file alone (#1511): as one
// package their declarations collide, and the fixes the collisions call
// for are wrong for every program.
func dirUnits(dir string) []fixUnit {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return []fixUnit{{dir: dir}}
	}
	programs := checker.ProgramFiles(abs)
	if programs == nil {
		return []fixUnit{{dir: dir}}
	}
	var out []fixUnit
	for _, p := range programs {
		out = append(out, fixUnit{dir: dir, file: p})
	}
	return out
}

// packageBuiltFor says whether a build for t takes u's package: one of
// its files that is not a test, or the program file u is.
func (u fixUnit) packageBuiltFor(t target.Target) bool {
	if u.file != "" {
		src, err := os.ReadFile(u.file)
		return err == nil && checker.FileBuiltFor(t, u.file, src)
	}
	entries, err := os.ReadDir(u.dir)
	if err != nil {
		return true
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".dx") || strings.HasSuffix(name, "_test.dx") {
			continue
		}
		p := filepath.Join(u.dir, name)
		if src, err := os.ReadFile(p); err == nil && checker.FileBuiltFor(t, p, src) {
			return true
		}
	}
	return false
}

// fixFor runs the rounds for each target and keeps, for each file, the
// text every target that builds it agrees on: a fix right for some of
// them only is not made, and is said on stderr, with the -target that
// makes it (#1511). One target is the common case, and its rounds are
// all there is. noFix is set when an error is left that no fix spells.
func (u fixUnit) fixFor(targets []target.Target, only string, stderr io.Writer, noFix *bool) (map[string]*fixedFile, []string, error) {
	if len(targets) == 1 {
		// A program of a directory of programs that its own condition
		// keeps off this target is not fixed for it, as -target all
		// counts it only where it is built (#2366); a file named on the
		// command line is, and its refusal said.
		if u.file != "" && !u.named && !u.packageBuiltFor(targets[0]) {
			return nil, nil, nil
		}
		var left []noFixLine
		files, notes, err := u.fix(targets[0], only, &left)
		if sayNoFix(stderr, left) {
			*noFix = true
		}
		return files, notes, err
	}
	type outcome struct {
		files map[string]*fixedFile
		notes []string
	}
	// The targets' rounds are independent: they run side by side, as
	// deox check DIR/... checks packages.
	outs := make([]outcome, len(targets))
	errs := make([]error, len(targets))
	lefts := make([][]noFixLine, len(targets))
	next := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < min(runtime.GOMAXPROCS(0), len(targets)); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				files, notes, err := u.fix(targets[i], only, &lefts[i])
				outs[i], errs[i] = outcome{files, notes}, err
			}
		}()
	}
	for i := range targets {
		next <- i
	}
	close(next)
	wg.Wait()
	paths := map[string]bool{}
	for i := range targets {
		if errs[i] != nil {
			return nil, nil, errs[i]
		}
		for p := range outs[i].files {
			paths[p] = true
		}
	}
	// A target builds a package when it builds one of its files that is
	// not a test: a test file with no condition of its own is not built
	// for a target the rest of its package leaves out, and that
	// target's rounds say nothing of it (std/os's tests and none/*).
	pkgBuilt := make([]bool, len(targets))
	for i, t := range targets {
		pkgBuilt[i] = u.packageBuiltFor(t)
	}
	if sayNoFix(stderr, agreedLeft(targets, pkgBuilt, lefts)) {
		*noFix = true
	}
	files := map[string]*fixedFile{}
	var notes []string
	seen := map[string]bool{}
	for p := range paths {
		old, err := os.ReadFile(p)
		if err != nil {
			return nil, nil, err
		}
		var agreed *fixedFile
		var builds, differ []string
		var counted []int // the targets that build the file and its package
		same := true
		for i, t := range targets {
			if !checker.FileBuiltFor(t, p, old) || !pkgBuilt[i] {
				continue
			}
			counted = append(counted, i)
			builds = append(builds, t.String())
			f := outs[i].files[p]
			if f == nil {
				f = &fixedFile{old: old, new: old}
			}
			if agreed == nil {
				agreed = f
			} else if string(agreed.new) != string(f.new) {
				same = false
			}
			if string(f.new) != string(old) {
				differ = append(differ, t.String())
			}
		}
		if agreed == nil || string(agreed.new) == string(old) {
			continue
		}
		if !same {
			fmt.Fprintf(stderr, "deox fix: %s: a fix is right for %s only, of the targets that build the file (%s); not made: deox fix -target %s makes it\n", relPath(p), strings.Join(differ, ", "), strings.Join(builds, ", "), differ[0])
			continue
		}
		files[p] = agreed
		// The notes are those of the targets that agreed: one a target
		// left out made is no fix of the file written.
		prefix := relPath(p) + ":"
		for _, i := range counted {
			for _, n := range outs[i].notes {
				if strings.HasPrefix(n, prefix) && !seen[n] {
					seen[n] = true
					notes = append(notes, n)
				}
			}
		}
	}
	sort.Strings(notes)
	return files, notes, nil
}

type fixedFile struct {
	old, new []byte
	// rounds are the edits of each round, each in the order of the text
	// the round started from.
	rounds [][]token.Edit
}

// origin is where an offset in the file's text after the rounds so far
// was in the file as it was read: back through each round's edits, an
// offset inside text an edit wrote goes to where that edit started.
func (f *fixedFile) origin(off int) int {
	for r := len(f.rounds) - 1; r >= 0; r-- {
		off = before(off, f.rounds[r])
	}
	return off
}

// before is where an offset in the text after edits was before them.
func before(off int, edits []token.Edit) int {
	delta := 0 // how much longer the text before off has grown
	for _, e := range edits {
		lo := e.Off + delta // where the edit's text starts after it
		if off < lo {
			break
		}
		if off < lo+len(e.New) {
			return e.Off
		}
		delta += len(e.New) - (e.End - e.Off)
	}
	return off - delta
}

// noFixLine is an error the last round left that spells no edit: the
// file it is in, and its line for stderr, FILE:LINE:COL: no fix for:
// what it says.
type noFixLine struct {
	file, text string
}

// agreedLeft keeps, of the errors the targets' rounds left, those every
// target that checked the file left, as a fix is made only where every
// target that builds the file agrees: an error of some targets only is
// the cross-target check's (scripts/ci-cross-targets.sh), most often an
// import of a package the target has no files for (#2331). A target
// checked a file when it builds the file and its package.
func agreedLeft(targets []target.Target, pkgBuilt []bool, lefts [][]noFixLine) []noFixLine {
	has := make([]map[noFixLine]bool, len(targets))
	var all []noFixLine
	for i := range targets {
		has[i] = map[noFixLine]bool{}
		for _, l := range lefts[i] {
			if !has[i][l] {
				has[i][l] = true
				all = append(all, l)
			}
		}
	}
	var out []noFixLine
	srcs := map[string][]byte{}
	for _, l := range all {
		src, ok := srcs[l.file]
		if !ok {
			src, _ = os.ReadFile(l.file)
			srcs[l.file] = src
		}
		checked, every := 0, true
		for i, t := range targets {
			if !pkgBuilt[i] || !checker.FileBuiltFor(t, l.file, src) {
				continue
			}
			checked++
			if !has[i][l] {
				every = false
				break
			}
		}
		if checked > 0 && every {
			out = append(out, l)
		}
	}
	return out
}

// sayNoFix writes, once each, the errors the last round left that spell
// no edit: deox fix says it has none for them, where it said nothing
// (#2331). The check gives them in full. It reports whether it wrote
// one.
func sayNoFix(stderr io.Writer, left []noFixLine) bool {
	var lines []string
	for _, l := range left {
		lines = append(lines, l.text)
	}
	sort.Strings(lines)
	for i, l := range lines {
		if i == 0 || l != lines[i-1] {
			fmt.Fprintf(stderr, "deox fix: %s\n", l)
		}
	}
	return len(lines) > 0
}

// fix runs the rounds and returns the files whose text changed, and a
// line for each fix made: FILE:LINE: what it did. left gets a line for
// each error of the last round in the package's files that has no fix:
// FILE:LINE:COL: no fix for: what it says.
func (u fixUnit) fix(tgt target.Target, only string, left *[]noFixLine) (map[string]*fixedFile, []string, error) {
	dir, err := filepath.Abs(u.dir)
	if err != nil {
		return nil, nil, err
	}
	single := ""
	if u.file != "" {
		if single, err = filepath.Abs(u.file); err != nil {
			return nil, nil, err
		}
	}
	// Only the files of this package are written: a fix may name the
	// declaration of something another package or the standard library
	// declares, and that is not this command's to change.
	mine := func(path string) bool {
		if single != "" {
			return path == single
		}
		return filepath.Dir(path) == dir && strings.HasSuffix(path, ".dx")
	}
	files := map[string]*fixedFile{}
	overlay := map[string][]byte{}
	read := func(path string) ([]byte, error) {
		if f, ok := files[path]; ok {
			return f.new, nil
		}
		return os.ReadFile(path)
	}
	std := stdRootFor(dir)
	var imports []string
	candidates := func(name string) []string {
		if imports == nil {
			imports = lsp.ImportPaths(dir, std)
		}
		var out []string
		for _, p := range imports {
			if p == name || strings.HasSuffix(p, "/"+name) {
				out = append(out, p)
			}
		}
		return out
	}
	var notes []fixNote
	for round := 0; round < fixRounds; round++ {
		cfg := checker.Config{StdRoot: std, Test: single == "", Overlay: overlay, Target: tgt}
		var errs []*checker.Error
		var info *checker.Info
		if single != "" {
			src, err := read(single)
			if err != nil {
				return nil, nil, err
			}
			info, errs = checker.Check(cfg, single, src)
		} else {
			info, errs = checker.CheckDir(cfg, dir)
		}
		// A warning that spells out its edit is fixed too: println("x =
		// {}", x) becomes the f-string it was written as.
		if info != nil {
			for _, w := range info.Warnings {
				if w.Fix != nil {
					errs = append(errs, w)
				}
			}
		}
		byFile := map[string][]*checker.Error{}
		var unfixed []noFixLine
		for _, e := range errs {
			if mine(e.File) {
				byFile[e.File] = append(byFile[e.File], e)
				if e.Fix == nil {
					unfixed = append(unfixed, noFixLine{e.File, fmt.Sprintf("%s:%s: no fix for: %s", relPath(e.File), e.Pos, e.Msg)})
				}
			}
		}
		// The last round's: what no fix of this command reaches.
		*left = unfixed
		// A file with no error may still import what it does not use.
		if single != "" {
			byFile[single] = append(byFile[single], nil)
		} else if entries, err := os.ReadDir(dir); err == nil {
			for _, ent := range entries {
				if p := filepath.Join(dir, ent.Name()); !ent.IsDir() && mine(p) {
					byFile[p] = append(byFile[p], nil)
				}
			}
		}
		progress := false
		for path, list := range byFile {
			var es []*checker.Error
			for _, e := range list {
				if e != nil {
					es = append(es, e)
				}
			}
			src, err := read(path)
			if err != nil {
				return nil, nil, err
			}
			// An import serves the package: what its other files read
			// keeps it, whatever target they are built for.
			var others map[string]bool
			if single == "" {
				others = lsp.PackageQualifiers(path, func(p string) ([]byte, bool) {
					b, err := read(p)
					return b, err == nil
				})
			}
			out, made, edits := lsp.Fix(path, src, es, candidates, others, only)
			if len(made) == 0 {
				continue
			}
			progress = true
			f := files[path]
			if f == nil {
				f = &fixedFile{old: src}
				files[path] = f
			}
			for _, m := range made {
				line := 1 + strings.Count(string(f.old[:min(f.origin(m.At), len(f.old))]), "\n")
				notes = append(notes, fixNote{path: relPath(path), line: line, text: m.Title})
			}
			f.new = out
			f.rounds = append(f.rounds, edits)
			overlay[path] = out
		}
		if !progress {
			break
		}
	}
	for p, f := range files {
		if string(f.old) == string(f.new) {
			delete(files, p)
		}
	}
	sort.Slice(notes, func(i, j int) bool {
		if notes[i].path != notes[j].path {
			return notes[i].path < notes[j].path
		}
		return notes[i].line < notes[j].line
	})
	var lines []string
	for _, n := range notes {
		lines = append(lines, fmt.Sprintf("%s:%d: %s", n.path, n.line, n.text))
	}
	return files, lines, nil
}

type fixNote struct {
	path string
	line int
	text string
}

// relPath is path relative to the working directory when it is below
// it, for what is printed.
func relPath(path string) string {
	if wd, err := os.Getwd(); err == nil {
		if r, err := filepath.Rel(wd, path); err == nil && !strings.HasPrefix(r, "..") {
			return r
		}
	}
	return path
}
