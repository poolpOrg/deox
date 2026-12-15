package cgen

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// The sanitizer of `deox test -effects` (docs/effects.md, step 5). The
// checker trusts what a builtin or a C function declares; this build
// checks it on the paths the tests run. Every function and builtin
// declared with an effect is emitted as a body, NAME_fx (or NAME_np for
// a @nopanic one, nopanic.go), behind an entry under its name that
// pushes the effects it declares and its name on the task's stack of
// effects (DX_FX_ENTER, deox.h), calls the body and pops them. The
// runtime, compiled with -DDX_EFFECTS, aborts with the innermost such
// function's name and the effect when it allocates or frees under
// @noalloc, parks under @noblock, panics under @nopanic, or moves a
// shared count, makes a foreign call or writes to a file under
// @realtime. Calls between @nopanic bodies go through the entries too,
// and under the LLVM backend an annotated function is emitted in C, so
// that every call of one is seen. @bound(n) is checked alike (SPEC
// §6.1): a loop under it counts its rounds (fxLoop), and a function
// under it is behind an entry that counts its own frames on the stack
// of effects (fxDepth); under the LLVM backend both are emitted in C.

// GenerateTestsEffects is GenerateTests for the sanitizer.
func GenerateTestsEffects(info *checker.Info) (string, error) {
	return generate(info, true, nil, true)
}

// GenerateLLVMTestsEffects is GenerateLLVMTests for the sanitizer.
func GenerateLLVMTestsEffects(info *checker.Info) (c string, ll string, err error) {
	return generateLLVM(info, true, nil, true)
}

// fxMask is the effects fn declares, which its entry pushes in a build
// for the sanitizer; 0 in any other build.
func (g *Gen) fxMask(fn *types.Func) checker.Effect {
	if !g.effects || fn == nil || fn.Decl == nil {
		return 0
	}
	return checker.DeclaredEffects(fn.Decl.Attrs)
}

// fxDepth is the n of fn's @bound(n), the depth its entry checks in a
// build for the sanitizer, and whether there is one.
func (g *Gen) fxDepth(fn *types.Func) (uint64, bool) {
	if !g.effects || fn == nil || fn.Decl == nil || fn.Decl.Body == nil {
		return 0, false
	}
	return checker.Bound(g.info, fn.Decl.Attrs)
}

// fxBounded reports whether fn is emitted behind an entry that checks
// its @bound(n) depth.
func (g *Gen) fxBounded(fn *types.Func) bool {
	_, ok := g.fxDepth(fn)
	return ok
}

// fxLoop starts a loop under @bound(n) in a build for the sanitizer:
// it declares the count of its rounds, and returns what each round
// runs first, or "" when there is nothing to count.
func (g *Gen) fxLoop(attrs []*ast.Attr, label string, at token.Pos) string {
	if !g.effects {
		return ""
	}
	n, ok := checker.Bound(g.info, attrs)
	if !ok {
		return ""
	}
	count := g.tmp("rounds")
	g.w("unsigned long long %s = 0;", count)
	what := "a loop"
	if label != "" {
		what = "loop " + label
	}
	if g.fn != nil && g.fn.inst != nil {
		what = fmt.Sprintf("%s of %s, line %d,", what, fxName(g.fn.inst.fn), at.Line)
	}
	return fmt.Sprintf("if (++%s > %dULL) dx_fx_bound(%s, %dULL);", count, n, cString(what), n)
}

// fxName is fn as the sanitizer names it: Type.method, or pkg.fn.
func fxName(fn *types.Func) string {
	if fn.Recv != nil {
		return fn.Recv.Obj.Name() + "." + fn.Name()
	}
	if fn.Pkg != nil && fn.Pkg.Name != "prelude" {
		return fn.Pkg.Name + "." + fn.Name()
	}
	return fn.Name()
}

// bodyHeader is the C header of the body behind an entry: the entry's,
// under NAME+suffix, static whatever the entry is.
func bodyHeader(header string, inst *fnInst, suffix string) string {
	h := strings.Replace(header, " "+inst.name+"(", " "+inst.name+suffix+"(", 1)
	if inst.external && suffix != "_sb" {
		// A scrubbed body is called directly from other units
		// (scrub.go), as the entry is.
		h = "static " + h
	}
	return h
}

// entryC writes the entry under inst's name of the body NAME+suffix:
// the check of the stack its chain needs when need is not 0, the push
// of its effects when mask is not 0 or it is under @bound(n), the
// check of its depth then, the call and the pop.
//
// With scrub, the entry also scrubs the stack the body used
// (scrub.go).
func (g *Gen) entryC(inst *fnInst, header, suffix string, need int, mask checker.Effect, scrub bool) string {
	var args []string
	if g.resultByPtr(inst) {
		// The caller's slot, passed on: no copy at the entry (#1624).
		args = append(args, "r_out")
	}
	if inst.sig.Recv != nil {
		args = append(args, "self")
	}
	for _, p := range inst.sig.Params {
		args = append(args, "p_"+sanitize(p.Name))
	}
	call := fmt.Sprintf("%s%s(%s)", inst.name, suffix, strings.Join(args, ", "))
	rt := g.resultCTypeOf(inst)
	var sb strings.Builder
	if scrub {
		header = g.scrubEntryHeader(inst, header)
	}
	fmt.Fprintf(&sb, "%s {\n", header)
	if g.fxPre != "" {
		// Before the frame: what the caller is accountable for.
		fmt.Fprintf(&sb, "\t%s\n", g.fxPre)
		g.fxPre = ""
	}
	if need > 0 {
		fmt.Fprintf(&sb, "\tDX_STACK_NEED(%d);\n", need)
	}
	depth, bounded := g.fxDepth(inst.fn)
	leave := ""
	if mask != 0 || bounded {
		fmt.Fprintf(&sb, "\tDX_FX_ENTER(%d, %s);\n", mask, cString(fxName(inst.fn)))
		leave = "\tDX_FX_LEAVE();\n"
	}
	if bounded {
		fmt.Fprintf(&sb, "\tdx_fx_depth(%s, %dULL);\n", cString(fxName(inst.fn)), depth)
	}
	switch {
	case scrub:
		if isNever(inst.sig.Result) {
			rt = ""
		}
		// A large aggregate that holds a secret, taken by value: the
		// entry's parameter lies in its caller's argument area, above
		// the frames the scrub zeroes, and is wiped once the body has
		// returned. Under the LLVM backend's C, which takes no parameter
		// by address, an @export's body is reached so, and its copy on
		// the callback stack stayed (#1793). An entry runs where code
		// that holds no secret calls in, once a call, not in a loop.
		for _, p := range inst.sig.Params {
			if p.Mode != ast.Mut && !g.byPtr(inst, p) && wipesPassedCopy(g.subst(p.Type)) {
				n := "p_" + sanitize(p.Name)
				leave += fmt.Sprintf("	dx_ct_wipe(&%s, sizeof %s);\n", n, n)
			}
		}
		scrubCall(&sb, inst.name+suffix, strings.Join(args, ", "), rt, leave)
	case isNever(inst.sig.Result):
		fmt.Fprintf(&sb, "\t%s;\n\t__builtin_unreachable();\n", call)
	case rt == "void":
		fmt.Fprintf(&sb, "\t%s;\n%s", call, leave)
	case leave == "":
		fmt.Fprintf(&sb, "\treturn %s;\n", call)
	default:
		fmt.Fprintf(&sb, "\t%s r_ = %s;\n%s\treturn r_;\n", rt, call, leave)
	}
	sb.WriteString("}\n\n")
	return sb.String()
}

// writeBuiltin writes a builtin's C function, behind an entry when the
// sanitizer is to see it.
func (g *Gen) writeBuiltin(inst *fnInst, body string) {
	header := g.signatureC(inst)
	body = g.builtinPtrParams(inst, body)
	mask := g.fxMask(inst.fn)
	if mask == 0 {
		fmt.Fprintf(&g.funcs, "%s {\n\t%s\n}\n\n", header, body)
		return
	}
	bh := bodyHeader(header, inst, "_fx")
	fmt.Fprintf(&g.protos, "%s;\n", bh)
	fmt.Fprintf(&g.funcs, "%s {\n\t%s\n}\n\n", bh, body)
	g.funcs.WriteString(g.entryC(inst, header, "_fx", 0, mask, false))
}

// builtinPtrParams lets a builtin's template, written for parameters
// passed by value, read those taken by address (byPtr, #1509 step 3)
// where they lie: each such name stands for what it points at within
// the body, a macro that does not expand inside its own expansion, so
// p_v is (*p_v) and &p_v the caller's temporary. Every token of that
// name in the body is rewritten, so a template never names a member, a
// label or a local self or p_<name>, the parameters' names.
func (g *Gen) builtinPtrParams(inst *fnInst, body string) string {
	if !g.builtinBody(inst) {
		return body
	}
	var names []string
	if inst.sig.Recv != nil && g.byPtr(inst, inst.sig.Recv) {
		names = append(names, "self")
	}
	for _, p := range inst.sig.Params {
		if g.byPtr(inst, p) {
			names = append(names, "p_"+sanitize(p.Name))
		}
	}
	if len(names) == 0 {
		return body
	}
	var pre, post strings.Builder
	for _, n := range names {
		fmt.Fprintf(&pre, "#define %s (*%s)\n\t", n, n)
		fmt.Fprintf(&post, "\n#undef %s", n)
	}
	return pre.String() + body + post.String()
}
