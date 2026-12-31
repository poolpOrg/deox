package cgen

import (
	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// Which functions go without a stack check (SPEC §6.1).
//
// The invariant. A checked function is entered with at least
// DX_STACK_MARGIN bytes of stack below it (64 KiB): its prologue has
// seen so. That margin is what its own frame and the runtime's C
// functions run in, which were never checked. An unchecked function
// is one more thing that runs in it, so it is held to a budget: along
// any chain of calls that starts at a checked function and goes
// through unchecked ones only, the frames add up to no more than
// leafBudget bytes (8 KiB, an eighth of the margin). The rest of the
// margin stays what it was for. On a freestanding target, whose margin
// is 8 KiB, it is 256 bytes less (FreeLeafBudget): what an interrupt's
// entry saves on the stack it interrupts.
//
// An unchecked function is therefore a leaf of the checked world: it
// calls nothing but other unchecked functions, in no cycle; it makes
// no indirect call (a closure, an interface method and a function
// value are always checked on entry), no foreign call (which switches
// stacks through the runtime) and no call into the runtime that could
// allocate, park or unwind with its own frames to pay for. What is
// left is arithmetic on numbers and on small aggregates of numbers:
// add, rotr, load32, a field multiplication, and the wipe of such an
// aggregate (leafBuiltin).
//
// An onexit stands in a leaf only when the checker infers that nothing
// the function reaches can panic (Info.Effects, NoPanic): no check it
// does not prove (an index, a slice, arithmetic that may overflow, a
// division), no allocation, no recursion and no callee that is not
// inferred or declared @nopanic. A leaf already makes no call through
// a function value or an interface and holds no value whose drop runs
// code of the program. Nothing then unwinds between the onexit and the
// exits, and its statement runs at the exits alone, inline: its flag
// and what it reads are plain locals, and no frame, no pad and no
// check stand around it. Where the checker cannot tell, the function
// is checked and keeps its pad, as before. Both backends key this on
// the function going unchecked, a leaf or a function a @nopanic one
// reaches (nopanic.go): neither unwinds.
//
// The C compiler's real frame is not known here, so the bound is
// taken from the source, generously: twice the size of every
// parameter and local and four times that of every aggregate an
// expression makes, with every scalar counted as 8 bytes (16 for a
// 128-bit integer), plus leafPerNode bytes for
// each expression (at -O0 a temporary and a call frame of an inline
// helper may stand behind each), plus leafBase for the call itself.
// A function that does not fit is checked, as is anything not written
// as a plain function with a body. Both backends ask this one
// predicate, and the frame an LLVM function keeps for its aggregates
// is made of the same locals and temporaries.
const (
	leafBudget  = 8 * 1024
	leafBase    = 256
	leafPerNode = 32
)

// FreeLeafBudget is a freestanding target's budget, which cmd/deox's
// TestSwitchIrqSum adds to the saves: its margin is 8 KiB
// at the least, and an interrupt's entry saves the interrupted
// context's registers on that context's stack, inside the same margin
// (#2447): the Cortex-M33's core frame with the floating-point
// registers and its entry's saves, 208 bytes, riscv32's 128, rounded
// up to 256. The rest of what an interrupt uses is on a stack of its
// own (std/runtime/switch).
const FreeLeafBudget = leafBudget - 256

// leafLimit is the budget of the target being built: a none target's
// takes interrupts on a context's stack, a wasm target's does not, and
// keeps the hosted budget.
func (g *Gen) leafLimit() int {
	if g.info.Target.IsFreestanding() {
		return FreeLeafBudget
	}
	return leafBudget
}

type leafInfo struct {
	need     int  // bytes of stack below the caller this function may use
	ok       bool // unchecked
	visiting bool
}

// uncheckedLeaf reports whether the instance is emitted without a
// stack check.
func (g *Gen) uncheckedLeaf(inst *fnInst) bool {
	if inst == nil || inst.fn == nil || len(inst.binds) > 0 {
		return false
	}
	_, ok := g.leafNeed(inst.fn)
	return ok
}

// leafNeed computes, once per function, whether fn qualifies and the
// stack it and the deepest chain under it may use.
func (g *Gen) leafNeed(fn *types.Func) (int, bool) {
	if g.leaves == nil {
		g.leaves = map[*types.Func]*leafInfo{}
	}
	if li, ok := g.leaves[fn]; ok {
		if li.visiting {
			return 0, false // a cycle: recursion is always checked
		}
		return li.need, li.ok
	}
	li := &leafInfo{visiting: true}
	g.leaves[fn] = li
	li.need, li.ok = g.leafScan(fn)
	li.visiting = false
	return li.need, li.ok
}

func (g *Gen) leafScan(fn *types.Func) (int, bool) {
	if !plainFunc(fn) || fn.Sig == nil || fn.Sig.Variadic {
		return 0, false
	}
	d := fn.Decl
	if d.Name == "drop" || d.Name == "main" || fnAttr(fn, "test") || fnAttr(fn, "bench") {
		return 0, false
	}
	own := leafBase
	ok := true
	add := func(t types.Type, param bool) {
		n, fits := leafSize(t, param)
		if !fits {
			ok = false
		}
		own += 2 * n
	}
	if fn.Sig.Recv != nil {
		if fn.Sig.Recv.Mode == ast.Mut {
			own += 16
		} else {
			add(fn.Sig.Recv.Type, true)
		}
	}
	for _, p := range fn.Sig.Params {
		if p.Mode == ast.Mut {
			if _, fits := leafSize(p.Type, true); !fits {
				ok = false
			}
			own += 16
			continue
		}
		if p.Mode == ast.Own && !isTrivial(p.Type) {
			ok = false
		}
		add(p.Type, true)
	}
	if fn.Sig.Result != nil {
		add(fn.Sig.Result, false)
	}
	if !ok {
		return 0, false
	}
	deepest := 0
	walkNodes(d.Body, func(n any) {
		if !ok {
			return
		}
		switch x := n.(type) {
		case *ast.FuncLit, *ast.SelectStmt, *ast.SendStmt,
			*ast.WithStmt, *ast.UnsafeStmt, *ast.FString, *ast.CmdLit, *ast.CollectionLit, *ast.ChanExpr, *ast.TryExpr, *ast.OrExpr:
			ok = false
		case *ast.ExitStmt:
			// It runs at the exits alone, with no frame and no pad:
			// only where the checker infers nothing can panic.
			if g.info.Effects[fn]&checker.NoPanic == 0 {
				ok = false
			}
		case *ast.BindPat:
			if v := g.info.Defs[x]; v != nil {
				add(v.Type, false)
			}
		case *ast.LetStmt:
			if v := g.info.Defs[x]; v != nil {
				add(v.Type, false)
			}
		case *ast.CallExpr:
			need, fine := g.leafCall(x)
			if !fine {
				ok = false
				return
			}
			if need > deepest {
				deepest = need
			}
		case *ast.SelectorExpr:
			if sel := g.info.Selections[x]; sel != nil && sel.Kind == checker.SelField && (sel.Derefs > 0 || sel.Raw) {
				ok = false // through a handle: counts and checks in the runtime
			}
		case *ast.IndexExpr:
			if t := g.info.Types[x.X]; t != nil {
				switch u := types.Underlying(t).(type) {
				case *types.Array, *types.Slice:
				case *types.Basic:
					if _, slice := x.Index[0].(*ast.RangeExpr); slice || (u.Kind != types.String && u.Kind != types.Bytes) {
						ok = false
					}
				default:
					ok = false // a List or a Map: generic code of its own
				}
			}
		case *ast.UnaryExpr:
			if g.info.OpCalls[x] != nil {
				ok = false // -a that is a call of neg()
			}
		case *ast.BinaryExpr:
			if g.info.OpCalls[x] != nil {
				ok = false // a call of add(), of scale() for k * v, and their kin
			}
			if t := g.info.Types[x.X]; t != nil {
				if b, basic := types.Underlying(t).(*types.Basic); !basic || b.Kind == types.String || b.Kind == types.Bytes {
					ok = false // equals(), compare() or a concatenation
				}
			}
		}
		if e, isExpr := n.(ast.Expr); isExpr {
			own += leafPerNode
			switch e.(type) {
			case *ast.CallExpr, *ast.StructLit, *ast.TupleLit, *ast.ArrayLit, *ast.CollectionLit, *ast.IfExpr, *ast.MatchExpr, *ast.BlockExpr, *ast.IndexExpr:
				// An aggregate made by an expression: at -O0 it sits in
				// a temporary and is copied to where it goes, so it is
				// counted twice over.
				if t := g.info.Types[e]; t != nil {
					add(t, false)
					add(t, false)
				}
			}
		}
	})
	if !ok || own+deepest > g.leafLimit() {
		return 0, false
	}
	return own + deepest, true
}

// leafCall says whether a call may stand in an unchecked function, and
// the stack the callee needs: none for what is no call at run time (a
// conversion, wrapping arithmetic, a length), the callee's own need
// for a plain function that is itself unchecked.
func (g *Gen) leafCall(x *ast.CallExpr) (int, bool) {
	ci := g.info.Calls[x]
	if ci == nil {
		return 0, false
	}
	switch ci.Kind {
	case checker.CallIntOp, checker.CallCarry, checker.CallConversion, checker.CallEnumOp, checker.CallBitsOp:
		return 0, true
	case checker.CallBuiltin:
		return 0, ci.Builtin == "len"
	case checker.CallFunc, checker.CallMethod:
		if ci.Kind == checker.CallFunc && checker.CtOp(ci.Fn) != "" {
			return 0, true // a value barrier, open-coded (ctops.go)
		}
		if ci.Kind == checker.CallFunc && leafBuiltin(ci.Fn) {
			return leafBase, true
		}
		if ci.Fn == nil || ci.Dynamic || ci.Derefs > 0 || len(ci.Binds) > 0 || !plainFunc(ci.Fn) {
			return 0, false
		}
		return g.leafNeed(ci.Fn)
	}
	return 0, false
}

// leafBuiltin reports whether fn is a builtin a leaf may call: one that
// zeroes memory the caller hands it, through the runtime's dx_rt_wipe,
// which allocates nothing, parks nowhere, cannot panic and calls
// nothing of the program's.
func leafBuiltin(fn *types.Func) bool {
	if fn == nil || !fn.Builtin || fn.Recv != nil || fn.Pkg == nil || fn.Pkg.Path != "crypto/subtle" {
		return false
	}
	switch fn.Name() {
	case "wipe", "wipe_bytes":
		return true
	}
	return false
}

// leafSize bounds the bytes a value of type t takes in a frame, and
// says whether a function that holds one may go unchecked: numbers
// and aggregates of numbers. A parameter may also be a string or a
// slice, which are read where they lie.
func leafSize(t types.Type, param bool) (int, bool) {
	switch u := types.Underlying(t).(type) {
	case nil:
		return 0, false
	case *types.Basic:
		switch u.Kind {
		case types.String, types.Bytes:
			return 32, param
		case types.I128, types.U128:
			return 16, true
		case types.Invalid:
			return 0, false
		}
		return 8, true
	case *types.Ptr:
		return 8, true
	case *types.Slice:
		_, ok := leafSize(u.Elem, false)
		return 16, param && ok
	case *types.Array:
		n, ok := leafSize(u.Elem, false)
		if b, basic := types.Underlying(u.Elem).(*types.Basic); basic {
			switch b.Kind {
			case types.U8, types.I8, types.Bool:
				n = 1
			case types.U16, types.I16, types.F16, types.BF16:
				n = 2
			case types.U32, types.I32, types.F32, types.Rune:
				n = 4
			}
		}
		if u.Len > leafBudget {
			return 0, false
		}
		return int(u.Len)*n + 8, ok
	case *types.Tuple:
		total := 0
		for _, e := range u.Elems {
			n, ok := leafSize(e, false)
			if !ok {
				return 0, false
			}
			total += n
		}
		return total, true
	case *types.Struct:
		if n, named := t.(*types.Named); named && n.Method("drop") != nil {
			return 0, false
		}
		total := 0
		for _, f := range u.Fields {
			n, ok := leafSize(f.Type, false)
			if !ok {
				return 0, false
			}
			total += n
		}
		return total, true
	case *types.Enum:
		for _, v := range u.Variants {
			if len(v.Fields) > 0 {
				return 0, false
			}
		}
		return 8, true
	}
	return 0, false
}

// fnAttr reports whether fn is declared with the attribute @name.
func fnAttr(fn *types.Func, name string) bool {
	if fn == nil || fn.Decl == nil {
		return false
	}
	for _, a := range fn.Decl.Attrs {
		if a.Name == name {
			return true
		}
	}
	return false
}

// recursive reports whether fn can reach itself through calls the
// compiler resolves: such a function cannot be inlined into itself,
// and @inline on it asks for less.
func (g *Gen) recursive(fn *types.Func) bool {
	seen := map[*types.Func]bool{}
	var reaches func(f *types.Func) bool
	reaches = func(f *types.Func) bool {
		if f == nil || f.Decl == nil || f.Decl.Body == nil || seen[f] {
			return false
		}
		seen[f] = true
		found := false
		walkNodes(f.Decl.Body, func(n any) {
			if c, ok := n.(*ast.CallExpr); ok && !found {
				if ci := g.info.Calls[c]; ci != nil && ci.Fn != nil {
					if ci.Fn == fn || reaches(ci.Fn) {
						found = true
					}
				}
			}
		})
		return found
	}
	return reaches(fn)
}
