package checker

import (
	"fmt"
	"sort"
	"strings"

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

// Note is one thing the checker decided that the source does not
// write (SPEC §10, #608 step 15): a copy, a parameter a body keeps, a
// bound a body asks of a type parameter, or a value an adapter drops
// after a call. deox explain prints each as a line, its place and its
// Text; the language server shows Hint where it goes, with Text as
// its tooltip.
type Note struct {
	// Pos is where the note is placed and its hint shown.
	Pos token.Pos
	// Hint is the word shown in the text: "copy" before a copied
	// value, "own" before the type of a parameter the body keeps,
	// ": copyable" after a type parameter the body asks it of,
	// "adapter" before a function or value an adapter stands for.
	Hint string
	// PadRight says a space follows the hint: it comes before what
	// it is about.
	PadRight bool
	// Text says what was decided and the line that decided it.
	Text string
}

// NotesIn lists what the checker decided in d that its source does not
// write, in the order of the source: the copies (CopiesIn), the
// parameters a function keeps with no mode written (Keeps), the bounds
// its body asks with none written (Asked), and each function or value
// that lends where a keeping type is wanted, which an adapter stands
// for and drops what it was given once the call has returned
// (FnAdapts, IfaceBoxes). Nothing the programmer wrote is listed.
func (info *Info) NotesIn(d ast.Decl) []Note {
	var out []Note
	for _, cp := range info.CopiesIn(d) {
		out = append(out, Note{Pos: cp.Pos, Hint: "copy", PadRight: true, Text: cp.String()})
	}
	if fd, ok := d.(*ast.FuncDecl); ok {
		if fn := info.Funcs[fd]; fn != nil {
			out = append(out, info.keepNotes(fd, fn)...)
			out = append(out, info.askNotes(fd, fn)...)
		}
	}
	walkChildren(d, func(n any) bool {
		if e, ok := n.(ast.Expr); ok {
			if lit := info.FnAdapts[e]; lit != nil {
				out = append(out, info.fnAdapterNotes(e, lit)...)
			}
			if iface := info.IfaceBoxes[e]; iface != nil {
				out = append(out, info.ifaceAdapterNotes(e, iface)...)
			}
		}
		return true
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Pos.Offset < out[j].Pos.Offset })
	return out
}

// funcLabel is how a note names a function: its name, and its
// receiver's type for a method.
func funcLabel(fd *ast.FuncDecl, fn *types.Func) string {
	if fn.Recv != nil && fn.Recv.Obj != nil {
		return fn.Recv.Obj.Name() + "." + fd.Name
	}
	return fd.Name
}

// keepNotes are the parameters fn keeps with no mode written, each
// placed before its type, where `own` would be written.
func (info *Info) keepNotes(fd *ast.FuncDecl, fn *types.Func) []Note {
	var out []Note
	for _, k := range info.Keeps(fn) {
		var p *ast.Param
		if k.Recv {
			p = fd.Receiver
		} else {
			for _, q := range fd.Params {
				if q.Name == k.Name {
					p = q
				}
			}
		}
		if p == nil {
			continue
		}
		at := p.At
		if p.Type != nil {
			at = p.Type.Pos()
		}
		what := k.Name
		if k.Recv {
			what = "its receiver " + k.Name
		}
		why := "as an interface its type claims says"
		if k.Line > 0 {
			why = fmt.Sprintf("read from line %d of its body", k.Line)
		}
		out = append(out, Note{Pos: at, Hint: "own", PadRight: true, Text: fmt.Sprintf("%s keeps %s, %s: a caller's value moves into the call", funcLabel(fd, fn), what, why)})
	}
	return out
}

// askNotes are the marker bounds fn's body asks of its type
// parameters, each placed after the parameter, where the bound would
// be written: after its name, or before the bounds that are written.
// A bound asked of the receiver type's parameter is placed at that
// parameter in the receiver's type, `Stack[T]`.
func (info *Info) askNotes(fd *ast.FuncDecl, fn *types.Func) []Note {
	var out []Note
	shown := map[string]bool{}
	for _, a := range info.Asked[fn] {
		text := fmt.Sprintf("%s %s %s: %s, read from line %d of its body: a call's type must meet it", funcLabel(fd, fn), AsksWord, a.Param, a.Marker, a.Line)
		var at token.Pos
		hint, pad := ": "+a.Marker, false
		if shown[a.Param] {
			hint = " + " + a.Marker
		}
		if !a.Recv {
			for _, tp := range fd.TypeParams {
				if tp.Name != a.Param {
					continue
				}
				at = tp.At
				at.Offset += len(tp.Name)
				at.Col += len(tp.Name)
				if len(tp.Bounds) > 0 {
					// `T: Show` written: `T: copyable + Show`.
					at, hint, pad = tp.Bounds[0].Pos(), a.Marker+" +", true
				}
			}
		} else {
			text = fmt.Sprintf("%s %s %s: %s of its receiver's type, read from line %d of its body: a call's type must meet it", funcLabel(fd, fn), AsksWord, a.Param, a.Marker, a.Line)
			if fd.Receiver != nil && fd.Receiver.Type != nil {
				walkChildren(fd.Receiver.Type, func(n any) bool {
					if nt, ok := n.(*ast.NamedType); ok && !at.IsValid() && len(nt.Path) == 1 && nt.Path[0] == a.Param {
						at = nt.At
						at.Offset += len(a.Param)
						at.Col += len(a.Param)
					}
					return true
				})
			}
		}
		if !at.IsValid() {
			// Not found where it is written: at the function's name.
			at, hint, pad = fd.At, a.Param+": "+a.Marker, true
		}
		shown[a.Param] = true
		out = append(out, Note{Pos: at, Hint: hint, PadRight: pad, Text: text})
	}
	return out
}

// lentList names the parameters of have that want keeps and have
// lends, and whose value has a drop: "c, a Conn," or "a Conn".
func lentList(want, have []*types.Param) []string {
	var out []string
	for i, p := range have {
		if i >= len(want) || want[i].Mode != ast.Own || p.Mode != ast.Borrow || types.IsTrivial(p.Type) {
			continue
		}
		if p.Name != "" && p.Name != "_" {
			out = append(out, p.Name+", "+withArticle(p.Type.String())+",")
		} else {
			out = append(out, withArticle(p.Type.String()))
		}
	}
	return out
}

// fnAdapterNotes is the note for a function, named or held in a
// variable, that lends where the function type it is used as keeps:
// the closure that stands for it drops the value after each call
// (#608 step 10, fnadapt.go).
func (info *Info) fnAdapterNotes(e ast.Expr, lit *ast.FuncLit) []Note {
	want, _ := info.Types[e].(*types.Signature)
	var have *types.Signature
	walkChildren(lit, func(n any) bool {
		if c, ok := n.(*ast.CallExpr); ok && have == nil {
			if ci := info.Calls[c]; ci != nil {
				have = ci.Sig
			}
		}
		return true
	})
	if want == nil || have == nil {
		return nil
	}
	lent := lentList(want.Params, have.Params)
	if len(lent) == 0 {
		return nil
	}
	return []Note{{Pos: e.Pos(), Hint: "adapter", PadRight: true, Text: fmt.Sprintf("%s lends %s where %s keeps it: an adapter takes it and drops it after each call", exprString(e), strings.Join(lent, " and "), want)}}
}

// ifaceAdapterNotes are the notes for a value used as an interface
// whose methods give it, or an argument, to a method of its type that
// only lends it: the interface value's method table drops it once the
// method has returned (#608 step 10, #1050, #1112).
func (info *Info) ifaceAdapterNotes(e ast.Expr, iface *types.Named) []Note {
	n, ok := info.Types[e].(*types.Named)
	if !ok {
		return nil
	}
	it, ok := iface.Underlying().(*types.Interface)
	if !ok {
		return nil
	}
	var out []Note
	for _, m := range it.Methods {
		f := n.Method(m.Name)
		if f == nil || f.Sig == nil || m.Sig == nil {
			continue
		}
		have := n.MethodSig(f)
		var lent []string
		if m.Sig.Recv != nil && have.Recv != nil && m.Sig.Recv.Mode == ast.Own && have.Recv.Mode == ast.Borrow && !types.IsTrivial(n) {
			lent = append(lent, "its receiver, "+withArticle(n.String())+",")
		}
		lent = append(lent, lentList(m.Sig.Params, have.Params)...)
		if len(lent) == 0 {
			continue
		}
		out = append(out, Note{Pos: e.Pos(), Hint: "adapter", PadRight: true, Text: fmt.Sprintf("%s.%s lends %s where %s keeps it: an adapter drops it after each call through %s", n.Obj.Name(), m.Name, strings.Join(lent, " and "), iface, iface)})
	}
	return out
}
