// Command aljuna is the aljunalang compiler driver.
//
// Usage:
//
//	aljuna tokens FILE   print the token stream
//	aljuna parse FILE    print the syntax tree
//	aljuna check PATH    type-check the package at PATH (a file or a directory)
//	aljuna emit PATH     print the generated C
//	aljuna build PATH    compile the package at PATH to an executable (-o NAME)
//	aljuna test DIR      build the test binary of the package at DIR and run its @test functions
//	aljuna get DIR       fetch the git dependencies of the module above DIR and write aljuna.lock
//
// A directory is a package: every selected .aj file in it. A file is a
// one-file package. Either resolves imports through the module whose
// aljuna.mod is found walking up from it (SPEC §8).
// The standard library is found through $ALJUNA_STD, or a std/ directory
// in the current directory or one of its parents.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/cgen"
	"github.com/poolpOrg/aljunalang/internal/checker"
	"github.com/poolpOrg/aljunalang/internal/lexer"
	"github.com/poolpOrg/aljunalang/internal/modget"
	"github.com/poolpOrg/aljunalang/internal/parser"
	"github.com/poolpOrg/aljunalang/internal/testrun"
	"github.com/poolpOrg/aljunalang/internal/token"
)

func usage() {
	fmt.Fprintln(os.Stderr, "usage: aljuna (tokens|parse|check|emit|build [-o OUT]|test [-v]|get) PATH")
	os.Exit(2)
}

// generate checks the package at name and returns the C translation unit
// and the libraries to link.
func generate(name string, src []byte) (string, []string) {
	var info *checker.Info
	var errs []*checker.Error
	if src == nil {
		info, errs = checker.CheckDir(checker.Config{StdRoot: stdRoot()}, name)
	} else {
		info, errs = checker.Check(checker.Config{StdRoot: stdRoot()}, name, src)
	}
	for _, e := range errs {
		fmt.Fprintln(os.Stderr, e)
	}
	if len(errs) > 0 {
		fmt.Fprintf(os.Stderr, "%d error(s)\n", len(errs))
		os.Exit(1)
	}
	c, err := cgen.Generate(info)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	return c, cgen.Links(info)
}

// build compiles the generated C with the system compiler.
func build(name, out string, src []byte) {
	c, libs := generate(name, src)
	dir, err := os.MkdirTemp("", "aljuna-build-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer os.RemoveAll(dir)
	h, rt := cgen.Runtime()
	files := map[string]string{"aj.h": h, "aj.c": rt, "prog.c": c}
	for fname, content := range files {
		if err := os.WriteFile(filepath.Join(dir, fname), []byte(content), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if out == "" {
		abs, _ := filepath.Abs(name)
		out = strings.TrimSuffix(filepath.Base(abs), ".aj")
	}
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}
	args := []string{"-std=gnu11", "-O2", "-pthread", "-lm", "-Wno-unused", "-Wno-parentheses-equality", "-o", out, filepath.Join(dir, "prog.c"), filepath.Join(dir, "aj.c"), "-I", dir}
	for _, l := range libs {
		args = append(args, "-l"+l)
	}
	if flags := os.Getenv("ALJUNA_CFLAGS"); flags != "" {
		args = append(strings.Fields(flags), args...)
	}
	cmd := exec.Command(cc, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		keep := filepath.Join(os.TempDir(), "aljuna-last-build.c")
		os.WriteFile(keep, []byte(c), 0o644)
		fmt.Fprintf(os.Stderr, "C compilation failed; generated code kept at %s\n", keep)
		os.Exit(1)
	}
}

func stdRoot() string {
	if s := os.Getenv("ALJUNA_STD"); s != "" {
		return s
	}
	dir, _ := os.Getwd()
	for {
		cand := filepath.Join(dir, "std")
		if st, err := os.Stat(filepath.Join(cand, "prelude")); err == nil && st.IsDir() {
			return cand
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "std"
}

func main() {
	if len(os.Args) < 3 {
		usage()
	}
	cmd := os.Args[1]
	rest := os.Args[2:]
	out := ""
	if cmd == "build" && len(rest) >= 3 && rest[0] == "-o" {
		out = rest[1]
		rest = rest[2:]
	}
	verbose := false
	if cmd == "test" && len(rest) >= 2 && rest[0] == "-v" {
		verbose = true
		rest = rest[1:]
	}
	if len(rest) != 1 {
		usage()
	}
	name := rest[0]
	st, err := os.Stat(name)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var src []byte // nil for a directory
	if !st.IsDir() {
		src, err = os.ReadFile(name)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	} else if cmd == "tokens" || cmd == "parse" {
		fmt.Fprintln(os.Stderr, cmd, "takes a file")
		os.Exit(2)
	}
	if cmd == "get" {
		if err := modget.Get(name, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if cmd == "test" {
		if !st.IsDir() {
			fmt.Fprintln(os.Stderr, "test takes a package directory")
			os.Exit(2)
		}
		res, err := testrun.Run(testrun.Options{StdRoot: stdRoot(), CC: os.Getenv("CC"), Verbose: verbose}, name, os.Stdout)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if res.Failed > 0 {
			os.Exit(1)
		}
		return
	}
	switch cmd {
	case "tokens":
		toks, errs := lexer.All(src)
		for _, t := range toks {
			fmt.Printf("%s\t%s\n", t.Pos, t)
			if t.Kind == token.EOF {
				break
			}
		}
		for _, e := range errs {
			fmt.Fprintf(os.Stderr, "%s:%v\n", name, e)
		}
		if len(errs) > 0 {
			os.Exit(1)
		}
	case "parse":
		f, err := parser.ParseFile(name, src)
		if f != nil {
			ast.Fprint(os.Stdout, f)
		}
		if err != nil {
			for _, e := range err.(parser.ErrorList) {
				fmt.Fprintln(os.Stderr, e)
			}
			os.Exit(1)
		}
	case "check":
		var errs []*checker.Error
		if src == nil {
			_, errs = checker.CheckDir(checker.Config{StdRoot: stdRoot()}, name)
		} else {
			_, errs = checker.Check(checker.Config{StdRoot: stdRoot()}, name, src)
		}
		for _, e := range errs {
			fmt.Fprintln(os.Stderr, e)
		}
		if len(errs) > 0 {
			fmt.Fprintf(os.Stderr, "%d error(s)\n", len(errs))
			os.Exit(1)
		}
		fmt.Println("ok")
	case "emit":
		c, _ := generate(name, src)
		fmt.Print(c)
	case "build":
		build(name, out, src)
	default:
		usage()
	}
}
