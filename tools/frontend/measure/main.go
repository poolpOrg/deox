// Command measure times the front end in deox beside the Go one
// (docs/front-end-in-deox.md, step 4): every .dx file of the tree is
// parsed, and then parsed and formatted, by `dxfront all` and by this
// program's own Go half, each in a process of its own, and the wall
// time and the peak resident memory of each run are printed. Each is
// run three times and the fastest kept.
//
//	go run ./tools/frontend/measure -dxfront PATH [ROOT]
//
// The frontend job of scripts/test.sh runs it from the repository's
// root, after the comparisons.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/poolpOrg/deox/internal/format"
	"github.com/poolpOrg/deox/internal/parser"
)

const runs = 3

func main() {
	dxfront := flag.String("dxfront", "", "the dxfront executable")
	goMode := flag.String("go", "", "run the Go half in this mode (parse or fmt) on the files named, and stop")
	flag.Parse()
	if *goMode != "" {
		goHalf(*goMode, flag.Args())
		return
	}
	if *dxfront == "" || flag.NArg() > 1 {
		fmt.Fprintln(os.Stderr, "usage: measure -dxfront PATH [ROOT]")
		os.Exit(2)
	}
	root := "."
	if flag.NArg() == 1 {
		root = flag.Arg(0)
	}
	files, err := sources(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("%-6s %-5s %10s %12s\n", "", "", "seconds", "peak MiB")
	failed := false
	for _, mode := range []string{"parse", "fmt"} {
		var counts [2]string
		for i, half := range []struct {
			name string
			argv []string
		}{
			{"Go", append([]string{self, "-go", mode}, files...)},
			{"deox", append([]string{*dxfront, "all", mode}, files...)},
		} {
			best, out, err := fastest(root, half.argv)
			if err != nil {
				fmt.Fprintf(os.Stderr, "%s %s: %v\n", half.name, mode, err)
				failed = true
				continue
			}
			counts[i] = out
			fmt.Printf("%-6s %-5s %10.3f %12.1f\n", half.name, mode, best.wall.Seconds(), float64(best.maxRSS)/1024)
		}
		if counts[0] != counts[1] {
			fmt.Fprintf(os.Stderr, "%s: Go saw %q, deox %q\n", mode, counts[0], counts[1])
			failed = true
		}
	}
	fmt.Printf("over %d files\n", len(files))
	if failed {
		os.Exit(1)
	}
}

type run struct {
	wall   time.Duration
	maxRSS int64 // KiB, as getrusage gives it on Linux
}

// The fastest of runs runs of argv, and what it printed.
func fastest(dir string, argv []string) (run, string, error) {
	var best run
	var out string
	for i := 0; i < runs; i++ {
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = dir
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		start := time.Now()
		err := cmd.Run()
		wall := time.Since(start)
		if err != nil {
			return run{}, "", fmt.Errorf("%v\n%s", err, stderr.String())
		}
		var rss int64
		if ru, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage); ok {
			rss = int64(ru.Maxrss)
		}
		if i == 0 || wall < best.wall {
			best = run{wall, rss}
		}
		out = strings.TrimSpace(stdout.String())
	}
	return best, out, nil
}

// What dxfront all does, with the Go parser and formatter.
func goHalf(mode string, files []string) {
	if mode != "parse" && mode != "fmt" {
		fmt.Fprintf(os.Stderr, "measure -go: no mode %s\n", mode)
		os.Exit(2)
	}
	lines := 0
	for _, name := range files {
		src, err := os.ReadFile(name)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		lines += bytes.Count(src, []byte("\n"))
		if mode == "fmt" {
			_, _ = format.Source(name, src)
		} else {
			_, _ = parser.ParseFile(name, src)
		}
	}
	fmt.Printf("%d files, %d lines\n", len(files), lines)
}

// Every .dx file under root, by its path from root, the directories
// that begin with a dot left out: the files compare_test.go compares.
func sources(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && path != root && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(path, ".dx") {
			rel, _ := filepath.Rel(root, path)
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	return files, err
}
