package checker

import (
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// println(x, to: w) and print(x, to: w) write to w, which is anything
// with a write(data: string) method that returns a Result, as an
// io.Writer has: a file, a socket, standard error, a buffer (SPEC
// §5.5). println adds the newline and print does not, as on standard
// output: they are the calls
//
//	printed(w.write(x + "\n"))
//	printed(w.write(x))
//
// where the prelude's printed takes the write's Result and drops it,
// so a failed write is dropped as one to standard output is. The call
// is rewritten where it stands, before it is checked, so that the
// checker, the build-time evaluator and both backends see a method
// call like any other: the destination's own rules apply (a write that
// changes it needs a mutable place, a write that parks parks the
// task), and print needs no runtime of its own for it. This is why it
// works wherever the destination does, a freestanding target included.

// printTo rewrites e when it is the prelude's print with a
// destination, and reports whether it was: the caller then checks e as
// the call it has become. A second argument that is not named is
// refused here, with the name it needs.
func (c *Checker) printTo(e *ast.CallExpr) bool {
	id, ok := e.Fun.(*ast.Ident)
	if ok && c.printCalls[id] {
		// Rewritten by a check of this body that was undone (infer.go):
		// it is the same call, and its destination is held to the same
		// rule.
		return true
	}
	if bad, was := c.printBad[e]; was {
		// Refused by such a check, which left of it the print of what
		// it prints: refused again, and the rest checked again.
		c.errorf(bad.at, "%s", bad.why)
		for _, b := range bad.rest {
			c.expr(b.Value, nil)
		}
		return false
	}
	if !ok || (id.Name != "print" && id.Name != "println") || len(e.Args) < 2 || c.trapIdents[id] {
		return false
	}
	name := id.Name
	fn, ok := c.fn.scope.Lookup(name).(*types.Func)
	if !ok || fn != c.prelude.Scope.LookupLocal(name) {
		// A print of the program's own.
		return false
	}
	var text, to *ast.Arg
	why := ""
	for _, a := range e.Args {
		switch {
		case a.Spread:
			return false
		case a.Name == "to" && to == nil:
			to = a
		case a.Name == "to":
			why = name + " takes one destination; for two, print twice"
		case (a.Name == "" || a.Name == "s") && text == nil && to == nil:
			text = a
		case a.Name == "" && to != nil:
			why = "the destination comes last, after what is printed: " + name + "(x, to: w)"
		case a.Name == "":
			why = name + " prints one value; to print to something else than standard output, name it: " + name + "(x, to: w), where w has a write method, as os.stderr(), a file and a socket have"
		default:
			why = name + " has no parameter " + a.Name + "; it takes what to print and, by name, where: " + name + "(x, to: w)"
		}
		if why != "" {
			c.errorf(a.At, "%s", why)
			// What is left is a print of what it prints alone, which
			// the caller checks; the rest is checked here, once.
			keep := e.Args[0]
			for _, b := range e.Args {
				if b.Name == "" {
					keep = b
					break
				}
			}
			bad := badPrint{at: a.At, why: why}
			for _, b := range e.Args {
				if b != keep {
					c.expr(b.Value, nil)
					bad.rest = append(bad.rest, b)
				}
			}
			if c.printBad == nil {
				c.printBad = map[*ast.CallExpr]badPrint{}
			}
			c.printBad[e] = bad
			e.Args = []*ast.Arg{{At: keep.At, Value: keep.Value}}
			return false
		}
	}
	if text == nil || to == nil {
		return false
	}
	// &w is how an argument that the call changes is written; the
	// method call that this becomes takes the place itself.
	dest := to.Value
	amp := false
	if u, ok := dest.(*ast.UnaryExpr); ok && u.Op == token.AND {
		dest = u.X
		amp = true
	}
	at := e.At
	var line ast.Expr = text.Value
	if name == "println" {
		line = &ast.BinaryExpr{At: text.At, Op: token.ADD, X: text.Value, Y: &ast.BasicLit{At: text.At, Kind: token.RAWSTRING, Lit: "\n"}}
	}
	write := &ast.CallExpr{
		At:   to.At,
		Fun:  &ast.SelectorExpr{At: to.At, X: dest, Sel: "write"},
		Args: []*ast.Arg{{At: text.At, Value: line}},
		End:  e.End,
	}
	fun := &ast.Ident{At: at, Name: "printed"}
	c.trapIdents[fun] = true
	c.printCalls[fun] = true
	c.printDests[write.Fun.(*ast.SelectorExpr)] = true
	c.printAmps[write.Fun.(*ast.SelectorExpr)] = amp
	e.Fun = fun
	e.Args = []*ast.Arg{{At: to.At, Value: write}}
	return true
}

// badPrint is a print(x, to: w) that was refused: where, why, and the
// arguments it was left without.
type badPrint struct {
	at   token.Pos
	why  string
	rest []*ast.Arg
}

// printDest holds a checked print(x, to: w) to the way an argument is
// written: &w when the destination's write changes it, as a buffer's
// does, and w alone when it does not, as a file's or a socket's.
func (c *Checker) printDest(e *ast.CallExpr) {
	if len(e.Args) != 1 {
		return
	}
	write, ok := e.Args[0].Value.(*ast.CallExpr)
	if !ok {
		return
	}
	sel, ok := write.Fun.(*ast.SelectorExpr)
	if !ok || !c.printDests[sel] {
		return
	}
	s := c.info.Selections[sel]
	if s == nil || s.Kind != SelMethod || s.Sig == nil || s.Sig.Recv == nil {
		return
	}
	changes := s.Sig.Recv.Mode == ast.Mut
	switch amp := c.printAmps[sel]; {
	case changes && !amp:
		c.errorf(sel.At, "%s's write changes it, so the destination is written with &, as an argument that a call changes is: print(x, to: &w)", s.Recv)
	case !changes && amp:
		c.errorf(sel.At, "%s's write does not change it, so the destination is written without &: print(x, to: w)", s.Recv)
	}
}

// println, print, eprintln and eprint take any number of things to
// print, joined by one space (SPEC §5.5): println("x =", x, "y =", y)
// is println(f"{"x ="} {x} {"y ="} {y}"), and println() is
// println(""). Each argument is what an f-string's braces accept, and
// is written as they write it.
//
// printArgs rewrites such a call where it stands, before it is
// checked, into the call of one string it has always been: several
// arguments become that f-string, none becomes "", and one that is
// not a string becomes f"{x}". One string stays as it is, so that
// println(s) copies nothing and println("text") allocates nothing.
// Whether the one argument is a string is found by checking it once
// for its type alone: what that check moved and reported is put back,
// and the call's own check does it again. A destination, to: w, stays
// after what is printed, for printTo.
func (c *Checker) printArgs(e *ast.CallExpr) {
	id, ok := e.Fun.(*ast.Ident)
	if !ok || c.trapIdents[id] || c.printJoined[e] {
		return
	}
	name := id.Name
	if name != "print" && name != "println" && name != "eprint" && name != "eprintln" {
		return
	}
	fn, ok := c.fn.scope.Lookup(name).(*types.Func)
	if !ok || fn != c.prelude.Scope.LookupLocal(name) {
		// A function of the program's own by that name.
		return
	}
	var texts, named []*ast.Arg
	for _, a := range e.Args {
		switch {
		case a.Spread:
			// A list spread is not a list of things to print: the
			// call's own check says so.
			return
		case a.Name != "":
			named = append(named, a)
		case len(named) > 0:
			// Something to print after a named argument: printTo and
			// the call's check have the words for it.
			return
		default:
			texts = append(texts, a)
		}
	}
	if len(named) == 0 {
		c.printFormatHint(e, name, texts)
	}
	at := e.At
	var text ast.Expr
	switch len(texts) {
	case 0:
		text = &ast.BasicLit{At: at, Kind: token.RAWSTRING, Lit: ""}
	case 1:
		x := texts[0].Value
		switch x.(type) {
		case *ast.FString:
			return
		case *ast.BasicLit:
			if lit := x.(*ast.BasicLit); lit.Kind == token.STRING || lit.Kind == token.RAWSTRING {
				return
			}
		}
		// Is it a string? Checked for its type, then undone.
		errs, before := len(c.errors), c.snapshot()
		op := c.expr(x, nil)
		isString := op.mode == invalid || op.typ == nil || types.Underlying(op.typ) == types.Typ[types.String]
		c.errors = c.errors[:errs]
		c.restore(before)
		if isString {
			return
		}
		text = &ast.FString{At: x.Pos(), Parts: []*ast.FStringPart{{X: x}}}
	default:
		f := &ast.FString{At: texts[0].Value.Pos()}
		for i, a := range texts {
			if i > 0 {
				f.Parts = append(f.Parts, &ast.FStringPart{Text: " "})
			}
			f.Parts = append(f.Parts, &ast.FStringPart{X: a.Value})
		}
		text = f
	}
	c.printJoined[e] = true
	e.Args = append([]*ast.Arg{{At: text.Pos(), Value: text}}, named...)
}

// printFormatHint warns of println("x = {}", x): valid, the arguments
// joined by a space, but written as another language's format, which
// deox does not do. A string literal that holds a brace pair, with
// something after it to print, is the sign; a literal alone says
// nothing. When the pairs are all {} and as many as what follows, the
// f-string is spelled out.
func (c *Checker) printFormatHint(e *ast.CallExpr, name string, texts []*ast.Arg) {
	if len(texts) < 2 {
		return
	}
	lit, ok := texts[0].Value.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return
	}
	body := lit.Lit // as written, escapes and all
	open := strings.Index(body, "{")
	if open < 0 || !strings.Contains(body[open:], "}") {
		return
	}
	rest := texts[1:]
	if strings.Count(body, "{}") == len(rest) && strings.Count(body, "{") == len(rest) {
		var sb strings.Builder
		i := 0
		for _, part := range strings.SplitAfter(body, "{}") {
			if strings.HasSuffix(part, "{}") {
				sb.WriteString(strings.TrimSuffix(part, "{}"))
				sb.WriteString("{" + exprText(rest[i].Value, "x") + "}")
				i++
			} else {
				sb.WriteString(part)
			}
		}
		c.warnf(lit.At, "%s does not format: it prints its arguments joined by a space; write %s(f\"%s\")", name, name, sb.String())
		// deox fix writes the f-string over the arguments, when they
		// are the call's last and the literal is where it says.
		if src := c.srcs[c.file]; src != nil && e.End.Offset < len(src) && src[e.End.Offset] == ')' && lit.At.Offset < len(src) && src[lit.At.Offset] == '"' {
			for _, w := range c.info.Warnings {
				if w.File == c.file && w.Pos == lit.At {
					w.Fix = c.edit("Write the f-string", lit.At.Offset, e.End.Offset, "f\""+sb.String()+"\"")
				}
			}
		}
		return
	}
	c.warnf(lit.At, "%s does not format: it prints its arguments joined by a space; write an f-string, f\"... {x} ...\"", name)
}
