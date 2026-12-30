package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/poolpOrg/deox/internal/checker"
)

// checkTree type-checks every package under root for the target, in
// this one process: `deox check DIR/...`. Each package's errors and
// warnings go to stderr as `deox check DIR` prints them, and then one
// line per package to stdout: ok, FAIL, or skip for a package that
// has no file for the target, which is not built there and is no
// failure (std/os for none, std/gpu for a 32-bit CPU). It returns the
// exit status: 1 when a package failed.
func checkTree(root string, stdout, stderr io.Writer) int {
	dirs, err := packageDirs(root)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if len(dirs) == 0 {
		fmt.Fprintf(stderr, "no packages under %s\n", root)
		return 1
	}
	// The packages are checked side by side, each by a checker of its
	// own, and reported in the order of their directories.
	type result struct {
		infos []*checker.Info
		errs  []*checker.Error
		// skips are a directory of programs' files that are not for
		// the target, a condition of their own leaving them out (#2366).
		skips []string
	}
	results := make([]result, len(dirs))
	next := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < min(runtime.GOMAXPROCS(0), len(dirs)); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				// A package of a standard library source tree is
				// checked against that tree, as check does for one
				// directory.
				cfg := checker.Config{StdRoot: stdRootFor(dirs[i]), Target: tgt, With: withNames, Library: library}
				if abs, err := filepath.Abs(dirs[i]); err == nil {
					if programs := checker.ProgramFiles(abs); programs != nil {
						// A directory of programs, as examples/ is:
						// each is checked alone, as deox check FILE
						// does (#1511), on the targets its own
						// condition admits (#2366).
						var r result
						for _, p := range programs {
							src, err := os.ReadFile(p)
							if err != nil {
								r.errs = append(r.errs, &checker.Error{File: p, Msg: err.Error()})
								continue
							}
							if !checker.FileBuiltFor(tgt, p, src) {
								r.skips = append(r.skips, filepath.Join(dirs[i], filepath.Base(p)))
								continue
							}
							info, errs := checker.Check(cfg, p, src)
							r.infos = append(r.infos, info)
							r.errs = append(r.errs, errs...)
						}
						results[i] = r
						continue
					}
				}
				info, errs := checker.CheckDir(cfg, dirs[i])
				results[i] = result{infos: []*checker.Info{info}, errs: errs}
			}
		}()
	}
	for i := range dirs {
		next <- i
	}
	close(next)
	wg.Wait()
	failed, skipped := 0, 0
	for i, dir := range dirs {
		infos, errs := results[i].infos, results[i].errs
		for _, f := range results[i].skips {
			fmt.Fprintf(stdout, "skip  %s (not built for %s)\n", f, tgt)
		}
		if notBuilt(dir, errs) {
			skipped++
			fmt.Fprintf(stdout, "skip  %s (not built for %s)\n", dir, tgt)
			continue
		}
		for _, info := range infos {
			if info == nil {
				continue
			}
			for _, w := range info.Warnings {
				fmt.Fprintf(stderr, "%s:%s: warning: %s\n", w.File, w.Pos, w.Msg)
			}
		}
		if len(errs) > 0 {
			for _, e := range errs {
				fmt.Fprintln(stderr, e)
			}
			fmt.Fprintf(stderr, "%d error(s)\n", len(errs))
			failed++
			fmt.Fprintf(stdout, "FAIL  %s\n", dir)
			continue
		}
		fmt.Fprintf(stdout, "ok    %s\n", dir)
	}
	if failed > 0 {
		fmt.Fprintf(stdout, "FAIL: %d of %d packages failed for %s, %d not built\n", failed, len(dirs), tgt, skipped)
		return 1
	}
	fmt.Fprintf(stdout, "ok: %d packages for %s, %d not built\n", len(dirs)-skipped, tgt, skipped)
	return 0
}

// notBuilt reports whether errs is the checker's one error for a
// package directory none of whose files is for the target.
func notBuilt(dir string, errs []*checker.Error) bool {
	if len(errs) != 1 {
		return false
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	return errs[0].File == abs && strings.HasPrefix(errs[0].Msg, "no .dx files in "+abs+" for ")
}
