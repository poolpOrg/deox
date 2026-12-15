package cgen

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// The stack scrub (docs/secrets.md, step 11). A function that holds a
// secret is emitted as a body behind an entry, in both backends:
//
//   - the body, NAME_sb in C and @ll_NAME in IR, whose prologue lowers
//     the thread's mark, dx_scrub_low, to its stack pointer
//     (DX_SCRUB_MARK), unless the stack under it is bounded, small, and
//     covered by the slack under its caller's (scrubMarks);
//   - the entry, under the function's name, which sets the mark to its
//     own stack pointer, calls the body below a pad, and then zeroes the
//     stack from below its own frame down to under the deepest mark
//     (dx_scrub_leave, deox_core.h).
//
// A function that holds a secret calls the body of another directly,
// so that a chain of them is scrubbed once, where it is entered, and the
// bodies inline into each other as before; every other caller, a
// function value, an interface's table and a drop go through the entry.
// Wiping aggregates (step 4) still runs where their scopes end: the
// scrub reaches what that wipe does not, the scalars and vectors the
// compiler spilled, the registers a callee saved, and the temporaries
// of a frame.
//
// A function holds a secret when the type of its receiver, a parameter,
// its result, a local or any expression in its body holds one
// (types.StoresSecret, enum payloads included), with the instance's
// type arguments in place; and when it reads a field marked @secret,
// through a handle or a sync.Frozen's get(), whatever the field's type.

// scrubs reports whether inst is emitted as a body behind a scrubbing
// entry.
func (g *Gen) scrubs(inst *fnInst) bool {
	if inst == nil || inst.fn == nil || g.repl != nil {
		return false
	}
	fn := inst.fn
	if fn.Builtin || fn.Extern != "" || fn.Decl == nil || fn.Decl.Body == nil {
		return false
	}
	if g.scrubSet == nil {
		g.scrubSet = map[string]bool{}
	}
	key := g.instKey(fn, inst.binds)
	if s, ok := g.scrubSet[key]; ok {
		return s
	}
	holds := func(t types.Type) bool {
		if t == nil {
			return false
		}
		if len(inst.binds) > 0 {
			t = types.Subst(t, inst.binds)
		}
		return types.StoresSecret(t)
	}
	sig := inst.sig
	found := sig.Recv != nil && holds(sig.Recv.Type) || holds(sig.Result)
	for _, p := range sig.Params {
		found = found || holds(p.Type)
	}
	found = found || g.bodyHolds(fn.Decl.Body, holds)
	g.scrubSet[key] = found
	return found
}

// bodyHolds reports whether a local, a pattern's binding or any
// expression in body has a type that holds says holds a secret.
func (g *Gen) bodyHolds(body any, holds func(types.Type) bool) bool {
	found := false
	walkNodes(body, func(n any) {
		if found {
			return
		}
		switch x := n.(type) {
		case *ast.BindPat:
			if v := g.info.Defs[x]; v != nil && holds(v.Type) {
				found = true
			}
		case *ast.LetStmt:
			if v := g.info.Defs[x]; v != nil && holds(v.Type) {
				found = true
			}
		case ast.Expr:
			if holds(g.info.Types[x]) {
				found = true
			}
			if sel, ok := x.(*ast.SelectorExpr); ok {
				// A @secret field read, through a Frozen's get() or a
				// handle, holds what it reads whatever its type: a key
				// schedule in public lanes, which a kernel's frame
				// spills (#1520; #608 step 12, part 9).
				if si := g.info.Selections[sel]; si != nil && si.Kind == checker.SelField && si.Field != nil && si.Field.Secret {
					found = true
				}
			}
		}
	})
	return found
}

// closureScrubs reports whether a closure is emitted as a body behind a
// scrubbing entry (#1699), as a function is (scrubs): it holds a secret
// in what it captures, a parameter, its result, a local or an
// expression of its body. Without one, a closure that returned to code
// that holds no secret, a callback through a function value, a sort's
// comparator or a task's body, left what it spilled where no scrub ran;
// called from a function that holds one, it was under that caller's.
func (g *Gen) closureScrubs(lit *ast.FuncLit, sig *types.Signature, captured []types.Type) bool {
	if g.repl != nil {
		return false
	}
	binds := g.currentBinds()
	holds := func(t types.Type) bool {
		if t == nil {
			return false
		}
		if len(binds) > 0 {
			t = types.Subst(t, binds)
		}
		return types.StoresSecret(t)
	}
	if holds(sig.Result) {
		return true
	}
	for _, p := range sig.Params {
		if holds(p.Type) {
			return true
		}
	}
	for _, t := range captured {
		if holds(t) {
			return true
		}
	}
	if lit.Body != nil {
		return g.bodyHolds(lit.Body, holds)
	}
	return lit.Expr != nil && g.bodyHolds(lit.Expr, holds)
}

// closureEntry writes the scrubbing entry of a closure's C function,
// name, whose body is name_sb (closureScrubs): what a closure value
// points at, as a function's entry is what a function value calls.
func closureEntry(sb *strings.Builder, header, name string, args []string, result, after string) {
	fmt.Fprintf(sb, "__attribute__((noinline)) %s {\n", header)
	if result == "void" && after != "" {
		after += "\treturn;\n"
	}
	heldScrubCall(sb, name+"_sb", strings.Join(args, ", "), result, after)
	sb.WriteString("}\n\n")
}

// heldScrubCall is a closure entry's scrubCall, after a test of whether
// an entry is already active on this stack (DX_SCRUB_HELD): if one is,
// the body, which marks, is called without a scrub of its own, as the
// outer entry's reaches its frames (#1699). A closure called from a
// function that holds a secret, or under one, a sort's comparator in a
// cipher's method, so pays a load and a comparison, not a scrub. The
// body is called through DX_SCRUB_CALL there too, so that it is not
// inlined into the entry, whose frame the scrub does not reach.
func heldScrubCall(sb *strings.Builder, fnName, args, result, after string) {
	call := fmt.Sprintf("DX_SCRUB_CALL(%s)(%s)", fnName, args)
	sb.WriteString("\tif (DX_SCRUB_HELD()) {\n")
	switch result {
	case "":
		fmt.Fprintf(sb, "\t%s;\n\t__builtin_unreachable();\n", call)
	case "void":
		fmt.Fprintf(sb, "\t%s;\n%s", call, after)
		if after == "" {
			sb.WriteString("\treturn;\n")
		}
	default:
		fmt.Fprintf(sb, "\t%s r_ = %s;\n%s\treturn r_;\n", result, call, after)
	}
	sb.WriteString("\t}\n")
	scrubCall(sb, fnName, args, result, after)
}

// scrubLeaf is the most stack, by scrubLean's estimate, that a body
// and every call under it may use for the body to go without a mark:
// the slack the scrub keeps under the deepest mark (DX_SCRUB_SLACK,
// 1024 bytes) covers it, with the red zone under that. A field
// multiplication inlines a dozen helpers, and a mark in each, a load and
// a store of a thread-local that the C compiler does not merge, costs a
// quarter of the time of curve25519. TestScrubLeanFrames compiles the
// bodies this leaves unmarked and holds their real chains of frames,
// with the red zone, within the slack: twice over at -O2, once at -O0,
// whose frames run past the estimate.
const scrubLeaf = 512

// scrubMarks reports whether inst's body marks the stack it reaches:
// it holds secrets, and it is not an unchecked leaf (leaf.go) or a
// function a @nopanic one reaches (nopanic.go) whose stack, with every
// call under it, scrubLean puts within scrubLeaf bytes.
func (g *Gen) scrubMarks(inst *fnInst) bool {
	if !g.scrubs(inst) {
		return false
	}
	if g.uncheckedLeaf(inst) || g.noPanicFn(inst.fn) {
		if n, ok := g.scrubLean(inst.fn, inst.binds); ok && n <= scrubLeaf {
			if scrubLeanSink != nil {
				scrubLeanSink(inst.name, n, g.scrubLeanGraph)
			}
			return false
		}
	}
	return true
}

// scrubLeanSink, when set by a test (TestScrubLeanFrames), is told each
// body that holds a secret and goes without a mark: its C name, what
// scrubLean puts in its frame and the deepest chain under it, and the
// graph of the calls scrubLean walked, to be asked once the program is
// generated.
var scrubLeanSink func(name string, total int, graph func() map[string][]string)

type scrubLeanInfo struct {
	n        int
	calls    []string // the callees' instKeys, for scrubLeanGraph
	ok       bool
	visiting bool
}

// scrubLeanGraph maps the C name of every function scrubLean walked,
// a secret's or not, to the C names of those it calls, for
// TestScrubLeanFrames; a callee never emitted is left out.
func (g *Gen) scrubLeanGraph() map[string][]string {
	graph := map[string][]string{}
	for key, li := range g.scrubLeans {
		inst, ok := g.fnInsts[key]
		if !ok {
			continue
		}
		for _, k := range li.calls {
			if ci, ok := g.fnInsts[k]; ok {
				graph[inst.name] = append(graph[inst.name], ci.name)
			}
		}
	}
	return graph
}

// scrubLean estimates the stack an instance and the deepest chain of
// calls under it use, for scrubMarks alone, and says whether the chain
// is known: every parameter, the result and every local once, and 8
// bytes for each expression, which is what a frame at -O2 holds of a
// function that is arithmetic on numbers, where leaf.go's bound is a
// bound at -O0. A call of a function value, of an interface's method or
// of itself has no estimate; a builtin's is none, as it is in leaf.go.
func (g *Gen) scrubLean(fn *types.Func, binds map[*types.TypeParam]types.Type) (int, bool) {
	if fn == nil || fn.Builtin || fn.Extern != "" || fn.Decl == nil || fn.Decl.Body == nil {
		return 0, false
	}
	if g.scrubLeans == nil {
		g.scrubLeans = map[string]*scrubLeanInfo{}
	}
	key := g.instKey(fn, binds)
	if li, ok := g.scrubLeans[key]; ok {
		if li.visiting {
			return 0, false
		}
		return li.n, li.ok
	}
	li := &scrubLeanInfo{visiting: true}
	g.scrubLeans[key] = li
	size := func(t types.Type) int {
		if len(binds) > 0 {
			t = types.Subst(t, binds)
		}
		return boundSize(t)
	}
	own, deepest, ok := 0, 0, true
	if fn.Sig.Recv != nil {
		own += size(fn.Sig.Recv.Type)
	}
	for _, p := range fn.Sig.Params {
		own += size(p.Type)
	}
	if fn.Sig.Result != nil {
		own += size(fn.Sig.Result)
	}
	walkNodes(fn.Decl.Body, func(n any) {
		switch x := n.(type) {
		case *ast.BindPat:
			if v := g.info.Defs[x]; v != nil {
				own += size(v.Type)
			}
		case *ast.LetStmt:
			if v := g.info.Defs[x]; v != nil {
				own += size(v.Type)
			}
		case *ast.CallExpr:
			ci := g.info.Calls[x]
			if ci == nil || (ci.Kind != checker.CallFunc && ci.Kind != checker.CallMethod) || ci.Fn == nil {
				break
			}
			if ci.Fn.Builtin || checker.CtOp(ci.Fn) != "" {
				break
			}
			if ci.Dynamic {
				ok = false
				break
			}
			sub := map[*types.TypeParam]types.Type{}
			for tp, t := range ci.Binds {
				sub[tp] = types.Subst(t, binds)
			}
			li.calls = append(li.calls, g.instKey(ci.Fn, sub))
			n, known := g.scrubLean(ci.Fn, sub)
			ok = ok && known
			deepest = max(deepest, n)
		}
		if _, isExpr := n.(ast.Expr); isExpr {
			own += 8
		}
	})
	li.n, li.ok, li.visiting = own+deepest, ok, false
	return li.n, li.ok
}

// scrubBody reports whether the function being emitted calls inst's
// NAME_sb, which does not scrub, directly: both hold secrets. NAME_sb is
// the body; or, for a function behind another entry as well (a @nopanic
// chain's or the sanitizer's), that entry, which calls the body under
// its own suffix; or, for a function the LLVM backend made IR, its C
// thunk without the scrub.
func (g *Gen) scrubBody(inst *fnInst) bool {
	return g.fn != nil && g.fn.scrub && g.scrubs(inst)
}

// scrubProto declares, in a unit that calls it, the NAME_sb of a
// function of another package's unit (separate compilation), which
// that unit defines with external linkage, as it does the entry.
func (g *Gen) scrubProto(inst *fnInst) {
	if inst.external && inst.fn.Pkg != g.pkg && g.scrubs(inst) {
		g.protos.WriteString(bodyHeader(g.signatureC(inst), &fnInst{name: inst.name, external: false}, "_sb") + ";\n")
	}
}

// scrubCall is the entry's call of the body, call, as entryC writes it
// when the entry scrubs: below the pad, through a pointer the compiler
// cannot follow, then the scrub. result is the C type of the result,
// "void", or "" for a function that does not come back.
//
// after is what runs once the scrub is done, before the return.
func scrubCall(sb *strings.Builder, fnName, args, result, after string) {
	sb.WriteString("\tDX_SCRUB_ENTER();\n")
	call := fmt.Sprintf("DX_SCRUB_CALL(%s)(%s)", fnName, args)
	switch result {
	case "":
		fmt.Fprintf(sb, "\t{ DX_SCRUB_BELOW(); %s; }\n\t__builtin_unreachable();\n", call)
	case "void":
		fmt.Fprintf(sb, "\t{ DX_SCRUB_BELOW(); %s; }\n\tDX_SCRUB_LEAVE();\n%s", call, after)
	default:
		fmt.Fprintf(sb, "\t%s r_;\n\t{ DX_SCRUB_BELOW(); r_ = %s; }\n\tDX_SCRUB_LEAVE();\n%s\treturn r_;\n", result, call, after)
	}
}

// scrubEntryHeader is the header of a scrubbing entry: the function's,
// without @inline's attribute, since the entry holds an array of a size
// the compiler cannot see, which gcc will not inline.
func (g *Gen) scrubEntryHeader(inst *fnInst, header string) string {
	if a := g.inlineAttrC(inst); a != "" && strings.HasPrefix(a, "inline") {
		return strings.Replace(header, a, "", 1)
	}
	return header
}

// scrubMark is DX_SCRUB_MARK in IR, at the top of a body's first block:
// the thread's mark lowered to the stack pointer, which is below the
// frame by then.
func (l *llGen) scrubMark() {
	tls := "thread_local "
	if l.g.info.Target.FreeRuntime() {
		tls = ""
	}
	// The runtime's mark is a uintptr_t (deox.c, deox_free.c): an
	// address wide, 32 bits on riscv32, arm and wasm32. Written as 64
	// bits there, its upper half went over the word after it, which on
	// the freestanding runtime is dx_pads, the panic's chain of cleanups
	// (#1629).
	ip := l.intptr()
	l.declare("dx_scrub_low", "@dx_scrub_low = external hidden "+tls+"global "+ip)
	l.declare("llvm.stacksave", "declare ptr @llvm.stacksave.p0()")
	l.declare("llvm.umin."+ip, fmt.Sprintf("declare %s @llvm.umin.%s(%s, %s)", ip, ip, ip, ip))
	sp, spi, low, m := l.tmp(), l.tmp(), l.tmp(), l.tmp()
	l.emit("%s = call ptr @llvm.stacksave.p0()", sp)
	l.emit("%s = ptrtoint ptr %s to %s", spi, sp, ip)
	l.emit("%s = load %s, ptr @dx_scrub_low", low, ip)
	// The lower of two addresses, which are public: the select it
	// compiles to is no leak (TestSecretNoBranch takes it out).
	l.emit("%s = call %s @llvm.umin.%s(%s %s, %s %s)", m, ip, ip, ip, spi, ip, low)
	l.emit("store %s %s, ptr @dx_scrub_low", ip, m)
}

// scrubEntry reports whether an IR call of inst goes through its C
// entry, which scrubs, rather than to its body: inst holds secrets and
// the function being emitted does not.
func (l *llGen) scrubEntry(inst *fnInst) bool {
	return inst != nil && l.g.scrubs(inst) && (l.fn == nil || !l.fn.scrub)
}
