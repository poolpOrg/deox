package cgen

// The LLVM backend, stage 1 (SPEC §10): user functions are emitted as
// LLVM IR, everything else stays C. The C unit (types, builtins,
// helpers, globals, the entry point) is generated as usual in bridge
// mode, where string literals and globals have external linkage and
// every C function the IR calls is reached through a bridge that takes
// aggregates by pointer and scalars as int64/double/pointer, so no C
// calling convention is ever reproduced in IR. Aggregates live in
// memory in the IR too: a value of struct, array, string or enum type
// is a pointer to an alloca laid out exactly as the C compiler lays
// out the C type, which the C unit asserts with _Static_assert.

import (
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// FramePointers returns the IR unit with every function it defines made
// to keep a frame pointer, which is what a profile-capable build
// (deox build -profile) walks stacks by: for IR the choice is an
// attribute of each function, not a flag of the compiler. The leaves
// privatize made internal are external again, as every function of a
// C backend -profile build is: clang inlines an internal function into
// its only caller, and the profile would put its time there.
func FramePointers(ll string) string {
	lines := strings.Split(ll, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "define internal ") && strings.Contains(line, " @ll_") {
			line = "define " + strings.TrimPrefix(line, "define internal ")
			lines[i] = line
		}
		// Whatever attributes the definition has already (noinline,
		// cold, inlinehint), before a debug location: one with any was
		// left without, kept no frame record, and a walk of the chain
		// from a function it called skipped its caller (#2182).
		if strings.HasPrefix(line, "define ") && strings.HasSuffix(line, " {") && !strings.Contains(line, `"frame-pointer"`) {
			at := len(line) - len(" {")
			if j := strings.Index(line, " !dbg "); j >= 0 {
				at = j
			}
			lines[i] = line[:at] + ` "frame-pointer"="all"` + line[at:]
		}
	}
	return strings.Join(lines, "\n")
}

// FrameRecords returns the IR unit with every function it defines that
// says nothing of frame pointers made to keep a frame record unless it
// is a leaf: what clang gives C by default on arm64, where a panic's
// trace follows the chain of records (runtime/deox.c, dx_bt_capture).
// IR says nothing unless told, and LLVM then keeps none, so the chain
// broke at the first function of the IR unit and the trace stopped
// there. The attribute goes before a debug location, where a define's
// attributes are written.
func FrameRecords(ll string) string {
	lines := strings.Split(ll, "\n")
	for i, line := range lines {
		if !strings.HasPrefix(line, "define ") || !strings.HasSuffix(line, " {") || strings.Contains(line, `"frame-pointer"`) {
			continue
		}
		at := len(line) - len(" {")
		if j := strings.Index(line, " !dbg "); j >= 0 {
			at = j
		}
		lines[i] = line[:at] + ` "frame-pointer"="non-leaf"` + line[at:]
	}
	return strings.Join(lines, "\n")
}

// ModuleFlags returns the IR unit with flags added to its
// !llvm.module.flags, each written as inside a flag's node
// (`i32 8, !"cf-protection-branch", i32 1`), in nodes numbered after
// the unit's own.
func ModuleFlags(ll string, flags []string) string {
	if len(flags) == 0 {
		return ll
	}
	next := 0
	for _, line := range strings.Split(ll, "\n") {
		if rest, ok := strings.CutPrefix(line, "!"); ok {
			if n, err := strconv.Atoi(rest[:max(strings.IndexByte(rest, ' '), 0)]); err == nil && n >= next {
				next = n + 1
			}
		}
	}
	var refs, nodes []string
	for i, f := range flags {
		refs = append(refs, fmt.Sprintf("!%d", next+i))
		nodes = append(nodes, fmt.Sprintf("!%d = !{%s}", next+i, f))
	}
	const list = "!llvm.module.flags = !{"
	lines := strings.Split(strings.TrimRight(ll, "\n"), "\n")
	found := false
	for i, line := range lines {
		if strings.HasPrefix(line, list) && strings.HasSuffix(line, "}") {
			sep := ", "
			if line == list+"}" {
				sep = ""
			}
			lines[i] = strings.TrimSuffix(line, "}") + sep + strings.Join(refs, ", ") + "}"
			found = true
		}
	}
	if !found {
		lines = append(lines, list+strings.Join(refs, ", ")+"}")
	}
	return strings.Join(append(lines, nodes...), "\n") + "\n"
}

// FunctionAttrs returns the IR unit with attrs, LLVM function
// attributes written as in a define ("no-builtin-sin"), added to every
// function it defines. clang inlines one function into another only
// when their attributes agree; what the C compiler's flags put on the
// C unit's functions, linked into the IR's module (cmd/deox,
// unitBitcode), goes on the IR's as well.
func FunctionAttrs(ll string, attrs []string) string {
	if len(attrs) == 0 {
		return ll
	}
	extra := " " + strings.Join(attrs, " ")
	lines := strings.Split(ll, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "define ") && strings.HasSuffix(line, " {") {
			// Before the metadata a debug build attaches (!dbg !2),
			// which ends the attributes.
			at := len(line) - len(" {")
			if m := strings.Index(line, " !"); m >= 0 {
				at = m
			}
			lines[i] = line[:at] + extra + line[at:]
		}
	}
	return strings.Join(lines, "\n")
}

// GenerateLLVM returns the C unit and the LLVM IR unit of a program.
func GenerateLLVM(info *checker.Info) (c string, ll string, err error) {
	return generateLLVM(info, false, nil)
}

// llEligible reports whether an instance is emitted as IR: a function
// with a body, generic in nothing, that is not a builtin or a C import.
// The methods generated C calls on a type's behalf (drop, equals,
// format, message, hash) stay C.
func (g *Gen) llEligible(fn *types.Func) bool {
	if fn.Builtin || fn.Extern != "" || fn.Decl == nil || fn.Decl.Body == nil {
		return false
	}
	if g.effects && (checker.DeclaredEffects(fn.Decl.Attrs) != 0 || checker.HasBound(fn)) {
		return false // entered through its C entry, its rounds counted in C (effects.go)
	}
	if fn.Recv != nil {
		switch fn.Name() {
		case "drop", "equals", "format", "message", "hash":
			return false
		}
	}
	if generic(fn) {
		return false
	}
	for _, am := range g.info.ArenaMakes {
		// An arena's make is built by the C generator (reflect.go).
		if am.Fn == fn.Decl {
			return false
		}
	}
	if g.kernelRunIn(fn) {
		// A dispatch is built by the C generator (kernel.go).
		return false
	}
	if checker.KernelWorkgroup(fn) > 0 {
		// gpu.local_index() and group_index() are the C generator's
		// (kernel.go).
		return false
	}
	return !g.llKeepsInC(fn)
}

type llGen struct {
	// tagTest is set while a tag test's subject is generated, which
	// records under a part of its own (own.go).
	tagTest bool
	g       *Gen
	// offerCall asks the next bridgeFor for a builtin's offering wrapper
	// (Gen.offerWrapper, #1992).
	offerCall bool
	funcs     strings.Builder
	decls     map[string]string // declared symbols, by name
	declList  []string
	consts    strings.Builder
	constN    int
	strs      map[string]string // private byte constants by text
	layouts   map[string]*llLayout
	bridges   map[string]string // bridge key -> name and IR signature
	// bridgeCalls counts the calls of each instance's bridge
	// (bridgeCall), whose marks unit() turns into alwaysinline where a
	// bridge has one.
	bridgeCalls map[string]int
	bridgeN     int
	errs        []string
	fn          *llFn
	// lastClosureBody is the IR body of the closure closureValue built last.
	lastClosureBody string
	// closureScrub says the closure body emitClosureBody writes next
	// holds a secret (closureScrubs): it marks, behind its C thunk's scrub.
	closureScrub bool
	sortN        int
	dbg          *llDebug // a debug build's metadata (llvmdebug.go)
	// meta is the metadata of a build without debug information: the
	// loop nodes of backEdge and the type-based alias classes of tbaa,
	// numbered from 0; metaIDs numbers each shared node once.
	meta    []string
	metaIDs map[string]int
	// leaves are the main package's leaves (staticFuncs) of a release
	// build, and thunks the C thunk of each, by C name: privatize makes
	// one internal to the IR unit when no C calls its thunk.
	leaves map[*types.Func]bool
	thunks map[string][2]string
}

func newLLGen(g *Gen) *llGen {
	return &llGen{g: g, decls: map[string]string{}, strs: map[string]string{}, layouts: map[string]*llLayout{}, bridges: map[string]string{}, bridgeCalls: map[string]int{}}
}

// bridgeMark is the mark a call of an instance's bridge carries after
// its arguments, which unit() replaces.
const bridgeMark = "\x01inline:"

// bridgeCall counts a call of name, an instance's bridge, and returns
// the mark that follows its arguments.
//
// A bridge's instance is C, in the C unit, which the IR unit links as
// bitcode in an optimised build (cmd/deox, unitBitcode): LLVM's
// inliner could take it there, but the bridge is external, so it has
// none of the bonus a function called once gets, and Map's insert or
// get is over its threshold. gcc, compiling the same instance static
// in the C backend's unit, inlines it into its one caller: hashmap's
// map calls were 7.6% of its instructions more under LLVM (#1656). So
// a bridge called once in the module is called alwaysinline, which
// costs no code, the bridge and its instance being small or inlined
// once; one called more than once is left to the inliner, where
// inlining every call grew a program's code by up to 2.8%. Where the
// C unit is not linked as bitcode the attribute names a declaration
// and does nothing.
func (l *llGen) bridgeCall(name string) string {
	l.bridgeCalls[name]++
	return bridgeMark + name + "\x01"
}

// bridgeInlines replaces the marks of bridgeCall in text: alwaysinline
// for a bridge called once, nothing for the rest.
func (l *llGen) bridgeInlines(text string) string {
	if !strings.Contains(text, bridgeMark) {
		return text
	}
	var pairs []string
	for name, n := range l.bridgeCalls {
		attr := ""
		if n == 1 {
			attr = " alwaysinline"
		}
		pairs = append(pairs, bridgeMark+name+"\x01", attr)
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

func (l *llGen) errorf(format string, args ...any) {
	l.errs = append(l.errs, "llvm: "+fmt.Sprintf(format, args...))
}

func (l *llGen) unit() string {
	var out strings.Builder
	out.WriteString("; generated by deox; do not edit\n\n")
	out.WriteString(l.consts.String())
	out.WriteString("\n")
	for _, name := range l.declList {
		out.WriteString(l.decls[name])
		out.WriteString("\n")
	}
	out.WriteString("\n")
	out.WriteString(l.bridgeInlines(l.funcs.String()))
	out.WriteString(l.dbgMetadata())
	for i, n := range l.meta {
		fmt.Fprintf(&out, "!%d = %s\n", i, n)
	}
	return out.String()
}

// backEdge closes the loop s by branching to its head. A loop the C
// backend marks DX_UNROLL_FULL (unroll.go) carries the same order
// here, as loop metadata: unrolled in full, a fixed-count loop over
// a few array elements keeps them in registers and its rounds are
// scheduled together, where the IR was a loop clang left alone. Not
// past llUnrollMaxTrips: Keccak's 24 rounds, unrolled in full, were a
// third slower than the loop clang unrolls by its own measure.
func (l *llGen) backEdge(s *ast.ForStmt, head string) {
	if n, _ := l.g.loopTrips(s); n > llUnrollMaxTrips || !l.g.unrolls(s) {
		l.emit("br label %%%s", head)
		return
	}
	const full = `!{!"llvm.loop.unroll.full"}`
	var id int
	if d := l.dbg; d != nil {
		if d.unrollFull == 0 {
			d.unrollFull = d.node(full)
		}
		id = d.reserve()
		d.nodes[id] = fmt.Sprintf("distinct !{!%d, !%d}", id, d.unrollFull)
	} else {
		f := l.metaNode(full)
		id = len(l.meta)
		l.meta = append(l.meta, fmt.Sprintf("distinct !{!%d, !%d}", id, f))
	}
	l.emit("br label %%%s, !llvm.loop !%d", head, id)
}

// metaNode is the number of a shared node of meta, added once.
func (l *llGen) metaNode(text string) int {
	if id, ok := l.metaIDs[text]; ok {
		return id
	}
	if l.metaIDs == nil {
		l.metaIDs = map[string]int{}
	}
	id := len(l.meta)
	l.meta = append(l.meta, text)
	l.metaIDs[text] = id
	return id
}

// tbaa is the access tag of one of two classes of memory that the IR
// says cannot be the same, so that the optimiser may keep a
// collection's items and length in registers across stores into its
// elements, as a C compiler does by C's own rules: "header" for the
// pointer and the length of a list, a slice or a string, read where
// one is indexed (indexPtr), and "element" for a load or a store of a
// scalar element through the pointer indexPtr made. An element that
// is a scalar holds no header, and a header is no scalar's element;
// every other access is untagged, which may be the same as any. The
// C unit's own tags have another root, and so say nothing to these.
// A debug build, which is not optimised, has none.
func (l *llGen) tbaa(class string) string {
	if l.dbg != nil {
		return ""
	}
	root := l.metaNode(`!{!"deox"}`)
	ty := l.metaNode(fmt.Sprintf(`!{!"%s", !%d, i64 0}`, class, root))
	return fmt.Sprintf(", !tbaa !%d", l.metaNode(fmt.Sprintf(`!{!%d, !%d, i64 0}`, ty, ty)))
}

// llUnrollMaxTrips is the longest loop backEdge orders unrolled.
const llUnrollMaxTrips = 16

// declare records an external declaration once.
func (l *llGen) declare(name, text string) {
	if _, ok := l.decls[name]; ok {
		return
	}
	l.decls[name] = text
	l.declList = append(l.declList, name)
}

// cstr returns a private constant holding s with a trailing NUL, as a ptr.
func (l *llGen) cstr(s string) string {
	if name, ok := l.strs[s]; ok {
		return name
	}
	l.constN++
	name := fmt.Sprintf("@.s%d", l.constN)
	var esc strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 32 && c < 127 && c != '"' && c != '\\' {
			esc.WriteByte(c)
		} else {
			fmt.Fprintf(&esc, "\\%02X", c)
		}
	}
	fmt.Fprintf(&l.consts, "%s = private unnamed_addr constant [%d x i8] c\"%s\\00\"\n", name, len(s)+1, esc.String())
	l.strs[s] = name
	return name
}

// ---------------------------------------------------------------------------
// Types and layout

// basicOf returns the underlying basic type, or nil.
func basicOf(t types.Type) *types.Basic {
	b, _ := types.Underlying(t).(*types.Basic)
	return b
}

// isScalar reports whether values of t travel in registers: numbers,
// bools, runes, raw pointers and handles. Everything else is memory.
func (l *llGen) isScalar(t types.Type) bool {
	if _, ok := l.g.optNiche(t); ok {
		return true
	}
	// Through a name, as types.IsScalar: a named handle type (type R =
	// shared T) travels as the handle (#2147), as a named C function
	// pointer (type T = extern "c" fn(...)) does.
	switch x := types.Underlying(t).(type) {
	case *types.Ptr, *types.Chan, *types.Ref:
		return true
	case *types.Signature:
		return x.Extern != ""
	}
	b := basicOf(t)
	if b == nil {
		return false
	}
	switch b.Kind {
	case types.String, types.Bytes, types.Never, types.Invalid:
		return false
	}
	return true
}

// scalar returns the register type of a scalar.
func (l *llGen) scalar(t types.Type) string {
	if _, ok := l.g.optNiche(t); ok {
		return "ptr"
	}
	switch x := types.Underlying(t).(type) {
	case *types.Ptr, *types.Chan, *types.Ref:
		return "ptr"
	case *types.Signature:
		if x.Extern != "" {
			return "ptr"
		}
	}
	b := basicOf(t)
	if b == nil {
		l.errorf("internal: %s is not a scalar", t)
		return "i64"
	}
	if b.IsUntyped() {
		return l.scalar(types.Default(b))
	}
	switch b.Kind {
	case types.Bool:
		return "i1"
	case types.I8, types.U8:
		return "i8"
	case types.I16, types.U16, types.F16, types.BF16:
		return "i16" // a 16-bit float is its bits (llvmhalf.go)
	case types.I32, types.U32, types.Rune:
		return "i32"
	case types.I128, types.U128:
		return "i128"
	case types.F32:
		return "float"
	case types.F64, types.Float:
		return "double"
	}
	return "i64"
}

// mem returns the memory type of a scalar: bool is a byte.
func (l *llGen) mem(t types.Type) string {
	s := l.scalar(t)
	if s == "i1" {
		return "i8"
	}
	return s
}

func isSignedKind(b *types.Basic) bool {
	switch b.Kind {
	case types.Int, types.Offset, types.I8, types.I16, types.I32, types.I64, types.I128, types.UntypedInt:
		return true
	}
	return false
}

func intBits(b *types.Basic) int {
	switch b.Kind {
	case types.I8, types.U8:
		return 8
	case types.I16, types.U16:
		return 16
	case types.I32, types.U32, types.Rune:
		return 32
	case types.I128, types.U128:
		return 128
	}
	return 64
}

func isFloatKind(b *types.Basic) bool {
	return b != nil && (b.Kind == types.F32 || b.IsDouble() || b.Kind == types.UntypedFloat)
}

type llField struct {
	name  string // the C field name, for the assertion
	off   int64
	typ   types.Type
	boxed bool // a pointer at off to the cell of typ (boxed_llvm.go)
}

// llLayout is the memory layout of a type as the C compiler lays out
// its C definition: sizes, alignment and field offsets.
type llLayout struct {
	size, align int64
	fields      []llField // structs, tuples, builtin records
	elem        *llLayout // arrays
	elemT       types.Type
	n           int64
	unionOff    int64                // enums with payloads
	variants    map[string][]llField // enum variant fields, by variant name
}

func roundUp(n, a int64) int64 { return (n + a - 1) / a * a }

func (l *llGen) scalarLayout(t types.Type) (int64, int64) {
	switch l.scalar(t) {
	case "i1", "i8":
		return 1, 1
	case "i16":
		return 2, 2
	case "i32", "float":
		return 4, 4
	case "i128":
		return 16, 16
	case "ptr":
		n := l.ptrBytes()
		return n, n
	}
	return 8, 8
}

// ptrBytes is the size of a pointer on the target: 8, or 4 on the
// 32-bit targets (docs/targets.md, step 6).
func (l *llGen) ptrBytes() int64 { return int64(l.g.info.Target.PointerBits() / 8) }

// intptr is the integer type of a pointer's width on the target.
func (l *llGen) intptr() string { return fmt.Sprintf("i%d", l.g.info.Target.PointerBits()) }

// sizeAlign is the alignment of a 64-bit number inside a struct:
// 8, or 4 on i386 (target.MaxScalarAlign).
func (l *llGen) sizeAlign() int64 {
	if a := l.g.info.Target.MaxScalarAlign(); a != 0 && a < 8 {
		return a
	}
	return 8
}

// memberAlign is the alignment of t as a struct's member: its own, but
// for a scalar on a target that aligns scalars inside structs to less
// (target.MaxScalarAlign: an i64 or a double to 4 on i386), as
// types.LayoutForABI lays the members out.
func (l *llGen) memberAlign(t types.Type) int64 {
	a := l.layoutOf(t).align
	if m := l.g.info.Target.MaxScalarAlign(); m != 0 && a > m && l.isScalar(t) {
		return m
	}
	return a
}

// hasInt128 reports whether the target's C compiler has __int128,
// which the bridges pass an i128 as: every 64-bit target, and wasm32.
func (l *llGen) hasInt128() bool {
	return l.g.info.Target.PointerBits() == 64 || l.g.info.Target.IsWasm()
}

// i128ByAddr stores v, an i128, in a slot of its own and returns the
// slot, which C reads as a dx_i128 or a dx_u128: the same 16 bytes,
// low word first, on a little-endian target.
func (l *llGen) i128ByAddr(v string) string {
	p := l.allocaPlain("i128", 16, "w128")
	l.emit("store i128 %s, ptr %s, align 16", v, p)
	return p
}

// strDataOff is offsetof(dx_strbuf, data): the header, the length and
// the capacity (sizes, aligned as the target aligns them in a struct),
// then the bytes. 32 on the 64-bit targets, 24 on the 32-bit ones
// (arm, wasm32, i386); the C unit checks it once.
func (l *llGen) strDataOff() int64 {
	off := roundUp(l.hdrSize(), l.sizeAlign()) + 16
	if _, ok := l.bridges["strdata"]; !ok {
		l.bridges["strdata"] = ""
		fmt.Fprintf(&l.g.funcs, "_Static_assert(offsetof(dx_strbuf, data) == %d, \"llvm layout: dx_strbuf.data\");\n", off)
	}
	return off
}

// lenOff is the offset of the first `size` after a pointer at 0, in a
// builtin record (types.Layout): a slice's len, a string's off, a
// List's len; the next one is 8 bytes on.
func (l *llGen) lenOff() int64 { return roundUp(l.ptrBytes(), l.sizeAlign()) }

// allocFn names the allocator's function name (dx_malloc, dx_free)
// as IR calls it: the hosted runtime's are inline wrappers (deox.h),
// reached through their _ext twins, and the freestanding runtime's,
// which wasi/wasm32 and none/ARCH build with, are functions.
func (l *llGen) allocFn(name string) string {
	if l.g.info.Target.FreeRuntime() {
		return name
	}
	return name + "_ext"
}

// freeStackFloor loads the lowest address a frame may reach on the
// freestanding runtime: dx_stack_limit and dx_stack_margin, added. It
// returns the sum.
func (l *llGen) freeStackFloor(emit func(string, ...any)) string {
	ip := l.intptr()
	l.declare("dx_stack_limit", "@dx_stack_limit = external hidden global "+ip)
	l.declare("dx_stack_margin", "@dx_stack_margin = external hidden constant "+ip)
	lim, mar, sum := l.tmp(), l.tmp(), l.tmp()
	emit("%s = load %s, ptr @dx_stack_limit", lim, ip)
	emit("%s = load %s, ptr @dx_stack_margin", mar, ip)
	emit("%s = add %s %s, %s", sum, ip, lim, mar)
	return sum
}

// stackCheck writes the prologue's check (SPEC §6.1) of the stack
// pointer, going on at label start: deox.h's
// DX_STACK_CHECK on a hosted target, the stack's mask and the strip
// check behind it, and deox_free.h's on wasi/wasm32 and none/ARCH,
// where the host sets the stack's limit and its margin is the one the
// runtime was compiled with (dx_stack_margin). emit and block write an
// instruction and start a block, so that the leaf's check, built as
// text, writes the same.
//
// The stack pointer is llvm.stacksave's, as the C backend's is
// __builtin_frame_address(0), not an alloca's address: an alloca whose
// address is taken is captured, and in the frame it captured every slot
// with it, which LLVM then kept in memory, stores the panic handler
// never reads included; and the strong stack protector guards every
// function with one (#1654).
func (l *llGen) stackCheck(start string, emit func(string, ...any), block func(string)) {
	ip := l.intptr()
	l.declare("dx_stack_overflow", "declare void @dx_stack_overflow()")
	l.declare("llvm.stacksave", "declare ptr @llvm.stacksave.p0()")
	sp, p, c := l.tmp(), l.tmp(), l.tmp()
	emit("%s = call ptr @llvm.stacksave.p0()", sp)
	emit("%s = ptrtoint ptr %s to %s", p, sp, ip)
	if l.g.info.Target.FreeRuntime() {
		floor := l.freeStackFloor(emit)
		emit("%s = icmp ult %s %s, %s", c, ip, p, floor)
		emit("br i1 %s, label %%stack.over, label %%%s", c, start)
	} else {
		// Hidden, as every runtime global the IR declares: the runtime is
		// linked into the same image, a program's or a library's, so
		// LLVM reads it directly and not through the GOT, an instruction
		// more in every prologue of a PIE; and a c-shared library loaded
		// beside another reaches its own runtime's (#1655).
		l.declare("dx_stack_mask", "@dx_stack_mask = external hidden global "+ip)
		// preserve_most where deox.h declares it so, on x86-64 and
		// arm64; an ordinary call on the 32-bit targets, where it is one.
		cc := ""
		if arch := l.g.info.Target.Resolve().Arch; arch == "amd64" || arch == "arm64" {
			cc = "preserve_mostcc "
		}
		l.declare("dx_stack_strip", "declare "+cc+"i32 @dx_stack_strip() cold nounwind readonly")
		// The stack pointer after the frame, masked to its place in its
		// stack, as deox.h's DX_STACK_CHECK: sound because no frame is
		// larger than half the margin, a larger one being split, its
		// body's frame checked by its wrapper before it exists (#2358).
		m, a := l.tmp(), l.tmp()
		emit("%s = load %s, ptr @dx_stack_mask", m, ip)
		emit("%s = and %s %s, %s", a, ip, p, m)
		emit("%s = icmp ult %s %s, 65536", c, ip, a)
		emit("br i1 %s, label %%stack.fail, label %%%s", c, start)
		block("stack.fail")
		// Zero when the stack pointer is only at a stride boundary of a
		// larger stack; every general register is kept across it (deox.h).
		strip, over := l.tmp(), l.tmp()
		emit("%s = call %si32 @dx_stack_strip()", strip, cc)
		emit("%s = icmp ne i32 %s, 0", over, strip)
		emit("br i1 %s, label %%stack.over, label %%%s", over, start)
	}
	block("stack.over")
	emit("call void @dx_stack_overflow()")
	emit("unreachable")
}

// littleEndianArch are the architectures known to be little-endian:
// every one the targets name (TestLLVMTagLittleEndian).
var littleEndianArch = map[string]bool{"386": true, "amd64": true, "arm": true, "arm64": true, "riscv32": true, "riscv64": true, "wasm32": true}

// storeTag writes the tag of t, an enum, at p. Where the union starts 8
// or 16 bytes in, the tag is stored with the padding after it as 64-bit
// words (every target is little-endian): a copy of the value reads its
// first 8 bytes as one load, which no 4-byte store forwards to, so a
// store of the tag alone stalled the copy of every enum value, an
// Option's too.
func (l *llGen) storeTag(t types.Type, tag int, p string) {
	l.storeTagV(t, fmt.Sprint(tag), p)
}

// storeTagV is storeTag of an i32 value, a register or a constant.
// Little-endian only: the wide store puts the tag in the low bytes,
// where every read of it loads an i32 at offset 0 (littleEndianArch).
func (l *llGen) storeTagV(t types.Type, tag, p string) {
	lo := l.layoutOf(t)
	if lo.unionOff < 8 {
		l.emit("store i32 %s, ptr %s", tag, p)
		return
	}
	if arch := l.g.info.Target.Resolve().Arch; !littleEndianArch[arch] {
		l.errorf("the llvm backend stores an enum's tag as a little-endian word, and %s is not known to be little-endian (littleEndianArch)", arch)
	}
	w := tag
	if _, err := strconv.Atoi(tag); err != nil {
		w = l.tmp()
		l.emit("%s = zext i32 %s to i64", w, tag)
	}
	l.emit("store i64 %s, ptr %s, align 8", w, p)
	if lo.unionOff >= 16 {
		l.emit("store i64 0, ptr %s, align 8", l.gep(p, 8))
	}
}

// layoutOf computes the layout of any type: types.LayoutOf's, which the
// checker reads too, in the backend's own form, asserted once per type
// in the C unit.
func (l *llGen) layoutOf(t types.Type) *llLayout {
	if l.isScalar(t) {
		s, a := l.scalarLayout(t)
		return &llLayout{size: s, align: a}
	}
	key := l.g.typeKey(t)
	if lo, ok := l.layouts[key]; ok {
		return lo
	}
	lo := &llLayout{}
	l.layouts[key] = lo
	tl, err := types.LayoutForABI(t, l.g.info.Target.PointerBits(), l.g.info.Target.MaxScalarAlign())
	if err != nil {
		l.errorf("the llvm backend cannot lay out %s: %v", t, err)
		lo.size, lo.align = 1, 1
		return lo
	}
	*lo = l.fromLayout(tl)
	l.g.funcs.WriteString(l.g.layoutAsserts(t, tl, "llvm layout"))
	// What the type holds is asserted too, once each: the C unit
	// checks every type the IR lays out, reached through a field or
	// not.
	for _, f := range tl.Fields {
		l.layoutOf(f.Type)
	}
	// Visiting a variant emits assertions for its payload types. Keep that
	// order stable too, not just the assertions of the enum itself.
	variants := make([]string, 0, len(tl.Variants))
	for name := range tl.Variants {
		variants = append(variants, name)
	}
	sort.Strings(variants)
	for _, name := range variants {
		for _, f := range tl.Variants[name] {
			l.layoutOf(f.Type)
		}
	}
	if tl.ElemT != nil {
		l.layoutOf(tl.ElemT)
	}
	return lo
}

// fromLayout converts a layout of types into the backend's.
func (l *llGen) fromLayout(tl *types.Layout) llLayout {
	fields := func(fs []types.FieldLayout) []llField {
		var out []llField
		for _, f := range fs {
			out = append(out, llField{name: f.Name, off: f.Off, typ: f.Type, boxed: f.Boxed})
		}
		return out
	}
	lo := llLayout{size: tl.Size, align: tl.Align, fields: fields(tl.Fields), elemT: tl.ElemT, n: tl.N, unionOff: tl.UnionOff}
	if tl.Elem != nil {
		el := l.fromLayout(tl.Elem)
		lo.elem = &el
	}
	if tl.Variants != nil {
		lo.variants = map[string][]llField{}
		for name, fs := range tl.Variants {
			lo.variants[name] = fields(fs)
		}
	}
	return lo
}

// ---------------------------------------------------------------------------
// Bridges: C wrappers with a convention the IR can call.

// bridgeScalarC maps a scalar type to the C type a bridge takes or
// returns for it, and the IR type on the other side.
func (l *llGen) bridgeScalar(t types.Type) (cT, irT string) {
	switch l.scalar(t) {
	case "double", "float":
		return "double", "double"
	case "ptr":
		return "void *", "ptr"
	case "i128":
		// Too wide for the 64-bit register the other integers ride in:
		// C's __int128 and the IR's i128 are passed alike. A 32-bit C
		// compiler has no __int128, and dx_i128 is a struct there,
		// which C passes as an i128 is not.
		if !l.hasInt128() {
			l.errorf("the LLVM backend does not pass a 128-bit integer to C on %s yet: build with the C backend (docs/microcontrollers.md, open questions)", l.g.info.Target)
		}
		if b := basicOf(t); b != nil && isSignedKind(b) {
			return "__int128", "i128"
		}
		return "unsigned __int128", "i128"
	}
	if b := basicOf(t); b != nil && !isSignedKind(b) && b.Kind != types.Bool {
		return "uint64_t", "i64"
	}
	return "int64_t", "i64"
}

// fromBridge is v, a bridge's scalar carrying a value of t, as t's C
// type: a 16-bit float is a struct in C (docs/f16.md), which no cast
// reaches.
func (l *llGen) fromBridge(t types.Type, v string) string {
	ct := l.g.cType(t)
	if b := basicOf(t); b != nil && b.IsHalf() {
		return fmt.Sprintf("((%s){ (uint16_t)(%s) })", ct, v)
	}
	if pt, ok := l.g.optNiche(t); ok && types.IsRecordNiche(pt) {
		// An Option of a one-pointer handle is that handle's struct
		// in C, and its pointer here (#1687).
		return fmt.Sprintf("((%s){ .p = (void *)(%s) })", ct, v)
	}
	return fmt.Sprintf("(%s)%s", ct, v)
}

// toBridge is v, a C value of t, as cT, the bridge's scalar for t.
func (l *llGen) toBridge(t types.Type, cT, v string) string {
	if b := basicOf(t); b != nil && b.IsHalf() {
		return fmt.Sprintf("(%s)(%s).bits", cT, v)
	}
	if pt, ok := l.g.optNiche(t); ok && types.IsRecordNiche(pt) {
		return fmt.Sprintf("(%s)(%s).p", cT, v)
	}
	return fmt.Sprintf("(%s)%s", cT, v)
}

// bridgeCopySink, when set by a test (TestBridgeCopies), is told each
// argument or result a bridge passes by value whose type holds a secret
// in an aggregate over ptrThreshold, a copy the C compiler makes in the
// bridge's frame: the callee, what it is ("recv", "param" or
// "result"), the type, its size, and whether the IR caller scrubs. One
// whose caller does not lies above the scrub of the entry it calls
// (#2395).
var bridgeCopySink func(callee, what, typ string, size int64, callerScrubs bool)

// bridgeFor returns the bridge of a C function instance: its name and
// the IR argument types in order (aggregate result first, as a ptr).
//
// From a function that holds secrets, the bridge of one that does too
// calls its NAME_sb, which does not scrub (scrub.go).
func (l *llGen) bridgeFor(inst *fnInst) (name string, irParams []string, irRet string) {
	callee := inst.name
	if l.fn != nil && l.fn.scrub && l.g.scrubs(inst) {
		callee += "_sb"
	}
	if l.offerCall {
		l.offerCall = false
		callee = l.g.offerWrapper(inst, callee)
	}
	key := "inst:" + callee
	if b, ok := l.bridges[key]; ok {
		parts := strings.Split(b, "|")
		return parts[0], strings.Split(parts[1], ","), parts[2]
	}
	sig := inst.sig
	l.bridgeN++
	name = fmt.Sprintf("dxb_%d_%s", l.bridgeN, callee)
	var cParams, cArgs []string
	irRet = "void"
	if sig.Result != nil && !isUnit(sig.Result) && !isNeverT(sig.Result) {
		if l.isScalar(sig.Result) {
			cT, irT := l.bridgeScalar(sig.Result)
			irRet = irT
			_ = cT
		} else {
			cParams = append(cParams, fmt.Sprintf("%s *out", l.g.cType(sig.Result)))
			irParams = append(irParams, "ptr")
		}
	}
	copied := func(what string, t types.Type) {
		if bridgeCopySink == nil {
			return
		}
		if st := l.g.subst(t); types.StoresSecret(st) && sizeAtLeast(st) > ptrThreshold {
			bridgeCopySink(callee, what, l.g.mangle(st), sizeAtLeast(st), l.fn != nil && l.fn.scrub)
		}
	}
	if sig.Result != nil && !isUnit(sig.Result) && !isNeverT(sig.Result) && !l.isScalar(sig.Result) {
		copied("result", sig.Result)
	}
	add := func(p *types.Param, cname string) {
		ct := l.g.cType(p.Type)
		what := "param"
		if cname == "self" {
			what = "recv"
		}
		switch {
		case p.Mode == ast.Mut:
			cParams = append(cParams, fmt.Sprintf("%s *%s", ct, cname))
			irParams = append(irParams, "ptr")
			cArgs = append(cArgs, cname)
		case !l.isScalar(p.Type) && l.g.byPtr(inst, p):
			// Taken by address (conv.go): the pointer handed on, no
			// copy in this frame, which may lie above the callee's
			// scrub (#2395).
			cParams = append(cParams, fmt.Sprintf("%s const *%s", ct, cname))
			irParams = append(irParams, "ptr")
			cArgs = append(cArgs, fmt.Sprintf("(%s *)%s", ct, cname))
		case !l.isScalar(p.Type):
			copied(what, p.Type)
			cParams = append(cParams, fmt.Sprintf("%s const *%s", ct, cname))
			irParams = append(irParams, "ptr")
			cArgs = append(cArgs, "*"+cname)
		default:
			cT, irT := l.bridgeScalar(p.Type)
			cParams = append(cParams, fmt.Sprintf("%s %s", cT, cname))
			irParams = append(irParams, irT)
			cArgs = append(cArgs, l.fromBridge(p.Type, cname))
		}
	}
	if sig.Recv != nil {
		add(sig.Recv, "self")
	}
	for i, p := range sig.Params {
		add(p, fmt.Sprintf("a%d", i))
	}
	call := fmt.Sprintf("%s(%s)", callee, strings.Join(cArgs, ", "))
	callTo := ""
	if inst.fn != nil && isAsmFunc(inst.fn) {
		// The program's own code, called where the caller runs (asmfunc.go).
		call = asmDirectCall(inst, cArgs)
	} else if inst.fn != nil && inst.fn.Extern != "" && inst.fn.Extern != "js" {
		// A C function runs on the thread's stack, through the wrapper
		// of its pointer type (SPEC §6.1). A JavaScript import is called
		// as the C backend calls it, directly (js.go).
		es := *sig
		es.Extern = inst.fn.Extern
		call = fmt.Sprintf("%s_call(%s)", l.g.ensureType(&es), strings.Join(append([]string{inst.name}, cArgs...), ", "))
		if !es.Variadic && es.Result != nil && types.StoresSecret(l.g.subst(es.Result)) && !l.isScalar(sig.Result) {
			// A result that holds a secret is written through out by
			// the helper itself, with no copy in this bridge's frame
			// (gen.go, NAME_call_to, #1811).
			callTo = fmt.Sprintf("%s_call_to(out, %s);", l.g.ensureType(&es), strings.Join(append([]string{inst.name}, cArgs...), ", "))
		}
	}
	ps := strings.Join(cParams, ", ")
	if ps == "" {
		ps = "void"
	}
	var body string
	switch {
	case sig.Result == nil || isUnit(sig.Result) || isNeverT(sig.Result):
		body = call + ";"
	case l.isScalar(sig.Result):
		cT, _ := l.bridgeScalar(sig.Result)
		body = "return " + l.toBridge(sig.Result, cT, call) + ";"
	case callTo != "":
		body = callTo
	default:
		body = "*out = " + call + ";"
	}
	cRet := "void"
	if irRet != "void" {
		cRet, _ = l.bridgeScalar(sig.Result)
	}
	fmt.Fprintf(&l.g.funcs, "%s %s(%s) { %s }\n", cRet, name, ps, body)
	l.declare(name, fmt.Sprintf("declare %s @%s(%s)", irRet, name, strings.Join(irParams, ", ")))
	l.bridges[key] = name + "|" + strings.Join(irParams, ",") + "|" + irRet
	return name, irParams, irRet
}

// rtBridge emits a hand-written bridge over a runtime function once.
func (l *llGen) rtBridge(name, cText, irDecl string) string {
	if _, ok := l.bridges["rt:"+name]; ok {
		return name
	}
	l.bridges["rt:"+name] = name
	l.g.funcs.WriteString(cText + "\n")
	l.declare(name, irDecl)
	return name
}

// dropBridge returns the bridge dropping a value of t in place, or "".
func (l *llGen) dropBridge(t types.Type) string {
	fn := l.g.dropFn(t)
	if fn == "" {
		return ""
	}
	name := "dxb_drop_" + fn
	if _, ok := l.bridges["drop:"+fn]; ok {
		return name
	}
	l.bridges["drop:"+fn] = name
	fmt.Fprintf(&l.g.funcs, "void %s(%s *p) { %s(p); }\n", name, l.g.cType(t), fn)
	l.declare(name, fmt.Sprintf("declare void @%s(ptr)", name))
	return name
}

// noteMoved counts a move of a cycle-candidate value as the C backend's
// Gen.noteMoved does (#1992).
func (l *llGen) noteMoved(v llVal) {
	if v.t == nil || !l.g.canCycle(v.t) || l.g.offerDepth == 0 {
		return
	}
	l.g.moved++
}

// poll runs a collection an offer asked for (dx_cbox_poll, #1992).
func (l *llGen) poll() {
	l.declare("dx_cbox_poll", "declare void @dx_cbox_poll()")
	l.emit("call void @dx_cbox_poll()")
}

// offerAt offers the cycle-candidate boxes of the value of type t at p,
// stored there just now, to the collector (dx_cbox_offer, #1992):
// through a bridge to the type's trace helper.
func (l *llGen) offerAt(t types.Type, p string) {
	if !l.g.canCycle(t) {
		return
	}
	trace := l.g.traceFn(t)
	name := "dxb_offer_" + trace
	if _, ok := l.bridges["offer:"+trace]; !ok {
		l.bridges["offer:"+trace] = name
		fmt.Fprintf(&l.g.funcs, "void %s(%s *p) { %s(p, %s, NULL); }\n", name, l.g.cType(t), trace, l.g.offerVisit())
		l.declare(name, fmt.Sprintf("declare void @%s(ptr)", name))
	}
	l.emit("call void @%s(ptr %s)", name, p)
}

// zeroInit stores t's default value at p: zero bits, or, where t holds a
// string or an Option with a tag, the C backend's value through a
// bridge (zeroNeedsInit).
func (l *llGen) zeroInit(p string, t types.Type) {
	if !l.g.zeroNeedsInit(t) {
		l.memzero(p, t)
		return
	}
	name := "dxb_zero_" + l.g.mangle(t)
	if _, ok := l.bridges["zero:"+name]; !ok {
		l.bridges["zero:"+name] = name
		fmt.Fprintf(&l.g.funcs, "void %s(%s *p) { *p = %s; }\n", name, l.g.cType(t), l.g.zeroValue(t))
		l.declare(name, fmt.Sprintf("declare void @%s(ptr)", name))
	}
	l.emit("call void @%s(ptr %s)", name, p)
}

// copyBridge returns the bridge copying a value of t: out, in.
func (l *llGen) copyBridge(t types.Type) string {
	fn := l.g.copyFn(t)
	name := "dxb_copy_" + fn
	if _, ok := l.bridges["copy:"+fn]; ok {
		return name
	}
	l.bridges["copy:"+fn] = name
	ct := l.g.cType(t)
	fmt.Fprintf(&l.g.funcs, "void %s(%s *out, %s const *in) { *out = %s(in); }\n", name, ct, ct, fn)
	l.declare(name, fmt.Sprintf("declare void @%s(ptr, ptr)", name))
	return name
}

// ---------------------------------------------------------------------------
// Functions

type llVal struct {
	t     types.Type
	v     string  // the SSA value of a scalar, or the pointer of an aggregate
	tmp   *llTemp // an owned temporary this statement must drop unless consumed
	place bool    // v points at storage that outlives the expression
	part  *llPart // a field read out of an owned temporary
}

// llPart says that a value is a field inside an owned temporary: the
// temporary, and each selection made on the way down. Consuming the
// value takes the temporary apart (consume).
type llPart struct {
	tmp   *llTemp
	off   int64 // where the value lies inside the temporary
	steps []llStep
}

// llStep is one selection on the way down: the fields beside the one
// selected that own something, each with its address. The address is
// computed in the entry block, from the temporary's own, so that it is
// at hand wherever the field is dropped: at the end of the statement,
// in the scope that keeps it (keepTemps), in the panic handler.
type llStep struct {
	rest []llTemp
}

type llTemp struct {
	ptr     string
	t       types.Type
	live    bool
	cond    string // when set, an i8 flag: dropped only if it was built
	adopted bool   // a variable took the memory: not recycled with the statement
	scratch bool   // memory with nothing to drop (a literal, a builder), recycled with the statement
	dropFn  string // a bridge that drops what is not a value of the program's (an f-string's builder)
	// wipe, when not 0, is the size of a moved value's bytes in ptr:
	// overwritten with zeros where the statement ends, the value gone
	// where it was moved (moveWiped).
	wipe int64
	// result says the temporary is a call's result slot whose type
	// holds a secret and has nothing to drop (resultVal, #1624): an if
	// let's subject keeps it to the scope's end (keepTemps).
	result bool
}

type llVar struct {
	t        types.Type
	ptr      string
	owned    bool
	live     string // an i8 alloca: 1 while the variable holds a value to drop
	ownsSlot bool   // ptr is an alloca of its own, recycled when the scope ends
	wipe     bool   // a local holding secrets, overwritten with zeros when its scope ends (wipesLocal)
}

type llScope struct {
	items []llCleanup
	// keep are the slots of a @ct_test function's variables declared in
	// the scope, kept where it ends (ctKeep, #1896).
	keep []string
}

type llLoop struct {
	brk, cont string
	depth     int
	label     string
	// temps is len(fn.outer) when the loop began: the lists above it
	// belong to statements inside the loop, which a break leaves.
	temps int
}

type llFn struct {
	inst        *fnInst
	ctSink      bool            // a @ct_test: what it discards and its variables are kept (#1896)
	elemPtrs    map[string]bool // the pointers indexPtr made to a scalar element (tbaa)
	leafNeed    int             // for a function that may go unchecked: its stack bound (leaf.go)
	noPanic     bool            // reached from a @nopanic function: no check, no pad (nopanic.go)
	inlineExits bool            // nothing below it unwinds: onexits run at the exits alone, with no frame slot and no pad (leaf.go)
	scrub       bool            // holds secrets: marks the stack, behind a scrubbing entry (scrub.go)
	subject     bool            // consuming a match's subject, whose bindings take the payloads in place (moveWiped)
	attrs       string          // function attributes, after the parameters
	entry       strings.Builder
	body        strings.Builder
	n           int
	blockN      int
	vars        map[*types.Var]*llVar
	scopes      []*llScope
	xlScope     map[any]*llScope            // where each binding keeps its run-time borrows (xlHold)
	xlTemps     map[checker.XlOp][]llXlTemp // the borrows counted for each operation until it is evaluated
	placing     int                         // inside place(): the address of something that may be changed
	reading     int                         // inside exprBase() on its own: the address of something only read
	uniq        map[string]int              // lists made their own before the loops being emitted (hoist.go)
	loops       []llLoop
	term        bool
	retT        types.Type
	retOut      string
	// outFor is the call a return statement is writing, whose result
	// goes straight into retOut (resultSlot).
	outFor      ast.Expr
	retIR       string              // the IR type a scalar result is returned as (widened in closure bodies)
	retBorrow   bool                // the result is a borrow: returned as bits, never consumed
	borrowRes   map[string]string   // result slots that may receive a borrow, and the i8 flag set when a branch stores a value it owns instead
	pool        map[string][]string // free allocas by shape, for statement temporaries and scoped variables
	slotKey     map[string]string   // the shape of every alloca handed out
	frameSize   int64               // the frame: every alloca is a slot in it, after the pad
	slots       []llSlot            // the slots, by name
	all         []llCleanup         // every cleanup ever registered, for the panic handler
	reloads     []llReload          // pointers the handler reloads from the frame
	derived     []llDerived         // pointers the handler recomputes
	handler     bool                // this is a panic handler: allocas are its own
	errExit     bool                // set while emitting an exit through an error: the errdefers run
	hasErrDefer bool
	deferVars   map[*types.Var]bool // variables a deferred statement mentions: the handler reaches them
	temps       []*llTemp
	// holdOn is set while an operand is stored or consumed into a value
	// being built, with an operand after it that may leave the statement
	// early: consume then keeps what it took on the statement's temps,
	// under a flag in holds, until releaseHolds (earlyexit.go).
	holdOn bool
	holds  []*llTemp
	// holdArg is set while an argument is made whose own parameter
	// takes it, with an argument after it that may leave early.
	holdArg bool
	outer   [][]*llTemp // the lists of the enclosing statements, pending
	dead    bool        // the open block is unreachable code after an exit and has no terminator yet
}

func (l *llGen) emit(format string, args ...any) {
	fmt.Fprintf(&l.fn.body, "\t"+format+l.dbgSuffix(format)+"\n", args...)
}

func (l *llGen) tmp() string {
	l.fn.n++
	return fmt.Sprintf("%%t%d", l.fn.n)
}

func (l *llGen) label(base string) string {
	l.fn.blockN++
	return fmt.Sprintf("%s%d", base, l.fn.blockN)
}

// block starts a new basic block, closing a dead one first.
func (l *llGen) block(name string) {
	if l.fn.dead {
		l.fn.body.WriteString("\tunreachable\n")
		l.fn.dead = false
	}
	fmt.Fprintf(&l.fn.body, "%s:\n", name)
	l.fn.term = false
}

// deadBlock opens a block for whatever follows an exit; it is closed
// with unreachable when the next real block starts.
func (l *llGen) deadBlock(base string) {
	l.fn.term = true
	l.block(l.label(base))
	l.fn.term = true
	l.fn.dead = true
}

// alloca reserves a slot of the frame in the entry block, reusing one
// of the same shape that a finished statement or scope gave back. The
// frame is what the panic handler reads: flags, saved pointers, owned
// values and what a defer mentions. Everything else is a plain alloca
// (allocaPlain) that the optimiser keeps in registers.
func (l *llGen) alloca(ty string, align int64, what string) string {
	key := fmt.Sprintf("%s/%d", ty, align)
	if l.fn.slotKey == nil {
		l.fn.pool = map[string][]string{}
		l.fn.slotKey = map[string]string{}
	}
	if l.fn.handler {
		return l.allocaPlain(ty, align, what)
	}
	if free := l.fn.pool[key]; len(free) > 0 {
		name := free[len(free)-1]
		l.fn.pool[key] = free[:len(free)-1]
		l.fn.slotKey[name] = key
		return name
	}
	l.fn.n++
	name := fmt.Sprintf("%%%s.%d", what, l.fn.n)
	l.fn.slotKey[name] = key
	// A slot of the frame, which the panic handler can reach.
	off := roundUp(l.fn.frameSize, align)
	l.fn.frameSize = off + irTypeSize(ty)
	l.fn.slots = append(l.fn.slots, llSlot{name: name, off: off, flag: ty == "i8"})
	fmt.Fprintf(&l.fn.entry, "\t%s = getelementptr inbounds i8, ptr %%frame, i64 %d\n", name, off)
	return name
}

// recycle gives an alloca back to the pool once nothing reads it: a
// slot is given back once, whoever asks.
func (l *llGen) recycle(name string) {
	key, ok := l.fn.slotKey[name]
	if !ok {
		return
	}
	delete(l.fn.slotKey, name)
	l.fn.pool[key] = append(l.fn.pool[key], name)
}

// allocaPlain reserves memory the handler never reads.
func (l *llGen) allocaPlain(ty string, align int64, what string) string {
	l.fn.n++
	name := fmt.Sprintf("%%%s.%d", what, l.fn.n)
	fmt.Fprintf(&l.fn.entry, "\t%s = alloca %s, align %d\n", name, ty, align)
	return name
}

// allocaFor reserves memory for a value of t: a frame slot for an
// aggregate, a plain alloca for a scalar.
func (l *llGen) allocaFor(t types.Type, what string) string {
	if l.isScalar(t) {
		_, a := l.scalarLayout(t)
		return l.allocaPlain(l.mem(t), a, what)
	}
	lo := l.layoutOf(t)
	if lanesOnly(t) || (isTrivial(t) && !types.StoresSecret(t) && len(l.fn.deferVars) == 0) {
		// Vectors, and any aggregate with nothing to drop and no
		// secret, which the panic handler never reads: kept out of the
		// frame, where LLVM could not hold them in registers once a
		// panic's message or a pad makes the frame escape (llvmsimd.go,
		// #1612). A secret stays in the frame, where the wipes and the
		// scrub expect it. So does everything in a function with a
		// defer or an onexit, whose handler reaches what it names, a
		// variable or the place a binding of it borrows from.
		return l.allocaPlain(fmt.Sprintf("[%d x i8]", lo.size), lo.align, what)
	}
	return l.alloca(fmt.Sprintf("[%d x i8]", lo.size), lo.align, what)
}

// allocaVar reserves memory for a variable: in the frame when the
// handler must reach it, as an owned handle it drops or a variable a
// defer mentions.
func (l *llGen) allocaVar(t types.Type, v *types.Var, what string) string {
	if l.isScalar(t) && (!isTrivial(t) || (v != nil && l.fn.deferVars[v])) {
		_, a := l.scalarLayout(t)
		return l.alloca(l.mem(t), a, what)
	}
	if v != nil && l.fn.deferVars[v] && !l.isScalar(t) {
		// A defer's, which the handler reaches: in the frame.
		lo := l.layoutOf(t)
		return l.alloca(fmt.Sprintf("[%d x i8]", lo.size), lo.align, what)
	}
	return l.allocaFor(t, what)
}

// paramIR gives the IR type of a parameter: pointers for mut and for
// every aggregate, registers for scalars.
func (l *llGen) paramIR(p *types.Param) string {
	if p.Mode == ast.Mut || !l.isScalar(p.Type) {
		return "ptr"
	}
	return l.scalar(p.Type)
}

func (l *llGen) emitFunc(inst *fnInst) {
	fn := l.newFn(inst, inst.sig.Result)
	fn.retBorrow = inst.sig.ResultBorrow
	fn.ctSink = l.g.isCtTest(inst.fn)
	l.fn = fn
	d := inst.fn.Decl
	sig := inst.sig
	var params []string
	ret := "void"
	if sig.Result != nil && !isUnit(sig.Result) && !isNeverT(sig.Result) {
		if l.isScalar(sig.Result) {
			ret = l.scalar(sig.Result)
			fn.retIR = ret
		} else {
			fn.retOut = "%ret.out"
			// noalias: every caller passes a slot of its own, a fresh
			// alloca or a let's adopted one, or its own %ret.out for a
			// call it returns, which no argument reaches (#1624).
			params = append(params, "ptr noalias %ret.out")
		}
	}
	// The stack check of every prologue (SPEC §6.1), but for a leaf
	// that runs in its caller's margin: the C backend's decision, by
	// the same predicate (leaf.go).
	if l.g.noPanicFn(inst.fn) {
		// Its callers check its bound; nothing below it unwinds.
		fn.noPanic = true
		fn.inlineExits = true
		l.emit("br label %%start")
	} else if l.g.uncheckedLeaf(inst) {
		// Decided again once the frame is known (assemble).
		fn.leafNeed, _ = l.g.leafNeed(inst.fn)
		fn.inlineExits = true
		l.emit("@LEAF@")
	} else {
		l.stackCheck("start", l.emit, l.block)
	}
	if !fn.inlineExits {
		// What a deferred statement reads lives in the frame, where
		// the handler finds it (leaf.go).
		fn.deferVars = l.g.deferVars(d.Body)
	}
	l.block("start")
	if l.g.scrubs(inst) {
		fn.scrub = true
		if l.g.scrubMarks(inst) {
			l.scrubMark()
		}
	}
	l.emit("@PUSH@")
	l.pushScope()
	bind := func(v *types.Var, p *types.Param, name string) {
		attrs := ""
		if p.Mode == ast.Borrow && !l.isScalar(l.g.subst(p.Type)) {
			// A borrowed aggregate, by address. readonly: the function
			// never writes through the pointer, a borrowed parameter
			// being immutable and never dropped. noalias: the memory
			// is not written through any other pointer while the
			// function runs, which is the borrow rule (SPEC §2.9: no
			// operand, mut parameter or closure of the call may
			// change what an argument was read from; a package-level
			// var is passed as a copy; a change through a second
			// handle traps before it is made). Not nocapture: the
			// function saves the pointer in its frame for its panic
			// handler, which the runtime reaches.
			attrs = " noalias readonly"
		}
		params = append(params, fmt.Sprintf("%s%s %%%s", l.paramIR(p), attrs, name))
		if v == nil {
			return
		}
		lv := &llVar{t: l.g.subst(v.Type)}
		switch {
		case p.Mode == ast.Mut:
			lv.ptr = "%" + name
			l.savePtr(lv.ptr)
		case !l.isScalar(lv.t):
			lv.ptr = "%" + name
			l.savePtr(lv.ptr)
			if p.Mode == ast.Own && !isTrivial(lv.t) {
				lv.owned = true
				lv.live = l.alloca("i8", 1, name+".live")
				l.emit("store i8 1, ptr %s", lv.live)
			}
		default:
			lv.ptr = l.allocaVar(lv.t, v, name)
			l.store(lv.t, lv.ptr, "%"+name)
			if p.Mode == ast.Own && !isTrivial(lv.t) {
				// An owned handle is dropped at exit like any variable.
				lv.owned = true
				lv.live = l.alloca("i8", 1, name+".live")
				l.emit("store i8 1, ptr %s", lv.live)
			}
		}
		fn.vars[v] = lv
		l.dbgVar(v, lv, true)
		l.scopeAdd(lv)
	}
	if sig.Recv != nil {
		bind(l.g.info.Defs[d.Receiver], sig.Recv, "self")
	}
	for i, p := range sig.Params {
		bind(l.g.info.Defs[d.Params[i]], p, "p_"+sanitize(p.Name))
	}
	l.stmts(d.Body.Stmts)
	if !fn.term {
		l.popScope()
		if ret == "void" {
			l.ret("ret void")
		} else {
			l.emit("unreachable")
		}
	} else {
		fn.scopes = fn.scopes[:len(fn.scopes)-1]
		if fn.dead {
			fn.body.WriteString("\tunreachable\n")
		}
	}
	// @inline and @cold, as the C backend spells them (inlineAttrC).
	switch {
	case fnAttr(inst.fn, "inline") && l.g.debug:
		// A debug build inlines nothing here, so that every function of
		// the source has its frame in a trace. The C backend cannot do
		// the same: its debug unit is its release unit plus line
		// directives, and there @inline is always_inline.
	case fnAttr(inst.fn, "inline") && !l.g.recursive(inst.fn):
		l.fn.attrs = " alwaysinline"
	case fnAttr(inst.fn, "inline"):
		l.fn.attrs = " inlinehint"
	case fnAttr(inst.fn, "cold"):
		l.fn.attrs = " cold noinline"
	case fnAttr(inst.fn, "noinline"):
		l.fn.attrs = " noinline"
	}
	if l.g.mayPark(inst.fn) {
		// As the C backend's DX_NO_SIBCALL (mayPark).
		l.fn.attrs += ` "disable-tail-calls"="true"`
	}
	l.assemble(ret, "ll_"+inst.name, params, "")
	l.fn = nil
}

// thunkScalar is the C type a thunk declares an IR function's scalar
// parameter or result with: its own, but a 16-bit float's bits, which
// the IR takes as an i16, where C's is a struct that i386 returns
// through memory. A 128-bit integer, a struct where C has no __int128,
// is refused there, as a bridge refuses it (bridgeScalar).
func (l *llGen) thunkScalar(t types.Type) string {
	if b := basicOf(t); b != nil && b.IsHalf() {
		return "uint16_t"
	}
	if l.scalar(t) == "i128" && !l.hasInt128() {
		l.errorf("the LLVM backend does not pass a 128-bit integer between C and IR on %s yet: build with the C backend (docs/microcontrollers.md, open questions)", l.g.info.Target)
	}
	return l.g.cType(t)
}

// toThunk is name, a C value of t, as thunkScalar declares it.
func (l *llGen) toThunk(t types.Type, name string) string {
	if b := basicOf(t); b != nil && b.IsHalf() {
		return name + ".bits"
	}
	return name
}

// fromThunk is v, of thunkScalar's type, as t's C type.
func (l *llGen) fromThunk(t types.Type, v string) string {
	if b := basicOf(t); b != nil && b.IsHalf() {
		return fmt.Sprintf("((%s){ %s })", l.g.cType(t), v)
	}
	return v
}

// cThunkFor emits the C face of an IR function: a prototype of the IR
// body and a static C function under the instance's name with the C
// convention, so generated C calls it without knowing.
func (l *llGen) cThunkFor(inst *fnInst) {
	sig := inst.sig
	var irParams, args []string
	hasAgg := sig.Result != nil && !isUnit(sig.Result) && !isNeverT(sig.Result) && !l.isScalar(sig.Result)
	if hasAgg {
		irParams = append(irParams, fmt.Sprintf("%s *out", l.g.cType(sig.Result)))
	}
	add := func(p *types.Param, name string) {
		ct := l.g.cType(p.Type)
		switch {
		case p.Mode == ast.Mut:
			irParams = append(irParams, fmt.Sprintf("%s *%s", ct, name))
			args = append(args, name)
		case !l.isScalar(p.Type) && l.g.byPtr(inst, p):
			// The C face takes it by address too (conv.go): handed on.
			irParams = append(irParams, fmt.Sprintf("%s *%s", ct, name))
			args = append(args, name)
		case !l.isScalar(p.Type):
			irParams = append(irParams, fmt.Sprintf("%s *%s", ct, name))
			args = append(args, "&"+name)
		default:
			irParams = append(irParams, fmt.Sprintf("%s %s", l.thunkScalar(p.Type), name))
			args = append(args, l.toThunk(p.Type, name))
		}
	}
	if sig.Recv != nil {
		add(sig.Recv, "self")
	}
	for _, p := range sig.Params {
		add(p, "p_"+sanitize(p.Name))
	}
	ps := strings.Join(irParams, ", ")
	if ps == "" {
		ps = "void"
	}
	irRet := "void"
	if sig.Result != nil && !isUnit(sig.Result) && !isNeverT(sig.Result) && l.isScalar(sig.Result) {
		irRet = l.thunkScalar(sig.Result)
	}
	fmt.Fprintf(&l.g.protos, "DX_IR_FN %s ll_%s(%s);\n", irRet, inst.name, ps)
	call := fmt.Sprintf("ll_%s(%s)", inst.name, strings.Join(args, ", "))
	var body string
	switch {
	case hasAgg:
		body = fmt.Sprintf("%s r; ll_%s(%s); return r;", l.g.cType(sig.Result), inst.name, strings.Join(append([]string{"&r"}, args...), ", "))
	case sig.Result != nil && isUnit(sig.Result):
		body = fmt.Sprintf("%s; return (%s){0};", call, l.g.cType(sig.Result))
	case irRet != "void":
		body = "return " + l.fromThunk(sig.Result, call) + ";"
	default:
		body = call + ";"
	}
	scrub := l.g.scrubs(inst)
	if scrub {
		// The entry scrubs what the body used (scrub.go), and NAME_sb,
		// the thunk as it would be without, is what a C function that
		// holds secrets calls.
		plain := body
		if l.g.noPanicFn(inst.fn) {
			plain = fmt.Sprintf("DX_STACK_NEED(%d); %s", l.g.noPanicNeed(inst.fn, inst.binds), plain)
		}
		sbHeader := bodyHeader(l.g.signatureC(inst), inst, "_sb")
		fmt.Fprintf(&l.g.protos, "%s;\n", sbHeader)
		fmt.Fprintf(&l.g.funcs, "%s { %s }\n", sbHeader, plain)
		var sb strings.Builder
		fn := "ll_" + inst.name
		switch {
		case hasAgg:
			fmt.Fprintf(&sb, "%s r;\n", l.g.cType(sig.Result))
			scrubCall(&sb, fn, strings.Join(append([]string{"&r"}, args...), ", "), "void", "\treturn r;\n")
		case sig.Result != nil && isUnit(sig.Result):
			scrubCall(&sb, fn, strings.Join(args, ", "), "void", fmt.Sprintf("\treturn (%s){0};\n", l.g.cType(sig.Result)))
		case sig.Result != nil && isNeverT(sig.Result):
			scrubCall(&sb, fn, strings.Join(args, ", "), "", "")
		default:
			scrubCall(&sb, fn, strings.Join(args, ", "), irRet, "")
		}
		body = "\n" + sb.String()
	}
	if l.g.noPanicFn(inst.fn) && !scrub {
		// What a face would call (nopanic.go): the entry without the
		// check, which the bound of the face's caller counts. Written
		// by faceThunk, for a function some face calls.
		if l.g.npBodies == nil {
			l.g.npBodies = map[*fnInst][2]string{}
		}
		l.g.npBodies[inst] = [2]string{bodyHeader(l.g.signatureC(inst), inst, "_np"), body}
	}
	if l.g.noPanicFn(inst.fn) {
		// The entry of a @nopanic body checks its bound (nopanic.go).
		body = fmt.Sprintf("DX_STACK_NEED(%d); %s", l.g.noPanicNeed(inst.fn, inst.binds), body)
	}
	proto := fmt.Sprintf("DX_IR_FN %s ll_%s(%s);\n", irRet, inst.name, ps)
	// The entry stays a frame of its own: the build may link the C unit
	// into the IR's module (cmd/deox, unitBitcode), where it would
	// otherwise be inlined into its C caller, main's into dx_main_task,
	// and a panic's trace would lose the function's name.
	def := fmt.Sprintf("%s { %s }\n", l.entrySignatureC(inst), body)
	l.g.funcs.WriteString(def)
	if l.leaves[inst.fn] && !scrub {
		if l.thunks == nil {
			l.thunks = map[string][2]string{}
		}
		l.thunks[inst.name] = [2]string{proto, def}
	}
}

// privatize gives internal linkage in the IR unit ll to the leaves of
// the main package that the C unit c does not call, and takes their
// thunks out of c. The C backend makes the same functions static
// (linkage.go): with external linkage clang keeps a function out of
// line that it would inline into its only caller, which is n-body's
// advance and its five bodies kept in registers across the call.
// Every IR function has a thunk in C, for the generated C that calls
// it, and the thunk names it; one that nothing calls goes, and the
// function with it is private to the IR.
func (l *llGen) privatize(c, ll string) (string, string) {
	names := make([]string, 0, len(l.thunks))
	for name := range l.thunks {
		names = append(names, name)
	}
	sort.Strings(names)
	// The words of c, counted once: a name is called from C when c
	// holds it more often than its thunk does. A regexp per name over
	// all of c was quadratic in the program's functions: 105 s of IR
	// generation for 15,000 of them (TestConstConversions).
	counts := wordCounts(c)
	for _, name := range names {
		t := l.thunks[name]
		own := wordCounts(t[0] + t[1])
		if counts[name] != own[name] {
			continue // called from C
		}
		at := strings.Index(ll, " @ll_"+name+"(")
		if at < 0 || !strings.Contains(c, t[0]) || !strings.Contains(c, t[1]) {
			continue
		}
		line := strings.LastIndex(ll[:at], "\n") + 1
		if !strings.HasPrefix(ll[line:], "define ") {
			continue
		}
		c = strings.Replace(strings.Replace(c, t[0], "", 1), t[1], "", 1)
		// The thunk's words leave the counts with it. That is a fresh
		// count of the new c because the prototype and the definition
		// are whole lines (cThunkFor): taking them out joins no word to
		// another (rename's review).
		for w, n := range own {
			counts[w] -= n
		}
		ll = ll[:line] + "define internal " + ll[line+len("define "):]
	}
	return c, ll
}

// wordCounts counts the words of s, the maximal runs of letters, digits
// and underscores, as \b delimits them: \bNAME\b matches s as often as
// NAME is one of its words.
func wordCounts(s string) map[string]int {
	counts := map[string]int{}
	start := -1
	for i := 0; i <= len(s); i++ {
		word := i < len(s) && (s[i] == '_' || s[i] >= '0' && s[i] <= '9' || s[i] >= 'a' && s[i] <= 'z' || s[i] >= 'A' && s[i] <= 'Z')
		switch {
		case word && start < 0:
			start = i
		case !word && start >= 0:
			counts[s[start:i]]++
			start = -1
		}
	}
	return counts
}

func isNeverT(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && b.Kind == types.Never
}

// ---------------------------------------------------------------------------
// Scopes, ownership

func (l *llGen) pushScope() { l.fn.scopes = append(l.fn.scopes, &llScope{}) }

// ctKeep has a @ct_test function's variable kept where its scope ends,
// by every path out of it, before the scope's wipes and drops: the C
// backend's ctKeep, an empty assembly statement given the variable's
// address, which emits no instruction (#1896).
func (l *llGen) ctKeep(v *llVar) {
	if !l.fn.ctSink || len(l.fn.scopes) == 0 || v.ptr == "" {
		return
	}
	s := l.fn.scopes[len(l.fn.scopes)-1]
	s.keep = append(s.keep, v.ptr)
}

// ctDiscard is `discard e` in a @ct_test function: the value is kept,
// through its address or a slot it is stored in, by an empty assembly
// statement the compiler must assume reads it (#1896); an owned
// result nobody binds is then dropped as an expression statement's.
func (l *llGen) ctDiscard(e ast.Expr) {
	v := l.expr(e, nil)
	if l.fn.term || v.t == nil || isUnit(v.t) || isNeverT(v.t) {
		return
	}
	ptr := v.v
	// A scalar's v is its value, a place's too (llVal): kept through a
	// slot it is stored in.
	if l.isScalar(v.t) {
		_, a := l.scalarLayout(v.t)
		ptr = l.alloca(l.mem(v.t), a, "ct.keep")
		l.store(v.t, ptr, v.v)
	}
	l.emit(`call void asm sideeffect "", "r,~{memory}"(ptr %s)`, ptr)
	if v.tmp == nil && !v.place && !l.isScalar(v.t) && !isTrivial(v.t) && !l.g.info.Borrowed[e] {
		if fn := l.dropBridge(v.t); fn != "" {
			l.emit("call void @%s(ptr %s)", fn, v.v)
		}
	}
}
func (l *llGen) scopeAdd(v *llVar) {
	s := l.fn.scopes[len(l.fn.scopes)-1]
	l.addCleanup(s, llCleanup{v: v})
}

// addCleanup registers a cleanup in a scope and for the panic handler.
func (l *llGen) addCleanup(s *llScope, c llCleanup) {
	s.items = append(s.items, c)
	l.fn.all = append(l.fn.all, c)
}
func (l *llGen) popScope() {
	s := l.fn.scopes[len(l.fn.scopes)-1]
	l.dropScope(s)
	l.fn.scopes = l.fn.scopes[:len(l.fn.scopes)-1]
	// The scope's own memory is free for what follows. Its flags are
	// not: the panic handler reads them, and a cleared one must stay
	// cleared.
	for _, c := range s.items {
		if c.v != nil && c.v.ownsSlot {
			l.recycle(c.v.ptr)
		}
	}
}
func (l *llGen) dropScope(s *llScope) {
	if !l.fn.term {
		for _, p := range s.keep {
			l.emit(`call void asm sideeffect "", "r,~{memory}"(ptr %s)`, p)
		}
	}
	for i := len(s.items) - 1; i >= 0; i-- {
		l.runCleanup(s.items[i])
	}
}

// dropVar drops an owned variable if it still holds its value.
func (l *llGen) dropVar(v *llVar) {
	if !v.owned || l.fn.term {
		return
	}
	fn := l.dropBridge(v.t)
	if fn == "" {
		return
	}
	flag := l.tmp()
	l.emit("%s = load i8, ptr %s", flag, v.live)
	c := l.tmp()
	l.emit("%s = icmp ne i8 %s, 0", c, flag)
	yes, done := l.label("drop"), l.label("dropped")
	l.emit("br i1 %s, label %%%s, label %%%s", c, yes, done)
	l.block(yes)
	// Cleared before the call: a drop that panics leaves the value to
	// the panic handler, which must not drop it again (#2080, SPEC
	// §11.14; the C backend's emitCleanup).
	l.emit("store i8 0, ptr %s", v.live)
	l.emit("call void @%s(ptr %s)", fn, v.ptr)
	l.emit("br label %%%s", done)
	l.block(done)
}

// dropAllScopes drops every live variable before an early exit.
func (l *llGen) dropAllScopes(depth int) {
	for i := len(l.fn.scopes) - 1; i >= depth; i-- {
		l.dropScope(l.fn.scopes[i])
	}
}

// scratch hands memory that holds nothing to drop, a literal or an
// f-string's builder, to the statement, which gives the slot back when
// it ends.
func (l *llGen) scratch(ptr string, t types.Type) {
	l.fn.temps = append(l.fn.temps, &llTemp{ptr: ptr, t: t, scratch: true})
}

func (l *llGen) newTemp(t types.Type, ptr string) *llTemp {
	tmp := &llTemp{ptr: ptr, t: t, live: !isTrivial(t)}
	if tmp.live {
		l.fn.temps = append(l.fn.temps, tmp)
	}
	return tmp
}

// slotWipe overwrites size bytes at p with zeros, the wipe of a call's
// result slot (resultVal, #1624), by a volatile memset. LLVM neither
// removes nor shortens a volatile store, so the zeros are written, as
// moveWipe's are. What it does not do is moveWipe's empty assembly
// statement, which takes p and clobbers memory: that barrier made p
// escape, so that an inlined callee's slot could no longer live in
// registers, and every value LLVM kept in memory was stored and
// reloaded around it. In Ed25519's and X448's ladders, with a wipe per
// field operation, it cost up to ten per cent more instructions, the
// volatile memset one to four (#1624). What the barrier promised
// besides, that LLVM assume nothing of any memory afterwards and move
// no other access across it, the slot does not need: nothing reads it
// after its wipe, and an access to other memory moved across the
// zeros does not change that they are written.
func (l *llGen) slotWipe(p string, size int64) {
	l.declare("llvm.memset", "declare void @llvm.memset.p0.i64(ptr, i8, i64, i1)")
	l.emit("call void @llvm.memset.p0.i64(ptr %s, i8 0, i64 %d, i1 true)", p, size)
}

// keepResult hands a call's result slot that holds a secret (resultVal)
// to the innermost scope, when what the statement binds reads it where
// it lies, an if let's payload or a tuple let's parts: wiped where the
// scope ends, not where the statement does (#1624).
func (l *llGen) keepResult(v llVal) {
	t := v.tmp
	if t == nil || !t.result || t.wipe == 0 || t.adopted {
		return
	}
	l.scopeAdd(&llVar{t: t.t, ptr: t.ptr, wipe: true})
	t.adopted, t.wipe = true, 0
}

// flushTemps drops the statement's owned temporaries not consumed, at
// the end of the statement.
func (l *llGen) flushTemps() {
	l.dropTemps()
	for _, t := range l.fn.temps {
		if !t.adopted {
			l.recycle(t.ptr)
		}
		l.recycle(t.cond)
	}
	l.fn.temps = nil
}

// keepTemps hands the statement's owned temporaries to the innermost
// scope, which drops them when it ends or is left: the temporaries of
// the subject of an if let or a while let live as long as the bindings
// may borrow from them, the body and the else included, and a return
// or a break out of the body drops them like any variable.
func (l *llGen) keepTemps() {
	for _, t := range l.fn.temps {
		if t.scratch {
			// The bindings may read a literal for as long.
			t.adopted = true
		}
		if t.result && t.wipe != 0 && !t.adopted {
			// A call's result that holds a secret, which the bindings
			// read where it lies (keepResult).
			l.keepResult(llVal{t: t.t, v: t.ptr, tmp: t})
			continue
		}
		if !t.live || t.dropFn != "" || l.dropBridge(t.t) == "" {
			// A builder held for an early exit stays a temporary.
			continue
		}
		lv := &llVar{t: t.t, ptr: t.ptr, owned: true, live: t.cond, ownsSlot: !t.adopted}
		if lv.live == "" {
			lv.live = l.alloca("i8", 1, "kept.live")
			l.emit("store i8 1, ptr %s", lv.live)
		}
		t.live, t.adopted, t.cond = false, true, ""
		l.scopeAdd(lv)
	}
	l.flushTemps()
}

// dropTemps drops the owned temporaries live so far on a path leaving
// the statement early (return, ?, break, continue). The list stays: the
// path that goes on drops them at the end of the statement.
func (l *llGen) dropTemps() {
	temps := l.fn.temps
	for i := len(temps) - 1; i >= 0; i-- {
		t := temps[i]
		// Wiped once dropped, never before: a value not consumed is
		// dropped first, and its wipe zeroes what the drop has done
		// with (a received Option's, #1725).
		wipe := func() {
			if t.wipe != 0 && !t.adopted && !l.fn.term {
				if t.result {
					l.slotWipe(t.ptr, t.wipe)
				} else {
					l.moveWipe(t.ptr, t.wipe)
				}
			}
		}
		if !t.live || l.fn.term {
			wipe()
			continue
		}
		fn := t.dropFn
		if fn == "" {
			fn = l.dropBridge(t.t)
		}
		if fn == "" {
			wipe()
			continue
		}
		if t.cond == "" {
			l.emit("call void @%s(ptr %s)", fn, t.ptr)
			wipe()
			continue
		}
		flag := l.tmp()
		l.emit("%s = load i8, ptr %s", flag, t.cond)
		on := l.tmp()
		l.emit("%s = icmp ne i8 %s, 0", on, flag)
		yes, done := l.label("droptmp"), l.label("droppedtmp")
		l.emit("br i1 %s, label %%%s, label %%%s", on, yes, done)
		l.block(yes)
		l.emit("call void @%s(ptr %s)", fn, t.ptr)
		l.emit("store i8 0, ptr %s", t.cond)
		l.emit("br label %%%s", done)
		l.block(done)
		wipe()
	}
}

// pushTemps starts a list of temporaries for a nested statement or
// expression and keeps the enclosing one pending behind it; popTemps
// restores it. A list that is pending is what an exit from inside
// still has to drop (dropPending).
func (l *llGen) pushTemps() {
	l.fn.outer = append(l.fn.outer, l.fn.temps)
	l.fn.temps = nil
}

func (l *llGen) popTemps() {
	l.fn.temps = l.fn.outer[len(l.fn.outer)-1]
	l.fn.outer = l.fn.outer[:len(l.fn.outer)-1]
}

// dropPending drops the temporaries of the enclosing statements that
// an exit leaves, innermost first: all of them for a return or a ?,
// those of the statements inside the loop for a break or a continue.
// The lists stay, for the path that goes on.
func (l *llGen) dropPending(from int) {
	cur := l.fn.temps
	for i := len(l.fn.outer) - 1; i >= from; i-- {
		l.fn.temps = l.fn.outer[i]
		l.dropTemps()
	}
	l.fn.temps = cur
}

// consume takes ownership of a value: a temporary stops being dropped,
// a variable's live flag clears. A borrow is copied.
func (l *llGen) consume(v llVal, e ast.Expr) llVal {
	v = l.consume0(v, e)
	if l.fn.holdOn && v.t != nil && !isTrivial(v.t) {
		l.hold(v)
	}
	return v
}

func (l *llGen) consume0(v llVal, e ast.Expr) llVal {
	if v.t == nil || isTrivial(v.t) {
		return v
	}
	if e != nil && l.g.valueCopy(e) && (v.tmp == nil || v.tmp.cond != "") && v.part == nil {
		l.noteOwn(e, "copy", "copied", v.t)
		// A value taken where its source stays: a copy of its own
		// (checker.Info.ValueCopies). The result of an if or a match
		// that may have borrowed is copied too, and its temporary left
		// to be dropped where a branch made it.
		src := v.v
		if l.isScalar(v.t) {
			src = l.allocaFor(v.t, "vcsrc")
			l.store(v.t, src, v.v)
		}
		out := l.allocaFor(v.t, "vc")
		l.emit("call void @%s(ptr %s, ptr %s)", l.copyBridge(v.t), out, src)
		if l.isScalar(v.t) {
			return llVal{t: v.t, v: l.load(v.t, out)}
		}
		return llVal{t: v.t, v: out}
	}
	if v.tmp != nil {
		v.tmp.live = false
		if !l.isScalar(v.t) && wipesMoveSource(v.t) {
			// What moves out of a temporary in memory, the payload an
			// `or` takes out of a call's Option, leaves its bytes there:
			// wiped at the end of the statement as a moved place is
			// (moveWiped), unless a variable takes the memory.
			v.tmp.wipe = l.layoutOf(v.t).size
		}
		return v
	}
	if v.part != nil {
		l.takeApart(v.part)
		return v
	}
	if e != nil && v.place && !l.fn.subject && !l.isScalar(v.t) && movesOutOfPlace(e) && wipesMoveSource(v.t) {
		v = l.moveWiped(v)
	}
	if id, ok := unparen(e).(*ast.Ident); ok {
		if vr, ok := l.g.info.Uses[id].(*types.Var); ok {
			if lv := l.fn.vars[vr]; lv != nil && lv.owned {
				l.emit("store i8 0, ptr %s", lv.live)
				l.noteMoved(v)
				return v
			}
		}
	}
	if l.g.info.Borrowed[e] {
		l.errorf("%s: the llvm backend cannot take ownership of a borrow here yet", e.Pos())
	}
	return v
}

// takeApart moves a field out of an owned temporary, `make().body` or
// `f()?.body` where the result is kept: the temporary is no longer
// dropped whole, which would drop the field that left with it, and
// each field that stays behind becomes a temporary of its own, dropped
// with the statement. The checker allows this only for a type without
// a destructor.
// moveWiped moves the value v points at, in a place of the function's,
// out through a temporary, and wipes the place at once, as the C
// backend's moveWiped (#1509): the temporary is wiped at the end of the
// statement (dropTemps). The memset is volatile, which LLVM keeps.
func (l *llGen) moveWiped(v llVal) llVal {
	size := l.layoutOf(v.t).size
	mv := l.allocaFor(v.t, "mv")
	l.declare("llvm.memcpy", "declare void @llvm.memcpy.p0.p0.i64(ptr, ptr, i64, i1)")
	l.emit("call void @llvm.memcpy.p0.p0.i64(ptr %s, ptr %s, i64 %d, i1 false)", mv, v.v, size)
	l.moveWipe(v.v, size)
	l.fn.temps = append(l.fn.temps, &llTemp{ptr: mv, t: v.t, wipe: size})
	v.v, v.place = mv, false
	return v
}

// moveWipe overwrites size bytes at p with zeros, as the C runtime's
// dx_ct_wipe does: a memset LLVM may write with its widest stores, then
// an empty assembly statement that takes p and clobbers memory, which
// LLVM must assume reads the zeros, so that it cannot drop them as
// dead stores. A volatile memset would be kept too, and stored a piece
// at a time.
func (l *llGen) moveWipe(p string, size int64) {
	l.declare("llvm.memset", "declare void @llvm.memset.p0.i64(ptr, i8, i64, i1)")
	l.emit("call void @llvm.memset.p0.i64(ptr %s, i8 0, i64 %d, i1 false)", p, size)
	l.emit("call void asm sideeffect \"\", \"r,~{memory}\"(ptr %s)", p)
}

func (l *llGen) takeApart(p *llPart) {
	if !p.tmp.live {
		return
	}
	p.tmp.live = false
	for _, st := range p.steps {
		for _, r := range st.rest {
			// adopted: the memory is the temporary's, which recycles it.
			l.fn.temps = append(l.fn.temps, &llTemp{ptr: r.ptr, t: r.t, live: true, cond: p.tmp.cond, adopted: true})
		}
	}
}

func unparen(e ast.Expr) ast.Expr {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			return e
		}
		e = p.X
	}
}

// ---------------------------------------------------------------------------
// Memory

func (l *llGen) load(t types.Type, ptr string) string {
	if !l.isScalar(t) {
		return ptr
	}
	v := l.tmp()
	tag := ""
	if l.fn != nil && l.fn.elemPtrs[ptr] {
		tag = l.tbaa("element")
	}
	l.emit("%s = load %s, ptr %s%s", v, l.mem(t), ptr, tag)
	if l.scalar(t) == "i1" {
		b := l.tmp()
		l.emit("%s = trunc i8 %s to i1", b, v)
		return b
	}
	return v
}

func (l *llGen) store(t types.Type, ptr, v string) {
	if !l.isScalar(t) {
		l.memcpy(ptr, v, t)
		return
	}
	if l.scalar(t) == "i1" {
		z := l.tmp()
		l.emit("%s = zext i1 %s to i8", z, v)
		v = z
	}
	tag := ""
	if l.fn != nil && l.fn.elemPtrs[ptr] {
		tag = l.tbaa("element")
	}
	l.emit("store %s %s, ptr %s%s", l.mem(t), v, ptr, tag)
}

func (l *llGen) memcpy(dst, src string, t types.Type) {
	if dst == src || isUnit(t) || src == "undef" {
		// The unit value has no bytes worth copying; a copy from undef
		// would let the optimiser treat the path as unreachable.
		return
	}
	lo := l.layoutOf(t)
	if lo.align >= 8 && lo.size%8 == 0 && lo.size <= 32 {
		// A small value, a string or a slice, word by word: its words
		// were usually just stored one by one, and a copy that loads
		// them as one vector waits for those stores to drain instead of
		// taking each from the store it follows (a store-forwarding
		// stall: a third of XXH64's time over a slice made per round).
		for off := int64(0); off < int64(lo.size); off += 8 {
			w := l.tmp()
			l.emit("%s = load i64, ptr %s", w, l.gep(src, off))
			l.emit("store i64 %s, ptr %s", w, l.gep(dst, off))
		}
		return
	}
	l.declare("llvm.memcpy", "declare void @llvm.memcpy.p0.p0.i64(ptr, ptr, i64, i1)")
	l.emit("call void @llvm.memcpy.p0.p0.i64(ptr align %d %s, ptr align %d %s, i64 %d, i1 false)", lo.align, dst, lo.align, src, lo.size)
}

func (l *llGen) memzero(ptr string, t types.Type) {
	lo := l.layoutOf(t)
	l.declare("llvm.memset", "declare void @llvm.memset.p0.i64(ptr, i8, i64, i1)")
	l.emit("call void @llvm.memset.p0.i64(ptr align %d %s, i8 0, i64 %d, i1 false)", lo.align, ptr, lo.size)
}

func (l *llGen) gep(base string, off int64) string {
	if off == 0 {
		return base
	}
	p := l.tmp()
	l.emit("%s = getelementptr inbounds i8, ptr %s, i64 %d", p, base, off)
	return p
}

// fieldPtr returns the address of a named field of a struct or tuple,
// to read: a boxed field's value in its cell.
func (l *llGen) fieldPtr(t types.Type, base, name string) (string, types.Type) {
	lo := l.layoutOf(t)
	for _, f := range lo.fields {
		if f.name == name {
			if f.boxed {
				return l.cellRead(l.gep(base, f.off), l.g.subst(f.typ)), f.typ
			}
			return l.gep(base, f.off), f.typ
		}
	}
	l.errorf("internal: no field %s in %s", name, t)
	return base, types.Typ[types.Invalid]
}

// fieldPtrW is fieldPtr for a place to change: a boxed field's cell is
// made unique first.
func (l *llGen) fieldPtrW(t types.Type, base, name string) (string, types.Type) {
	lo := l.layoutOf(t)
	for _, f := range lo.fields {
		if f.name == name {
			if f.boxed {
				return l.cellWrite(l.gep(base, f.off), l.g.subst(f.typ)), f.typ
			}
			return l.gep(base, f.off), f.typ
		}
	}
	l.errorf("internal: no field %s in %s", name, t)
	return base, types.Typ[types.Invalid]
}

// fieldSlot returns the address of a named field as laid out, a boxed
// one's cell pointer included, with the field.
func (l *llGen) fieldSlot(t types.Type, base, name string) (string, llField) {
	lo := l.layoutOf(t)
	for _, f := range lo.fields {
		if f.name == name {
			return l.gep(base, f.off), f
		}
	}
	l.errorf("internal: no field %s in %s", name, t)
	return base, llField{typ: types.Typ[types.Invalid]}
}

func (l *llGen) panic_(msg string) {
	l.declare("dx_panic_cstr", "declare void @dx_panic_cstr(ptr)")
	l.emit("call void @dx_panic_cstr(ptr %s)", l.cstr(msg))
	l.emit("unreachable")
}

// releaseHint follows the message of a release build's failed check, as
// the C runtime's DX_RELEASE_CHECK does, so that both backends print
// the same line.
const releaseHint = " (deox run, or a build with -g, gives the values and the place)"

// checkIndexAt branches, when cond holds, to the panic that names the
// index i, the length n and the place pos: dx_panic_index_at with a
// record of the site, { file, line, col } as C's dx_site lays it out.
func (l *llGen) checkIndexAt(cond, i, n string, pos token.Pos) {
	l.declare("dx_panic_index_at", "declare void @dx_panic_index_at(i64, i64, ptr) noreturn cold")
	file := "?"
	if l.fn != nil && l.fn.inst != nil && l.fn.inst.fn != nil {
		file = siteFile(l.g.fileOf(l.fn.inst.fn.Decl))
	}
	l.constN++
	site := fmt.Sprintf("@.site%d", l.constN)
	fmt.Fprintf(&l.consts, "%s = private unnamed_addr constant { ptr, i32, i32 } { ptr %s, i32 %d, i32 %d }\n", site, l.cstr(file), pos.Line, pos.Col)
	bad, ok := l.label("bad"), l.label("ok")
	l.emit("br i1 %s, label %%%s, label %%%s", cond, bad, ok)
	l.block(bad)
	l.emit("call void @dx_panic_index_at(i64 %s, i64 %s, ptr %s)", i, n, site)
	l.emit("unreachable")
	l.block(ok)
}

// check branches to a panic when cond holds.
func (l *llGen) check(cond, msg string) {
	bad, ok := l.label("bad"), l.label("ok")
	l.emit("br i1 %s, label %%%s, label %%%s", cond, bad, ok)
	l.block(bad)
	l.panic_(msg)
	l.block(ok)
}

// ---------------------------------------------------------------------------
// Statements

func (l *llGen) stmts(stmts []ast.Stmt) {
	for _, s := range stmts {
		if l.fn.term {
			// Dead code after a return: skipped, as the checker allows it.
			continue
		}
		l.stmt(s)
	}
}

func (l *llGen) blockStmt(b *ast.Block) {
	l.pushScope()
	l.stmts(b.Stmts)
	if l.fn.term {
		l.fn.scopes = l.fn.scopes[:len(l.fn.scopes)-1]
	} else {
		l.popScope()
	}
}

func (l *llGen) stmt(s ast.Stmt) {
	restore := l.dbgAt(s.Pos())
	l.coverStmt(s)
	l.pushTemps()
	moved := l.g.moved
	l.stmt0(s)
	l.flushTemps()
	l.popTemps()
	if l.g.moved != moved && l.g.offerDepth == 0 && !l.fn.term {
		l.poll() // as the C backend's genStmt (#1992)
	}
	restore()
}

func (l *llGen) stmt0(s ast.Stmt) {
	switch s := s.(type) {
	case *ast.ExprStmt:
		v := l.expr(s.X, nil)
		if v.tmp == nil && !v.place && !l.isScalar(v.t) && !isTrivial(v.t) && !l.g.info.Borrowed[s.X] && !isUnit(v.t) && !isNeverT(v.t) {
			// An owned result nobody binds: dropped here.
			if fn := l.dropBridge(v.t); fn != "" {
				l.emit("call void @%s(ptr %s)", fn, v.v)
			}
		}
	case *ast.DiscardStmt:
		if l.fn.ctSink {
			l.ctDiscard(s.X)
			break
		}
		l.stmt0(&ast.ExprStmt{X: s.X})
	case *ast.LetStmt:
		l.letStmt(s)
	case *ast.AssignStmt:
		l.assign(s)
	case *ast.ReturnStmt:
		l.returnStmt(s)
	case *ast.Block:
		l.blockStmt(s)
	case *ast.IfStmt:
		l.ifStmt(s)
	case *ast.WhileStmt:
		l.hoistLL(s, func() { l.whileStmt(s) })
	case *ast.LoopStmt:
		l.hoistLL(s, func() { l.loopStmt(s) })
	case *ast.ForStmt:
		l.hoistLL(s, func() { l.forStmt(s) })
	case *ast.BreakStmt:
		l.jump(s.Label, true)
	case *ast.ContinueStmt:
		l.jump(s.Label, false)
	case *ast.SendStmt:
		l.sendStmt(s)
	case *ast.SelectStmt:
		l.selectStmt(s)
	case *ast.ExitStmt:
		l.addDefer(s.Stmt, s.OnErr)
	case *ast.WithStmt:
		l.withStmt(s)
	case *ast.UnsafeStmt:
		l.blockStmt(s.Body)
	case *ast.AsmStmt:
		l.asmStmt(s)
	default:
		l.errorf("%s: the llvm backend does not support this statement yet", s.Pos())
	}
}

func (l *llGen) letStmt(s *ast.LetStmt) {
	l.xlBinding(s)
	var v *types.Var
	var bp *ast.BindPat
	switch p := s.Pattern.(type) {
	case *ast.BindPat:
		v, bp = l.g.info.Defs[p], p
	case *ast.WildcardPat:
	case *ast.TuplePat, *ast.StructPat:
		if s.Value == nil {
			l.errorf("%s: the llvm backend needs an initialiser here", s.At)
			return
		}
		t := l.typeOf(s.Value)
		val := l.expr(s.Value, nil)
		// A borrow the checker copies (Info.ValueCopies) is owned once
		// consume has copied it.
		owned := !isTrivial(t) && (!l.g.info.Borrowed[s.Value] || l.g.valueCopy(s.Value))
		if owned {
			val = l.consume(val, s.Value)
		}
		// Bindings that are not owned read their parts where they lie:
		// a call's result slot is theirs to the scope's end.
		l.keepResult(val)
		l.bindPattern(p, t, val.v, owned)
		return
	default:
		l.errorf("%s: the llvm backend does not support this pattern yet", s.At)
		return
	}
	if s.Value == nil {
		if v != nil {
			l.declareVar(v)
		}
		return
	}
	var want types.Type
	if v != nil {
		want = l.g.subst(v.Type)
	}
	if v != nil && l.letListGetInPlace(bp, v, want, s.Value) {
		return
	}
	val := l.expr(s.Value, want)
	if v == nil {
		return
	}
	l.bindLet(bp, v, want, val, s.Value)
}

// letListGetInPlace binds the let of v to an element of a List where it
// lies, as the C backend does (Gen.letListGetInPlace, #1776): l.get(i)
// or a fallback that never comes back, v a borrow of l the checker
// kept. The index is tested once against the length, the fallback runs
// on the path where it is out of range, and the variable's memory is
// the element's.
func (l *llGen) letListGetInPlace(bp *ast.BindPat, v *types.Var, t types.Type, value ast.Expr) bool {
	or, ci := l.g.listGetOr(bp, value)
	if or == nil {
		return false
	}
	n, ok := l.g.subst(l.typeOf(ci.Recv)).(*types.Named)
	if !ok || n.Obj.Name() != "List" || len(n.Args) != 1 {
		return false
	}
	elem := l.g.subst(n.Args[0])
	base := l.exprBase(ci.Recv)
	i := l.coerce(l.expr(ci.Args[0], types.Typ[types.Int]), types.Typ[types.Int]).v
	items := l.tmp()
	l.emit("%s = load ptr, ptr %s%s", items, base, l.tbaa("header"))
	lenV := l.tmp()
	l.emit("%s = load i64, ptr %s%s", lenV, l.gep(base, l.lenOff()), l.tbaa("header"))
	bad := l.tmp()
	l.emit("%s = icmp uge i64 %s, %s", bad, i, lenV)
	none, some := l.label("getnone"), l.label("getsome")
	l.emit("br i1 %s, label %%%s, label %%%s", bad, none, some)
	l.block(none)
	l.neverSafe(or.Fallback, t)
	if !l.fn.term {
		l.emit("unreachable")
		l.fn.term = true
	}
	l.block(some)
	p := l.tmp()
	l.emit("%s = getelementptr inbounds [%d x i8], ptr %s, i64 %s", p, l.layoutOf(elem).size, items, i)
	lv := &llVar{t: t, ptr: p}
	l.fn.vars[v] = lv
	l.ctKeep(lv)
	l.dbgVar(v, lv, false)
	return true
}

// declareVar declares a variable without a value: it holds nothing
// until assigned, which its flag says.
func (l *llGen) declareVar(v *types.Var) {
	t := l.g.subst(v.Type)
	lv := &llVar{t: t, ptr: l.allocaVar(t, v, sanitize(v.Name())), ownsSlot: true, wipe: wipesLocal(t)}
	if !isTrivial(t) && !v.Borrowed {
		lv.owned = true
		lv.live = l.alloca("i8", 1, sanitize(v.Name())+".live")
		l.emit("store i8 0, ptr %s", lv.live)
	}
	l.fn.vars[v] = lv
	l.ctKeep(lv)
	l.dbgVar(v, lv, false)
	l.scopeAdd(lv)
}

// bindLet declares a variable holding val.
// bp is the let's pattern, nil for a binding that is no let of a name
// (a with's), which is never bound in place.
func (l *llGen) bindLet(bp *ast.BindPat, v *types.Var, want types.Type, val llVal, value ast.Expr) {
	lv := &llVar{t: want, wipe: wipesLocal(want)}
	val = l.coerceTo(val, want, value)
	// What may be a borrow, the result of an if or a match whose branch
	// borrowed, that the checker copies (Info.ValueCopies), is copied
	// here, and the variable owns the copy.
	copied := false
	if l.g.info.Borrowed[value] && l.g.valueCopy(value) && !isTrivial(want) {
		val = l.consume(val, value)
		copied = true
	}
	switch {
	case l.isScalar(want):
		lv.ptr = l.allocaVar(want, v, sanitize(v.Name()))
		lv.ownsSlot = true
		if copied {
			lv.owned = true
		} else if !isTrivial(want) && !l.g.info.Borrowed[value] {
			val = l.consume(val, value)
			lv.owned = true
		}
		l.store(want, lv.ptr, l.coerce(val, want).v)
	case bp != nil && val.place && val.tmp == nil && l.g.letInPlace(bp, want, value):
		// A borrow of a trivial aggregate that nothing changes while it
		// lives, as the checker found (#1775): the variable is where the
		// value lies, with no copy to make or wipe. The C backend binds
		// the same lets the same way (letInPlace).
		lv.ptr = val.v
		lv.wipe = false
		l.fn.vars[v] = lv
		l.ctKeep(lv)
		l.dbgVar(v, lv, false)
		return
	case val.tmp != nil && !val.place && val.tmp.cond == "":
		// A fresh temporary: the variable adopts its memory.
		val.tmp.live = false
		val.tmp.adopted = true
		lv.ptr = val.v
		lv.ownsSlot = true
		lv.owned = !isTrivial(want)
	default:
		lv.ptr = l.allocaFor(want, sanitize(v.Name()))
		lv.ownsSlot = true
		if copied {
			lv.owned = true
		} else if !l.g.info.Borrowed[value] && !isTrivial(want) {
			// Taken first: what is stored is what consume gives, a
			// copy when the source stays.
			val = l.consume(val, value)
			lv.owned = true
		} else if wipesLentCopy(want) {
			// A copy of a borrowed value that holds secrets, which
			// nothing drops: wiped where its scope ends (#1623).
			lv.wipe = true
		}
		l.memcpy(lv.ptr, val.v, want)
	}
	if lv.owned {
		lv.live = l.alloca("i8", 1, sanitize(v.Name())+".live")
		l.emit("store i8 1, ptr %s", lv.live)
	}
	l.fn.vars[v] = lv
	l.ctKeep(lv)
	l.dbgVar(v, lv, false)
	l.scopeAdd(lv)
}

func (l *llGen) assign(s *ast.AssignStmt) {
	if call := l.g.info.StrAppends[s]; call != nil {
		l.stmt(&ast.ExprStmt{X: call}) // s += t on a string: s.push(t)
		return
	}
	if plain := l.g.info.OpAssigns[s]; plain != nil {
		l.assign(plain) // a += b on a type with its own add(): a = a + b
		return
	}
	if sel := l.g.bitsSel(s.LHS); sel != nil {
		l.bitsAssign(s, sel)
		return
	}
	// As the C backend's genAssign: a store into a place, or through a
	// variable that is not the owner of its value (a mut parameter),
	// offers what it stored when a moved handle went in (#1992).
	place := true
	if id, ok := unparen(s.LHS).(*ast.Ident); ok {
		v, _ := l.g.info.Uses[id].(*types.Var)
		lv := l.fn.vars[v]
		place = lv != nil && !lv.owned
	}
	if place {
		l.g.offerDepth++
		defer func() { l.g.offerDepth-- }()
	}
	moved := l.g.moved
	target := s.LHS
	if ix, ok := unparen(target).(*ast.IndexExpr); ok && l.g.info.MapStores[ix] != nil {
		l.mapStore(ix, s.RHS)
		return
	}
	t := l.typeOf(target)
	if l.g.sharedGlobal(target) != nil {
		// A package-level let mut, or a field or an element of one:
		// each word stored atomically (globalatomic.go). Trivially
		// copyable, it drops nothing.
		t = l.g.subst(t)
		if s.Op == token.ASSIGN {
			val := l.coerceTo(l.expr(s.RHS, t), t, s.RHS)
			ptr := l.place(target)
			if l.isScalar(t) {
				val = l.coerce(val, t)
			}
			l.sharedStore(t, ptr, val.v)
			return
		}
		rhs := l.expr(s.RHS, t)
		ptr := l.place(target)
		cur := l.sharedLoad(t, ptr)
		res := l.binaryAt(s, compoundOp(s.Op), cur, l.coerce(rhs, t), t, s.At)
		l.sharedStore(t, ptr, res.v)
		return
	}
	// The right side is evaluated before the target is located: what
	// it does to the collection the target lives in cannot leave the
	// address dangling.
	if s.Op == token.ASSIGN {
		val := l.coerceTo(l.expr(s.RHS, t), t, s.RHS)
		ptr := l.place(target)
		// The variable's flag says whether it holds a value to drop: one
		// moved out of holds nothing. The old value is dropped after the
		// store, below.
		var owner *llVar
		if id, ok := unparen(target).(*ast.Ident); ok {
			if v, ok := l.g.info.Uses[id].(*types.Var); ok {
				if lv := l.fn.vars[v]; lv != nil && lv.owned {
					owner = lv
				}
			}
		}
		// The old value is taken out, the new one stored, and then the
		// old one dropped: a drop that panics leaves the variable, or
		// the place, holding the new value, which the unwind drops
		// once, and never the old one again (#2080, SPEC §11.14; the C
		// backend's genAssign).
		old, had, dropOld := "", "", ""
		if !isTrivial(t) {
			// The value is taken before the target is read: in x = x
			// they are one variable, which then has nothing to drop.
			val = l.consume(val, s.RHS)
			if fn := l.dropBridge(t); fn != "" && (owner == nil || owner.owned) {
				dropOld = fn
				old = l.allocaFor(t, "old")
				l.memcpy(old, ptr, t)
				if owner != nil {
					had = l.tmp()
					l.emit("%s = load i8, ptr %s", had, owner.live)
				}
			}
		}
		if l.isScalar(t) {
			l.store(t, ptr, l.coerce(val, t).v)
		} else {
			l.memcpy(ptr, val.v, t)
		}
		if owner != nil {
			l.emit("store i8 1, ptr %s", owner.live)
		}
		if dropOld != "" {
			// Nothing runs between the copy and the drop, so the old
			// value needs no pad entry; the offer below, which may
			// collect and so run drops, comes after it.
			if had == "" {
				l.emit("call void @%s(ptr %s)", dropOld, old)
			} else {
				on := l.tmp()
				l.emit("%s = icmp ne i8 %s, 0", on, had)
				yes, done := l.label("dropold"), l.label("droppedold")
				l.emit("br i1 %s, label %%%s, label %%%s", on, yes, done)
				l.block(yes)
				l.emit("call void @%s(ptr %s)", dropOld, old)
				l.emit("br label %%%s", done)
				l.block(done)
			}
			l.recycle(old)
		}
		if place && l.g.moved != moved {
			l.offerAt(t, ptr)
		}
		return
	}
	// A compound assignment: read, operate, write.
	rhs := l.expr(s.RHS, t)
	ptr := l.place(target)
	cur := llVal{t: t, v: l.load(t, ptr)}
	op := compoundOp(s.Op)
	res := l.binaryAt(s, op, cur, l.coerce(rhs, t), t, s.At)
	l.store(t, ptr, res.v)
}

// mapStore emits m[k] = v on a Map: the value, then the key, then
// insert, which replaces and drops the value of a key already there.
func (l *llGen) mapStore(ix *ast.IndexExpr, rhs ast.Expr) {
	mapT, ok := l.typeOf(ix.X).(*types.Named)
	if !ok || len(mapT.Args) != 2 {
		l.errorf("%s: the llvm backend cannot assign through this expression yet", ix.At)
		return
	}
	kt, vt := l.g.subst(mapT.Args[0]), l.g.subst(mapT.Args[1])
	inst := l.g.methodInstance(mapT, "insert", nil, nil)
	moved := l.g.moved
	val := l.consume(l.coerceTo(l.expr(rhs, vt), vt, rhs), rhs)
	key := l.consume(l.coerceTo(l.expr(ix.Index[0], kt), kt, ix.Index[0]), ix.Index[0])
	base := l.place(ix.X)
	l.offerCall = l.g.moved != moved
	l.callWithVals(inst.fn, inst, []llVal{{t: mapT, v: base, place: true}, key, val}, nil)
	l.offerCall = false
}

// mapAtBridge returns the bridge to the helper behind m[k]: the
// address of the value of a key, which must be there.
func (l *llGen) mapAtBridge(mapT *types.Named) string {
	fn := l.g.mapAtFn(mapT)
	name := "dxb_" + fn
	if _, ok := l.bridges["mapat:"+fn]; ok {
		return name
	}
	l.bridges["mapat:"+fn] = name
	fmt.Fprintf(&l.g.funcs, "void *%s(%s *m, %s const *k) { return %s(m, k); }\n", name, l.g.cType(mapT), l.g.cType(mapT.Args[0]), fn)
	l.declare(name, fmt.Sprintf("declare ptr @%s(ptr, ptr)", name))
	return name
}

func compoundOp(k token.Kind) token.Kind {
	switch k {
	case token.ADD_ASSIGN:
		return token.ADD
	case token.SUB_ASSIGN:
		return token.SUB
	case token.MUL_ASSIGN:
		return token.MUL
	case token.QUO_ASSIGN:
		return token.QUO
	case token.REM_ASSIGN:
		return token.REM
	case token.SHL_ASSIGN:
		return token.SHL
	case token.SHR_ASSIGN:
		return token.SHR
	case token.AND_ASSIGN:
		return token.AND
	case token.OR_ASSIGN:
		return token.OR
	case token.XOR_ASSIGN:
		return token.XOR
	}
	return k
}

func (l *llGen) returnStmt(s *ast.ReturnStmt) {
	if s.Value != nil && isNeverT(l.g.typeOf(s.Value)) {
		// `return fail(...)`: the call does not come back, so there is
		// no value to return.
		l.stmt0(&ast.ExprStmt{X: s.Value})
		return
	}
	if s.Value != nil && l.fn.retT != nil && !isUnit(l.fn.retT) {
		var val llVal
		if l.g.info.PlaceReturns[s.Value] {
			// index_mut: the address of the place it returns.
			l.fn.placing++
			val = llVal{t: l.fn.retT, v: l.place(s.Value)}
			l.fn.placing--
		} else {
			if !l.isScalar(l.fn.retT) && !l.fn.retBorrow {
				// A call whose result is this one's writes it into
				// retOut itself (resultSlot).
				l.fn.outFor = unparen(s.Value)
			}
			val = l.expr(s.Value, l.fn.retT)
			l.fn.outFor = nil
		}
		if l.isScalar(l.fn.retT) {
			v := l.coerce(val, l.fn.retT)
			if !isTrivial(l.fn.retT) && !l.fn.retBorrow {
				v = l.consume(v, s.Value)
			}
			w := l.widen(v, l.fn.retIR)
			l.dropTemps()
			l.dropPending(0)
			l.dropAllScopes(0)
			l.ret(fmt.Sprintf("ret %s %s", l.fn.retIR, w))
		} else {
			val = l.coerceTo(val, l.fn.retT, s.Value)
			if !l.fn.retBorrow {
				val = l.consume(val, s.Value)
			}
			if val.v != l.fn.retOut {
				l.memcpy(l.fn.retOut, val.v, l.fn.retT)
			}
			// A return of an Err leaves through an error (SPEC §7.7).
			switch l.errExitKind(s.Value) {
			case errExitDynamic:
				tag := l.tmp()
				l.emit("%s = load i32, ptr %s", tag, l.fn.retOut)
				isErr := l.tmp()
				l.emit("%s = icmp eq i32 %s, 1", isErr, tag)
				errb, okb := l.label("reterr"), l.label("retok")
				l.emit("br i1 %s, label %%%s, label %%%s", isErr, errb, okb)
				l.block(errb)
				l.fn.errExit = true
				l.dropTemps()
				l.dropPending(0)
				l.dropAllScopes(0)
				l.ret("ret void")
				l.fn.errExit = false
				l.block(okb)
			case errExitAlways:
				l.fn.errExit = true
			}
			l.dropTemps()
			l.dropPending(0)
			l.dropAllScopes(0)
			l.ret("ret void")
			l.fn.errExit = false
		}
	} else {
		if s.Value != nil {
			l.expr(s.Value, nil)
		}
		l.dropTemps()
		l.dropPending(0)
		l.dropAllScopes(0)
		l.ret("ret void")
	}
	l.deadBlock("after.ret")
}

// cond evaluates a boolean expression to an i1.
func (l *llGen) cond(e ast.Expr) string {
	return l.coerce(l.expr(e, types.Typ[types.Bool]), types.Typ[types.Bool]).v
}

func (l *llGen) ifStmt(s *ast.IfStmt) {
	if s.Let != nil {
		l.ifLet(s)
		return
	}
	c := l.cond(s.Cond)
	l.flushTemps()
	then, els, done := l.label("then"), l.label("else"), l.label("endif")
	if s.Else == nil {
		els = done
	}
	l.emit("br i1 %s, label %%%s, label %%%s", c, then, els)
	l.block(then)
	l.blockStmt(s.Then)
	if !l.fn.term {
		l.emit("br label %%%s", done)
	}
	if s.Else != nil {
		l.block(els)
		switch el := s.Else.(type) {
		case *ast.Block:
			l.blockStmt(el)
		case *ast.IfStmt:
			l.pushScope()
			l.stmt(el)
			l.popScope()
		}
		if !l.fn.term {
			l.emit("br label %%%s", done)
		}
	}
	l.block(done)
}

func (l *llGen) whileStmt(s *ast.WhileStmt) {
	if s.Let != nil {
		l.whileLet(s)
		return
	}
	head, body, done := l.label("while"), l.label("body"), l.label("endwhile")
	l.emit("br label %%%s", head)
	l.block(head)
	c := l.cond(s.Cond)
	l.flushTemps()
	l.emit("br i1 %s, label %%%s, label %%%s", c, body, done)
	l.block(body)
	l.fn.loops = append(l.fn.loops, llLoop{brk: done, cont: head, depth: len(l.fn.scopes), label: s.Label, temps: len(l.fn.outer)})
	l.blockStmt(s.Body)
	l.fn.loops = l.fn.loops[:len(l.fn.loops)-1]
	if !l.fn.term {
		l.emit("br label %%%s", head)
	}
	l.block(done)
}

func (l *llGen) loopStmt(s *ast.LoopStmt) {
	head, done := l.label("loop"), l.label("endloop")
	l.emit("br label %%%s", head)
	l.block(head)
	l.fn.loops = append(l.fn.loops, llLoop{brk: done, cont: head, depth: len(l.fn.scopes), label: s.Label, temps: len(l.fn.outer)})
	l.blockStmt(s.Body)
	l.fn.loops = l.fn.loops[:len(l.fn.loops)-1]
	if !l.fn.term {
		l.emit("br label %%%s", head)
	}
	l.block(done)
}

func (l *llGen) jump(label string, isBreak bool) {
	var lp llLoop
	found := false
	for i := len(l.fn.loops) - 1; i >= 0; i-- {
		if label == "" || l.fn.loops[i].label == label {
			lp, found = l.fn.loops[i], true
			break
		}
	}
	if !found {
		l.errorf("internal: break or continue outside its loop")
		return
	}
	l.dropTemps()
	l.dropPending(lp.temps + 1)
	l.dropAllScopes(lp.depth)
	if isBreak {
		l.emit("br label %%%s", lp.brk)
	} else {
		l.emit("br label %%%s", lp.cont)
	}
	l.deadBlock("after.jump")
}

func (l *llGen) forStmt(s *ast.ForStmt) {
	r, ok := unparen(s.Iter).(*ast.RangeExpr)
	if !ok {
		if ii := l.g.info.Iters[s]; ii != nil {
			l.forIter(s, ii)
			return
		}
		l.errorf("%s: the llvm backend cannot iterate this", s.At)
		return
	}
	var v *types.Var
	switch p := s.Pattern.(type) {
	case *ast.BindPat:
		v = l.g.info.Defs[p]
	case *ast.WildcardPat:
	default:
		l.errorf("%s: the llvm backend does not support this loop pattern yet", s.At)
		return
	}
	var et types.Type
	if v != nil {
		et = l.g.subst(v.Type)
	} else {
		et = l.typeOf(r.Hi)
		if b := basicOf(l.typeOf(r.Lo)); b != nil && !isUntypedT(l.rawType(r.Lo)) {
			et = l.typeOf(r.Lo)
		}
	}
	lo := l.coerce(l.expr(r.Lo, et), et).v
	hi := l.coerce(l.expr(r.Hi, et), et).v
	l.flushTemps()
	ty := l.scalar(et)
	// A plain alloca: nothing a panic cleans up reads the counter,
	// and out of the frame, which escapes, it is a register.
	iv := l.allocaPlain(ty, 8, "i")
	l.emit("store %s %s, ptr %s", ty, lo, iv)
	head, body, next, done := l.label("for"), l.label("forbody"), l.label("fornext"), l.label("endfor")
	l.emit("br label %%%s", head)
	l.block(head)
	cur := l.tmp()
	l.emit("%s = load %s, ptr %s", cur, ty, iv)
	cmp := "slt"
	if b := basicOf(et); b != nil && !isSignedKind(b) {
		cmp = "ult"
	}
	if r.Inclusive {
		cmp = strings.Replace(cmp, "lt", "le", 1)
	}
	c := l.tmp()
	l.emit("%s = icmp %s %s %s, %s", c, cmp, ty, cur, hi)
	l.emit("br i1 %s, label %%%s, label %%%s", c, body, done)
	l.block(body)
	l.pushScope()
	if v != nil {
		lv := &llVar{t: et, ptr: l.allocaVar(et, v, sanitize(v.Name()))}
		l.emit("store %s %s, ptr %s", ty, cur, lv.ptr)
		l.fn.vars[v] = lv
		l.ctKeep(lv)
		l.dbgVar(v, lv, false)
	}
	// A jump leaves the body scope and the loop variable with it.
	l.fn.loops = append(l.fn.loops, llLoop{brk: done, cont: next, depth: len(l.fn.scopes) - 1, label: s.Label, temps: len(l.fn.outer)})
	l.blockStmt(s.Body)
	l.fn.loops = l.fn.loops[:len(l.fn.loops)-1]
	if !l.fn.term {
		l.emit("br label %%%s", next)
	}
	l.fn.scopes = l.fn.scopes[:len(l.fn.scopes)-1]
	l.block(next)
	again := l.tmp()
	l.emit("%s = load %s, ptr %s", again, ty, iv)
	if r.Inclusive {
		// Stop before stepping past a bound at the type's maximum.
		last := l.tmp()
		l.emit("%s = icmp eq %s %s, %s", last, ty, again, hi)
		step := l.label("forstep")
		l.emit("br i1 %s, label %%%s, label %%%s", last, done, step)
		l.block(step)
	}
	// The step is taken only below hi, so it cannot overflow: nsw for a
	// signed counter, nuw for an unsigned one or one from a constant lo
	// of at least zero, which LLVM needs to see past a second test of
	// the bound and to know the counter is never negative.
	wrap := "nsw"
	if b := basicOf(et); b != nil && !isSignedKind(b) {
		wrap = "nuw"
	} else if lo != "" && lo[0] >= '0' && lo[0] <= '9' {
		wrap = "nuw nsw"
	}
	inc := l.tmp()
	l.emit("%s = add %s %s %s, 1", inc, wrap, ty, again)
	l.emit("store %s %s, ptr %s", ty, inc, iv)
	l.backEdge(s, head)
	l.block(done)
}

func isUntypedT(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && b.IsUntyped()
}

// typeOf is the type of an expression; identifiers are resolved through
// their objects, since the checker records types for values only.
func (l *llGen) typeOf(e ast.Expr) types.Type {
	if id, ok := unparen(e).(*ast.Ident); ok {
		if v, ok := l.g.info.Uses[id].(*types.Var); ok {
			return l.g.subst(v.Type)
		}
	}
	return l.g.typeOf(e)
}

func (l *llGen) rawType(e ast.Expr) types.Type {
	if id, ok := unparen(e).(*ast.Ident); ok {
		if v, ok := l.g.info.Uses[id].(*types.Var); ok {
			return l.g.subst(v.Type)
		}
	}
	return l.g.rawType(e)
}

// rawType is the checker's type of an expression before defaults.
func (g *Gen) rawType(e ast.Expr) types.Type {
	t := g.info.Types[e]
	if t == nil {
		return types.Typ[types.Invalid]
	}
	return g.subst(t)
}

// ---------------------------------------------------------------------------
// Expressions

// coerce converts an untyped constant's value to the wanted type; a
// typed value passes through.
func (l *llGen) coerce(v llVal, want types.Type) llVal {
	if want == nil || !l.isScalar(want) {
		return v
	}
	if v.t == nil || !l.isScalar(v.t) {
		return v
	}
	from, to := l.scalar(v.t), l.scalar(want)
	if from == to {
		v.t = want
		return v
	}
	// Only an untyped constant arrives with a type other than its
	// context's; the checker typed everything else.
	fb, tb := basicOf(v.t), basicOf(want)
	if fb == nil || tb == nil {
		l.errorf("the llvm backend cannot convert %s to %s", v.t, want)
		return v
	}
	if fb.IsHalf() || tb.IsHalf() {
		if r, ok := l.halfConvert(v, want); ok {
			return r
		}
		v = llVal{t: types.Typ[types.F64], v: l.halfToF64(fb, v.v)}
		from = "double"
	}
	r := l.tmp()
	switch {
	case isFloatKind(tb) && isFloatKind(fb):
		if to == "double" {
			l.emit("%s = fpext float %s to double", r, v.v)
		} else {
			l.emit("%s = fptrunc double %s to float", r, v.v)
		}
	case isFloatKind(tb):
		if fb != nil && isSignedKind(fb) {
			l.emit("%s = sitofp %s %s to %s", r, from, v.v, to)
		} else {
			l.emit("%s = uitofp %s %s to %s", r, from, v.v, to)
		}
	case isFloatKind(fb):
		l.emit("%s = fptosi %s %s to %s", r, from, v.v, to)
	default:
		fbits, tbits := intBits(fb), intBits(tb)
		switch {
		case tbits < fbits:
			l.emit("%s = trunc %s %s to %s", r, from, v.v, to)
		case fb != nil && isSignedKind(fb):
			l.emit("%s = sext %s %s to %s", r, from, v.v, to)
		default:
			l.emit("%s = zext %s %s to %s", r, from, v.v, to)
		}
	}
	return llVal{t: want, v: r}
}

func (l *llGen) expr(e ast.Expr, want types.Type) llVal {
	if lit := l.g.info.FnAdapts[e]; lit != nil {
		// A function that lends, where one that keeps is wanted: the
		// closure that stands for it (checker's fnadapt.go).
		return l.expr(lit, want)
	}
	if l.g.sharedGlobal(e) != nil {
		// A package-level let mut's place: each word read atomically
		// (globalatomic.go, SPEC §11.18).
		return l.sharedLoad(l.g.subst(l.typeOf(e)), l.place(e))
	}
	if lit := l.g.info.Literals[e]; lit != nil {
		// The object the C unit defines: read in place where the type
		// is trivial, copied into a temporary of its own where it owns
		// something, as genLiteral does.
		name, ok := l.g.literalGlobal(lit, true)
		if !ok {
			return llVal{t: types.Typ[types.Invalid], v: "undef"}
		}
		t := lit.Type
		if l.isScalar(t) {
			l.declare(name, fmt.Sprintf("@%s = external global %s", name, l.mem(t)))
		} else {
			l.declare(name, fmt.Sprintf("@%s = external global i8", name))
		}
		if isTrivial(t) {
			return llVal{t: t, v: l.load(t, "@"+name), place: true}
		}
		out := l.allocaFor(t, "lit")
		l.emit("call void @%s(ptr %s, ptr @%s)", l.copyBridge(t), out, name)
		if l.isScalar(t) {
			return llVal{t: t, v: l.load(t, out), tmp: l.newTemp(t, out)}
		}
		return llVal{t: t, v: out, tmp: l.newTemp(t, out)}
	}
	if l.g.info.XlTemps[e] {
		if _, fs := e.(*ast.FString); !fs {
			// An operand counts a borrow until e has been evaluated.
			op := checker.XlOp{Expr: e}
			l.xlBinding(op)
			v := l.expr0(e, want)
			delete(l.fn.xlScope, op)
			l.xlFinish(op)
			return v
		}
	}
	return l.expr0(e, want)
}

func (l *llGen) expr0(e ast.Expr, want types.Type) llVal {
	l.coverExpr(e)
	l.dbgCall(e)
	if l.fn.placing > 0 || l.fn.reading > 0 {
		// An operand inside a place is its own expression.
		p, r := l.fn.placing, l.fn.reading
		l.fn.placing, l.fn.reading = 0, 0
		defer func() { l.fn.placing, l.fn.reading = p, r }()
	}
	if f := l.g.info.Consts[e]; f != nil {
		// Folded by the checker in the type it took (SPEC §4.2).
		t := l.g.typeOf(e)
		if b := halfBasic(t); b != nil {
			if f.IsFloat {
				return llVal{t: t, v: halfBits(b, f.Float)}
			}
			n, _ := new(big.Float).SetInt(f.Int).Float64()
			return llVal{t: t, v: halfBits(b, n)}
		}
		if f.IsFloat {
			return llVal{t: t, v: floatLitOf(t, f.Float)}
		}
		return llVal{t: t, v: f.Int.String()}
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return l.expr(x.X, want)
	case *ast.BasicLit:
		return l.lit(x, want)
	case *ast.Ident:
		if vi := l.g.info.Variants[x]; vi != nil {
			return l.variantValue(vi, nil, x.At)
		}
		return l.ident(x)
	case *ast.UnaryExpr:
		if x.Op == token.LARROW {
			return l.recvExpr(x)
		}
		return l.unary(x, want)
	case *ast.BinaryExpr:
		return l.binaryExpr(x, want)
	case *ast.CallExpr:
		return l.call(x, want)
	case *ast.IndexExpr:
		if l.g.info.IndexMuts[x] != nil {
			t := l.typeOf(x)
			return llVal{t: t, v: l.load(t, l.place(x)), place: true}
		}
		if call := l.g.info.OpCalls[x]; call != nil {
			return l.expr(call, want) // m[i, j] on a type with its own index()
		}
		if r, ok := x.Index[0].(*ast.RangeExpr); ok {
			return l.sliceExpr(x, r)
		}
		t := l.typeOf(x)
		ptr := l.indexPtr(x)
		return llVal{t: t, v: l.load(t, ptr), place: true}
	case *ast.SelectorExpr:
		if vi := l.g.info.Variants[x]; vi != nil {
			return l.variantValue(vi, nil, x.At)
		}
		return l.selector(x)
	case *ast.StructLit:
		return l.structLit(x)
	case *ast.ArrayLit:
		if inner := l.g.info.Erased[x]; inner != nil {
			return l.expr(inner, want) // [] where a List is wanted: [T][]
		}
		return l.arrayLit(x, want)
	case *ast.FString:
		return l.fstring(x)
	case *ast.CmdLit:
		return l.expr(l.g.info.Erased[x], want) // the block that builds its Pipeline
	case *ast.CollectionLit:
		return l.expr(l.g.info.Erased[x], want) // the block that builds the collection
	case *ast.OrExpr:
		return l.orExpr(x, want)
	case *ast.TupleLit:
		if len(x.Elems) == 0 {
			return llVal{t: types.Unit, v: "undef"}
		}
		return l.tupleLit(x, want)
	case *ast.MatchExpr:
		return l.matchExpr(x, want)
	case *ast.TryExpr:
		return l.tryExpr(x)
	case *ast.FuncLit:
		return l.closureValue(x)
	case *ast.RefExpr:
		return l.refExpr(x)
	case *ast.ChanExpr:
		return l.chanExpr(x)
	case *ast.BlockExpr:
		rt := l.g.typeOf(x)
		if want != nil {
			rt = want
		}
		if isUnit(rt) || isNeverT(rt) {
			l.blockValue(x.Block, rt, "")
			return llVal{t: rt, v: "undef"}
		}
		res := l.allocaFor(rt, "bv")
		l.markBorrowRes(res, l.g.info.Borrowed[x])
		l.noteResult(x, rt)
		l.blockValue(x.Block, rt, res)
		out := llVal{t: rt, v: l.load(rt, res)}
		out.tmp = l.resultTemp(rt, res)
		if l.g.info.Borrowed[x] {
			out.place = true
		}
		return out
	case *ast.IfExpr:
		rt := l.g.typeOf(x)
		if want != nil {
			rt = want
		}
		if isUnit(rt) || isNeverT(rt) {
			l.ifStmt(x.If)
			return llVal{t: rt, v: "undef"}
		}
		res := l.allocaFor(rt, "iv")
		l.markBorrowRes(res, l.g.info.Borrowed[x])
		l.noteResult(x, rt)
		l.ifValue(x.If, rt, res)
		out := llVal{t: rt, v: l.load(rt, res)}
		out.tmp = l.resultTemp(rt, res)
		if l.g.info.Borrowed[x] {
			out.place = true
		}
		return out
	case *ast.ControlExpr:
		switch x.Kind {
		case token.RETURN:
			l.returnStmt(&ast.ReturnStmt{At: x.At, Value: x.Value})
		case token.BREAK:
			l.jump(x.Label, true)
		case token.CONTINUE:
			l.jump(x.Label, false)
		}
		return llVal{t: types.Typ[types.Never], v: "undef"}
	}
	l.errorf("%s: the llvm backend does not support this expression yet", e.Pos())
	return llVal{t: types.Typ[types.Invalid], v: "undef"}
}

func (l *llGen) lit(x *ast.BasicLit, want types.Type) llVal {
	// A literal in a pattern has no recorded type: the context's holds.
	raw, known := l.g.info.Types[x]
	var t types.Type
	if known {
		t = l.g.typeOf(x)
		raw = l.g.subst(raw)
	} else {
		t, raw = want, nil
	}
	if want != nil && (!known || isUntypedT(raw)) && l.isScalar(want) {
		t = want
	}
	if t == nil {
		t = l.g.typeOf(x)
	}
	switch x.Kind {
	case token.INT:
		if isFloatKind(basicOf(t)) || halfBasic(t) != nil {
			f, _ := strconv.ParseFloat(strings.ReplaceAll(x.Lit, "_", ""), 64)
			return llVal{t: t, v: floatLitOf(t, f)}
		}
		lit := strings.ReplaceAll(x.Lit, "_", "")
		n := new(big.Int)
		if _, ok := n.SetString(lit, 0); !ok {
			l.errorf("%s: the llvm backend does not handle this constant yet", x.At)
			return llVal{t: t, v: "0"}
		}
		// A decimal of any width: LLVM reads it into the type's bits.
		return llVal{t: t, v: n.String()}
	case token.RUNE:
		r := []rune(unescape(x.Lit))
		v := int32(0)
		if len(r) > 0 {
			v = int32(r[0])
		}
		// A literal of one byte is a u8 where the checker made it one,
		// or where the pattern it stands in matches one.
		switch {
		case want != nil && basicOf(want) != nil && (basicOf(want).Kind == types.Rune || basicOf(want).Kind == types.U8):
			t = want
		case known && basicOf(t) != nil && basicOf(t).Kind == types.U8:
		default:
			t = types.Typ[types.Rune]
		}
		return llVal{t: t, v: strconv.FormatInt(int64(v), 10)}
	case token.FLOAT:
		f, _ := strconv.ParseFloat(strings.ReplaceAll(x.Lit, "_", ""), 64)
		return llVal{t: t, v: floatLitOf(t, f)}
	case token.TRUE:
		return llVal{t: types.Typ[types.Bool], v: "true"}
	case token.FALSE:
		return llVal{t: types.Typ[types.Bool], v: "false"}
	case token.NIL:
		if want == nil || !l.isScalar(want) {
			want = t
		}
		return llVal{t: want, v: "null"}
	case token.STRING, token.RAWSTRING:
		s := unescape(x.Lit)
		if x.Kind == token.RAWSTRING {
			// The lexer keeps what lies between the quotes, as it is.
			s = x.Lit
		}
		return l.stringValue(s)
	}
	l.errorf("%s: the llvm backend does not support this literal yet", x.At)
	return llVal{t: t, v: "undef"}
}

// scalarConst spells a package-level constant of a number, a bool or a
// rune as an immediate, so that a use of it is the value and not a
// load of the global the C unit defines. A float is one only when its
// C spelling is a plain literal.
func (l *llGen) scalarConst(v *types.Var) (string, bool) {
	if l.fn != nil && l.fn.placing > 0 {
		return "", false
	}
	c := l.g.scalarConst(v)
	if c == nil {
		return "", false
	}
	switch c.kind {
	case constInt:
		return c.i.String(), true
	case constBool:
		return strconv.FormatBool(c.b), true
	case constFloat:
		// A negated constant is spelled -(x), any number of times.
		text, neg := c.f, false
		for strings.HasPrefix(text, "-(") && strings.HasSuffix(text, ")") {
			text, neg = text[2:len(text)-1], !neg
		}
		f, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return "", false
		}
		if neg {
			f = -f
		}
		if b, ok := v.Type.(*types.Basic); ok && b.Kind == types.F32 {
			f = float64(float32(f))
		}
		if b := halfBasic(v.Type); b != nil {
			return halfBits(b, f), true
		}
		return floatLit(f), true
	}
	return "", false
}

// floatLitOf spells a float constant of type t. LLVM writes a float as
// the double it widens to and refuses one that no float holds, so a
// literal that lands in an f32 is rounded to one first, as C does.
func floatLitOf(t types.Type, f float64) string {
	if b := basicOf(t); b != nil && b.Kind == types.F32 {
		f = float64(float32(f))
	}
	if b := halfBasic(t); b != nil {
		return halfBits(b, f)
	}
	return floatLit(f)
}

// floatLit spells a double as LLVM wants it: an exact hex pattern.
func floatLit(f float64) string {
	return fmt.Sprintf("0x%016X", math.Float64bits(f))
}

// stringValue builds a dx_string over a literal of the C unit, which
// is immortal: never counted, never dropped.
func (l *llGen) stringValue(s string) llVal {
	ref := l.g.stringLit(s) // emits the literal; its C name is dxl_N
	name := strings.TrimSuffix(strings.TrimPrefix(ref, "dx_str_lit((dx_strbuf *)&"), ")")
	l.declare(name, fmt.Sprintf("@%s = external global i8", name))
	st := types.Typ[types.String]
	p := l.allocaFor(st, "str")
	l.emit("store ptr @%s, ptr %s", name, p)
	l.emit("store i64 0, ptr %s", l.gep(p, l.lenOff()))
	l.emit("store i64 %d, ptr %s", len(s), l.gep(p, l.lenOff()+8))
	// The slot is the statement's, like a temporary's: without this a
	// function kept one for every literal it passes by address.
	l.scratch(p, st)
	return llVal{t: st, v: p, place: true}
}

func (l *llGen) ident(x *ast.Ident) llVal {
	if f := l.g.info.FuncRefs[x]; f != nil {
		return l.funcRefValue(x, f)
	}
	obj := l.g.info.Uses[x]
	switch o := obj.(type) {
	case *types.Var:
		if lv := l.fn.vars[o]; lv != nil {
			return llVal{t: lv.t, v: l.load(lv.t, lv.ptr), place: true}
		}
		if cv := l.g.globals[o]; cv != nil {
			t := cv.typ
			if lit, ok := l.scalarConst(o); ok {
				return llVal{t: t, v: lit}
			}
			if l.isScalar(t) {
				l.declare(cv.symbol(), fmt.Sprintf("@%s = external global %s", cv.symbol(), l.mem(t)))
			} else {
				l.declare(cv.symbol(), fmt.Sprintf("@%s = external global i8", cv.symbol()))
			}
			return llVal{t: t, v: l.load(t, "@"+cv.symbol()), place: true}
		}
		l.errorf("%s: the llvm backend cannot reach %s yet", x.At, x.Name)
	case *types.TypeName:
		// A constant parameter used as a value.
		if n, t, ok := constParam(o, l.fn.inst.binds); ok {
			// A decimal of any width: LLVM reads it into the type's bits.
			return llVal{t: t, v: n.String()}
		}
		l.errorf("%s: the llvm backend does not support %s here yet", x.At, x.Name)
	default:
		l.errorf("%s: the llvm backend does not support %s here yet", x.At, x.Name)
	}
	return llVal{t: types.Typ[types.Invalid], v: "undef"}
}

// place returns the address of an assignable expression.
func (l *llGen) place(e ast.Expr) string {
	l.fn.placing++
	defer func() { l.fn.placing-- }()
	switch x := unparen(e).(type) {
	case *ast.UnaryExpr:
		if x.Op == token.MUL {
			return l.expr(x.X, nil).v
		}
	case *ast.Ident:
		if v, ok := l.g.info.Uses[x].(*types.Var); ok {
			if lv := l.fn.vars[v]; lv != nil {
				return lv.ptr
			}
			if cv := l.g.globals[v]; cv != nil {
				l.ident(x)
				return "@" + cv.symbol()
			}
		}
	case *ast.IndexExpr:
		if call := l.g.info.IndexMuts[x]; call != nil {
			return l.expr(call, nil).v // the place index_mut returns
		}
		if call := l.g.info.OpCalls[x]; call != nil {
			return l.place(call) // a value in memory, as a call's is
		}
		return l.indexPtr(x)
	case *ast.SelectorExpr:
		sel := l.g.info.Selections[x]
		if sel != nil && sel.Kind == checker.SelField && (sel.Raw || sel.Derefs > 0) {
			p, _ := l.handleField(x, sel, true)
			return p
		}
		if sel != nil && sel.Kind == checker.SelField {
			var base string
			switch unparen(x.X).(type) {
			case *ast.Ident, *ast.IndexExpr, *ast.SelectorExpr, *ast.UnaryExpr:
				base = l.place(x.X)
			default:
				// A field of a value that is not a place, such as a
				// call's result: the value sits in memory already,
				// unless it is a scalar, which is put there.
				v := l.expr(x.X, nil)
				base = v.v
				if l.isScalar(v.t) {
					base = l.allocaFor(v.t, "base")
					l.store(v.t, base, v.v)
				}
			}
			if l.fn.reading > 0 || l.fn.placing == 0 {
				// Read where it lies: a boxed field is looked through,
				// and its cell copied only for a change.
				p, _ := l.fieldPtr(l.typeOf(x.X), base, selFieldC(x, sel.Field))
				return p
			}
			p, _ := l.fieldPtrW(l.typeOf(x.X), base, selFieldC(x, sel.Field))
			return p
		}
		if sel != nil && sel.Kind == checker.SelPkgMember {
			if v, ok := sel.Obj.(*types.Var); ok {
				if cv := l.g.globalVar(v); cv != nil {
					l.declare(cv.symbol(), fmt.Sprintf("@%s = external global i8", cv.symbol()))
					return "@" + cv.symbol()
				}
			}
		}
	}
	switch unparen(e).(type) {
	case *ast.CallExpr, *ast.TryExpr, *ast.OrExpr, *ast.MatchExpr, *ast.IfExpr, *ast.BlockExpr, *ast.StructLit:
		// A value that is no place, as the receiver of a mut method
		// called on a temporary: it sits in memory for the statement
		// (a scalar is put there) and is dropped with its temporaries.
		l.fn.placing--
		v := l.expr(e, nil)
		l.fn.placing++
		if l.isScalar(v.t) {
			p := l.allocaFor(v.t, "base")
			l.store(v.t, p, v.v)
			return p
		}
		return v.v
	}
	l.errorf("%s: the llvm backend cannot assign through this expression yet", e.Pos())
	return "undef"
}

// indexPtr returns the address of x[i] with its bounds checked.
func (l *llGen) indexPtr(x *ast.IndexExpr) string {
	if r, ok := x.Index[0].(*ast.RangeExpr); ok {
		// &xs[a..b] for a mut slice parameter: a view of the
		// caller's own storage, located as a place is, in memory the
		// callee may write through and narrow.
		l.fn.placing++
		v := l.sliceExpr(x, r)
		l.fn.placing--
		return v.v
	}
	xt := l.typeOf(x.X)
	base := l.exprBase(x.X)
	if n, ok := xt.(*types.Named); ok && isMapType(xt) {
		if l.fn.placing > 0 && l.fn.reading == 0 && l.storagePath(x.X) && l.g.changeable(x.X) && !l.g.hoistedKey(l.fn.uniq, x.X) {
			l.listMut(xt, base) // a value to change, in a table of its own
		}
		// One probe in the C helper; the key goes by address.
		kt := l.g.subst(n.Args[0])
		k := l.lendTo(l.expr(x.Index[0], kt), kt)
		kp := k.v
		if l.isScalar(kt) {
			kp = l.allocaFor(kt, "key")
			l.store(kt, kp, l.coerce(k, kt).v)
		}
		p := l.tmp()
		l.emit("%s = call ptr @%s(ptr %s, ptr %s)", p, l.mapAtBridge(n), base, kp)
		return p
	}
	sizeT := types.Typ[types.Size]
	i := l.coerce(l.expr(x.Index[0], sizeT), sizeT).v
	var items, lenV string
	var elem types.Type
	switch u := types.Underlying(xt).(type) {
	case *types.Array:
		items, lenV, elem = base, strconv.FormatInt(int64(u.Len), 10), u.Elem
	case *types.Slice:
		items = l.tmp()
		l.emit("%s = load ptr, ptr %s%s", items, base, l.tbaa("header"))
		lenV = l.tmp()
		l.emit("%s = load i64, ptr %s%s", lenV, l.gep(base, l.lenOff()), l.tbaa("header"))
		elem = l.g.subst(u.Elem)
	case *types.Basic:
		if u.Kind == types.String || u.Kind == types.Bytes {
			buf := l.tmp()
			l.emit("%s = load ptr, ptr %s", buf, base)
			off := l.tmp()
			l.emit("%s = load i64, ptr %s", off, l.gep(base, l.lenOff()))
			lenV = l.tmp()
			l.emit("%s = load i64, ptr %s", lenV, l.gep(base, l.lenOff()+8))
			data := l.tmp()
			l.emit("%s = getelementptr inbounds i8, ptr %s, i64 %d", data, buf, l.strDataOff())
			items = l.tmp()
			l.emit("%s = getelementptr inbounds i8, ptr %s, i64 %s", items, data, off)
			elem = types.Typ[types.U8]
		}
	case *types.Opaque:
		if lane, n, ok := types.SimdShape(l.g.subst(xt)); ok && types.IsSimd(xt) {
			// A lane, in the vector's memory.
			items, lenV, elem = base, strconv.FormatInt(n, 10), lane
		}
		if n, ok := xt.(*types.Named); ok && n.Obj.Name() == "List" {
			if l.fn.placing > 0 && l.fn.reading == 0 && l.storagePath(x.X) && l.g.changeable(x.X) && !l.g.hoistedKey(l.fn.uniq, x.X) {
				// An element to change: the buffer is made the
				// list's own first.
				l.listMut(xt, base)
			}
			items = l.tmp()
			l.emit("%s = load ptr, ptr %s%s", items, base, l.tbaa("header"))
			lenV = l.tmp()
			l.emit("%s = load i64, ptr %s%s", lenV, l.gep(base, l.lenOff()), l.tbaa("header"))
			elem = l.g.subst(n.Args[0])
		}
		_ = u
	}
	if elem == nil {
		l.errorf("%s: the llvm backend cannot index %s yet", x.At, xt)
		return "undef"
	}
	if !l.g.indexProven(x) {
		// Checked, unless the source alone proves the index within the
		// collection (bounds.go).
		bad := l.tmp()
		l.emit("%s = icmp uge i64 %s, %s", bad, i, lenV)
		if l.g.debug || l.g.sites {
			// A -g build and a test build name the index, the length and
			// the place, as a fast or -g C build does (deox_core.h,
			// DX_SITES).
			l.checkIndexAt(bad, i, lenV, x.Index[0].Pos())
		} else {
			l.check(bad, "index out of range"+releaseHint)
		}
	}
	el := l.layoutOf(elem)
	p := l.tmp()
	l.emit("%s = getelementptr inbounds [%d x i8], ptr %s, i64 %s", p, el.size, items, i)
	if l.isScalar(elem) {
		if l.fn.elemPtrs == nil {
			l.fn.elemPtrs = map[string]bool{}
		}
		l.fn.elemPtrs[p] = true
	}
	return p
}

// exprBase returns a pointer to the storage of an aggregate expression:
// its place when it has one, its temporary otherwise.
func (l *llGen) exprBase(e ast.Expr) string {
	if l.fn.placing == 0 {
		// Not on the way to a place that is changed: a read, which
		// checks nothing behind a handle (handleField).
		l.fn.reading++
		defer func() { l.fn.reading-- }()
	}
	switch x := unparen(e).(type) {
	case *ast.Ident:
		return l.place(x)
	case *ast.IndexExpr:
		if l.g.info.IndexMuts[x] != nil {
			return l.place(x)
		}
		if _, ok := x.Index[0].(*ast.RangeExpr); !ok && l.g.info.OpCalls[x] == nil {
			op := checker.XlOp{Expr: x}
			if l.fn.reading > 0 && l.g.info.XlTemps[x] && l.fn.xlScope[op] == nil {
				// An element read where it lies, of a collection that
				// counts a borrow while the index is evaluated.
				l.xlBinding(op)
				p := l.place(x)
				delete(l.fn.xlScope, op)
				l.xlFinish(op)
				return p
			}
			return l.place(x)
		}
	case *ast.SelectorExpr:
		sel := l.g.info.Selections[x]
		if sel != nil && sel.Bits != nil {
			// A field of a @bits struct is a value, read out of the
			// word, and lies nowhere.
			break
		}
		if sel != nil && sel.Kind == checker.SelField && (sel.Raw || sel.Derefs > 0) {
			p, _ := l.handleField(x, sel, false)
			return p
		}
		if sel != nil && (sel.Kind == checker.SelField || sel.Kind == checker.SelPkgMember) {
			return l.place(x)
		}
	}
	v := l.expr(e, nil)
	return v.v
}

// partOf is the owned temporary a value is, or lies inside: nil for a
// value that is neither.
func (l *llGen) partOf(v llVal) *llPart {
	if v.part != nil {
		return v.part
	}
	if v.tmp != nil {
		return &llPart{tmp: v.tmp}
	}
	return nil
}

func (l *llGen) selector(x *ast.SelectorExpr) llVal {
	if f := l.g.info.FuncRefs[x]; f != nil {
		return l.funcRefValue(x, f)
	}
	sel := l.g.info.Selections[x]
	if sel == nil {
		l.errorf("%s: the llvm backend cannot resolve this selector", x.At)
		return llVal{t: types.Typ[types.Invalid], v: "undef"}
	}
	switch sel.Kind {
	case checker.SelConst:
		return l.expr(sel.Const, sel.Recv) // u32.max: its literal
	case checker.SelField:
		if sel.Bits != nil {
			// The word, located as any field is, and the field's bits.
			var p string
			if sel.Raw || sel.Derefs > 0 {
				p, _ = l.handleField(x, sel, false)
			} else {
				p, _ = l.fieldPtr(l.typeOf(x.X), l.exprBase(x.X), selFieldC(x, sel.Field))
			}
			bl := l.g.bitsOfRecv(sel.Recv)
			return l.bitsRead(bl, sel.Bits, l.load(bl.Backing, p))
		}
		if sel.Raw || sel.Derefs > 0 {
			p, ft := l.handleField(x, sel, false)
			return llVal{t: ft, v: l.load(ft, p), place: true}
		}
		if sel.FromTemp && !isTrivial(l.typeOf(x)) {
			// A field of a temporary: remember where it came from, so
			// that consuming it takes the temporary apart.
			bv := l.expr(x.X, nil)
			if part := l.partOf(bv); part != nil {
				name := selFieldC(x, sel.Field)
				p, ft := l.fieldPtr(bv.t, bv.v, name)
				ft = l.g.subst(ft)
				var step llStep
				off := part.off
				for _, f := range l.layoutOf(bv.t).fields {
					if f.name == name {
						off += f.off
					} else if rt := l.g.subst(f.typ); !isTrivial(rt) {
						addr := l.tmp()
						fmt.Fprintf(&l.fn.entry, "\t%s = getelementptr inbounds i8, ptr %s, i64 %d\n", addr, part.tmp.ptr, part.off+f.off)
						l.fn.derived = append(l.fn.derived, llDerived{name: addr, base: part.tmp.ptr, off: part.off + f.off})
						step.rest = append(step.rest, llTemp{ptr: addr, t: rt})
					}
				}
				steps := append(part.steps[:len(part.steps):len(part.steps)], step)
				return llVal{t: ft, v: l.load(ft, p), place: true, part: &llPart{tmp: part.tmp, off: off, steps: steps}}
			}
			l.errorf("%s: internal: the llvm backend has no temporary to take this field from", x.At)
			return llVal{t: types.Typ[types.Invalid], v: "undef"}
		}
		base := l.exprBase(x.X)
		p, ft := l.fieldPtr(l.typeOf(x.X), base, selFieldC(x, sel.Field))
		return llVal{t: l.g.subst(ft), v: l.load(l.g.subst(ft), p), place: true}
	case checker.SelPkgMember:
		if v, ok := sel.Obj.(*types.Var); ok {
			if cv := l.g.globalVar(v); cv != nil {
				t := cv.typ
				if lit, ok := l.scalarConst(v); ok {
					return llVal{t: t, v: lit}
				}
				if l.isScalar(t) {
					l.declare(cv.symbol(), fmt.Sprintf("@%s = external global %s", cv.symbol(), l.mem(t)))
				} else {
					l.declare(cv.symbol(), fmt.Sprintf("@%s = external global i8", cv.symbol()))
				}
				return llVal{t: t, v: l.load(t, "@"+cv.symbol()), place: true}
			}
		}
	}
	l.errorf("%s: the llvm backend does not support this selector yet", x.At)
	return llVal{t: types.Typ[types.Invalid], v: "undef"}
}

func (l *llGen) structLit(x *ast.StructLit) llVal {
	t := l.g.subst(l.typeOf(x))
	if types.BitsOf(t) != nil {
		return l.bitsLit(x, t)
	}
	p := l.allocaFor(t, "lit")
	st, ok := types.Underlying(t).(*types.Struct)
	if !ok {
		l.errorf("%s: the llvm backend does not support this literal yet", x.At)
		return llVal{t: t, v: p}
	}
	values := make([]ast.Expr, len(x.Fields))
	for i, fi := range x.Fields {
		values[i] = fi.Value
	}
	leaves, mark := laterLeaves(values), len(l.fn.holds)
	var cells []func()
	for i, fi := range x.Fields {
		var ft types.Type
		for _, f := range st.Fields {
			if f.Name == fi.Name {
				ft = l.g.subst(f.Type)
			}
		}
		fp, f := l.fieldSlot(t, p, fieldC(fi.Name))
		v := l.expr(fi.Value, ft)
		if f.boxed {
			// Into a cell of its own (boxed_llvm.go); held as it is,
			// and put in its cell once every operand is in.
			tmp := l.allocaFor(ft, "boxv")
			l.holdingStore(leaves[i], ft, tmp, v, fi.Value)
			if leaves[i] {
				cells = append(cells, func() { l.cellStore(fp, tmp, ft) })
			} else {
				l.cellStore(fp, tmp, ft)
			}
			continue
		}
		l.holdingStore(leaves[i], ft, fp, v, fi.Value)
	}
	l.releaseHolds(mark)
	for _, c := range cells {
		c()
	}
	return llVal{t: t, v: p, tmp: l.newTemp(t, p)}
}

func (l *llGen) arrayLit(x *ast.ArrayLit, want types.Type) llVal {
	t := l.g.subst(l.typeOf(x))
	arr, ok := types.Underlying(t).(*types.Array)
	if !ok && types.IsSimd(t) {
		return l.simdLit(x, t)
	}
	if !ok {
		l.errorf("%s: the llvm backend does not support slice literals yet", x.At)
		return llVal{t: t, v: "undef"}
	}
	p := l.allocaFor(t, "arr")
	if int64(len(x.Elems)) < arr.Len {
		// The elements not given take the default: the whole array is
		// the default first, and the given ones are stored over it.
		l.zeroInit(p, t)
	}
	el := l.layoutOf(arr.Elem)
	if l.g.info.Borrowed[x] {
		// The variadic part of a call: the bits of each argument, which
		// stays where it is and is dropped by its owner.
		for i, e := range x.Elems {
			v := l.lendTo(l.expr(e, arr.Elem), arr.Elem)
			if l.isScalar(arr.Elem) {
				l.store(arr.Elem, l.gep(p, int64(i)*el.size), l.coerce(v, arr.Elem).v)
			} else {
				l.memcpy(l.gep(p, int64(i)*el.size), v.v, arr.Elem)
			}
		}
		return llVal{t: t, v: p}
	}
	leaves, mark := laterLeaves(x.Elems), len(l.fn.holds)
	for i, e := range x.Elems {
		v := l.expr(e, arr.Elem)
		l.holdingStore(leaves[i], arr.Elem, l.gep(p, int64(i)*el.size), v, e)
	}
	l.releaseHolds(mark)
	return llVal{t: t, v: p, tmp: l.newTemp(t, p)}
}

func (l *llGen) fstring(x *ast.FString) llVal {
	sbT := &types.Tuple{Elems: []types.Type{&types.Ptr{Elem: types.Typ[types.U8]}, types.Typ[types.Size], types.Typ[types.Size]}}
	sb := l.allocaFor(sbT, "sb")
	l.scratch(sb, sbT)
	l.memzero(sb, sbT)
	if n, ok := l.g.fstringBound(x); ok {
		l.declare("dx_sb_reserve_exact", "declare void @dx_sb_reserve_exact(ptr, i64)")
		l.emit("call void @dx_sb_reserve_exact(ptr %s, i64 %d)", sb, n)
	}
	// A part that leaves the statement early leaves the builder: the
	// statement drops it on that way out (the C backend's genFString).
	held := false
	for _, part := range x.Parts {
		if part.X != nil && mayLeave(part.X) {
			held = true
			break
		}
	}
	mark := len(l.fn.holds)
	if held {
		l.rtBridge("dxb_rt_sb_drop", "void dxb_rt_sb_drop(dx_sb *sb) { dx_str_drop(dx_sb_into_string(sb)); }", "declare void @dxb_rt_sb_drop(ptr)")
		flag := l.allocaPlain("i8", 1, "sbf")
		l.emit("store i8 1, ptr %s", flag)
		t := &llTemp{ptr: sb, live: true, cond: flag, adopted: true, dropFn: "dxb_rt_sb_drop"}
		l.fn.temps = append(l.fn.temps, t)
		l.fn.holds = append(l.fn.holds, t)
	}
	l.fstringInto(x, sb)
	l.releaseHolds(mark)
	l.rtBridge("dxb_rt_sb_into_string", "void dxb_rt_sb_into_string(dx_string *out, dx_sb *sb) { *out = dx_sb_into_string(sb); }", "declare void @dxb_rt_sb_into_string(ptr, ptr)")
	st := types.Typ[types.String]
	out := l.allocaFor(st, "fstr")
	l.emit("call void @dxb_rt_sb_into_string(ptr %s, ptr %s)", out, sb)
	return llVal{t: st, v: out, tmp: l.newTemp(st, out)}
}

// fstringInto appends the pieces of an f-string to the dx_sb at sb:
// a temporary of fstring's, or the one a string lends for
// s.push(f"..."), as the C backend's genFStringInto.
func (l *llGen) fstringInto(x *ast.FString, sb string) {
	sbT := &types.Tuple{Elems: []types.Type{&types.Ptr{Elem: types.Typ[types.U8]}, types.Typ[types.Size], types.Typ[types.Size]}}
	l.declare("dx_sb_push_bytes", "declare void @dx_sb_push_bytes(ptr, ptr, i64)")
	for i, part := range x.Parts {
		if part.X == nil {
			if text := unescape(part.Text); text != "" {
				l.emit("call void @dx_sb_push_bytes(ptr %s, ptr %s, i64 %d)", sb, l.cstr(text), len(text))
			}
			continue
		}
		// A part may count a borrow until it has been formatted.
		op := checker.XlOp{Expr: x, Part: i + 1}
		if l.g.info.XlTemps[x] {
			l.xlBinding(op)
		}
		func() {
			v := l.expr(part.X, nil)
			for {
				switch v.t.(type) {
				case *types.Ref:
					base, elem := l.derefPtr(v.v, v.t)
					if l.isScalar(elem) {
						v = llVal{t: elem, v: l.load(elem, base), place: true}
					} else {
						v = llVal{t: elem, v: base, place: true}
					}
					continue
				}
				break
			}
			t := v.t
			if l.g.derivesFormat(t) {
				// A struct, an enum, a collection or bytes: the C helper
				// of its derived format (derivefmt.go), handed its address.
				ptr := v.v
				if l.isScalar(t) {
					ptr = l.allocaFor(t, "fv")
					l.store(t, ptr, v.v)
				}
				name := l.fmtBridge(t)
				if part.Spec != "" {
					tmp := l.allocaFor(sbT, "sbpad")
					l.memzero(tmp, sbT)
					l.emit("call void @%s(ptr %s, ptr %s)", name, tmp, ptr)
					l.rtBridge("dxb_rt_push_fmt_sb", "void dxb_rt_push_fmt_sb(dx_sb *sb, dx_sb *tmp, const char *spec, int64_t n) { dx_string s = dx_sb_into_string(tmp); dx_sb_push_fmt_str(sb, s, spec, (dx_size)n); dx_str_drop(s); }", "declare void @dxb_rt_push_fmt_sb(ptr, ptr, ptr, i64)")
					l.emit("call void @dxb_rt_push_fmt_sb(ptr %s, ptr %s, ptr %s, i64 %d)", sb, tmp, l.cstr(part.Spec), len(part.Spec))
					return
				}
				l.emit("call void @%s(ptr %s, ptr %s)", name, sb, ptr)
				return
			}
			if _, named := t.(*types.Named); named && part.Spec != "" {
				// The spec applies to the text the value formats to.
				tmp := l.allocaFor(sbT, "sbpad")
				l.memzero(tmp, sbT)
				if l.pushFormatted(tmp, v) {
					l.rtBridge("dxb_rt_push_fmt_sb", "void dxb_rt_push_fmt_sb(dx_sb *sb, dx_sb *tmp, const char *spec, int64_t n) { dx_string s = dx_sb_into_string(tmp); dx_sb_push_fmt_str(sb, s, spec, (dx_size)n); dx_str_drop(s); }", "declare void @dxb_rt_push_fmt_sb(ptr, ptr, ptr, i64)")
					l.emit("call void @dxb_rt_push_fmt_sb(ptr %s, ptr %s, ptr %s, i64 %d)", sb, tmp, l.cstr(part.Spec), len(part.Spec))
					return
				}
			}
			if _, named := t.(*types.Named); named && l.pushFormatted(sb, v) {
				return
			}
			b := basicOf(t)
			spec := part.Spec
			if b != nil && spec != "" && (b.Kind == types.Bool || b.Kind == types.Rune) {
				// A width or an alignment applies to the text a bool or
				// a rune formats to, as it does in the C backend.
				tmp := l.allocaFor(sbT, "sbpad")
				l.memzero(tmp, sbT)
				if b.Kind == types.Bool {
					l.declare("dx_sb_push_bool", "declare void @dx_sb_push_bool(ptr, i1 zeroext)")
					l.emit("call void @dx_sb_push_bool(ptr %s, i1 zeroext %s)", tmp, v.v)
				} else {
					l.declare("dx_sb_push_rune", "declare void @dx_sb_push_rune(ptr, i32)")
					l.emit("call void @dx_sb_push_rune(ptr %s, i32 %s)", tmp, v.v)
				}
				l.rtBridge("dxb_rt_push_fmt_sb", "void dxb_rt_push_fmt_sb(dx_sb *sb, dx_sb *tmp, const char *spec, int64_t n) { dx_string s = dx_sb_into_string(tmp); dx_sb_push_fmt_str(sb, s, spec, (dx_size)n); dx_str_drop(s); }", "declare void @dxb_rt_push_fmt_sb(ptr, ptr, ptr, i64)")
				l.emit("call void @dxb_rt_push_fmt_sb(ptr %s, ptr %s, ptr %s, i64 %d)", sb, tmp, l.cstr(spec), len(spec))
				return
			}
			switch {
			case b != nil && (b.Kind == types.String || b.Kind == types.Bytes):
				if spec != "" {
					l.rtBridge("dxb_rt_push_fmt_str", "void dxb_rt_push_fmt_str(dx_sb *sb, const dx_string *s, const char *spec, int64_t n) { dx_sb_push_fmt_str(sb, *s, spec, (dx_size)n); }", "declare void @dxb_rt_push_fmt_str(ptr, ptr, ptr, i64)")
					l.emit("call void @dxb_rt_push_fmt_str(ptr %s, ptr %s, ptr %s, i64 %d)", sb, v.v, l.cstr(spec), len(spec))
				} else {
					l.rtBridge("dxb_rt_push_str", "void dxb_rt_push_str(dx_sb *sb, const dx_string *s) { dx_sb_push_str(sb, *s); }", "declare void @dxb_rt_push_str(ptr, ptr)")
					l.emit("call void @dxb_rt_push_str(ptr %s, ptr %s)", sb, v.v)
				}
			case b != nil && b.Kind == types.Bool:
				l.declare("dx_sb_push_bool", "declare void @dx_sb_push_bool(ptr, i1 zeroext)")
				l.emit("call void @dx_sb_push_bool(ptr %s, i1 zeroext %s)", sb, v.v)
			case b != nil && b.Kind == types.Rune:
				l.declare("dx_sb_push_rune", "declare void @dx_sb_push_rune(ptr, i32)")
				l.emit("call void @dx_sb_push_rune(ptr %s, i32 %s)", sb, v.v)
			case b != nil && (isFloatKind(b) || b.IsHalf()):
				d := l.coerce(v, types.Typ[types.F64]).v
				if spec != "" {
					l.declare("dx_sb_push_fmt_f64", "declare void @dx_sb_push_fmt_f64(ptr, double, ptr, i64)")
					l.emit("call void @dx_sb_push_fmt_f64(ptr %s, double %s, ptr %s, i64 %d)", sb, d, l.cstr(spec), len(spec))
				} else {
					l.declare("dx_sb_push_f64", "declare void @dx_sb_push_f64(ptr, double)")
					l.emit("call void @dx_sb_push_f64(ptr %s, double %s)", sb, d)
				}
			case b != nil && l.isScalar(t) && intBits(b) == 128:
				fn := map[bool]string{true: "i128", false: "u128"}[isSignedKind(b)]
				if l.hasInt128() {
					l.declare("dx_sb_push_"+fn, fmt.Sprintf("declare void @dx_sb_push_%s(ptr, i128)", fn))
					l.emit("call void @dx_sb_push_%s(ptr %s, i128 %s)", fn, sb, v.v)
				} else {
					// dx_i128 is a struct there, which C passes as it
					// will: the value goes by address (i128ByAddr).
					name := "dxb_rt_push_" + fn
					l.rtBridge(name, fmt.Sprintf("void %s(dx_sb *sb, dx_%s const *v) { dx_sb_push_%s(sb, *v); }", name, fn, fn), fmt.Sprintf("declare void @%s(ptr, ptr)", name))
					l.emit("call void @%s(ptr %s, ptr %s)", name, sb, l.i128ByAddr(v.v))
				}
			case b != nil && l.isScalar(t) && intBits(b) <= 64:
				signed := isSignedKind(b)
				wide := l.coerce(v, map[bool]types.Type{true: types.Typ[types.Int], false: types.Typ[types.Uint]}[signed]).v
				fn := map[bool]string{true: "int", false: "uint"}[signed]
				if spec != "" {
					l.declare("dx_sb_push_fmt_"+fn, fmt.Sprintf("declare void @dx_sb_push_fmt_%s(ptr, i64, ptr, i64)", fn))
					l.emit("call void @dx_sb_push_fmt_%s(ptr %s, i64 %s, ptr %s, i64 %d)", fn, sb, wide, l.cstr(spec), len(spec))
				} else {
					l.declare("dx_sb_push_"+fn, fmt.Sprintf("declare void @dx_sb_push_%s(ptr, i64)", fn))
					l.emit("call void @dx_sb_push_%s(ptr %s, i64 %s)", fn, sb, wide)
				}
			default:
				l.errorf("%s: the llvm backend cannot format %s yet", part.X.Pos(), t)
			}
		}()
		if l.g.info.XlTemps[x] {
			delete(l.fn.xlScope, op)
			l.xlFinish(op)
		}
	}
}

// orExpr unwraps an Option or Result, falling back to the right side.
func (l *llGen) orExpr(x *ast.OrExpr, want types.Type) llVal {
	xv := l.expr(x.X, nil)
	n, ok := xv.t.(*types.Named)
	if !ok {
		l.errorf("%s: the llvm backend cannot unwrap %s", x.At, xv.t)
		return llVal{t: types.Typ[types.Invalid], v: "undef"}
	}
	inner := n.Args[0]
	if _, niche := l.g.optNiche(xv.t); niche {
		return l.orNiche(x, xv, l.g.subst(inner))
	}
	lo := l.layoutOf(xv.t)
	vname := "Some"
	if n.Origin() == l.g.resultType {
		vname = "Ok"
	}
	fields := lo.variants[vname]
	if len(fields) != 1 {
		l.errorf("%s: internal: %s has no payload", x.At, xv.t)
		return llVal{t: inner, v: "undef"}
	}
	owned := !l.g.info.Borrowed[x.X] && !isTrivial(xv.t)
	if in := l.g.subst(inner); !isTrivial(in) {
		l.noteOwn(x, "or", ownedOrLent(owned), in)
	}
	if owned {
		// The payload moves out: the shell is not dropped, and a variable
		// it came from holds nothing any more. Taken before the payload's
		// address, which is then the value's where it went (moveWiped).
		xv = l.consume(xv, x.X)
	}
	payload := l.gep(xv.v, lo.unionOff+fields[0].off)
	tag := l.tmp()
	l.emit("%s = load i32, ptr %s", tag, xv.v)
	// The tag of what goes on: Some's as the prelude declares it, or Ok's.
	good := 0
	if vname == "Some" {
		good = l.g.optTag("Some")
	}
	isSome := l.tmp()
	l.emit("%s = icmp eq i32 %s, %d", isSome, tag, good)
	some, els, done := l.label("some"), l.label("none"), l.label("endor")
	fb := l.fallbackFlag(owned)
	mark, made := l.fn.body.Len(), len(l.fn.temps)
	l.emit("br i1 %s, label %%%s, label %%%s", isSome, some, els)
	var res string
	if l.isScalar(inner) {
		res = l.allocaFor(inner, "or")
		l.block(some)
		l.store(inner, res, l.load(inner, payload))
		l.emit("br label %%%s", done)
	} else {
		res = l.allocaFor(inner, "or")
		if !owned {
			// A copy of what the subject lends.
			l.wipeLentCopy(res, inner)
		}
		l.block(some)
		l.memcpy(res, payload, inner)
		l.emit("br label %%%s", done)
	}
	l.block(els)
	if owned && vname == "Ok" {
		// The error payload, if any, is dropped on the fallback path.
		errT := l.g.subst(n.Args[1])
		if fn := l.dropBridge(errT); fn != "" {
			l.emit("call void @%s(ptr %s)", fn, l.gep(xv.v, lo.unionOff+lo.variants["Err"][0].off))
		}
	}
	fv := l.neverSafe(x.Fallback, inner)
	if !l.fn.term {
		if owned {
			fv = l.consume(fv, x.Fallback)
		} else if fv.tmp != nil {
			l.condTemp(fv.tmp, fb)
		}
		l.pathTemps(mark, made)
		if l.isScalar(inner) {
			l.store(inner, res, l.coerce(fv, inner).v)
		} else {
			l.memcpy(res, fv.v, inner)
		}
		l.emit("br label %%%s", done)
	}
	l.block(done)
	out := llVal{t: inner, v: l.load(inner, res)}
	if owned && !l.isScalar(inner) {
		out.tmp = l.newTemp(inner, res)
	}
	return out
}

// ---------------------------------------------------------------------------
// Operators

func (l *llGen) unary(x *ast.UnaryExpr, want types.Type) llVal {
	if call := l.g.info.OpCalls[x]; call != nil {
		return l.expr(call, want) // -a on a type with its own neg()
	}
	switch x.Op {
	case token.AND:
		if pt, ok := l.g.subst(l.g.typeOf(x)).(*types.Ptr); ok {
			// A raw pointer to the place.
			return llVal{t: pt, v: l.place(x.X)}
		}
		if pt, ok := want.(*types.Ptr); ok {
			// The address a raw pointer parameter takes.
			return llVal{t: pt, v: l.place(x.X)}
		}
		// A mutable borrow at a call site: the place itself.
		return llVal{t: l.typeOf(x.X), v: l.place(x.X), place: true}
	case token.MUL:
		// Reading through a raw pointer.
		p := l.expr(x.X, nil)
		t := l.g.subst(l.g.typeOf(x))
		if l.isScalar(t) {
			return llVal{t: t, v: l.load(t, p.v), place: true}
		}
		return llVal{t: t, v: p.v, place: true}
	case token.NOT:
		v := l.cond(x.X)
		r := l.tmp()
		l.emit("%s = xor i1 %s, true", r, v)
		return llVal{t: types.Typ[types.Bool], v: r}
	case token.SUB:
		v := l.expr(x.X, want)
		t := v.t
		if want != nil && isUntypedT(l.rawType(x.X)) {
			v = l.coerce(v, want)
			t = want
		}
		b := basicOf(t)
		if b != nil && b.IsHalf() {
			return l.halfNeg(v, t)
		}
		r := l.tmp()
		if isFloatKind(b) {
			l.emit("%s = fneg %s %s", r, l.scalar(t), v.v)
			return llVal{t: t, v: r}
		}
		if lit, ok := unparen(x.X).(*ast.BasicLit); ok && lit.Kind == token.INT && v.v != "0" {
			// A negative constant is spelled as one: the smallest
			// value of a type has no positive literal to negate.
			return llVal{t: t, v: "-" + v.v}
		}
		return l.binary(token.SUB, llVal{t: t, v: "0"}, v, t, x.At)
	case token.TILDE:
		v := l.expr(x.X, want)
		r := l.tmp()
		l.emit("%s = xor %s %s, -1", r, l.scalar(v.t), v.v)
		return llVal{t: v.t, v: r}
	}
	l.errorf("%s: the llvm backend does not support this operator yet", x.At)
	return llVal{t: types.Typ[types.Invalid], v: "undef"}
}

func (l *llGen) binaryExpr(x *ast.BinaryExpr, want types.Type) llVal {
	if call := l.g.info.OpCalls[x]; call != nil {
		return l.expr(call, want) // a + b on a type with its own add()
	}
	if inner := l.g.info.Erased[x]; inner != nil {
		return l.expr(inner, want) // x * m: a unit attached, nothing multiplied
	}
	switch x.Op {
	case token.LAND, token.LOR:
		a := l.cond(x.X)
		rhs, done := l.label("rhs"), l.label("endlogic")
		from := l.curBlockRef()
		if x.Op == token.LAND {
			l.emit("br i1 %s, label %%%s, label %%%s", a, rhs, done)
		} else {
			l.emit("br i1 %s, label %%%s, label %%%s", a, done, rhs)
		}
		l.block(rhs)
		// What the right side makes exists only when it ran: it is
		// dropped here, not with the statement.
		l.pushTemps()
		b := l.cond(x.Y)
		l.flushTemps()
		l.popTemps()
		fromRhs := l.curBlockRef()
		l.emit("br label %%%s", done)
		l.block(done)
		r := l.tmp()
		short := "false"
		if x.Op == token.LOR {
			short = "true"
		}
		l.emit("%s = phi i1 [ %s, %%%s ], [ %s, %%%s ]", r, short, from, b, fromRhs)
		return llVal{t: types.Typ[types.Bool], v: r}
	}
	if tt := l.g.info.TagTests[x]; tt != nil {
		// opt == None on an Option whose payload == cannot compare:
		// which variant it is, and nothing of what it holds.
		l.pushScope()
		l.tagTest = true
		subj, owned, st := l.subject(tt.Value, false)
		l.tagTest = false
		is := l.variantTagCond(tt.Variant, st, subj)
		if owned && !isTrivial(st) {
			// A temporary looked at is dropped with the statement, as
			// the C backend drops it, not as soon as its tag is read.
			l.newTemp(st, subj)
		}
		l.popScope()
		if x.Op == token.NEQ {
			not := l.tmp()
			l.emit("%s = xor i1 %s, true", not, is)
			is = not
		}
		return llVal{t: types.Typ[types.Bool], v: is}
	}
	if l.g.info.MixedCompares[x] {
		return l.mixedCompare(x)
	}
	// The operand type: the typed side, else the context, else int.
	rt := l.typeOf(x)
	lt, rtt := l.rawType(x.X), l.rawType(x.Y)
	var opT types.Type
	switch {
	case !isUntypedT(lt):
		opT = l.typeOf(x.X)
	case !isUntypedT(rtt):
		opT = l.typeOf(x.Y)
	case isComparison(x.Op) || want == nil:
		opT = l.typeOf(x.X)
	default:
		opT = want
	}
	if !l.isScalar(opT) {
		a := l.expr(x.X, nil)
		b := l.expr(x.Y, nil)
		if bt := basicOf(opT); bt != nil && (bt.Kind == types.String || bt.Kind == types.Bytes) && (x.Op == token.EQL || x.Op == token.NEQ) && !userCompares(opT, x.Op) {
			l.rtBridge("dxb_rt_str_eq", "int64_t dxb_rt_str_eq(const dx_string *a, const dx_string *b) { return dx_str_eq(*a, *b); }", "declare i64 @dxb_rt_str_eq(ptr, ptr)")
			r := l.tmp()
			l.emit("%s = call i64 @dxb_rt_str_eq(ptr %s, ptr %s)", r, a.v, b.v)
			c := l.tmp()
			op := "ne"
			if x.Op == token.NEQ {
				op = "eq"
			}
			l.emit("%s = icmp %s i64 %s, 0", c, op, r)
			return llVal{t: types.Typ[types.Bool], v: c}
		}
		if x.Op == token.EQL || x.Op == token.NEQ {
			r := l.tmp()
			l.emit("%s = call i64 @%s(ptr %s, ptr %s)", r, l.eqBridge(opT), a.v, b.v)
			c := l.tmp()
			op := "ne"
			if x.Op == token.NEQ {
				op = "eq"
			}
			l.emit("%s = icmp %s i64 %s, 0", c, op, r)
			return llVal{t: types.Typ[types.Bool], v: c}
		}
		if bt := basicOf(opT); bt != nil && (bt.Kind == types.String || bt.Kind == types.Bytes) && isComparison(x.Op) && !userCompares(opT, x.Op) {
			l.rtBridge("dxb_rt_str_cmp", "int64_t dxb_rt_str_cmp(const dx_string *a, const dx_string *b) { dx_size n = a->len < b->len ? a->len : b->len; int r = memcmp(dx_str_data(*a), dx_str_data(*b), n); if (r != 0) return r; return (a->len > b->len) - (a->len < b->len); }", "declare i64 @dxb_rt_str_cmp(ptr, ptr)")
			r := l.tmp()
			l.emit("%s = call i64 @dxb_rt_str_cmp(ptr %s, ptr %s)", r, a.v, b.v)
			c := l.tmp()
			cmp := map[token.Kind]string{token.LSS: "slt", token.LEQ: "sle", token.GTR: "sgt", token.GEQ: "sge"}[x.Op]
			l.emit("%s = icmp %s i64 %s, 0", c, cmp, r)
			return llVal{t: types.Typ[types.Bool], v: c}
		}
		if bt := basicOf(opT); bt != nil && (bt.Kind == types.String || bt.Kind == types.Bytes) && x.Op == token.ADD {
			l.rtBridge("dxb_rt_str_concat", "void dxb_rt_str_concat(dx_string *out, const dx_string *a, const dx_string *b) { dx_sb sb = dx_sb_new(); dx_sb_push_str(&sb, *a); dx_sb_push_str(&sb, *b); *out = dx_sb_into_string(&sb); }", "declare void @dxb_rt_str_concat(ptr, ptr, ptr)")
			st := opT
			out := l.allocaFor(st, "cat")
			l.emit("call void @dxb_rt_str_concat(ptr %s, ptr %s, ptr %s)", out, a.v, b.v)
			return llVal{t: st, v: out, tmp: l.newTemp(st, out)}
		}
		if fn := l.g.cmpFn(opT); fn != "" && isComparison(x.Op) {
			// Ordering is the sign of the type's compare().
			name := l.cmpBridge(opT)
			r := l.tmp()
			l.emit("%s = call i64 @%s(ptr %s, ptr %s)", r, name, a.v, b.v)
			c := l.tmp()
			cmp := map[token.Kind]string{token.LSS: "slt", token.LEQ: "sle", token.GTR: "sgt", token.GEQ: "sge"}[x.Op]
			l.emit("%s = icmp %s i64 %s, 0", c, cmp, r)
			return llVal{t: types.Typ[types.Bool], v: c}
		}
		l.errorf("%s: the llvm backend does not support this operator on %s yet", x.At, opT)
		return llVal{t: rt, v: "undef"}
	}
	a := l.coerce(l.expr(x.X, opT), opT)
	b := l.coerce(l.expr(x.Y, opT), opT)
	if elem := types.SecretElem(rt); elem != nil && isComparison(x.Op) {
		return l.secretCmp(x.Op, elem, rt, a, b)
	}
	if isComparison(x.Op) && userCompares(opT, x.Op) {
		// A named number with its own equals() or compare(): the method
		// decides, as in the C backend. The helpers take their operands
		// by address.
		pa, pb := l.allocaFor(opT, "ua"), l.allocaFor(opT, "ub")
		l.store(opT, pa, a.v)
		l.store(opT, pb, b.v)
		r, c := l.tmp(), l.tmp()
		if x.Op == token.EQL || x.Op == token.NEQ {
			l.emit("%s = call i64 @%s(ptr %s, ptr %s)", r, l.eqBridge(opT), pa, pb)
			op := "ne"
			if x.Op == token.NEQ {
				op = "eq"
			}
			l.emit("%s = icmp %s i64 %s, 0", c, op, r)
			return llVal{t: types.Typ[types.Bool], v: c}
		}
		l.emit("%s = call i64 @%s(ptr %s, ptr %s)", r, l.cmpBridge(opT), pa, pb)
		cmp := map[token.Kind]string{token.LSS: "slt", token.LEQ: "sle", token.GTR: "sgt", token.GEQ: "sge"}[x.Op]
		l.emit("%s = icmp %s i64 %s, 0", c, cmp, r)
		return llVal{t: types.Typ[types.Bool], v: c}
	}
	if l.g.info.IndexArith[x] && (x.Op == token.MUL || x.Op == token.ADD) {
		// A product index's * or + that the bounds pass proves below
		// the collection's length (Info.IndexArith): it cannot
		// overflow, which nsw tells the vectorizer.
		r := l.tmp()
		op := map[token.Kind]string{token.MUL: "mul", token.ADD: "add"}[x.Op]
		l.emit("%s = %s nsw %s %s, %s", r, op, l.scalar(opT), a.v, b.v)
		return llVal{t: opT, v: r}
	}
	if l.g.info.IndexAdds[x] {
		// An index the bounds check that follows refuses if this
		// overflows (Info.IndexAdds): a plain add, which wraps.
		r := l.tmp()
		l.emit("%s = add %s %s, %s", r, l.scalar(opT), a.v, b.v)
		return llVal{t: opT, v: r}
	}
	if types.Identical(l.g.subst(l.g.typeOf(x.X)), opT) {
		// The type the checker proved the operation in.
		return l.binaryAt(x, x.Op, a, b, opT, x.At)
	}
	return l.binary(x.Op, a, b, opT, x.At)
}

// mixedCompare compares two integers of different types by their
// values, as the C backend does (mixedCompare there): both widened to
// i128, signed, or unsigned when one is a u128 and the other unsigned;
// a u128 against a signed value is decided by the sign first.
func (l *llGen) mixedCompare(x *ast.BinaryExpr) llVal {
	a := l.expr(x.X, nil)
	b := l.expr(x.Y, nil)
	at, bt := basicOf(a.t), basicOf(b.t)
	wide := func(v llVal, t *types.Basic) string {
		if intBits(t) == 128 {
			return v.v
		}
		r := l.tmp()
		ext := "zext"
		if isSignedKind(t) {
			ext = "sext"
		}
		l.emit("%s = %s %s %s to i128", r, ext, l.scalar(t), v.v)
		return r
	}
	wa, wb := wide(a, at), wide(b, bt)
	pred := map[token.Kind]string{token.EQL: "eq", token.NEQ: "ne", token.LSS: "lt", token.LEQ: "le", token.GTR: "gt", token.GEQ: "ge"}[x.Op]
	ord := x.Op != token.EQL && x.Op != token.NEQ
	r := l.tmp()
	u128 := at.Kind == types.U128 || bt.Kind == types.U128
	signedSide := (at.Kind == types.U128 && isSignedKind(bt)) || (bt.Kind == types.U128 && isSignedKind(at))
	if ord {
		if u128 {
			pred = "u" + pred
		} else {
			pred = "s" + pred
		}
	}
	l.emit("%s = icmp %s i128 %s, %s", r, pred, wa, wb)
	if !signedSide {
		return llVal{t: types.Typ[types.Bool], v: r}
	}
	// A negative signed side is below every u128.
	neg, signedLeft := wb, false
	if bt.Kind == types.U128 {
		neg, signedLeft = wa, true
	}
	below := map[token.Kind]bool{token.LSS: true, token.LEQ: true, token.NEQ: true}[x.Op]
	above := map[token.Kind]bool{token.GTR: true, token.GEQ: true, token.NEQ: true}[x.Op]
	k := above
	if signedLeft {
		k = below
	}
	isNeg := l.tmp()
	l.emit("%s = icmp slt i128 %s, 0", isNeg, neg)
	out := l.tmp()
	l.emit("%s = select i1 %s, i1 %t, i1 %s", out, isNeg, k, r)
	return llVal{t: types.Typ[types.Bool], v: out}
}

// secretCmp is a comparison of secrets of the integer type elem, a mask
// of type t, all ones or zero, made by arithmetic as the C backend's
// dx_ct_ helpers make it: no icmp, which an optimiser may turn into a
// branch (docs/secrets.md). The operands are widened to keys of 64 or
// 128 bits, a signed one sign-extended with its top bit flipped, and
// the mask passes a value barrier (ctBarrier).
func (l *llGen) secretCmp(op token.Kind, elem, t types.Type, a, b llVal) llVal {
	bt := basicOf(elem)
	ty := l.scalar(t)
	bits := intBits(bt)
	kt, kbits := "i64", 64
	if bits == 128 {
		kt, kbits = "i128", 128
	}
	top := "-9223372036854775808"
	if kbits == 128 {
		top = "-170141183460469231731687303715884105728"
	}
	key := func(v string) string {
		k := v
		if bits < kbits {
			k = l.tmp()
			ext := "zext"
			if !bt.IsUnsigned() {
				ext = "sext"
			}
			l.emit("%s = %s %s %s to %s", k, ext, ty, v, kt)
		}
		if !bt.IsUnsigned() {
			f := l.tmp()
			l.emit("%s = xor %s %s, %s", f, kt, k, top)
			k = f
		}
		return k
	}
	ka, kb := key(a.v), key(b.v)
	eq := func(x, y string) string {
		d, n, o, s, r := l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp()
		l.emit("%s = xor %s %s, %s", d, kt, x, y)
		l.emit("%s = sub %s 0, %s", n, kt, d)
		l.emit("%s = or %s %s, %s", o, kt, d, n)
		l.emit("%s = lshr %s %s, %d", s, kt, o, kbits-1)
		l.emit("%s = xor %s %s, 1", r, kt, s)
		return r
	}
	lt := func(x, y string) string {
		// Hacker's Delight 2-12: the borrow out of x - y.
		nx, t1, t2, d, t3, t4, r := l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp()
		l.emit("%s = xor %s %s, -1", nx, kt, x)
		l.emit("%s = and %s %s, %s", t1, kt, nx, y)
		l.emit("%s = or %s %s, %s", t2, kt, nx, y)
		l.emit("%s = sub %s %s, %s", d, kt, x, y)
		l.emit("%s = and %s %s, %s", t3, kt, t2, d)
		l.emit("%s = or %s %s, %s", t4, kt, t1, t3)
		l.emit("%s = lshr %s %s, %d", r, kt, t4, kbits-1)
		return r
	}
	not := func(v string) string {
		r := l.tmp()
		l.emit("%s = xor %s %s, 1", r, kt, v)
		return r
	}
	var bit string
	switch op {
	case token.EQL:
		bit = eq(ka, kb)
	case token.NEQ:
		bit = not(eq(ka, kb))
	case token.LSS:
		bit = lt(ka, kb)
	case token.GTR:
		bit = lt(kb, ka)
	case token.LEQ:
		bit = not(lt(kb, ka))
	case token.GEQ:
		bit = not(lt(ka, kb))
	}
	m := l.tmp()
	l.emit("%s = sub %s 0, %s", m, kt, bit)
	m = l.ctBarrier(kt, m)
	if bits < kbits {
		r := l.tmp()
		l.emit("%s = trunc %s %s to %s", r, kt, m, ty)
		m = r
	}
	return llVal{t: t, v: m}
}

// ctBarrier passes v, of the integer type kt (i64 or i128), through a
// value barrier, as deox_core.h's dx_ct_barrier_u64 does in C: an empty
// inline assembly that produces the value from itself, which no LLVM
// pass sees through, so that a mask stays any value to the optimiser
// and nothing makes a select or a branch of it. An i128 passes as two
// halves, one register each.
func (l *llGen) ctBarrier(kt, v string) string {
	if kt == "i64" {
		r := l.tmp()
		l.emit("%s = call i64 asm \"\", \"=r,0\"(i64 %s)", r, v)
		return r
	}
	lo, sh, hi := l.tmp(), l.tmp(), l.tmp()
	l.emit("%s = trunc i128 %s to i64", lo, v)
	l.emit("%s = lshr i128 %s, 64", sh, v)
	l.emit("%s = trunc i128 %s to i64", hi, sh)
	lo, hi = l.ctBarrier("i64", lo), l.ctBarrier("i64", hi)
	wl, wh, s, r := l.tmp(), l.tmp(), l.tmp(), l.tmp()
	l.emit("%s = zext i64 %s to i128", wl, lo)
	l.emit("%s = zext i64 %s to i128", wh, hi)
	l.emit("%s = shl i128 %s, 64", s, wh)
	l.emit("%s = or i128 %s, %s", r, s, wl)
	return r
}

// fmtBridge returns the IR-callable form of the derived format helper of
// t (fmtFn): void f(dx_sb *sb, T const *v).
func (l *llGen) fmtBridge(t types.Type) string {
	fn := l.g.fmtFn(t)
	name := "dxb_fmt_" + fn
	if _, ok := l.bridges["fmt:"+fn]; !ok {
		l.bridges["fmt:"+fn] = name
		fmt.Fprintf(&l.g.funcs, "void %s(dx_sb *sb, %s const *v) { %s(sb, v); }\n", name, l.g.cType(t), fn)
		l.declare(name, fmt.Sprintf("declare void @%s(ptr, ptr)", name))
	}
	return name
}

// cmpBridge returns the IR-callable form of the compare() helper of t,
// which has one (cmpFn).
func (l *llGen) cmpBridge(t types.Type) string {
	fn := l.g.cmpFn(t)
	name := "dxb_cmp_" + fn
	if _, ok := l.bridges["cmp:"+fn]; !ok {
		l.bridges["cmp:"+fn] = name
		ct := l.g.cType(t)
		fmt.Fprintf(&l.g.funcs, "int64_t %s(%s const *a, %s const *b) { return %s(a, b); }\n", name, ct, ct, fn)
		l.declare(name, fmt.Sprintf("declare i64 @%s(ptr, ptr)", name))
	}
	return name
}

func isComparison(k token.Kind) bool {
	switch k {
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		return true
	}
	return false
}

// curBlockRef names the block being written, for phi nodes: the label
// most recently opened.
func (l *llGen) curBlockRef() string {
	body := l.fn.body.String()
	i := strings.LastIndex(body, "\n")
	for i >= 0 {
		j := strings.LastIndex(body[:i], "\n")
		line := body[j+1 : i]
		if strings.HasSuffix(line, ":") && !strings.HasPrefix(line, "\t") {
			return strings.TrimSuffix(line, ":")
		}
		i = j
	}
	return "start"
}

// binary emits a scalar operation on two values of type t.
func (l *llGen) binary(op token.Kind, a, b llVal, t types.Type, pos token.Pos) llVal {
	return l.binaryProven(op, a, b, t, pos, false)
}

// binaryAt is binary for the operation at n, the expression or the
// compound assignment the checker read, whose check it leaves out
// where the checker proved the operation cannot trap (Info.SafeOps,
// #2473): see the C backend's provenArith.
func (l *llGen) binaryAt(n ast.Node, op token.Kind, a, b llVal, t types.Type, pos token.Pos) llVal {
	return l.binaryProven(op, a, b, t, pos, n != nil && l.g.info.SafeOps[n])
}

// provenRan counts a proven operation that runs, in the guard mode
// (ProvenGuard): dx_proven_ran is the C unit's.
func (l *llGen) provenRan() {
	l.declare("dx_proven_ran", "@dx_proven_ran = external global i64")
	l.emit("%s = atomicrmw add ptr @dx_proven_ran, i64 1 monotonic", l.tmp())
}

// binaryProven is binary, without the check of a shift's count or of a
// division's divisor when proven says the checker proved it: the panic
// that can never run is then not in the object, which a static reader
// of it would follow into the unwinder, as -O0 keeps it. A signed %
// keeps its checks, the proof allowing a divisor of -1, whose T.min %
// -1 the select below defines.
func (l *llGen) binaryProven(op token.Kind, a, b llVal, t types.Type, pos token.Pos, proven bool) llVal {
	bt := basicOf(t)
	if bt != nil && bt.IsHalf() {
		return l.halfBinary(op, a, b, bt, t, pos)
	}
	ty := l.scalar(t)
	r := l.tmp()
	if isFloatKind(bt) {
		switch op {
		case token.ADD:
			l.emit("%s = fadd %s %s, %s", r, ty, a.v, b.v)
		case token.SUB:
			l.emit("%s = fsub %s %s, %s", r, ty, a.v, b.v)
		case token.MUL:
			l.emit("%s = fmul %s %s, %s", r, ty, a.v, b.v)
		case token.QUO:
			l.emit("%s = fdiv %s %s, %s", r, ty, a.v, b.v)
		case token.REM:
			l.emit("%s = frem %s %s, %s", r, ty, a.v, b.v)
		case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
			cmp := map[token.Kind]string{token.EQL: "oeq", token.NEQ: "une", token.LSS: "olt", token.LEQ: "ole", token.GTR: "ogt", token.GEQ: "oge"}[op]
			l.emit("%s = fcmp %s %s %s, %s", r, cmp, ty, a.v, b.v)
			return llVal{t: types.Typ[types.Bool], v: r}
		default:
			l.errorf("%s: the llvm backend does not support this float operator", pos)
		}
		return llVal{t: t, v: r}
	}
	if ty == "i1" {
		switch op {
		case token.EQL, token.NEQ:
			cmp := map[token.Kind]string{token.EQL: "eq", token.NEQ: "ne"}[op]
			l.emit("%s = icmp %s i1 %s, %s", r, cmp, a.v, b.v)
			return llVal{t: types.Typ[types.Bool], v: r}
		}
		l.errorf("%s: the llvm backend does not support this bool operator", pos)
		return llVal{t: t, v: r}
	}
	if ty == "ptr" {
		cmp := map[token.Kind]string{token.EQL: "eq", token.NEQ: "ne"}[op]
		l.emit("%s = icmp %s ptr %s, %s", r, cmp, a.v, b.v)
		return llVal{t: types.Typ[types.Bool], v: r}
	}
	signed := bt != nil && isSignedKind(bt)
	switch op {
	case token.ADD, token.SUB, token.MUL:
		name := map[token.Kind]string{token.ADD: "add", token.SUB: "sub", token.MUL: "mul"}[op]
		sym := map[token.Kind]string{token.ADD: "+", token.SUB: "-", token.MUL: "*"}[op]
		pre := "u"
		if signed {
			pre = "s"
		}
		var ov string
		r, ov = l.overflowOp(pre, name, ty, a.v, b.v)
		l.check(ov, "integer overflow in "+sym)
	case token.QUO, token.REM:
		if proven && (!signed || op == token.QUO) && ProvenGuard() {
			// The guard mode: counted, and the divisor checked as the
			// helper does, failing with its own message.
			l.provenRan()
			bad := l.tmp()
			l.emit("%s = icmp eq %s %s, 0", bad, ty, b.v)
			if signed {
				minV, m1, both, any := l.tmp(), l.tmp(), l.tmp(), l.tmp()
				l.emit("%s = icmp eq %s %s, %s", minV, ty, a.v, minLit(intBits(bt)))
				l.emit("%s = icmp eq %s %s, -1", m1, ty, b.v)
				l.emit("%s = and i1 %s, %s", both, minV, m1)
				l.emit("%s = or i1 %s, %s", any, bad, both)
				bad = any
			}
			l.check(bad, provenGuardMsg)
		}
		if proven && (!signed || op == token.QUO) {
			ins := map[bool]map[token.Kind]string{false: {token.QUO: "udiv", token.REM: "urem"}, true: {token.QUO: "sdiv"}}[signed][op]
			l.emit("%s = %s %s %s, %s", r, ins, ty, a.v, b.v)
			break
		}
		zero := l.tmp()
		l.emit("%s = icmp eq %s %s, 0", zero, ty, b.v)
		l.check(zero, "division by zero")
		if signed {
			minV := l.tmp()
			l.emit("%s = icmp eq %s %s, %s", minV, ty, a.v, minLit(intBits(bt)))
			m1 := l.tmp()
			l.emit("%s = icmp eq %s %s, -1", m1, ty, b.v)
			both := l.tmp()
			l.emit("%s = and i1 %s, %s", both, minV, m1)
			if op == token.QUO {
				l.check(both, "integer overflow in /")
				l.emit("%s = sdiv %s %s, %s", r, ty, a.v, b.v)
			} else {
				// MIN % -1 is 0, as the C runtime defines it.
				safe := l.tmp()
				l.emit("%s = select i1 %s, %s 1, %s %s", safe, both, ty, ty, b.v)
				l.emit("%s = srem %s %s, %s", r, ty, a.v, safe)
			}
		} else if op == token.QUO {
			l.emit("%s = udiv %s %s, %s", r, ty, a.v, b.v)
		} else {
			l.emit("%s = urem %s %s, %s", r, ty, a.v, b.v)
		}
	case token.SHL, token.SHR:
		n := l.coerce(b, types.Typ[types.Uint]).v
		if proven && ProvenGuard() {
			l.provenRan()
			big := l.tmp()
			l.emit("%s = icmp uge i64 %s, %d", big, n, intBits(bt))
			l.check(big, provenGuardMsg)
		}
		if !proven {
			big := l.tmp()
			l.emit("%s = icmp uge i64 %s, %d", big, n, intBits(bt))
			l.check(big, "shift count out of range"+releaseHint)
		}
		cnt := n
		if ty != "i64" {
			cnt = l.tmp()
			if intBits(bt) < 64 {
				l.emit("%s = trunc i64 %s to %s", cnt, n, ty)
			} else {
				l.emit("%s = zext i64 %s to %s", cnt, n, ty)
			}
		}
		switch {
		case op == token.SHL:
			l.emit("%s = shl %s %s, %s", r, ty, a.v, cnt)
		case signed:
			l.emit("%s = ashr %s %s, %s", r, ty, a.v, cnt)
		default:
			l.emit("%s = lshr %s %s, %s", r, ty, a.v, cnt)
		}
	case token.AND, token.OR, token.XOR:
		name := map[token.Kind]string{token.AND: "and", token.OR: "or", token.XOR: "xor"}[op]
		l.emit("%s = %s %s %s, %s", r, name, ty, a.v, b.v)
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		cmp := map[token.Kind]string{token.EQL: "eq", token.NEQ: "ne", token.LSS: "lt", token.LEQ: "le", token.GTR: "gt", token.GEQ: "ge"}[op]
		if op != token.EQL && op != token.NEQ {
			if signed {
				cmp = "s" + cmp
			} else {
				cmp = "u" + cmp
			}
		}
		l.emit("%s = icmp %s %s %s, %s", r, cmp, ty, a.v, b.v)
		return llVal{t: types.Typ[types.Bool], v: r}
	default:
		l.errorf("%s: the llvm backend does not support this operator yet", pos)
	}
	return llVal{t: t, v: r}
}

// overflowOp adds, subtracts or multiplies a and b of the integer type
// ty and returns the wrapped result with whether it overflowed. pre is
// "s" for a signed type, "u" for an unsigned one.
func (l *llGen) overflowOp(pre, op, ty, a, b string) (r, ov string) {
	if ty == "i128" && pre == "s" && op == "mul" {
		return l.smulo128(a, b)
	}
	intr := fmt.Sprintf("llvm.%s%s.with.overflow.%s", pre, op, ty)
	l.declare(intr, fmt.Sprintf("declare { %s, i1 } @%s(%s, %s)", ty, intr, ty, ty))
	pair := l.tmp()
	r, ov = l.tmp(), l.tmp()
	l.emit("%s = call { %s, i1 } @%s(%s %s, %s %s)", pair, ty, intr, ty, a, ty, b)
	l.emit("%s = extractvalue { %s, i1 } %s, 0", r, ty, pair)
	l.emit("%s = extractvalue { %s, i1 } %s, 1", ov, ty, pair)
	return r, ov
}

// smulo128 multiplies two i128. llvm.smul.with.overflow.i128 becomes a
// call to __muloti4 on arm64, which libgcc does not have, so the
// magnitudes are multiplied unsigned, which is expanded in line
// everywhere, and the product compared with the bound its sign allows.
func (l *llGen) smulo128(a, b string) (r, ov string) {
	intr := "llvm.umul.with.overflow.i128"
	l.declare(intr, fmt.Sprintf("declare { i128, i1 } @%s(i128, i128)", intr))
	na, nb, ma, mb, ua, ub := l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp()
	l.emit("%s = icmp slt i128 %s, 0", na, a)
	l.emit("%s = icmp slt i128 %s, 0", nb, b)
	l.emit("%s = sub i128 0, %s", ma, a)
	l.emit("%s = sub i128 0, %s", mb, b)
	l.emit("%s = select i1 %s, i128 %s, i128 %s", ua, na, ma, a)
	l.emit("%s = select i1 %s, i128 %s, i128 %s", ub, nb, mb, b)
	pair, p, o1, neg, limit, o2 := l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp(), l.tmp()
	l.emit("%s = call { i128, i1 } @%s(i128 %s, i128 %s)", pair, intr, ua, ub)
	l.emit("%s = extractvalue { i128, i1 } %s, 0", p, pair)
	l.emit("%s = extractvalue { i128, i1 } %s, 1", o1, pair)
	l.emit("%s = xor i1 %s, %s", neg, na, nb)
	// 2^127 for a negative product, 2^127 - 1 for the others.
	l.emit("%s = select i1 %s, i128 -170141183460469231731687303715884105728, i128 170141183460469231731687303715884105727", limit, neg)
	l.emit("%s = icmp ugt i128 %s, %s", o2, p, limit)
	r, ov = l.tmp(), l.tmp()
	l.emit("%s = or i1 %s, %s", ov, o1, o2)
	l.emit("%s = mul i128 %s, %s", r, a, b)
	return r, ov
}

// carryOp is T.add_carry(a, b, c) and T.sub_borrow(a, b, c): two
// llvm.uadd.with.overflow (or usub) calls, whose overflow bits, or'd,
// are the carry out, the pattern LLVM selects ADC and SBB for.
func (l *llGen) carryOp(x *ast.CallExpr, ci *checker.CallInfo) llVal {
	t := l.g.subst(ci.ConvType)
	ty := l.scalar(t)
	a := l.coerce(l.expr(ci.Args[0], t), t)
	b := l.coerce(l.expr(ci.Args[1], t), t)
	c := l.coerce(l.expr(ci.Args[2], t), t)
	op := "add"
	if ci.Conv == "sub_borrow" {
		op = "sub"
	}
	c1 := l.tmp()
	l.emit("%s = and %s %s, 1", c1, ty, c.v)
	s, o1 := l.overflowOp("u", op, ty, a.v, b.v)
	r, o2 := l.overflowOp("u", op, ty, s, c1)
	o := l.tmp()
	l.emit("%s = or i1 %s, %s", o, o1, o2)
	out := l.tmp()
	l.emit("%s = zext i1 %s to %s", out, o, ty)
	pt := l.g.subst(l.g.typeOf(x))
	lo := l.layoutOf(pt)
	p := l.allocaFor(pt, "carry")
	l.emit("store %s %s, ptr %s", ty, r, l.gep(p, lo.fields[0].off))
	l.emit("store %s %s, ptr %s", ty, out, l.gep(p, lo.fields[1].off))
	return llVal{t: pt, v: p, tmp: l.newTemp(pt, p)}
}

// intOp is the arithmetic that does not trap: wrapping, saturating
// and checked addition, subtraction and multiplication.
func (l *llGen) intOp(x *ast.CallExpr, ci *checker.CallInfo) llVal {
	t := l.g.subst(ci.ConvType)
	ty := l.scalar(t)
	bt := basicOf(t)
	mode, op, _ := checker.IntOp(ci.Conv)
	if op == "pow" {
		return l.pow(x, ci, mode)
	}
	a := l.coerce(l.expr(ci.Args[0], t), t)
	b := l.coerce(l.expr(ci.Args[1], t), t)
	if mode == "wrapping" {
		r := l.tmp()
		l.emit("%s = %s %s %s, %s", r, op, ty, a.v, b.v)
		return llVal{t: t, v: r}
	}
	signed := isSignedKind(bt)
	pre := "u"
	if signed {
		pre = "s"
	}
	r, ov := l.overflowOp(pre, op, ty, a.v, b.v)
	if mode == "checked" {
		optT := l.g.subst(l.g.typeOf(x))
		lo := l.layoutOf(optT)
		p := l.allocaFor(optT, "checked")
		l.emit("store %s %s, ptr %s", ty, r, l.gep(p, lo.unionOff+lo.variants["Some"][0].off))
		tag := l.tmp()
		l.emit("%s = select i1 %s, i32 %d, i32 %d", tag, ov, l.g.optTag("None"), l.g.optTag("Some"))
		l.storeTagV(optT, tag, p)
		return llVal{t: optT, v: p, tmp: l.newTemp(optT, p)}
	}
	// Which bound an overflow passed: the sign of what was added, or
	// of the product.
	bound := "-1" // every bit set: the largest unsigned value
	switch {
	case !signed && op == "sub":
		bound = "0"
	case signed:
		lo, hi := minLit(intBits(bt)), maxLit(intBits(bt))
		if intBits(bt) == 128 {
			hi = "170141183460469231731687303715884105727"
		}
		up := l.tmp()
		if op == "mul" {
			na, nb := l.tmp(), l.tmp()
			l.emit("%s = icmp slt %s %s, 0", na, ty, a.v)
			l.emit("%s = icmp slt %s %s, 0", nb, ty, b.v)
			l.emit("%s = icmp eq i1 %s, %s", up, na, nb)
		} else {
			l.emit("%s = icmp sgt %s %s, 0", up, ty, b.v)
			if op == "sub" {
				lo, hi = hi, lo
			}
		}
		bound = l.tmp()
		l.emit("%s = select i1 %s, %s %s, %s %s", bound, up, ty, hi, ty, lo)
	}
	sat := l.tmp()
	l.emit("%s = select i1 %s, %s %s, %s %s", sat, ov, ty, bound, ty, r)
	return llVal{t: t, v: sat}
}

// pow is T.pow(a, n) and its kin: a power by squaring, as the C
// runtime's dx_pow_overflow, with whether a product overflowed. Once a
// square overflows the power does too.
func (l *llGen) pow(x *ast.CallExpr, ci *checker.CallInfo, mode string) llVal {
	t := l.g.subst(ci.ConvType)
	ty := l.scalar(t)
	bt := basicOf(t)
	u64 := types.Typ[types.U64]
	a := l.coerce(l.expr(ci.Args[0], t), t)
	n := l.coerce(l.expr(ci.Args[1], u64), u64)
	signed := isSignedKind(bt)
	pre := "u"
	if signed {
		pre = "s"
	}
	_, align := l.scalarLayout(t)
	pp, bp := l.allocaPlain(ty, align, "pow"), l.allocaPlain(ty, align, "base")
	np, op := l.allocaPlain("i64", 8, "exp"), l.allocaPlain("i1", 1, "over")
	l.emit("store %s 1, ptr %s", ty, pp)
	l.emit("store %s %s, ptr %s", ty, a.v, bp)
	l.emit("store i64 %s, ptr %s", n.v, np)
	l.emit("store i1 false, ptr %s", op)
	head, odd, step, sq, done := l.label("pow.head"), l.label("pow.odd"), l.label("pow.step"), l.label("pow.sq"), l.label("pow.done")
	mul := func(dst, x, y string) {
		xv, yv := l.tmp(), l.tmp()
		l.emit("%s = load %s, ptr %s", xv, ty, x)
		l.emit("%s = load %s, ptr %s", yv, ty, y)
		r, ov := l.overflowOp(pre, "mul", ty, xv, yv)
		l.emit("store %s %s, ptr %s", ty, r, dst)
		was, now := l.tmp(), l.tmp()
		l.emit("%s = load i1, ptr %s", was, op)
		l.emit("%s = or i1 %s, %s", now, was, ov)
		l.emit("store i1 %s, ptr %s", now, op)
	}
	l.emit("br label %%%s", head)
	l.block(head)
	e, more := l.tmp(), l.tmp()
	l.emit("%s = load i64, ptr %s", e, np)
	l.emit("%s = icmp ne i64 %s, 0", more, e)
	l.emit("br i1 %s, label %%%s, label %%%s", more, odd, done)
	l.block(odd)
	bit, isOdd := l.tmp(), l.tmp()
	l.emit("%s = and i64 %s, 1", bit, e)
	l.emit("%s = icmp ne i64 %s, 0", isOdd, bit)
	mulOdd := l.label("pow.mul")
	l.emit("br i1 %s, label %%%s, label %%%s", isOdd, mulOdd, step)
	l.block(mulOdd)
	mul(pp, pp, bp)
	l.emit("br label %%%s", step)
	l.block(step)
	e2, left := l.tmp(), l.tmp()
	l.emit("%s = lshr i64 %s, 1", e2, e)
	l.emit("store i64 %s, ptr %s", e2, np)
	l.emit("%s = icmp ne i64 %s, 0", left, e2)
	l.emit("br i1 %s, label %%%s, label %%%s", left, sq, head)
	l.block(sq)
	mul(bp, bp, bp)
	l.emit("br label %%%s", head)
	l.block(done)
	r, ov := l.tmp(), l.tmp()
	l.emit("%s = load %s, ptr %s", r, ty, pp)
	l.emit("%s = load i1, ptr %s", ov, op)
	switch mode {
	case "":
		l.check(ov, "integer overflow in pow")
		return llVal{t: t, v: r}
	case "wrapping":
		return llVal{t: t, v: r}
	case "checked":
		optT := l.g.subst(l.g.typeOf(x))
		lo := l.layoutOf(optT)
		p := l.allocaFor(optT, "checked")
		l.emit("store %s %s, ptr %s", ty, r, l.gep(p, lo.unionOff+lo.variants["Some"][0].off))
		tag := l.tmp()
		l.emit("%s = select i1 %s, i32 %d, i32 %d", tag, ov, l.g.optTag("None"), l.g.optTag("Some"))
		l.storeTagV(optT, tag, p)
		return llVal{t: optT, v: p, tmp: l.newTemp(optT, p)}
	}
	bound := "-1" // every bit set: the largest unsigned value
	if signed {
		lo, hi := minLit(intBits(bt)), maxLit(intBits(bt))
		if intBits(bt) == 128 {
			hi = "170141183460469231731687303715884105727"
		}
		// A negative base to an odd power passed the low bound.
		neg, nbit, oddExp, down := l.tmp(), l.tmp(), l.tmp(), l.tmp()
		l.emit("%s = icmp slt %s %s, 0", neg, ty, a.v)
		l.emit("%s = and i64 %s, 1", nbit, n.v)
		l.emit("%s = icmp ne i64 %s, 0", oddExp, nbit)
		l.emit("%s = and i1 %s, %s", down, neg, oddExp)
		bound = l.tmp()
		l.emit("%s = select i1 %s, %s %s, %s %s", bound, down, ty, lo, ty, hi)
	}
	sat := l.tmp()
	l.emit("%s = select i1 %s, %s %s, %s %s", sat, ov, ty, bound, ty, r)
	return llVal{t: t, v: sat}
}

// enumOp emits an enum ordinal operation (SPEC §3.2): the ordinal is
// the tag, which the checker made sure the target type holds.
func (l *llGen) enumOp(x *ast.CallExpr, ci *checker.CallInfo) llVal {
	t := l.g.subst(ci.ConvType)
	switch ci.Conv {
	case "ordinal":
		ev := l.expr(ci.Args[0], nil)
		tag := l.tmp()
		l.emit("%s = load i32, ptr %s", tag, ev.v)
		ty := l.scalar(t)
		r := tag
		switch bits := intBits(basicOf(t)); {
		case bits > 32:
			r = l.tmp()
			l.emit("%s = zext i32 %s to %s", r, tag, ty)
		case bits < 32:
			r = l.tmp()
			l.emit("%s = trunc i32 %s to %s", r, tag, ty)
		}
		return llVal{t: t, v: r}
	case "count":
		return llVal{t: types.Typ[types.Int], v: strconv.Itoa(len(types.Underlying(t).(*types.Enum).Variants))}
	}
	n := len(types.Underlying(t).(*types.Enum).Variants)
	at := l.typeOf(ci.Args[0])
	a := l.coerce(l.expr(ci.Args[0], at), at)
	bt := basicOf(at)
	ty := l.scalar(at)
	// Compared unsigned, at 64 bits or wider so that the count fits: a
	// negative ordinal is then a huge one.
	wide, wty := a.v, ty
	if intBits(bt) < 64 {
		wide, wty = l.tmp(), "i64"
		ext := "zext"
		if isSignedKind(bt) {
			ext = "sext"
		}
		l.emit("%s = %s %s %s to i64", wide, ext, ty, a.v)
	}
	ok := l.tmp()
	l.emit("%s = icmp ult %s %s, %d", ok, wty, wide, n)
	tagv := l.tmp()
	l.emit("%s = trunc %s %s to i32", tagv, wty, wide)
	optT := l.g.subst(l.g.typeOf(x))
	lo := l.layoutOf(optT)
	p := l.allocaFor(optT, "ordinal")
	l.emit("store i32 %s, ptr %s", tagv, l.gep(p, lo.unionOff+lo.variants["Some"][0].off))
	otag := l.tmp()
	l.emit("%s = select i1 %s, i32 %d, i32 %d", otag, ok, l.g.optTag("Some"), l.g.optTag("None"))
	l.storeTagV(optT, otag, p)
	return llVal{t: optT, v: p, tmp: l.newTemp(optT, p)}
}

// rename converts between a named type and what it is declared over
// (SPEC §3.3): the layouts are one, so the value moves into a
// temporary of the other type.
func (l *llGen) rename(arg ast.Expr, t types.Type) llVal {
	from := l.typeOf(arg)
	v := l.expr(arg, from)
	if isTrivial(t) {
		if l.isScalar(t) {
			return llVal{t: t, v: l.coerce(v, from).v}
		}
		v.t = t
		return v
	}
	v = l.consume(v, arg)
	p := l.allocaFor(t, "renamed")
	if l.isScalar(t) {
		l.store(t, p, l.coerce(v, from).v)
		return llVal{t: t, v: l.load(t, p), tmp: l.newTemp(t, p)}
	}
	l.memcpy(p, v.v, t)
	return llVal{t: t, v: p, tmp: l.newTemp(t, p)}
}

func minLit(bits int) string {
	switch bits {
	case 8:
		return "-128"
	case 16:
		return "-32768"
	case 32:
		return "-2147483648"
	case 128:
		return "-170141183460469231731687303715884105728"
	}
	return "-9223372036854775808"
}

// ---------------------------------------------------------------------------
// Calls

func (l *llGen) call(x *ast.CallExpr, want types.Type) llVal {
	if inner := l.g.info.Erased[x]; inner != nil {
		return l.expr(inner, want) // T.rescale(x): x times a factor
	}
	ci := l.g.info.Calls[x]
	if ci == nil {
		l.errorf("%s: the llvm backend cannot resolve this call", x.At)
		return llVal{t: types.Typ[types.Invalid], v: "undef"}
	}
	switch ci.Kind {
	case checker.CallConversion:
		t := l.g.subst(ci.ConvType)
		if ci.Conv == "downcast" {
			return l.downcast(t, ci.Args[0])
		}
		if ci.Conv == "rename" {
			return l.rename(ci.Args[0], t)
		}
		if ci.Conv == "view" {
			// A slice under its elements' other name: the same
			// pointer and length, copied to a header of its own, so
			// that a callee that narrows &(w as []f64) narrows the
			// view and not w.
			from := l.g.subst(l.typeOf(ci.Args[0]))
			v := l.expr(ci.Args[0], from)
			p := l.allocaFor(t, "view")
			l.memcpy(p, v.v, from)
			return llVal{t: t, v: p}
		}
		if ci.Conv == "shuffle" {
			return l.simdShuffle(ci, t)
		}
		if ci.Conv == "bits" || ci.Conv == "lanes" {
			return l.simdConvert(ci, t, x.At)
		}
		if ci.Conv == "float_to_bits" || ci.Conv == "float_from_bits" {
			return l.floatBits(ci.Args[0], t)
		}
		raw := l.rawType(ci.Args[0])
		if n, ok := l.constIntArg(ci.Args[0]); ok && (ci.Conv == "" || ci.Conv == "saturate" || ci.Conv == "truncate") {
			if v, ok := l.constConvert(n, t, ci.Conv); ok {
				return v
			}
		}
		if isUntypedT(raw) {
			if ci.Conv != "" {
				// The constant in its default type, then the conversion.
				from := types.Typ[types.Int]
				if basicOf(raw).Kind == types.UntypedFloat {
					from = types.Typ[types.F64]
				}
				return l.convert(l.coerce(l.expr(ci.Args[0], from), from), t, ci.Conv, x.At)
			}
			return l.coerce(l.expr(ci.Args[0], t), t)
		}
		v := l.expr(ci.Args[0], nil)
		if ci.Conv == "" && l.g.info.SafeOps[x] {
			// A signed value the checker proved at least zero, to an
			// unsigned type as wide or wider (Info.SafeOps): it fits, and
			// the widening is the conversion, without its check (#2473).
			if ProvenGuard() {
				l.provenRan()
				neg := l.tmp()
				l.emit("%s = icmp slt %s %s, 0", neg, l.scalar(v.t), v.v)
				l.check(neg, provenGuardMsg)
			}
			return l.coerce(v, t)
		}
		return l.convert(v, t, ci.Conv, x.At)
	case checker.CallIntOp:
		return l.intOp(x, ci)
	case checker.CallCarry:
		return l.carryOp(x, ci)
	case checker.CallEnumOp:
		return l.enumOp(x, ci)
	case checker.CallBitsOp:
		return l.bitsOp(x, ci)
	case checker.CallMmio:
		return l.mmio(x, ci)
	case checker.CallDefault:
		t := l.g.subst(ci.ConvType)
		if l.isScalar(t) {
			return llVal{t: t, v: map[bool]string{true: "0x0000000000000000", false: "0"}[isFloatKind(basicOf(t))]}
		}
		p := l.allocaFor(t, "zero")
		l.zeroInit(p, t)
		return llVal{t: t, v: p, tmp: l.newTemp(t, p)}
	case checker.CallBuiltin:
		return l.builtinCall(x, ci)
	case checker.CallFunc, checker.CallMethod:
		if ci.Dynamic {
			return l.dynCall(x, ci)
		}
		return l.funcCall(x, ci)
	case checker.CallVariant:
		return l.variantValue(ci.Variant, ci.Args, x.At)
	case checker.CallValue:
		return l.callValue(x, ci)
	}
	l.errorf("%s: the llvm backend does not support this kind of call yet", x.At)
	return llVal{t: types.Typ[types.Invalid], v: "undef"}
}

func (l *llGen) builtinCall(x *ast.CallExpr, ci *checker.CallInfo) llVal {
	switch ci.Builtin {
	case "pow":
		// x ** y on floats: the C library's pow, as the C backend calls
		// it, and no intrinsic, which LLVM would fold on constants.
		t := l.g.subst(ci.ConvType)
		ty, fn := "double", "pow"
		if types.Underlying(t).(*types.Basic).Kind == types.F32 {
			ty, fn = "float", "powf"
		}
		l.declare(fn, fmt.Sprintf("declare %s @%s(%s, %s)", ty, fn, ty, ty))
		a := l.coerce(l.expr(ci.Args[0], t), t)
		b := l.coerce(l.expr(ci.Args[1], t), t)
		r := l.tmp()
		l.emit("%s = call %s @%s(%s %s, %s %s)", r, ty, fn, ty, a.v, ty, b.v)
		return llVal{t: t, v: r}
	case "len":
		recv := ci.Recv
		rt := l.typeOf(recv)
		switch u := types.Underlying(rt).(type) {
		case *types.Array:
			if !plainPlace(recv) {
				// The length is known, and what the receiver runs to be
				// reached is not: a call, an index's check (#1748).
				_ = l.expr(recv, nil)
			}
			return llVal{t: types.Typ[types.Size], v: strconv.FormatInt(int64(u.Len), 10)}
		case *types.Basic:
			base := l.exprBase(recv)
			n := l.tmp()
			l.emit("%s = load i64, ptr %s", n, l.gep(base, l.lenOff()+8))
			return llVal{t: types.Typ[types.Size], v: n}
		case *types.Slice, *types.Opaque:
			base := l.exprBase(recv)
			n := l.tmp()
			l.emit("%s = load i64, ptr %s", n, l.gep(base, l.lenOff()))
			return llVal{t: types.Typ[types.Size], v: n}
		}
	case "copy":
		recv := ci.Recv
		rt := l.typeOf(recv)
		if isTrivial(rt) {
			v := l.expr(recv, nil)
			if l.isScalar(rt) || !v.place {
				return v
			}
			// A copy of an aggregate that has a place is a value of
			// its own, made here: what is evaluated after it may change
			// the place (`f(p.copy(), bump(&p.x))`, SPEC §2.9).
			out := l.allocaFor(rt, "copy")
			l.memcpy(out, v.v, rt)
			return llVal{t: rt, v: out}
		}
		var src string
		if l.isScalar(rt) {
			v := l.expr(recv, nil)
			src = l.allocaFor(rt, "copysrc")
			l.store(rt, src, v.v)
		} else {
			src = l.exprBase(recv)
		}
		out := l.allocaFor(rt, "copy")
		l.emit("call void @%s(ptr %s, ptr %s)", l.copyBridge(rt), out, src)
		if l.isScalar(rt) {
			return llVal{t: rt, v: l.load(rt, out), tmp: l.newTemp(rt, out)}
		}
		return llVal{t: rt, v: out, tmp: l.newTemp(rt, out)}
	case "close":
		l.declare("dx_chan_close", "declare void @dx_chan_close(ptr)")
		v := l.expr(ci.Args[0], nil)
		l.emit("call void @dx_chan_close(ptr %s)", v.v)
		return llVal{t: types.Unit, v: "undef"}
	}
	l.errorf("%s: the llvm backend does not support the builtin %s yet", x.At, ci.Builtin)
	return llVal{t: types.Typ[types.Invalid], v: "undef"}
}

// funcCall calls a user function in IR, or a C instance through its
// bridge. List.push, get, pop and len are open-coded.
func (l *llGen) funcCall(x *ast.CallExpr, ci *checker.CallInfo) llVal {
	moved := l.g.moved
	fn := ci.Fn
	if fn == nil {
		l.errorf("%s: the llvm backend does not support calls through values yet", x.At)
		return llVal{t: types.Typ[types.Invalid], v: "undef"}
	}
	if m := l.g.info.CpuTests[x]; m != 0 {
		// A @cpu function, which is in the C unit (cpu.go).
		l.declare("dx_cpu_need", "declare void @dx_cpu_need(i64, ptr)")
		l.emit("call void @dx_cpu_need(i64 %d, ptr %s)", m, l.cstr(cpuNeedMsg(fn.Name(), m)))
	}
	// The handle a mut method on a field goes through: the object
	// behind it is held for the call, as the C backend holds it, so
	// the open-coded list operations step aside.
	var xlField ast.Expr
	if ci.Recv != nil && ci.Derefs == 0 && fn.Sig != nil && fn.Sig.Recv != nil && fn.Sig.Recv.Mode == ast.Mut {
		if h, ok := l.g.mutHandleOf(ci.Recv); ok && purePath(h) {
			xlField = h
		}
	}
	if xlField == nil && fn.Builtin && fn.Pkg != nil && fn.Pkg.Name == "prelude" && fn.Recv != nil && fn.Recv.Obj.Name() == "List" && ci.Derefs == 0 {
		switch fn.Name() {
		case "sort":
			if lit, ok := unparen(ci.Args[0]).(*ast.FuncLit); ok && len(ci.Args) == 1 {
				return l.sortSite(ci, lit)
			}
		case "push":
			return l.listPush(x, ci)
		case "get":
			return l.listGet(x, ci)
		case "pop":
			return l.listPop(x, ci)
		case "len":
			base := l.exprBase(ci.Recv)
			n := l.tmp()
			l.emit("%s = load i64, ptr %s", n, l.gep(base, l.lenOff()))
			return llVal{t: types.Typ[types.Size], v: n}
		}
	}
	// s.push(f"...") on a string formats into s's buffer, as the C
	// backend's does (stringPushFString).
	if xlField == nil && l.g.stringPushFString(ci) != nil {
		fs := ci.Args[0].(*ast.FString)
		place := l.place(stripAnd(ci.Recv))
		l.declare("dx_str_take_sb", "declare void @dx_str_take_sb(ptr, ptr)")
		l.declare("dx_str_put_sb", "declare void @dx_str_put_sb(ptr, ptr)")
		sbT := &types.Tuple{Elems: []types.Type{&types.Ptr{Elem: types.Typ[types.U8]}, types.Typ[types.Size], types.Typ[types.Size]}}
		sb := l.allocaFor(sbT, "sb")
		l.emit("call void @dx_str_take_sb(ptr %s, ptr %s)", place, sb)
		l.fstringInto(fs, sb)
		l.emit("call void @dx_str_put_sb(ptr %s, ptr %s)", place, sb)
		return llVal{t: types.Unit, v: "undef"}
	}
	if op := checker.MemOp(fn); op != "" && ci.Kind == checker.CallFunc {
		return l.memOp(op, ci)
	}
	if op := checker.CtOp(fn); op != "" && ci.Kind == checker.CallFunc && len(ci.Args) == 1 {
		return l.ctOp(op, ci)
	}
	if fn.Builtin && fn.Pkg != nil && fn.Pkg.Name == "math" && fn.Name() == "sqrt" {
		l.declare("llvm.sqrt.f64", "declare double @llvm.sqrt.f64(double)")
		a := l.coerce(l.expr(ci.Args[0], types.Typ[types.F64]), types.Typ[types.F64])
		r := l.tmp()
		l.emit("%s = call double @llvm.sqrt.f64(double %s)", r, a.v)
		return llVal{t: types.Typ[types.F64], v: r}
	}
	// f.get() on a sync.Frozen: the value where it lies in the box, a
	// borrow, as the C backend gives it (#1618), not a copy returned.
	if fn.Builtin && fn.Pkg != nil && fn.Pkg.Name == "sync" && fn.Recv != nil && fn.Recv.Obj.Name() == "Frozen" && fn.Name() == "get" && ci.Derefs == 0 {
		return l.frozenGet(ci)
	}
	var inst *fnInst
	if ci.Kind == checker.CallMethod && ci.Recv != nil {
		inst = l.g.methodInstance(l.typeOf(ci.Recv), fn.Name(), fn, ci.Binds)
	} else {
		inst = l.g.instance(fn, ci.Binds)
	}
	sig := inst.sig
	// A receiver behind a handle: the method takes the object in the
	// box; a ref mut is held exclusively for a mut call.
	recvArg, xlEnd := "", ""
	if ci.Recv != nil && ci.Derefs > 0 && sig.Recv != nil {
		recvArg, xlEnd = l.handleRecv(sig.Recv, ci.Recv, x)
	}
	defer func() {
		if xlEnd != "" && !l.fn.term {
			l.emit("call void @%s(ptr %s, i32 %d)", l.xlBridgeN("end"), xlEnd, l.g.info.XlHeld[x])
		}
	}()
	// Arguments: pointers for mut and aggregates, registers for scalars.
	var args []string
	arg := func(p *types.Param, e ast.Expr) string {
		pt := l.g.subst(p.Type)
		switch {
		case p.Mode == ast.Mut:
			return "ptr " + l.place(stripAnd(e))
		case !l.isScalar(pt):
			if p.Mode == ast.Own {
				// A handle the callee keeps, moved in anywhere in the
				// argument (noteMoved).
				l.g.offerDepth++
			}
			v := l.expr(e, pt)
			if p.Mode == ast.Own {
				v = l.consumeHeld(l.coerceTo(v, pt, e), e)
				l.g.offerDepth--
			} else {
				v = l.lendTo(v, pt)
			}
			if l.g.rootedAtGlobalVar(e) {
				// A package-level var is not the caller's to lend: the
				// callee, or anything it calls, may assign it by name.
				// The argument is its value now, as in the C backend
				// (conv.go, stablePlace).
				tmp := l.allocaFor(pt, "garg")
				l.memcpy(tmp, v.v, pt)
				v.v = tmp
			}
			return "ptr " + v.v
		default:
			own := p.Mode == ast.Own && !isTrivial(pt)
			if own {
				l.g.offerDepth++
			}
			v := l.coerce(l.expr(e, pt), pt)
			if own {
				v = l.consumeHeld(v, e)
				l.g.offerDepth--
			}
			return l.scalar(pt) + " " + v.v
		}
	}
	vals := make([]string, len(sig.Params))
	genArgs := func() {
		leaves, mark := laterLeaves(ci.Args[:len(sig.Params)]), len(l.fn.holds)
		for _, i := range writtenOrder(ci.Args[:len(sig.Params)]) {
			// A call among the argument's own operands sets and clears the
			// flag for its arguments: this argument's flag is put back.
			saved := l.fn.holdArg
			l.fn.holdArg = leaves[i]
			vals[i] = arg(sig.Params[i], ci.Args[i])
			l.fn.holdArg = saved
		}
		l.releaseHolds(mark)
	}
	if ci.ArgsFirst {
		// k * v is v.scale(k) with k written first: evaluated before
		// the receiver (SYNTAX §14).
		genArgs()
	}
	if sig.Recv != nil && recvArg != "" {
		args = append(args, recvArg)
	} else if sig.Recv != nil && xlField == nil {
		args = append(args, arg(sig.Recv, ci.Recv))
	}
	if !ci.ArgsFirst {
		genArgs()
	}
	args = append(args, vals...)
	l.xlExclBegin(x)
	if xlField != nil {
		// The arguments are evaluated; now the receiver is located and
		// the object held until the call returns.
		recv := "ptr " + l.place(ci.Recv)
		hv := l.expr(xlField, nil)
		l.emit("call void @%s(ptr %s, i32 %d)", l.xlBridgeN("begin"), hv.v, l.g.info.XlHeld[x])
		xlEnd = hv.v
		args = append([]string{recv}, args...)
	}
	if xlField == nil && recvArg == "" {
		if v, ok := l.simdOp(x, inst, args); ok {
			return v
		}
	}
	rt := sig.Result
	hasResult := rt != nil && !isUnit(rt) && !isNeverT(rt)
	if l.g.llEligible(fn) && !l.scrubEntry(inst) {
		// A direct call in IR.
		np := l.noPanicCall(fn)
		if hasResult && !l.isScalar(rt) {
			out, given := l.resultSlot(x, ci, sig, rt)
			l.emit("call void @ll_%s(%s)%s", inst.name, strings.Join(append([]string{"ptr " + out}, args...), ", "), np)
			if given {
				return llVal{t: rt, v: out}
			}
			return l.callResult(x, ci, sig, rt, out)
		}
		if hasResult {
			r := l.tmp()
			l.emit("%s = call %s @ll_%s(%s)%s", r, l.scalar(rt), inst.name, strings.Join(args, ", "), np)
			return l.scalarResult(rt, r, sig.ResultBorrow)
		}
		l.emit("call void @ll_%s(%s)%s", inst.name, strings.Join(args, ", "), np)
		if rt != nil && isNeverT(rt) {
			l.emit("unreachable")
			l.deadBlock("after.never")
		}
		return llVal{t: types.Unit, v: "undef"}
	}
	if len(ci.Extra) > 0 {
		return l.variadicCall(x, ci, inst, args)
	}
	// Through the bridge: scalars widen to i64/double, aggregates by pointer.
	// A builtin that keeps an own argument that moved a candidate handle
	// is called through its wrapper, which offers it once stored (#1992).
	l.offerCall = l.g.moved != moved
	name, irParams, irRet := l.bridgeFor(inst)
	var bargs []string
	k := 0
	if hasResult && !l.isScalar(rt) {
		k = 1
	}
	for i, a := range args {
		ty, v := splitArg(a)
		want := irParams[i+k]
		if ty != want {
			w := l.tmp()
			if ty == "i1" {
				l.emit("%s = zext i1 %s to i64", w, v)
			} else if want == "double" {
				l.emit("%s = fpext float %s to double", w, v)
			} else {
				// A narrower integer: widen as the C type would convert.
				var pt types.Type
				if sig.Recv != nil && i == 0 {
					pt = sig.Recv.Type
				} else if sig.Recv != nil {
					pt = sig.Params[i-1].Type
				} else {
					pt = sig.Params[i].Type
				}
				if b := basicOf(l.g.subst(pt)); b != nil && isSignedKind(b) {
					l.emit("%s = sext %s %s to i64", w, ty, v)
				} else {
					l.emit("%s = zext %s %s to i64", w, ty, v)
				}
			}
			v = w
		}
		bargs = append(bargs, want+" "+v)
	}
	if hasResult && !l.isScalar(rt) {
		out, given := l.resultSlot(x, ci, sig, rt)
		l.emit("call void @%s(%s)%s", name, strings.Join(append([]string{"ptr " + out}, bargs...), ", "), l.bridgeCall(name))
		if given {
			return llVal{t: rt, v: out}
		}
		return l.callResult(x, ci, sig, rt, out)
	}
	if hasResult {
		r := l.tmp()
		l.emit("%s = call %s @%s(%s)%s", r, irRet, name, strings.Join(bargs, ", "), l.bridgeCall(name))
		want := l.scalar(rt)
		if want == irRet {
			return l.scalarResult(rt, r, sig.ResultBorrow)
		}
		n := l.tmp()
		switch {
		case want == "i1":
			l.emit("%s = icmp ne i64 %s, 0", n, r)
		case want == "float":
			l.emit("%s = fptrunc double %s to float", n, r)
		default:
			l.emit("%s = trunc i64 %s to %s", n, r, want)
		}
		return l.scalarResult(rt, n, sig.ResultBorrow)
	}
	l.emit("call void @%s(%s)%s", name, strings.Join(bargs, ", "), l.bridgeCall(name))
	if rt != nil && isNeverT(rt) {
		l.emit("unreachable")
		l.deadBlock("after.never")
	}
	return llVal{t: types.Unit, v: "undef"}
}

func splitArg(a string) (ty, v string) {
	i := strings.LastIndex(a, " ")
	return a[:i], a[i+1:]
}

func stripAnd(e ast.Expr) ast.Expr {
	if u, ok := unparen(e).(*ast.UnaryExpr); ok && u.Op == token.AND {
		return u.X
	}
	return e
}

// listPush open-codes List.push: grow when full, store, count.
func (l *llGen) listPush(x *ast.CallExpr, ci *checker.CallInfo) llVal {
	recvT := l.typeOf(ci.Recv)
	n, _ := recvT.(*types.Named)
	et := l.g.subst(n.Args[0])
	self := l.place(stripAnd(ci.Recv))
	// The list keeps the element: a handle a variable's last use moves
	// in is counted (noteMoved), and the slot offered to the collector
	// once stored, as offerWrapper does for the C backend's push.
	moved := l.g.moved
	l.g.offerDepth++
	v := l.expr(ci.Args[0], et)
	defer func() { l.g.offerDepth-- }()
	if !l.isScalar(et) {
		// A list of an interface type takes any value that satisfies
		// it: boxed here, as an argument of an ordinary call is.
		v = l.consume(l.coerceTo(v, et, ci.Args[0]), ci.Args[0])
	} else {
		v = l.coerce(v, et)
		if !isTrivial(et) {
			// A handle is a scalar that owns: the list takes it.
			v = l.consume(v, ci.Args[0])
		}
	}
	el := l.layoutOf(et)
	if !l.g.hoistedKey(l.fn.uniq, stripAnd(ci.Recv)) {
		l.listMut(recvT, self)
	}
	lenP, capP := l.gep(self, l.lenOff()), l.gep(self, l.lenOff()+8)
	hdr := l.tbaa("header")
	n1 := l.tmp()
	l.emit("%s = load i64, ptr %s%s", n1, lenP, hdr)
	c1 := l.tmp()
	l.emit("%s = load i64, ptr %s%s", c1, capP, hdr)
	full := l.tmp()
	l.emit("%s = icmp eq i64 %s, %s", full, n1, c1)
	grow, done := l.label("grow"), l.label("push")
	l.emit("br i1 %s, label %%%s, label %%%s", full, grow, done)
	l.block(grow)
	grower := listGrowFn(et)
	l.declare(grower, fmt.Sprintf("declare void @%s(ptr, i64)", grower))
	l.emit("call void @%s(ptr %s, i64 %d)", grower, self, el.size)
	l.emit("br label %%%s", done)
	l.block(done)
	items := l.tmp()
	l.emit("%s = load ptr, ptr %s%s", items, self, hdr)
	n2 := l.tmp()
	l.emit("%s = load i64, ptr %s%s", n2, lenP, hdr)
	slot := l.tmp()
	l.emit("%s = getelementptr inbounds [%d x i8], ptr %s, i64 %s", slot, el.size, items, n2)
	if l.isScalar(et) {
		if l.fn.elemPtrs == nil {
			l.fn.elemPtrs = map[string]bool{}
		}
		l.fn.elemPtrs[slot] = true
	}
	l.store(et, slot, v.v)
	n3 := l.tmp()
	l.emit("%s = add i64 %s, 1", n3, n2)
	l.emit("store i64 %s, ptr %s%s", n3, lenP, hdr)
	if l.g.moved != moved {
		l.offerAt(et, slot)
	}
	return llVal{t: types.Unit, v: "undef"}
}

// listGet open-codes List.get: the bounds check, and the element
// borrowed into a Some, as the C backend's body does. Through its
// bridge it was a call and a copy of the whole Option out of it, on
// every element a loop reads.
func (l *llGen) listGet(x *ast.CallExpr, ci *checker.CallInfo) llVal {
	n, _ := l.typeOf(ci.Recv).(*types.Named)
	et := l.g.subst(n.Args[0])
	rt := l.g.subst(l.typeOf(x))
	self := l.exprBase(ci.Recv)
	sizeT := types.Typ[types.Size]
	i := l.coerce(l.expr(ci.Args[0], sizeT), sizeT)
	n1 := l.tmp()
	l.emit("%s = load i64, ptr %s", n1, l.gep(self, l.lenOff()))
	in := l.tmp()
	l.emit("%s = icmp ult i64 %s, %s", in, i.v, n1)
	return l.listOption(self, in, et, rt, true, func() string { return i.v })
}

// listPop open-codes List.pop: the last element moved out into a Some,
// and the count one less; None from an empty list.
func (l *llGen) listPop(x *ast.CallExpr, ci *checker.CallInfo) llVal {
	n, _ := l.typeOf(ci.Recv).(*types.Named)
	et := l.g.subst(n.Args[0])
	rt := l.g.subst(l.typeOf(x))
	self := l.place(stripAnd(ci.Recv))
	if !l.g.hoistedKey(l.fn.uniq, stripAnd(ci.Recv)) {
		l.listMut(l.typeOf(ci.Recv), self)
	}
	lenP := l.gep(self, l.lenOff())
	n1 := l.tmp()
	l.emit("%s = load i64, ptr %s", n1, lenP)
	any := l.tmp()
	l.emit("%s = icmp ne i64 %s, 0", any, n1)
	return l.listOption(self, any, et, rt, false, func() string {
		n2 := l.tmp()
		l.emit("%s = sub i64 %s, 1", n2, n1)
		l.emit("store i64 %s, ptr %s", n2, lenP)
		return n2
	})
}

// listOption builds the Option rt that List.get and List.pop return:
// when cond holds, Some of the element at the index at() computes on
// that path, else None. A borrowed result is the list's element itself,
// not dropped by the caller; an owned one was moved out of the list.
func (l *llGen) listOption(self, cond string, et, rt types.Type, borrowed bool, at func() string) llVal {
	el := l.layoutOf(et)
	out := l.allocaFor(rt, "listopt")
	_, niche := l.g.optNiche(rt)
	some, none, done := l.label("lsome"), l.label("lnone"), l.label("lopt")
	l.emit("br i1 %s, label %%%s, label %%%s", cond, some, none)
	l.block(some)
	idx := at()
	items := l.tmp()
	l.emit("%s = load ptr, ptr %s", items, self)
	slot := l.tmp()
	l.emit("%s = getelementptr inbounds [%d x i8], ptr %s, i64 %s", slot, el.size, items, idx)
	if niche {
		l.store(et, out, l.load(et, slot))
	} else {
		lo := l.layoutOf(rt)
		l.storeTag(rt, l.g.optTag("Some"), out)
		l.store(et, l.gep(out, lo.unionOff+lo.variants["Some"][0].off), l.load(et, slot))
	}
	if !borrowed && types.StoresSecret(et) {
		// A pop moved the element out: the slot it leaves in the
		// buffer's slack keeps no copy of its secrets.
		l.declare("dx_rt_wipe", "declare void @dx_rt_wipe(ptr, i64)")
		l.emit("call void @dx_rt_wipe(ptr %s, i64 %d)", slot, el.size)
	}
	l.emit("br label %%%s", done)
	l.block(none)
	if niche {
		l.emit("store ptr null, ptr %s", out)
	} else {
		l.storeTag(rt, l.g.optTag("None"), out)
	}
	l.emit("br label %%%s", done)
	l.block(done)
	if niche {
		return l.scalarResult(rt, l.load(rt, out), borrowed)
	}
	return l.resultVal(rt, out, borrowed)
}

// convert is the numeric conversion T(x), T.truncate(x), T.saturate(x).
// constConvert is the conversion of n, an integer constant, to t, as
// mode says ("", saturate or truncate), computed here and spelled in t
// (#2523): spelled in its literal's type, int, n wrapped at 64 bits
// first. A plain conversion takes n when it fits an integer t, and its
// nearest value when t is a float; saturate clamps n to t's range;
// truncate keeps its low bits. Otherwise the conversion is left to its
// code and its check (false).
func (l *llGen) constConvert(n *big.Int, t types.Type, mode string) (llVal, bool) {
	bt := basicOf(t)
	if bt == nil || halfBasic(t) != nil {
		return llVal{}, false
	}
	if isFloatKind(bt) {
		if mode != "" {
			return llVal{}, false
		}
		f, _ := new(big.Float).SetInt(n).Float64()
		return llVal{t: t, v: floatLitOf(t, f)}, true
	}
	bits, signed, isInt := intLimits(bt)
	if !isInt {
		return llVal{}, false
	}
	lo, hi := big.NewInt(0), new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), uint(bits)), big.NewInt(1))
	if signed {
		hi = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), uint(bits-1)), big.NewInt(1))
		lo = new(big.Int).Neg(new(big.Int).Lsh(big.NewInt(1), uint(bits-1)))
	}
	v := new(big.Int).Set(n)
	switch mode {
	case "":
		if v.Cmp(lo) < 0 || v.Cmp(hi) > 0 {
			return llVal{}, false
		}
	case "saturate":
		if v.Cmp(lo) < 0 {
			v.Set(lo)
		} else if v.Cmp(hi) > 0 {
			v.Set(hi)
		}
	case "truncate":
		m := new(big.Int).Lsh(big.NewInt(1), uint(bits))
		v.Mod(v, m)
		if signed && v.Cmp(hi) > 0 {
			v.Sub(v, m)
		}
	}
	return llVal{t: t, v: v.String()}, true
}

// constIntArg is the value of e, a conversion's operand, when it is an
// integer constant: one the checker folded, or a literal, in
// parentheses or negated, whatever type each part was given. In
// `-9223372036854775809 as i128` the negation is an i128 and its
// literal an int, and in `(9223372036854775808) as u64` the parentheses
// are a u64 and the literal an int: spelled in the literal's type, the
// value wrapped at 64 bits (#2523), where the C backend's literal keeps
// its value whatever its type.
func (l *llGen) constIntArg(e ast.Expr) (*big.Int, bool) {
	return l.untypedInt(e)
}

// untypedInt is the value of e, an integer constant: the checker's
// folded value, or a literal, in parentheses or negated (#2523).
func (l *llGen) untypedInt(e ast.Expr) (*big.Int, bool) {
	if f := l.g.info.Consts[e]; f != nil {
		if f.IsFloat || f.Int == nil {
			return nil, false
		}
		return new(big.Int).Set(f.Int), true
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return l.untypedInt(x.X)
	case *ast.BasicLit:
		if x.Kind != token.INT {
			return nil, false
		}
		n, ok := new(big.Int).SetString(strings.ReplaceAll(x.Lit, "_", ""), 0)
		return n, ok
	case *ast.UnaryExpr:
		if x.Op == token.SUB {
			if n, ok := l.untypedInt(x.X); ok {
				return n.Neg(n), true
			}
		}
	}
	return nil, false
}

func (l *llGen) convert(v llVal, to types.Type, mode string, pos token.Pos) llVal {
	from := v.t
	fb, tb := basicOf(from), basicOf(to)
	if fb == nil || tb == nil || !l.isScalar(from) || !l.isScalar(to) {
		l.errorf("%s: the llvm backend cannot convert %s to %s", pos, from, to)
		return llVal{t: to, v: "undef"}
	}
	fty, tty := l.scalar(from), l.scalar(to)
	if fty == "i1" && tty != "i1" && !isFloatKind(tb) {
		// A bool to an integer (SPEC §4.4): false is 0 and true is 1,
		// a widening of the one bit and nothing else.
		r := l.tmp()
		l.emit("%s = zext i1 %s to %s", r, v.v, tty)
		return llVal{t: to, v: r}
	}
	if fty == "i1" || tty == "i1" {
		l.errorf("%s: the llvm backend cannot convert bools", pos)
		return llVal{t: to, v: "undef"}
	}
	if fb.IsHalf() || tb.IsHalf() {
		if r, ok := l.halfConvert(v, to); ok {
			return r
		}
		// To an integer: through the exact f64.
		v = llVal{t: types.Typ[types.F64], v: l.halfToF64(fb, v.v)}
		fb, fty = basicOf(v.t), "double"
	}
	r := l.tmp()
	if mode == "float_to_bits" || mode == "float_from_bits" {
		// T.to_bits(x) and T.from_bits(u): the same bits, read as the
		// other type (SPEC §4.4).
		l.emit("%s = bitcast %s %s to %s", r, fty, v.v, tty)
		return llVal{t: to, v: r}
	}
	switch {
	case isFloatKind(fb) && isFloatKind(tb):
		if fty == tty {
			return llVal{t: to, v: v.v}
		}
		if tty == "double" {
			l.emit("%s = fpext float %s to double", r, v.v)
		} else {
			l.emit("%s = fptrunc double %s to float", r, v.v)
		}
	case isFloatKind(tb):
		if isSignedKind(fb) {
			l.emit("%s = sitofp %s %s to %s", r, fty, v.v, tty)
		} else {
			l.emit("%s = uitofp %s %s to %s", r, fty, v.v, tty)
		}
	case isFloatKind(fb):
		// Trapping: NaN and out of range panic; the bounds are the
		// open upper bound 2^bits (exact in a double) and the minimum.
		d := v.v
		if fty == "float" {
			d = l.tmp()
			l.emit("%s = fpext float %s to double", d, v.v)
		}
		bits := intBits(tb)
		signed := isSignedKind(tb)
		var lo, hi float64
		if signed {
			lo, hi = -math.Ldexp(1, bits-1), math.Ldexp(1, bits-1)
		} else {
			lo, hi = 0, math.Ldexp(1, bits)
		}
		if mode == "saturate" {
			// NaN to zero, the infinities and anything beyond to the bounds.
			minV, maxV := minLit(bits), maxLit(bits)
			if !signed {
				minV, maxV = "0", umaxLit(bits)
			}
			isNan := l.tmp()
			l.emit("%s = fcmp uno double %s, %s", isNan, d, d)
			below := l.tmp()
			l.emit("%s = fcmp ole double %s, %s", below, d, floatLit(lo))
			above := l.tmp()
			l.emit("%s = fcmp oge double %s, %s", above, d, floatLit(hi))
			conv := l.tmp()
			if signed {
				l.emit("%s = fptosi double %s to %s", conv, d, tty)
			} else {
				l.emit("%s = fptoui double %s to %s", conv, d, tty)
			}
			s1 := l.tmp()
			l.emit("%s = select i1 %s, %s %s, %s %s", s1, above, tty, maxV, tty, conv)
			s2 := l.tmp()
			l.emit("%s = select i1 %s, %s %s, %s %s", s2, below, tty, minV, tty, s1)
			l.emit("%s = select i1 %s, %s 0, %s %s", r, isNan, tty, tty, s2)
			return llVal{t: to, v: r}
		}
		okLo := l.tmp()
		l.emit("%s = fcmp oge double %s, %s", okLo, d, floatLit(lo))
		okHi := l.tmp()
		l.emit("%s = fcmp olt double %s, %s", okHi, d, floatLit(hi))
		ok := l.tmp()
		l.emit("%s = and i1 %s, %s", ok, okLo, okHi)
		bad := l.tmp()
		l.emit("%s = xor i1 %s, true", bad, ok)
		l.check(bad, fmt.Sprintf("conversion to %s: value out of range", to)+releaseHint)
		if signed {
			l.emit("%s = fptosi double %s to %s", r, d, tty)
		} else {
			l.emit("%s = fptoui double %s to %s", r, d, tty)
		}
	default:
		fbits, tbits := intBits(fb), intBits(tb)
		fsigned, tsigned := isSignedKind(fb), isSignedKind(tb)
		fits := (tsigned && fsigned && fbits <= tbits) || (tsigned && !fsigned && fbits < tbits) || (!tsigned && !fsigned && fbits <= tbits)
		if mode == "saturate" && !fits {
			// Clamp in 128 bits.
			w := l.tmp()
			if fbits == 128 {
				w = v.v
			} else if fsigned {
				l.emit("%s = sext %s %s to i128", w, fty, v.v)
			} else {
				l.emit("%s = zext %s %s to i128", w, fty, v.v)
			}
			lo, hi := "0", umaxLit(tbits)
			if tsigned {
				lo, hi = minLit(tbits), maxLit(tbits)
			}
			if tbits == 128 {
				if tsigned {
					lo, hi = "-170141183460469231731687303715884105728", "170141183460469231731687303715884105727"
				} else {
					hi = "340282366920938463463374607431768211455"
				}
			}
			// An unsigned source is never below any minimum; a signed one
			// is compared as such.
			c2 := l.tmp()
			if fsigned {
				l.emit("%s = icmp sgt i128 %s, %s", c2, w, hi)
			} else {
				l.emit("%s = icmp ugt i128 %s, %s", c2, w, hi)
			}
			s1 := l.tmp()
			l.emit("%s = select i1 %s, i128 %s, i128 %s", s1, c2, hi, w)
			s2 := s1
			if fsigned {
				c1 := l.tmp()
				l.emit("%s = icmp slt i128 %s, %s", c1, w, lo)
				s2 = l.tmp()
				l.emit("%s = select i1 %s, i128 %s, i128 %s", s2, c1, lo, s1)
			}
			if tbits == 128 {
				return llVal{t: to, v: s2}
			}
			l.emit("%s = trunc i128 %s to %s", r, s2, tty)
			return llVal{t: to, v: r}
		}
		if !fits && mode == "" {
			// Compare in 128 bits against the target's range.
			w := l.tmp()
			if fbits == 128 {
				w = v.v
			} else if fsigned {
				l.emit("%s = sext %s %s to i128", w, fty, v.v)
			} else {
				l.emit("%s = zext %s %s to i128", w, fty, v.v)
			}
			var conds []string
			if fsigned && !tsigned {
				c := l.tmp()
				l.emit("%s = icmp slt i128 %s, 0", c, w)
				conds = append(conds, c)
			}
			if tbits < 128 {
				if tsigned {
					c1, c2 := l.tmp(), l.tmp()
					l.emit("%s = icmp slt i128 %s, %s", c1, w, minLit(tbits))
					l.emit("%s = icmp sgt i128 %s, %s", c2, w, maxLit(tbits))
					if fsigned {
						conds = append(conds, c1, c2)
					} else {
						c3 := l.tmp()
						l.emit("%s = icmp ugt i128 %s, %s", c3, w, maxLit(tbits))
						conds = append(conds, c3)
					}
				} else {
					c := l.tmp()
					if fsigned {
						l.emit("%s = icmp sgt i128 %s, %s", c, w, umaxLit(tbits))
					} else {
						l.emit("%s = icmp ugt i128 %s, %s", c, w, umaxLit(tbits))
					}
					conds = append(conds, c)
				}
			} else if !fsigned && tsigned {
				c := l.tmp()
				l.emit("%s = icmp slt i128 %s, 0", c, w)
				conds = append(conds, c)
			}
			bad := conds[0]
			for _, c := range conds[1:] {
				n := l.tmp()
				l.emit("%s = or i1 %s, %s", n, bad, c)
				bad = n
			}
			l.check(bad, fmt.Sprintf("conversion to %s: value out of range", to)+releaseHint)
		}
		switch {
		case fty == tty:
			return llVal{t: to, v: v.v}
		case tbits < fbits:
			l.emit("%s = trunc %s %s to %s", r, fty, v.v, tty)
		case fsigned:
			l.emit("%s = sext %s %s to %s", r, fty, v.v, tty)
		default:
			l.emit("%s = zext %s %s to %s", r, fty, v.v, tty)
		}
	}
	return llVal{t: to, v: r}
}

func maxLit(bits int) string {
	switch bits {
	case 8:
		return "127"
	case 16:
		return "32767"
	case 32:
		return "2147483647"
	}
	return "9223372036854775807"
}

func umaxLit(bits int) string {
	switch bits {
	case 8:
		return "255"
	case 16:
		return "65535"
	case 32:
		return "4294967295"
	}
	return "18446744073709551615"
}

// entrySignatureC is the header of the C entry of an IR definition:
// the function's C signature, noinline, without what inlineAttrC gives
// @inline (DX_INLINE, DX_INLINE_KERNEL, inline). The IR definition
// carries @inline's attribute itself (alwaysinline or inlinehint), and
// the entry is out of line by design: written with both, gcc warned of
// the pair into the build's output (#2234). @cold keeps its cold.
func (l *llGen) entrySignatureC(inst *fnInst) string {
	if strings.Contains(l.g.inlineAttrC(inst), "cold") {
		return l.g.signatureCWith(inst, "__attribute__((cold, noinline)) ")
	}
	return l.g.signatureCWith(inst, "__attribute__((noinline)) ")
}
