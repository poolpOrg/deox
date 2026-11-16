// Command aljuna is the aljunalang compiler driver.
//
// Usage:
//
//	aljuna tokens FILE   print the token stream
//	aljuna parse FILE    print the syntax tree
package main

import (
	"fmt"
	"os"

	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/lexer"
	"github.com/poolpOrg/aljunalang/internal/parser"
	"github.com/poolpOrg/aljunalang/internal/token"
)

func usage() {
	fmt.Fprintln(os.Stderr, "usage: aljuna (tokens|parse) FILE")
	os.Exit(2)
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
	default:
		usage()
	}
}
