package checker

import (
	"fmt"
	"sort"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Copies and moves are not written in the source (SPEC §2.2, §2.9), so
// the tools show them (§10): deox explain lists the copies of a
// package, and the language server hints each one where it is. A copy
// here is a value taken where its source stays usable: a count taken
// on its buffer, and a count for each buffer a struct of values holds.
// A copy that is the last use of its variable is a move (ValueMoves),
// costs nothing and is not listed; neither is a copy of what holds no
// buffer, an int or a struct of ints, which the checker never records.

// Copy is a copy the checker made that nobody wrote.
type Copy struct {
	// Pos is where the copied expression begins, or the collection of
	// a loop that walks a copy.
	Pos token.Pos
	// What is the expression when it is a name or a path of fields,
	// xs or c.name, and "" otherwise.
	What string
	// Type is the type of what is copied, when the checker recorded it.
	Type types.Type
	// Why is what follows "is copied": "to build a list", "since line
	// 9 would assign to xs".
	Why string
	// Loop says the copy is the collection a for loop walks.
	Loop bool
}

// String is the copy as deox explain prints it, after its position.
func (cp Copy) String() string {
	what := cp.What
	switch {
	case what != "" && cp.Type != nil:
		what += ", " + withArticle(cp.Type.String()) + ","
	case what == "" && cp.Type != nil:
		what = withArticle(cp.Type.String())
	case what == "":
		what = "a value"
	}
	if cp.Loop {
		if cp.What == "" {
			what = "its collection"
		} else {
			what = cp.What
		}
		return fmt.Sprintf("the loop walks a copy of %s, %s", what, cp.Why)
	}
	return fmt.Sprintf("%s is copied %s", what, cp.Why)
}

// CopiesIn lists the copies made in n, a declaration or a body, in the
// order of the source.
func (info *Info) CopiesIn(n any) []Copy {
	var out []Copy
	var name func(e ast.Expr) string
	name = func(e ast.Expr) string {
		if ix, ok := e.(*ast.IndexExpr); ok && len(ix.Index) == 1 {
			// xs[0], xs[i]: an index that is a name or a literal.
			x, i := name(ix.X), name(ix.Index[0])
			if x == "" || i == "" {
				return ""
			}
			return x + "[" + i + "]"
		}
		if s := exprString(e); s != "value" {
			return s
		}
		return ""
	}
	walkChildren(n, func(n any) bool {
		switch x := n.(type) {
		case *ast.ForStmt:
			if info.ForCopies[x] && x.Iter != nil {
				out = append(out, Copy{Pos: x.Iter.Pos(), What: name(x.Iter), Type: info.Types[x.Iter], Why: info.CopyWhy[x], Loop: true})
			}
		case ast.Expr:
			if info.ValueCopies[x] && !info.ValueMoves[x] {
				out = append(out, Copy{Pos: x.Pos(), What: name(x), Type: info.Types[x], Why: info.CopyWhy[x]})
			}
		}
		return true
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Pos.Offset < out[j].Pos.Offset })
	return out
}
