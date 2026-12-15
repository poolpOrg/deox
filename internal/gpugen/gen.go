// Package gpugen writes the SPIR-V module of a kernel (docs/gpu.md):
// a GLCompute entry point of 64 invocations a workgroup, each running
// the kernel's body for the index it is given, from the checked tree as
// internal/cgen writes C. The checks of SPEC §2.6 are kept: one that
// fails writes its site and the invocation's index to the status
// buffer, the first to fail by an atomic compare-and-swap, and the
// invocation returns; std/gpu reads the status when the dispatch ends
// and panics on the host.
//
// The interface: binding 0 of set 0 is the status, four u32s (a flag,
// the site, the index's low and high words); binding 1 the arguments,
// the number of invocations as a u64 and the kernel's other scalar
// parameters after it, each at its natural alignment; binding 2 and on
// the buffers, in the order of the kernel's parameters.
//
// What is written so far is step 4's: integers of 32 and 64 bits and
// bools, buffers of those integers, control flow, and calls of
// functions of scalars. Anything else is an error that says which step
// brings it, and the dispatch is refused with it.
package gpugen

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// LocalSize is the number of invocations of a workgroup.
const LocalSize = 64

// Module is a kernel's SPIR-V and what the host needs to dispatch it.
type Module struct {
	Words []uint32
	// Sites are the messages of the checks, by site number less one:
	// what failed and where, to which the host adds the invocation.
	Sites []string
	// Args lays out the argument buffer: the kernel's scalar
	// parameters after the index, at their offsets; ArgsSize is its
	// size, a multiple of 8.
	Args     []Arg
	ArgsSize int
	// Buffers are the kernel's slice parameters, by index, in binding
	// order from 2.
	Buffers []int
	// Floats says the kernel computes on floats, which a device runs
	// only when the program accepts that it may flush subnormal ones
	// to zero (gpu.open_flushing); Float64, on f64s, which a device
	// runs only when it has shaderFloat64.
	Floats, Float64 bool
}

// Arg is a scalar parameter in the argument buffer: Param indexes the
// kernel's parameters, a bool is a u32 of 0 or 1.
type Arg struct {
	Param  int
	Offset int
	Size   int
	Bool   bool
}

// unsupported is an error of what this generator does not write yet.
type unsupported struct{ why string }

func (u *unsupported) Error() string { return u.why }

func refuse(format string, args ...any) {
	panic(&unsupported{fmt.Sprintf(format, args...)})
}

// Generate writes the module of the kernel fn, or says why it cannot
// be written yet.
func Generate(info *checker.Info, fn *types.Func) (mod *Module, err error) {
	// A device's memory is outside the secret model: the checker refuses
	// a kernel a parameter that holds a secret (#1636), and a hole in it
	// fails the build here rather than putting a secret on a device.
	if fn.Sig != nil {
		for _, p := range fn.Sig.Params {
			if checker.KernelParamSecret(p.Type) {
				return nil, fmt.Errorf("internal: the kernel %s's parameter %s, a %s, holds a secret, which the checker refuses a kernel (#1636)", fn.Name(), p.Name, p.Type)
			}
		}
	}
	g := &gen{info: info, m: newModule(), kernel: fn, out: &Module{}, files: map[*types.Func]string{},
		funcs: map[*types.Func]uint32{}, bufs: map[*types.Var]*buffer{}, args: map[*types.Var]int{}}
	for _, ds := range info.Decls {
		for _, d := range ds {
			if d.Func != nil {
				g.files[d.Func] = d.File
			}
		}
	}
	defer func() {
		if r := recover(); r != nil {
			u, ok := r.(*unsupported)
			if !ok {
				panic(r)
			}
			mod, err = nil, u
		}
	}()
	g.module()
	g.out.Words = g.m.words()
	return g.out, nil
}

type gen struct {
	info   *checker.Info
	m      *module
	kernel *types.Func
	out    *Module
	files  map[*types.Func]string

	u32, u64, boolT uint32
	f32, f64        uint32     // declared when a kernel uses them
	glsl            uint32     // GLSL.std.450, imported for fast_sqrt, fast_exp and fast_log
	want            types.Type // what exprAs wants of the expression expr emits next
	status          uint32     // the status buffer's variable
	argsVar         uint32
	args            map[*types.Var]int // a scalar parameter's member of the argument buffer
	argTypes        map[*types.Var]types.Type
	argOrder        []*types.Var
	bufs            map[*types.Var]*buffer
	trapped, inv    uint32 // Private: a check failed; the invocation's index
	gid             uint32

	funcs   map[*types.Func]uint32
	pending []*types.Func
	fn      *fnState
	group   int // the kernel's `@kernel(workgroup: N)`, 0 for none
}

// buffer is a slice parameter's storage buffer, or a shared
// parameter's workgroup memory, of n elements.
type buffer struct {
	v      uint32 // the variable
	elem   types.Type
	ptr    uint32 // a pointer to an element
	shared bool
	n      int
}

type fnState struct {
	obj        *types.Func
	code, vars []uint32
	locals     map[*types.Var]uint32 // Function variables
	values     map[*types.Var]uint32 // parameters, as values
	result     types.Type            // nil for none
	loops      []loop
	terminated bool
}

type loop struct{ merge, cont uint32 }

// scalar is the SPIR-V type of a value of t, its width and whether it
// is signed: a bool, or an integer of 32 or 64 bits. Integers are all
// declared unsigned; the instructions say how the bits are read.
func (g *gen) scalar(t types.Type) (id uint32, bits int, signed bool) {
	if isVec(t) {
		return g.vector(t)
	}
	b, ok := types.Underlying(t).(*types.Basic)
	if !ok {
		refuse("%s is not a kernel's value on a GPU yet (docs/gpu.md: @c structs, arrays and enums come after step 6)", t)
	}
	switch b.Kind {
	case types.Bool:
		return g.boolT, 1, false
	case types.I32:
		return g.u32, 32, true
	case types.U32:
		return g.u32, 32, false
	case types.I64, types.Int, types.Offset:
		return g.u64, 64, true
	case types.U64, types.Uint, types.Size:
		return g.u64, 64, false
	}
	switch b.Kind {
	case types.F32:
		g.out.Floats = true
		if g.f32 == 0 {
			g.f32 = g.m.floatT(32)
		}
		return g.f32, 32, true
	case types.F64, types.Float:
		g.out.Floats, g.out.Float64 = true, true
		if g.f64 == 0 {
			inst(&g.m.caps, opCapability, capFloat64)
			g.f64 = g.m.floatT(64)
		}
		return g.f64, 64, true
	}
	if b.IsFloat() {
		refuse("a kernel's %s does not run on a GPU yet (#79): compute in f32", b)
	}
	refuse("a kernel's %s does not run on a GPU yet: integers of 32 and 64 bits do; run it on gpu.cpu()", b)
	return
}

// isFloat reports whether t is f32 or f64.
// gpuAtomic reports whether fn is one of std/gpu's atomics.
func gpuAtomic(fn *types.Func) bool {
	return fn != nil && fn.Builtin && fn.Recv == nil && fn.Pkg != nil && fn.Pkg.Path == "gpu" && strings.HasPrefix(fn.Name(), "atomic_")
}

func isFloat(t types.Type) bool {
	b, ok := types.Underlying(t).(*types.Basic)
	return ok && (b.Kind == types.F32 || b.IsDouble())
}

// exact emits a float operation that SPIR-V's NoContraction keeps
// from being fused with another: + - * round once each (SPEC §4.3).
func (g *gen) exact(op, t, a, b uint32) uint32 {
	return g.precise(op, t, a, b)
}

// precise emits an instruction decorated NoContraction, which a driver
// takes as exact: it is not combined with another into what rounds
// otherwise, a conversion to an integer and back into a truncation
// that keeps the sign of a zero, say.
func (g *gen) precise(op, t uint32, operands ...uint32) uint32 {
	r := g.value(op, t, operands...)
	g.m.decorate(r, decNoContraction)
	return r
}

// gpuFunc is std/gpu's function name, which a kernel's / and sqrt
// call on a device.
func (g *gen) gpuFunc(name string) *types.Func {
	for _, p := range g.info.Packages {
		if p.Path == "gpu" && p.Scope != nil {
			if fn, ok := p.Scope.LookupLocal(name).(*types.Func); ok {
				return fn
			}
		}
	}
	refuse("internal: std/gpu declares no %s", name)
	return nil
}

// callFunc emits a call of fn, a function of the module, on args.
func (g *gen) callFunc(fn *types.Func, args []uint32) uint32 {
	if _, ok := g.funcs[fn]; !ok {
		g.funcs[fn] = g.m.id()
		g.pending = append(g.pending, fn)
	}
	res := g.m.void()
	if r := fn.Sig.Result; r != nil && !types.Identical(r, types.Unit) {
		res, _, _ = g.scalar(r)
	}
	v := g.value(opFunctionCall, res, append([]uint32{g.funcs[fn]}, args...)...)
	// A check that failed in the callee ends this function too.
	g.ifThen(g.value(opLoad, g.boolT, g.trapped), g.leave)
	if res == g.m.void() {
		return 0
	}
	return v
}

// soft is the call of std/gpu's correctly rounded name_f32 or name_f64.
func (g *gen) soft(name string, t types.Type, args ...uint32) uint32 {
	_, bits, _ := g.scalar(t)
	return g.callFunc(g.gpuFunc(fmt.Sprintf("%s_f%d", name, bits)), args)
}

func (g *gen) module() {
	m := g.m
	inst(&m.caps, opCapability, capInt64)
	g.boolT, g.u32, g.u64 = m.boolT(), m.intT(32, false), m.intT(64, false)
	sig := g.kernel.Sig
	decl := g.kernel.Decl

	// The status buffer.
	st := m.id()
	inst(&m.types, opTypeStruct, st, g.u32, g.u32, g.u32, g.u32)
	m.decorate(st, decBlock)
	for k := uint32(0); k < 4; k++ {
		m.memberDecorate(st, k, decOffset, 4*k)
	}
	g.status = m.global(m.ptr(storageStorageBuffer, st), storageStorageBuffer)
	m.decorate(g.status, decDescriptorSet, 0)
	m.decorate(g.status, decBinding, 0)
	m.name(g.status, "status")

	// The arguments: n, then the scalars.
	members := []uint32{g.u64}
	offsets := []uint32{0}
	off := 8
	g.argTypes = map[*types.Var]types.Type{}
	binding := uint32(2)
	for i, p := range sig.Params[1:] {
		v := g.info.Defs[decl.Params[i+1]]
		if p.Shared {
			g.bufs[v] = g.sharedVar(p.Type.(*types.Array))
			continue
		}
		if st, ok := p.Type.(*types.Slice); ok {
			g.bufs[v] = g.bufferVar(st.Elem, binding, p.Mode != ast.Mut)
			g.out.Buffers = append(g.out.Buffers, i+1)
			binding++
			continue
		}
		id, bits, _ := g.scalar(p.Type)
		size := g.sizeOf(p.Type)
		if bits == 1 {
			if isVec(p.Type) {
				refuse("a Mask parameter does not run on a GPU yet: pass a Simd of 0 and 1")
			}
			id = g.u32
		}
		off = (off + size - 1) / size * size
		g.args[v] = len(members)
		g.argOrder = append(g.argOrder, v)
		g.argTypes[v] = p.Type
		members = append(members, id)
		offsets = append(offsets, uint32(off))
		g.out.Args = append(g.out.Args, Arg{Param: i + 1, Offset: off, Size: size, Bool: bits == 1})
		off += size
	}
	g.out.ArgsSize = (off + 7) / 8 * 8
	at := m.id()
	inst(&m.types, opTypeStruct, append([]uint32{at}, members...)...)
	m.decorate(at, decBlock)
	for k, o := range offsets {
		m.memberDecorate(at, uint32(k), decOffset, o)
	}
	g.argsVar = m.global(m.ptr(storageStorageBuffer, at), storageStorageBuffer)
	m.decorate(g.argsVar, decDescriptorSet, 0)
	m.decorate(g.argsVar, decBinding, 1)
	m.decorate(g.argsVar, decNonWritable)
	m.name(g.argsVar, "args")

	// The invocation's index, and what a failed check leaves.
	v3 := m.typ("v3u32", opTypeVector, g.u32, 3)
	g.gid = m.global(m.ptr(storageInput, v3), storageInput)
	m.decorate(g.gid, decBuiltIn, builtinGlobalInvocationID)
	g.trapped = m.id()
	inst(&m.types, opVariable, m.ptr(storagePrivate, g.boolT), g.trapped, storagePrivate, m.constBool(false))
	g.inv = m.global(m.ptr(storagePrivate, g.u64), storagePrivate)

	main := m.id()
	m.name(main, "main")
	inst(&m.entry, opEntryPoint, append(append([]uint32{execGLCompute, main}, str("main")...), g.gid)...)
	g.group = checker.KernelWorkgroup(g.kernel)
	local := uint32(LocalSize)
	if g.group > 0 {
		local = uint32(g.group)
	}
	inst(&m.modes, opExecutionMode, main, modeLocalSize, local, 1, 1)
	g.funcs[g.kernel] = main
	g.kernelBody(main)
	for len(g.pending) > 0 {
		fn := g.pending[0]
		g.pending = g.pending[1:]
		g.function(fn)
	}
	g.preserveFloats(main)
}

// preserveFloats asks that the kernel's floats keep their signed zeros,
// infinities and NaNs, as the processor's do: a driver may otherwise
// compile it with fast math, which need not. MoltenVK does by default,
// and gave 0 for -0 * 0.37 on Metal (docs/gpu.md, step 8).
func (g *gen) preserveFloats(main uint32) {
	m := g.m
	widths := []uint32{}
	if g.f32 != 0 {
		widths = append(widths, 32)
	}
	if g.f64 != 0 {
		widths = append(widths, 64)
	}
	if len(widths) == 0 {
		return
	}
	inst(&m.caps, opCapability, capSignedZeroInfNanPreserve)
	inst(&m.exts, opExtension, str("SPV_KHR_float_controls")...)
	for _, w := range widths {
		inst(&m.modes, opExecutionMode, main, modeSignedZeroInfNanPreserve, w)
	}
}

// sharedVar declares the workgroup memory of a shared parameter.
func (g *gen) sharedVar(at *types.Array) *buffer {
	m := g.m
	id, _, _ := g.scalar(at.Elem)
	arr := m.typ(fmt.Sprintf("arr.%d.%d", id, at.Len), opTypeArray, id, m.constInt(g.u32, 32, uint64(at.Len)))
	v := m.global(m.ptr(storageWorkgroup, arr), storageWorkgroup)
	return &buffer{v: v, elem: at.Elem, ptr: m.ptr(storageWorkgroup, id), shared: true, n: int(at.Len)}
}

// bufferVar declares the storage buffer of a slice parameter.
func (g *gen) bufferVar(elem types.Type, binding uint32, readonly bool) *buffer {
	m := g.m
	id, bits, _ := g.scalar(elem)
	if bits == 1 {
		refuse("a buffer of bools does not run on a GPU yet: a device's bool is not a byte; use a Buffer[u32] of 0 and 1")
	}
	arr := m.id()
	inst(&m.types, opTypeRuntimeArray, arr, id)
	m.decorate(arr, decArrayStride, uint32(g.sizeOf(elem)))
	st := m.id()
	inst(&m.types, opTypeStruct, st, arr)
	m.decorate(st, decBlock)
	m.memberDecorate(st, 0, decOffset, 0)
	v := m.global(m.ptr(storageStorageBuffer, st), storageStorageBuffer)
	m.decorate(v, decDescriptorSet, 0)
	m.decorate(v, decBinding, binding)
	if readonly {
		m.decorate(v, decNonWritable)
	}
	return &buffer{v: v, elem: elem, ptr: m.ptr(storageStorageBuffer, id)}
}

// ---------------------------------------------------------------------
// Functions

func (g *gen) emit(op uint32, operands ...uint32) {
	inst(&g.fn.code, op, operands...)
}

// value emits an instruction with a result of type t: its id.
func (g *gen) value(op, t uint32, operands ...uint32) uint32 {
	id := g.m.id()
	g.emit(op, append([]uint32{t, id}, operands...)...)
	return id
}

func (g *gen) label(id uint32) {
	g.emit(opLabel, id)
	g.fn.terminated = false
}

// terminate emits a block's last instruction; what follows starts a
// block of its own, which nothing reaches.
func (g *gen) terminate(op uint32, operands ...uint32) {
	if g.fn.terminated {
		return
	}
	g.emit(op, operands...)
	g.fn.terminated = true
}

// open makes sure code is emitted into a block: after a terminator, a
// new one that nothing branches to.
func (g *gen) open() {
	if g.fn.terminated {
		g.label(g.m.id())
	}
}

// local declares a Function variable of type t: its pointer's id.
func (g *gen) local(t uint32) uint32 {
	id := g.m.id()
	inst(&g.fn.vars, opVariable, g.m.ptr(storageFunction, t), id, storageFunction)
	return id
}

// finish writes the function: its header, its variables in the first
// block, its code.
func (g *gen) finish(header []uint32) {
	f := &g.m.funcs
	*f = append(*f, header...)
	code := g.fn.code
	// The first instruction is the first block's label: the variables
	// go right after it.
	n := int(code[0] >> 16)
	*f = append(*f, code[:n]...)
	*f = append(*f, g.fn.vars...)
	*f = append(*f, code[n:]...)
	inst(f, opFunctionEnd)
}

func (g *gen) kernelBody(main uint32) {
	m := g.m
	g.fn = &fnState{obj: g.kernel, locals: map[*types.Var]uint32{}, values: map[*types.Var]uint32{}}
	var header []uint32
	inst(&header, opFunction, m.void(), main, 0, m.fnType(m.void()))
	g.label(m.id())
	v3 := g.value(opLoad, m.typeID["v3u32"], g.gid)
	x := g.value(opCompositeExtract, g.u32, v3, 0)
	i := g.value(opUConvert, g.u64, x)
	g.emit(opStore, g.inv, i)
	n := g.value(opLoad, g.u64, g.value(opAccessChain, m.ptr(storageStorageBuffer, g.u64), g.argsVar, g.c32(0)))
	if g.group == 0 {
		// The last group's invocations past n. A kernel of groups of
		// its own is run with whole groups (Device.kernel_dispatch),
		// each of which reaches every barrier.
		past := g.value(opUGreaterThanEqual, g.boolT, i, n)
		g.ifThen(past, func() { g.terminate(opReturn) })
	} else {
		_ = n
	}
	g.fn.values[g.info.Defs[g.kernel.Decl.Params[0]]] = i
	for _, v := range g.argOrder {
		k := g.args[v]
		id, bits, _ := g.scalar(g.argTypes[v])
		if bits == 1 {
			w := g.value(opLoad, g.u32, g.value(opAccessChain, m.ptr(storageStorageBuffer, g.u32), g.argsVar, g.c32(uint32(k))))
			g.fn.values[v] = g.value(opINotEqual, g.boolT, w, g.c32(0))
			continue
		}
		g.fn.values[v] = g.value(opLoad, id, g.value(opAccessChain, m.ptr(storageStorageBuffer, id), g.argsVar, g.c32(uint32(k))))
	}
	g.block(g.kernel.Decl.Body)
	g.open()
	g.terminate(opReturn)
	g.finish(header)
}

// function writes a function a kernel calls, of scalars.
func (g *gen) function(fn *types.Func) {
	m := g.m
	saved := g.fn
	g.fn = &fnState{obj: fn, locals: map[*types.Var]uint32{}, values: map[*types.Var]uint32{}, result: fn.Sig.Result}
	defer func() { g.fn = saved }()
	res := m.void()
	if r := fn.Sig.Result; r != nil && !types.Identical(r, types.Unit) {
		res, _, _ = g.scalar(r)
	} else {
		g.fn.result = nil
	}
	var params []uint32
	for _, p := range fn.Sig.Params {
		if p.Mode != ast.Borrow {
			refuse("%s takes %s by %s, which a function on a GPU does not yet: pass a number", fn.Name(), p.Name, p.Mode)
		}
		id, _, _ := g.scalar(p.Type)
		params = append(params, id)
	}
	var header []uint32
	inst(&header, opFunction, res, g.funcs[fn], 0, m.fnType(res, params...))
	for i, p := range params {
		id := m.id()
		inst(&header, opFunctionParameter, p, id)
		g.fn.values[g.info.Defs[fn.Decl.Params[i]]] = id
	}
	m.name(g.funcs[fn], fn.Name())
	g.label(m.id())
	g.block(fn.Decl.Body)
	g.open()
	if g.fn.result == nil {
		g.terminate(opReturn)
	} else {
		g.terminate(255) // OpUnreachable: every path returned
	}
	g.finish(header)
}

// leave is a return from the current function after a failed check.
func (g *gen) leave() {
	if g.fn.result == nil {
		g.terminate(opReturn)
		return
	}
	id, _, _ := g.scalar(g.fn.result)
	g.terminate(opReturnValue, g.m.constNull(id))
}

// ---------------------------------------------------------------------
// Control flow

// ifThen emits if cond { then() }.
func (g *gen) ifThen(cond uint32, then func()) {
	t, merge := g.m.id(), g.m.id()
	g.emit(opSelectionMerge, merge, 0)
	g.terminate(opBranchConditional, cond, t, merge)
	g.label(t)
	then()
	g.terminate(opBranch, merge)
	g.label(merge)
}

// ifElse emits if cond { then() } else { els() }.
func (g *gen) ifElse(cond uint32, then, els func()) {
	t, e, merge := g.m.id(), g.m.id(), g.m.id()
	g.emit(opSelectionMerge, merge, 0)
	g.terminate(opBranchConditional, cond, t, e)
	g.label(t)
	then()
	g.terminate(opBranch, merge)
	g.label(e)
	els()
	g.terminate(opBranch, merge)
	g.label(merge)
}

// loop emits a loop: test, when not nil, ends it when false; body is
// its body; step runs before each next round.
func (g *gen) loop(test func() uint32, body func(), step func()) {
	header, check, bodyL, cont, merge := g.m.id(), g.m.id(), g.m.id(), g.m.id(), g.m.id()
	g.terminate(opBranch, header)
	g.label(header)
	g.emit(opLoopMerge, merge, cont, 0)
	g.terminate(opBranch, check)
	g.label(check)
	if test != nil {
		g.terminate(opBranchConditional, test(), bodyL, merge)
	} else {
		g.terminate(opBranch, bodyL)
	}
	g.label(bodyL)
	g.fn.loops = append(g.fn.loops, loop{merge: merge, cont: cont})
	body()
	g.fn.loops = g.fn.loops[:len(g.fn.loops)-1]
	g.terminate(opBranch, cont)
	g.label(cont)
	if step != nil {
		step()
	}
	g.terminate(opBranch, header)
	g.label(merge)
}

func (g *gen) block(b *ast.Block) {
	for _, s := range b.Stmts {
		g.open()
		g.stmt(s)
	}
}

func (g *gen) stmt(s ast.Stmt) {
	switch x := s.(type) {
	case *ast.ExprStmt:
		g.expr(x.X)
	case *ast.DiscardStmt:
		g.expr(x.X)
	case *ast.LetStmt:
		bp, ok := x.Pattern.(*ast.BindPat)
		v := g.info.Defs[x.Pattern]
		if !ok || v == nil {
			if _, wild := x.Pattern.(*ast.WildcardPat); wild && x.Value != nil {
				g.expr(x.Value)
				return
			}
			refuse("a let of a pattern does not run on a GPU yet: bind one name")
		}
		_ = bp
		id, _, _ := g.scalar(v.Type)
		p := g.local(id)
		g.fn.locals[v] = p
		if x.Value != nil {
			g.emit(opStore, p, g.exprAs(x.Value, v.Type))
		}
	case *ast.AssignStmt:
		g.assign(x)
	case *ast.ReturnStmt:
		g.ret(x.Value)
	case *ast.BreakStmt:
		g.jump(x.Label, true)
	case *ast.ContinueStmt:
		g.jump(x.Label, false)
	case *ast.IfStmt:
		g.ifStmt(x, nil, 0)
	case *ast.WhileStmt:
		if x.Let != nil || x.Label != "" {
			refuse("a while let or a labelled loop does not run on a GPU yet")
		}
		g.loop(func() uint32 { return g.expr(x.Cond) }, func() { g.block(x.Body) }, nil)
	case *ast.LoopStmt:
		if x.Label != "" {
			refuse("a labelled loop does not run on a GPU yet")
		}
		g.loop(nil, func() { g.block(x.Body) }, nil)
	case *ast.ForStmt:
		g.forRange(x)
	case *ast.Block:
		g.block(x)
	default:
		refuse("this statement does not run on a GPU yet (%T)", s)
	}
}

func (g *gen) jump(label string, brk bool) {
	if label != "" {
		refuse("a labelled break or continue does not run on a GPU yet")
	}
	if len(g.fn.loops) == 0 {
		refuse("internal: a break outside a loop")
	}
	l := g.fn.loops[len(g.fn.loops)-1]
	if brk {
		g.terminate(opBranch, l.merge)
	} else {
		g.terminate(opBranch, l.cont)
	}
}

func (g *gen) ret(v ast.Expr) {
	if v == nil || g.fn.result == nil {
		if v != nil {
			g.expr(v)
		}
		g.terminate(opReturn)
		return
	}
	g.terminate(opReturnValue, g.exprAs(v, g.fn.result))
}

// ifStmt emits an if, as a statement (result 0) or a value stored at
// result, of type t.
func (g *gen) ifStmt(x *ast.IfStmt, resultT types.Type, result uint32) {
	if x.Let != nil {
		refuse("an if let does not run on a GPU yet")
	}
	cond := g.expr(x.Cond)
	then := func() { g.arm(x.Then, resultT, result) }
	if x.Else == nil {
		g.ifThen(cond, then)
		return
	}
	g.ifElse(cond, then, func() {
		switch e := x.Else.(type) {
		case *ast.IfStmt:
			g.ifStmt(e, resultT, result)
		case *ast.Block:
			g.arm(e, resultT, result)
		default:
			g.stmt(e)
		}
	})
}

// arm emits a block whose value, of type t, is stored at result when
// that is not 0.
func (g *gen) arm(b *ast.Block, t types.Type, result uint32) {
	if result == 0 || len(b.Stmts) == 0 {
		g.block(b)
		return
	}
	for _, s := range b.Stmts[:len(b.Stmts)-1] {
		g.open()
		g.stmt(s)
	}
	g.open()
	last := b.Stmts[len(b.Stmts)-1]
	if es, ok := last.(*ast.ExprStmt); ok {
		v := g.exprAs(es.X, t)
		if !g.fn.terminated && v != 0 {
			g.emit(opStore, result, v)
		}
		return
	}
	g.stmt(last)
}

func (g *gen) forRange(x *ast.ForStmt) {
	it := g.info.Iters[x]
	r, ok := unparen(x.Iter).(*ast.RangeExpr)
	if it == nil || it.Kind != checker.IterRange || !ok || r.Lo == nil || r.Hi == nil || r.Inclusive || x.Label != "" {
		refuse("this loop does not run on a GPU yet: write for k in lo..hi")
	}
	id, _, signed := g.scalar(it.Elem)
	lo := g.exprAs(r.Lo, it.Elem)
	hi := g.exprAs(r.Hi, it.Elem)
	k := g.local(id)
	g.emit(opStore, k, lo)
	if v := g.info.Defs[x.Pattern]; v != nil {
		g.fn.locals[v] = k
	}
	less := uint32(opULessThan)
	if signed {
		less = opSLessThan
	}
	_, bits, _ := g.scalar(it.Elem)
	g.loop(func() uint32 {
		return g.value(less, g.boolT, g.value(opLoad, id, k), hi)
	}, func() { g.block(x.Body) }, func() {
		g.emit(opStore, k, g.value(opIAdd, id, g.value(opLoad, id, k), g.m.constInt(id, bits, 1)))
	})
}

// ---------------------------------------------------------------------
// The checks

// check emits a check: when bad is true, the site's message is written
// to the status buffer, if no invocation's is there yet, and the
// invocation leaves.
func (g *gen) check(bad uint32, what string, pos token.Pos) {
	g.out.Sites = append(g.out.Sites, g.siteText(what, pos))
	site := uint32(len(g.out.Sites))
	m := g.m
	g.ifThen(bad, func() {
		pu := m.ptr(storageStorageBuffer, g.u32)
		flag := g.value(opAccessChain, pu, g.status, g.c32(0))
		old := g.value(opAtomicCompareExchange, g.u32, flag, g.c32(scopeDevice), g.c32(0), g.c32(0), g.c32(1), g.c32(0))
		first := g.value(opIEqual, g.boolT, old, g.c32(0))
		g.ifThen(first, func() {
			i := g.value(opLoad, g.u64, g.inv)
			g.emit(opStore, g.value(opAccessChain, pu, g.status, g.c32(1)), g.c32(site))
			g.emit(opStore, g.value(opAccessChain, pu, g.status, g.c32(2)), g.value(opUConvert, g.u32, i))
			hi := g.value(opShiftRightLogical, g.u64, i, g.m.constInt(g.u64, 64, 32))
			g.emit(opStore, g.value(opAccessChain, pu, g.status, g.c32(3)), g.value(opUConvert, g.u32, hi))
		})
		g.emit(opStore, g.trapped, m.constBool(true))
		g.leave()
	})
}

// siteText is a check's message as the host's panic says it.
func (g *gen) siteText(what string, pos token.Pos) string {
	where := "kernel " + qualified(g.kernel)
	if g.fn.obj != g.kernel {
		where = qualified(g.fn.obj) + ", in the kernel " + qualified(g.kernel)
	}
	file := g.files[g.fn.obj]
	return fmt.Sprintf("%s\n  in %s (%s:%d), invocation ", what, where, file, pos.Line)
}

func qualified(fn *types.Func) string {
	pkg := "main"
	if fn.Pkg != nil && !fn.Pkg.IsMain {
		pkg = fn.Pkg.Path
	}
	return pkg + "." + fn.Name()
}

func (g *gen) c32(v uint32) uint32 { return g.m.constInt(g.u32, 32, uint64(v)) }

// ---------------------------------------------------------------------
// Expressions

func unparen(e ast.Expr) ast.Expr {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			return e
		}
		e = p.X
	}
}

// constant is the value of a folded expression or a literal of type t.
func (g *gen) constant(e ast.Expr, t types.Type) (uint32, bool) {
	var v *big.Int
	if f := g.info.Consts[e]; f != nil {
		if f.IsFloat || isFloat(t) {
			fv := f.Float
			if !f.IsFloat {
				fv, _ = new(big.Float).SetInt(f.Int).Float64()
			}
			return g.floatConst(t, fv), true
		}
		v = f.Int
	} else if lit, ok := unparen(e).(*ast.BasicLit); ok {
		switch lit.Lit {
		case "true", "false":
			return g.m.constBool(lit.Lit == "true"), true
		}
		if lit.Kind == token.FLOAT || (lit.Kind == token.INT && isFloat(t)) {
			fv, err := strconv.ParseFloat(strings.ReplaceAll(lit.Lit, "_", ""), 64)
			if err != nil {
				if n, ok := new(big.Int).SetString(strings.ReplaceAll(lit.Lit, "_", ""), 0); ok {
					fv, _ = new(big.Float).SetInt(n).Float64()
				} else {
					refuse("internal: the literal %s", lit.Lit)
				}
			}
			return g.floatConst(t, fv), true
		}
		if lit.Kind != token.INT {
			refuse("this literal does not run on a GPU yet: %s", lit.Lit)
		}
		v, ok = new(big.Int).SetString(strings.ReplaceAll(lit.Lit, "_", ""), 0)
		if !ok {
			refuse("internal: the literal %s", lit.Lit)
		}
	} else {
		return 0, false
	}
	id, bits, _ := g.scalar(t)
	if bits == 1 {
		return g.m.constBool(v.Sign() != 0), true
	}
	mask := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), uint(bits)), big.NewInt(1))
	u := new(big.Int).And(v, mask) // two's complement of a negative
	return g.m.constInt(id, bits, u.Uint64()), true
}

// floatConst is the float v as a constant of type t, rounded once to
// an f32.
func (g *gen) floatConst(t types.Type, v float64) uint32 {
	id, bits, _ := g.scalar(t)
	if !isFloat(t) {
		refuse("internal: a float constant of type %s", t)
	}
	if bits == 32 {
		return g.m.constBits(id, 32, uint64(math.Float32bits(float32(v))))
	}
	return g.m.constBits(id, 64, math.Float64bits(v))
}

func (g *gen) typeOf(e ast.Expr) types.Type {
	t := g.info.Types[e]
	if t == nil {
		refuse("internal: no type for %T", e)
	}
	return t
}

// untyped reports whether t is the type of a constant that has not
// taken one.
func untyped(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && b.IsUntyped()
}

// exprAs emits e where a value of type want is wanted: a constant the
// checker left untyped takes it.
func (g *gen) exprAs(e ast.Expr, want types.Type) uint32 {
	if t := g.info.Types[e]; (t == nil || untyped(t)) && want != nil {
		if c, ok := g.constant(e, want); ok {
			return c
		}
	}
	g.want = want
	return g.expr(e)
}

// expr emits e: its value's id, 0 for no value.
func (g *gen) expr(e ast.Expr) uint32 {
	want := g.want
	g.want = nil
	// No value a kernel computes holds a secret, which the checker
	// refuses its code (#1636): a hole there fails the build here.
	if t := g.info.Types[e]; t != nil && checker.KernelValueSecret(t) {
		refuse("internal: a value of type %s, which holds a secret, in the kernel %s's code, which the checker refuses a kernel (#1636)", t, g.kernel.Name())
	}
	if t := g.info.Types[e]; t != nil {
		if untyped(t) {
			t = want
		}
		if _, isUnit := t.(*types.Tuple); !isUnit && t != nil {
			if c, ok := g.constant(e, t); ok {
				return c
			}
		}
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return g.expr(x.X)
	case *ast.Ident:
		v, ok := g.info.Uses[x].(*types.Var)
		if !ok {
			refuse("%s does not run on a GPU yet", x.Name)
		}
		if p, ok := g.fn.locals[v]; ok {
			id, _, _ := g.scalar(v.Type)
			return g.value(opLoad, id, p)
		}
		if val, ok := g.fn.values[v]; ok {
			return val
		}
		if g.bufs[v] != nil {
			refuse("a buffer is indexed or measured in a kernel: %s[i], %s.len()", x.Name, x.Name)
		}
		refuse("%s, a package-level value, does not run on a GPU yet: pass it as a parameter", x.Name)
	case *ast.BinaryExpr:
		return g.binary(x)
	case *ast.UnaryExpr:
		return g.unary(x, want)
	case *ast.IndexExpr:
		if t := g.info.Types[x.X]; t != nil && isVec(t) && len(x.Index) == 1 {
			// A lane, its index checked.
			_, n := vecShape(t)
			v := g.expr(x.X)
			i := g.toU64(x.Index[0])
			g.check(g.value(opUGreaterThanEqual, g.boolT, i, g.m.constInt(g.u64, 64, uint64(n))), "index out of range", x.At)
			id, _, _ := g.scalar(laneType(t))
			return g.value(opVectorExtractDynamic, id, v, i)
		}
		b, i := g.element(x)
		return g.value(opLoad, g.elemType(b), g.at(b, i))
	case *ast.CallExpr:
		return g.call(x)
	case *ast.IfExpr:
		t := g.typed(e, want)
		return g.valued(t, func(result uint32) { g.ifStmt(x.If, t, result) })
	case *ast.MatchExpr:
		t := g.typed(e, want)
		return g.valued(t, func(result uint32) { g.match(x, t, result) })
	case *ast.BlockExpr:
		t := g.typed(e, want)
		return g.valued(t, func(result uint32) { g.arm(x.Block, t, result) })
	case *ast.ControlExpr:
		switch x.Kind {
		case token.RETURN:
			g.ret(x.Value)
		case token.BREAK:
			g.jump(x.Label, true)
		case token.CONTINUE:
			g.jump(x.Label, false)
		}
		return 0
	}
	refuse("this expression does not run on a GPU yet (%T)", e)
	return 0
}

// typed is e's type, or want when the checker left it untyped.
func (g *gen) typed(e ast.Expr, want types.Type) types.Type {
	t := g.typeOf(e)
	if untyped(t) && want != nil {
		return want
	}
	return t
}

// valued emits an expression with arms, gen, of type t, whose value it
// stores in a variable of its own when it has one.
func (g *gen) valued(t types.Type, gen func(result uint32)) uint32 {
	if b, ok := t.(*types.Basic); ok && b.Kind == types.Never {
		gen(0)
		return 0
	}
	if tt, ok := t.(*types.Tuple); ok && len(tt.Elems) == 0 {
		gen(0)
		return 0
	}
	id, _, _ := g.scalar(t)
	r := g.local(id)
	gen(r)
	g.open()
	return g.value(opLoad, id, r)
}

func (g *gen) elemType(b *buffer) uint32 {
	id, _, _ := g.scalar(b.elem)
	return id
}

// element checks and emits the index of x, a buffer's element.
func (g *gen) element(x *ast.IndexExpr) (*buffer, uint32) {
	id, ok := unparen(x.X).(*ast.Ident)
	if !ok || len(x.Index) != 1 {
		refuse("only a kernel's buffers are indexed on a GPU yet")
	}
	v, _ := g.info.Uses[id].(*types.Var)
	b := g.bufs[v]
	if b == nil {
		refuse("only a kernel's buffers are indexed on a GPU yet: %s is not one", id.Name)
	}
	if _, isRange := unparen(x.Index[0]).(*ast.RangeExpr); isRange {
		refuse("a slice of a buffer does not run on a GPU yet")
	}
	i := g.toU64(x.Index[0])
	if !g.info.InBounds[x] {
		bad := g.value(opUGreaterThanEqual, g.boolT, i, g.length(b))
		g.check(bad, "index out of range", x.At)
	}
	return b, i
}

// at is the pointer to b's element i.
func (g *gen) at(b *buffer, i uint32) uint32 {
	if b.shared {
		return g.value(opAccessChain, b.ptr, b.v, i)
	}
	return g.value(opAccessChain, b.ptr, b.v, g.c32(0), i)
}

// length is a buffer's number of elements, a u64.
func (g *gen) length(b *buffer) uint32 {
	if b.shared {
		return g.m.constInt(g.u64, 64, uint64(b.n))
	}
	n := g.value(opArrayLength, g.u32, b.v, 0)
	return g.value(opUConvert, g.u64, n)
}

// toU64 emits an index, of any integer type, as a u64; a negative one
// is a large one, which the bounds check refuses.
func (g *gen) toU64(e ast.Expr) uint32 {
	t := g.info.Types[e]
	if t == nil || untyped(t) {
		t = types.Typ[types.Size]
	}
	v := g.exprAs(e, t)
	_, bits, signed := g.scalar(t)
	if bits == 64 {
		return v
	}
	if signed {
		return g.value(opSConvert, g.u64, v)
	}
	return g.value(opUConvert, g.u64, v)
}

func (g *gen) assign(x *ast.AssignStmt) {
	if repl := g.info.OpAssigns[x]; repl != nil {
		// v += w on a vector is v = v + w.
		g.assign(repl)
		return
	}
	ops := map[token.Kind]token.Kind{
		token.ADD_ASSIGN: token.ADD, token.SUB_ASSIGN: token.SUB, token.MUL_ASSIGN: token.MUL,
		token.QUO_ASSIGN: token.QUO, token.REM_ASSIGN: token.REM, token.SHL_ASSIGN: token.SHL,
		token.SHR_ASSIGN: token.SHR, token.AND_ASSIGN: token.AND, token.OR_ASSIGN: token.OR, token.XOR_ASSIGN: token.XOR,
	}
	var ptr, t uint32
	var vt types.Type
	switch l := unparen(x.LHS).(type) {
	case *ast.Ident:
		v, _ := g.info.Uses[l].(*types.Var)
		p, ok := g.fn.locals[v]
		if !ok {
			refuse("only locals and buffer elements are assigned on a GPU yet")
		}
		ptr, vt = p, v.Type
		t, _, _ = g.scalar(vt)
	case *ast.IndexExpr:
		b, i := g.element(l)
		ptr, vt, t = g.at(b, i), b.elem, g.elemType(b)
	default:
		refuse("this assignment does not run on a GPU yet")
	}
	if x.Op == token.ASSIGN {
		g.emit(opStore, ptr, g.exprAs(x.RHS, vt))
		return
	}
	op, ok := ops[x.Op]
	if !ok {
		refuse("internal: the assignment %s", x.Op)
	}
	old := g.value(opLoad, t, ptr)
	rt := g.info.Types[x.RHS]
	if rt == nil || untyped(rt) {
		rt = vt
	}
	r := g.arith(op, vt, old, g.exprAs(x.RHS, rt), rt, x, x.At)
	g.emit(opStore, ptr, r)
}

func (g *gen) binary(x *ast.BinaryExpr) uint32 {
	if call := g.info.OpCalls[x]; call != nil && isVec(g.typeOf(x.X)) {
		return g.call(call)
	}
	if g.info.OpCalls[x] != nil || g.info.MixedCompares[x] {
		refuse("this operator does not run on a GPU yet")
	}
	switch x.Op {
	case token.LAND, token.LOR:
		r := g.local(g.boolT)
		l := g.expr(x.X)
		g.emit(opStore, r, l)
		test := l
		if x.Op == token.LOR {
			test = g.value(opLogicalNot, g.boolT, l)
		}
		g.ifThen(test, func() { g.emit(opStore, r, g.expr(x.Y)) })
		return g.value(opLoad, g.boolT, r)
	}
	xt, yt := g.info.Types[x.X], g.info.Types[x.Y]
	if xt == nil || untyped(xt) {
		xt = yt
	}
	if yt == nil || untyped(yt) || (x.Op != token.SHL && x.Op != token.SHR) {
		yt = xt
	}
	if xt == nil || untyped(xt) {
		refuse("internal: an untyped operation")
	}
	a := g.exprAs(x.X, xt)
	b := g.exprAs(x.Y, yt)
	if isFloat(xt) {
		return g.floatBinary(x.Op, xt, a, b)
	}
	_, bits, signed := g.scalar(xt)
	if bits == 1 {
		switch x.Op {
		case token.EQL:
			return g.value(opLogicalEqual, g.boolT, a, b)
		case token.NEQ:
			return g.value(opLogicalNotEqual, g.boolT, a, b)
		}
		refuse("%s on bools does not run on a GPU yet", x.Op)
	}
	cmp := map[token.Kind][2]uint32{
		token.EQL: {opIEqual, opIEqual}, token.NEQ: {opINotEqual, opINotEqual},
		token.LSS: {opULessThan, opSLessThan}, token.LEQ: {opULessThanEqual, opSLessThanEqual},
		token.GTR: {opUGreaterThan, opSGreaterThan}, token.GEQ: {opUGreaterThanEqual, opSGreaterThanEqual},
	}
	if ops, ok := cmp[x.Op]; ok {
		op := ops[0]
		if signed {
			op = ops[1]
		}
		return g.value(op, g.boolT, a, b)
	}
	return g.arith(x.Op, xt, a, b, yt, x, x.At)
}

// floatBinary emits a op b on floats of type t: + - * once rounded,
// / correctly rounded in software, the comparisons as IEEE 754 has
// them, a NaN unequal to everything.
func (g *gen) floatBinary(op token.Kind, t types.Type, a, b uint32) uint32 {
	id, _, _ := g.scalar(t)
	switch op {
	case token.ADD:
		return g.exact(opFAdd, id, a, b)
	case token.SUB:
		return g.exact(opFSub, id, a, b)
	case token.MUL:
		return g.exact(opFMul, id, a, b)
	case token.QUO:
		return g.soft("div", t, a, b)
	}
	cmp := map[token.Kind]uint32{
		token.EQL: opFOrdEqual, token.NEQ: opFUnordNotEqual, token.LSS: opFOrdLessThan,
		token.LEQ: opFOrdLessThanEqual, token.GTR: opFOrdGreaterThan, token.GEQ: opFOrdGreaterThanEqual,
	}
	if o, ok := cmp[op]; ok {
		return g.value(o, g.boolT, a, b)
	}
	refuse("%s on floats does not run on a GPU yet: + - * / and the comparisons do", op)
	return 0
}

// arith emits a op b on integers of type t, with its check unless the
// checker proved it safe; b is of type bt, which a shift's count may
// differ in.
func (g *gen) arith(op token.Kind, t types.Type, a, b uint32, bt types.Type, n ast.Node, pos token.Pos) uint32 {
	if isFloat(t) {
		return g.floatBinary(op, t, a, b)
	}
	id, bits, signed := g.scalar(t)
	safe := g.info.SafeOps[n]
	m := g.m
	zero := m.constInt(id, bits, 0)
	minS := m.constInt(id, bits, uint64(1)<<(bits-1))
	allOnes := m.constInt(id, bits, ^uint64(0)>>(64-bits))
	pair := m.typ(fmt.Sprintf("pair.%d", id), opTypeStruct, id, id)
	switch op {
	case token.AND:
		return g.value(opBitwiseAnd, id, a, b)
	case token.OR:
		return g.value(opBitwiseOr, id, a, b)
	case token.XOR:
		return g.value(opBitwiseXor, id, a, b)
	case token.ADD, token.SUB:
		name := map[token.Kind]string{token.ADD: "+", token.SUB: "-"}[op]
		if !signed {
			o := uint32(opIAddCarry)
			if op == token.SUB {
				o = opISubBorrow
			}
			p := g.value(o, pair, a, b)
			r := g.value(opCompositeExtract, id, p, 0)
			c := g.value(opCompositeExtract, id, p, 1)
			g.check(g.value(opINotEqual, g.boolT, c, zero), "integer overflow in "+name, pos)
			return r
		}
		o := uint32(opIAdd)
		if op == token.SUB {
			o = opISub
		}
		r := g.value(o, id, a, b)
		var t uint32
		if op == token.ADD {
			t = g.value(opBitwiseAnd, id, g.value(opBitwiseXor, id, a, r), g.value(opBitwiseXor, id, b, r))
		} else {
			t = g.value(opBitwiseAnd, id, g.value(opBitwiseXor, id, a, b), g.value(opBitwiseXor, id, a, r))
		}
		g.check(g.value(opSLessThan, g.boolT, t, zero), "integer overflow in "+name, pos)
		return r
	case token.MUL:
		if !signed {
			p := g.value(opUMulExtended, pair, a, b)
			hi := g.value(opCompositeExtract, id, p, 1)
			g.check(g.value(opINotEqual, g.boolT, hi, zero), "integer overflow in *", pos)
			return g.value(opCompositeExtract, id, p, 0)
		}
		p := g.value(opSMulExtended, pair, a, b)
		lo := g.value(opCompositeExtract, id, p, 0)
		hi := g.value(opCompositeExtract, id, p, 1)
		sign := g.value(opShiftRightArithmetic, id, lo, m.constInt(id, bits, uint64(bits-1)))
		g.check(g.value(opINotEqual, g.boolT, hi, sign), "integer overflow in *", pos)
		return lo
	case token.QUO, token.REM:
		if !safe {
			g.check(g.value(opIEqual, g.boolT, b, zero), "division by zero", pos)
		}
		if !signed {
			if op == token.QUO {
				return g.value(opUDiv, id, a, b)
			}
			return g.value(opUMod, id, a, b)
		}
		minusOne := g.value(opIEqual, g.boolT, b, allOnes)
		if op == token.QUO {
			if !safe {
				both := g.value(opLogicalAnd, g.boolT, minusOne, g.value(opIEqual, g.boolT, a, minS))
				g.check(both, "integer overflow in /", pos)
			}
			return g.value(opSDiv, id, a, b)
		}
		// x % -1 is 0, and SRem leaves min % -1 undefined.
		one := m.constInt(id, bits, 1)
		d := g.value(opSelect, id, minusOne, one, b)
		return g.value(opSelect, id, minusOne, zero, g.value(opSRem, id, a, d))
	case token.SHL, token.SHR:
		_, cbits, csigned := g.scalar(bt)
		count := b
		if cbits != bits {
			conv := uint32(opUConvert)
			if csigned && cbits < bits {
				conv = opSConvert
			}
			count = g.value(conv, id, b)
		}
		if !safe {
			// A negative count is a large one, unsigned.
			g.check(g.value(opUGreaterThanEqual, g.boolT, count, m.constInt(id, bits, uint64(bits))), "shift count out of range", pos)
		}
		if op == token.SHL {
			return g.value(opShiftLeftLogical, id, a, count)
		}
		if signed {
			return g.value(opShiftRightArithmetic, id, a, count)
		}
		return g.value(opShiftRightLogical, id, a, count)
	}
	refuse("the operator %s does not run on a GPU yet", op)
	return 0
}

func (g *gen) unary(x *ast.UnaryExpr, want types.Type) uint32 {
	if call := g.info.OpCalls[x]; call != nil {
		if isVec(g.typeOf(x.X)) {
			return g.call(call)
		}
		refuse("this operator does not run on a GPU yet")
	}
	t := g.typed(x, want)
	v := g.exprAs(x.X, t)
	id, bits, signed := g.scalar(t)
	switch x.Op {
	case token.NOT:
		return g.value(opLogicalNot, g.boolT, v)
	case token.TILDE:
		return g.value(opNot, id, v)
	case token.SUB:
		if isFloat(t) {
			return g.precise(opFNegate, id, v)
		}
		if signed {
			minS := g.m.constInt(id, bits, uint64(1)<<(bits-1))
			g.check(g.value(opIEqual, g.boolT, v, minS), "integer overflow in negation", x.At)
		}
		return g.value(opSNegate, id, v)
	}
	refuse("the operator %s does not run on a GPU yet", x.Op)
	return 0
}

func (g *gen) call(x *ast.CallExpr) uint32 {
	ci := g.info.Calls[x]
	if ci == nil {
		refuse("internal: a call with no information")
	}
	switch ci.Kind {
	case checker.CallBuiltin:
		if ci.Builtin == "len" {
			id, ok := unparen(ci.Recv).(*ast.Ident)
			if ok {
				if v, _ := g.info.Uses[id].(*types.Var); g.bufs[v] != nil {
					return g.length(g.bufs[v])
				}
			}
		}
		refuse("%s does not run on a GPU yet", ci.Builtin)
	case checker.CallConversion:
		if isVec(ci.ConvType) || ci.Conv == "bits" || ci.Conv == "shuffle" {
			return g.vecConvert(ci, x.At)
		}
		if len(ci.Args) == 1 && (ci.Conv == "float_to_bits" || ci.Conv == "float_from_bits") {
			id, _, _ := g.scalar(ci.ConvType)
			g.scalar(g.typeOf(ci.Args[0]))
			return g.value(opBitcast, id, g.expr(ci.Args[0]))
		}
		if len(ci.Args) != 1 || (ci.Conv != "" && ci.Conv != "truncate") {
			refuse("this conversion does not run on a GPU yet")
		}
		return g.convert(ci.Args[0], ci.ConvType, ci.Conv == "truncate", x.At)
	case checker.CallIntOp:
		mode, op, _ := checker.IntOp(ci.Conv)
		if mode != "wrapping" || op == "pow" {
			refuse("%s does not run on a GPU yet", ci.Conv)
		}
		id, _, _ := g.scalar(ci.ConvType)
		a, b := g.exprAs(ci.Args[0], ci.ConvType), g.exprAs(ci.Args[1], ci.ConvType)
		o := map[string]uint32{"add": opIAdd, "sub": opISub, "mul": opIMul}[op]
		return g.value(o, id, a, b)
	case checker.CallFunc, checker.CallMethod:
		if v, ok := g.vecCall(x, ci); ok {
			return v
		}
		if ci.Kind == checker.CallMethod {
			refuse("a method does not run on a GPU yet: call a function")
		}
	default:
		refuse("this call does not run on a GPU yet")
	}
	fn := ci.Fn
	if gpuAtomic(fn) {
		return g.atomic(fn.Name(), ci, x.At)
	}
	if fn != nil && fn.Builtin && fn.Pkg != nil && fn.Pkg.Path == "gpu" && fn.Recv == nil {
		switch fn.Name() {
		case "local_index", "group_index":
			// The index is the group's number times N plus the place in
			// it, along x, as the dispatch numbers them.
			i := g.value(opLoad, g.u64, g.inv)
			op := uint32(opUMod)
			if fn.Name() == "group_index" {
				op = opUDiv
			}
			return g.value(op, g.u64, i, g.m.constInt(g.u64, 64, uint64(g.group)))
		case "barrier":
			g.emit(opControlBarrier, g.c32(scopeWorkgroup), g.c32(scopeWorkgroup), g.c32(semanticsGroup))
			return 0
		}
	}
	if fn != nil && fn.Builtin && fn.Pkg != nil && fn.Recv == nil {
		switch {
		case fn.Pkg.Path == "math" && fn.Name() == "sqrt":
			t := g.typeOf(x)
			return g.soft("sqrt", t, g.exprAs(ci.Args[0], t))
		case fn.Pkg.Path == "math":
			refuse("math.%s does not run on a GPU yet: of math's builtins, sqrt alone is written to be correctly rounded there (docs/gpu.md); math.exp_f32 and math.log_f32 do run there, or run the kernel on gpu.cpu()", fn.Name())
		case fn.Pkg.Path == "gpu" && fn.Name() == "fast_div":
			t := g.typeOf(x)
			id, _, _ := g.scalar(t)
			return g.value(opFDiv, id, g.exprAs(ci.Args[0], t), g.exprAs(ci.Args[1], t))
		case fn.Pkg.Path == "gpu" && (fn.Name() == "fast_sqrt" || fn.Name() == "fast_exp" || fn.Name() == "fast_log"):
			t := g.typeOf(x)
			id, _, _ := g.scalar(t)
			if g.glsl == 0 {
				g.glsl = g.m.id()
				inst(&g.m.ext, opExtInstImport, append([]uint32{g.glsl}, str("GLSL.std.450")...)...)
			}
			op := map[string]uint32{"fast_sqrt": glslSqrt, "fast_exp": glslExp, "fast_log": glslLog}[fn.Name()]
			return g.value(opExtInst, id, g.glsl, op, g.exprAs(ci.Args[0], t))
		}
	}
	if fn == nil || fn.Builtin || fn.Decl == nil || fn.Decl.Body == nil {
		if fn != nil && fn.Pkg != nil && fn.Pkg.Path == "gpu" {
			refuse("gpu.%s does not run on a GPU", fn.Name())
		}
		refuse("a builtin does not run on a GPU yet")
	}
	var args []uint32
	for i, a := range ci.Args {
		if a == nil {
			refuse("a default argument does not run on a GPU yet")
		}
		args = append(args, g.exprAs(a, fn.Sig.Params[i].Type))
	}
	return g.callFunc(fn, args)
}

// convert emits x as t: an integer of another width or signedness,
// checked to fit unless truncated.
func (g *gen) convert(e ast.Expr, to types.Type, truncate bool, pos token.Pos) uint32 {
	return g.convertValue(g.expr(e), g.typeOf(e), to, truncate, pos)
}

// convertValue emits v, of type from, as to.
func (g *gen) convertValue(v uint32, from, to types.Type, truncate bool, pos token.Pos) uint32 {
	if isFloat(from) || isFloat(to) {
		return g.floatConvert(v, from, to, pos)
	}
	_, fb, fs := g.scalar(from)
	tid, tb, ts := g.scalar(to)
	if fb == 1 || tb == 1 {
		if fb == tb {
			return v
		}
		refuse("a conversion between bool and integer does not run on a GPU yet")
	}
	x := v
	if fb == 32 {
		conv := uint32(opUConvert)
		if fs {
			conv = opSConvert
		}
		x = g.value(conv, g.u64, v)
	}
	if !truncate {
		var bad uint32
		or := func(c uint32) {
			if bad == 0 {
				bad = c
			} else {
				bad = g.value(opLogicalOr, g.boolT, bad, c)
			}
		}
		zero := g.m.constInt(g.u64, 64, 0)
		if fs && !ts {
			or(g.value(opSLessThan, g.boolT, x, zero))
		}
		maxT := uint64(1)<<(tb-1) - 1
		if !ts {
			maxT = ^uint64(0) >> (64 - tb)
		}
		if tb < fb || (tb == fb && fs != ts) || (tb > fb && fs && !ts) {
			if fs && ts {
				or(g.value(opSGreaterThan, g.boolT, x, g.m.constInt(g.u64, 64, maxT)))
				minT := ^uint64(0) << (tb - 1)
				or(g.value(opSLessThan, g.boolT, x, g.m.constInt(g.u64, 64, minT)))
			} else if !(fs && !ts && tb >= fb) {
				or(g.value(opUGreaterThan, g.boolT, x, g.m.constInt(g.u64, 64, maxT)))
			}
		}
		if bad != 0 {
			g.check(bad, "value does not fit in conversion", pos)
		}
	}
	if tb == 32 {
		return g.value(opUConvert, tid, x)
	}
	return x
}

// floatConvert emits v as to, from or to a float: between floats and
// from an integer rounded once, as Vulkan does; from a float to an
// integer truncated toward zero, and checked to fit, a NaN fitting
// nothing.
func (g *gen) floatConvert(v uint32, from, to types.Type, pos token.Pos) uint32 {
	tid, tb, ts := g.scalar(to)
	fid, fb, fs := g.scalar(from)
	if fb == 1 || tb == 1 {
		refuse("a conversion between bool and float does not run on a GPU yet")
	}
	switch {
	case isFloat(from) && isFloat(to):
		if fb == tb {
			return v
		}
		return g.precise(opFConvert, tid, v)
	case isFloat(to):
		if fs {
			return g.precise(opConvertSToF, tid, v)
		}
		return g.precise(opConvertUToF, tid, v)
	}
	// In range when lo < v < hi, both exact in the float.
	var lo, hi float64
	if ts {
		lo, hi = -math.Ldexp(1, tb-1)-1, math.Ldexp(1, tb-1)
	} else {
		lo, hi = -1, math.Ldexp(1, tb)
	}
	k := func(x float64) uint32 {
		if fb == 32 {
			return g.m.constBits(fid, 32, uint64(math.Float32bits(float32(x))))
		}
		return g.m.constBits(fid, 64, math.Float64bits(x))
	}
	above := g.value(opFOrdGreaterThan, g.boolT, v, k(lo))
	if ts && float64(float32(lo)) != lo && fb == 32 {
		// -2^(w-1) - 1 is not an f32: test >= -2^(w-1).
		above = g.value(opFOrdGreaterThanEqual, g.boolT, v, k(-math.Ldexp(1, tb-1)))
	}
	if ts && fb == 64 && tb == 64 {
		above = g.value(opFOrdGreaterThanEqual, g.boolT, v, k(-math.Ldexp(1, 63)))
	}
	ok := g.value(opLogicalAnd, g.boolT, above, g.value(opFOrdLessThan, g.boolT, v, k(hi)))
	g.check(g.value(opLogicalNot, g.boolT, ok), "value does not fit in conversion", pos)
	if ts {
		return g.precise(opConvertFToS, tid, v)
	}
	return g.precise(opConvertFToU, tid, v)
}

// match emits a match on an integer, its arms tested in order, its
// value of type t stored at result.
func (g *gen) match(x *ast.MatchExpr, t types.Type, result uint32) {
	if x.Own || x.Mut || x.Type {
		refuse("this match does not run on a GPU yet")
	}
	st := g.typeOf(x.Subject)
	s := g.expr(x.Subject)
	_, bits, _ := g.scalar(st)
	var arms func(k int)
	arms = func(k int) {
		if k >= len(x.Arms) {
			return
		}
		a := x.Arms[k]
		if a.Guard != nil {
			refuse("a match guard does not run on a GPU yet")
		}
		body := func() {
			if v := g.info.Defs[a.Pattern]; v != nil {
				id, _, _ := g.scalar(v.Type)
				p := g.local(id)
				g.emit(opStore, p, s)
				g.fn.locals[v] = p
			}
			g.armExpr(a.Body, t, result)
		}
		var cond uint32
		switch p := a.Pattern.(type) {
		case *ast.WildcardPat, *ast.BindPat:
			body()
			return
		case *ast.LitPat:
			c, ok := g.constant(p.Lit, st)
			if !ok {
				refuse("this pattern does not run on a GPU yet")
			}
			if p.Neg {
				lit, _ := new(big.Int).SetString(strings.ReplaceAll(p.Lit.Lit, "_", ""), 0)
				id, _, _ := g.scalar(st)
				mask := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), uint(bits)), big.NewInt(1))
				c = g.m.constInt(id, bits, new(big.Int).And(new(big.Int).Neg(lit), mask).Uint64())
			}
			if bits == 1 {
				cond = g.value(opLogicalEqual, g.boolT, s, c)
			} else {
				cond = g.value(opIEqual, g.boolT, s, c)
			}
		default:
			refuse("this pattern does not run on a GPU yet: a match on a GPU tests numbers")
		}
		g.ifElse(cond, body, func() { arms(k + 1) })
	}
	arms(0)
}

// armExpr emits an arm's body, storing its value at result.
func (g *gen) armExpr(e ast.Expr, t types.Type, result uint32) {
	if b, ok := e.(*ast.BlockExpr); ok {
		g.arm(b.Block, t, result)
		return
	}
	v := g.exprAs(e, t)
	if result != 0 && v != 0 && !g.fn.terminated {
		g.emit(opStore, result, v)
	}
}
