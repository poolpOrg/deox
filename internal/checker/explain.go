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
	// InLoop is the line of the loop whose body holds both the copy and
	// the change that forced it, 0 for none; Holds is what the copied
	// value holds that the change then copies whole ("List and Map"),
	// and Forced the change's line. Each turn of that loop pays for a
	// copy of all it holds: the loop takes time in the square of their
	// size.
	InLoop int
	Holds  string
	Forced int
	// Back is the line where the copy, bound to a let mut, is written
	// back to the place it was read from in the same loop body, 0 for
	// none: the change between copies all it holds on every turn.
	Back int
	// Var is that let's name, and Place the place it is read from and
	// written back to.
	Var   string
	Place string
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
		return fmt.Sprintf("the loop walks a copy of %s, %s", what, cp.Why) + cp.loopCost()
	}
	return fmt.Sprintf("%s is copied %s", what, cp.Why) + cp.loopCost()
}

// loopCost is what a copy forced in a loop costs, when it is in one.
func (cp Copy) loopCost() string {
	if cp.InLoop == 0 {
		return ""
	}
	if cp.Back > 0 {
		place := cp.Place
		if place == "" {
			place = "the place it came from"
		}
		return fmt.Sprintf("; inside the loop at line %d it is changed and written back at line %d: each turn copies all it holds (its %s) to change it, so the loop takes time in the square of their size; change %s in place instead of %s", cp.InLoop, cp.Back, cp.Holds, place, cp.Var)
	}
	if cp.Loop {
		return fmt.Sprintf("; inside the loop at line %d: each turn copies all it holds (its %s) to walk it, so the loop takes time in the square of their size; walk it by index, or keep what is added and add it after the walk", cp.InLoop, cp.Holds)
	}
	return fmt.Sprintf("; inside the loop at line %d: each turn copies all it holds (its %s), so the loop takes time in the square of their size; end the copy in a block before line %d, read the field you need, or change it in place", cp.InLoop, cp.Holds, cp.Forced)
}

// copyName is how deox explain names what is copied, or changed: a
// name or a path of fields, with indexes that are names or literals,
// "nodes[0].kids"; "" for anything else.
func copyName(e ast.Expr) string {
	if sel, ok := e.(*ast.SelectorExpr); ok {
		// nodes[0].kids: a field of what has a name.
		if x := copyName(sel.X); x != "" {
			return x + "." + sel.Sel
		}
		return ""
	}
	if ix, ok := e.(*ast.IndexExpr); ok && len(ix.Index) == 1 {
		// xs[0], xs[i]: an index that is a name or a literal.
		x, i := copyName(ix.X), copyName(ix.Index[0])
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

// containerOf names the collection an unnamed copy was taken from: xs
// for xs.get(i) or xs[a..b], "" for anything else.
func containerOf(e ast.Expr) string {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	switch x := e.(type) {
	case *ast.OrExpr:
		// xs.get(i) or a default
		return containerOf(x.X)
	case *ast.CallExpr:
		if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
			return copyName(sel.X)
		}
	case *ast.IndexExpr:
		// xs[i], or a slice xs[a..b]
		return copyName(x.X)
	}
	return ""
}

// readFrom names the collection and the key a value is read from:
// xs and i for xs[i] or xs.get(i) (with an or after it), m and k for
// m[k] or m.get(k); "" when it is not such a read or either has no
// name.
func readFrom(e ast.Expr) (from, key string) {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
			continue
		case *ast.OrExpr:
			e = x.X
			continue
		}
		break
	}
	switch x := e.(type) {
	case *ast.IndexExpr:
		if len(x.Index) == 1 {
			return copyName(x.X), copyName(x.Index[0])
		}
	case *ast.CallExpr:
		if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel == "get" && len(x.Args) == 1 {
			return copyName(sel.X), copyName(x.Args[0].Value)
		}
	}
	return "", ""
}

// isName says whether e is the name n, or own n.
func isName(e ast.Expr, n string) bool {
	if u, ok := e.(*ast.UnaryExpr); ok {
		e = u.X
	}
	id, ok := e.(*ast.Ident)
	return ok && id.Name == n
}

// under says whether the place on is at or inside the place at.
func under(on, at string) bool {
	return on == at || strings.HasPrefix(on, at+".") || strings.HasPrefix(on, at+"[")
}

// span is a loop's body, by offset, and the loop's line.
type span struct {
	from, to, line int
	body           *ast.Block
}

// innermost is the line of the innermost loop whose body holds the
// offset at, and its span; 0 for none.
func innermost(loops []span, at int) (span, bool) {
	var best span
	found := false
	for _, l := range loops {
		if l.from <= at && at < l.to && (!found || l.to-l.from < best.to-best.from) {
			best, found = l, true
		}
	}
	return best, found
}

// buffersOf names what a value of t holds that a copy shares and a
// change to its source copies whole: "List", "Map", "Set", "string".
func buffersOf(t types.Type, seen map[types.Type]bool, out map[string]bool) {
	if t == nil || seen[t] {
		return
	}
	seen[t] = true
	switch x := t.(type) {
	case *types.Basic:
		if x.Kind == types.String || x.Kind == types.Bytes {
			out["string"] = true
		}
	case *types.Named:
		if x.Obj != nil && x.Obj.Pkg != nil && x.Obj.Pkg.Name == "prelude" {
			switch x.Obj.Name() {
			case "List", "Map", "Set":
				out[x.Obj.Name()] = true
				return
			}
		}
		buffersOf(x.Underlying(), seen, out)
	case *types.Struct:
		for _, f := range x.Fields {
			buffersOf(f.Type, seen, out)
		}
	case *types.Tuple:
		for _, e := range x.Elems {
			buffersOf(e, seen, out)
		}
	case *types.Array:
		buffersOf(x.Elem, seen, out)
	case *types.Enum:
		for _, v := range x.Variants {
			for _, f := range v.Fields {
				buffersOf(f.Type, seen, out)
			}
		}
	}
}

// holdsText is buffersOf as words: "List and Map", "string".
func holdsText(t types.Type) string {
	out := map[string]bool{}
	buffersOf(t, map[types.Type]bool{}, out)
	var names []string
	for _, n := range []string{"List", "Map", "Set", "string"} {
		if out[n] {
			names = append(names, n)
		}
	}
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// CopiesIn lists the copies made in n, a declaration or a body, in the
// order of the source.
func (info *Info) CopiesIn(n any) []Copy {
	var out []Copy
	name := copyName
	// The loops' bodies, for a copy that a change in the same body
	// forced: it is paid on every turn.
	var loops []span
	walkChildren(n, func(n any) bool {
		var body *ast.Block
		var at token.Pos
		switch x := n.(type) {
		case *ast.ForStmt:
			body, at = x.Body, x.At
		case *ast.WhileStmt:
			body, at = x.Body, x.At
		case *ast.LoopStmt:
			body, at = x.Body, x.At
		}
		if body != nil {
			loops = append(loops, span{from: body.At.Offset, to: body.End.Offset, line: at.Line, body: body})
		}
		return true
	})
	// Read, changed, written back: let mut x = xs[i] (or xs.get(i), or
	// m[k], m.get(k)), then xs[i] = x or m.insert(k, x), in one loop
	// body. The copy shares its buffers with the place until the change,
	// which then copies them all, on every turn.
	type rmw struct {
		back  int
		name  string
		loop  int
		place string
	}
	backs := map[ast.Expr]rmw{}
	walkChildren(n, func(n any) bool {
		let, ok := n.(*ast.LetStmt)
		if !ok || !let.Mutable || let.Value == nil {
			return true
		}
		bind, ok := let.Pattern.(*ast.BindPat)
		if !ok {
			return true
		}
		l, in := innermost(loops, let.At.Offset)
		if !in {
			return true
		}
		place := copyName(let.Value)
		from, key := readFrom(let.Value)
		// The write back, later in the same loop body.
		found := 0
		walkChildren(l.body, func(m any) bool {
			if found > 0 {
				return false
			}
			switch w := m.(type) {
			case *ast.AssignStmt:
				if w.At.Offset <= let.At.Offset || w.Op != token.ASSIGN || !isName(w.RHS, bind.Name) {
					return true
				}
				to := copyName(w.LHS)
				if to != "" && (to == place || (from != "" && key != "" && to == from+"["+key+"]")) {
					found = w.At.Line
				}
			case *ast.CallExpr:
				if w.At.Offset <= let.At.Offset || from == "" || key == "" || len(w.Args) != 2 {
					return true
				}
				sel, ok := w.Fun.(*ast.SelectorExpr)
				if !ok || (sel.Sel != "insert" && sel.Sel != "set") || copyName(sel.X) != from {
					return true
				}
				if copyName(w.Args[0].Value) == key && isName(w.Args[1].Value, bind.Name) {
					found = w.At.Line
				}
			}
			return true
		})
		if found > 0 {
			at := place
			if at == "" && from != "" && key != "" {
				at = from + "[" + key + "]"
			}
			mark := func(m any) bool {
				if e, ok := m.(ast.Expr); ok && info.ValueCopies[e] && !info.ValueMoves[e] {
					backs[e] = rmw{back: found, name: bind.Name, loop: l.line, place: at}
				}
				return true
			}
			mark(let.Value)
			walkChildren(let.Value, mark)
		}
		return true
	})
	cost := func(cp *Copy, node ast.Node, e ast.Expr) {
		if b, ok := backs[e]; ok && e != nil {
			if holds := holdsText(cp.Type); holds != "" {
				cp.InLoop, cp.Holds, cp.Back, cp.Var, cp.Place = b.loop, holds, b.back, b.name, b.place
				return
			}
		}
		forced, ok := info.CopyForcedAt[node]
		if !ok {
			return
		}
		// What the copy holds is copied whole only where the change
		// writes inside it: nodes[0].kids.push while nodes[0] is copied,
		// xs.push while a loop walks xs. A change that puts a new value
		// in the place, or that changes the collection the copy was
		// taken from (remove, clear), leaves the copy's buffers alone:
		// it took a count on them, and that is all.
		on := info.CopyForcedOn[node]
		switch {
		case on == "":
			return
		case cp.What != "":
			if !under(on, cp.What) || (on == cp.What && strings.Contains(cp.Why, " would assign ")) {
				return
			}
		default:
			from := containerOf(e)
			if from == "" || on == from || !under(on, from) {
				return
			}
		}
		l, in := innermost(loops, cp.Pos.Offset)
		if !in || forced.Offset < l.from || forced.Offset >= l.to {
			return
		}
		if holds := holdsText(cp.Type); holds != "" {
			cp.InLoop, cp.Holds, cp.Forced = l.line, holds, forced.Line
		}
	}
	walkChildren(n, func(n any) bool {
		switch x := n.(type) {
		case *ast.ForStmt:
			if info.ForCopies[x] && x.Iter != nil {
				cp := Copy{Pos: x.Iter.Pos(), What: name(x.Iter), Type: info.Types[x.Iter], Why: info.CopyWhy[x], Loop: true}
				cost(&cp, x, x.Iter)
				out = append(out, cp)
			}
		case ast.Expr:
			if info.ValueCopies[x] && !info.ValueMoves[x] && !handlesOnly(info.Types[x]) {
				// A handle's copy is an increment, not a buffer's copy:
				// not listed (docs/shared.md, part 2).
				cp := Copy{Pos: x.Pos(), What: name(x), Type: info.Types[x], Why: info.CopyWhy[x]}
				cost(&cp, x, x)
				out = append(out, cp)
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
	// "adapter" before a function or value an adapter stands for,
	// "borrow" before the result type of a function whose result is a
	// part of a parameter by its body (#608 step 11), "captures a copy
	// of x" before a stored closure that changes its own copy of x
	// (#1416), "narrows" before a pattern's binding that takes the name
	// of the local its subject is (#1479).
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
// (FnAdapts, IfaceBoxes), and each stored closure that changes its own
// copy of a variable it captures (#1416). Nothing the programmer wrote
// is listed.
func (info *Info) NotesIn(d ast.Decl) []Note {
	var out []Note
	for _, cp := range info.CopiesIn(d) {
		out = append(out, Note{Pos: cp.Pos, Hint: "copy", PadRight: true, Text: cp.String()})
	}
	out = append(out, info.letNotes(d)...)
	if fd, ok := d.(*ast.FuncDecl); ok {
		if fn := info.Funcs[fd]; fn != nil {
			out = append(out, info.keepNotes(fd, fn)...)
			out = append(out, info.askNotes(fd, fn)...)
			out = append(out, info.lieNotes(fd, fn)...)
		}
	}
	walkChildren(d, func(n any) bool {
		if lit, ok := n.(*ast.FuncLit); ok {
			for _, v := range changedCopies(info.Closures[lit]) {
				out = append(out, Note{Pos: lit.At, Hint: "captures a copy of " + v.Name(), PadRight: true, Text: fmt.Sprintf("this closure changes its own copy of %s, of type %s: it is stored, not passed to a borrowed parameter, so the change is not seen outside it", v.Name(), v.Type)})
			}
		}
		if bp, ok := n.(*ast.BindPat); ok {
			if v := info.Defs[bp]; v != nil && info.Narrows[v] != nil {
				h := info.Narrows[v]
				what := "local"
				if h.IsParam {
					what = "parameter"
				}
				out = append(out, Note{Pos: bp.At, Hint: "narrows", PadRight: true, Text: fmt.Sprintf("%s takes the name of the %s %s of line %d, which its pattern's subject is: the one place a local may hide another of its function (#1479)", bp.Name, what, h.Name(), h.Pos().Line)})
			}
		}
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

// returnsWhole is the line of a return of fd that gives the parameter
// name itself, or 0.
func returnsWhole(fd *ast.FuncDecl, name string) int {
	line := 0
	walkChildren(fd.Body, func(n any) bool {
		if _, ok := n.(*ast.FuncLit); ok {
			return false // a closure's returns are its own
		}
		if r, ok := n.(*ast.ReturnStmt); ok && line == 0 {
			if id, ok := unparenExpr(r.Value).(*ast.Ident); ok && id.Name == name {
				line = r.At.Line
			}
		}
		return true
	})
	return line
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
		if line := returnsWhole(fd, k.Name); line > 0 && !k.Recv {
			// #608 step 11, part 7: a parameter returned whole is taken
			// and given back, never lent; -> borrow T on it is refused.
			out = append(out, Note{Pos: at, Hint: "own", PadRight: true, Text: fmt.Sprintf("%s takes %s and gives it back, returned whole at line %d: a caller's value moves into the call and comes back as its result, and is not lent", funcLabel(fd, fn), what, line)})
			continue
		}
		out = append(out, Note{Pos: at, Hint: "own", PadRight: true, Text: fmt.Sprintf("%s keeps %s, %s: a caller's value moves into the call", funcLabel(fd, fn), what, why)})
	}
	return out
}

// lieNotes is the result fn returns as a part of a parameter, by its
// body and with nothing written (#608 step 11, part 2b-i): placed
// before the result type, where `borrow` would be written, and saying
// the whole of what would be, `-> borrow T from p`.
func (info *Info) lieNotes(fd *ast.FuncDecl, fn *types.Func) []Note {
	sig := fn.Sig
	if _, written := fd.Result.(*ast.BorrowType); written || fd.ResultMut || fd.Result == nil || sig == nil || !sig.ResultBorrow || sig.From == "" {
		return nil
	}
	in, ok := info.Lies[fn]
	if !ok || in.Param != sig.From {
		return nil
	}
	what := in.Param
	if in.Recv {
		what = "its receiver " + in.Param
	}
	return []Note{{Pos: fd.Result.Pos(), Hint: "borrow", PadRight: true, Text: fmt.Sprintf("%s returns a part of %s, read from line %d of its body: -> borrow %s from %s, with no count taken; a caller reads it where it lies", funcLabel(fd, fn), what, in.Line, sig.Result, in.Param)}}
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

// letNotes are what a let decided that its source does not write
// (#608 step 15): a shared handle that names the same object as the
// one it was taken from, a borrow of what was lent, and the first
// change of a copy, where the buffer it still shares with its source
// is copied whole.
func (info *Info) letNotes(d ast.Decl) []Note {
	var out []Note
	walkChildren(d, func(n any) bool {
		let, ok := n.(*ast.LetStmt)
		if !ok || let.Value == nil {
			return true
		}
		bp, ok := let.Pattern.(*ast.BindPat)
		if !ok || bp.Name == "_" {
			return true
		}
		v := info.Defs[bp]
		if v == nil {
			return true
		}
		e := let.Value
		t := info.Types[e]
		src := copyName(e)
		copied := info.ValueCopies[e] && !info.ValueMoves[e]
		switch {
		case copied && isSharedHandle(t) && src != "":
			// A handle's copy is a count, not listed as a copy: what
			// it means is that the two names reach one object.
			out = append(out, Note{Pos: bp.At, Hint: "shares " + src, PadRight: true, Text: fmt.Sprintf("%s is a copy of the handle %s, an increment: both reach one %s, so a change through either is seen through the other", bp.Name, src, t.(*types.Ref).Elem)})
		case v.Borrowed && v.Root != nil && !v.IsParam && info.lentCall(e):
			// A call's lent result bound by a let (#1623's case): a read
			// of an element or a field is a borrow too, one that a later
			// change turns into a copy, and says nothing here.
			out = append(out, Note{Pos: bp.At, Hint: "lent from " + v.Root.Name(), PadRight: true, Text: fmt.Sprintf("%s is lent from %s: no count is taken, and %s may not change while %s is used", bp.Name, v.Root.Name(), v.Root.Name(), bp.Name)})
		case let.Mutable && copied && isBuffer(t):
			// A List, a Map, a Set or a string: any change inside it
			// writes into its buffer. A struct's change may write a field
			// that is no buffer, and copies nothing; its copies are the
			// loop and read-and-write-back notes'.
			ch, ok := info.FirstChange[v]
			root := info.rootVar(e)
			if !ok || root == nil {
				return true
			}
			holder := info.holderAt(d, root, let.At, ch.Pos)
			if holder == nil || holder == v {
				return true
			}
			from := src
			if from == "" {
				from = root.Name()
			}
			where := "here, its first change"
			if ch.Borrow {
				// Lent mutably: the copy is made where the callee first
				// writes into it, if it does.
				where = "by its first change, which this call may make"
			}
			out = append(out, Note{Pos: ch.Pos, Hint: "copies " + bp.Name, PadRight: true, Text: fmt.Sprintf("%s's %s, shared with %s since line %d, is copied whole %s, since %s still holds it; a later change is made in place", bp.Name, t, from, let.At.Line, where, holder.Name())})
		}
		return true
	})
	return out
}

// rootVar is the variable a name or a path of fields and indexes is
// read from, or nil.
func (info *Info) rootVar(e ast.Expr) *types.Var {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.SelectorExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.Ident:
			v, _ := info.Uses[x].(*types.Var)
			return v
		default:
			return nil
		}
	}
}

// holderAt is the variable that holds v's value at pos in d, or nil
// when it is not known: v itself when it is a parameter, whose caller
// holds it, or a local not moved before pos, which holds its value
// until its scope ends, after its last use too; the local a let moved
// it into, followed the same way; nil when it was moved elsewhere.
func (info *Info) holderAt(d ast.Decl, v *types.Var, from, pos token.Pos) *types.Var {
	for range 16 {
		if v.IsParam {
			return v
		}
		var move *ast.Ident
		walkChildren(d, func(n any) bool {
			if id, ok := n.(*ast.Ident); ok && id.At.Offset < pos.Offset && info.Uses[id] == types.Object(v) && info.ValueMoves[id] {
				move = id
			}
			return move == nil
		})
		if move == nil {
			if info.releasedBefore(d, v, from, pos) {
				return nil
			}
			return v
		}
		var into *types.Var
		walkChildren(d, func(n any) bool {
			if let, ok := n.(*ast.LetStmt); ok && let.Value != nil && unparenExpr(let.Value) == ast.Expr(move) {
				if bp, ok := let.Pattern.(*ast.BindPat); ok {
					into = info.Defs[bp]
				}
			}
			return into == nil
		})
		if into == nil {
			return nil
		}
		v = into
	}
	return nil
}

// releasedBefore reports whether the local v let go of the buffer it
// shared from from on, before pos: it was assigned whole, or changed
// itself first, which copied the buffer away from it. A change of v
// before from shared nothing yet.
func (info *Info) releasedBefore(d ast.Decl, v *types.Var, from, pos token.Pos) bool {
	if ch, ok := info.FirstChange[v]; ok && ch.Pos.Offset > from.Offset && ch.Pos.Offset < pos.Offset {
		return true
	}
	released := false
	walkChildren(d, func(n any) bool {
		if as, ok := n.(*ast.AssignStmt); ok && as.Op == token.ASSIGN && as.At.Offset > from.Offset && as.At.Offset < pos.Offset {
			if id, ok := as.LHS.(*ast.Ident); ok && info.Uses[id] == types.Object(v) {
				released = true
			}
		}
		return !released
	})
	return released
}

// lentCall reports whether e, under an or and parentheses, is a call
// whose result is lent: -> borrow T, written or read from its body.
func (info *Info) lentCall(e ast.Expr) bool {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.OrExpr:
			e = x.X
		case *ast.CallExpr:
			ci := info.Calls[x]
			return ci != nil && ci.Sig != nil && ci.Sig.ResultBorrow
		default:
			return false
		}
	}
}

// isBuffer reports whether t is itself a buffer: a List, a Map, a Set,
// a string or bytes, whose every change inside writes into it.
func isBuffer(t types.Type) bool {
	switch x := t.(type) {
	case *types.Basic:
		return x.Kind == types.String || x.Kind == types.Bytes
	case *types.Named:
		if x.Obj != nil && x.Obj.Pkg != nil && x.Obj.Pkg.Name == "prelude" {
			switch x.Obj.Name() {
			case "List", "Map", "Set":
				return true
			}
		}
	}
	return false
}
