package cgen

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/checker"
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
// that every call of one is seen.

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
	if inst.external {
		h = "static " + h
	}
	return h
}

// entryC writes the entry under inst's name of the body NAME+suffix:
// the check of the stack its chain needs when need is not 0, the push
// of its effects when mask is not 0, the call and the pop.
func (g *Gen) entryC(inst *fnInst, header, suffix string, need int, mask checker.Effect) string {
	var args []string
	if inst.sig.Recv != nil {
		args = append(args, "self")
	}
	for _, p := range inst.sig.Params {
		args = append(args, "p_"+sanitize(p.Name))
	}
	call := fmt.Sprintf("%s%s(%s)", inst.name, suffix, strings.Join(args, ", "))
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s {\n", header)
	if need > 0 {
		fmt.Fprintf(&sb, "\tDX_STACK_NEED(%d);\n", need)
	}
	if mask != 0 {
		fmt.Fprintf(&sb, "\tDX_FX_ENTER(%d, %s);\n", mask, cString(fxName(inst.fn)))
	}
	leave := ""
	if mask != 0 {
		leave = "\tDX_FX_LEAVE();\n"
	}
	switch {
	case isNever(inst.sig.Result):
		fmt.Fprintf(&sb, "\t%s;\n\t__builtin_unreachable();\n", call)
	case g.resultCType(inst.sig) == "void":
		fmt.Fprintf(&sb, "\t%s;\n%s", call, leave)
	case mask == 0:
		fmt.Fprintf(&sb, "\treturn %s;\n", call)
	default:
		fmt.Fprintf(&sb, "\t%s r_ = %s;\n%s\treturn r_;\n", g.resultCType(inst.sig), call, leave)
	}
	sb.WriteString("}\n\n")
	return sb.String()
}

// writeBuiltin writes a builtin's C function, behind an entry when the
// sanitizer is to see it.
func (g *Gen) writeBuiltin(inst *fnInst, body string) {
	header := g.signatureC(inst)
	mask := g.fxMask(inst.fn)
	if mask == 0 {
		fmt.Fprintf(&g.funcs, "%s {\n\t%s\n}\n\n", header, body)
		return
	}
	bh := bodyHeader(header, inst, "_fx")
	fmt.Fprintf(&g.protos, "%s;\n", bh)
	fmt.Fprintf(&g.funcs, "%s {\n\t%s\n}\n\n", bh, body)
	g.funcs.WriteString(g.entryC(inst, header, "_fx", 0, mask))
}
