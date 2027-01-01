// Package cgen emits C from a checked deox program.
//
// Generics are monomorphised: every function and type instance used by the
// program is emitted once under a mangled name. Ownership becomes drop
// flags: an owned local carries a boolean that is cleared when the value is
// moved and consulted at scope exit. Borrows are plain copies of handles
// with no count traffic, exactly as SPEC §2.9 describes.
package cgen

import (
	"fmt"
	"sort"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/framesplit"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Error is a code generation failure: a construct the backend does not
// handle yet.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

// Gen holds the state of one generation.
type Gen struct {
	// sharesWalk is set while a share walk of a type that holds a
	// closure that may cross tasks is written (markFn, holdsShares,
	// #2222): its function values are read through their descriptors.
	sharesWalk bool
	// own records the ownership decisions taken, for a test (own.go);
	// nil otherwise.
	own *ownRecorder
	// offerDepth is above zero while an assignment into a place, not a
	// plain variable, is generated: a handle a variable's last use moves
	// there is counted (noteMoved, #1992).
	offerDepth int
	// moved counts those moves so far: a store or a builtin call that
	// saw it rise offers what it stored, once stored (#1992).
	moved int
	// offerWrappers are the builtin wrappers that offer what the builtin
	// stored (offerWrapper), by name.
	offerWrappers map[string]bool
	// ifaces is the program's map of the concrete types boxed into each
	// interface (checker.IfaceImpls), made on the first question
	// canCycle asks, the program checked by then (#2010); the REPL's is
	// open (GenerateInput).
	ifaces *types.IfaceImpls
	// fwdNodes is, for each forwarding key whose id was made in a
	// program with node layers, whether its layer is a node (forwardID,
	// #2042).
	fwdNodes map[string]bool
	// tids are the type ids given to method tables so far, by id, with
	// the canonical key each was made from: shared by the units of one
	// program (typeID).
	tids map[uint64]string
	// filled are the enums laid out with every byte a member (fillEnum),
	// by typeKey: a value of one is built as one compound literal.
	filled map[string]bool
	// convAt is where the conversion being written stands (convFail).
	convAt token.Pos
	// sites says the LLVM backend's checks name their values and place
	// (a test build); a -g build does too (llvm.go, checkIndexAt).
	sites bool
	// cpuHelpers are the @inline functions a wide @cpu function
	// reaches (cpuHelper), nil until first asked.
	cpuHelpers map[*types.Func]bool
	// fxPre is a statement the next effects entry (entryC) runs before
	// its frame is entered: a builtin's copy of a shared buffer.
	fxPre string
	// staticN numbers the objects frozen values are laid out in:
	// the items of a list, a box.
	staticN int
	// effects builds for the sanitizer of `deox test -effects`
	// (effects.go): every function declared with an effect is entered
	// through a C entry that tells the runtime so.
	effects bool
	// neon says the unit calls an intrinsic of arm64's (cpu.go).
	neon bool
	// fieldRounds names, for the handle of each fields[T] loop being
	// unrolled, the field its round is about (reflect.go).
	fieldRounds map[*types.Var]*fieldRound
	// variantRounds names, for the handle of each variants[T] loop
	// being unrolled, the variant its round is about (reflect.go).
	variantRounds map[*types.Var]*variantRound
	// unrollCalls is what a call to each function costs an unrolled
	// loop (unroll.go).
	unrollCalls map[*types.Func]int64
	pkg         *types.Package       // the unit's package under separate compilation; nil for one unit
	exact       bool                 // a -profile build: every function of the program keeps a frame of its own
	statics     map[*types.Func]bool // the main package's functions that are static (staticFuncs)
	bridge      bool                 // the LLVM backend: user functions are IR, this unit bridges to them
	ll          *llGen
	callbacks   map[*fnInst]string         // C-callable trampolines by target
	cFaces      bool                       // the unit gives C a way in: an export or a trampoline
	cbProtos    map[string]string          // a trampoline's prototype, by its name
	cbEarly     map[string]bool            // trampolines declared ahead of static data
	halfABI     bool                       // a 16-bit float crosses into C by value (halfabi.go)
	packedFns   map[*ast.FuncDecl]bool     // llKeepsInC's answers
	cpuInlined  map[*types.Func]bool       // what @cpu functions inline (placement.go)
	jsCallers   map[*ast.FuncDecl]bool     // callsJS's answers
	gpuModules  map[*types.Func]*gpuModule // each kernel's SPIR-V, or why there is none (kernel.go)
	groupThunks map[string]bool            // the gpu.cpu() group thunks written (kernel.go)
	plainThunks map[*fnInst]string         // closure code of named functions used as values
	lastThunk   string                     // the C function of the closure genClosure built last
	testErrs    map[*types.Func]string     // per @test function: the C that formats the error it returned
	sortN       int                        // sorts specialised at a call site
	variadicN   int                        // wrappers emitted by genVariadicCall
	info        *checker.Info
	main        *types.Package
	repl        *REPL    // an input of deox repl: the functions whose bodies are the session's (repl.go)
	replSlots   []replFn // the session's functions an input's unit has, for dx_repl_enter to set
	// replGlobals are the package-level values of the imported packages
	// an input's unit keeps in the host's storage, one for the session
	// (replGlobal), and replPkgs the packages whose initialisers run in
	// it only when it is the first unit to load them.
	replGlobals []replGlobal
	replPkgs    []*types.Package

	pre      strings.Builder // forward declarations
	vars     strings.Builder // package-level variables, after the types are complete
	typeDefs strings.Builder // struct definitions, dependency order
	lits     strings.Builder // string literals
	data     strings.Builder // package-level values that are static data (static.go)
	protos   strings.Builder // function prototypes
	funcs    strings.Builder // function bodies

	jsHelpers bool              // dx_js_string is in protos (js.go)
	jsTakes   map[string]string // std/js's imports of the host's, by T's key or name (js.go)
	jsInvoke  bool              // dx_js_invoke is written (js.go)
	jsWayIn   bool              // dx_js_exports is defined: the unit exports to JavaScript (js.go)
	jsRun     bool              // dxj_run, std/js's task of a closure, is written

	typeNames  map[string]string // type key -> C name
	usedNames  map[string]bool
	typeDone   map[string]bool
	typeActive map[string]bool
	helpers    map[string]string // "drop:"+key -> function name (emitted)
	descFields map[string]string // a candidate descriptor -> its initializer's fields (ifaceDesc)
	mayNest    map[string]bool   // dropMayNest's answers, by type key
	// Definitions that may only be written once no type is being defined:
	// what a pointer-only use of a type needs after its forward
	// declaration, so by-value recursion through a pointer lays out.
	pending   []func()
	typeDepth int

	fnInsts map[string]*fnInst
	// leaves says, per function, whether it goes without a stack check
	// (leaf.go).
	leaves   map[*types.Func]*leafInfo
	npNeeds  map[string]int               // the stack bounds of nopanic.go, by instance
	npMarked int                          // the @nopanic bodies this unit marked (framesplit.BodiesLineC)
	faces    map[ast.Expr]*types.Func     // the functions passed as a face in a @nopanic body (nopanic.go)
	faceOK   map[faceKey]bool             // faceable, by callee and parameter
	faceBusy map[faceKey]bool             // the keys faceKept is walking
	faceLean map[faceKey]bool             // the busy keys the walk under way took as kept
	npBodies map[*fnInst][2]string        // the LLVM backend: NAME_np's header and body, for a face (nopanic.go)
	faceLits map[*ast.FuncLit]*types.Func // the closures that are faces, by writer
	faceTh   map[*fnInst]string           // the faces written, by function
	// scrubSet says, by instance, which hold secrets (scrub.go).
	scrubSet map[string]bool
	// scrubLeans are scrubLean's estimates, by instance.
	scrubLeans map[string]*scrubLeanInfo
	fnQueue    []*fnInst
	fnDone     map[string]bool

	litIndex map[string]int
	tmpN     int
	thunkN   int

	fn      *fnState
	errs    []string
	globals map[*types.Var]*cvar
	// The declarations of the package-level values and the constants
	// their initialisers evaluate to, nil for one that is not constant.
	valueDecls   map[*types.Var]*ast.ValueDecl
	constGlobals map[*types.Var]*constVal
	// litGlobals are the read-only objects holding the values of
	// literals converted by from_literal, "" for one that has none.
	litGlobals map[*checker.Literal]string
	seeded     bool   // bridge mode: the entry package's functions are queued; later instances come from bodies
	initFn     string // the globals initialiser, "" when there are none
	shallow    bool   // emitting a shallow drop: skip candidate children
	// inPlace holds the in-place drop instances (inPlaceDrop) by name.
	inPlace map[string]*fnInst
	// structuralTop makes the next Named drop skip the type's own drop
	// method, for the receiver inside that method.
	structuralTop bool

	// Debug builds (lines.go): line directives are written, resets name
	// genFile, and declFiles maps a function to its source file.
	debug     bool
	genFile   string
	declFiles map[*ast.FuncDecl]string
	absFiles  map[string]string

	// A coverage build (cover.go): the counters of this unit.
	cov *coverUnit
	// What a debug build tells a debugger (debuginfo.go).
	dbg *debugState

	optionType *types.Named
	resultType *types.Named
	errorType  *types.Named
	listType   *types.Named
	preludePkg *types.Package
}

type fnInst struct {
	fn    *types.Func
	binds map[*types.TypeParam]types.Type
	name  string
	sig   *types.Signature
	// external marks a plain function with a translation unit of its own
	// (separate compilation): defined without static in its package's
	// unit, declared extern in every other.
	external bool
}

// Generate returns one C translation unit for the whole checked program.
func Generate(info *checker.Info) (string, error) { return generate(info, false, nil) }

// Unit is the C translation unit of one package under separate
// compilation: its plain functions and globals with external linkage,
// and a static copy of every generic instance, helper, type and builtin
// it uses. The main package's unit also holds the entry point.
type Unit struct {
	Pkg *types.Package
	C   string
	// File is the name the unit's own lines go by in a debug build
	// (GenerateDebug): the unit must be compiled from a file of that name
	// for a debugger to find it. Empty otherwise.
	File string
}

// GeneratePackages returns one translation unit per package. Units can
// be compiled on their own and cached by their text: a change to one
// package recompiles its unit and the units whose generated text that
// change reached, and the rest are linked as they were.
func GeneratePackages(info *checker.Info, tests bool) ([]Unit, error) {
	return generatePackages(info, tests, false, false, nil)
}

// GenerateProfile is GeneratePackages for a -profile build: the
// functions of the main package keep external linkage, so that the C
// compiler leaves each a frame a profile or a task dump names, where a
// release build lets it inline one called from one place.
func GenerateProfile(info *checker.Info) ([]Unit, error) {
	return generatePackages(info, false, false, true, nil)
}

// GenerateDebug is GeneratePackages for a debug build (SPEC §10): every
// statement is preceded by a #line directive naming its .dx file and
// line, and what has no source line (helpers, thunks, cleanup handlers)
// is put back on the lines of the generated file, which is Unit.File.
func GenerateDebug(info *checker.Info) ([]Unit, error) {
	// The debug unit is the release unit with directives added, which
	// TestDebugLines holds it to; at -O0 nothing is inlined anyway.
	return generatePackages(info, false, true, false, nil)
}

func generatePackages(info *checker.Info, tests, debug, exact bool, cov *coverPlan) ([]Unit, error) {
	var units []Unit
	// One set of type ids for every unit: a collision is the program's,
	// whichever units hold the two types (typeID).
	tids := map[uint64]string{}
	for _, p := range info.Packages {
		g := newGen(info)
		g.tids = tids
		g.pkg = p
		g.exact = exact
		if p.IsMain {
			g.statics = g.staticFuncs(p)
		}
		g.cov = cov.unit(p)
		if debug {
			g.debug = true
			g.genFile = pkgTag(p) + ".dx.c"
		}
		if g.main == nil {
			return nil, &Error{"no main package"}
		}
		g.pre.WriteString("typedef struct dx_unit_ { char _; } dx_unit_;\n")
		var mainFn *types.Func
		for _, d := range info.Decls[p] {
			if d.Func == nil || d.Func.Sig == nil || !g.isExternal(d.Func) {
				continue
			}
			g.instance(d.Func, nil)
			if p.IsMain && d.Func.Name() == "main" && d.Func.Recv == nil {
				mainFn = d.Func
			}
		}
		if p.IsMain && tests {
			for _, t := range info.Tests {
				g.instance(t, nil)
			}
			for _, f := range info.Fuzzes {
				g.instance(f, nil)
			}
			for _, ct := range info.CtTests {
				g.instance(ct.Func, nil)
			}
		} else if p.IsMain && mainFn == nil && !info.Library {
			return nil, &Error{"no main function"}
		}
		g.seedExports()
		g.emitGlobals()
		if p.IsMain && tests {
			g.emitBatchReset()
		}
		g.drain()
		if len(g.errs) > 0 {
			return nil, &Error{strings.Join(g.errs, "\n")}
		}
		var out strings.Builder
		g.writeUnit(&out)
		if p.IsMain {
			if tests {
				g.emitTestMain(&out, info.Tests)
			} else {
				g.emitMain(&out, mainFn)
			}
		}
		c := out.String()
		if g.debug {
			c = resolveLineResets(c, g.genFile)
		}
		units = append(units, Unit{Pkg: p, C: c, File: g.genFile})
	}
	return units, nil
}

// pkgTag names a package in external symbols.
func pkgTag(p *types.Package) string {
	if p == nil || p.IsMain {
		return "main"
	}
	return sanitize(p.Path)
}

// isExternal reports whether fn gets external linkage under separate
// compilation: a plain function or method with a body, generic in
// nothing, so that exactly one unit defines it. Generic functions,
// builtins and closures are instantiated where they are used.
func (g *Gen) isExternal(fn *types.Func) bool {
	// An @inline function has no unit of its own: each unit that
	// calls it holds a copy of its body, which is what lets the C
	// compiler inline it there.
	if g.pkg == nil || !plainFunc(fn) || fnAttr(fn, "inline") {
		return false
	}
	// Nothing imports the main package, so no other unit can name its
	// functions, and its leaves (staticFuncs) are static: inlined where
	// they are called once, as in a program built as one unit. n-body's
	// advance, kept out of line by its linkage alone, ran 1.5 times
	// slower. Not in a -profile build, whose profiles name every
	// function.
	return !fn.Pkg.IsMain || g.exact || !g.statics[fn]
}

// plainFunc reports whether fn is a function or method written with a
// body and generic in nothing: the ones that have one definition and a
// name that says their package (externalName), however the program is
// cut into units.
func plainFunc(fn *types.Func) bool {
	if fn.Pkg == nil || fn.Builtin || fn.Extern != "" || fn.Decl == nil || fn.Decl.Body == nil {
		return false
	}
	if generic(fn) {
		return false
	}
	return true
}

// generic reports whether fn has instances: it or its receiver's type
// has a type parameter that is not a unit's. Units are erased, so a
// function generic only in units, or a method of a type generic only
// in units, is plain to both backends.
func generic(fn *types.Func) bool {
	tps := fn.Sig.TypeParams
	if fn.Recv != nil {
		tps = append(append([]*types.TypeParam(nil), tps...), fn.Recv.TypeParams...)
	}
	for _, tp := range tps {
		if tp.Unit == nil {
			return true
		}
	}
	return false
}

// externalName is the symbol of an external function, the same in every
// unit: the package tag, the receiver type and the name.
func externalName(fn *types.Func) string {
	s := "dxe_" + pkgTag(fn.Pkg) + "_"
	if fn.Recv != nil {
		s += sanitize(fn.Recv.Obj.Name()) + "_m_"
	} else {
		s += "f_"
	}
	return s + sanitize(fn.Name())
}

// GenerateTests returns a translation unit whose entry point lists the
// package's tests with --list and runs one with --run NAME, exiting 0 on
// success and 1 when the test returns an error. A panic aborts.
func GenerateTests(info *checker.Info) (string, error) { return generate(info, true, nil) }

// GenerateTestsLines is GenerateTests with the #line directives of a
// debug build, which a report names the .dx file and line by
// (TestCtValgrind). It is compiled from a file named prog.c.
func GenerateTestsLines(info *checker.Info) (string, error) {
	return generateWith(info, true, nil, false, true)
}

// newGen prepares a generator over a checked program, finding the main
// package and the prelude's types.
func newGen(info *checker.Info) *Gen {
	g := &Gen{info: info,
		typeNames: map[string]string{}, usedNames: map[string]bool{}, typeDone: map[string]bool{},
		typeActive: map[string]bool{}, helpers: map[string]string{}, descFields: map[string]string{}, fwdNodes: map[string]bool{}, filled: map[string]bool{},
		fnInsts: map[string]*fnInst{}, fnDone: map[string]bool{}, litIndex: map[string]int{}, globals: map[*types.Var]*cvar{},
		tids: map[uint64]string{}, own: ownRecorderFor(info)}
	for _, p := range info.Packages {
		if p.IsMain {
			g.main = p
		}
		if p.Name == "prelude" {
			g.preludePkg = p
			for _, d := range info.Decls[p] {
				if d.Type != nil {
					switch d.Type.Obj.Name() {
					case "Option":
						g.optionType = d.Type
					case "Result":
						g.resultType = d.Type
					case "Error":
						g.errorType = d.Type
					case "List":
						g.listType = d.Type
					}
				}
			}
		}
	}
	// `size`, pointers and every layout the LLVM backend computes are
	// 64-bit; a target where they are not must be refused here, not
	// compiled into something that reads the wrong half of a word. The
	// runtime header asserts the same of the C compiler actually used.
	if bits := info.Target.SizeBits(); bits != 64 {
		g.errs = append(g.errs, fmt.Sprintf("cannot generate code for %s: the code generators assume a 64-bit size, and this target has %d", info.Target, bits))
	}
	// A function written in assembly is emitted on amd64, arm64 and
	// riscv64 (asmfunc.go). On another architecture it is refused
	// here by name rather than left out of the program.
	for _, p := range info.Packages {
		for _, d := range info.Decls[p] {
			if fd, ok := d.Decl.(*ast.FuncDecl); ok && fd.Asm != nil {
				if why := g.asmFuncRefusal(fd); why != "" {
					g.errs = append(g.errs, why)
				}
			}
		}
	}
	if helperOrder != 0 {
		g.helpersFirst(helperOrder)
	}
	return g
}

func generate(info *checker.Info, tests bool, cov *coverPlan, effects ...bool) (string, error) {
	return generateWith(info, tests, cov, len(effects) > 0 && effects[0], false)
}

func generateWith(info *checker.Info, tests bool, cov *coverPlan, effects, lines bool) (string, error) {
	g := newGen(info)
	g.effects = effects
	if lines {
		g.debug = true
		g.genFile = "prog.c"
	}
	g.cov = cov.unit(nil)
	if g.main == nil {
		return "", &Error{"no main package"}
	}
	g.pre.WriteString("typedef struct dx_unit_ { char _; } dx_unit_;\n")
	// Seed the queue with every non-generic function of the main package
	// and its methods; instances pull in what they use.
	var mainFn *types.Func
	for _, d := range info.Decls[g.main] {
		if d.Func == nil || d.Func.Sig == nil {
			continue
		}
		if generic(d.Func) {
			continue
		}
		inst := g.instance(d.Func, nil)
		if d.Func.Name() == "main" && d.Func.Recv == nil {
			mainFn = d.Func
			_ = inst
		}
	}
	if tests {
		g.testErrs = map[*types.Func]string{}
		for _, t := range info.Tests {
			g.queueTest(t)
		}
		for _, ct := range info.CtTests {
			g.queueTest(ct.Func)
		}
		for _, b := range info.Benches {
			g.instance(b, nil)
		}
		for _, f := range info.Fuzzes {
			g.instance(f, nil)
		}
	} else if mainFn == nil && !info.Library {
		return "", &Error{"no main function"}
	}
	g.seedExports()
	g.emitGlobals()
	if tests {
		g.emitBatchReset()
	}
	g.drain()
	if len(g.errs) > 0 {
		return "", &Error{strings.Join(g.errs, "\n")}
	}
	var out strings.Builder
	g.writeUnit(&out)
	if tests {
		g.emitTestMain(&out, info.Tests)
	} else {
		g.emitMain(&out, mainFn)
	}
	if g.debug {
		return resolveLineResets(out.String(), g.genFile), nil
	}
	return out.String(), nil
}

// queueTest queues a @test or @ct_test function and, for one that
// returns a Result, generates what prints its error, while the methods
// that calls can still be queued.
func (g *Gen) queueTest(t *types.Func) {
	g.instance(t, nil)
	if rn, ok := t.Sig.Result.(*types.Named); ok && rn.Origin() == g.resultType && len(rn.Args) == 2 {
		g.testErrs[t] = g.testErrorText(rn.Args[1], "r.u.v_Err._0", "sb_")
	}
}

// drain emits every queued instance, and what those pull in.
func (g *Gen) drain() {
	for len(g.fnQueue) > 0 {
		inst := g.fnQueue[0]
		g.fnQueue = g.fnQueue[1:]
		g.emitFunc(inst)
	}
}

// writeUnit assembles the sections of a translation unit.
func (g *Gen) writeUnit(out *strings.Builder) {
	out.WriteString("/* generated by deox; do not edit */\n")
	if g.npMarked > 0 {
		// How many @nopanic bodies the split must read marks of here.
		out.WriteString(framesplit.BodiesLineC(g.npMarked) + "\n")
	}
	out.WriteString("#include \"deox.h\"\n\n")
	if ProvenGuard() {
		out.WriteString(g.provenGuardPrologue())
	}
	// Option's tags as the prelude declares them (option.go, optTag).
	fmt.Fprintf(out, "#define DX_OPT_SOME %d\n#define DX_OPT_NONE %d\n\n", g.optTag("Some"), g.optTag("None"))
	if g.neon {
		// arm64's intrinsics (cpu.go), for the units that call one.
		out.WriteString("#if DX_CPU_KERNELS && defined(__aarch64__)\n#include <arm_neon.h>\n#endif\n\n")
	}
	out.WriteString(g.pre.String())
	out.WriteString("\n")
	out.WriteString(g.typeDefs.String())
	out.WriteString("\n")
	out.WriteString(g.vars.String())
	out.WriteString(g.lits.String())
	if g.data.Len() > 0 {
		out.WriteString("\n")
		out.WriteString(g.data.String())
	}
	out.WriteString(g.coverData())
	out.WriteString("\n")
	out.WriteString(g.protos.String())
	out.WriteString("\n")
	out.WriteString(g.asmFuncs())
	out.WriteString(g.funcs.String())
	if g.cFaces && !g.info.Target.FreeRuntime() {
		// A C thread may call in through this unit at any time: the
		// runtime hears so before main, and reports no deadlock.
		out.WriteString("\n__attribute__((constructor)) static void dx_unit_c_faces(void) { dx_note_c_faces(); }\n")
	}
	out.WriteString(g.debugData())
}

// emitInits declares the initialisers the entry point calls: every
// package's under separate compilation, in dependency order.
func (g *Gen) emitInits(out *strings.Builder) {
	if g.pkg == nil {
		return
	}
	for _, p := range g.info.Packages {
		if p != g.pkg {
			fmt.Fprintf(out, "void dxe_init_%s(void);\n", pkgTag(p))
		}
	}
}

func (g *Gen) callInits(out *strings.Builder) {
	if g.pkg == nil {
		if g.initFn != "" {
			fmt.Fprintf(out, "\t%s();\n", g.initFn)
		}
		return
	}
	for _, p := range g.info.Packages {
		fmt.Fprintf(out, "\tdxe_init_%s();\n", pkgTag(p))
	}
}

// emitTestMain writes the entry point of a test binary.
func (g *Gen) emitTestMain(out *strings.Builder, tests []*types.Func) {
	if g.info.Target.FreeRuntime() {
		g.emitTestMainNoTasks(out, tests)
		return
	}
	g.emitCtCalls(out)
	out.WriteString("\nstatic const char *dx_test_names[] = {")
	for _, t := range tests {
		fmt.Fprintf(out, " \"%s\",", t.Name())
	}
	for _, ct := range g.info.CtTests {
		fmt.Fprintf(out, " \"%s\",", ct.Func.Name())
	}
	out.WriteString(" NULL };\n")
	// The seeds each test asks for, @test(seeds: N), 0 for one that
	// names none: --list-seeds prints them for deox test, which runs
	// those tests under the simulator (docs/simulation.md).
	out.WriteString("static const int dx_test_seeds[] = {")
	for _, t := range tests {
		fmt.Fprintf(out, " %d,", g.info.TestSeeds[t])
	}
	out.WriteString(" 0 };\n")
	out.WriteString("static void dx_run_test(const char *name) {\n")
	for _, t := range tests {
		inst := g.fnInsts[g.instKey(t, nil)]
		fmt.Fprintf(out, "\tif (strcmp(name, \"%s\") == 0) {\n", t.Name())
		if t.Sig.Result == nil {
			fmt.Fprintf(out, "\t\t%s();\n\t\treturn;\n\t}\n", inst.name)
			continue
		}
		rt := g.cType(t.Sig.Result)
		fmt.Fprintf(out, "\t\t%s r = %s();\n\t\tif (r.tag == 1) {\n", rt, inst.name)
		// The error, whatever its type: a test that fails says why.
		out.WriteString("\t\t\tdx_sb sb_ = dx_sb_new();\n")
		out.WriteString(g.testErrs[t])
		out.WriteString("\t\t\tdx_string m = dx_sb_into_string(&sb_);\n\t\t\tfflush(stdout);\n\t\t\tfprintf(stderr, \"error: %.*s\\n\", (int)m.len, dx_str_data(m));\n")
		out.WriteString("\t\t\tdx_exit_code = 1;\n\t\t}\n\t\treturn;\n\t}\n")
	}
	// A timing test, run as a test: once on each class of input.
	for i, ct := range g.info.CtTests {
		fmt.Fprintf(out, "\tif (strcmp(name, \"%s\") == 0) {\n\t\tif (dx_ct_plain(dx_ct_call_%d, %d)) dx_exit_code = 1;\n\t\treturn;\n\t}\n", ct.Func.Name(), i, ct.N)
	}
	out.WriteString("\tfprintf(stderr, \"no such test: %s\\n\", name);\n\tdx_exit_code = 2;\n}\n")
	// Timing tests: dx_ct_time in the runtime measures one.
	out.WriteString("\nstatic const char *dx_ct_names[] = {")
	for _, ct := range g.info.CtTests {
		fmt.Fprintf(out, " \"%s\",", ct.Func.Name())
	}
	out.WriteString(" NULL };\n")
	out.WriteString("static void dx_run_ct(const char *name, double seconds) {\n")
	for i, ct := range g.info.CtTests {
		fmt.Fprintf(out, "\tif (strcmp(name, \"%s\") == 0) { dx_exit_code = dx_ct_time(name, dx_ct_call_%d, %d, seconds); return; }\n", ct.Func.Name(), i, ct.N)
	}
	out.WriteString("\tfprintf(stderr, \"no such timing test: %s\\n\", name);\n\tdx_exit_code = 2;\n}\n")
	// Benches: the function runs n iterations; n doubles until a run
	// takes half a second, and the line gives n and the nanoseconds
	// per iteration of that run.
	out.WriteString("\nstatic const char *dx_bench_names[] = {")
	for _, b := range g.info.Benches {
		fmt.Fprintf(out, " \"%s\",", b.Name())
	}
	out.WriteString(" NULL };\n")
	out.WriteString("static void dx_bench_loop(const char *name, void (*f)(dx_int)) {\n\tdx_int n = 1;\n\tfor (;;) {\n\t\tdx_int t0 = dx_now_ns();\n\t\tf(n);\n\t\tdx_int dt = dx_now_ns() - t0;\n\t\tif (dt >= 500000000 || n >= 1000000000) {\n\t\t\tprintf(\"%s %lld %lld\\n\", name, (long long)n, (long long)(dt / n));\n\t\t\treturn;\n\t\t}\n\t\tn = dt < 10000000 ? n * 10 : n * 2;\n\t}\n}\n")
	out.WriteString("static void dx_run_bench(const char *name) {\n")
	for _, b := range g.info.Benches {
		inst := g.fnInsts[g.instKey(b, nil)]
		fmt.Fprintf(out, "\tif (strcmp(name, \"%s\") == 0) { dx_bench_loop(name, %s); return; }\n", b.Name(), inst.name)
	}
	out.WriteString("\tfprintf(stderr, \"no such bench: %s\\n\", name);\n\tdx_exit_code = 2;\n}\n")
	g.emitFuzz(out)
	g.emitInits(out)
	out.WriteString("\nstatic void dx_main_task(void *arg) {\n\t(void)arg;\n")
	// A batch's key, out of the arguments before any of the package's
	// code runs (#2219).
	out.WriteString("\tdx_test_batch_key();\n")
	// The package's directory, for a runner that cannot start the test
	// in it: the iOS simulator's (internal/testrun/ios.go).
	out.WriteString("\t{\n\t\tconst char *dir = getenv(\"DEOX_TEST_DIR\");\n\t\tif (dir != NULL && *dir != 0 && chdir(dir) != 0) {\n\t\t\tfprintf(stderr, \"cannot enter %s: %s\\n\", dir, strerror(errno));\n\t\t\tdx_exit_code = 2;\n\t\t\treturn;\n\t\t}\n\t}\n")
	g.callInits(out)
	out.WriteString("\tif (dx_argc == 2 && strcmp(dx_argv[1], \"--list\") == 0) {\n\t\tfor (int i = 0; dx_test_names[i]; i++) printf(\"%s\\n\", dx_test_names[i]);\n\t\treturn;\n\t}\n")
	out.WriteString("\tif (dx_argc == 2 && strcmp(dx_argv[1], \"--list-seeds\") == 0) {\n\t\tfor (int i = 0; dx_test_names[i]; i++) printf(\"%s %d\\n\", dx_test_names[i], dx_test_seeds[i]);\n\t\treturn;\n\t}\n")
	out.WriteString("\tif (dx_argc == 3 && strcmp(dx_argv[1], \"--run\") == 0) {\n\t\tdx_run_test(dx_argv[2]);\n\t\treturn;\n\t}\n")
	// The tests named in one process, for deox test's DEOX_TEST_BATCH
	// (internal/testrun/batch.go).
	out.WriteString("\tif (dx_argc >= 3 && strcmp(dx_argv[1], \"--run-batch\") == 0) {\n\t\tdx_test_batch(dx_argc - 2, dx_argv + 2, dx_run_test, dx_batch_reset);\n\t\treturn;\n\t}\n")
	out.WriteString("\tif (dx_argc == 2 && strcmp(dx_argv[1], \"--list-fuzz\") == 0) {\n\t\tfor (int i = 0; dx_fuzz_names[i]; i++) printf(\"%s\\n\", dx_fuzz_names[i]);\n\t\treturn;\n\t}\n")
	out.WriteString("\tif (dx_argc >= 3 && strcmp(dx_argv[1], \"--run-fuzz\") == 0) {\n\t\tdx_run_fuzz(dx_argv[2], dx_argc - 3, dx_argv + 3);\n\t\treturn;\n\t}\n")
	out.WriteString("#ifdef DX_FUZZ\n\tif (dx_argc >= 3 && strcmp(dx_argv[1], \"--fuzz\") == 0) {\n\t\tdx_fuzz(dx_argv[2], dx_argc - 3, dx_argv + 3);\n\t\treturn;\n\t}\n#endif\n")
	out.WriteString("\tif (dx_argc == 2 && strcmp(dx_argv[1], \"--list-benches\") == 0) {\n\t\tfor (int i = 0; dx_bench_names[i]; i++) printf(\"%s\\n\", dx_bench_names[i]);\n\t\treturn;\n\t}\n")
	out.WriteString("\tif (dx_argc == 3 && strcmp(dx_argv[1], \"--bench\") == 0) {\n\t\tdx_run_bench(dx_argv[2]);\n\t\treturn;\n\t}\n")
	out.WriteString("\tif (dx_argc == 2 && strcmp(dx_argv[1], \"--list-ct\") == 0) {\n\t\tfor (int i = 0; dx_ct_names[i]; i++) printf(\"%s\\n\", dx_ct_names[i]);\n\t\treturn;\n\t}\n")
	out.WriteString("\tif (dx_argc == 4 && strcmp(dx_argv[1], \"--ct\") == 0) {\n\t\tdx_run_ct(dx_argv[2], strtod(dx_argv[3], NULL));\n\t\treturn;\n\t}\n")
	out.WriteString("\tfprintf(stderr, \"usage: %s --list | --list-seeds | --run NAME | --run-batch KEY NAME... | --list-benches | --bench NAME | --list-fuzz | --run-fuzz NAME [FILE...] | --list-ct | --ct NAME SECONDS\\n\", dx_argv[0]);\n\tdx_exit_code = 2;\n}\n")
	out.WriteString("\nint main(int argc, char **argv) {\n\tdx_init(argc, argv);\n\tdx_run(dx_main_task, NULL);\n}\n")
}

// ctKeepOff turns the sink off, for TestCtKeep, which compares a unit
// with it and without it.
var ctKeepOff bool

// isCtTest reports whether f is one of the entry package's @ct_test
// functions, whose bodies keep what they compute (ctKeep, #1896).
func (g *Gen) isCtTest(f *types.Func) bool {
	if ctKeepOff {
		return false
	}
	for _, ct := range g.info.CtTests {
		if ct.Func == f {
			return true
		}
	}
	return false
}

// emitCtCalls writes dx_ct_call_I for the I-th @ct_test function: it
// calls the function on its input and returns 1, having said why, when
// the function returns an error.
func (g *Gen) emitCtCalls(out *strings.Builder) {
	for i, ct := range g.info.CtTests {
		inst := g.fnInsts[g.instKey(ct.Func, nil)]
		fmt.Fprintf(out, "\nstatic int dx_ct_call_%d(dx_string s) {\n", i)
		if ct.Func.Sig.Result == nil {
			fmt.Fprintf(out, "\t%s(s);\n\treturn 0;\n}\n", inst.name)
			continue
		}
		fmt.Fprintf(out, "\t%s r = %s(s);\n\tif (r.tag == 1) {\n", g.cType(ct.Func.Sig.Result), inst.name)
		out.WriteString("\t\t\tdx_sb sb_ = dx_sb_new();\n")
		out.WriteString(g.testErrs[ct.Func])
		out.WriteString("\t\t\tdx_string m = dx_sb_into_string(&sb_);\n\t\t\tfflush(stdout);\n\t\t\tfprintf(stderr, \"error: %.*s\\n\", (int)m.len, dx_str_data(m));\n\t\t\tdx_str_drop(m);\n")
		out.WriteString("\t\treturn 1;\n\t}\n\treturn 0;\n}\n")
	}
}

// emitFuzz writes what runs the @fuzz functions: dx_run_fuzz calls one
// on the empty input and then on the contents of each file it is
// given, its corpus, as a test does; under DX_FUZZ, a build for
// fuzzing, dx_fuzz hands one to the engine (runtime/deox_fuzz.c),
// which calls it on the inputs it makes until the time is up or the
// function fails. A failure is a panic, which aborts, and the engine
// keeps the input.
func (g *Gen) emitFuzz(out *strings.Builder) {
	out.WriteString("\nstatic const char *dx_fuzz_names[] = {")
	for _, f := range g.info.Fuzzes {
		fmt.Fprintf(out, " \"%s\",", f.Name())
	}
	out.WriteString(" NULL };\n")
	out.WriteString("static void (*dx_fuzz_fn(const char *name))(dx_string) {\n")
	for _, f := range g.info.Fuzzes {
		inst := g.fnInsts[g.instKey(f, nil)]
		fmt.Fprintf(out, "\tif (strcmp(name, \"%s\") == 0) return %s;\n", f.Name(), inst.name)
	}
	out.WriteString("\treturn NULL;\n}\n")
	out.WriteString(`static void dx_fuzz_input(void (*f)(dx_string), const char *data, size_t n) {
	dx_string s = dx_str_from(data, (dx_size)n);
	f(s);
	dx_str_drop(s);
}
static void dx_run_fuzz(const char *name, int n, char **files) {
	void (*f)(dx_string) = dx_fuzz_fn(name);
	if (f == NULL) {
		fprintf(stderr, "no such fuzz function: %s\n", name);
		dx_exit_code = 2;
		return;
	}
	dx_fuzz_input(f, "", 0);
	for (int i = 0; i < n; i++) {
		FILE *in = fopen(files[i], "rb");
		if (in == NULL) {
			fprintf(stderr, "cannot read %s\n", files[i]);
			dx_exit_code = 2;
			return;
		}
		size_t cap = 4096, len = 0;
		char *buf = dx_xmalloc(cap);
		for (;;) {
			if (len == cap) buf = dx_xrealloc(buf, cap *= 2);
			size_t got = fread(buf + len, 1, cap - len, in);
			if (got == 0) break;
			len += got;
		}
		fclose(in);
		/* The input that fails is the one the trace is about. */
		fprintf(stderr, "input %s\n", files[i]);
		dx_fuzz_input(f, buf, len);
		free(buf);
	}
}
#ifdef DX_FUZZ
void dx_fuzz_main(void (*f)(dx_string), const char *work, const char *seeds, const char *artifacts, long seconds, long max_len, uint64_t seed);
static void dx_fuzz(const char *name, int n, char **args) {
	void (*f)(dx_string) = dx_fuzz_fn(name);
	if (f == NULL || n != 6) {
		fprintf(stderr, f == NULL ? "no such fuzz function: %s\n" : "usage: --fuzz %s WORK SEEDS ARTIFACTS SECONDS MAXLEN SEED\n", name);
		dx_exit_code = 2;
		return;
	}
	dx_fuzz_main(f, args[0], args[1], args[2], strtol(args[3], NULL, 10), strtol(args[4], NULL, 10), strtoull(args[5], NULL, 10));
}
#endif
`)
}

// emitTestMainNoTasks writes the entry point of a test binary for a
// target with no scheduler and no C library in the program's unit
// (wasi/wasm32, none/ARCH): dx_test_main, which the host's main calls
// with its arguments and whose result is the exit status. It lists the
// tests with --list and runs one with --run NAME, as the hosted one
// does; a test that fails by panicking ends the program in the host.
func (g *Gen) emitTestMainNoTasks(out *strings.Builder, tests []*types.Func) {
	out.WriteString("\nstatic const char *dx_test_names[] = {")
	for _, t := range tests {
		fmt.Fprintf(out, " \"%s\",", t.Name())
	}
	out.WriteString(" NULL };\n")
	// What @test(seeds: N) asks, as text, for --list-seeds
	// (docs/simulation.md): this main has no printf.
	out.WriteString("static const char *dx_test_seeds[] = {")
	for _, t := range tests {
		fmt.Fprintf(out, " \" %d\",", g.info.TestSeeds[t])
	}
	out.WriteString(" NULL };\n")
	out.WriteString(`static bool dx_test_eq(const char *a, const char *b) {
	while (*a != 0 && *a == *b) {
		a++;
		b++;
	}
	return *a == *b;
}
static dx_size dx_test_len(const char *s) {
	dx_size n = 0;
	while (s[n] != 0) n++;
	return n;
}
static void dx_test_say(int err, const char *a, const char *b) {
	dx_sb sb = dx_sb_new();
	dx_sb_push_bytes(&sb, a, dx_test_len(a));
	dx_sb_push_bytes(&sb, b, dx_test_len(b));
	dx_string s = dx_sb_into_string(&sb);
	if (err) dx_eprint(s); else dx_print(s);
	dx_str_drop(s);
}
static int dx_run_test(const char *name) {
`)
	for _, t := range tests {
		inst := g.fnInsts[g.instKey(t, nil)]
		fmt.Fprintf(out, "\tif (dx_test_eq(name, \"%s\")) {\n", t.Name())
		if t.Sig.Result == nil {
			fmt.Fprintf(out, "\t\t%s();\n\t\treturn 0;\n\t}\n", inst.name)
			continue
		}
		rt := g.cType(t.Sig.Result)
		fmt.Fprintf(out, "\t\t%s r = %s();\n\t\tif (r.tag == 1) {\n", rt, inst.name)
		out.WriteString("\t\t\tdx_sb sb_ = dx_sb_new();\n")
		out.WriteString("\t\t\tdx_sb_push_bytes(&sb_, \"error: \", 7);\n")
		out.WriteString(g.testErrs[t])
		out.WriteString("\t\t\tdx_string m = dx_sb_into_string(&sb_);\n\t\t\tdx_eprint(m);\n\t\t\tdx_str_drop(m);\n\t\t\treturn 1;\n\t\t}\n\t\treturn 0;\n\t}\n")
	}
	out.WriteString("\tdx_test_say(1, \"no such test: \", name);\n\treturn 2;\n}\n")
	g.emitInits(out)
	out.WriteString("\nint dx_test_main(int argc, char **argv) {\n")
	g.callInits(out)
	out.WriteString(`	if (argc == 2 && dx_test_eq(argv[1], "--list")) {
		for (int i = 0; dx_test_names[i]; i++) dx_test_say(0, dx_test_names[i], "");
		return 0;
	}
	if (argc == 2 && dx_test_eq(argv[1], "--list-seeds")) {
		for (int i = 0; dx_test_names[i]; i++) {
			dx_sb sb = dx_sb_new();
			dx_sb_push_bytes(&sb, dx_test_names[i], dx_test_len(dx_test_names[i]));
			dx_sb_push_bytes(&sb, dx_test_seeds[i], dx_test_len(dx_test_seeds[i]));
			dx_string s = dx_sb_into_string(&sb);
			dx_print(s);
			dx_str_drop(s);
		}
		return 0;
	}
	if (argc == 3 && dx_test_eq(argv[1], "--run")) return dx_run_test(argv[2]);
	/* No benches and no fuzzing here: they need the hosted runtime. */
	if (argc == 2 && (dx_test_eq(argv[1], "--list-benches") || dx_test_eq(argv[1], "--list-fuzz"))) return 0;
	dx_test_say(1, "usage: --list | --list-seeds | --run NAME", "");
	return 2;
}
`)
}

// testErrorText returns the C statements that append to the dx_sb named
// sb what a failed test's error says: val is the error, of type t.
func (g *Gen) testErrorText(t types.Type, val, sb string) string {
	saved := g.fn
	fs := newFnState(&fnInst{}) // no function: nothing is bound
	fs.indent = 3
	g.fn = fs
	g.pushErrorText(sb, t, val, 0)
	g.fn = saved
	return fs.body.String()
}

// pushErrorText formats an error value for the test runner: through its
// message() when it has one, as a boxed Error does; else through its
// format(); else, for an enum, as the variant's name with the payloads
// that are numbers, strings or errors themselves.
func (g *Gen) pushErrorText(sb string, t types.Type, val string, depth int) {
	text := func(s string) { g.w("dx_sb_push_str(&%s, %s);", sb, g.stringLit(s)) }
	switch u := t.(type) {
	case *types.Basic:
		if u.Kind != types.Never && u.Kind != types.Invalid && !u.IsUntyped() {
			g.pushFormatted(sb, u, val)
			return
		}
	case *types.Named:
		if it, ok := u.Underlying().(*types.Interface); ok {
			if it.Lookup("message") != nil {
				g.pushFormatted(sb, u, val)
				return
			}
			break
		}
		for _, name := range []string{"message", "format"} {
			f := u.Method(name)
			if f == nil || f.Sig == nil || f.Sig.Recv == nil || f.Sig.Recv.Mode != ast.Borrow || len(f.Sig.Params) != 0 || len(f.Sig.TypeParams) != 0 {
				continue
			}
			if b, ok := f.Sig.Result.(*types.Basic); !ok || b.Kind != types.String {
				continue
			}
			// The receiver's own type arguments instantiate the method.
			binds := map[*types.TypeParam]types.Type{}
			for i, tp := range u.Origin().TypeParams {
				if i < len(u.Args) {
					binds[tp] = u.Args[i]
				}
			}
			inst := g.instance(f, binds)
			g.w("{ dx_string m_ = %s(%s); dx_sb_push_str(&%s, m_); dx_str_drop(m_); }", g.entryV(inst), val, sb)
			return
		}
		if b, ok := u.Underlying().(*types.Basic); ok {
			g.pushErrorText(sb, b, val, depth)
			return
		}
		en, ok := u.Underlying().(*types.Enum)
		if _, niche := g.optNiche(u); !ok || niche {
			break
		}
		if depth == 0 {
			text(u.Obj.Name() + ".")
		}
		g.w("switch (%s.tag) {", val)
		for _, v := range en.Variants {
			g.w("case %d:", v.Index)
			g.fn.indent++
			text(v.Name)
			if len(v.Fields) > 0 && depth < 2 {
				text("(")
				for i, f := range v.Fields {
					if i > 0 {
						text(", ")
					}
					g.pushErrorText(sb, f.Type, g.fieldRead(u, f.Type, fmt.Sprintf("%s.u.%s.%s", val, variantC(v.Name), fieldName(f, i))), depth+1)
				}
				text(")")
			}
			g.w("break;")
			g.fn.indent--
		}
		g.w("}")
		return
	}
	// A payload with no text of its own: its type stands for it.
	text("<" + t.String() + ">")
}

func (g *Gen) errorf(format string, args ...any) {
	g.errs = append(g.errs, fmt.Sprintf(format, args...))
}

func (g *Gen) unsupported(what string) {
	g.errorf("the C backend does not support %s yet", what)
}

// ---------------------------------------------------------------------------
// Names

// A name the program chose never reaches the C compiler as it was
// written: the C headers define macros under names anyone might pick
// (unix, linux, EOF, EINVAL, errno, stdout, st_atime, major, M_PI_2),
// a different set on every system, and C reserves its keywords and
// every identifier that begins with two underscores or an underscore
// and a capital. Each kind of name is therefore written behind a prefix
// of the generator's own, which starts with a lowercase letter and
// which no header the runtime includes uses for a macro:
//
//	a struct field, a named payload field,
//	an interface method's slot                m_<name>     (fieldC)
//	an enum variant                           v_<Name>     (variantC)
//	a parameter                               p_<name>
//	a local                                   <name>_<n>, or l_<name>_<n>
//	                                          when the name does not start
//	                                          with a lowercase letter (localC)
//	a function, a method, a package value     dxe_..., dxf_..., dxg_...
//	a type                                    dxt_...
//
// Positional payload fields and tuple elements are _0, _1, ...; they
// are members, where a leading underscore is the program's to use.
// What the generator's own C text reads by name (builtins.go: the
// fields of os.FileInfo, process.Command and random.Rng, the code of
// io.Error.Other, the variants of Option and Result, the message slot
// of Error) is spelled there with the same prefixes.

// cIdent replaces what is not a letter, a digit or an underscore.
func cIdent(s string) string { return types.CIdent(s) }

// fieldC is the C member for a struct field, a named payload field of a
// variant, or an interface method's slot in a method table.
func fieldC(name string) string { return "m_" + cIdent(name) }

// selFieldC is the C member a field selector reads. A tuple's element,
// t.0, is selected as a field the checker names _0, and is the member
// _0 of the tuple's struct, not a field of the program's naming.
func selFieldC(x *ast.SelectorExpr, f *types.Field) string {
	if x.Sel != "" && x.Sel[0] >= '0' && x.Sel[0] <= '9' {
		return f.Name
	}
	return fieldC(f.Name)
}

// variantC is the C member of an enum's union for a variant.
func variantC(name string) string { return "v_" + cIdent(name) }

// localC is the stem of a local variable's C name, which a number
// follows. A name that starts with a lowercase letter is kept, so that
// a debugger shows `total_1`: no keyword ends in a number, and the
// headers' macros of that shape are capitals (M_PI_2, M_SQRT1_2).
// Any other is prefixed.
func localC(name string) string {
	s := sanitize(name)
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return "l_" + s
	}
	return s
}

func sanitize(s string) string {
	s = cIdent(s)
	// A C keyword or a name the C headers take (bool, true, false) is
	// kept apart with a trailing underscore, in both backends alike.
	// Every use is behind a prefix (p_, dxe_, dxf_, dxg_) or before a
	// number, so this only keeps old spellings as they were.
	if cKeywords[s] {
		s += "_"
	}
	return s
}

var cKeywords = map[string]bool{
	"auto": true, "break": true, "case": true, "char": true, "const": true, "continue": true,
	"default": true, "do": true, "double": true, "else": true, "enum": true, "extern": true,
	"float": true, "for": true, "goto": true, "if": true, "inline": true, "int": true,
	"long": true, "register": true, "restrict": true, "return": true, "short": true,
	"signed": true, "sizeof": true, "static": true, "struct": true, "switch": true,
	"typedef": true, "union": true, "unsigned": true, "void": true, "volatile": true,
	"while": true, "bool": true, "true": true, "false": true, "errno": true, "NULL": true,
	// From when a field was written as it was named: the standard
	// streams are macros on musl, macOS and the BSDs. Fields are m_
	// names now; these stay so that the functions os.stdin, os.stdout
	// and os.stderr keep the C names they had.
	"stdin": true, "stdout": true, "stderr": true,
}

func (g *Gen) pkgPrefix(p *types.Package) string {
	if p == nil || p.IsMain || p.Path == "prelude" {
		return ""
	}
	return sanitize(p.Path) + "_"
}

// mangle gives a readable, identifier-safe spelling of a type.
func (g *Gen) mangle(t types.Type) string {
	switch x := t.(type) {
	case *cellT:
		return "cell_" + g.mangle(x.elem)
	case *types.Basic:
		return x.Name
	case *types.Named:
		s := g.pkgPrefix(x.Obj.Pkg) + x.Obj.Name()
		for _, a := range x.Args {
			if _, ok := a.(*types.UnitArg); ok {
				// Erased: Vec3[m] is spelled as a Vec3 without units.
				continue
			}
			s += "_" + g.mangle(a)
		}
		return s
	case *types.Tuple:
		if len(x.Elems) == 0 {
			return "unit"
		}
		s := "tup"
		for _, e := range x.Elems {
			s += "_" + g.mangle(e)
		}
		return s
	case *types.Slice:
		return "slice_" + g.mangle(x.Elem)
	case *types.Array:
		return fmt.Sprintf("arr%d_%s", x.Len, g.mangle(x.Elem))
	case *types.Ref:
		if x.Mut {
			return "refmut_" + g.mangle(x.Elem)
		}
		return "ref_" + g.mangle(x.Elem)
	case *types.Chan:
		return "chan_" + g.mangle(x.Elem)
	case *types.Ptr:
		return "ptr_" + g.mangle(x.Elem)
	case *types.Signature:
		s := "fn"
		for _, p := range x.Params {
			s += "_" + g.mangle(p.Type)
		}
		if x.Result != nil {
			s += "_to_" + g.mangle(x.Result)
		}
		return s
	case *types.ConstValue:
		return x.String()
	case *types.TypeParam:
		return "T" + x.Name
	}
	return "unknown"
}

func (g *Gen) uniqueName(base string) string {
	name := base
	for i := 2; g.usedNames[name]; i++ {
		name = fmt.Sprintf("%s_%d", base, i)
	}
	g.usedNames[name] = true
	return name
}

// ---------------------------------------------------------------------------
// Types

// subst applies the current function's type bindings.
func (g *Gen) subst(t types.Type) types.Type {
	if g.fn == nil || len(g.fn.inst.binds) == 0 {
		return t
	}
	return types.Subst(t, g.fn.inst.binds)
}

// typeOf returns the (substituted) type of an expression.
func (g *Gen) typeOf(e ast.Expr) types.Type {
	t, ok := g.info.Types[e]
	if !ok {
		g.errorf("internal: no type recorded for expression at %s", e.Pos())
		return types.Typ[types.Invalid]
	}
	t = g.subst(t)
	if b, ok := t.(*types.Basic); ok && b.IsUntyped() {
		return types.Default(b)
	}
	return t
}

func isTrivial(t types.Type) bool { return types.IsTrivial(t) }

func isUnit(t types.Type) bool {
	tt, ok := t.(*types.Tuple)
	return ok && len(tt.Elems) == 0
}

// cType returns the C spelling of t, emitting its definition if needed.
func (g *Gen) cType(t types.Type) string {
	switch x := t.(type) {
	case *cellT:
		// A boxed field: a pointer to its counted cell (boxed.go).
		return g.cellName(x.elem) + " *"
	case *types.Basic:
		switch x.Kind {
		case types.String, types.Bytes:
			return "dx_string"
		case types.Never:
			return "void"
		case types.Invalid:
			return "void"
		}
		if x.IsUntyped() {
			return g.cType(types.Default(x))
		}
		if g.debug && len(x.Unit) > 0 && !x.Unit.HasParam() {
			return g.unitTypedef(x)
		}
		return "dx_" + x.Name
	case *types.Tuple:
		if len(x.Elems) == 0 {
			return "dx_unit_"
		}
	case *types.Chan:
		g.ensureChanHelpers(x)
		return "dx_chan *"
	case *types.Ref:
		return g.boxName(x.Elem) + " *"
	case *types.Ptr:
		if n, ok := x.Elem.(*types.Named); ok && n.Obj.Name() == "c_void" && n.Obj.Pkg != nil && n.Obj.Pkg.Path == "ffi" {
			return "void *"
		}
		return g.cTypeRef(x.Elem) + " *"
	case *types.TypeParam:
		g.errorf("internal: unsubstituted type parameter %s", x.Name)
		return "void"
	case *types.Signature:
		if x.Extern != "" {
			return g.ensureType(t) + "_fp"
		}
		return g.ensureType(t)
	}
	return g.ensureType(t)
}

// renamed returns what a named type declared with `type T = U` is
// declared over when U is not a basic type: a tuple, an array, a
// function type or another named type. It is nil for a struct, an
// enum, an interface, a builtin type and a named basic type, which
// have layouts of their own.
func renamed(n *types.Named) types.Type {
	switch u := n.Underlying().(type) {
	case nil, *types.Struct, *types.Enum, *types.Interface, *types.Opaque, *types.Basic:
		return nil
	default:
		return u
	}
}

func (g *Gen) typeKey(t types.Type) string {
	if c, ok := t.(*cellT); ok {
		return "cell(" + types.KeyString(c.elem) + ")"
	}
	return types.KeyString(t)
}

// ensureType emits a definition for a composite type and returns its name.
func (g *Gen) ensureType(t types.Type) string {
	// An array of secrets is the C type of the array of what they wrap,
	// so that a public array converts to it (docs/secrets.md).
	if a, ok := t.(*types.Array); ok {
		if e := types.SecretElem(a.Elem); e != nil {
			t = &types.Array{Len: a.Len, LenParam: a.LenParam, Elem: e}
		}
	}
	// So is a vector of secret lanes, Simd[Secret[u32], 4], the C type
	// of the Simd[u32, 4] it holds the bits of.
	t = types.PublicLanes(t)
	key := g.typeKey(t)
	if name, ok := g.typeNames[key]; ok {
		if !g.typeDone[key] && !g.typeActive[key] {
			g.defineType(t, key, name)
		}
		return name
	}
	name := g.uniqueName("dxt_" + g.mangle(t))
	g.typeNames[key] = name
	g.debugNote(name, t)
	// An Option over a handle is the nullable handle (option.go).
	if pt, ok := g.optNiche(t); ok {
		g.typeDone[key] = true
		fmt.Fprintf(&g.pre, "typedef %s %s;\n", g.cType(pt), name)
		return name
	}
	// A distinct named type over a basic type is a typedef, so that the
	// C types of the ffi package have exactly C's representation.
	if n, ok := t.(*types.Named); ok {
		if b, ok := n.Underlying().(*types.Basic); ok {
			g.typeDone[key] = true
			fmt.Fprintf(&g.pre, "typedef %s %s;\n", g.cType(b), name)
			return name
		}
		if u := renamed(n); u != nil {
			// A named type over a tuple, an array or another type has
			// that type's layout, so converting between them is free.
			g.typeDone[key] = true
			under := g.cType(u)
			// A C function pointer's typedef is among the definitions,
			// written by the cType just above, and so after g.pre: the
			// name over it goes after it.
			if s, ok := u.(*types.Signature); ok && s.Extern != "" {
				fmt.Fprintf(&g.typeDefs, "typedef %s %s;\n", under, name)
				return name
			}
			fmt.Fprintf(&g.pre, "typedef %s %s;\n", under, name)
			return name
		}
	}
	fmt.Fprintf(&g.pre, "typedef struct %s %s;\n", name, name)
	g.defineType(t, key, name)
	return name
}

// flushPending writes queued definitions once no type is being defined.
func (g *Gen) flushPending() {
	for g.typeDepth == 0 && len(g.pending) > 0 {
		f := g.pending[0]
		g.pending = g.pending[1:]
		f()
	}
}

// cTypeRef returns the C name of t for a pointer-only use: the forward
// declaration is enough now and the definition is queued.
func (g *Gen) cTypeRef(t types.Type) string {
	n, ok := t.(*types.Named)
	if !ok {
		return g.cType(t)
	}
	if _, isBasic := n.Underlying().(*types.Basic); isBasic {
		return g.cType(t)
	}
	if u := renamed(n); u != nil {
		return g.cTypeRef(u)
	}
	if _, ok := g.optNiche(t); ok {
		return g.cType(t)
	}
	key := g.typeKey(t)
	if name, ok := g.typeNames[key]; ok {
		return name
	}
	name := g.uniqueName("dxt_" + g.mangle(t))
	g.typeNames[key] = name
	g.debugNote(name, t)
	fmt.Fprintf(&g.pre, "typedef struct %s %s;\n", name, name)
	g.pending = append(g.pending, func() {
		if !g.typeDone[key] && !g.typeActive[key] {
			g.defineType(t, key, name)
		}
	})
	g.flushPending()
	return name
}

func (g *Gen) defineType(t types.Type, key, name string) {
	g.typeActive[key] = true
	g.typeDepth++
	defer func() {
		g.typeActive[key] = false
		g.typeDone[key] = true
		g.typeDepth--
		g.flushPending()
	}()
	var sb strings.Builder
	switch x := t.(type) {
	case *types.Tuple:
		fmt.Fprintf(&sb, "struct %s {\n", name)
		for i, e := range x.Elems {
			fmt.Fprintf(&sb, "\t%s _%d;\n", g.cType(e), i)
		}
		sb.WriteString("};\n")
	case *types.Signature:
		if x.Extern != "" {
			// A C function pointer. The typedef replaces the forward
			// struct declaration the name already received.
			fmt.Fprintf(&sb, "typedef %s (*%s_fp)(", g.resultCABIType(x), name)
			for i, p := range x.Params {
				if i > 0 {
					sb.WriteString(", ")
				}
				sb.WriteString(g.cABIType(p.Type))
			}
			if len(x.Params) == 0 {
				sb.WriteString("void")
			}
			if x.Variadic {
				sb.WriteString(", ...")
			}
			sb.WriteString(");\n")
			if x.Variadic {
				// Each call site of a variadic function gets its own
				// wrapper, since the arguments differ (genVariadicCall).
				break
			}
			// Calls through the pointer run on the thread's system stack
			// (SPEC §6.1): the arguments travel in a struct to a thunk the
			// runtime runs there. Callback trampolines reuse the struct.
			var fields, params, args []string
			for i, p := range x.Params {
				ct := g.cType(p.Type)
				fields = append(fields, fmt.Sprintf(" %s a%d;", ct, i))
				params = append(params, fmt.Sprintf(", %s a%d", ct, i))
				args = append(args, toCABI(p.Type, fmt.Sprintf("a->a%d", i)))
			}
			rt := g.resultCType(x)
			assign, ret := "", ""
			call := fmt.Sprintf("a->fp(%s)", strings.Join(args, ", "))
			if x.Result != nil {
				fields = append(fields, fmt.Sprintf(" %s r;", rt))
				assign, ret = "a->r = ", " return a.r;"
				call = fromCABI(x.Result, call)
			}
			fmt.Fprintf(&sb, "struct %s_args { %s_fp fp;%s };\n", name, name, strings.Join(fields, ""))
			sb.WriteString(g.thunkC(name, name+"_args", assign+call, x.Result, true))
			var inits []string
			named := map[string]types.Type{}
			carried := []types.Type{x.Result}
			for i, p := range x.Params {
				inits = append(inits, fmt.Sprintf(", a%d", i))
				named[fmt.Sprintf("a%d", i)] = p.Type
				carried = append(carried, p.Type)
			}
			// What carried a secret into C is wiped once the call has
			// returned, the result read out first (#1793).
			if wipe := g.boundaryWipes("a", named, carried); wipe != "" {
				if x.Result != nil {
					ret = fmt.Sprintf(" %s r_ = a.r;%s return r_;", rt, wipe)
				} else {
					ret = wipe
				}
			}
			fmt.Fprintf(&sb, "static inline %s %s_call(%s_fp fp%s) { struct %s_args a = { fp%s }; dx_foreign_call(%s_thunk, &a);%s }\n",
				rt, name, name, strings.Join(params, ""), name, strings.Join(inits, ""), name, ret)
			if x.Result != nil && types.StoresSecret(g.subst(x.Result)) {
				// A result that holds a secret is written where the
				// caller says, *out, before the carrier is wiped: no copy
				// of it is left in the caller's frame, as the r_ of
				// NAME_call is once inlined (#1811).
				wipe := g.boundaryWipes("a", named, carried)
				fmt.Fprintf(&sb, "static inline void %s_call_to(%s *out, %s_fp fp%s) { struct %s_args a = { fp%s }; dx_foreign_call(%s_thunk, &a); *out = a.r;%s }\n",
					name, rt, name, strings.Join(params, ""), name, strings.Join(inits, ""), name, wipe)
			}
			break
		}
		// A closure: an environment, the code, and the environment's
		// descriptor, how to free it (NULL for one that borrows from the
		// caller's frame, or captures nothing; dx_fn_desc, #1995).
		fmt.Fprintf(&sb, "struct %s { void *env; %s (*fn)(void *", name, g.resultCType(x))
		for _, p := range x.Params {
			fmt.Fprintf(&sb, ", %s", g.paramCType(p))
		}
		sb.WriteString("); const dx_fn_desc *desc; };\n")
	case *types.Slice:
		fmt.Fprintf(&sb, "struct %s { %s *ptr; dx_size len; };\n", name, g.cType(x.Elem))
	case *types.Array:
		fmt.Fprintf(&sb, "struct %s { %s a[%d]; };\n", name, g.cType(x.Elem), x.Len)
	case *types.Named:
		switch u := x.Underlying().(type) {
		case *types.Struct:
			fmt.Fprintf(&sb, "struct %s {\n", name)
			if len(u.Fields) == 0 {
				sb.WriteString("\tchar _;\n")
			}
			for _, f := range u.Fields {
				fmt.Fprintf(&sb, "\t%s %s;\n", g.cType(g.fieldT(x, f.Type)), fieldC(f.Name))
			}
			sb.WriteString("}" + structAttrC(x) + ";\n")
		case *types.Enum:
			if g.fillEnum(&sb, x, u, name) {
				break
			}
			fmt.Fprintf(&sb, "struct %s {\n\tuint32_t tag;\n", name)
			hasPayload := false
			for _, v := range u.Variants {
				if len(v.Fields) > 0 {
					hasPayload = true
				}
			}
			if hasPayload {
				sb.WriteString("\tunion {\n")
				for _, v := range u.Variants {
					if len(v.Fields) == 0 {
						continue
					}
					fmt.Fprintf(&sb, "\t\tstruct {")
					for i, f := range v.Fields {
						fmt.Fprintf(&sb, " %s %s;", g.cType(g.fieldT(x, f.Type)), fieldName(f, i))
					}
					fmt.Fprintf(&sb, " } %s;\n", variantC(v.Name))
				}
				sb.WriteString("\t} u;\n")
			}
			sb.WriteString("};\n")
		case *types.Interface:
			// A boxed value with a method table.
			// tid first: the type the box holds, which x as? T compares
			// (typeID); then, in a program with an x as? J, the finder
			// (finderFn); then drop, the methods, clone and share.
			fmt.Fprintf(&sb, "struct %s_vt {\n\tuint64_t tid;\n", name)
			if g.hasFinders() {
				sb.WriteString("\tconst void *(*find)(uint64_t, uint64_t);\n")
			}
			sb.WriteString("\tvoid (*drop)(dx_hdr *);\n")
			for _, m := range u.Methods {
				fmt.Fprintf(&sb, "\t%s (*%s)(dx_hdr *", g.resultCType(m.Sig), fieldC(m.Name))
				for _, p := range m.Sig.Params {
					fmt.Fprintf(&sb, ", %s", g.paramCType(p))
				}
				sb.WriteString(");\n")
			}
			// Last, so that a table written by hand with the methods
			// alone has none: the box of a copy of a lent value.
			sb.WriteString("\tdx_hdr *(*clone)(dx_hdr *);\n")
			// share marks what the boxed value holds as shared, when its
			// box crosses to another task; NULL when it holds nothing
			// counted, as in a table without it.
			sb.WriteString("\tvoid (*share)(dx_hdr *);\n")
			if g.cyclingIface(x) {
				// An interface some cycle candidate is boxed into: the box
				// of such a value is a candidate, which trace visits and
				// release lets go of through the collector; both NULL in
				// the table of a value that is not one (#2010).
				sb.WriteString("\tvoid (*trace)(dx_hdr *, void (*)(dx_hdr *, void *), void *);\n")
				sb.WriteString("\tvoid (*release)(dx_hdr *);\n")
			}
			sb.WriteString("};\n")
			fmt.Fprintf(&sb, "struct %s { dx_hdr *box; const struct %s_vt *vt; };\n", name, name)
		case *types.Opaque:
			sb.WriteString(g.opaqueDef(x, name))
		default:
			g.errorf("internal: cannot lay out %s", t)
		}
	default:
		g.errorf("internal: cannot lay out %s", t)
	}
	g.typeDefs.WriteString(sb.String())
}

func fieldName(f *types.Field, i int) string {
	if f.Name == "" {
		return fmt.Sprintf("_%d", i)
	}
	return fieldC(f.Name)
}

// opaqueDef lays out a @builtin type.
func (g *Gen) opaqueDef(n *types.Named, name string) string {
	switch n.Obj.Name() {
	case "List":
		return fmt.Sprintf("struct %s { %s *items; dx_size len; dx_size cap; };\n", name, g.cTypeRef(n.Args[0]))
	case "Map":
		// Open addressing with linear probing; cap is a power of two. The
		// entry holds the key and value by value, so it is defined later;
		// the occupancy flags live in a byte array beside the entries, so
		// an entry carries no padded flag of its own.
		ent := name + "_ent"
		k, v := n.Args[0], n.Args[1]
		g.pending = append(g.pending, func() {
			fmt.Fprintf(&g.typeDefs, "struct %s { %s key; %s val; };\n", ent, g.cType(k), g.cType(v))
		})
		return fmt.Sprintf("typedef struct %s %s;\nstruct %s { %s *ents; uint8_t *used; dx_size len; dx_size cap; };\n", ent, ent, name, ent)
	case "Mutex":
		// A handle to a counted cell holding the lock and the value.
		cell := name + "_cell"
		t := n.Args[0]
		g.pending = append(g.pending, func() {
			fmt.Fprintf(&g.typeDefs, "struct %s { dx_hdr hdr; dx_mutex mu; %s val; };\n", cell, g.cType(t))
		})
		return fmt.Sprintf("typedef struct %s %s;\nstruct %s { %s *p; };\n", cell, cell, name, cell)
	case "Frozen":
		// A handle to a counted cell holding the value, which nothing
		// changes once frozen() made it (#608 step 12, part 6).
		cell := name + "_cell"
		t := n.Args[0]
		g.pending = append(g.pending, func() {
			fmt.Fprintf(&g.typeDefs, "struct %s { dx_hdr hdr; %s val; };\n", cell, g.cType(t))
		})
		return fmt.Sprintf("typedef struct %s %s;\nstruct %s { %s *p; };\n", cell, cell, name, cell)
	case "AtomicInt":
		return fmt.Sprintf("struct %s { dx_atomic *p; };\n", name)
	case "WaitGroup":
		return fmt.Sprintf("struct %s { dx_wg *p; };\n", name)
	case "Node":
		// A task scope's node in the runtime, or NULL outside a scope.
		return fmt.Sprintf("struct %s { dx_scope *p; };\n", name)
	case "File", "Listener", "Conn", "Udp":
		// The descriptor, and the stop channel its blocking calls watch
		// (set_stop), NULL for none.
		return fmt.Sprintf("struct %s { int fd; dx_chan *stop; };\n", name)
	case "Child":
		return fmt.Sprintf("struct %s { int pid; int in_fd; int out_fd; int err_fd; };\n", name)
	case "Fields":
		return fmt.Sprintf("struct %s { dx_string s; dx_size pos; };\n", name)
	case "cstring":
		return fmt.Sprintf("struct %s { char *p; };\n", name)
	case "c_void":
		return fmt.Sprintf("struct %s { char _; };\n", name)
	case "Simd", "Mask":
		return g.simdDef(n, name)
	}
	g.unsupported("the builtin type " + n.Obj.Name())
	return fmt.Sprintf("struct %s { char _; };\n", name)
}

// boxName returns the name of the counted box type holding a T.
func (g *Gen) boxName(elem types.Type) string {
	key := "box:" + g.typeKey(elem)
	if name, ok := g.typeNames[key]; ok {
		return name
	}
	name := g.uniqueName("dxt_box_" + g.mangle(elem))
	g.typeNames[key] = name
	fmt.Fprintf(&g.pre, "typedef struct %s %s;\n", name, name)
	// The box holds its value by value, so its definition waits until no
	// type is mid-definition; handles only need the forward declaration.
	g.pending = append(g.pending, func() {
		if g.canCycle(elem) {
			// A cycle candidate: the descriptor follows the header (dx_cbox).
			fmt.Fprintf(&g.typeDefs, "struct %s { dx_hdr hdr; const dx_box_desc *desc; %s val; };\n", name, g.cType(elem))
		} else {
			fmt.Fprintf(&g.typeDefs, "struct %s { dx_hdr hdr; %s val; };\n", name, g.cType(elem))
		}
	})
	g.flushPending()
	return name
}

// boxDesc returns the descriptor of a candidate box type, emitting the
// drop, shallow drop, and trace functions it points at.
func (g *Gen) boxDesc(elem types.Type) string {
	key := "desc:" + g.typeKey(elem)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxd_" + g.mangle(elem))
	g.helpers[key] = name
	box := g.boxName(elem)
	fmt.Fprintf(&g.protos, "static const dx_box_desc %s;\n", name)
	var sb strings.Builder
	fmt.Fprintf(&sb, "static void %s_drop(dx_hdr *h) { %s *b = (%s *)h; %s }\n", name, box, box, g.dropStmt(elem, "b->val"))
	fmt.Fprintf(&sb, "static void %s_shallow(dx_hdr *h) { %s *b = (%s *)h; %s }\n", name, box, box, g.shallowDropStmt(elem, "b->val"))
	fmt.Fprintf(&sb, "static void %s_trace(dx_hdr *h, void (*visit)(dx_hdr *, void *), void *ctx) { %s *b = (%s *)h; %s(&b->val, visit, ctx); }\n", name, box, box, g.traceFn(elem))
	// The three phases of a collected cycle (SPEC §2.4, deox_core.c):
	// the value's own drop on the value where it is, its fields left
	// for after every member's drop has run; the fields, without the
	// drop, but candidate children; and all the fields, without the
	// drop, for a value a collection kept after its drop ran.
	user, consumes := "NULL", "false"
	if n, ok := elem.(*types.Named); ok && n.Method("drop") != nil {
		if g.dropConsumes(n) {
			consumes = "true"
		} else {
			inst := g.inPlaceDrop(n)
			fmt.Fprintf(&sb, "static void %s_user(dx_hdr *h) { %s *b = (%s *)h; %s(&b->val); }\n", name, box, box, inst.name)
			user = name + "_user"
		}
	}
	// The collector's last phases for a member: once its fields are let
	// go, a value that holds secrets is zeroed where it lies, as the
	// drop helper zeroes one after its drop (dropBody's Named case).
	// _fshallow is phase 3 of a collected cycle's members (deox_core.c),
	// _fields the release of a member a destructor kept.
	fieldsWipe := ""
	if types.StoresSecret(elem) {
		fieldsWipe = " dx_rt_wipe(&b->val, sizeof b->val);"
	}
	fmt.Fprintf(&sb, "static void %s_fshallow(dx_hdr *h) { %s *b = (%s *)h; %s%s }\n", name, box, box, g.shallowFieldsStmt(elem, "b->val"), fieldsWipe)
	fmt.Fprintf(&sb, "static void %s_fields(dx_hdr *h) { %s *b = (%s *)h; %s%s }\n", name, box, box, g.structuralDropStmt(elem, "b->val"), fieldsWipe)
	fmt.Fprintf(&sb, "static const dx_box_desc %s = { %s_drop, %s_shallow, %s_trace, %s, %s_fshallow, %s_fields, %s };\n\n", name, name, name, name, user, name, name, consumes)
	g.funcs.WriteString(sb.String())
	g.descFields[name] = fmt.Sprintf("%s_drop, %s_shallow, %s_trace, %s, %s_fshallow, %s_fields, %s", name, name, name, user, name, name, consumes)
	return name
}

// ifaceDesc is the descriptor of an interface value's candidate box of
// elem: boxDesc's functions, marked uncounted, for dx_box_raw made the
// box and runtime.live_boxes counts the handles' boxes only, so its end
// must not count it out (#2010).
func (g *Gen) ifaceDesc(elem types.Type) string {
	key := "idesc:" + g.typeKey(elem)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	d := g.boxDesc(elem)
	name := d + "_iface"
	g.helpers[key] = name
	fmt.Fprintf(&g.protos, "static const dx_box_desc %s;\n", name)
	fmt.Fprintf(&g.funcs, "static const dx_box_desc %s = { %s, true };\n\n", name, g.descFields[d])
	return name
}

// dropConsumes reports whether n's drop method takes its receiver
// whole (let T{...} = x, or x given to an own parameter): it cannot run
// with the fields left in place, and the collector runs it fused.
func (g *Gen) dropConsumes(n *types.Named) bool {
	f := n.Method("drop")
	if f == nil || f.Decl == nil || f.Decl.Receiver == nil {
		return true
	}
	v := g.info.Defs[f.Decl.Receiver]
	return v == nil || g.info.MovedParams[v]
}

// inPlaceDrop is n's drop method compiled to run on the value where it
// is, its receiver a pointer to it, mut, so that nothing of it is
// dropped at the end: the collector's first phase, which runs every
// member's drop before any member's fields are released.
func (g *Gen) inPlaceDrop(n *types.Named) *fnInst {
	base := g.methodInstance(n, "drop", n.Method("drop"), nil)
	key := "inplace:" + base.name
	if name, ok := g.helpers[key]; ok {
		return g.inPlace[name]
	}
	inst := &fnInst{fn: base.fn, binds: base.binds, name: g.uniqueName(base.name + "_inplace")}
	sig := *base.sig
	recv := *sig.Recv
	recv.Mode = ast.Mut
	sig.Recv = &recv
	inst.sig = &sig
	g.helpers[key] = inst.name
	if g.inPlace == nil {
		g.inPlace = map[string]*fnInst{}
	}
	g.inPlace[inst.name] = inst
	g.fnQueue = append(g.fnQueue, inst)
	g.protos.WriteString(g.signatureC(inst) + ";\n")
	return inst
}

// shallowFieldsStmt releases what a value owns but its candidate
// children and without its own drop method: the collector's third
// phase, after the drop has run in the first.
func (g *Gen) shallowFieldsStmt(t types.Type, lvalue string) string {
	n, ok := t.(*types.Named)
	if !ok || n.Method("drop") == nil {
		return g.shallowDropStmt(t, lvalue)
	}
	key := "sfields:" + g.typeKey(t)
	name, ok := g.helpers[key]
	if !ok {
		name = g.uniqueName("dxh_fieldsshallow_" + g.mangle(t))
		g.helpers[key] = name
		ct := g.cType(t)
		fmt.Fprintf(&g.protos, "static void %s(%s *v);\n", name, ct)
		var sb strings.Builder
		fmt.Fprintf(&sb, "static void %s(%s *v) {\n", name, ct)
		g.shallow, g.structuralTop = true, true
		g.dropBody(&sb, t, "(*v)")
		g.shallow, g.structuralTop = false, false
		sb.WriteString("}\n\n")
		g.funcs.WriteString(sb.String())
	}
	return fmt.Sprintf("%s(&%s);", name, lvalue)
}

// traceFn returns a function visiting every candidate box directly
// reachable from a value of type t.
func (g *Gen) traceFn(t types.Type) string {
	key := "trace:" + g.typeKey(t)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxh_trace_" + g.mangle(t))
	g.helpers[key] = name
	ct := g.cType(t)
	fmt.Fprintf(&g.protos, "static void %s(%s *v, void (*visit)(dx_hdr *, void *), void *ctx);\n", name, ct)
	var sb strings.Builder
	fmt.Fprintf(&sb, "static void %s(%s *v, void (*visit)(dx_hdr *, void *), void *ctx) {\n\t(void)visit; (void)ctx;\n", name, ct)
	g.traceBody(&sb, t, "(*v)")
	sb.WriteString("}\n\n")
	g.funcs.WriteString(sb.String())
	return name
}

func (g *Gen) traceBody(sb *strings.Builder, t types.Type, path string) {
	switch x := t.(type) {
	case *cellT:
		// The cell itself, a node of the graph with a count of its own,
		// when there is one (a zero value has none) and it is not the
		// immortal None: its descriptor traces what it holds (#2036).
		// Traced through, a cell a copy shares between a member of a
		// garbage cycle and a live value counted the edge to what it
		// holds as the member's alone.
		if g.cellCounted(x.elem) {
			g.boxDesc(x.elem)
			fmt.Fprintf(sb, "\tif (%s != NULL && !((%s)->hdr.flags & DX_IMMORTAL)) visit(&(%s)->hdr, ctx);\n", path, path, path)
		}
	case *types.Ref:
		if g.canCycle(x.Elem) {
			fmt.Fprintf(sb, "\tvisit(&%s->hdr, ctx);\n", path)
		}
	case *types.Signature:
		if g.fnCycles(x) {
			// The closure's environment, through its descriptor, when
			// its captures can hold a member (#1995).
			fmt.Fprintf(sb, "\tif (%s.desc && %s.desc->trace) %s.desc->trace(%s.env, visit, ctx);\n", path, path, path, path)
		}
	case *types.Tuple:
		for i, e := range x.Elems {
			g.traceBody(sb, e, fmt.Sprintf("%s._%d", path, i))
		}
	case *types.Array:
		if g.canCycle(x.Elem) {
			fmt.Fprintf(sb, "\tfor (dx_size i = 0; i < %d; i++) %s(&%s.a[i], visit, ctx);\n", x.Len, g.traceFn(x.Elem), path)
		}
	case *types.Named:
		if pt, ok := g.optNiche(x); ok {
			if g.canCycle(pt) {
				fmt.Fprintf(sb, "\tif %s %s(&%s, visit, ctx);\n", g.optIsSome(x, path), g.traceFn(pt), path)
			}
			return
		}
		switch u := x.Underlying().(type) {
		default:
			// A named type over a tuple, an array or another type is
			// that type under another name.
			g.traceBody(sb, u, path)
		case *types.Struct:
			for _, f := range u.Fields {
				g.traceBody(sb, g.fieldT(x, f.Type), path+"."+fieldC(f.Name))
			}
		case *types.Enum:
			sb.WriteString("\tswitch (" + path + ".tag) {\n")
			for _, v := range u.Variants {
				if len(v.Fields) == 0 {
					continue
				}
				fmt.Fprintf(sb, "\tcase %d:\n", v.Index)
				for i, f := range v.Fields {
					g.traceBody(sb, g.fieldT(x, f.Type), fmt.Sprintf("%s.u.%s.%s", path, variantC(v.Name), fieldName(f, i)))
				}
				sb.WriteString("\t\tbreak;\n")
			}
			sb.WriteString("\tdefault: break;\n\t}\n")
		case *types.Interface:
			if g.cyclingIface(x) {
				// The box, when the value's is a candidate (#2010).
				fmt.Fprintf(sb, "\tif (%s.vt->trace) %s.vt->trace(%s.box, visit, ctx);\n", path, path, path)
			}

		case *types.Opaque:
			switch x.Obj.Name() {
			case "List":
				if g.canCycle(x.Args[0]) {
					fmt.Fprintf(sb, "\tfor (dx_size i = 0; i < %s.len; i++) %s(&%s.items[i], visit, ctx);\n", path, g.traceFn(x.Args[0]), path)
				}
			case "Map":
				if g.canCycle(x.Args[0]) || g.canCycle(x.Args[1]) {
					fmt.Fprintf(sb, "\tfor (dx_size i = 0; i < %s.cap; i++) { if (%s.used[i]) { %s(&%s.ents[i].key, visit, ctx); %s(&%s.ents[i].val, visit, ctx); } }\n",
						path, path, g.traceFn(x.Args[0]), path, g.traceFn(x.Args[1]), path)
				}
			}
		}
	}
}

// shallowDropStmt drops everything a value owns except its candidate
// children, for the collector's white pass.
func (g *Gen) shallowDropStmt(t types.Type, lvalue string) string {
	if isTrivial(t) {
		return ""
	}
	if !g.canCycle(t) {
		return g.dropStmt(t, lvalue)
	}
	key := "shallow:" + g.typeKey(t)
	name, ok := g.helpers[key]
	if !ok {
		name = g.uniqueName("dxh_dropshallow_" + g.mangle(t))
		g.helpers[key] = name
		ct := g.cType(t)
		fmt.Fprintf(&g.protos, "static void %s(%s *v);\n", name, ct)
		var sb strings.Builder
		fmt.Fprintf(&sb, "static void %s(%s *v) {\n", name, ct)
		g.shallow = true
		g.dropBody(&sb, t, "(*v)")
		g.shallow = false
		sb.WriteString("}\n\n")
		g.funcs.WriteString(sb.String())
	}
	return fmt.Sprintf("%s(&%s);", name, lvalue)
}

func (g *Gen) resultCType(sig *types.Signature) string {
	if sig.Result == nil {
		return "void"
	}
	return g.cType(sig.Result)
}

func (g *Gen) paramCType(p *types.Param) string {
	if p.Mode == ast.Mut {
		return g.cType(p.Type) + " *"
	}
	return g.cType(p.Type)
}

// ---------------------------------------------------------------------------
// Drop, copy, share helpers

// dropFn returns the name of the drop function for t, or "" when t is
// trivial.
func (g *Gen) dropFn(t types.Type) string {
	if isTrivial(t) {
		return ""
	}
	key := "drop:" + g.typeKey(t)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxh_drop_" + g.mangle(t))
	g.helpers[key] = name
	ct := g.cType(t)
	fmt.Fprintf(&g.protos, "static void %s(%s *v);\n", name, ct)
	var sb strings.Builder
	fmt.Fprintf(&sb, "static void %s(%s *v) {\n", name, ct)
	g.dropBody(&sb, t, "(*v)")
	sb.WriteString("}\n\n")
	g.funcs.WriteString(sb.String())
	return name
}

// dropJob returns, made once per key, a helper that does what the last
// handle of a heap object does, for DX_DROP_JOB (deox_core.h, #1377):
// called at once where the stack has room, run without recursing or put
// on the list of drops that wait where it is low, so that a chain of such objects a million long never recurses past
// the stack. body writes its statements over obj, a and b.
func (g *Gen) dropJob(key, base string, body func(sb *strings.Builder)) string {
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName(base)
	g.helpers[key] = name
	fmt.Fprintf(&g.protos, "static void %s(void *obj, uintptr_t a, uintptr_t b);\n", name)
	var sb strings.Builder
	fmt.Fprintf(&sb, "static void %s(void *obj, uintptr_t a, uintptr_t b) {\n\t(void)a; (void)b;\n", name)
	body(&sb)
	sb.WriteString("}\n\n")
	g.funcs.WriteString(sb.String())
	return name
}

// dropMayNest reports whether the drop of a value of t can reach,
// through what it owns, a value of t again, or something whose type it
// cannot see (an interface value, a closure, a channel's buffer): only
// then can drops nest without a bound, as a chain or a tree a million
// deep does. Otherwise their nesting is bounded by how deep t's
// declaration nests, and the drop of a box, a List or a Map of t calls
// its helper at once, with no stack test (DX_DROP_JOB, #1377): most of
// a page's drops are of plain structs and strings.
func (g *Gen) dropMayNest(t types.Type) bool {
	if g.mayNest == nil {
		g.mayNest = map[string]bool{}
	}
	visiting := map[string]bool{}
	var walk func(t types.Type) bool
	walk = func(t types.Type) bool {
		if isTrivial(t) {
			return false
		}
		key := g.typeKey(t)
		if v, ok := g.mayNest[key]; ok {
			return v
		}
		if visiting[key] {
			return true
		}
		visiting[key] = true
		r := false
		switch x := t.(type) {
		case *cellT:
			r = walk(x.elem)
		case *types.Basic, *types.Slice:
		case *types.Tuple:
			for _, e := range x.Elems {
				r = r || walk(e)
			}
		case *types.Array:
			r = walk(x.Elem)
		case *types.Ref:
			r = walk(x.Elem)
		case *types.Named:
			switch u := x.Underlying().(type) {
			default:
				r = walk(u)
			case *types.Struct:
				for _, f := range u.Fields {
					r = r || walk(g.fieldT(x, f.Type))
				}
			case *types.Enum:
				for _, v := range u.Variants {
					for _, f := range v.Fields {
						r = r || walk(g.fieldT(x, f.Type))
					}
				}
			case *types.Interface:
				r = true
			case *types.Opaque:
				switch x.Obj.Name() {
				case "List", "Mutex", "Frozen":
					r = walk(x.Args[0])
				case "Map":
					r = walk(x.Args[0]) || walk(x.Args[1])
				default:
					// A handle the runtime owns (a file, a task's
					// node) holds nothing the program declared; one
					// over a type argument may hold anything of it.
					r = len(x.Args) > 0
				}
			}
		default:
			// A closure, a channel, anything not looked into.
			r = true
		}
		delete(visiting, key)
		g.mayNest[key] = r
		return r
	}
	return walk(t)
}

// dropCall is DX_DROP_JOB where elem's drops may nest without a bound
// (dropMayNest), and a plain call of the helper elsewhere.
func (g *Gen) dropCall(nests bool, job, obj, a, b string) string {
	if nests {
		return fmt.Sprintf("DX_DROP_JOB(%s, %s, %s, %s);", job, obj, a, b)
	}
	return fmt.Sprintf("%s(%s, (uintptr_t)(%s), (uintptr_t)(%s));", job, obj, a, b)
}

// dropBody writes statements dropping the value at the C lvalue path.
// wipeCellVal is the wipe of the value in a Mutex's or a Frozen's cell
// (task.cell's is a Mutex's) before the cell is freed, when the value
// holds a secret: a drop wipes a value that has one (dropBody), but a
// trivial one, a struct with a @secret field or an array of secrets,
// has none, and its bytes went back to the allocator as they were
// (#1618), where a box's are wiped before it is freed.
func (g *Gen) wipeCellVal(t types.Type, path string) string {
	if !types.StoresSecret(t) {
		return ""
	}
	return fmt.Sprintf(" dx_rt_wipe(&%s.p->val, sizeof %s.p->val);", path, path)
}

func (g *Gen) dropBody(sb *strings.Builder, t types.Type, path string) {
	if isTrivial(t) {
		return
	}
	switch x := t.(type) {
	case *cellT:
		if g.shallow && g.cellCounted(x.elem) {
			// A node of the collector's graph, as a handle is: the
			// collector's shallow drop leaves it to the collection,
			// which counted the edge out already (#2036).
			return
		}
		fmt.Fprintf(sb, "\t%s(%s);\n", g.cellFn(x.elem, "release"), path)
	case *types.Basic:
		fmt.Fprintf(sb, "\tdx_str_drop(%s);\n", path)
	case *types.Tuple:
		for i, e := range x.Elems {
			g.dropBody(sb, e, fmt.Sprintf("%s._%d", path, i))
		}
	case *types.Array:
		fmt.Fprintf(sb, "\tfor (dx_size i = 0; i < %d; i++) { %s }\n", x.Len, g.dropStmt(x.Elem, path+".a[i]"))
	case *types.Chan:
		fmt.Fprintf(sb, "\tdx_chan_drop(%s);\n", path)
	case *types.Signature:
		if g.shallow && g.fnCycles(x) {
			// The collector's white pass (#1995): an environment that
			// can hold a member of the cycle drops all but its
			// candidate children; any other drops whole.
			fmt.Fprintf(sb, "\tif (%s.desc) { if (%s.desc->drop_shallow) %s.desc->drop_shallow(%s.env); else DX_DROP_PTR(%s.desc->drop, %s.env); }\n", path, path, path, path, path, path)
			return
		}
		fmt.Fprintf(sb, "\tif (%s.desc) DX_DROP_PTR(%s.desc->drop, %s.env);\n", path, path, path)
	case *types.Ref:
		if g.canCycle(x.Elem) {
			if !g.shallow {
				fmt.Fprintf(sb, "\tdx_cbox_release(&%s->hdr);\n", path)
			}
			return
		}
		// The box's last handle drops its value and frees it: by a
		// helper, so that a chain of boxes can defer it (dropJob).
		ct := g.cType(x)
		job := g.dropJob("dropjob:ref:"+g.typeKey(x), "dxh_dropbox_"+g.mangle(x.Elem), func(jb *strings.Builder) {
			wipe := ""
			if types.StoresSecret(x.Elem) {
				// A box of secrets is overwritten before it is freed,
				// as a local is where its scope ends (docs/secrets.md).
				wipe = "dx_rt_wipe(&p->val, sizeof p->val);"
			}
			fmt.Fprintf(jb, "\t%s p = obj;\n\t%s %s dx_box_dead(&p->hdr);\n", ct, g.dropStmt(x.Elem, "p->val"), wipe)
		})
		fmt.Fprintf(sb, "\tif (dx_box_dec(&%s->hdr)) %s\n", path, g.dropCall(g.dropMayNest(x.Elem), job, path, "0", "0"))
	case *types.Slice:
	case *types.Named:
		// A type with its own drop method is dropped by calling it; the
		// method's receiver is then dropped structurally (SPEC §2.8).
		if f := x.Method("drop"); f != nil && !g.structuralTop {
			inst := g.methodInstance(x, "drop", f, nil)
			if g.byPtr(inst, inst.sig.Recv) {
				// Taken by address (conv.go, byPtr): the value where
				// it lies, wiped below once the drop has run.
				fmt.Fprintf(sb, "\t%s(&%s);\n", inst.name, path)
			} else {
				fmt.Fprintf(sb, "\t%s(%s);\n", inst.name, path)
			}
			if types.StoresSecret(x) {
				// The drop method has its receiver by value, a copy
				// in its own frame: what it wipes is that copy. The
				// value where it lies, a local, a field, a box's or a
				// List's slot, is zeroed here, once the drop has run
				// (SPEC §4.6): a keyed type's drop wipes where its
				// keys are, whatever its body does.
				fmt.Fprintf(sb, "\tdx_rt_wipe(&%s, sizeof %s);\n", path, path)
			}
			return
		}
		g.structuralTop = false
		if pt, ok := g.optNiche(x); ok {
			fmt.Fprintf(sb, "\tif %s { %s }\n", g.optIsSome(x, path), g.dropStmt(pt, path))
			return
		}
		switch u := x.Underlying().(type) {
		default:
			// A named type over a tuple, an array or another type is
			// that type under another name.
			g.dropBody(sb, u, path)
		case *types.Struct:
			for _, f := range u.Fields {
				g.dropBody(sb, g.fieldT(x, f.Type), path+"."+fieldC(f.Name))
			}
		case *types.Enum:
			sb.WriteString("\tswitch (" + path + ".tag) {\n")
			for _, v := range u.Variants {
				if len(v.Fields) == 0 {
					continue
				}
				fmt.Fprintf(sb, "\tcase %d:\n", v.Index)
				for i, f := range v.Fields {
					g.dropBody(sb, g.fieldT(x, f.Type), fmt.Sprintf("%s.u.%s.%s", path, variantC(v.Name), fieldName(f, i)))
				}
				sb.WriteString("\t\tbreak;\n")
			}
			sb.WriteString("\tdefault: break;\n\t}\n")
		case *types.Interface:
			if g.cyclingIface(x) && g.shallow {
				// A candidate box is the collection's to free, a member,
				// as a candidate Ref is (#2010).
				fmt.Fprintf(sb, "\tif (!%s.vt->release && dx_dec(%s.box)) DX_DROP_HDR(%s.vt->drop, %s.box);\n", path, path, path, path)
			} else if g.cyclingIface(x) {
				// A candidate box is let go of through the collector,
				// which buffers it when its count stays above zero
				// (#2010); the table of any other value has no release.
				fmt.Fprintf(sb, "\tif (%s.vt->release) %s.vt->release(%s.box);\n\telse if (dx_dec(%s.box)) DX_DROP_HDR(%s.vt->drop, %s.box);\n", path, path, path, path, path, path)
			} else {
				fmt.Fprintf(sb, "\tif (dx_dec(%s.box)) DX_DROP_HDR(%s.vt->drop, %s.box);\n", path, path, path)
			}
		case *types.Opaque:
			switch x.Obj.Name() {
			case "List":
				// The buffer is counted: the last handle drops the
				// elements and frees it (dx_list_dec).
				elem := x.Args[0]
				if isTrivial(elem) && !types.StoresSecret(elem) {
					// Nothing in it to drop, nothing to recurse into.
					fmt.Fprintf(sb, "\tif (dx_list_dec(%s.items)) dx_list_free(%s.items);\n", path, path)
					break
				}
				// The elements, then the buffer, by a helper over the
				// items, the length and the capacity, so that lists of
				// lists can defer it (dropJob).
				et := g.cType(elem)
				key, base := "dropjob:list:"+g.typeKey(elem), "dxh_droplist_"+g.mangle(elem)
				if g.shallow && g.canCycle(elem) {
					// The collector's shallow drop leaves the candidate
					// elements to the collection: a job of its own. One
					// cached for either mode served the other, and an
					// ordinary drop of a List[shared T] released none of
					// its elements, or the white pass released one held
					// from outside the cycle (#2022).
					key, base = key+":shallow", base+"_shallow"
				}
				job := g.dropJob(key, base, func(jb *strings.Builder) {
					fmt.Fprintf(jb, "\t%s *items = obj;\n\tfor (dx_size i = 0; i < (dx_size)a; i++) { %s }\n", et, g.dropStmt(elem, "items[i]"))
					if types.StoresSecret(elem) {
						// Its whole capacity: what pop and truncate left
						// past the length held secrets too.
						fmt.Fprintf(jb, "\tdx_rt_wipe(items, (dx_size)b * sizeof(%s));\n", et)
					}
					jb.WriteString("\tdx_list_free(items);\n")
				})
				fmt.Fprintf(sb, "\tif (dx_list_dec(%s.items)) %s\n", path, g.dropCall(g.dropMayNest(elem), job, path+".items", path+".len", path+".cap"))
			case "Map":
				// Counted as a list's buffer is: the entries, with the
				// header in front of them (dx_list_alloc).
				// The entries are wiped before the table is freed when its
				// values store secrets, as a List's buffer is.
				// By a helper over the entries, the capacity and the
				// used flags, so that maps of maps can defer it (dropJob).
				kt, vt := x.Args[0], x.Args[1]
				secret := types.StoresSecret(vt) || types.StoresSecret(kt)
				ent := g.cType(x) + "_ent"
				key, base := "dropjob:map:"+g.typeKey(x), "dxh_dropmap_"+g.mangle(x)
				if g.shallow && (g.canCycle(kt) || g.canCycle(vt)) {
					// As a List's (#2022).
					key, base = key+":shallow", base+"_shallow"
				}
				job := g.dropJob(key, base, func(jb *strings.Builder) {
					fmt.Fprintf(jb, "\t%s *ents = obj;\n\tuint8_t *used = (uint8_t *)b;\n", ent)
					if !isTrivial(kt) || !isTrivial(vt) {
						fmt.Fprintf(jb, "\tfor (dx_size i = 0; i < (dx_size)a; i++) { if (used[i]) { %s %s } }\n", g.dropStmt(kt, "ents[i].key"), g.dropStmt(vt, "ents[i].val"))
					}
					if secret {
						jb.WriteString("\tdx_rt_wipe(ents, (dx_size)a * sizeof *ents);\n")
					}
					jb.WriteString("\tdx_list_free(ents); free(used);\n")
				})
				fmt.Fprintf(sb, "\tif (dx_list_dec(%s.ents)) %s\n", path, g.dropCall(g.dropMayNest(kt) || g.dropMayNest(vt), job, path+".ents", path+".cap", path+".used"))
			case "Mutex":
				fmt.Fprintf(sb, "\tif (dx_dec(&%s.p->hdr)) { %s%s dx_mutex_destroy(&%s.p->mu); free(%s.p); }\n", path, g.dropStmt(x.Args[0], path+".p->val"), g.wipeCellVal(x.Args[0], path), path, path)
			case "Frozen":
				// The last copy drops the value, on whichever task holds
				// it: the count is atomic, so it sees every write.
				fmt.Fprintf(sb, "\tif (dx_dec(&%s.p->hdr)) { %s%s free(%s.p); }\n", path, g.dropStmt(x.Args[0], path+".p->val"), g.wipeCellVal(x.Args[0], path), path)
			case "AtomicInt":
				fmt.Fprintf(sb, "\tif (dx_dec(&%s.p->hdr)) free(%s.p);\n", path, path)
			case "WaitGroup":
				fmt.Fprintf(sb, "\tif (dx_dec(&%s.p->hdr)) dx_wg_free(%s.p);\n", path, path)
			case "Node":
				fmt.Fprintf(sb, "\tif (%s.p) dx_scope_drop(%s.p);\n", path, path)
			case "File", "Listener", "Conn", "Udp":
				fmt.Fprintf(sb, "\tif (%s.fd >= 0) dx_rt_close(%s.fd);\n\tif (%s.stop) dx_chan_drop(%s.stop);\n", path, path, path, path)
			case "Child":
				fmt.Fprintf(sb, "\tif (%s.in_fd >= 0) dx_rt_close(%s.in_fd);\n\tif (%s.out_fd >= 0) dx_rt_close(%s.out_fd);\n\tif (%s.err_fd >= 0) dx_rt_close(%s.err_fd);\n", path, path, path, path, path, path)
			case "Fields":
				fmt.Fprintf(sb, "\tdx_str_drop(%s.s);\n", path)
			case "cstring":
				fmt.Fprintf(sb, "\tfree(%s.p);\n", path)
			}
		}
	}
}

// dropStmt returns a statement dropping the lvalue, or "". While a
// shallow drop is being emitted, nested values are dropped shallowly too.
func (g *Gen) dropStmt(t types.Type, lvalue string) string {
	if g.shallow && g.canCycle(t) && !isTrivial(t) {
		g.shallow = false
		stmt := g.shallowDropStmt(t, lvalue)
		g.shallow = true
		return stmt
	}
	fn := g.dropFn(t)
	if fn == "" {
		return ""
	}
	return fmt.Sprintf("%s(&%s);", fn, lvalue)
}

// structuralDropStmt drops a value's fields without calling the type's
// own drop method: what the receiver of that method needs at its end.
func (g *Gen) structuralDropStmt(t types.Type, lvalue string) string {
	n, ok := t.(*types.Named)
	if !ok || n.Method("drop") == nil {
		return g.dropStmt(t, lvalue)
	}
	key := "sdrop:" + g.typeKey(t)
	name, ok := g.helpers[key]
	if !ok {
		name = g.uniqueName("dxh_dropfields_" + g.mangle(t))
		g.helpers[key] = name
		ct := g.cType(t)
		fmt.Fprintf(&g.protos, "static void %s(%s *v);\n", name, ct)
		var sb strings.Builder
		fmt.Fprintf(&sb, "static void %s(%s *v) {\n", name, ct)
		g.structuralTop = true
		g.dropBody(&sb, t, "(*v)")
		g.structuralTop = false
		sb.WriteString("}\n\n")
		g.funcs.WriteString(sb.String())
	}
	return fmt.Sprintf("%s(&%s);", name, lvalue)
}

// uniqueFn returns the name of a function that gives the interface value
// *v a box no copy shares, before a mut method changes what it boxes
// (#1497, step 3): a copy of an interface value shares its box, and a
// change through one copy is not the others'. A box held once, or lent
// from a plain value, is kept; otherwise *v takes a clone of it and
// gives one count of the old box up (dx_iface_unique). Non-static, so
// that the LLVM backend's IR calls it too.
func (g *Gen) uniqueFn(iface *types.Named) string {
	key := "unique:" + g.typeKey(iface)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxh_unique_" + g.mangle(iface))
	g.helpers[key] = name
	ct := g.cType(iface)
	fmt.Fprintf(&g.protos, "void %s(%s *v);\n", name, ct)
	release := "if (dx_dec(h)) DX_DROP_HDR(v->vt->drop, h);"
	if g.cyclingIface(iface) {
		// The old box's count given up through the collector, a
		// candidate's (#2010).
		release = "if (v->vt->release) v->vt->release(h); else if (dx_dec(h)) DX_DROP_HDR(v->vt->drop, h);"
	}
	fmt.Fprintf(&g.funcs, "void %s(%s *v) {\n\tdx_hdr *h = v->box;\n\tdx_hdr *n = dx_iface_unique(h, v->vt->clone);\n\tif (n != h) {\n\t\tv->box = n;\n\t\t%s\n\t}\n}\n\n", name, ct, release)
	return name
}

// copyFn returns the name of a function returning a copy of *v.
func (g *Gen) copyFn(t types.Type) string {
	key := "copy:" + g.typeKey(t)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxh_copy_" + g.mangle(t))
	g.helpers[key] = name
	ct := g.cType(t)
	fmt.Fprintf(&g.protos, "static %s %s(%s const *v);\n", ct, name, ct)
	var sb strings.Builder
	fmt.Fprintf(&sb, "static %s %s(%s const *v) {\n", ct, name, ct)
	if isTrivial(t) {
		sb.WriteString("\treturn *v;\n}\n\n")
		g.funcs.WriteString(sb.String())
		return name
	}
	fmt.Fprintf(&sb, "\t%s r = *v;\n", ct)
	g.copyBody(&sb, t, "(*v)", "r")
	sb.WriteString("\treturn r;\n}\n\n")
	g.funcs.WriteString(sb.String())
	return name
}

// copyBody writes statements that turn the shallow copy dst of src into a
// deep copy by incrementing counts and duplicating owned buffers.
func (g *Gen) copyBody(sb *strings.Builder, t types.Type, src, dst string) {
	if isTrivial(t) {
		return
	}
	switch x := t.(type) {
	case *cellT:
		// The copy shares the cell, which a change copies (cellMut).
		fmt.Fprintf(sb, "\tif (%s != NULL) dx_inc(&%s->hdr);\n", src, src)
	case *types.Basic:
		fmt.Fprintf(sb, "\t%s = dx_str_copy(%s);\n", dst, src)
	case *types.Tuple:
		for i, e := range x.Elems {
			g.copyBody(sb, e, fmt.Sprintf("%s._%d", src, i), fmt.Sprintf("%s._%d", dst, i))
		}
	case *types.Array:
		fmt.Fprintf(sb, "\tfor (dx_size i = 0; i < %d; i++) { %s.a[i] = %s(&%s.a[i]); }\n", x.Len, dst, g.copyFn(x.Elem), src)
	case *types.Chan:
		fmt.Fprintf(sb, "\t%s = dx_chan_copy(%s);\n", dst, src)
	case *types.Ref:
		fmt.Fprintf(sb, "\tdx_inc(&%s->hdr);\n", src)
	case *types.Signature:
		// Only a plain function value is copyable (types.IsCopyable): it
		// has no environment, so the struct copy already made is whole.
		// An environment has one owner, the value that holds it: the
		// collector's trace and white pass reach each capture once, from
		// there (envCollector, #1995), which a shared environment would
		// break (TestCapturingClosureNotCopied).
	case *types.Named:
		if pt, ok := g.optNiche(x); ok {
			fmt.Fprintf(sb, "\tif %s {\n", g.optIsSome(x, src))
			g.copyBody(sb, pt, src, dst)
			sb.WriteString("\t}\n")
			return
		}
		switch u := x.Underlying().(type) {
		default:
			// A named type over a tuple, an array or another type is
			// that type under another name.
			g.copyBody(sb, u, src, dst)
		case *types.Struct:
			for _, f := range u.Fields {
				g.copyBody(sb, g.fieldT(x, f.Type), src+"."+fieldC(f.Name), dst+"."+fieldC(f.Name))
			}
		case *types.Enum:
			sb.WriteString("\tswitch (" + src + ".tag) {\n")
			for _, v := range u.Variants {
				if len(v.Fields) == 0 {
					continue
				}
				fmt.Fprintf(sb, "\tcase %d:\n", v.Index)
				for i, f := range v.Fields {
					p := fmt.Sprintf(".u.%s.%s", variantC(v.Name), fieldName(f, i))
					g.copyBody(sb, g.fieldT(x, f.Type), src+p, dst+p)
				}
				sb.WriteString("\t\tbreak;\n")
			}
			sb.WriteString("\tdefault: break;\n\t}\n")
		case *types.Interface:
			// A value that owns its box shares it; one lent from a plain
			// value gets a box of its own (deox.h, dx_iface_copy).
			fmt.Fprintf(sb, "\t%s.box = dx_iface_copy(%s.box, %s.vt->clone, %s.vt->tid);\n", dst, src, src, src)
		case *types.Opaque:
			switch x.Obj.Name() {
			case "List":
				if !g.canCycle(x.Args[0]) {
					// The buffer is shared, and copied by the first
					// change made through either (listUniqueFn).
					fmt.Fprintf(sb, "\tdx_list_inc(%s.items);\n", src)
					break
				}
				// Elements the collector traces are each counted once
				// per list that holds them, which is what it subtracts
				// when it walks a list: a list of them is never shared.
				fmt.Fprintf(sb, "\t%s(&%s);\n", g.listCloneFn(x), dst)
			case "Map":
				if !g.canCycle(x.Args[0]) && !g.canCycle(x.Args[1]) {
					// Shared, as a list's buffer is (listCopy).
					fmt.Fprintf(sb, "\tdx_list_inc(%s.ents);\n", src)
					break
				}
				fmt.Fprintf(sb, "\t%s(&%s);\n", g.mapCloneFn(x), dst)
			case "Mutex", "AtomicInt", "WaitGroup", "Frozen":
				fmt.Fprintf(sb, "\t%s.p = %s.p; dx_inc(&%s.p->hdr);\n", dst, src, src)
			case "Node":
				fmt.Fprintf(sb, "\t%s.p = %s.p ? dx_scope_copy(%s.p) : NULL;\n", dst, src, src)
			case "Fields":
				fmt.Fprintf(sb, "\t%s.s = dx_str_copy(%s.s);\n", dst, src)
			case "cstring":
				fmt.Fprintf(sb, "\t%s.p = strdup(%s.p);\n", dst, src)
			}
		}
	}
}

// listCloneFn returns the name of a function giving the list *l a
// buffer of its own: a copy of its elements in a new buffer, counted
// once, with the old buffer's count dropped. It is what a change made
// through a list whose buffer is shared does first (listMut), and what
// a copy of a list the collector traces does at once.
func (g *Gen) listCloneFn(t *types.Named) string {
	key := "listclone:" + g.typeKey(t)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxh_lclone_" + g.mangle(t))
	g.helpers[key] = name
	ct := g.cType(t)
	elem := t.Args[0]
	et := g.cType(elem)
	fmt.Fprintf(&g.protos, "static void %s(%s *l);\n", name, ct)
	var sb strings.Builder
	fmt.Fprintf(&sb, "static __attribute__((noinline)) void %s(%s *l) {\n", name, ct)
	fmt.Fprintf(&sb, "\t%s old = *l;\n\tl->items = NULL; l->cap = old.len;\n", ct)
	fmt.Fprintf(&sb, "\tif (old.len == 0) { l->cap = 0; } else {\n\tl->items = dx_list_alloc(old.len, sizeof(%s), false);\n", et)
	if isTrivial(elem) {
		fmt.Fprintf(&sb, "\tmemcpy(l->items, old.items, old.len * sizeof(%s));\n", et)
	} else {
		fmt.Fprintf(&sb, "\tfor (dx_size i = 0; i < old.len; i++) l->items[i] = %s(&old.items[i]);\n", g.copyFn(elem))
	}
	sb.WriteString("\t}\n")
	if !g.canCycle(elem) {
		// The old buffer was shared, so this drops a count; it frees
		// the buffer only when another task dropped the last other
		// handle meanwhile.
		sb.WriteString("\t" + g.dropStmt(t, "old") + "\n")
	}
	sb.WriteString("}\n\n")
	g.funcs.WriteString(sb.String())
	return name
}

// mapCloneFn is listCloneFn for a Map: a copy of the table, its
// entries copied, in a buffer of its own.
func (g *Gen) mapCloneFn(t *types.Named) string {
	key := "mapclone:" + g.typeKey(t)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxh_mclone_" + g.mangle(t))
	g.helpers[key] = name
	ct := g.cType(t)
	ent := ct + "_ent"
	fmt.Fprintf(&g.protos, "static void %s(%s *m);\n", name, ct)
	var sb strings.Builder
	fmt.Fprintf(&sb, "static __attribute__((noinline)) void %s(%s *m) {\n", name, ct)
	fmt.Fprintf(&sb, "\t%s old = *m;\n\tif (old.cap == 0) return;\n", ct)
	fmt.Fprintf(&sb, "\tm->ents = dx_list_alloc(old.cap, sizeof(%s), false);\n\tm->used = malloc(old.cap);\n\tif (m->used == NULL) dx_panic_cstr(\"out of memory\");\n\tmemcpy(m->used, old.used, old.cap);\n", ent)
	fmt.Fprintf(&sb, "\tfor (dx_size i = 0; i < old.cap; i++) { if (old.used[i]) { m->ents[i].key = %s(&old.ents[i].key); m->ents[i].val = %s(&old.ents[i].val); } }\n",
		g.copyFn(t.Args[0]), g.copyFn(t.Args[1]))
	if !g.canCycle(t.Args[0]) && !g.canCycle(t.Args[1]) {
		sb.WriteString("\t" + g.dropStmt(t, "old") + "\n")
	}
	sb.WriteString("}\n\n")
	g.funcs.WriteString(sb.String())
	return name
}

// changeable reports whether the place e may be changed: rooted at a
// variable declared mut, a mut parameter or binding, or reached through
// a handle or a pointer. An element of a list or a map is made unique
// (listMut) only in such a place, so that a read that went the way of a
// write never copies, or drops a count of, a buffer it only borrows.
func (g *Gen) changeable(e ast.Expr) bool {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.SelectorExpr:
			sel := g.info.Selections[x]
			if sel == nil {
				return false
			}
			if sel.Kind == checker.SelPkgMember {
				v, ok := sel.Obj.(*types.Var)
				return ok && v.Mutable
			}
			if sel.Raw || sel.Derefs > 0 {
				return true
			}
			e = x.X
		case *ast.IndexExpr:
			if g.info.IndexMuts[x] != nil {
				return true
			}
			e = x.X
		case *ast.UnaryExpr:
			return x.Op == token.MUL
		case *ast.Ident:
			v, ok := g.info.Uses[x].(*types.Var)
			return ok && (v.Mutable || v.MutBind || (v.IsParam && v.Mode == ast.Mut))
		default:
			return false
		}
	}
}

// listMut returns the statement that makes the list or map at the C
// lvalue place its buffer's only holder before a change: nothing when
// it is, a copy of the buffer when another handle shares it.
func (g *Gen) listMut(t types.Type, place string) string {
	n, ok := types.Underlying(t).(*types.Opaque)
	if !ok || (n.Name != "List" && n.Name != "Map") {
		return ""
	}
	lt, ok := t.(*types.Named)
	if !ok {
		return ""
	}
	for _, a := range lt.Args {
		if g.canCycle(a) {
			return "" // never shared (copyBody)
		}
	}
	if n.Name == "Map" {
		return fmt.Sprintf("if (__builtin_expect(!dx_list_unique((%s).ents), 0)) %s(&(%s));", place, g.mapCloneFn(lt), place)
	}
	return fmt.Sprintf("if (__builtin_expect(!dx_list_unique((%s).items), 0)) %s(&(%s));", place, g.listCloneFn(lt), place)
}

// shareFn returns the name of a function marking every counted object
// reachable from *v as shared, or "" when nothing is counted.
func (g *Gen) shareFn(t types.Type) string { return g.markFn(t, false) }

// freezeFn returns the name of a function marking every counted object
// reachable from *v immortal, never counted again and never freed, or
// "" when nothing is counted: what a package-level let holds once it
// is initialised (#1575), as a constant one is when it compiles. The
// walk is shareFn's, but for what changes behind a lock or a channel's
// own synchronisation, a sync.Mutex's value, what a channel carries,
// which is marked shared as a capture's is, and never frozen: a value
// replaced in it later would never be freed. An interface value is
// never frozen either, and never reached: one at package level is
// refused as not shareable, with whatever holds one.
func (g *Gen) freezeFn(t types.Type) string { return g.markFn(t, true) }

func (g *Gen) markFn(t types.Type, freeze bool) string {
	if isTrivial(t) {
		return ""
	}
	kind := "share"
	if freeze {
		kind = "freeze"
	}
	key := kind + ":" + g.typeKey(t)
	shares := !freeze && holdsShares(t, map[*types.Named]bool{})
	if shares {
		// A type that holds a closure that may cross tasks has a walk
		// of its own, which shares what the closure holds; the same
		// type's walk otherwise, a task's body among it, reads no
		// descriptor (#2222). The key tells them apart: typeKey does
		// not see Signature.Shares.
		key += "+shares"
	}
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxh_" + kind + "_" + g.mangle(t))
	g.helpers[key] = name
	ct := g.cType(t)
	fmt.Fprintf(&g.protos, "static void %s(%s *v);\n", name, ct)
	var sb strings.Builder
	fmt.Fprintf(&sb, "static void %s(%s *v) {\n", name, ct)
	prev := g.sharesWalk
	g.sharesWalk = shares
	g.markBody(&sb, t, "(*v)", freeze)
	g.sharesWalk = prev
	sb.WriteString("}\n\n")
	g.funcs.WriteString(sb.String())
	return name
}

func (g *Gen) shareBody(sb *strings.Builder, t types.Type, path string) {
	prev := g.sharesWalk
	g.sharesWalk = holdsShares(t, map[*types.Named]bool{})
	g.markBody(sb, t, path, false)
	g.sharesWalk = prev
}

func (g *Gen) markBody(sb *strings.Builder, t types.Type, path string, freeze bool) {
	if isTrivial(t) {
		return
	}
	switch x := t.(type) {
	case *cellT:
		which := "share"
		if freeze {
			which = "freeze"
		}
		fmt.Fprintf(sb, "\t%s(%s);\n", g.cellFn(x.elem, which), path)
	case *types.Basic:
		if freeze {
			fmt.Fprintf(sb, "\tdx_str_freeze(%s);\n", path)
		} else {
			fmt.Fprintf(sb, "\tdx_str_share(%s);\n", path)
		}
	case *types.Tuple:
		for i, e := range x.Elems {
			g.markBody(sb, e, fmt.Sprintf("%s._%d", path, i), freeze)
		}
	case *types.Array:
		if fn := g.markFn(x.Elem, freeze); fn != "" {
			fmt.Fprintf(sb, "\tfor (dx_size i = 0; i < %d; i++) %s(&%s.a[i]);\n", x.Len, fn, path)
		}
	case *types.Chan:
		// A channel's count moves atomically; what it carries crosses
		// by its own rule, and is not the global's.
		fmt.Fprintf(sb, "\tdx_chan_share(%s);\n", path)
	case *types.Signature:
		// A closure that may cross tasks (SPEC §6.3, #2222): what its
		// environment holds, through its descriptor's share. Only in the
		// walk of a type that holds one (holdsShares), where every
		// function value is such a closure, whose descriptor is a
		// dx_fn_desc_shared, or a plain one with none: a closure that is
		// neither is not shareable, and reaches a walk only as a task's
		// body, whose type holds no Shares, and its walk reads nothing,
		// as before. A package-level closure has no environment to
		// freeze: a global is not captured, it is read where it is.
		if g.sharesWalk && !freeze && x.Extern == "" {
			fmt.Fprintf(sb, "\tif (%s.desc != NULL) {\n\tvoid (*share_)(void *) = ((const dx_fn_desc_shared *)%s.desc)->share;\n\tif (share_ != NULL) share_(%s.env);\n\t}\n", path, path, path)
		}
	case *types.Ref:
		// A box already shared had what it holds shared with it, and
		// what a ref holds does not change: the walk stops there. So
		// does a frozen one's, which also ends a cycle.
		flag := "DX_SHARED"
		mark := "dx_share"
		if freeze {
			flag, mark = "DX_IMMORTAL", "dx_freeze"
		}
		fmt.Fprintf(sb, "\tif (!(%s->hdr.flags & %s)) {\n\t%s(&%s->hdr);\n", path, flag, mark, path)
		if fn := g.markFn(x.Elem, freeze); fn != "" {
			fmt.Fprintf(sb, "\t%s(&%s->val);\n", fn, path)
		}
		sb.WriteString("\t}\n")
	case *types.Named:
		if pt, ok := g.optNiche(x); ok {
			if fn := g.markFn(pt, freeze); fn != "" {
				fmt.Fprintf(sb, "\tif %s %s(&%s);\n", g.optIsSome(x, path), fn, path)
			}
			return
		}
		switch u := x.Underlying().(type) {
		default:
			// A named type over a tuple, an array or another type is
			// that type under another name.
			g.markBody(sb, u, path, freeze)
		case *types.Struct:
			for _, f := range u.Fields {
				g.markBody(sb, g.fieldT(x, f.Type), path+"."+fieldC(f.Name), freeze)
			}
		case *types.Enum:
			sb.WriteString("\tswitch (" + path + ".tag) {\n")
			for _, v := range u.Variants {
				if len(v.Fields) == 0 {
					continue
				}
				fmt.Fprintf(sb, "\tcase %d:\n", v.Index)
				for i, f := range v.Fields {
					g.markBody(sb, g.fieldT(x, f.Type), fmt.Sprintf("%s.u.%s.%s", path, variantC(v.Name), fieldName(f, i)), freeze)
				}
				sb.WriteString("\t\tbreak;\n")
			}
			sb.WriteString("\tdefault: break;\n\t}\n")
		case *types.Interface:
			// As for a ref: the box is marked with what its value
			// holds, and a box already marked had them marked with it.
			// Shared in either mode, never frozen: no frozen value
			// holds one, since an interface value, and a value that
			// holds one, is not shareable and is refused at package
			// level (checkGlobalType).
			fmt.Fprintf(sb, "\tif (!(%s.box->flags & DX_SHARED)) {\n\tdx_share(%s.box);\n\tif (%s.vt->share) %s.vt->share(%s.box);\n\t}\n", path, path, path, path, path)
		case *types.Opaque:
			switch x.Obj.Name() {
			case "List":
				if freeze {
					fmt.Fprintf(sb, "\tdx_list_freeze(%s.items);\n", path)
				} else {
					fmt.Fprintf(sb, "\tdx_list_share(%s.items);\n", path)
				}
				if fn := g.markFn(x.Args[0], freeze); fn != "" {
					fmt.Fprintf(sb, "\tfor (dx_size i = 0; i < %s.len; i++) %s(&%s.items[i]);\n", path, fn, path)
				}
			case "Map":
				if freeze {
					fmt.Fprintf(sb, "\tdx_list_freeze(%s.ents);\n", path)
				} else {
					fmt.Fprintf(sb, "\tdx_list_share(%s.ents);\n", path)
				}
				kf, vf := g.markFn(x.Args[0], freeze), g.markFn(x.Args[1], freeze)
				if kf != "" || vf != "" {
					fmt.Fprintf(sb, "\tfor (dx_size i = 0; i < %s.cap; i++) { if (%s.used[i]) {", path, path)
					if kf != "" {
						fmt.Fprintf(sb, " %s(&%s.ents[i].key);", kf, path)
					}
					if vf != "" {
						fmt.Fprintf(sb, " %s(&%s.ents[i].val);", vf, path)
					}
					sb.WriteString(" } }\n")
				}
			case "Fields":
				if freeze {
					fmt.Fprintf(sb, "\tdx_str_freeze(%s.s);\n", path)
				} else {
					fmt.Fprintf(sb, "\tdx_str_share(%s.s);\n", path)
				}
			case "Mutex", "AtomicInt", "WaitGroup":
				fmt.Fprintf(sb, "\tdx_share(&%s.p->hdr);\n", path)
			case "Node":
				fmt.Fprintf(sb, "\tif (%s.p) dx_scope_share(%s.p);\n", path, path)
			case "Frozen":
				// Shared, with what it holds, when frozen() made it: a
				// capture or a send has nothing to mark. A package-level
				// one is frozen immortal, the value with it (#1575).
				if freeze {
					fmt.Fprintf(sb, "\tif (!(%s.p->hdr.flags & DX_IMMORTAL)) {\n\tdx_freeze(&%s.p->hdr);\n", path, path)
					if fn := g.markFn(x.Args[0], true); fn != "" {
						fmt.Fprintf(sb, "\t%s(&%s.p->val);\n", fn, path)
					}
					sb.WriteString("\t}\n")
				}
			case "File", "Listener", "Conn", "Udp", "Child", "Simd", "Mask", "cstring":
				// A resource the runtime owns, never copied, or lanes of
				// numbers: nothing counted to mark.
			default:
				// A counted builtin added later must say here how it is
				// shared and frozen: a silent skip leaves its count
				// plain across tasks.
				if u.Copyable {
					panic(fmt.Sprintf("cgen: the share walk does not know %s", x.Obj.Name()))
				}
			}
		}
	}
}

// ensureChanHelpers makes sure the drop function for a channel's element
// type exists, since the channel needs it to drain itself.
func (g *Gen) ensureChanHelpers(c *types.Chan) {
	g.cType(c.Elem)
	g.dropFn(c.Elem)
}

// ---------------------------------------------------------------------------
// Function instances

// eraseUnits drops the bindings of unit parameters: units are erased,
// so a function generic only in units has one instance, under the name
// it would have if it were not generic (docs/units.md).
func eraseUnits(binds map[*types.TypeParam]types.Type) map[*types.TypeParam]types.Type {
	n := 0
	for tp := range binds {
		if tp.Unit != nil {
			n++
		}
	}
	if n == 0 {
		return binds
	}
	out := make(map[*types.TypeParam]types.Type, len(binds)-n)
	for tp, t := range binds {
		if tp.Unit == nil {
			out[tp] = t
		}
	}
	return out
}

// ownBinds drops from a call's binds those of the calling function's
// own type parameters that fn does not have. The checker records them
// with a call made in a generic body, el's from div[M] holding div's M
// beside el's; fn's body never names them, and with them in its key
// every caller had an instance of its own: one el for each element
// function, two of std/ui's launch (docs/web-page-size.md).
func (g *Gen) ownBinds(fn *types.Func, binds map[*types.TypeParam]types.Type) map[*types.TypeParam]types.Type {
	if len(binds) == 0 || g.fn == nil || g.fn.inst == nil || g.fn.inst.fn == nil || g.fn.inst.fn == fn {
		return binds
	}
	caller := g.fn.inst.fn.Sig.TypeParams
	if len(caller) == 0 {
		return binds
	}
	owns := func(params []*types.TypeParam, tp *types.TypeParam) bool {
		for _, p := range params {
			if p == tp {
				return true
			}
		}
		return false
	}
	var out map[*types.TypeParam]types.Type
	for tp := range binds {
		if owns(caller, tp) && !owns(fn.Sig.TypeParams, tp) {
			if out == nil {
				out = make(map[*types.TypeParam]types.Type, len(binds))
				for k, v := range binds {
					out[k] = v
				}
			}
			delete(out, tp)
		}
	}
	if out == nil {
		return binds
	}
	return out
}

func (g *Gen) instKey(fn *types.Func, binds map[*types.TypeParam]types.Type) string {
	binds = eraseUnits(binds)
	key := fmt.Sprintf("%p", fn)
	if len(binds) > 0 {
		var parts []string
		for tp, t := range binds {
			parts = append(parts, fmt.Sprintf("%s@%p=%s", tp.Name, tp, g.typeKey(t)))
		}
		sort.Strings(parts)
		key += "[" + strings.Join(parts, ",") + "]"
	}
	return key
}

// maxInstanceDepth is how deeply the type arguments of an instance may
// nest, a type within a type (SPEC §11.21): a stop for what the
// checker's refusal of polymorphic recursion misses, never reached by a
// program the checker accepts.
const maxInstanceDepth = 64

// typeDepth is how deeply t nests types within types: 0 for a basic
// type or a type parameter, 1 more than its deepest part otherwise.
func typeDepth(t types.Type) int {
	most := func(ts ...types.Type) int {
		d := 0
		for _, x := range ts {
			if x != nil {
				if n := typeDepth(x); n > d {
					d = n
				}
			}
		}
		return d + 1
	}
	switch x := t.(type) {
	case *types.Named:
		if len(x.Args) == 0 {
			return 0
		}
		return most(x.Args...)
	case *types.Tuple:
		return most(x.Elems...)
	case *types.Ref:
		return most(x.Elem)
	case *types.Array:
		return most(x.Elem)
	case *types.Slice:
		return most(x.Elem)
	case *types.Chan:
		return most(x.Elem)
	case *types.Ptr:
		return most(x.Elem)
	case *types.Signature:
		var ts []types.Type
		for _, p := range x.Params {
			ts = append(ts, p.Type)
		}
		if x.Result != nil {
			ts = append(ts, x.Result)
		}
		return most(ts...)
	}
	return 0
}

// instance returns the instance of fn under binds, queueing its emission.
func (g *Gen) instance(fn *types.Func, binds map[*types.TypeParam]types.Type) *fnInst {
	binds = eraseUnits(binds)
	binds = g.ownBinds(fn, binds)
	// Substitute the current function's bindings into the new ones so an
	// instance inside a generic body is fully concrete.
	if g.fn != nil && len(g.fn.inst.binds) > 0 {
		nb := map[*types.TypeParam]types.Type{}
		for tp, t := range binds {
			nb[tp] = types.Subst(t, g.fn.inst.binds)
		}
		binds = nb
	}
	key := g.instKey(fn, binds)
	if inst, ok := g.fnInsts[key]; ok {
		return inst
	}
	for tp, t := range binds {
		if d := typeDepth(t); d > maxInstanceDepth {
			// The checker refuses a cycle of instantiations whose types
			// grow (SPEC §11.21, instcycle.go); one that reaches here is
			// a bug of the checker's, said rather than compiled without
			// end.
			g.errorf("internal: %s is instantiated with %s = %s, a type nested %d deep, past the %d instances may nest: the checker should have refused this as polymorphic recursion (SPEC §11.21)", fn.Name(), tp.Name, t, d, maxInstanceDepth)
			return &fnInst{fn: fn, binds: binds, name: "dx_missing", sig: &types.Signature{}}
		}
	}
	base := "dxf_" + g.pkgPrefix(fn.Pkg)
	if fn.Recv != nil {
		base += fn.Recv.Obj.Name() + "_"
	} else if fn.Sig.Recv != nil {
		// Method on a basic type.
		base += g.mangle(fn.Sig.Recv.Type) + "_"
	}
	base += sanitize(fn.Name())
	if len(binds) > 0 {
		var keys []*types.TypeParam
		for tp := range binds {
			keys = append(keys, tp)
		}
		// Two parameters may share an index and a name, a method's T
		// and its receiver's, as when Option[T].take calls replace[T]:
		// what they are bound to settles their order, so that the name
		// is the same in every build.
		mangled := map[*types.TypeParam]string{}
		for _, tp := range keys {
			mangled[tp] = g.mangle(binds[tp])
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].Index != keys[j].Index {
				return keys[i].Index < keys[j].Index
			}
			if keys[i].Name != keys[j].Name {
				return keys[i].Name < keys[j].Name
			}
			return mangled[keys[i]] < mangled[keys[j]]
		})
		var parts []string
		for _, tp := range keys {
			parts = append(parts, mangled[tp])
		}
		base += "__" + strings.Join(parts, "_")
	}
	inst := &fnInst{fn: fn, binds: binds, name: g.uniqueName(base)}
	inst.sig = types.Subst(fn.Sig, binds).(*types.Signature)
	if inst.sig.ResultMut {
		// index_mut's -> mut E is the address of the place it
		// returns, a raw pointer to both backends (docs/operators.md).
		s := *inst.sig
		s.Result = &types.Ptr{Elem: s.Result, Mut: true}
		s.ResultBorrow, s.ResultMut, s.From = false, false, ""
		inst.sig = &s
	}
	g.fnInsts[key] = inst
	if g.isExternal(fn) {
		inst.name = externalName(fn)
		inst.external = true
		if fn.Pkg != g.pkg {
			// Defined in its own package's unit: a declaration is enough.
			g.protos.WriteString(g.signatureC(inst) + ";\n")
			g.scrubProto(inst)
			return inst
		}
	} else if plainFunc(fn) && (g.pkg == nil || fn.Pkg.IsMain || fnAttr(fn, "inline")) {
		// A program built as one unit, as the LLVM backend builds every
		// program, a function of the main package, or an @inline one,
		// a static copy in each unit that calls it: the function goes
		// by the name it has under separate compilation, so that a
		// panic trace and a profile read package.function whichever way
		// it was built. Without optimisation an @inline function keeps
		// its frame (DX_INLINE), and the trace names it.
		inst.name = externalName(fn)
	}
	if fn.Extern == "js" {
		g.jsImport(inst)
		return inst
	}
	if fn.Extern != "" {
		// A C function: declared from its deox signature under a
		// private name bound to the real symbol, so the declaration can
		// never clash with a header the runtime includes.
		inst.name = g.uniqueName("dxx_" + sanitize(fn.Name()))
		fmt.Fprintf(&g.protos, "extern %s DX_ASM_NAME(%s);\n", g.externSignature(inst), fn.Name())
		return inst
	}
	g.fnQueue = append(g.fnQueue, inst)
	if g.bridge && g.llEligible(fn) && !g.jsGlue(fn) {
		// Defined in IR as ll_<name> under the IR's convention; the C
		// name is a thunk with the C convention, so generated C (a
		// generic instance, a helper) calls it as any function.
		g.ll.cThunkFor(inst)
		return inst
	}
	// Prototype now so that calls can precede the definition.
	g.protos.WriteString(g.signatureC(inst) + ";\n")
	return inst
}

// externSignature renders a C function's prototype without a storage
// class, parameters by value.
func (g *Gen) externSignature(inst *fnInst) string {
	sig := inst.sig
	var params []string
	for _, p := range sig.Params {
		params = append(params, g.cABIType(p.Type))
	}
	if len(params) == 0 {
		params = []string{"void"}
	}
	if sig.Variadic {
		params = append(params, "...")
	}
	return fmt.Sprintf("%s %s(%s)", g.resultCABIType(sig), inst.name, strings.Join(params, ", "))
}

// Links returns the libraries every package asked to link against.
func Links(info *checker.Info) []string {
	var libs []string
	seen := map[string]bool{}
	for _, p := range info.Packages {
		for _, d := range info.Decls[p] {
			if l, ok := d.Decl.(*ast.LinkDecl); ok && !seen[l.Lib] {
				seen[l.Lib] = true
				libs = append(libs, l.Lib)
			}
		}
	}
	return libs
}

// signatureC renders the C function header of an instance.
func (g *Gen) signatureC(inst *fnInst) string {
	return g.signatureCWith(inst, g.inlineAttrC(inst))
}

// signatureCWith is signatureC with attr in place of inlineAttrC's
// attribute: the LLVM backend's C entry of an IR definition writes its
// own (entrySignatureC).
func (g *Gen) signatureCWith(inst *fnInst, attr string) string {
	sig := inst.sig
	var sb strings.Builder
	if isNever(sig.Result) {
		// So that what follows a call is not compiled, nor warned
		// about, as if the call came back.
		sb.WriteString("__attribute__((noreturn)) ")
	}
	if !inst.external {
		sb.WriteString("static ")
	}
	sb.WriteString(attr)
	if inst.fn != nil && inst.fn.Decl != nil {
		sb.WriteString(sectionAttrC(inst.fn.Decl.Attrs))
	}
	if inst.fn != nil {
		sb.WriteString(g.cpuTargetC(inst))
	}
	fmt.Fprintf(&sb, "%s %s(", g.resultCTypeOf(inst), inst.name)
	var params []string
	if g.resultByPtr(inst) {
		// The caller's slot for the result, which nothing else the
		// call reaches points at (conv.go, resultByPtr).
		params = append(params, fmt.Sprintf("%s *restrict r_out", g.cType(sig.Result)))
	}
	// A large borrowed parameter is the address of the caller's value,
	// which nothing writes during the call (conv.go): restrict.
	ctype := func(p *types.Param) string {
		if g.byPtr(inst, p) {
			return g.cType(p.Type) + " *restrict"
		}
		return g.paramCType(p)
	}
	if sig.Recv != nil {
		params = append(params, fmt.Sprintf("%s self", ctype(sig.Recv)))
	}
	for _, p := range sig.Params {
		params = append(params, fmt.Sprintf("%s p_%s", ctype(p), sanitize(p.Name)))
	}
	if len(params) == 0 {
		sb.WriteString("void")
	}
	sb.WriteString(strings.Join(params, ", "))
	sb.WriteString(")")
	return sb.String()
}

// leafSink, when set by a test, is told each function emitted without
// a stack check and the stack it was allowed.
var leafSink func(name string, need int)

// inlineAttrC spells @inline and @cold for the C compiler (SYNTAX §16).
// @inline is always_inline where the C compiler optimises (DX_INLINE,
// deox.h) and the hint alone at -O0, where inlining would sum every
// call's locals into the caller's frame; a function that reaches itself cannot be inlined into itself, and
// there the attribute is the hint `inline` only. @cold keeps the
// function out of line and out of the way of the hot code; @noinline
// only keeps it out of line. A function with a unit of its own (external)
// keeps those two: what is called in its unit, the main package's
// included under a -profile build, may be inlined there by the C
// compiler as any other. It takes no `inline`, which in C changes an
// external definition's linkage; an @inline function is never external.
func (g *Gen) inlineAttrC(inst *fnInst) string {
	switch {
	case g.ll == nil && g.isProgramMain(inst.fn):
		// Called once, from the runtime's static task entry in the
		// same unit, so a C compiler folds it in there (clang does at
		// -O2, exported or not, and the linker then strips the unused
		// copy): a release panic's trace would have no frame of the
		// program to name. Out of line it costs one call. Under the
		// LLVM backend this is the C entry of the IR definition, which
		// keeps its own frame: the entry is better folded away.
		return "__attribute__((noinline)) "
	case inst.fn == nil:
		return ""
	case inst.fn.Builtin && (strings.HasPrefix(inst.name, "dxf_Simd_") || strings.HasPrefix(inst.name, "dxf_Mask_")):
		// A lane operation is its caller's code at every level: out of
		// line it is compiled without the caller's @cpu features, and
		// in a kernel on the wide registers its SSE instructions would
		// run between the 256-bit ones (#971).
		return "DX_INLINE_KERNEL "
	case inst.fn.Builtin && (builtinKey(inst) == "sync.Mutex.lock" || builtinKey(inst) == "sync.Mutex.get"):
		// The lock taken around f, with the held list's push and pop
		// (#2105): folded into its caller, as gcc did with the body
		// before the list made it larger. Out of line it cost the
		// caller's closure its inlining, and a call that ends a function
		// became a jump, which took that function's frame out of a task
		// dump (TestTaskDump's locker).
		return "DX_INLINE "
	case fnAttr(inst.fn, "cold"):
		return "__attribute__((cold, noinline)) "
	case fnAttr(inst.fn, "noinline"):
		return "__attribute__((noinline)) "
	case inst.external:
		return ""
	case fnAttr(inst.fn, "inline") && g.recursive(inst.fn):
		return "inline "
	case fnAttr(inst.fn, "inline") && g.cpuHelper(inst.fn):
		return "DX_INLINE_KERNEL "
	case fnAttr(inst.fn, "inline"):
		return "DX_INLINE "
	}
	return ""
}

// structAttrC is what @packed and @align(n) ask of a @c struct, as C
// spells it (docs/freestanding.md).
func structAttrC(n *types.Named) string {
	o := n.Origin()
	var attrs []string
	if o.Attrs["packed"] {
		attrs = append(attrs, "packed")
	}
	if o.Align > 0 {
		attrs = append(attrs, fmt.Sprintf("aligned(%d)", o.Align))
	}
	if len(attrs) == 0 {
		return ""
	}
	return " __attribute__((" + strings.Join(attrs, ", ") + "))"
}

// isProgramMain reports whether f is the main function of the main
// package.
func (g *Gen) isProgramMain(f *types.Func) bool {
	return f != nil && f.Recv == nil && f.Name() == "main" && g.main != nil && f.Pkg == g.main
}

// emitFunc generates the body of an instance.
func (g *Gen) emitFunc(inst *fnInst) {
	if inst.fn.Extern != "" || g.emitREPLFunc(inst) {
		return
	}
	if g.bridge && g.llEligible(inst.fn) {
		g.ll.emitFunc(inst)
		if !g.jsGlue(inst.fn) {
			return
		}
		// Glue has a C body too, for its C callers (jsGlue).
	}
	if inst.fn.Builtin || inst.fn.Decl == nil || inst.fn.Decl.Body == nil {
		g.emitBuiltin(inst)
		return
	}
	fs := newFnState(inst)
	fs.ptrParams = true
	fs.outSlot = g.resultByPtr(inst)
	fs.noPanic = g.noPanicFn(inst.fn)
	fs.noCheck = fs.noPanic || g.uncheckedLeaf(inst)
	fs.scrub = g.scrubs(inst)
	fs.ctSink = g.isCtTest(inst.fn)
	fs.parks = g.mayPark(inst.fn)
	if fs.noCheck && !fs.noPanic && leafSink != nil {
		need, _ := g.leafNeed(inst.fn)
		leafSink(inst.name, need)
	}
	g.fn = fs
	d := inst.fn.Decl
	if g.debug {
		g.begin(fs, g.fileOf(d), d.Pos())
	}
	fs.srcFile = g.fileOf(d)
	sig := inst.sig
	fs.retType = sig.Result
	if !fs.noCheck {
		// What a deferred statement reads lives in the frame, where
		// the handler finds it; a function that does not unwind has
		// no handler (leaf.go).
		fs.frameVars = g.deferVars(d.Body)
	}
	g.pushScope(false, "")
	// Parameters become locals: own parameters carry drop flags, mut
	// parameters are pointers, borrows are plain.
	if sig.Recv != nil {
		v := g.info.Defs[d.Receiver]
		if v != nil {
			cv := g.declareParam(v, "self", sig.Recv)
			// Inside a type's own drop method, the receiver's fields are
			// dropped at the end, not the receiver through its method.
			if d.Name == "drop" && cv != nil {
				cv.structural = true
			}
		}
	}
	for i, p := range sig.Params {
		v := g.info.Defs[d.Params[i]]
		if v != nil {
			g.declareParam(v, "p_"+sanitize(p.Name), p)
		}
	}
	g.genBlockStmts(d.Body.Stmts)
	if endsWithReturn(d.Body) {
		// Nothing falls through; drop the scope without its cleanups.
		g.fn.scopes = g.fn.scopes[:len(g.fn.scopes)-1]
	} else {
		// Leaving by the end: the cleanups are the closing brace's.
		g.at(d.Body.End)
		g.popScope()
		g.w("@POP@")
		if g.fn.parks {
			g.w("DX_NO_SIBCALL();")
		}
		g.endOfValueFn(sig)
	}
	g.fn = nil
	if mask := g.fxMask(inst.fn); fs.noPanic || mask != 0 || g.fxBounded(inst.fn) || fs.scrub {
		// A body behind an entry: for the check of a @nopanic chain's
		// stack (nopanic.go), for the sanitizer's push of the effects
		// (effects.go), for the scrub of the stack a function that
		// holds secrets used (scrub.go), or for more than one.
		header := g.signatureC(inst)
		suffix, need := "_fx", 0
		switch {
		case fs.noPanic:
			suffix, need = "_np", g.noPanicNeed(inst.fn, inst.binds)
			// What framesplit holds the measured tree to (nopanic.go),
			// in its own line's form, counted for the unit's first line.
			fs.prologue = framesplit.NeedLineC(need, g.noPanicDepth(inst.fn)) + "\n" + fs.prologue
			g.npMarked++
		case mask == 0 && !g.fxBounded(inst.fn):
			suffix = "_sb"
		}
		body := bodyHeader(header, inst, suffix)
		fmt.Fprintf(&g.protos, "%s;\n", body)
		g.funcs.WriteString(g.cpuBody(inst, body, g.assemble(body, fs, inst.name)))
		if fs.scrub && suffix != "_sb" {
			// Both: NAME_sb is the other entry, which a function that
			// holds secrets calls, and the one under the name scrubs
			// around it (scrub.go).
			inner := bodyHeader(header, inst, "_sb")
			fmt.Fprintf(&g.protos, "%s;\n", inner)
			g.funcs.WriteString(g.entryC(inst, inner, suffix, need, mask, false))
			suffix, need, mask = "_sb", 0, 0
		}
		g.funcs.WriteString(g.entryC(inst, header, suffix, need, mask, fs.scrub))
		if fs.noPanic && g.noPanicApart(inst.fn) {
			// What a recursive body of the set calls it by (nopanic.go),
			// after the entry, which takes g.fxPre; unused where no such
			// body calls it in this unit.
			ni := bodyHeader(g.signatureCWith(inst, "__attribute__((noinline, unused)) "), inst, "_ni")
			fmt.Fprintf(&g.protos, "%s;\n", ni)
			g.funcs.WriteString(g.entryC(inst, ni, "_np", 0, 0, false))
		}
		if fs.noPanic && g.info.AsmUnchecked[inst.fn] {
			// sym(f.unchecked): the entry assembly calls on a stack it
			// accounts for itself, the bound not checked against the
			// limit of the stack it runs on (checker/asmfunc.go, #2447).
			if fs.scrub {
				g.errorf("%s: %s holds secrets and its stack is scrubbed around its body, which sym(%s.unchecked) would step past: name its usual entry, sym(%s)", g.fileOf(inst.fn.Decl), inst.fn.Name(), inst.fn.Name(), inst.fn.Name())
				return
			}
			unchecked := strings.Replace(header, inst.name+"(", inst.name+"_unchecked(", 1)
			fmt.Fprintf(&g.protos, "%s;\n", unchecked)
			g.funcs.WriteString(g.entryC(inst, unchecked, suffix, 0, mask, false))
		}
		return
	}
	fs.prologue = g.replSlot(inst)
	header := g.signatureC(inst)
	g.funcs.WriteString(g.clonesBody(inst, header, g.cpuBody(inst, header, g.assemble(header, fs, inst.name))))
}

// endOfValueFn closes the body of a function that has a result and
// does not end in a return statement. The checker has shown that every
// path returns or never comes back (a match or a loop the control never
// leaves, a call that does not return), which the C
// compiler cannot see: it would warn of a missing return and compile
// the fall-through as if it could happen. A trap says it cannot, and
// stops the program if the checker was wrong.
func (g *Gen) endOfValueFn(sig *types.Signature) {
	if sig.Result != nil && isUnit(sig.Result) {
		// The one result a body may fall off its end with.
		g.w("return (dx_unit_){ 0 };")
		return
	}
	if g.resultCType(sig) != "void" || isNever(sig.Result) {
		g.w("__builtin_trap();")
	}
}

// mayPark says whether fn is not known never to park the task: its
// effects, inferred over its package's call graph, do not keep NoBlock
// (#2182). Such a function keeps its frame under the calls it ends with
// (DX_NO_SIBCALL, and "disable-tail-calls" on IR), so that a task
// parked under it has its frame for a task dump and a profile to name.
func (g *Gen) mayPark(fn *types.Func) bool {
	if fn != nil && g.recursive(fn) {
		// A function that calls itself, directly or through others,
		// keeps its jumps: a loop written as tail recursion around a
		// receive runs as long as values come, and is on the stack
		// once, which is all a dump needs (SPEC §10).
		return false
	}
	return fn == nil || g.info.Effects[fn]&checker.NoBlock == 0 || g.callsUnknown(fn)
}

// callsUnknown says whether fn's body calls a function value, an
// interface's method or a function a type parameter's bound names:
// the effects of what those reach are the caller's to know, so fn may
// keep NoBlock and still park through them (#2187's review).
func (g *Gen) callsUnknown(fn *types.Func) bool {
	if fn.Decl == nil || fn.Decl.Body == nil {
		return false
	}
	found := false
	walkNodes(fn.Decl.Body, func(n any) {
		if c, ok := n.(*ast.CallExpr); ok && !found {
			if ci := g.info.Calls[c]; ci != nil && (ci.Kind == checker.CallValue || ci.Dynamic || ci.Static != nil) {
				found = true
			}
		}
	})
	return found
}

func endsWithReturn(b *ast.Block) bool {
	if len(b.Stmts) == 0 {
		return false
	}
	_, ok := b.Stmts[len(b.Stmts)-1].(*ast.ReturnStmt)
	return ok
}

func (g *Gen) declareParam(v *types.Var, cname string, p *types.Param) *cvar {
	cv := &cvar{v: v, name: cname, typ: g.subst(v.Type)}
	switch p.Mode {
	case ast.Mut:
		cv.ptr = true
		if g.fn.frameVars[v] {
			// A deferred statement mentions it: the address goes in
			// the frame, where the handler finds it, as a match mut
			// binding's does.
			cv.inFrame = true
			cv.name = g.frameSlot(g.cType(cv.typ)+" *", cname)
			g.w("%s = %s;", cv.name, cname)
		}
	case ast.Borrow:
		// A large borrowed value arrives by address and is read
		// through it (conv.go); one that a deferred statement
		// mentions is copied into the frame below, as before.
		if g.fn.ptrParams && g.byPtr(g.fn.inst, p) {
			if g.fn.frameVars[v] {
				cv.inFrame = true
				cv.name = g.frameSlot(g.cType(cv.typ), cname)
				g.w("%s = *%s;", cv.name, cname)
			} else {
				cv.ptr = true
			}
		}
	case ast.Own:
		if !isTrivial(cv.typ) {
			// Owned: moved into the frame so the panic handler can drop it.
			// One that holds a secret arrives by address, from a
			// temporary of the caller's, which the caller wipes once
			// the call has returned (conv.go, byPtr).
			src := cname
			if g.fn.ptrParams && g.byPtr(g.fn.inst, p) {
				src = "*" + cname
			}
			cv.inFrame = true
			cv.name = g.frameSlot(g.cType(cv.typ), cname)
			cv.owned = true
			cv.live = g.frameSlot("bool", cname+"_live")
			g.w("%s = %s; %s = 1;", cv.name, src, cv.live)
			g.addCleanup(cleanup{v: cv})
		}
	}
	if p.Mode == ast.Own && !(g.fn.ptrParams && g.byPtr(g.fn.inst, p)) && wipesPassedCopy(cv.typ) {
		// A large owned aggregate that holds a secret, taken by value,
		// a generic's at a struct of secrets: the C ABI's copy of it,
		// in the caller's argument area, is wiped where the function
		// ends; clang 23 kept it at -O2 (#1725). A borrowed one arrives
		// by address where the function takes parameters so (byPtr),
		// and a closure wipes its own (genClosure); where it does not,
		// the LLVM backend's C and a kernel's CPU clones, a wipe per
		// call cost ML-KEM and ML-DSA's lane kernels 1.2 to 1.9 per
		// cent under LLVM, and their copies are left to the scrub.
		g.addLentWipe(cname, cv.typ)
	}
	if !cv.inFrame && !cv.ptr && g.fn.frameVars[v] {
		// A deferred statement mentions it: keep a copy in the frame.
		cv.inFrame = true
		cv.name = g.frameSlot(g.cType(cv.typ), cname)
		g.w("%s = %s;", cv.name, cname)
	}
	g.fn.vars[v] = cv
	return cv
}

// OneArchiveSymbol is the symbol every library defines so that a link
// of two deox static libraries into one program, which fails, names
// its cause (#2274, SPEC §9).
const OneArchiveSymbol = "deox_one_c_archive_per_program_build_the_others_c_shared"

// emitLibEntry writes a library's entry in place of main
// (docs/mobile.md): dx_lib_inits, which the runtime runs as a task on
// the first call into the library, before the call itself.
func (g *Gen) emitLibEntry(out *strings.Builder) {
	// A symbol every library defines and nothing reads: a program that
	// links two deox static libraries, which it cannot (each carries
	// the runtime and an entry of its own, #2274), is told why by the
	// linker, which names it among the symbols defined twice. A shared
	// library's version script keeps it local, so two of those load.
	fmt.Fprintf(out, "\n__attribute__((used)) const char %s[] = \"a program links at most one deox c-archive\";\n", OneArchiveSymbol)
	g.emitInits(out)
	out.WriteString("\nvoid dx_lib_inits(void) {\n")
	g.callInits(out)
	out.WriteString("}\n")
}

// emitMain writes the C entry point: the main function runs as the first
// task of the scheduler, and its Result decides the exit code.
func (g *Gen) emitMain(out *strings.Builder, mainFn *types.Func) {
	if g.info.Library {
		g.emitLibEntry(out)
		return
	}
	inst := g.fnInsts[g.instKey(mainFn, nil)]
	g.emitInits(out)
	if g.info.Target.FreeRuntime() {
		// No main and no scheduler: the host calls dx_start, on its own
		// stack, and a main that returns an error panics with it. The
		// cycles main leaves are collected before dx_start returns, as
		// a hosted main task's end collects them (#2047); a WebAssembly
		// build's main task runs dx_start too.
		out.WriteString("\nvoid dx_start(void) {\n")
		g.callInits(out)
		if mainFn.Sig.Result == nil {
			fmt.Fprintf(out, "\t%s();\n\tdx_collect_end();\n}\n", inst.name)
			return
		}
		rt := g.cType(mainFn.Sig.Result)
		fmt.Fprintf(out, "\t%s r = %s();\n\tif (r.tag == 1) {\n", rt, inst.name)
		if rn, ok := mainFn.Sig.Result.(*types.Named); ok && rn.Origin() == g.resultType {
			if en, ok := rn.Args[1].(*types.Named); ok && en.Origin() == g.errorType {
				out.WriteString("\t\tdx_panic(r.u.v_Err._0.vt->m_message(r.u.v_Err._0.box));\n")
			}
		}
		out.WriteString("\t\tdx_panic_cstr(\"main returned an error\");\n\t}\n\tdx_collect_end();\n}\n")
		return
	}
	out.WriteString("\nstatic void dx_main_task(void *arg) {\n\t(void)arg;\n")
	g.callInits(out)
	if mainFn.Sig.Result == nil {
		fmt.Fprintf(out, "\t%s();\n}\n", inst.name)
	} else {
		rt := g.cType(mainFn.Sig.Result)
		fmt.Fprintf(out, "\t%s r = %s();\n\tif (r.tag == 1) {\n", rt, inst.name)
		if rn, ok := mainFn.Sig.Result.(*types.Named); ok && rn.Origin() == g.resultType {
			if en, ok := rn.Args[1].(*types.Named); ok && en.Origin() == g.errorType {
				out.WriteString("\t\tdx_string m = r.u.v_Err._0.vt->m_message(r.u.v_Err._0.box);\n\t\tfflush(stdout);\n\t\tfprintf(stderr, \"error: %.*s\\n\", (int)m.len, dx_str_data(m));\n")
			} else {
				out.WriteString("\t\tfflush(stdout);\n\t\tfprintf(stderr, \"error\\n\");\n")
			}
		}
		out.WriteString("\t\tdx_exit_code = 1;\n\t}\n}\n")
	}
	out.WriteString("\nint main(int argc, char **argv) {\n\tdx_init(argc, argv);\n\tdx_run(dx_main_task, NULL);\n}\n")
}

// ---------------------------------------------------------------------------
// Equality and hashing

// eqFn returns a function `bool f(const T *a, const T *b)` for a type the
// checker found equatable.
func (g *Gen) eqFn(t types.Type) string {
	key := "eq:" + g.typeKey(t)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxh_eq_" + g.mangle(t))
	g.helpers[key] = name
	ct := g.cType(t)
	fmt.Fprintf(&g.protos, "static bool %s(%s const *a, %s const *b);\n", name, ct, ct)
	var sb strings.Builder
	fmt.Fprintf(&sb, "static bool %s(%s const *a, %s const *b) {\n", name, ct, ct)
	sb.WriteString("\treturn " + g.eqExpr(t, "(*a)", "(*b)") + ";\n}\n\n")
	g.funcs.WriteString(sb.String())
	return name
}

// cmpFn returns the name of a helper that orders two values of a type:
// negative, zero or positive. A type's compare() method decides when it
// has one; a struct, an enum or a tuple that the checker found ordered
// without one is compared field by field (derivedCmpFn). It is empty for
// any other type.
func (g *Gen) cmpFn(t types.Type) string {
	n, ok := t.(*types.Named)
	if !ok {
		if _, ok := t.(*types.Tuple); ok {
			return g.derivedCmpFn(t)
		}
		return ""
	}
	f := n.Method("compare")
	if f == nil {
		switch n.Underlying().(type) {
		case *types.Struct, *types.Enum, *types.Tuple:
			return g.derivedCmpFn(t)
		}
		return ""
	}
	key := "cmp:" + g.typeKey(t)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxh_cmp_" + g.mangle(t))
	g.helpers[key] = name
	ct := g.cType(t)
	inst := g.methodInstance(n, "compare", f, nil)
	fmt.Fprintf(&g.protos, "static int64_t %s(%s const *a, %s const *b);\n", name, ct, ct)
	fmt.Fprintf(&g.funcs, "static int64_t %s(%s const *a, %s const *b) {\n\treturn (int64_t)%s((*a), (*b));\n}\n\n", name, ct, ct, g.entryV(inst))
	return name
}

// derivedCmpFn returns a helper ordering two values of a struct, an
// enum or a tuple with no compare() of its own: field by field in
// declaration order, the first that differs deciding, and an enum by its
// variant's place in the declaration before its payload (SPEC §3).
func (g *Gen) derivedCmpFn(t types.Type) string {
	key := "cmp:" + g.typeKey(t)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxh_cmp_" + g.mangle(t))
	g.helpers[key] = name
	ct := g.cType(t)
	fmt.Fprintf(&g.protos, "static int64_t %s(%s const *a, %s const *b);\n", name, ct, ct)
	var sb strings.Builder
	fmt.Fprintf(&sb, "static int64_t %s(%s const *a, %s const *b) {\n\tint64_t r_ = 0;\n", name, ct, ct)
	field := func(ft types.Type, path string) {
		fmt.Fprintf(&sb, "\tr_ = %s; if (r_ != 0) return r_;\n", g.cmpExpr(ft, "(*a)"+path, "(*b)"+path))
	}
	switch u := types.Underlying(t).(type) {
	case *types.Tuple:
		for i, e := range u.Elems {
			field(e, fmt.Sprintf("._%d", i))
		}
	case *types.Struct:
		for _, f := range u.Fields {
			field(g.fieldT(t, f.Type), "."+fieldC(f.Name))
		}
	case *types.Enum:
		if n, ok := t.(*types.Named); ok && g.optionType != nil && n.Origin() == g.optionType {
			// An Option orders None first, as Rust's and Swift's do,
			// whatever the prelude's order of its variants (SPEC §3).
			none := 0
			for _, v := range u.Variants {
				if v.Name == "None" {
					none = v.Index
				}
			}
			fmt.Fprintf(&sb, "\tif (a->tag != b->tag) return a->tag == %d ? -1 : 1;\n\tswitch (a->tag) {\n", none)
		} else {
			sb.WriteString("\tif (a->tag != b->tag) return (a->tag > b->tag) - (a->tag < b->tag);\n\tswitch (a->tag) {\n")
		}
		for _, v := range u.Variants {
			if len(v.Fields) == 0 {
				continue
			}
			fmt.Fprintf(&sb, "\tcase %d:\n", v.Index)
			for i, f := range v.Fields {
				field(g.fieldT(t, f.Type), fmt.Sprintf(".u.%s.%s", variantC(v.Name), fieldName(f, i)))
			}
			sb.WriteString("\t\tbreak;\n")
		}
		sb.WriteString("\tdefault: break;\n\t}\n")
	}
	sb.WriteString("\treturn r_;\n}\n\n")
	g.funcs.WriteString(sb.String())
	return name
}

// cmpExpr returns a C expression ordering two lvalues of type t, a field
// of a type that derives its order: negative, zero or positive.
func (g *Gen) cmpExpr(t types.Type, a, b string) string {
	if c, ok := t.(*cellT); ok {
		return g.cmpExpr(c.elem, "("+a+")->val", "("+b+")->val")
	}
	if fn := g.cmpFn(t); fn != "" {
		return fmt.Sprintf("%s(&%s, &%s)", fn, a, b)
	}
	x, ok := types.Underlying(t).(*types.Basic)
	if !ok {
		g.unsupported("ordering values of type " + t.String())
		return "0"
	}
	switch {
	case x.Kind == types.String || x.Kind == types.Bytes:
		return fmt.Sprintf("(int64_t)dx_str_cmp(%s, %s)", a, b)
	case x.IsHalf():
		return fmt.Sprintf("(int64_t)((dx_%s_to_f32(%s) > dx_%s_to_f32(%s)) - (dx_%s_to_f32(%s) < dx_%s_to_f32(%s)))", x.Name, a, x.Name, b, x.Name, a, x.Name, b)
	case wideKind(x) != "":
		return fmt.Sprintf("(int64_t)dx_%s_cmp(%s, %s)", wideKind(x), a, b)
	}
	return fmt.Sprintf("(int64_t)((%s > %s) - (%s < %s))", a, b, a, b)
}

// eqExpr returns a C expression comparing two lvalues of type t.
func (g *Gen) eqExpr(t types.Type, a, b string) string {
	switch x := t.(type) {
	case *cellT:
		// Out of line: the value inside may hold this type again.
		return fmt.Sprintf("%s(&(%s)->val, &(%s)->val)", g.eqFn(x.elem), a, b)
	case *types.Basic:
		if x.Kind == types.String || x.Kind == types.Bytes {
			return fmt.Sprintf("dx_str_eq(%s, %s)", a, b)
		}
		if x.IsHalf() {
			return fmt.Sprintf("(dx_%s_to_f32(%s) == dx_%s_to_f32(%s))", x.Name, a, x.Name, b)
		}
		if k := wideKind(x); k != "" {
			return fmt.Sprintf("(dx_%s_cmp(%s, %s) == 0)", k, a, b)
		}
		return fmt.Sprintf("(%s == %s)", a, b)
	case *types.Ptr:
		return fmt.Sprintf("(%s == %s)", a, b)
	case *types.Tuple:
		if len(x.Elems) == 0 {
			return "true"
		}
		var parts []string
		for i, e := range x.Elems {
			parts = append(parts, g.eqExpr(e, fmt.Sprintf("%s._%d", a, i), fmt.Sprintf("%s._%d", b, i)))
		}
		return "(" + strings.Join(parts, " && ") + ")"
	case *types.Array:
		return fmt.Sprintf("({ bool r_ = true; for (dx_size i_ = 0; i_ < %d && r_; i_++) r_ = %s; r_; })", x.Len, g.eqExpr(x.Elem, a+".a[i_]", b+".a[i_]"))
	case *types.Named:
		if f := x.Method("equals"); f != nil {
			inst := g.methodInstance(x, "equals", f, nil)
			return fmt.Sprintf("%s(%s, %s)", g.entryV(inst), a, b)
		}
		if g.listType != nil && x.Origin() == g.listType && len(x.Args) == 1 {
			eq := g.eqFn(g.subst(x.Args[0]))
			return fmt.Sprintf("({ bool lr_ = %s.len == %s.len; for (dx_size li_ = 0; lr_ && li_ < %s.len; li_++) lr_ = %s(&%s.items[li_], &%s.items[li_]); lr_; })", a, b, a, eq, a, b)
		}
		switch u := x.Underlying().(type) {
		case *types.Struct:
			if len(u.Fields) == 0 {
				return "true"
			}
			var parts []string
			for _, f := range u.Fields {
				parts = append(parts, g.eqExpr(g.fieldT(x, f.Type), a+"."+fieldC(f.Name), b+"."+fieldC(f.Name)))
			}
			return "(" + strings.Join(parts, " && ") + ")"
		case *types.Enum:
			if pt, ok := g.optNiche(x); ok {
				return fmt.Sprintf("(%s ? %s : (%s && %s))", g.optIsNone(x, a), g.optIsNone(x, b), g.optIsSome(x, b), g.eqExpr(pt, a, b))
			}
			var sb strings.Builder
			fmt.Fprintf(&sb, "({ bool r_ = %s.tag == %s.tag; if (r_) switch (%s.tag) {", a, b, a)
			for _, v := range u.Variants {
				if len(v.Fields) == 0 {
					continue
				}
				fmt.Fprintf(&sb, " case %d:", v.Index)
				for i, f := range v.Fields {
					p := fmt.Sprintf(".u.%s.%s", variantC(v.Name), fieldName(f, i))
					fmt.Fprintf(&sb, " r_ = r_ && %s;", g.eqExpr(g.fieldT(x, f.Type), a+p, b+p))
				}
				sb.WriteString(" break;")
			}
			sb.WriteString(" default: break; } r_; })")
			return sb.String()
		case *types.Tuple, *types.Array, *types.Named, *types.Basic:
			// A named type without equals() compares as what it is
			// declared over.
			return g.eqExpr(u, a, b)
		}
	}
	g.unsupported("comparing values of type " + t.String())
	return "false"
}

// hashFn returns a function `uint64_t f(const T *v)`.
func (g *Gen) hashFn(t types.Type) string {
	key := "hash:" + g.typeKey(t)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxh_hash_" + g.mangle(t))
	g.helpers[key] = name
	ct := g.cType(t)
	fmt.Fprintf(&g.protos, "static uint64_t %s(%s const *v);\n", name, ct)
	var sb strings.Builder
	// The keyed hashes of the runtime (deox.h). A key that is one word
	// or one string takes the short way; any other is fed to the
	// hasher h as words.
	fmt.Fprintf(&sb, "static uint64_t %s(%s const *v) {\n", name, ct)
	switch hashShape(t) {
	case hashWord:
		sb.WriteString("\treturn dx_hash_u64((uint64_t)(*v));\n}\n\n")
	case hashFloat:
		// By its canonical bits: 0.0 and -0.0 are one key (dx_float_bits).
		fb, _ := types.Underlying(t).(*types.Basic)
		fmt.Fprintf(&sb, "\treturn dx_hash_u64(dx_float_bits(%s));\n}\n\n", toF64(fb, "(*v)"))
	case hashString:
		sb.WriteString("\treturn dx_hash_str(dx_str_data(*v), (*v).len);\n}\n\n")
	default:
		sb.WriteString("\tdx_hasher h;\n\tdx_hash_init(&h);\n")
		g.hashBody(&sb, t, "(*v)")
		sb.WriteString("\treturn dx_hash_finish(&h);\n}\n\n")
	}
	g.funcs.WriteString(sb.String())
	return name
}

// The shapes of key that have a hash of their own.
const (
	hashWords  = iota // anything else: a sequence of words
	hashWord          // an integer of 64 bits or fewer, a bool, a rune, a raw pointer
	hashFloat         // a float, hashed by its bits as a double
	hashString        // a string or bytes
)

// hashShape classifies a key type, looking through a named type over
// a basic one (`type Port = u16`) that has no hash method of its own.
func hashShape(t types.Type) int {
	switch x := t.(type) {
	case *types.Basic:
		switch {
		case x.Kind == types.String || x.Kind == types.Bytes:
			return hashString
		case x.IsFloat():
			return hashFloat
		case x.Kind == types.I128 || x.Kind == types.U128:
			return hashWords
		}
		return hashWord
	case *types.Ptr:
		return hashWord
	case *types.Named:
		if x.Method("hash") != nil {
			return hashWords
		}
		if b, ok := x.Underlying().(*types.Basic); ok {
			return hashShape(b)
		}
	}
	return hashWords
}

// hashBody feeds the lvalue path to the hasher h, field by field, as
// the words that say what the value is and nothing else's (deox.h): a
// scalar is one word, a string its length and its bytes, an enum its
// tag and then the payload of that variant.
func (g *Gen) hashBody(sb *strings.Builder, t types.Type, path string) {
	mix := func(expr string) {
		fmt.Fprintf(sb, "\tdx_hash_word(&h, (uint64_t)(%s));\n", expr)
	}
	switch x := t.(type) {
	case *cellT:
		// Out of line: the value inside may hold this type again.
		fmt.Fprintf(sb, "\tdx_hash_word(&h, %s(&(%s)->val));\n", g.hashFn(x.elem), path)
	case *types.Basic:
		switch {
		case x.Kind == types.String || x.Kind == types.Bytes:
			fmt.Fprintf(sb, "\tdx_hash_bytes(&h, dx_str_data(%s), %s.len);\n", path, path)
		case x.IsFloat():
			fmt.Fprintf(sb, "\tdx_hash_word(&h, dx_float_bits(%s));\n", toF64(x, path))
		case x.Kind == types.I128 || x.Kind == types.U128:
			// Both halves: one word would make every pair of keys that
			// differ above bit 63 collide.
			k := wideKind(x)
			mix(fmt.Sprintf("dx_%s_lo(%s)", k, path))
			mix(fmt.Sprintf("dx_%s_hi(%s)", k, path))
		default:
			mix(path)
		}
	case *types.Ptr:
		mix("(uintptr_t)" + path)
	case *types.Tuple:
		for i, e := range x.Elems {
			g.hashBody(sb, e, fmt.Sprintf("%s._%d", path, i))
		}
	case *types.Array:
		fmt.Fprintf(sb, "\tfor (dx_size j_ = 0; j_ < %d; j_++) {\n", x.Len)
		g.hashBody(sb, x.Elem, path+".a[j_]")
		sb.WriteString("\t}\n")
	case *types.Named:
		if f := x.Method("hash"); f != nil {
			inst := g.methodInstance(x, "hash", f, nil)
			mix(fmt.Sprintf("%s(%s)", g.entryV(inst), path))
			return
		}
		switch u := x.Underlying().(type) {
		case *types.Struct:
			for _, f := range u.Fields {
				g.hashBody(sb, g.fieldT(x, f.Type), path+"."+fieldC(f.Name))
			}
		case *types.Enum:
			if pt, ok := g.optNiche(x); ok {
				mix(g.optIsNone(x, path))
				fmt.Fprintf(sb, "\tif %s {\n", g.optIsSome(x, path))
				g.hashBody(sb, pt, path)
				sb.WriteString("\t}\n")
				return
			}
			mix(path + ".tag")
			fmt.Fprintf(sb, "\tswitch (%s.tag) {\n", path)
			for _, v := range u.Variants {
				if len(v.Fields) == 0 {
					continue
				}
				fmt.Fprintf(sb, "\tcase %d:\n", v.Index)
				for i, f := range v.Fields {
					g.hashBody(sb, g.fieldT(x, f.Type), fmt.Sprintf("%s.u.%s.%s", path, variantC(v.Name), fieldName(f, i)))
				}
				sb.WriteString("\t\tbreak;\n")
			}
			sb.WriteString("\tdefault: break;\n\t}\n")
		case *types.Basic, *types.Tuple, *types.Array, *types.Named:
			g.hashBody(sb, u, path)
		default:
			g.unsupported("hashing values of type " + t.String())
		}
	default:
		g.unsupported("hashing values of type " + t.String())
	}
}

// ---------------------------------------------------------------------------
// Package-level values

// emitGlobals declares every package-level value as a C global and emits
// the function that initialises them in declaration order, packages in
// dependency order.
// externalGlobal is the symbol of a package-level value under separate
// compilation.
func externalGlobal(v *types.Var) string {
	return "dxe_g_" + pkgTag(v.Pkg) + "_" + sanitize(v.Name())
}

// globalVar returns the C variable of a package-level value, declaring
// it extern on first use when another unit defines it.
func (g *Gen) globalVar(v *types.Var) *cvar {
	if cv := g.globals[v]; cv != nil {
		return cv
	}
	if g.pkg == nil || v.Pkg == nil || v.Type == nil {
		return nil
	}
	cv := &cvar{v: v, name: externalGlobal(v), typ: v.Type}
	if x := g.varExport(v); x != "" {
		cv.name = x
	}
	g.globals[v] = cv
	ct := g.cType(v.Type)
	if g.staticGlobal(v) != nil && !g.valueDecl(v).Mutable {
		fmt.Fprintf(&g.pre, "extern const %s %s;\n", ct, cv.name)
		cv.readOnly(ct)
		return cv
	}
	if c := g.scalarConst(v); c != nil {
		// A copy of the constant in this unit, which the C compiler
		// folds where the extern declaration made it load.
		fmt.Fprintf(&g.pre, "static const %s %s = %s;\n", ct, cv.name, g.constInit(c))
		cv.readOnly(ct)
		return cv
	}
	fmt.Fprintf(&g.pre, "extern %s %s;\n", ct, cv.name)
	return cv
}

// readOnly makes cv the variable of a constant defined in read-only
// data: the C object is const, and generated code, which takes
// addresses and builds slices with unqualified types, reaches it
// through a pointer that drops the qualifier. Nothing stores through
// it, the checker having refused every assignment to a `let`.
func (cv *cvar) readOnly(ctype string) {
	cv.sym = cv.name
	cv.name = fmt.Sprintf("((%s *)&%s)", ctype, cv.sym)
	cv.ptr = true
}

// symbol is the C symbol of a package-level value.
func (cv *cvar) symbol() string {
	if cv.sym != "" {
		return cv.sym
	}
	return cv.name
}

// emitGlobals defines the package-level values and their initialiser:
// every package's in one unit, or the unit's own package's under
// separate compilation, where the symbols are external and the main
// unit calls each package's initialiser in dependency order.
func (g *Gen) emitGlobals() {
	var decls []*checker.DeclInfo
	for _, p := range g.info.Packages {
		if g.pkg != nil && p != g.pkg {
			continue
		}
		for _, d := range g.info.Decls[p] {
			if d.Var != nil {
				decls = append(decls, d)
			}
		}
	}
	if len(decls) == 0 && g.pkg == nil {
		return
	}
	g.initFn = "dxg_init"
	linkage := "static "
	if g.bridge {
		linkage = "" // the IR reads the globals by name
	}
	if g.pkg != nil {
		g.initFn = "dxe_init_" + pkgTag(g.pkg)
		linkage = ""
	}
	fs := newFnState(&fnInst{name: g.initFn, sig: &types.Signature{}})
	g.fn = fs
	g.pushScope(false, "")
	// Whether code of the package being initialised may have run: only
	// its own functions can name its values, and only an initialiser
	// that is not a constant can call them.
	var pkg *types.Package
	ran := false
	for _, d := range decls {
		v := d.Var
		if v.Type == nil {
			continue
		}
		if v.Pkg != pkg {
			if g.replShares(pkg) {
				g.w("}")
			}
			pkg, ran = v.Pkg, false
			if g.replShares(pkg) {
				// The package's initialiser runs once a session, in the
				// first input's unit that loads it (replGlobal).
				g.replPkgs = append(g.replPkgs, pkg)
				fmt.Fprintf(&g.vars, "static int %s;\n", replFresh(pkg))
				g.w("if (%s) {", replFresh(pkg))
			}
		}
		vd := d.Decl.(*ast.ValueDecl)
		name := g.uniqueName("dxg_" + sanitize(v.Name()))
		if g.pkg != nil {
			name = externalGlobal(v)
		}
		link, attrs := linkage, varAttrC(vd)
		if x := exportName(vd.Attrs); x != "" {
			// C reads and writes it under that name.
			name, link = x, ""
		}
		cv := &cvar{v: v, name: name, typ: v.Type}
		g.globals[v] = cv
		c := g.staticGlobal(v)
		if c == nil {
			c = g.scalarConst(v)
		}
		placed := hasAttrNamed(vd.Attrs, "section") || hasAttrNamed(vd.Attrs, "export")
		if _, scalar := types.Underlying(v.Type).(*types.Basic); c == nil && placed && scalar {
			// A placed number with a constant value, of a number type
			// or a named one (ffi.c_int, #2271): data too.
			if k := g.constGlobal(v); k != nil && (k.kind == constInt || k.kind == constFloat || k.kind == constBool) {
				c = k
			}
		}
		shared := g.replShares(v.Pkg) && !placed && exportName(vd.Attrs) == ""
		if shared && vd.Mutable {
			// Its first value is the host storage's, stored by the one
			// initialiser that runs: no unit's own data.
			c = nil
		}
		if vd.Mutable && ran && !placed {
			// An earlier initialiser may have stored into this variable,
			// and its own, running now, overwrites that as it always did.
			// A value placed or exported for its host is in the object
			// with its value, which the host may read before any
			// initialiser runs.
			c = nil
		}
		if c != nil {
			// Static data: nothing to run at start-up. A constant read
			// before its turn has its value already, where it used to
			// read as zero.
			ct, qual := g.cType(v.Type), ""
			if !vd.Mutable {
				qual = "const "
				cv.readOnly(ct)
			}
			fmt.Fprintf(&g.data, "%s%s%s %s%s = %s;\n", link, qual, ct, name, attrs, g.constInit(c))
			continue
		}
		if placed && vd.Value != nil {
			// The host may read it before dx_start runs any
			// initialiser, and an initialiser would overwrite what the
			// host stored in it.
			g.errorf("%s: %s is placed for its host with @export or @section, so its value must be in the object before any code runs, and it is not a constant: write a literal, and set the rest from code", d.File, v.Name())
		}
		if shared {
			// The value is the session's, in the host's storage, which
			// dx_repl_enter points the unit at before any initialiser.
			// The key spells the deox type, not the C one: a C type's
			// name can take a suffix in one unit and not in another
			// (uniqueName), which would give that unit storage of its
			// own, zeroed, with no initialiser to fill it.
			ct := g.cType(v.Type)
			fmt.Fprintf(&g.vars, "static %s *%s__p;\n", ct, name)
			cv.name = "(*" + name + "__p)"
			name = cv.name
			g.replGlobals = append(g.replGlobals, replGlobal{ptr: cv.name[2 : len(cv.name)-1], key: v.Pkg.Path + "." + v.Name() + "|" + v.Type.String()})
		} else {
			// Not among the forward declarations: a variable of a struct
			// type that is not complete yet is an error in ISO C when its
			// linkage is internal, and clang says so.
			if vd.Value != nil && !strings.Contains(attrs, "used") {
				// The value lives until the process exits. A static that
				// nothing reads would lose its store to the C compiler,
				// and what the initialiser allocated would leak.
				attrs += " __attribute__((used))"
			}
			fmt.Fprintf(&g.vars, "%s%s %s%s;\n", link, g.cType(v.Type), name, attrs)
		}
		if vd.Value == nil {
			continue
		}
		if g.constGlobal(v) == nil {
			ran = true
		}
		if g.debug {
			fs.file = g.absFile(d.File)
			g.at(vd.Pos())
		}
		val := g.coerce(g.genExpr(vd.Value, true), g.typeOf(vd.Value), v.Type)
		g.w("%s = %s;", name, val)
		if !vd.Mutable {
			// Every task, and every context a switch runs, can reach a
			// package-level let (SPEC §6.3), and the package holds it to
			// the end: what it holds is frozen, immortal as a constant
			// one is when it compiles, so that no copy moves a count and
			// a change to a copy copies first (#1575). The walk reaches
			// everything that counts, through refs, fields, payloads,
			// cells, lists and maps; a sync.Mutex's value and what a
			// channel carries change behind their own synchronisation,
			// and their handles are marked shared, not frozen. A let mut
			// holds only scalars (checkGlobalType).
			if fn := g.freezeFn(v.Type); fn != "" {
				g.w("%s(&%s);", fn, name)
			}
		}
		g.flushTemps()
	}
	if g.replShares(pkg) {
		g.w("}")
	}
	fs.pos = token.Pos{}
	g.fn.scopes = g.fn.scopes[:0]
	g.w("@POP@")
	g.fn = nil
	fmt.Fprintf(&g.protos, "%svoid %s(void);\n", linkage, g.initFn)
	g.funcs.WriteString(g.assemble(fmt.Sprintf("%svoid %s(void)", linkage, g.initFn), fs, g.initFn))
}

// boundaryWipes is what a carrier across the C boundary wipes once its
// call has returned (#1793): each of its own by-value copies of a value
// that holds a secret (named), and the carrier struct itself when any
// value it carried does, the result included. These copies are the
// generated code's, on the deox side of a call into C (an extern
// helper's) or on the C caller's stack (an @export or a callback's
// wrapper, which no scrub reaches); "" when nothing carried holds a
// secret, so that a plain call costs nothing.
func (g *Gen) boundaryWipes(carrier string, named map[string]types.Type, carried []types.Type) string {
	secret := false
	for _, t := range carried {
		if t != nil && types.StoresSecret(g.subst(t)) {
			secret = true
		}
	}
	if !secret {
		return ""
	}
	var names []string
	for n, t := range named {
		if types.StoresSecret(g.subst(t)) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		fmt.Fprintf(&b, " dx_ct_wipe(&%s, sizeof %s);", n, n)
	}
	fmt.Fprintf(&b, " dx_ct_wipe(&%s, sizeof %s);", carrier, carrier)
	return b.String()
}

// callbackThunk writes NAME_thunk, which dx_callback_call runs on a deox
// stack for an @export or a C callback: it calls the body, call, with
// a, the carrier, a pointer to struct ARGS. When an argument or result
// holds a secret, the body's frames, the thunk's by-value argument
// copies, its entry's result and the copy into
// a->r are left in the dead stack under the thunk, where the scrub of
// a holder's caller would reach them in deox code, and nothing does
// here: C called in, and holds no secret (#1811). So the thunk is
// a scrubbing entry, around NAME_in, which makes the call and its
// copies, all under the scrub. The carrier is the wrapper's, on the C
// side, and wiped there (boundaryWipes).
func (g *Gen) callbackThunk(name, args, call string, sig *types.Signature) {
	g.funcs.WriteString(g.thunkC(name, args, call, sig.Result, false, sig.Params...))
}

// thunkC is the C of NAME_thunk (callbackThunk): for an extern "c"
// call too, run on the system stack, whose result's copies, the C
// compiler's temporary in the thunk's frame and what the C function
// built, lie under it the same way (#1811). There, foreign, the scrub
// runs on the system stack while the mark is the running task's: the
// mark is put back as the thunk found it, or a holder of the task's
// would find one of another stack and scrub a fixed 16 KiB in place of
// its depth.
func (g *Gen) thunkC(name, args, call string, result types.Type, foreign bool, params ...*types.Param) string {
	holds := result != nil && types.StoresSecret(g.subst(result))
	for _, p := range params {
		holds = holds || types.StoresSecret(g.subst(p.Type))
	}
	if !holds {
		return fmt.Sprintf("static void %s_thunk(void *p) { struct %s *a = p; %s; }\n", name, args, call)
	}
	var out strings.Builder
	// NAME_in marks the stack under its own frame: what the body leaves
	// there, inlined into it at -O2, the result's copies among it, lies
	// deeper than the thunk's mark and its slack.
	fmt.Fprintf(&out, "__attribute__((noinline)) static void %s_in(struct %s *a) { DX_SCRUB_MARK(); %s; }\n", name, args, call)
	var sb strings.Builder
	scrubCall(&sb, name+"_in", "a", "void", "")
	if foreign {
		sb.WriteString("\tdx_scrub_low = scrub_outer_;\n")
	}
	fmt.Fprintf(&out, "static void %s_thunk(void *p) {\n\tstruct %s *a = p;\n%s}\n", name, args, sb.String())
	return out.String()
}

// canCycle is types.CanCycle with the program's interface map (#2010).
func (g *Gen) canCycle(t types.Type) bool {
	if g.ifaces == nil {
		g.ifaces = checker.IfaceImpls(g.info)
	}
	return types.CanCycle(t, g.ifaces)
}

// cyclingIface reports whether some concrete type boxed into iface can
// be part of a cycle: its values' boxes are then candidates, traced and
// released through the collector by two more slots of its method table
// (#2010). Every other interface is generated as it was.
func (g *Gen) cyclingIface(iface *types.Named) bool {
	if g.ifaces == nil {
		g.ifaces = checker.IfaceImpls(g.info)
	}
	return g.ifaces.Cycles(iface)
}

// fnCycles reports whether a function value of sig can hold a closure
// environment that is part of a cycle: traced and freed in part through
// its descriptor (#1995).
func (g *Gen) fnCycles(sig *types.Signature) bool {
	if g.ifaces == nil {
		g.ifaces = checker.IfaceImpls(g.info)
	}
	return g.ifaces.FnCycles(sig)
}

// envCollector writes a closure environment's trace and shallow drop
// (#1995) when one of its owned captures, fields of struct env named as
// given, can be part of a cycle, and returns their names; "NULL" and
// "NULL" when none can. vis is the functions' linkage ("static " or "").
// wipe says the environment holds a secret by value, wiped before it is
// freed, as its drop does (#1618).
func (g *Gen) envCollector(env string, names []string, ts []types.Type, wipe bool, vis string) (string, string) {
	pays := false
	for _, t := range ts {
		if g.canCycle(t) {
			pays = true
		}
	}
	if !pays {
		return "NULL", "NULL"
	}
	trace, shallow := env+"_trace", env+"_drop_shallow"
	fmt.Fprintf(&g.protos, "%svoid %s(void *p, void (*visit)(dx_hdr *, void *), void *ctx);\n%svoid %s(void *p);\n", vis, trace, vis, shallow)
	var tb, sb strings.Builder
	fmt.Fprintf(&tb, "%svoid %s(void *p, void (*visit)(dx_hdr *, void *), void *ctx) {\n\tstruct %s *env = p;\n", vis, trace, env)
	fmt.Fprintf(&sb, "%svoid %s(void *p) {\n\tstruct %s *env = p;\n", vis, shallow, env)
	for i, t := range ts {
		g.traceBody(&tb, t, "env->"+names[i])
		if d := g.shallowDropStmt(t, "env->"+names[i]); d != "" {
			sb.WriteString("\t" + d + "\n")
		}
	}
	tb.WriteString("\t(void)env; (void)visit; (void)ctx;\n}\n")
	if wipe {
		sb.WriteString("\tdx_rt_wipe(env, sizeof *env);\n")
	}
	sb.WriteString("\tfree(env);\n}\n")
	g.funcs.WriteString(tb.String())
	g.funcs.WriteString(sb.String())
	return trace, shallow
}

// holdsShares reports whether t holds a function value whose type is
// marked Shares, a closure that may cross tasks (#2222): itself, or an
// element, a field through a type argument, or what a List or a Map
// holds.
func holdsShares(t types.Type, seen map[*types.Named]bool) bool {
	switch x := t.(type) {
	case *types.Signature:
		return x.Shares && !x.Plain
	case *types.Tuple:
		for _, e := range x.Elems {
			if holdsShares(e, seen) {
				return true
			}
		}
	case *types.Array:
		return holdsShares(x.Elem, seen)
	case *types.Ref:
		return holdsShares(x.Elem, seen)
	case *types.Chan:
		return holdsShares(x.Elem, seen)
	case *types.Named:
		if seen[x] {
			return false
		}
		seen[x] = true
		for _, a := range x.Args {
			if holdsShares(a, seen) {
				return true
			}
		}
	}
	return false
}

// envShare writes a closure environment's share (dx_fn_desc_shared, #2222)
// for a closure that may cross tasks, shares, and returns its name:
// each capture it owns, at the pointer given, marked shared as a
// capture's walk marks it; "NULL" for any other closure, and for one
// whose captures hold nothing counted. vis is the function's linkage.
func (g *Gen) envShare(env string, ptrs []string, ts []types.Type, shares bool, vis string) string {
	if !shares {
		return "NULL"
	}
	var body strings.Builder
	for i, t := range ts {
		if fn := g.shareFn(t); fn != "" {
			fmt.Fprintf(&body, "\t%s(%s);\n", fn, ptrs[i])
		}
	}
	if body.Len() == 0 {
		return "NULL"
	}
	name := env + "_share"
	fmt.Fprintf(&g.protos, "%svoid %s(void *p);\n", vis, name)
	fmt.Fprintf(&g.funcs, "%svoid %s(void *p) {\n\tstruct %s *env = p;\n%s}\n", vis, name, env, body.String())
	return name
}

// envPtrs are the pointers an environment's share reads: &env->NAME
// for each capture it owns.
func envPtrs(names []string) []string {
	ptrs := make([]string, len(names))
	for i, n := range names {
		ptrs[i] = "&env->" + n
	}
	return ptrs
}

// offerVisit is the visitor a store's offer passes to a trace helper
// (#1992): dx_cbox_offer, or, in a program with an interface that can
// cycle, a static function of the unit that calls it (#2010). Such a
// program's trace of an interface value is an indirect call through its
// table's slot, which passes the visitor's address; -fPIE took the
// address of the runtime's function, of default visibility, through the
// GOT, and a freestanding object named _GLOBAL_OFFSET_TABLE_, which no
// host's link defines. A static one's address is PC-relative, and the
// runtime's function stays exported to the REPL's units, which link
// against the host's.
func (g *Gen) offerVisit() string {
	if g.ifaces == nil {
		g.ifaces = checker.IfaceImpls(g.info)
	}
	if !g.ifaces.AnyCycles() {
		return "dx_cbox_offer"
	}
	const name = "dxh_offer_visit"
	if _, ok := g.helpers[name]; !ok {
		g.helpers[name] = name
		fmt.Fprintf(&g.protos, "static void %s(dx_hdr *h, void *ctx);\n", name)
		fmt.Fprintf(&g.funcs, "static void %s(dx_hdr *h, void *ctx) { dx_cbox_offer(h, ctx); }\n\n", name)
	}
	return name
}

// descInit is the statement that sets the descriptor of an interface
// value's box of t allocated as b, when t is a cycle candidate, whose box
// layout has one (#2010): the uncounted one, ifaceDesc; "" for any other.
func (g *Gen) descInit(b string, t types.Type) string {
	if !g.canCycle(t) {
		return ""
	}
	return fmt.Sprintf(" %s->desc = &%s;", b, g.ifaceDesc(t))
}

// helperOrder is a test's (TestHelpersEitherOrder, #2022): 1 has newGen
// make the collector's shallow drop of every cycle-candidate type the
// program names before anything else, 2 its ordinary drop. A helper
// cached without the mode it was made in then makes the program do
// something else in one order than in the other.
var helperOrder int

// helpersFirst makes the drops of helperOrder for the program's
// candidate types, in a fixed order.
func (g *Gen) helpersFirst(order int) {
	seen := map[string]bool{}
	var ts []types.Type
	for _, t := range g.info.Types {
		if t == nil || mentionsTypeParam(t, map[types.Type]bool{}) || isTrivial(t) || !g.canCycle(t) {
			continue
		}
		k := types.KeyString(t)
		if !seen[k] {
			seen[k] = true
			ts = append(ts, t)
		}
	}
	sort.Slice(ts, func(i, j int) bool { return types.KeyString(ts[i]) < types.KeyString(ts[j]) })
	for _, t := range ts {
		if order == 1 {
			g.shallowDropStmt(t, "v")
		} else {
			g.dropStmt(t, "v")
		}
	}
}

// mentionsTypeParam reports whether t names a type parameter, which a
// helper made outside an instance cannot lay out.
func mentionsTypeParam(t types.Type, seen map[types.Type]bool) bool {
	if t == nil || seen[t] {
		return false
	}
	seen[t] = true
	switch x := t.(type) {
	case *types.TypeParam:
		return true
	case *types.Ref:
		return mentionsTypeParam(x.Elem, seen)
	case *types.Tuple:
		for _, e := range x.Elems {
			if mentionsTypeParam(e, seen) {
				return true
			}
		}
	case *types.Array:
		return mentionsTypeParam(x.Elem, seen)
	case *types.Named:
		for _, a := range x.Args {
			if mentionsTypeParam(a, seen) {
				return true
			}
		}
	}
	return false
}
