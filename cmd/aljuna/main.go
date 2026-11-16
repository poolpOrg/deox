// Command aljuna is the aljunalang compiler driver.
//
// Usage:
//
//	aljuna tokens FILE   print the token stream
//	aljuna parse FILE    print the syntax tree
//	aljuna check FILE    type-check FILE as a main package
//	aljuna emit FILE     print the generated C
//	aljuna build FILE    compile FILE to an executable (-o NAME)
//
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
	"github.com/poolpOrg/aljunalang/internal/parser"
	"github.com/poolpOrg/aljunalang/internal/token"
)

func usage() {
	fmt.Fprintln(os.Stderr, "usage: aljuna (tokens|parse|check|emit|build [-o OUT]) FILE")
	os.Exit(2)
}

// generate checks the file and returns the C translation unit.
func generate(name string, src []byte) string {
	info, errs := checker.Check(checker.Config{StdRoot: stdRoot()}, name, src)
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
	return c
}

// build compiles the generated C with the system compiler.
func build(name, out string, src []byte) {
	c := generate(name, src)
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
		out = strings.TrimSuffix(filepath.Base(name), ".aj")
	}
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}
	args := []string{"-std=gnu11", "-O2", "-pthread", "-Wno-unused", "-Wno-parentheses-equality", "-o", out, filepath.Join(dir, "prog.c"), filepath.Join(dir, "aj.c"), "-I", dir}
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
	if len(rest) != 1 {
		usage()
	}
	name := rest[0]
	src, err := os.ReadFile(name)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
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
		_, errs := checker.Check(checker.Config{StdRoot: stdRoot()}, name, src)
		for _, e := range errs {
			fmt.Fprintln(os.Stderr, e)
		}
		if len(errs) > 0 {
			fmt.Fprintf(os.Stderr, "%d error(s)\n", len(errs))
			os.Exit(1)
		}
		fmt.Println("ok")
	case "emit":
		fmt.Print(generate(name, src))
	case "build":
		build(name, out, src)
	default:
		usage()
	}
}
