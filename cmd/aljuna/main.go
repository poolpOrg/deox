// Command aljuna is the aljunalang compiler driver.
//
// Usage:
//
//	aljuna tokens FILE   print the token stream
//	aljuna parse FILE    print the syntax tree
//	aljuna check FILE    type-check FILE as a main package
//
// The standard library is found through $ALJUNA_STD, or a std/ directory
// in the current directory or one of its parents.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/checker"
	"github.com/poolpOrg/aljunalang/internal/lexer"
	"github.com/poolpOrg/aljunalang/internal/parser"
	"github.com/poolpOrg/aljunalang/internal/token"
)

func usage() {
	fmt.Fprintln(os.Stderr, "usage: aljuna (tokens|parse|check) FILE")
	os.Exit(2)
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
	if len(os.Args) != 3 {
		usage()
	}
	cmd, name := os.Args[1], os.Args[2]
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
		errs := checker.Check(checker.Config{StdRoot: stdRoot()}, name, src)
		for _, e := range errs {
			fmt.Fprintln(os.Stderr, e)
		}
		if len(errs) > 0 {
			fmt.Fprintf(os.Stderr, "%d error(s)\n", len(errs))
			os.Exit(1)
		}
		fmt.Println("ok")
	default:
		usage()
	}
}
