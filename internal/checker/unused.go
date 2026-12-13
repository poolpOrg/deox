package checker

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// A bare name in a pattern is a variant of the subject's enum, or else a
// binding (SPEC §2.9). A binding that is a match arm's whole pattern
// matches every value, so one that its arm never reads is most likely a
// misspelled variant, or a constant written without its qualifier, and
// silently a catch-all: it is refused, and _ is written to match
// anything.

// watchCatchAll starts watching the binding that is p, when p is a
// binding alone, for a read in its arm's guard or body.
func (c *Checker) watchCatchAll(p ast.Pattern) *ast.BindPat {
	bp, ok := p.(*ast.BindPat)
	if !ok {
		return nil
	}
	v := c.info.Defs[bp]
	if v == nil {
		return nil
	}
	if c.catchAlls == nil {
		c.catchAlls = map[*types.Var]bool{}
	}
	c.catchAlls[v] = false
	return bp
}

// noteUse records a read of obj, for the catch-all bindings watched.
func (c *Checker) noteUse(obj types.Object) {
	if v, ok := obj.(*types.Var); ok && c.catchAlls != nil {
		if _, watched := c.catchAlls[v]; watched {
			c.catchAlls[v] = true
		}
	}
}

// unusedCatchAll refuses the binding bp, which is the whole pattern of an
// arm matching a value of type t, when the arm did not read it. The
// message names the nearest variant of t's enum, or the package's
// constant of that name, with the qualifier it needs.
func (c *Checker) unusedCatchAll(bp *ast.BindPat, t types.Type) {
	if bp == nil {
		return
	}
	v := c.info.Defs[bp]
	used := c.catchAlls[v]
	delete(c.catchAlls, v)
	if used {
		return
	}
	hint := ""
	if n, ok := t.(*types.Named); ok {
		if en, ok := n.Underlying().(*types.Enum); ok {
			if near := nearestVariant(en, bp.Name); near != nil {
				shown := near.Name
				if len(near.Fields) > 0 {
					shown += "(...)"
				}
				hint = fmt.Sprintf("; did you mean the variant `%s`? to match anything, write `_`", shown)
			}
		}
	}
	if hint == "" {
		hint = "; to match anything, write `_`"
		for s := c.fn.scope; s != nil; s = s.Parent {
			if pv, ok := s.LookupLocal(bp.Name).(*types.Var); ok && pv.Pkg != nil && !pv.Mutable {
				hint = fmt.Sprintf("; to compare with the constant %s, write `Self.%s`, and to match anything, `_`", bp.Name, bp.Name)
				break
			}
		}
	}
	msg := fmt.Sprintf("`%s` matches every %s and is never used%s", bp.Name, t, hint)
	// `_` is the fix only for a name meant to match anything: not for
	// one the message reads as a variant, misspelt or not in scope, nor
	// for a capitalised name, which is a variant's or a constant's
	// spelling. Writing `_` there changes what the match means (#1511:
	// examples/calc.dx's arms, checked among other programs).
	if strings.HasPrefix(hint, "; to match anything") && bp.Name != "" && unicode.IsLower(rune(bp.Name[0])) {
		c.fixf(bp.At, c.edit("write _", bp.At.Offset, bp.At.Offset+len(bp.Name), "_"), "%s", msg)
		return
	}
	c.errorf(bp.At, "%s", msg)
}

// nearestVariant is the variant of en whose name is fewest edits from
// name, the first of those tied; nil when en has none.
func nearestVariant(en *types.Enum, name string) *types.Variant {
	var best *types.Variant
	bestD := 0
	for _, v := range en.Variants {
		if d := editDistance(name, v.Name); best == nil || d < bestD {
			best, bestD = v, d
		}
	}
	return best
}

// editDistance is the Levenshtein distance between a and b, in runes.
func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}
