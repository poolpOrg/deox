package checker

import (
	"path"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// The lint for shells within (docs/commands.md): a command literal hands
// each interpolation to its program as one argument, but a shell run
// with -c splits and expands its script, and ssh joins its arguments
// into a command line the remote shell splits. An interpolation there
// is a warning that names process.quote, unless every value it puts
// there went through process.quote already.

// shells are the programs whose -c takes a script.
var shells = map[string]bool{"sh": true, "bash": true, "dash": true, "zsh": true, "ksh": true, "mksh": true, "ash": true}

// sshValueFlags are ssh's options that take a value as the next word.
const sshValueFlags = "BbcDEeFIiJLlmOoPpQRSWw"

// lintCmd warns of the stages' interpolations that a shell within
// splits. at gives a position in the literal from an offset in its text.
func (c *Checker) lintCmd(e *ast.CmdLit, pkg string, stages []*cmdStage, at func(int) token.Pos) {
	for _, st := range stages {
		words := append([]*cmdItem{st.program}, st.args...)
		for i := 0; i < len(words); i++ {
			name := path.Base(cmdText(words[i]))
			switch {
			case shells[name]:
				// The word after -c, or a cluster such as -ec, is
				// the script; the words after it are its $0, $1...
				for j := i + 1; j < len(words); j++ {
					w := cmdText(words[j])
					if !strings.HasPrefix(w, "-") || w == "-" || strings.HasPrefix(w, "--") {
						break
					}
					if strings.ContainsRune(w, 'c') && j+1 < len(words) {
						c.lintWord(e, pkg, words[j+1], at, name+" -c runs this argument as a script, where a shell splits and expands")
						return
					}
				}
			case name == "ssh":
				j := i + 1
				for j < len(words) {
					w := cmdText(words[j])
					if !strings.HasPrefix(w, "-") || w == "-" {
						break
					}
					if len(w) == 2 && strings.ContainsRune(sshValueFlags, rune(w[1])) {
						j++
					}
					j++
				}
				// words[j] is the host; what follows is the remote
				// command, joined with spaces.
				for _, w := range words[min(j+1, len(words)):] {
					c.lintWord(e, pkg, w, at, "ssh joins the arguments after the host into a command line that the remote shell splits and expands")
				}
				return
			}
		}
	}
}

// cmdText is a word's text when it has no interpolation, else "".
func cmdText(it *cmdItem) string {
	var b strings.Builder
	for _, p := range it.pieces {
		if p.part != nil {
			return ""
		}
		b.WriteString(p.text)
	}
	return b.String()
}

// lintWord warns of each interpolation of the word that is not quoted.
func (c *Checker) lintWord(e *ast.CmdLit, pkg string, it *cmdItem, at func(int) token.Pos, why string) {
	for _, p := range it.pieces {
		if p.part == nil || c.quoted(p.part.X) {
			continue
		}
		x := cmdInner(e.Raw, p.part)
		if p.part.Spread {
			c.warnf(at(p.part.Off), "{..%s}: %s; quote each element for a POSIX shell with %s.quote", x, why, pkg)
			continue
		}
		c.warnf(at(p.part.Off), "{%s}: %s; quote it for a POSIX shell, {%s.quote(%s)}", x, why, pkg, x)
	}
}

// quoted reports whether x is a call of os/process's quote, or an
// f-string whose interpolations all are.
func (c *Checker) quoted(x ast.Expr) bool {
	switch x := x.(type) {
	case *ast.CallExpr:
		sel, ok := x.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel != "quote" {
			return false
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok {
			return false
		}
		pn, ok := c.fn.scope.Lookup(id.Name).(*types.PkgName)
		return ok && pn.Pkg.Path == "os/process"
	case *ast.FString:
		for _, p := range x.Parts {
			if p.X != nil && !c.quoted(p.X) {
				return false
			}
		}
		return true
	}
	return false
}
