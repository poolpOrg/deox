package checker

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Functions compiled for instructions the CPU may lack (docs/hwcrypto.md).
// @cpu("aes", ...) before a function of a file built for one architecture
// compiles it with those features. Inside, it calls the intrinsics of
// std/internal/cpu that need them, which are @cpu builtins, and other
// @cpu functions whose features it has, with no test. A call from a
// function that lacks one of the callee's features tests the runtime's
// word first, and panics if the CPU lacks it, unless the call is under
// `if cpu.X()` for each feature it lacks (Info.CpuTests).

// CpuFeatures are the names @cpu knows, in the order of the runtime's
// bits (DX_CPU_ in deox_core.h): bit i is CpuFeatures[i].
var CpuFeatures = []string{"aes", "clmul", "sha1", "sha2", "sha512", "sha3", "vaes", "vclmul", "avx512", "avx2", "bmi2", "adx"}

// cpuArchFeatures are the features each architecture has instructions
// for. amd64 has no SHA-3 instructions.
var cpuArchFeatures = map[string][]string{
	"amd64": {"aes", "clmul", "sha1", "sha2", "sha512", "vaes", "vclmul", "avx512", "avx2", "bmi2", "adx"},
	"arm64": {"aes", "clmul", "sha1", "sha2", "sha512", "sha3"},
}

// cpuBit is the runtime's bit of a feature, 0 for a name that is none.
func cpuBit(name string) uint64 {
	for i, n := range CpuFeatures {
		if n == name {
			return 1 << i
		}
	}
	return 0
}

// CpuNames are the features of a mask of the runtime's bits, in order.
func CpuNames(mask uint64) []string {
	var out []string
	for i, n := range CpuFeatures {
		if mask&(1<<i) != 0 {
			out = append(out, n)
		}
	}
	return out
}

// cpuQueries are std/internal/cpu's questions, by the bit they ask of.
func cpuQuery(fn *types.Func) uint64 {
	if fn == nil || !fn.Builtin || fn.Pkg == nil || fn.Pkg.Path != "internal/cpu" || fn.Sig == nil || len(fn.Sig.Params) != 0 {
		return 0
	}
	return cpuBit(fn.Name())
}

// cpuImmediate is an intrinsic's operand that is encoded in the
// instruction: a literal, one of the values ok accepts.
type cpuImmediate struct {
	arg    int
	ok     func(int64) bool
	values string
}

func cpuRange(lo, hi int64) func(int64) bool {
	return func(v int64) bool { return v >= lo && v <= hi }
}

// cpuImmediates are the intrinsics that take one, by name.
var cpuImmediates = map[string]cpuImmediate{
	"clmul64":         {2, func(v int64) bool { return v == 0x00 || v == 0x01 || v == 0x10 || v == 0x11 }, "0x00, 0x01, 0x10 or 0x11"},
	"aeskeygenassist": {1, cpuRange(0, 255), "from 0 to 255"},
	"sha1rnds4":       {2, cpuRange(0, 3), "0, 1, 2 or 3"},
	"xar":             {2, cpuRange(0, 63), "from 0 to 63"},
}

// fileOneArch is the architecture the file f builds for, when it builds
// for one alone: by its name's suffix, or by @build conditions that no
// other architecture meets, with the same -with names.
func fileOneArch(f *ast.File, t target.Target, with []string) string {
	t = t.Resolve()
	base := strings.TrimSuffix(strings.TrimSuffix(fileBase(f.Name), ".dx"), "_test")
	parts := strings.Split(base, "_")
	if last := parts[len(parts)-1]; len(parts) > 1 && target.KnownArch(last) {
		return last
	}
	var conds []ast.Expr
	for _, a := range f.Attrs {
		if a.Name == "build" && len(a.Args) == 1 {
			conds = append(conds, a.Args[0])
		}
	}
	if len(conds) == 0 {
		return ""
	}
	for _, arch := range target.ArchNames() {
		if arch == t.Arch {
			continue
		}
		other := t
		other.Arch = arch
		all := true
		for _, e := range conds {
			ok, err := EvalBuild(other, with, e)
			all = all && ok && err == nil
		}
		if all {
			return ""
		}
	}
	return t.Arch
}

func fileBase(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		return name[i+1:]
	}
	return name
}

// checkCpuAttr reads d's @cpu, records its features and refuses what
// would let a call reach the function without its test.
func (c *Checker) checkCpuAttr(f *ast.File, d *ast.FuncDecl, fo *types.Func) {
	var a *ast.Attr
	for _, x := range d.Attrs {
		if x.Name == "cpu" {
			a = x
		}
	}
	if a == nil {
		return
	}
	arch := c.cfg.Target.Resolve().Arch
	if len(a.Args) == 0 {
		c.errorf(a.At, "@cpu names the features %s is compiled with, as strings: @cpu(\"aes\", \"clmul\")", d.Name)
		return
	}
	var mask uint64
	ok := true
	have := cpuArchFeatures[arch]
	for _, x := range a.Args {
		lit, isLit := x.(*ast.BasicLit)
		if !isLit || lit.Kind != token.STRING {
			c.errorf(x.Pos(), "@cpu names features as string literals: @cpu(\"aes\", \"clmul\")")
			ok = false
			continue
		}
		c.info.Types[lit] = types.Typ[types.String] // for hover
		name := strings.Trim(lit.Lit, `"`)
		bit := cpuBit(name)
		switch {
		case bit == 0 && len(have) == 0:
			c.errorf(x.Pos(), "%q is not a feature @cpu knows, and %s has none of them", name, arch)
			ok = false
		case bit == 0:
			c.errorf(x.Pos(), "%q is not a feature @cpu knows; the features on %s are %s", name, arch, strings.Join(have, ", "))
			ok = false
		case !contains(have, name) && len(have) == 0:
			c.errorf(x.Pos(), "%s is not a feature of %s, which has none of @cpu's features: give %s a file of its own for an architecture that has them", name, arch, d.Name)
			ok = false
		case !contains(have, name):
			c.errorf(x.Pos(), "%s is not a feature of %s; on %s the features are %s", name, arch, arch, strings.Join(have, ", "))
			ok = false
		case mask&bit != 0:
			c.errorf(x.Pos(), "%s is named twice; remove one", name)
			ok = false
		}
		mask |= bit
	}
	if fileOneArch(f, c.cfg.Target, c.cfg.With) == "" {
		file := strings.TrimSuffix(fileBase(f.Name), ".dx")
		c.errorf(a.At, "@cpu(%s) is for one architecture, and %s.dx builds for every one: move %s to %s_amd64.dx or %s_arm64.dx, or add @build(arch == %q)", cpuArgs(a), file, d.Name, file, file, arch)
		ok = false
	}
	for _, x := range d.Attrs {
		switch x.Name {
		case "test", "bench", "fuzz", "ct_test", "export":
			c.errorf(x.At, "@%s and @cpu: a @%s function is called through a pointer, which would not test the CPU; call a @cpu function from it", x.Name, x.Name)
			ok = false
		}
	}
	switch {
	case d.Receiver != nil:
		c.errorf(a.At, "@cpu is for a function, and %s is a method, which an interface may call without testing the CPU; make it a function that takes the receiver", d.Name)
		ok = false
	case d.Extern != "":
		c.errorf(a.At, "@cpu is for a function with a body, and %s is a C function", d.Name)
		ok = false
	case d.Name == "main" && d.Owner == nil:
		c.errorf(a.At, "main cannot be @cpu: nothing tests the CPU before it; give the kernel a function of its own and call it from main")
		ok = false
	}
	if ok {
		c.info.CpuFeatures[fo] = mask
	}
}

// cpuArgs is the arguments of a @cpu attribute as written.
func cpuArgs(a *ast.Attr) string {
	var out []string
	for _, x := range a.Args {
		if lit, ok := x.(*ast.BasicLit); ok {
			out = append(out, lit.Lit)
		}
	}
	return strings.Join(out, ", ")
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// cpuOwn is the features the function being checked is compiled with:
// its @cpu's. A closure is a function of its own, compiled without them.
func (c *Checker) cpuOwn() uint64 {
	if c.fn == nil || c.fn.outer != nil || c.fn.fn == nil {
		return 0
	}
	return c.info.CpuFeatures[c.fn.fn]
}

// cpuWhere names the function being checked for a message.
func (c *Checker) cpuWhere() (string, bool) {
	switch {
	case c.fn == nil:
		return "", false
	case c.fn.outer != nil:
		return "", true
	case c.fn.fn == nil:
		return "", false
	}
	return c.fn.fn.Name(), false
}

// checkCpuCall checks a call of a @cpu function: an intrinsic needs its
// features in its caller, any other gets a test of those its caller
// lacks and has not proven.
func (c *Checker) checkCpuCall(e *ast.CallExpr) {
	ci := c.info.Calls[e]
	if ci == nil || ci.Fn == nil || (ci.Kind != CallFunc && ci.Kind != CallMethod) {
		return
	}
	need := c.info.CpuFeatures[ci.Fn]
	if need == 0 {
		return
	}
	own := c.cpuOwn()
	// A @cpu function that is @inline becomes part of each caller, which
	// must be compiled with its features as for an intrinsic: there is
	// no call to test the CPU before.
	inline := !ci.Fn.Builtin && ci.Fn.Decl != nil && hasAttr(ci.Fn.Decl.Attrs, "inline")
	if inline {
		if missing := need &^ own; missing != 0 {
			var quoted []string
			for _, n := range CpuNames(missing) {
				quoted = append(quoted, fmt.Sprintf("%q", n))
			}
			name, closure := c.cpuWhere()
			switch {
			case closure:
				c.errorf(e.At, "%s is @inline and @cpu(%s), and a closure is compiled without its function's features: call %s in a @cpu function, and call that", ci.Fn.Name(), strings.Join(quoted, ", "), ci.Fn.Name())
			case name == "":
				c.errorf(e.At, "%s is @inline and @cpu(%s), and is called outside a function: call it in a @cpu function", ci.Fn.Name(), strings.Join(quoted, ", "))
			case own != 0:
				c.errorf(e.At, "%s is @inline and @cpu(%s): it becomes part of %s, which is not compiled with it; add %s to its @cpu, or remove @inline", ci.Fn.Name(), strings.Join(quoted, ", "), name, strings.Join(quoted, ", "))
			default:
				c.errorf(e.At, "%s is @inline and @cpu(%s): it becomes part of %s, which is not compiled with it; add @cpu(%s) before fn %s, or remove @inline", ci.Fn.Name(), strings.Join(quoted, ", "), name, strings.Join(quoted, ", "), name)
			}
		}
		return
	}
	if ci.Fn.Builtin {
		if missing := need &^ own; missing != 0 {
			names := CpuNames(missing)
			what := fmt.Sprintf("the %s feature", strings.Join(names, " and "))
			if len(names) > 1 {
				what += "s"
			}
			quoted := make([]string, len(names))
			for i, n := range names {
				quoted[i] = fmt.Sprintf("%q", n)
			}
			name, closure := c.cpuWhere()
			switch {
			case closure:
				c.errorf(e.At, "cpu.%s needs %s, and a closure is compiled without its function's: call cpu.%s in a @cpu function, and call that", ci.Fn.Name(), what, ci.Fn.Name())
			case name == "":
				c.errorf(e.At, "cpu.%s needs %s, and is called outside a function: call it in a @cpu function", ci.Fn.Name(), what)
			case own != 0:
				c.errorf(e.At, "cpu.%s needs %s, and %s is not compiled with it: add %s to its @cpu", ci.Fn.Name(), what, name, strings.Join(quoted, ", "))
			default:
				c.errorf(e.At, "cpu.%s needs %s, and %s is not compiled with it: add @cpu(%s) before fn %s", ci.Fn.Name(), what, name, strings.Join(quoted, ", "), name)
			}
		}
		if imm, ok := cpuImmediates[ci.Fn.Name()]; ok && imm.arg < len(ci.Args) {
			x := ci.Args[imm.arg]
			lit, isLit := unparenExpr(x).(*ast.BasicLit)
			v, good := int64(0), false
			if isLit && lit.Kind == token.INT {
				v, good = intConst(lit.Lit)
			}
			if !good || !imm.ok(v) {
				c.errorf(x.Pos(), "the %s argument of cpu.%s is a literal, %s: it is encoded in the instruction", ordinal(imm.arg+1), ci.Fn.Name(), imm.values)
			}
		}
		return
	}
	have := own
	if c.fn != nil {
		have |= c.fn.cpuProven
	}
	if missing := need &^ have; missing != 0 {
		c.info.CpuTests[e] = missing
	}
}

// ordinal is the word for the nth argument.
func ordinal(n int) string {
	if n >= 1 && n <= 5 {
		return []string{"first", "second", "third", "fourth", "fifth"}[n-1]
	}
	return fmt.Sprintf("%dth", n)
}

// cpuProves is what a condition proves of the CPU when it holds: the
// features of each cpu.X() it is, or a conjunct of.
func (c *Checker) cpuProves(e ast.Expr) uint64 {
	switch x := unparenExpr(e).(type) {
	case *ast.BinaryExpr:
		if x.Op == token.LAND {
			return c.cpuProves(x.X) | c.cpuProves(x.Y)
		}
	case *ast.CallExpr:
		if ci := c.info.Calls[x]; ci != nil && len(x.Args) == 0 {
			return cpuQuery(ci.Fn)
		}
	}
	return 0
}

// cpuValue refuses a @cpu function as a value: a call through it would
// not test the CPU.
func (c *Checker) cpuValue(fn *types.Func, pos token.Pos) bool {
	need := c.info.CpuFeatures[fn]
	if need == 0 {
		return false
	}
	var quoted []string
	for _, n := range CpuNames(need) {
		quoted = append(quoted, fmt.Sprintf("%q", n))
	}
	c.errorf(pos, "%s is @cpu(%s) and cannot be a value: a call by name tests the CPU, a pointer would not; wrap it in a function that calls it", fn.Name(), strings.Join(quoted, ", "))
	return true
}
