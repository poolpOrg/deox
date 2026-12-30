// Package checker resolves names and types for deox packages and
// enforces the ownership rules of SPEC.md §2: moves, borrows that stay in
// scope, explicit copies, and what may cross a task boundary.
//
// Error messages are written as instructions: what is wrong, and the edit
// that fixes it (SPEC.md §1, goal 5).
package checker

import (
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/lexer"
	"github.com/poolpOrg/deox/internal/parser"
	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// Error is a semantic error with a position.
type Error struct {
	File string
	Pos  token.Pos
	Msg  string
	Fix  *token.Fix // the change the message spells out, if it is mechanical
	// Chapter names the chapter of the reference that explains the
	// feature the error is about, docs/chapters/NAME.md, or is "".
	Chapter string
	// needs are the markers a type parameter whose bounds are being
	// inferred lacked for the check that failed (infer.go).
	needs *needs
	// keeps is the parameter the body would keep, when the check
	// failed because it is still a borrow (modes.go).
	keeps *keep
	// asks are the markers a pub function's own type parameter lacked
	// for the check that failed: the fix that writes them in its
	// brackets (pubbounds.go).
	asks *needs
}

func (e *Error) Error() string {
	if e.Chapter != "" {
		return fmt.Sprintf("%s:%s: %s; see %s", e.File, e.Pos, e.Msg, ChapterPath(e.Chapter))
	}
	return fmt.Sprintf("%s:%s: %s", e.File, e.Pos, e.Msg)
}

// ChapterPath is the path, from the repository's root, of the chapter
// of the reference called name (docs/core-and-chapters.md).
func ChapterPath(name string) string { return "docs/chapters/" + name + ".md" }

// The chapters of the reference that errors link to, by the name of
// their page under docs/chapters/.
const (
	chapterArenas  = "arenas"
	chapterUnits   = "units"
	chapterLayout  = "layout"
	chapterSecrets = "secrets"
	chapterSimd    = "simd"
	chapterKernels = "kernels"
	chapterEffects = "effects"
)

// Config configures a check.
type Config struct {
	// keepProbes, a test's, leaves the bodies checked early as they
	// were before probes (probe.go): for the tripwire's test.
	keepProbes bool
	// recheck, a test's, is given every function whose body was
	// checked, with what a check of it recorded and what a second
	// check, made after the first was undone, did (marks.go).
	recheck func(fd *funcDecl, first, second []string)
	// Session marks the REPL's session (internal/repl): its inputs are
	// the statements of one main, and a later input's let hides an
	// earlier input's, which a local of a function may not (#1479).
	Session bool
	// Synthetic, for a session, reports whether the session wrote the
	// line of a position rather than an input: a read there, its carry
	// of a value into the next input or its show of one, is not the
	// program's, and is not the read after a closure that SPEC §2.9
	// refuses (#2253).
	Synthetic func(token.Pos) bool
	// StdRoot is the directory holding the standard library packages.
	StdRoot string
	// Test selects the test build of the entry package: its _test.dx
	// files are included and its @test functions are collected
	// (SPEC §8.5).
	Test bool
	// FreestandingTests, a Go test's, makes a test build for a target
	// of the system none read the package's test files after all, which
	// no build for none does (TestFileSelectedFor, #2344): the code
	// generator's tests reach a package's kernels through them, as
	// std/crypto/aes's are (#2371).
	FreestandingTests bool
	// Overlay maps absolute file paths to contents that stand in for the
	// files on disk, for a tool that checks buffers an editor has not
	// saved. A path with no file on disk is a new file of its directory.
	Overlay map[string][]byte
	// Partial makes Check go on with what parsed of a file with syntax
	// errors, as CheckDir does for the files of a package, so a tool can
	// ask about the rest of a file that is being edited.
	Partial bool
	// Target is the platform the program is checked for: it selects the
	// platform-suffixed files and decides the @build conditions (SPEC
	// §8.5). The zero value is the host.
	Target target.Target
	// Library is a check for -buildmode=c-archive or c-shared: an
	// export's types are then what the library's C header declares,
	// and one it cannot spell is refused (SpeltInC, #2391). A program's
	// exports are its own C's or assembly's, which read deox's types.
	Library bool
	// With are the names of the build's -with flags, which
	// @build(with("NAME")) asks for (SPEC §8.5): none in a default build.
	With []string
	// IgnoreGrants leaves the allow lines of deox.mod unchecked, for a
	// tool that reports what a build uses, as deox audit does.
	IgnoreGrants bool
	// Command is the deox command the user ran, "build" or "run", for
	// a message that tells them what to run instead: check when empty.
	Command string
}

// Checker holds the state of one check run.
type Checker struct {
	// ptrCarry and litCarry are what a function's and a closure's
	// raw-pointer result carries of its operands (dangle.go, #2333).
	ptrCarry map[ast.Node]ptrSummary
	litCarry map[*ast.FuncLit]ptrSummary
	// exitNamed are the locals an onexit or onerror names, and
	// capturedVars those a closure captures: neither is bound in place
	// (settleInPlace).
	exitNamed    map[*types.Var]bool
	capturedVars map[*types.Var]bool
	// stdRootReal is cfg.StdRoot made absolute with its links resolved,
	// read once (underStd).
	stdRootReal string
	// declFiles is the file of each package-level name, which a
	// second declaration in the package names (#1863).
	declFiles map[types.Object]string
	// asBound counts the type expressions being read as a bound or a
	// claim, [S: Source], where S: Source or struct X: Source, or a
	// requirement of a fields[...] bound, fields[Source] and List[E:
	// Source], which an interface with an associated type may be; the
	// name at the top only, not its type arguments. Anywhere else a type
	// is a value's, which such an interface cannot be (assocValue).
	asBound int
	// forcedAt is the change that is making a copy as it is checked
	// (checkMutablePlaces), recorded with the copy (Info.CopyForcedAt).
	forcedAt token.Pos
	forcedOn string
	// fnPtrConvs are the functions converted to a C function pointer
	// type that declares effects, in the package being checked; its
	// effects pass checks each keeps them (fneffects.go).
	fnPtrConvs []fnPtrConv
	// lens are the consts computed as array lengths (evallen.go).
	lens     *lenState
	cfg      Config
	pkgs     map[string]*pkg
	universe *types.Scope
	// bitsDecls are the @bits structs, for their widths (bits.go).
	bitsDecls map[*types.Named]*bitsDecl
	// wireDecls are the @wire structs, for their byte forms (wire.go).
	wireDecls map[*types.Named]*wireDecl
	// mmioDecls are the @mmio structs, for their registers, and
	// mmioRecv the receivers of read() and write(v), where a register
	// may be selected (mmio.go).
	mmioDecls map[*types.Named]*mmioDecl
	mmioRecv  map[ast.Expr]bool
	// fieldNarrow is the type f.get(v) has in the arm of a match type
	// being checked, for each handle f (reflect.go).
	fieldNarrow map[*types.Var]types.Type
	// trapIdents name the prelude's trapped in the calls the checker
	// writes for an operator whose method is `@trap` (trap.go), a
	// function no program names.
	trapIdents map[*ast.Ident]bool
	// printCalls name the prelude's printed in the calls print(x, to:
	// w) becomes, and printDests are those calls' w.write; printAmps
	// are those whose w was written &w (printto.go).
	printCalls map[*ast.Ident]bool
	printDests map[*ast.SelectorExpr]bool
	printAmps  map[*ast.SelectorExpr]bool
	// printJoined are the calls of println and its three kin whose
	// arguments printArgs has made one string.
	printJoined map[*ast.CallExpr]bool
	// printBad are the calls print(x, to: w) that were refused and
	// rewritten to print what they print alone (printto.go).
	printBad map[*ast.CallExpr]badPrint
	// fills are the loops filling a struct literal whose bodies are
	// being checked, innermost last; builds the type parameters such a
	// literal makes, with the function that makes them; fieldArgs the
	// type arguments given for fields[...] bounds, which are checked
	// for what building asks once every body is (build.go).
	fills     []*fillCtx
	builds    map[*types.TypeParam]builder
	fieldArgs []fieldArg
	// gpuBounds is set while the type arguments of a call of std/gpu
	// are checked, whose trivial bound is a buffer's (kernel.go).
	gpuBounds bool
	// arenaLit is the literal an arena's make is checking, which may hold
	// views of the arena; arenaLitPlaces are the places they view.
	arenaLit       ast.Expr // a struct literal, a variant's call, or a bare variant
	arenaLitPlaces []borrowPlace
	arenaBare      ast.Expr // the bare variant make is checking, until it is reached
	prelude        *pkg
	// exports are the symbols @export names, which the program shares.
	exports map[string]token.Pos
	// cExports are the C symbols among them, a function's or a value's,
	// with the file each is written in, held at the end of the check to
	// the C functions the program itself declares (#2277).
	cExports map[string]cExport
	errors   []*Error
	file     string // current file, for errors
	// srcs are the sources of the files parsed for the check, by name:
	// a fix that rewrites an expression takes its text from them.
	srcs map[string][]byte
	// tightConv are the calls that are the operand of a prefix or a
	// postfix operator, which a conversion rewritten as x as T must
	// parenthesise.
	tightConv map[*ast.CallExpr]bool
	// deferBounds is set while a package's declarations are resolved;
	// pendingBounds are the bound checks put off until they all are.
	deferBounds   bool
	pendingBounds []func()
	// joinLits gives, for the result of joining branches that were all
	// literals, those literals (literals.go).
	joinLits map[*operand][]ast.Expr
	// literals are the constants that take a type through its
	// from_literal, converted after the check (evallit.go).
	literals []*Literal

	// infer is the state of inferred bounds (infer.go), and
	// recvLearned where a method's body asks what it was inferred to
	// need of its receiver type's parameters.
	infer       inferState
	modes       modeState
	lies        liesState
	hides       hidesState
	probes      probeState
	recvLearned map[*types.Func]map[string]*boundOrigin
	// catchAlls are the bindings that are a whole match arm's pattern
	// while their arms are checked, each true once it is read
	// (unused.go).
	catchAlls map[*types.Var]bool

	fn *funcState // current function, nil at package level

	// scriptFn is the main written for a script, scriptReturn the
	// `return Ok` that ends it, and scriptLets the names its top-level
	// lets bind, which a function of the script does not see (script.go).
	scriptFn     *ast.FuncDecl
	scriptReturn *ast.ReturnStmt
	scriptLets   map[string]bool

	// cmdArgs are the interpolations of command literals that are one
	// argument each, and cmdSpreads the {..xs}, with their text, for
	// the errors their checks give (cmdlit.go).
	cmdArgs    map[ast.Expr]string
	cmdSpreads map[ast.Expr]string

	// scopes are the task scopes bound by with and their handles
	// (scopes.go).
	scopes scopeState

	// exampleOf gives, for each file made of a file's examples, that
	// file: an error in an example is reported there.
	exampleOf map[string]string

	// letAt is where each binding declared with let says so, for the
	// fix of an error that needs it declared with mut.
	letAt map[*types.Var]token.Edit

	info      *Info
	module    *Module // the module of the entry package; nil for a lone file
	testBuild bool    // reading the entry package for its test build

	// escaping says whether the closure about to be checked will outlive
	// the call it is passed to. Set by call-argument handling; the default
	// is true.
	escaping bool
	// spawning marks the expression under a spawn, which adds the
	// shareability requirement on captures and moved arguments.
	spawning bool
	// startingTask marks a closure passed to a task scope's start: it
	// is held to spawn's rules but is a closure value, whose environment
	// drops its captures, so its body may not consume them.
	startingTask bool
	// startScope is the scope, bound by a with of the function being
	// checked, whose start the closure being checked is passed to, and
	// startInLoop whether that start is in a loop inside the with.
	startScope  *types.Var
	startInLoop bool
	// calleeSel is the selector being checked as the callee of a call:
	// there a method is looked for before a field of the same name.
	calleeSel *ast.SelectorExpr
	// storeIndex is the index expression that is the whole target of
	// the plain assignment being checked: on a Map it inserts.
	storeIndex *ast.IndexExpr
	// xlOpen are the bindings whose value is being checked, innermost
	// last: a read through a ref mut handle made meanwhile may be one
	// they keep (xl.go).
	xlOpen []any
	// patDerefs are the boxes the subject being matched was read
	// through, for the bindings of its pattern to remember.
	patDerefs []xlDeref
	// prechecked holds an operand checked already, for expr to return
	// once instead of checking its expression again (enumerateFor). An
	// entry is put just before the call that holds the expression is
	// checked, and that check takes it out: one left behind would stand
	// for the expression in a later check of another instance.
	prechecked map[ast.Expr]*operand
	// bare is the if or match being checked with no expected type, and
	// the bare variants its branches end in (barevariant.go).
	bare *bareFrame
	// xlChanges logs, in the order they are checked, the changes made
	// through ref mut handles, and xlHolds what each operation that
	// counts a borrow for its own duration marked (xl.go).
	xlChanges []xlChange
	xlHolds   map[XlOp]*xlOpHold
	// reach caches what a value of each type can lead to, and
	// globalReach what the package-level values can (reach.go).
	reach       map[types.Type]*mutReach
	globalReach *mutReach

	resultType   *types.Named  // prelude Result
	optionType   *types.Named  // prelude Option
	subjectTuple *ast.TupleLit // the tuple being checked as the subject of a match
	refutable    bool          // checking a pattern that may fail to match
	patMut       bool          // checking the pattern of a match mut: bindings name parts of the subject
	patPart      int           // and the number of that match, for the parts of an element (borrow.go)
	partIDs      map[ast.Expr]int
	listType     *types.Named // prelude List
	secretType   *types.Named // prelude Secret
	mapType      *types.Named // prelude Map
	setType      *types.Named // prelude Set
	// collArgs names what each element of a collection literal is, for
	// the messages of the call its lowering passes it to (collit.go).
	collArgs map[ast.Expr]string
	// knownTypes resolve the types a collection literal's lowering
	// stands in for its collection (collit.go).
	knownTypes map[*ast.KnownType]func() types.Type
	// arrayArgs are the array literals that stay arrays though nothing
	// wants one: passed for a generic parameter that is an array or a
	// slice, while the call's type arguments are inferred, or walked by
	// a for loop, where nothing tells the two apart.
	arrayArgs       map[*ast.ArrayLit]bool
	errorType       *types.Named // prelude Error interface
	formattableType *types.Named // prelude Formattable interface

	// basicMethods holds the prelude-declared methods on basic types.
	// It belongs to the check, not the package: the functions are this
	// check's objects, and two checks may run at once.
	basicMethods map[types.BasicKind]map[string]*types.Func
	// basicAssoc holds the prelude-declared functions on basic types:
	// string.with_capacity.
	basicAssoc map[types.BasicKind]map[string]*types.Func
	// unitDecls maps each unit to its declaration, and unitResolving
	// marks the aliases being resolved, to refuse a cycle (units.go).
	unitDecls     map[*types.UnitSym]*ast.UnitDecl
	unitResolving map[*types.UnitSym]bool
	// downcastParams are the generic functions' x as? T for a type
	// parameter T, and instCalls every call that makes an instance,
	// which checkDowncastInstances matches (downcast.go).
	downcastParams map[*types.Func][]downcastParam
	instCalls      []instCall
	// constParams are the integer constants a generic function gives
	// as a type parameter, which checkConstInstances checks against
	// each instance (constparam.go).
	constParams map[*types.Func][]constParam

	// refParams are the type parameters a generic function or type
	// writes ref T for, and handleArgs the handles given to a generic
	// type as its type arguments: checkHandleInstances refuses an
	// instance that makes a handle to a handle (#1413).
	refParams  map[*types.TypeParam]refWritten
	handleArgs []handleArg
	paramArgs  [][2]*types.TypeParam // a generic type's parameter, and the type parameter given for it
}

// pkg is a package during checking.
type pkg struct {
	bodies          bool             // its declarations are resolved: a body may be checked (modes.go)
	deferredImports []deferredImport // a test build's test-file imports, loaded after pass 3
	*types.Package
	files  []*ast.File
	funcs  []*funcDecl
	values []*valueDecl
	// defaults are the functions declared for the defaults of
	// parameters (params.go): in funcs, and in no file's declarations.
	defaults []*funcDecl
	loading  bool
	checked  bool
	// redeclared marks the type declarations whose name was taken.
	redeclared map[ast.Decl]bool
}

type funcDecl struct {
	obj   *types.Func
	decl  *ast.FuncDecl
	file  string
	scope *types.Scope // scope with type parameters
	// checked is set once the body is: in its pass, or before it for
	// a const computed as an array length (evallen.go); checking while
	// it is being checked.
	checked, checking bool
	// liesTaken is set once the signature took the result its body
	// says (#608 step 11, lies.go).
	liesTaken bool
	// liesBoth are the two parameters the returns are parts of, and
	// liesLocal a value the body made that one returns a slice of,
	// from the last check of the body (part 7's messages).
	liesBoth  [2]string
	liesLocal string
}

type valueDecl struct {
	obj     *types.Var
	decl    *ast.ValueDecl
	file    string
	checked bool // as funcDecl.checked
}

// Check parses and checks the named file as the entry package and returns
// what it learned and the semantic errors. The file's directory decides
// the module in scope (SPEC §8.1); the standard library is loaded from
// cfg.StdRoot.
func Check(cfg Config, name string, src []byte) (*Info, []*Error) {
	c := newChecker(cfg)
	dir := filepath.Dir(name)
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if m, err := LoadModule(dir); err != nil {
		c.errors = append(c.errors, &Error{File: name, Msg: err.Error()})
		return c.info, c.sortedErrors()
	} else {
		c.module = m
	}
	if err := c.loadPrelude(); err != nil {
		return c.info, c.sortedErrors()
	}
	c.srcs[name] = src
	f, err := parser.ParseFile(name, src)
	if err != nil {
		for _, e := range err.(parser.ErrorList) {
			c.errors = append(c.errors, &Error{File: e.File, Pos: e.Pos, Msg: e.Msg, Fix: e.Fix})
		}
		if !cfg.Partial || f == nil {
			return c.info, c.sortedErrors()
		}
	}
	if f != nil && !c.buildSelected(f) {
		// A one-file package whose file is not for this target is no
		// package at all; say so rather than report a missing main.
		c.errors = append(c.errors, &Error{File: name, Pos: f.Attrs[0].At, Msg: fmt.Sprintf("this file's @build condition excludes it from a build for %s", cfg.Target)})
		return c.info, c.sortedErrors()
	}
	c.checkEntry(dir, []*ast.File{f})
	c.checkExportsTakeNoExtern()
	c.checkGrants()
	return c.info, c.sortedErrors()
}

// CheckDir checks the package in dir as the entry package: every selected
// .dx file in it, resolved within the module that contains it.
func CheckDir(cfg Config, dir string) (*Info, []*Error) {
	c := newChecker(cfg)
	given := dir
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	m, err := LoadModule(dir)
	if err != nil {
		c.errors = append(c.errors, &Error{File: dir, Msg: err.Error()})
		return c.info, c.sortedErrors()
	}
	c.module = m
	if err := c.loadPrelude(); err != nil {
		return c.info, c.sortedErrors()
	}
	c.testBuild = cfg.Test
	files, err := c.readPackageDir(dir, token.Pos{})
	c.testBuild = false
	if err != nil {
		c.errors = append(c.errors, &Error{File: dir, Msg: err.Error()})
		return c.info, c.sortedErrors()
	}
	if mains := mainsOf(files); len(mains) > 1 {
		// A directory of programs, one per file, is no package: said
		// once, not as each name they share (#1863).
		names := make([]string, len(mains))
		for i, m := range mains {
			names[i] = filepath.Base(m.file)
		}
		if len(names) > 4 {
			names = append(names[:3], fmt.Sprintf("and %d more", len(mains)-3))
		}
		cmd := cfg.Command
		if cmd == "" {
			cmd = "check"
		}
		c.errors = append(c.errors, &Error{File: mains[0].file, Pos: mains[0].pos, Msg: fmt.Sprintf(
			"%d files here each declare main (%s), and a package has one: they are separate programs, each checked or built on its own, as in deox %s %s",
			len(mains), strings.Join(names, ", "), cmd, filepath.Join(given, filepath.Base(mains[0].file)))})
		return c.info, c.sortedErrors()
	}
	if cfg.Test {
		files = append(files, c.exampleFiles(dir, files)...)
	}
	c.checkEntry(dir, files)
	c.checkExportsTakeNoExtern()
	c.checkGrants()
	return c.info, c.sortedErrors()
}

func newChecker(cfg Config) *Checker {
	cfg.Target = cfg.Target.Resolve()
	c := &Checker{cfg: cfg, pkgs: map[string]*pkg{}, escaping: true, info: newInfo(),
		basicMethods: map[types.BasicKind]map[string]*types.Func{},
		basicAssoc:   map[types.BasicKind]map[string]*types.Func{},
		srcs:         map[string][]byte{}, tightConv: map[*ast.CallExpr]bool{}}
	c.info.Target = cfg.Target
	c.universe = types.NewScope(nil)
	c.fieldNarrow = map[*types.Var]types.Type{}
	c.trapIdents = map[*ast.Ident]bool{}
	c.exitNamed = map[*types.Var]bool{}
	c.capturedVars = map[*types.Var]bool{}
	c.printCalls = map[*ast.Ident]bool{}
	c.printDests = map[*ast.SelectorExpr]bool{}
	c.printAmps = map[*ast.SelectorExpr]bool{}
	c.printJoined = map[*ast.CallExpr]bool{}
	c.builds = map[*types.TypeParam]builder{}
	c.declareUniverse()
	return c
}

// checkEntry checks the entry package. Its import path is its place in
// the module, or "main" outside any module.
func (c *Checker) checkEntry(dir string, files []*ast.File) {
	path := "main"
	if c.module != nil {
		if rel, err := filepath.Rel(c.module.Root, dir); err == nil && !strings.HasPrefix(rel, "..") {
			path = c.module.Prefix
			if rel != "." {
				path += "/" + filepath.ToSlash(rel)
			}
		}
	}
	// A standard package under test keeps its import path, so a
	// package it pulls in that imports it back shares its types.
	if rel, ok := c.stdRel(dir); ok && rel != "." {
		path = filepath.ToSlash(rel)
	}
	p := &pkg{Package: &types.Package{Path: path, Name: filepath.Base(dir), Dir: dir, IsMain: true}}
	p.Scope = types.NewScope(c.universe)
	p.files = files
	c.pkgs[path] = p
	c.scriptMain(files)
	c.checkPackage(p)
	c.checkBuilds()
	c.checkDowncastInstances()
	c.checkConstInstances()
	c.checkHandleInstances()
	c.info.Implements = func(t types.Type, iface *types.Named) bool {
		_, ok := c.implements(t, iface)
		return ok
	}
	if c.cfg.Test {
		c.collectTests(p)
	}
	if len(c.errors) == 0 && !c.cfg.Partial {
		c.evalGlobals()
	}
}

// collectTests gathers the entry package's @test functions: no
// parameters, no receiver, and either no result or a Result[(), E];
// its @bench functions: one int parameter, the iteration count, and no
// result; and its @ct_test(N) functions: one string parameter, the
// input of N bytes, and a result as a @test's.
func (c *Checker) collectTests(p *pkg) {
	for _, fd := range p.funcs {
		d := fd.decl
		if a := attrOf(d.Attrs, "ct_test"); a != nil {
			c.file = fd.file
			if ct, ok := c.ctTest(fd, a); ok {
				c.info.CtTests = append(c.info.CtTests, ct)
			}
			continue
		}
		if hasAttr(d.Attrs, "bench") {
			c.file = fd.file
			sig := fd.obj.Sig
			ok := d.Receiver == nil && sig != nil && len(sig.Params) == 1 && sig.Result == nil
			if ok {
				if b, isBasic := sig.Params[0].Type.(*types.Basic); !isBasic || b.Kind != types.Int {
					ok = false
				}
			}
			if !ok {
				c.errorf(d.At, "a @bench function takes one int parameter, the iteration count, and returns nothing")
				continue
			}
			c.info.Benches = append(c.info.Benches, fd.obj)
			continue
		}
		if hasAttr(d.Attrs, "fuzz") {
			c.file = fd.file
			sig := fd.obj.Sig
			ok := d.Receiver == nil && sig != nil && len(sig.Params) == 1 && sig.Result == nil &&
				sig.Params[0].Mode == ast.Borrow && types.Identical(sig.Params[0].Type, types.Typ[types.String])
			if !ok {
				c.errorf(d.At, "a @fuzz function takes one string parameter, the input, and returns nothing: it fails by panicking")
				continue
			}
			if hasAttr(d.Attrs, "test") || hasAttr(d.Attrs, "bench") {
				c.errorf(d.At, "a @fuzz function is not also a @test or a @bench")
				continue
			}
			c.info.Fuzzes = append(c.info.Fuzzes, fd.obj)
			continue
		}
		if !hasAttr(d.Attrs, "test") {
			continue
		}
		c.file = fd.file
		if d.Receiver != nil || len(d.Params) != 0 {
			c.errorf(d.At, "a @test function takes no parameters and has no receiver")
			continue
		}
		if sig := fd.obj.Sig; sig != nil && sig.Result != nil {
			rn, ok := sig.Result.(*types.Named)
			if !ok || rn.Origin() != c.resultType || !types.Identical(rn.Args[0], types.Unit) {
				c.errorf(d.At, "a @test function returns nothing or a Result[(), E], not %s", sig.Result)
				continue
			}
		}
		c.info.Tests = append(c.info.Tests, fd.obj)
		if n := testAttrSeeds(d.Attrs); n > 0 {
			if c.info.TestSeeds == nil {
				c.info.TestSeeds = map[*types.Func]int{}
			}
			c.info.TestSeeds[fd.obj] = n
		}
	}
}

// maxCtLen is the longest input a @ct_test may ask for: a timing test
// makes one for each call it times.
const maxCtLen = 1 << 20

// ctTest checks a @ct_test(N) function: N an integer literal from 1 to
// maxCtLen, one string parameter, and no result or a Result[(), E].
func (c *Checker) ctTest(fd *funcDecl, a *ast.Attr) (CtTest, bool) {
	d := fd.decl
	n := int64(0)
	if len(a.Args) == 1 {
		if lit, ok := a.Args[0].(*ast.BasicLit); ok && lit.Kind == token.INT {
			n, _ = strconv.ParseInt(stripUnderscores(lit.Lit), 0, 64)
		}
	}
	if n < 1 || n > maxCtLen {
		c.errorf(a.At, "@ct_test takes the length of the inputs in bytes, an integer literal from 1 to %d: @ct_test(32)", maxCtLen)
		return CtTest{}, false
	}
	if hasAttr(d.Attrs, "test") || hasAttr(d.Attrs, "bench") || hasAttr(d.Attrs, "fuzz") {
		c.errorf(d.At, "a @ct_test function is not also a @test, a @bench or a @fuzz: it runs as a test already; remove the other")
		return CtTest{}, false
	}
	sig := fd.obj.Sig
	if d.Receiver != nil || sig == nil || len(sig.Params) != 1 || sig.Params[0].Mode != ast.Borrow || !types.Identical(sig.Params[0].Type, types.Typ[types.String]) {
		c.errorf(d.At, "a @ct_test function takes one string parameter, the input, and has no receiver")
		return CtTest{}, false
	}
	if sig.Result != nil {
		rn, ok := sig.Result.(*types.Named)
		if !ok || rn.Origin() != c.resultType || !types.Identical(rn.Args[0], types.Unit) {
			c.errorf(d.At, "a @ct_test function returns nothing or a Result[(), E], not %s", sig.Result)
			return CtTest{}, false
		}
	}
	return CtTest{Func: fd.obj, N: n}, true
}

func (c *Checker) sortedErrors() []*Error {
	for _, e := range c.errors {
		if orig, ok := c.exampleOf[e.File]; ok {
			e.File = orig
			e.Fix = nil // its offsets are in the made file
		}
	}
	sort.SliceStable(c.errors, func(i, j int) bool {
		a, b := c.errors[i], c.errors[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Pos.Line != b.Pos.Line {
			return a.Pos.Line < b.Pos.Line
		}
		return a.Pos.Col < b.Pos.Col
	})
	// Drop exact duplicates.
	var out []*Error
	for _, e := range c.errors {
		if len(out) > 0 && *out[len(out)-1] == *e {
			continue
		}
		out = append(out, e)
	}
	return out
}

func (c *Checker) errorf(pos token.Pos, format string, args ...any) {
	c.errors = append(c.errors, &Error{File: c.file, Pos: pos, Msg: fmt.Sprintf(format, args...)})
}

// warnf records a warning, once however often the code is checked.
func (c *Checker) warnf(pos token.Pos, format string, args ...any) {
	w := &Error{File: c.file, Pos: pos, Msg: fmt.Sprintf(format, args...)}
	for _, o := range c.info.Warnings {
		if *o == *w {
			return
		}
	}
	c.info.Warnings = append(c.info.Warnings, w)
}

// chapterf records an error about a feature that has a chapter of the
// reference (docs/core-and-chapters.md), which the error links to.
func (c *Checker) chapterf(chapter string, pos token.Pos, format string, args ...any) {
	c.errorf(pos, format, args...)
	c.errors[len(c.errors)-1].Chapter = chapter
}

// fixf records an error with the fix it spells out; a nil fix records
// the error alone.
func (c *Checker) fixf(pos token.Pos, fix *token.Fix, format string, args ...any) {
	c.errorf(pos, format, args...)
	c.errors[len(c.errors)-1].Fix = fix
}

// edit is a fix of one edit in the current file.
func (c *Checker) edit(title string, off, end int, text string) *token.Fix {
	return &token.Fix{Title: title, Edits: []token.Edit{{File: c.file, Off: off, End: end, New: text}}}
}

// noteLet records that v was declared with the let at pos.
func (c *Checker) noteLet(v *types.Var, pos token.Pos) {
	if c.letAt == nil {
		c.letAt = map[*types.Var]token.Edit{}
	}
	c.letAt[v] = token.Edit{File: c.file, Off: pos.Offset + len("let"), End: pos.Offset + len("let"), New: " mut"}
}

// mutFix is the fix that declares v with let mut, when it was
// declared with a let this check saw.
func (c *Checker) mutFix(v *types.Var) *token.Fix {
	if v == nil {
		return nil
	}
	e, ok := c.letAt[v]
	if !ok {
		return nil
	}
	return &token.Fix{Title: "Declare " + v.Name() + " with let mut", Edits: []token.Edit{e}}
}

// ---------------------------------------------------------------------------
// Universe and prelude

func (c *Checker) declareUniverse() {
	for k, b := range types.Typ {
		if b.IsUntyped() || k == types.Invalid || intGone[b.Name] != "" {
			continue
		}
		tn := types.NewTypeName(b.Name, token.Pos{}, nil)
		tn.Type = b
		c.universe.Insert(b.Name, tn)
	}
	for _, marker := range []string{"copyable", "shareable", "trivial", "equatable", "hashable", "ordered", "numeric", "floating", "ring", "field", "formattable", "noblock", "noalloc", "nopanic", "realtime"} {
		tn := types.NewTypeName(marker, token.Pos{}, nil)
		n := types.NewNamed(tn, nil)
		n.SetUnderlying(&types.Interface{Marker: marker})
		c.universe.Insert(marker, tn)
	}
}

func (c *Checker) loadPrelude() error {
	p, err := c.loadPackage("prelude", token.Pos{}, "")
	if err != nil {
		return err
	}
	c.prelude = p
	if c.resultType == nil || c.optionType == nil || c.errorType == nil {
		return fmt.Errorf("prelude is incomplete")
	}
	// Export the prelude into the universe so every package sees it
	// unqualified.
	for name, obj := range p.Scope.Names() {
		if isExported(obj) {
			c.universe.Insert(name, obj)
		}
	}
	// And under its own name, for the package that declares a name the
	// prelude has: prelude.Error is the boxed interface where Error is
	// the package's own type. Any declaration named prelude hides it.
	c.universe.Insert("prelude", &types.PkgName{Pkg: p.Package})
	return nil
}

func isExported(obj types.Object) bool {
	switch o := obj.(type) {
	case *types.TypeName:
		return o.Pub
	case *types.Func:
		return o.Pub
	case *types.Var:
		return o.Pub
	case *types.VariantName:
		return true
	case *types.UnitSym:
		return o.Pub
	}
	return false
}

// loadPackage resolves an import path through the module rules (SPEC §8),
// parses the package's selected files, and checks it. importer is the path
// of the importing package, for the internal rule.
func (c *Checker) loadPackage(path string, pos token.Pos, importer string) (*pkg, error) {
	if p, ok := c.pkgs[path]; ok {
		if p.loading {
			c.errorf(pos, "import cycle through %q; packages may not import each other in a cycle", path)
			return nil, fmt.Errorf("cycle")
		}
		return p, nil
	}
	if !c.allowedInternal(path, importer) {
		root, _ := internalRoot(path)
		from := fmt.Sprintf("%q and below", root)
		if isStdPath(path) {
			from = "the standard library's own packages"
			if root != "" {
				from = fmt.Sprintf("the standard library's %q and below", root)
			}
		}
		c.errorf(pos, "cannot import %q from %q: packages under internal are importable only from %s (SPEC §8.4)", path, importer, from)
		return nil, fmt.Errorf("internal")
	}
	if isHeader(path) {
		p, err := c.loadHeader(path, importer)
		if err != nil {
			c.errorf(pos, "cannot import %q: %v", path, err)
			return nil, err
		}
		return p, nil
	}
	dir, reason := c.resolveImport(path)
	if dir == "" {
		c.errorf(pos, "cannot import %q: %s", path, reason)
		return nil, fmt.Errorf("unresolved import")
	}
	files, err := c.readPackageDir(dir, pos)
	if err != nil {
		c.errorf(pos, "cannot import %q: %v", path, err)
		return nil, err
	}
	p := &pkg{Package: &types.Package{Path: path, Name: filepath.Base(path), Dir: dir}, loading: true}
	p.Scope = types.NewScope(c.universe)
	c.pkgs[path] = p
	p.files = files
	saved := c.file
	c.checkPackage(p)
	c.file = saved
	p.loading = false
	return p, nil
}

// readPackageDir parses every selected .dx file in dir, in name order.
// Files in the overlay replace or join the ones on disk.
func (c *Checker) readPackageDir(dir string, pos token.Pos) ([]*ast.File, error) {
	entries, err := os.ReadDir(dir)
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	added := false
	for path := range c.cfg.Overlay {
		if filepath.Dir(path) != dir {
			continue
		}
		if _, serr := os.Stat(path); serr != nil {
			names = append(names, filepath.Base(path))
			added = true
		}
	}
	if err != nil && !added {
		return nil, fmt.Errorf("no package at %s", dir)
	}
	sort.Strings(names)
	var files []*ast.File
	for _, name := range names {
		if !strings.HasSuffix(name, ".dx") || !c.fileSelected(name) {
			if !(c.testBuild && (TestFileSelectedFor(c.cfg.Target, name) || c.cfg.FreestandingTests && testFileNamedFor(c.cfg.Target, name))) {
				continue
			}
		}
		full := filepath.Join(dir, name)
		src, ok := c.cfg.Overlay[full]
		if !ok {
			src, err = os.ReadFile(full)
			if err != nil {
				return nil, err
			}
		}
		c.srcs[full] = src
		f, perr := parser.ParseFile(full, src)
		if perr != nil {
			for _, e := range perr.(parser.ErrorList) {
				c.errors = append(c.errors, &Error{File: e.File, Pos: e.Pos, Msg: e.Msg, Fix: e.Fix})
			}
		}
		if f != nil && c.buildSelected(f) {
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no .dx files in %s for %s", dir, c.cfg.Target)
	}
	return files, nil
}

// ---------------------------------------------------------------------------
// Package checking

func (c *Checker) checkPackage(p *pkg) {
	if p.checked {
		return
	}
	p.checked = true
	savedFn := c.fn
	c.fn = nil
	defer func() { c.fn = savedFn }()

	// Pass 1: declare every name.
	for _, f := range p.files {
		c.file = f.Name
		c.collectFile(p, f)
	}
	// Bounds on type arguments written in declarations wait until every
	// type has its fields and its methods (checkTypeArg).
	savedDefer, savedPending := c.deferBounds, c.pendingBounds
	defer func() { c.deferBounds, c.pendingBounds = savedDefer, savedPending }()
	// Passes 2 and 3 run over the package's own files first. A test
	// build's test files wait: their imports are loaded once the
	// package's signatures exist (collectFile), and their own types and
	// signatures, which may name what those imports bring, come after.
	c.resolveDecls(p, false)
	for _, di := range p.deferredImports {
		c.importInto(p, di.file, di.decl)
	}
	p.deferredImports = nil
	if c.cfg.Test && p.IsMain {
		c.resolveDecls(p, true)
	}
	// A generic type that holds itself at a larger type, before
	// anything walks its fields (expandtypes.go, #1986).
	c.checkExpandingTypes(p)
	c.checkRecursiveTypes(p)
	// The bounds of the non-pub generic functions are inferred from
	// their bodies, which a call checks first (infer.go).
	c.collectInferred(p)
	p.bodies = true
	c.bodiesBegin(p)
	// Pass 4: package-level values, but those a length's const has
	// checked already (evallen.go).
	for _, vd := range p.values {
		c.file = vd.file
		if !vd.checked {
			vd.checked = true
			c.checkValueDecl(p, vd)
		}
		c.checkValuePlacement(vd)
	}
	c.checkTraps(p)
	// Pass 5: bodies. A body checked again for what it learned (its
	// bounds, its modes) undoes the bodies it had reached, which are
	// checked again when reached; one that is not reached again is
	// checked here, so the pass runs until none is left.
	for again := true; again; {
		again = false
		for _, fd := range p.funcs {
			c.file = fd.file
			if !fd.checked {
				fd.checked, fd.checking = true, true
				c.checkBody(p, fd)
				fd.checking = false
				again = true
			}
		}
	}
	c.checkRecursive()
	// A raw pointer kept past its owner, by summaries of the package's
	// functions settled to a fixed point (dangle.go, #2333).
	c.danglingPackage(p)
	// A written borrow the body says (lies.go, part 3b).
	c.writtenLies(p)
	// A marker bound written on a function that is not pub
	// (writtenbounds.go, #608 step 14b).
	c.checkWrittenMarkers(p)
	// A slice or a resource with no parameter to view (lies.go, part 7).
	c.sayUnlent(p)
	// A local that hides another (hides.go).
	c.sayHides()
	c.checkInstantiationCycles(p)
	c.sayFaults()
	// Pass 6: kernels and what they reach (kernel.go), and effects,
	// over the package's call graph (effects.go).
	c.checkKernels(p)
	c.checkEffects(p)
	// Pass 7: what the package's code reaches (caps.go).
	c.checkCaps(p)
	p.loading = false
	c.info.Packages = append(c.info.Packages, p.Package)
	for _, f := range p.files {
		for _, d := range f.Decls {
			di := &DeclInfo{File: f.Name, Decl: d}
			switch d := d.(type) {
			case *ast.FuncDecl:
				di.Func = c.info.Funcs[d]
			case *ast.ValueDecl:
				di.Var, _ = p.Scope.LookupLocal(d.Name).(*types.Var)
				if d.Name == "_" {
					for _, v := range p.values {
						if v.decl == d {
							di.Blank = v.obj
						}
					}
				}
			case *ast.StructDecl:
				di.Type = c.namedOf(p, d.Name)
			case *ast.EnumDecl:
				di.Type = c.namedOf(p, d.Name)
			case *ast.InterfaceDecl:
				di.Type = c.namedOf(p, d.Name)
			case *ast.TypeDecl:
				di.Type = c.namedOf(p, d.Name)
			}
			c.info.Decls[p.Package] = append(c.info.Decls[p.Package], di)
		}
	}
	for _, fd := range p.defaults {
		c.info.Decls[p.Package] = append(c.info.Decls[p.Package], &DeclInfo{File: fd.file, Decl: fd.decl, Func: fd.obj})
	}
}

// deferredFile reports whether a file's imports are loaded late: a test
// file of the package under test (collectFile).
func (c *Checker) deferredFile(p *pkg, name string) bool {
	return c.cfg.Test && p.IsMain && strings.HasSuffix(name, "_test.dx")
}

// resolveDecls runs the passes between names and bodies over one half
// of the package: its own files, or (late) the test files of a test
// build.
func (c *Checker) resolveDecls(p *pkg, late bool) {
	ls := c.lenState()
	savedResolving := ls.resolving
	ls.resolving = p
	defer func() { ls.resolving = savedResolving }()
	c.deferBounds, c.pendingBounds = true, nil
	// Units first: a type may carry one (units.go).
	c.resolveUnits(p, late)
	// Pass 2: resolve type declarations.
	for _, f := range p.files {
		if c.deferredFile(p, f.Name) != late {
			continue
		}
		c.file = f.Name
		for _, d := range f.Decls {
			c.resolveTypeDecl(p, d)
		}
	}
	// Pass 3: function and method signatures.
	for _, fd := range p.funcs {
		if c.deferredFile(p, fd.file) != late {
			continue
		}
		c.file = fd.file
		c.resolveSignature(p, fd)
	}
	c.deferBounds = false
	// A private generic type's fields ask its parameters' markers,
	// learned before any instance is checked against them.
	c.inferTypeBounds(p, late)
	// A signature of a non-pub generic function may ask a bound of its
	// parameters, -> Set[T]: that is learned as the body's are.
	c.collectInferred(p)
	savedActive := c.infer.active
	c.infer.active = c.infer.owners
	n := len(c.errors)
	// A pub signature's parameter that lacks a marker its signature
	// asks, Map[K, V] for K: the error's fix writes it (pubbounds.go).
	donePub := c.pubSignatureBounds(p, late)
	for _, check := range c.pendingBounds {
		check()
	}
	donePub(n)
	c.infer.active = savedActive
	c.learnFromSignatures(n)
	c.pendingBounds = nil
	for _, fd := range p.funcs {
		if c.deferredFile(p, fd.file) == late && fd.decl.Receiver != nil && fd.decl.Name == "hash" {
			c.file = fd.file
			c.checkHashMethod(fd)
		}
		if c.deferredFile(p, fd.file) == late && fd.decl.Receiver != nil && fd.decl.Name == "index_mut" {
			c.file = fd.file
			c.checkIndexMutMethod(fd)
		}
	}
	// Pass 3b: interface claims on structs, now that methods exist.
	for _, f := range p.files {
		if c.deferredFile(p, f.Name) != late {
			continue
		}
		c.file = f.Name
		for _, d := range f.Decls {
			if sd, ok := d.(*ast.StructDecl); ok && len(sd.Implements) > 0 {
				c.checkClaims(p, sd)
			}
		}
	}
	// Pass 3b': the consts named as array lengths, now that the types
	// and signatures they reach exist, before anything lays an array
	// out (evallen.go).
	c.resolvePendingLengths(p)
	// Pass 3c: layout and placement, now that every type has its fields
	// and every function its signature (layout.go).
	for _, f := range p.files {
		if c.deferredFile(p, f.Name) != late {
			continue
		}
		c.file = f.Name
		for _, d := range f.Decls {
			if sd, ok := d.(*ast.StructDecl); ok {
				if n := c.namedOf(p, sd.Name); n != nil {
					c.finishBits(n)
					c.finishWire(n)
					if n.Mmio != nil {
						c.finishMmio(n)
						c.checkMmioSizeOffset(sd, n, attrOf(sd.Attrs, "size"))
						c.checkByteOrderAttrs(sd)
					}
				}
				c.checkStructLayout(p, sd)
			}
		}
	}
	for _, fd := range p.funcs {
		if c.deferredFile(p, fd.file) == late {
			c.file = fd.file
			c.checkFuncPlacement(fd)
			c.checkJSSignature(fd)
		}
	}
}

func (c *Checker) namedOf(p *pkg, name string) *types.Named {
	if tn, ok := p.Scope.LookupLocal(name).(*types.TypeName); ok {
		n, _ := tn.Type.(*types.Named)
		return n
	}
	return nil
}

func (c *Checker) declare(scope *types.Scope, name string, obj types.Object, pos token.Pos) {
	if name == "_" {
		return
	}
	if v, ok := obj.(*types.Var); ok {
		c.noteHide(scope, name, v, pos)
	}
	if prev := scope.Insert(name, obj); prev != nil {
		if pn, ok := prev.(*types.PkgName); ok {
			c.errorf(pos, "%s is the name of an import of this package; alias the import (import other \"%s\") or rename the declaration", name, pn.Pkg.Path)
			return
		}
		file, pkgLevel := c.declFiles[prev]
		c.errorf(pos, "%s is already declared at %s; rename one of them", name, placeFrom(c.file, file, prev.Pos()))
		if pkgLevel {
			// Reported at both: either may be the one to rename (#1863).
			c.errors = append(c.errors, &Error{File: file, Pos: prev.Pos(),
				Msg: fmt.Sprintf("%s is also declared at %s; rename one of them", name, placeFrom(file, c.file, pos))})
		}
		return
	}
	if _, ok := obj.(*types.PkgName); !ok && scope.Parent == c.universe {
		// A package-level name: its file, for a second declaration to
		// name (the scopes of packages alone hang off the universe).
		if c.declFiles == nil {
			c.declFiles = map[types.Object]string{}
		}
		c.declFiles[obj] = c.file
	}
}

// placeFrom is where a declaration at pos in file is, as said in a
// message about file from: its position alone in the same file, and in
// another the file's path from from's directory before it, the file's
// name for two files of one package.
func placeFrom(from, file string, pos token.Pos) string {
	if file == "" || file == from {
		return pos.String()
	}
	if rel, err := filepath.Rel(filepath.Dir(from), file); err == nil {
		file = rel
	}
	return file + ":" + pos.String()
}

// importInto loads an import and declares its name in the package. What
// it reports is reported at the file that imports, a test file's too.
func (c *Checker) importInto(p *pkg, f *ast.File, d *ast.ImportDecl) {
	saved := c.file
	c.file = f.Name
	defer func() { c.file = saved }()
	imp, err := c.loadPackage(d.Path, d.At, p.Path)
	if err != nil {
		return
	}
	name := d.Alias
	if name == "" {
		name = imp.Name
	}
	c.file = f.Name
	if prev, ok := p.Scope.LookupLocal(name).(*types.PkgName); ok && prev.Pkg == imp.Package {
		// Another file of the package imports it too.
		return
	}
	if prev := p.Scope.LookupLocal(name); prev != nil {
		if _, isPkg := prev.(*types.PkgName); !isPkg {
			c.errorf(d.At, "the package declares %s at %s; alias the import (import other \"%s\") or rename the declaration", name, prev.Pos(), d.Path)
			return
		}
	}
	c.declare(p.Scope, name, &types.PkgName{Pkg: imp.Package}, d.At)
}

type deferredImport struct {
	file *ast.File
	decl *ast.ImportDecl
}

func (c *Checker) collectFile(p *pkg, f *ast.File) {
	if len(f.Stmts) > 0 && !p.IsMain {
		c.errorf(f.Stmts[0].Pos(), "%s is a script, whose statements at the top level are its main, and a script is run, not imported; put what is shared in a package of its own", f.Name)
	}
	for _, d := range f.Decls {
		c.checkBuiltinAttr(p, d)
		switch d := d.(type) {
		case *ast.ImportDecl:
			if c.deferredFile(p, f.Name) {
				// A test's import may pull in a package that imports the
				// package under test back: it is loaded once this
				// package's signatures exist, so that package sees them.
				p.deferredImports = append(p.deferredImports, deferredImport{file: f, decl: d})
				continue
			}
			c.importInto(p, f, d)
		case *ast.LinkDecl:
			c.file = f.Name
			c.checkLink(d)
		case *ast.UnitDecl:
			c.file = f.Name
			c.collectUnit(p, d)
		case *ast.ValueDecl:
			c.file = f.Name
			c.checkValueAttrs(d)
			v := types.NewVar(d.Name, d.At, nil)
			v.Mutable = d.Mutable
			v.Pub = d.Pub
			v.Pkg = p.Package
			switch {
			case d.Const && d.Kw.IsValid():
				c.noteLet(v, d.Kw)
				c.letAt[v] = token.Edit{File: c.file, Off: d.Kw.Offset, End: d.Kw.Offset + len("const"), New: "let mut"}
			case !d.Mutable && d.Kw.IsValid():
				c.noteLet(v, d.Kw)
			}
			c.declare(p.Scope, d.Name, v, d.At)
			p.values = append(p.values, &valueDecl{obj: v, decl: d, file: f.Name})
		case *ast.FuncDecl:
			c.checkAttrs(d.Attrs, "a function")
			fo := types.NewFunc(d.Name, d.At, nil)
			fo.Decl = d
			fo.Pkg = p.Package
			fo.Pub = d.Pub
			fo.Extern = d.Extern
			fo.Builtin = hasAttr(d.Attrs, "builtin")
			if d.Receiver == nil && d.Owner == nil {
				c.declare(p.Scope, d.Name, fo, d.At)
			}
			c.info.Funcs[d] = fo
			p.funcs = append(p.funcs, &funcDecl{obj: fo, decl: d, file: f.Name})
			c.file = f.Name
			c.checkABI(p, d, f.Name)
			c.checkCpuAttr(f, d, fo)
			c.checkCtAttr(d, fo)
			c.checkClonesAttr(d, fo)
		case *ast.StructDecl:
			c.checkAttrs(d.Attrs, "a struct")
			c.collectType(p, d, d.Name, d.Pub, d.TypeParams, d.Attrs)
		case *ast.EnumDecl:
			c.checkAttrs(d.Attrs, "an enum")
			c.collectType(p, d, d.Name, d.Pub, d.TypeParams, d.Attrs)
		case *ast.InterfaceDecl:
			c.checkAttrs(d.Attrs, "an interface")
			c.collectType(p, d, d.Name, d.Pub, d.TypeParams, d.Attrs)
		case *ast.TypeDecl:
			c.checkAttrs(d.Attrs, "a type")
			c.collectType(p, d, d.Name, d.Pub, d.TypeParams, d.Attrs)
		}
	}
}

// attrKinds says what each attribute may stand before (SYNTAX §16).
// The set is closed: a name that is not here is an error.
var attrKinds = map[string]string{
	"inline":        "a function",
	"noinline":      "a function",
	"cold":          "a function",
	"test":          "a function",
	"bench":         "a function",
	"fuzz":          "a function",
	"ct_test":       "a function",
	"c":             "a struct",
	"arena":         "a struct or an enum",
	"nonexhaustive": "an enum",
	"deprecated":    "",
	"builtin":       "",
	"shareable":     "",
	"copyable":      "",
	"embed":         "a package-level value",
	"packed":        "a struct",
	"align":         "a struct or a package-level value",
	"section":       "a function or a package-level value",
	"export":        "a function or a package-level value",
	"tag":           "a field or a variant",
	"secret":        "a field",
	"size":          "a struct",
	"bits":          "a struct",
	"wire":          "a struct",
	"be":            "a field",
	"le":            "a field",
	"mmio":          "a struct",
	"ro":            "a field",
	"wo":            "a field",
	"rw":            "a field",
	"offset":        "a field",
	"noalloc":       "a function",
	"cpu":           "a function",
	"ct":            "a function",
	"clones":        "a function",
	"nopanic":       "a function",
	"noblock":       "a function",
	"realtime":      "a function",
	"steps":         "a const",
	"kernel":        "a function",
	"trap":          "a function",
	"bound":         "a function or a loop",
}

// Attributes returns the name of every attribute, sorted: those of
// attrKinds and build, which the parser reads for a file.
func Attributes() []string {
	out := []string{"build"}
	for name := range attrKinds {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// checkAttrs refuses an attribute that does not exist, one written
// before a declaration it says nothing about, and two that ask for
// opposite things.
func (c *Checker) checkAttrs(attrs []*ast.Attr, what string) {
	seen := map[string]bool{}
	for _, a := range attrs {
		kind, ok := attrKinds[a.Name]
		switch {
		case !ok:
			c.errorf(a.At, "unknown attribute @%s; the attributes are @inline, @noinline, @cold, @deprecated, @test, @bench, @fuzz, @ct_test, @c, @packed, @align, @section, @export, @arena, @nonexhaustive, @embed, @tag, @secret, @size, @offset, @bits, @wire, @be, @le, @mmio, @ro, @wo, @rw, @noalloc, @nopanic, @noblock, @realtime, @kernel, @trap, @bound, @cpu, @clones, @steps and @build", a.Name)
		case kind != "" && kind != what && !strings.Contains(kind, " or "+what) && !strings.HasPrefix(kind, what+" or "):
			c.errorf(a.At, "@%s belongs before %s, not before %s; remove it", a.Name, kind, what)
		case seen[a.Name] && a.Name != "tag":
			c.errorf(a.At, "@%s is written twice; remove one", a.Name)
		case a.Name == "test":
			c.checkTestAttr(a)
		case a.Name == "kernel":
			c.checkKernelAttr(a)
		default:
			for i, n := range a.ArgNames {
				if n != "" {
					c.errorf(a.Args[i].Pos(), "@%s takes no argument by name; write the value alone: remove %s:", a.Name, n)
				}
			}
		}
		seen[a.Name] = true
	}
	if seen["inline"] && seen["noinline"] {
		c.errorf(attrs[0].At, "@inline and @noinline ask for opposite things; keep one")
	}
	if seen["inline"] && seen["cold"] {
		c.errorf(attrs[0].At, "@inline and @cold ask for opposite things: a cold function is kept out of line; keep one")
	}
}

// checkTestAttr checks @test's arguments: none, or seeds: N, the
// number of seeds deox test runs the test under the simulator with
// (docs/simulation.md), a literal of 1 or more.
func (c *Checker) checkTestAttr(a *ast.Attr) {
	for i, x := range a.Args {
		name := ""
		if a.ArgNames != nil {
			name = a.ArgNames[i]
		}
		switch {
		case i > 0:
			c.errorf(x.Pos(), "@test takes one argument, seeds: N; remove this one")
		case name == "":
			c.fixf(x.Pos(), c.edit("Name the argument seeds", x.Pos().Offset, x.Pos().Offset, "seeds: "),
				"@test's argument is written by name, as the number of seeds to run the test under: @test(seeds: %s)", seedsText(x))
		case name != "seeds":
			c.errorf(x.Pos(), "@test has no argument %s; it takes seeds: N, the number of seeds to run the test under: @test(seeds: %s)", name, seedsText(x))
		case testSeeds(x) == 0:
			c.errorf(x.Pos(), "seeds is the number of seeds to run the test under, an integer literal of 1 or more: @test(seeds: 100)")
		}
	}
}

// seedsText is how a message writes the value x: as written when it
// is a literal or a name, else N.
func seedsText(x ast.Expr) string {
	switch x := x.(type) {
	case *ast.BasicLit:
		return x.Lit
	case *ast.Ident:
		return x.Name
	}
	return "N"
}

// testSeeds is the value of @test's seeds argument x: an integer
// literal of 1 or more, else 0.
func testSeeds(x ast.Expr) int {
	lit, ok := x.(*ast.BasicLit)
	if !ok || lit.Kind != token.INT {
		return 0
	}
	n, err := strconv.ParseInt(strings.ReplaceAll(lit.Lit, "_", ""), 0, 32)
	if err != nil || n < 1 {
		return 0
	}
	return int(n)
}

// testAttrSeeds is the seeds a @test function's attribute asks for,
// 0 when it names none.
func testAttrSeeds(attrs []*ast.Attr) int {
	for _, a := range attrs {
		if a.Name == "test" && len(a.Args) == 1 && a.ArgNames != nil && a.ArgNames[0] == "seeds" {
			return testSeeds(a.Args[0])
		}
	}
	return 0
}

// checkValueAttrs checks the attributes of a package-level value: a
// const takes those of a let, and @steps, its evaluation's budget.
func (c *Checker) checkValueAttrs(d *ast.ValueDecl) {
	var others []*ast.Attr
	seen := false
	for _, a := range d.Attrs {
		switch {
		case a.Name != "steps":
			others = append(others, a)
		case !d.Const && d.Mutable:
			c.errorf(a.At, "@steps is the budget of a const's evaluation, and %s is a let mut, computed at start-up; remove @steps", d.Name)
		case !d.Const:
			c.fixf(a.At, c.edit("Declare "+d.Name+" with const", d.Kw.Offset, d.Kw.Offset+len("let"), "const"),
				"@steps is the budget of a const's evaluation, and a let is evaluated with a budget of its own; declare %s with const, or remove @steps", d.Name)
		case seen:
			c.errorf(a.At, "@steps is written twice; remove one")
		default:
			seen = true
			if _, ok := stepsBudget(a); !ok {
				c.errorf(a.At, "@steps takes one integer literal, the most steps %s's evaluation may take: @steps(1_000_000_000)", d.Name)
			}
		}
	}
	c.checkAttrs(others, "a package-level value")
}

// stepsBudget reads @steps(n): a positive integer literal.
func stepsBudget(a *ast.Attr) (int64, bool) {
	if len(a.Args) != 1 {
		return 0, false
	}
	lit, ok := a.Args[0].(*ast.BasicLit)
	if !ok || lit.Kind != token.INT {
		return 0, false
	}
	n, ok := new(big.Int).SetString(strings.ReplaceAll(lit.Lit, "_", ""), 0)
	if !ok || n.Sign() <= 0 || !n.IsInt64() {
		return 0, false
	}
	return n.Int64(), true
}

func hasAttr(attrs []*ast.Attr, name string) bool {
	for _, a := range attrs {
		if a.Name == name {
			return true
		}
	}
	return false
}

// collectType declares a type. A second declaration of a name is
// reported and then left alone: the name stays what it first was, and
// resolving this declaration against that would mix the two.
func (c *Checker) collectType(p *pkg, d ast.Decl, name string, pub bool, tparams []*ast.TypeParam, attrs []*ast.Attr) {
	if prev := p.Scope.LookupLocal(name); name != "_" && prev != nil {
		// declare reports it, at both declarations.
		if p.redeclared == nil {
			p.redeclared = map[ast.Decl]bool{}
		}
		p.redeclared[d] = true
	}
	c.declareType(p, name, pub, d.Pos(), tparams, attrs)
}

func (c *Checker) declareType(p *pkg, name string, pub bool, pos token.Pos, tparams []*ast.TypeParam, attrs []*ast.Attr) *types.Named {
	tn := types.NewTypeName(name, pos, p.Package)
	tn.Pub = pub
	var tps []*types.TypeParam
	for i, tp := range tparams {
		tps = append(tps, &types.TypeParam{Name: tp.Name, Index: i})
	}
	for i, tp := range tparams {
		if isUnitBound(tp, p.Scope) {
			// Vec3[U: unit]: known as a unit before any use of Vec3 is.
			types.NewUnitParam(tps[i], tp.At)
		}
	}
	n := types.NewNamed(tn, tps)
	for _, a := range attrs {
		n.Attrs[a.Name] = true
	}
	c.declare(p.Scope, name, tn, pos)
	return n
}

// typeParamScope creates a scope declaring the type parameters of n (or of
// a function) and resolves their bounds.
func (c *Checker) typeParamScope(parent *types.Scope, decls []*ast.TypeParam, tps []*types.TypeParam) *types.Scope {
	scope := types.NewScope(parent)
	for i, tp := range tps {
		if tp.Unit != nil || isUnitBound(decls[i], parent) {
			// [U: unit]: U is a unit in the body, f64[U], and no type.
			u := tp.Unit
			if u == nil {
				u = types.NewUnitParam(tp, decls[i].At)
			}
			c.declare(scope, tp.Name, u, decls[i].At)
			continue
		}
		tn := types.NewTypeName(tp.Name, decls[i].At, nil)
		tn.Type = tp
		c.declare(scope, tp.Name, tn, decls[i].At)
	}
	for i, tp := range tps {
		if tp.Unit != nil {
			continue
		}
		for _, b := range decls[i].Bounds {
			if fb, ok := c.fieldsBound(b, scope); ok {
				if tp.FieldsBound() != nil {
					c.errorf(b.Pos(), "%s has two fields[...] bounds; join what they ask: fields[A + B]", tp.Name)
				}
				tp.Bounds = append(tp.Bounds, fb)
				continue
			}
			c.asBound++
			bt := c.typeOf(b, scope)
			c.asBound--
			tp.Bounds = append(tp.Bounds, bt)
			c.checkBound(tp, bt, b)
		}
	}
	return scope
}

func (c *Checker) checkBound(tp *types.TypeParam, bound types.Type, written ast.Type) {
	pos := written.Pos()
	switch b := bound.(type) {
	case *types.Basic:
		if b.Kind == types.Invalid {
			return // reported where it was named
		}
		// While float names f64 itself (step 5e's window), the bound
		// written float is an f64 to the checker: it is known by its
		// spelling, so that [T: float] is told of floating all the same.
		nt, _ := written.(*ast.NamedType)
		spelledFloat := nt != nil && len(nt.Path) == 1 && nt.Path[0] == "float" && len(nt.Args) == 0
		switch {
		case (b.Kind == types.Float || spelledFloat) && len(b.Unit) == 0:
			c.errorf(pos, "float is a type, not a bound: the bound of the float types is floating, [%s: floating]", tp.Name)
		case !b.IsInteger():
			c.errorf(pos, "a constant parameter must have an integer type, not %s", b)
		}
		if len(tp.Bounds) > 1 {
			c.errorf(pos, "a constant parameter has exactly one type")
		}
	case *types.Named:
		if _, ok := b.Underlying().(*types.Interface); !ok {
			c.errorf(pos, "bound %s is not an interface; a type parameter is constrained by interfaces or markers joined with +", b)
		}
	case *types.Signature:
		// The parameter stands for a function value of this type: a
		// named function or a closure, with the markers it also lists.
		if b.Extern != "" {
			c.errorf(pos, "bound %s is a C function pointer type; use it as the parameter's type instead", b)
		}
	default:
		c.errorf(pos, "bound %s is not an interface", bound)
	}
}

func (c *Checker) resolveTypeDecl(p *pkg, d ast.Decl) {
	if p.redeclared[d] {
		return
	}
	switch d := d.(type) {
	case *ast.StructDecl:
		n := p.Scope.LookupLocal(d.Name).(*types.TypeName).Type.(*types.Named)
		scope := c.typeParamScope(p.Scope, d.TypeParams, n.TypeParams)
		if p.Name == "prelude" && d.Name == "Set" {
			c.setType = n
		}
		if n.Attrs["builtin"] {
			// The prelude's vectors are plain bits, copied as a number
			// is (docs/simd.md).
			plain := p.Name == "prelude" && (d.Name == "Simd" || d.Name == "Mask")
			n.SetUnderlying(&types.Opaque{Name: d.Name, Shareable: n.Attrs["shareable"], Copyable: n.Attrs["copyable"], Trivial: plain})
			if p.Name == "prelude" && d.Name == "List" {
				c.listType = n
			}
			if p.Name == "prelude" && d.Name == "Map" {
				c.mapType = n
			}
			return
		}
		if n.Attrs["bits"] {
			c.resolveBitsStruct(p, d, n, scope)
			return
		}
		if n.Attrs["mmio"] {
			c.resolveMmio(p, d, n, scope)
			return
		}
		st := &types.Struct{}
		seen := map[string]bool{}
		for _, f := range d.Fields {
			if seen[f.Name] {
				c.errorf(f.At, "field %s is declared twice in %s", f.Name, d.Name)
			}
			seen[f.Name] = true
			ft := c.typeOf(f.Type, scope)
			switch {
			case f.Mut && !n.Attrs["arena"]:
				c.chapterf(chapterArenas, f.At, "field %s is declared mut, which only a field of an @arena struct may be: one assigned through a borrow of what an arena made. A field of %s is changed through a mut variable or parameter of it; remove the mut", f.Name, d.Name)
			case n.Attrs["arena"] && f.Mut:
				c.arenaMutField("struct "+d.Name, f.Name, ft, f.Type.Pos())
			case n.Attrs["arena"]:
				c.arenaField("struct "+d.Name, f.Name, ft, f.Type.Pos())
			case isView(ft) && arenaView(ft):
				c.chapterf(chapterArenas, f.Type.Pos(), "field %s is %s, a borrow of what an arena made; only an @arena struct, which an arena makes too, can hold one", f.Name, ft)
			case isView(ft):
				c.errorf(f.Type.Pos(), "field %s is a slice, which is a borrow; a struct cannot hold a borrow (SPEC §2.2). Store a List or an owned array instead", f.Name)
			}
			c.scopeField(n, f.Name, ft, f.At)
			st.Fields = append(st.Fields, &types.Field{Name: f.Name, Type: ft, Pub: f.Pub, Mut: f.Mut && n.Attrs["arena"], Tags: c.fieldTags(f), Secret: hasAttr(f.Attrs, "secret")})
		}
		n.SetUnderlying(st)
		if n.Attrs["wire"] {
			c.resolveWire(p, d, n)
		}
	case *ast.EnumDecl:
		n := p.Scope.LookupLocal(d.Name).(*types.TypeName).Type.(*types.Named)
		scope := c.typeParamScope(p.Scope, d.TypeParams, n.TypeParams)
		en := &types.Enum{}
		seen := map[string]bool{}
		for i, v := range d.Variants {
			if seen[v.Name] {
				c.errorf(v.At, "variant %s is declared twice in %s", v.Name, d.Name)
			}
			seen[v.Name] = true
			tv := &types.Variant{Name: v.Name, Index: i, Tags: c.variantTags(v)}
			for fi, f := range v.Fields {
				ft := c.typeOf(f.Type, scope)
				switch {
				case n.Attrs["arena"]:
					name := f.Name
					if name == "" {
						name = fmt.Sprintf("%d", fi)
					}
					c.arenaField("enum "+d.Name+", variant "+v.Name+",", name, ft, f.Type.Pos())
				case isView(ft) && arenaView(ft):
					c.chapterf(chapterArenas, f.Type.Pos(), "a payload of variant %s is %s, a borrow of what an arena made; only an @arena struct or enum, which an arena makes too, can hold one", v.Name, ft)
				case isView(ft):
					c.errorf(f.Type.Pos(), "%s of variant %s is a slice, which is a borrow; an enum cannot hold a borrow (SPEC §2.2). Store a List or an owned array instead", f.Name, v.Name)
				}
				tv.Fields = append(tv.Fields, &types.Field{Name: f.Name, Type: ft, Pub: true})
			}
			en.Variants = append(en.Variants, tv)
		}
		n.SetUnderlying(en)
		if p == c.prelude || p.Name == "prelude" {
			// Export prelude variants by name: Some, None, Ok, Err.
			for _, v := range en.Variants {
				c.declare(p.Scope, v.Name, types.NewVariantName(n, v), d.At)
			}
			switch d.Name {
			case "Option":
				c.optionType = n
			case "Result":
				c.resultType = n
			}
		}
	case *ast.InterfaceDecl:
		n := p.Scope.LookupLocal(d.Name).(*types.TypeName).Type.(*types.Named)
		scope := c.typeParamScope(p.Scope, d.TypeParams, n.TypeParams)
		it := &types.Interface{AssocParams: map[string]*types.TypeParam{}}
		for _, a := range d.AssocTypes {
			tp := &types.TypeParam{Name: a.Name}
			it.AssocParams[a.Name] = tp
			it.AssocOrder = append(it.AssocOrder, a.Name)
			tn := types.NewTypeName(a.Name, a.At, nil)
			tn.Type = tp
			c.declare(scope, a.Name, tn, a.At)
		}
		// type Failure: Error: every implementer's binding meets the
		// bound, and a generic body has it on P.Failure (#1441).
		for _, a := range d.AssocTypes {
			tp := it.AssocParams[a.Name]
			for _, b := range a.Bounds {
				c.asBound++
				bt := c.typeOf(b, scope)
				c.asBound--
				tp.Bounds = append(tp.Bounds, bt)
				c.checkBound(tp, bt, b)
			}
		}
		n.SetUnderlying(it)
		for _, m := range d.Methods {
			c.checkAttrs(m.Attrs, "a function")
			c.checkEffectAttrs(m.Attrs)
			if len(m.TypeParams) > 0 {
				// An interface is also a type at runtime (SPEC §3.1), and
				// its method table has one entry per method: there is no
				// one function a generic method could put there.
				tp := m.TypeParams[0]
				c.errorf(tp.At, "an interface method cannot have type parameters: an interface is also a type with a method table, which holds one function per method (SPEC §3.1); take it out of the interface and write it as a free function bounded by the interface: fn %s[S: %s, %s](s: S, ...)", m.Name, d.Name, tp.Name)
				continue
			}
			if m.Owner != nil {
				c.interfaceStatic(it, m, scope)
				continue
			}
			sig := c.signatureOf(m, scope, nil)
			c.paramForms(nil, nil, m, sig, "an interface method")
			if m.Receiver != nil {
				sig.Recv = &types.Param{Mode: m.Receiver.Mode}
			} else {
				sig.Recv = &types.Param{Mode: ast.Borrow}
			}
			it.Methods = append(it.Methods, &types.Method{Name: m.Name, Sig: sig, Effects: uint8(DeclaredEffects(m.Attrs))})
		}
		if p.Name == "prelude" {
			switch d.Name {
			case "Error":
				c.errorType = n
			case "Formattable":
				c.formattableType = n
			}
		}
	case *ast.TypeDecl:
		n := p.Scope.LookupLocal(d.Name).(*types.TypeName).Type.(*types.Named)
		scope := c.typeParamScope(p.Scope, d.TypeParams, n.TypeParams)
		n.SetUnderlying(c.typeOf(d.Type, scope))
		if p.Name == "prelude" && d.Name == "Secret" {
			c.secretType = n
		}
	}
}

// ---------------------------------------------------------------------------
// Type expressions

// assocValue says why t cannot be the type of a value, or "": t is an
// interface with an associated type (#1440). A type that implements
// it fixes the associated type, Iterator's Item, so a value whose
// static type is the interface would leave it open: what its methods
// return would have no type, and a list of such values could mix types
// whose associated types differ. Such an interface is a bound, [S:
// Source], which fixes it in each instance.
func assocValue(t types.Type) string {
	n, ok := t.(*types.Named)
	if !ok {
		return ""
	}
	it, ok := n.Underlying().(*types.Interface)
	if !ok || it.Marker != "" || len(it.AssocParams) == 0 {
		return ""
	}
	names := append([]string(nil), it.AssocOrder...)
	if len(names) == 0 {
		for name := range it.AssocParams {
			names = append(names, name)
		}
		sort.Strings(names)
	}
	what := "an associated type, " + names[0]
	if len(names) > 1 {
		what = "associated types, " + strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s has %s, which each type that implements it fixes, and a value whose type is %s would leave open; %s is a bound and not a value's type: take a type parameter bound by it, fn f[S: %s](s: S), or the concrete type", n, what, n, n, n)
}

func (c *Checker) typeOf(t ast.Type, scope *types.Scope) types.Type {
	// A bound is the type read at the top, and only a name can be one:
	// whatever this type holds, a name's arguments, a slice's element,
	// a tuple's, is a value's type again (asBound).
	bound := c.asBound
	c.asBound = 0
	defer func() { c.asBound = bound }()
	switch t := t.(type) {
	case *ast.KnownType:
		// A type the checker resolves for a literal's lowering.
		if f := c.knownTypes[t]; f != nil {
			return f()
		}
		return types.Typ[types.Invalid]
	case *ast.NamedType:
		nt := c.namedTypeOf(t, scope)
		if bound == 0 {
			if why := assocValue(nt); why != "" {
				c.errorf(t.Pos(), "%s", why)
				return types.Typ[types.Invalid]
			}
		}
		return nt
	case *ast.BorrowType:
		return c.borrowType(t, scope)
	case *ast.BoundSet:
		c.errorf(t.At, "| and + join what a field may be in a fields[...] bound, and nowhere else")
		return types.Typ[types.Invalid]
	case *ast.ConstType:
		// Only a constant parameter takes it; checkTypeArg says so of
		// any other.
		v, ok := bigConst(t.Lit)
		if !ok || v.Sign() < 0 {
			c.errorf(t.At, "%s", notConstArg(t.Lit))
			return types.Typ[types.Invalid]
		}
		return types.NewConst(v)
	case *ast.BoundParam:
		c.errorf(t.At, "%s: ... names the element of a type in an alternative of a fields[...] bound or in an arm of a match type, List[%s: Codec], and nowhere else", t.Name, t.Name)
		return types.Typ[types.Invalid]
	case *ast.ArrayType:
		elem := c.typeOf(t.Elem, scope)
		// Length: an integer literal or a constant type parameter.
		switch n := t.Len.(type) {
		case *ast.BasicLit:
			if n.Kind == token.INT {
				v, ok := intConst(n.Lit)
				if !ok {
					c.errorf(n.At, "the array length %s is not a size", n.Lit)
				}
				// A length is a size; recorded for tools, as for any
				// other literal.
				c.info.Types[n] = types.Typ[types.Size]
				c.noViewIn(elem, "an array", t.Elem.Pos())
				return &types.Array{Len: v, Elem: elem}
			}
		case *ast.Ident:
			if obj, ok := scope.Lookup(n.Name).(*types.TypeName); ok {
				if tp, ok := obj.Type.(*types.TypeParam); ok {
					return &types.Array{Len: -1, LenParam: tp, Elem: elem}
				}
			}
		}
		if v := c.lengthVar(t.Len, scope); v != nil {
			c.noViewIn(elem, "an array", t.Elem.Pos())
			return c.constLenArray(t.Len, v, elem)
		}
		c.errorf(t.Len.Pos(), "array length must be an integer literal, a const of an integer type, or a constant parameter")
		return &types.Array{Len: 0, Elem: elem}
	case *ast.SliceType:
		elem := c.typeOf(t.Elem, scope)
		c.noViewIn(elem, "another slice", t.Elem.Pos())
		return &types.Slice{Elem: elem}
	case *ast.TupleType:
		if len(t.Elems) == 0 {
			return types.Unit
		}
		tt := &types.Tuple{}
		for _, e := range t.Elems {
			et := c.typeOf(e, scope)
			c.noViewIn(et, "a tuple", e.Pos())
			tt.Elems = append(tt.Elems, et)
		}
		return tt
	case *ast.RefType:
		if t.Mut && !t.Shared {
			c.refuseRefMut(t.At)
		}
		elem := c.typeOf(t.Elem, scope)
		c.noViewIn(elem, "a counted object", t.Elem.Pos())
		r := &types.Ref{Mut: t.Mut, Elem: elem}
		if c.handleOfHandle(r, t.At) {
			return types.Typ[types.Invalid]
		}
		c.noteRefParam(elem, refKeyword(t.Mut, t.Shared), t.At)
		return r
	case *ast.ChanType:
		elem := c.typeOf(t.Elem, scope)
		c.noViewIn(elem, "a channel", t.Elem.Pos())
		return &types.Chan{Elem: elem}
	case *ast.PtrType:
		return &types.Ptr{Mut: t.Mut, Elem: c.typeOf(t.Elem, scope)}
	case *ast.OptionalType:
		return c.preludeInst(c.optionType, []types.Type{c.typeOf(t.Elem, scope)}, []token.Pos{t.Elem.Pos()})
	case *ast.FallibleType:
		e := c.fallibleError(scope, t.End)
		if e == types.Typ[types.Invalid] {
			return e
		}
		return c.preludeInst(c.resultType, []types.Type{c.typeOf(t.Elem, scope), e}, []token.Pos{t.Elem.Pos(), t.End})
	case *ast.FuncType:
		sig := &types.Signature{Extern: t.Extern, Variadic: t.Variadic}
		if len(t.Attrs) > 0 {
			sig.Effects = uint8(c.typeEffects(t.Attrs))
		}
		if t.Variadic && t.Extern == "" {
			c.errorf(t.At, "only a C function pointer type can be variadic")
		}
		if t.Variadic && len(t.Params) == 0 {
			c.errorf(t.At, "a variadic C function needs at least one fixed parameter")
		}
		for i, prm := range t.Params {
			sig.Params = append(sig.Params, &types.Param{Name: prm.Name, Mode: prm.Mode, Type: c.typeOf(prm.Type, scope)})
			if t.Extern == "c" {
				what := "parameter " + prm.Name
				if prm.Name == "" {
					what = fmt.Sprintf("parameter %d", i+1)
				}
				c.refuseHalfInC(prm.Type.Pos(), sig.Params[i].Type, what)
				c.callbackCrossing(what, prm.Type.Pos(), sig.Params[i].Type)
			}
		}
		if t.Result != nil {
			sig.Result = c.typeOf(t.Result, scope)
			if t.Extern == "c" {
				c.refuseHalfInC(t.Result.Pos(), sig.Result, "the result")
				c.callbackCrossing("the result", t.Result.Pos(), sig.Result)
			}
		}
		return sig
	}
	c.errorf(t.Pos(), "unsupported type expression")
	return types.Typ[types.Invalid]
}

func (c *Checker) namedTypeOf(t *ast.NamedType, scope *types.Scope) types.Type {
	if t.Unit != nil {
		return c.unitType(t, scope)
	}
	var obj types.Object
	switch len(t.Path) {
	case 1:
		// Only a type can stand here: a function or a variable of the
		// same name, nearer, does not hide it (shadow.go).
		var hidden types.Object
		obj, hidden = typeNamed(scope, t.Path[0])
		if obj == nil {
			if hidden != nil {
				c.errorf(t.At, "%s is not a type: it is the %s %s", t.Path[0], kindOf(hidden), c.declaredAt(hidden))
			} else if t.Path[0] == "strbuf" {
				c.errorf(t.At, "undefined type strbuf: %s", strbufGone)
			} else if why := intGone[t.Path[0]]; why != "" {
				c.errorf(t.At, "undefined type %s: %s", t.Path[0], why)
			} else if !c.checkWidthType(t) {
				c.errorf(t.At, "undefined type %s", t.Path[0])
			}
			return types.Typ[types.Invalid]
		}
		c.info.TypeUses[t] = obj
	case 2:
		first := scope.Lookup(t.Path[0])
		switch f := first.(type) {
		case *types.PkgName:
			obj = f.Pkg.Scope.LookupLocal(t.Path[1])
			if obj == nil || !isExported(obj) {
				c.errorf(t.At, "package %s has no exported type %s", t.Path[0], t.Path[1])
				return types.Typ[types.Invalid]
			}
		case *types.TypeName:
			if tp, ok := f.Type.(*types.TypeParam); ok {
				if a := tp.Assoc[t.Path[1]]; a != nil {
					return a
				}
				if !c.boundHasAssoc(tp, t.Path[1]) {
					c.errorf(t.At, "%s has no associated type %s in its bound", tp.Name, t.Path[1])
				}
				return &types.AssocRef{Param: tp, Name: t.Path[1]}
			}
			c.errorf(t.At, "%s is not a package or a type parameter", t.Path[0])
			return types.Typ[types.Invalid]
		default:
			c.errorf(t.At, "undefined %s", t.Path[0])
			return types.Typ[types.Invalid]
		}
	default:
		c.errorf(t.At, "type paths have at most two elements")
		return types.Typ[types.Invalid]
	}
	tn, ok := obj.(*types.TypeName)
	if !ok {
		c.errorf(t.At, "%s is not a type", strings.Join(t.Path, "."))
		return types.Typ[types.Invalid]
	}
	switch typ := tn.Type.(type) {
	case *types.Named:
		if len(t.Args) == 0 {
			if len(typ.TypeParams) > 0 {
				c.errorf(t.At, "%s is generic and needs %d type argument(s), as in %s[...]", tn.Name(), len(typ.TypeParams), tn.Name())
			}
			return typ
		}
		if len(t.Args) != len(typ.TypeParams) {
			c.errorf(t.At, "%s takes %d type argument(s), %d given", tn.Name(), len(typ.TypeParams), len(t.Args))
			return typ
		}
		args := make([]types.Type, len(t.Args))
		for i, a := range t.Args {
			if typ.TypeParams[i].Unit != nil {
				// Vec3[m/s]: a unit, not a type.
				if args[i] = c.unitTypeArg(tn.Name(), typ.TypeParams[i], a, scope); args[i] == nil {
					return types.Typ[types.Invalid]
				}
				continue
			}
			args[i] = c.typeOf(a, scope)
			c.checkTypeArg(typ.TypeParams[i], args[i], a.Pos())
		}
		if typ == c.secretType && c.secretType != nil {
			c.checkSecretArg(args[0], t.Args[0].Pos())
		}
		inst := typ.Instantiate(args)
		if !c.checkSimdShape(inst, t.At) {
			return types.Typ[types.Invalid]
		}
		for i, tp := range typ.TypeParams {
			c.noteHandleArg(tp, args[i], inst.String, t.At)
		}
		return inst
	default:
		if len(t.Args) > 0 {
			c.errorf(t.At, "%s is not generic", tn.Name())
		}
		return tn.Type
	}
}

// preludeInst is Option[T] or Result[T, E] as T? and T! write them:
// the prelude's own, whatever a package names Option or Result, with
// the arguments held to the parameters' bounds as Option[T]'s are.
func (c *Checker) preludeInst(typ *types.Named, args []types.Type, at []token.Pos) types.Type {
	if typ == nil {
		return types.Typ[types.Invalid]
	}
	for i, a := range args {
		if a == types.Typ[types.Invalid] {
			return a
		}
		c.checkTypeArg(typ.TypeParams[i], a, at[i])
	}
	return typ.Instantiate(args)
}

// fallibleError is the Error of a T! written in scope: the package's
// own type of that name where it declares one, else the prelude's
// boxed error (SPEC §1).
func (c *Checker) fallibleError(scope *types.Scope, at token.Pos) types.Type {
	obj, hidden := typeNamed(scope, "Error")
	if obj == nil {
		if hidden != nil {
			c.errorf(at, "T! is Result[T, Error], and Error here is the %s %s, not a type; write Result[T, E] in full", kindOf(hidden), c.declaredAt(hidden))
		} else {
			c.errorf(at, "T! is Result[T, Error], and no type Error is in scope")
		}
		return types.Typ[types.Invalid]
	}
	tn := obj.(*types.TypeName)
	if n, ok := tn.Type.(*types.Named); ok && len(n.TypeParams) > 0 && n.Args == nil {
		c.errorf(at, "T! is Result[T, Error], and Error here is generic, %s; write Result[T, Error[...]] in full", c.declaredAt(tn))
		return types.Typ[types.Invalid]
	}
	return tn.Type
}

// checkAssocBounds checks, where arg is given for tp, each bound a
// where puts on an associated type of tp, where tp.Failure: Error,
// against arg's binding of it (#1441).
func (c *Checker) checkAssocBounds(tp *types.TypeParam, arg types.Type, pos token.Pos) {
	if len(tp.AssocBounds) == 0 {
		return
	}
	names := make([]string, 0, len(tp.AssocBounds))
	for name := range tp.AssocBounds {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		b := types.Subst(&types.AssocRef{Param: tp, Name: name}, map[*types.TypeParam]types.Type{tp: arg})
		if ar, ok := b.(*types.AssocRef); ok && ar.Param == tp {
			continue // not known here: nothing to check
		}
		for _, bt := range tp.AssocBounds[name] {
			bn, ok := bt.(*types.Named)
			if !ok {
				continue
			}
			if why, ok := c.implements(b, bn); !ok {
				c.errorf(pos, "%s is given for %s, and its %s is %s, which does not meet where %s.%s: %s (%s)", arg, tp.Name, name, b, tp.Name, name, bn, why)
			}
		}
	}
}

func (c *Checker) boundHasAssoc(tp *types.TypeParam, name string) bool {
	for _, n := range tp.InterfaceBounds() {
		if it, ok := n.Underlying().(*types.Interface); ok && it.AssocParams[name] != nil {
			return true
		}
	}
	return false
}

// checkTypeArg verifies that arg satisfies every bound of tp.
func (c *Checker) checkTypeArg(tp *types.TypeParam, arg types.Type, pos token.Pos) {
	if tp.Unit != nil {
		if !isUnitArg(arg) {
			c.errorf(pos, "%s is a unit parameter, and %s is not a unit; pass one, f[m] or f[m/s]", tp.Name, arg)
		}
		return
	}
	c.checkAssocBounds(tp, arg, pos)
	if !c.optionOfArena(tp, arg) && !c.noViewIn(arg, "a generic type or passed as the type argument "+tp.Name, pos) {
		return
	}
	if tp.IsConst() {
		cv, ok := arg.(*types.ConstValue)
		if !ok {
			if _, ok := arg.(*types.TypeParam); !ok && arg != types.Typ[types.Invalid] {
				c.errorf(pos, "%s is a constant parameter of type %s; pass an integer constant", tp.Name, tp.Bounds[0])
			}
			return
		}
		// Any value of its type, a u64's whole range among them.
		if b, ok := types.Underlying(tp.Bounds[0]).(*types.Basic); ok && b.IsInteger() {
			lo, hi := intRange(b)
			if n := cv.Int(); n.Cmp(lo) < 0 || n.Cmp(hi) > 0 {
				c.errorf(pos, "%s is a constant parameter of type %s, which does not hold %s%s", tp.Name, tp.Bounds[0], n, widerHint(n, b))
			}
		}
		return
	}
	if cv, ok := arg.(*types.ConstValue); ok {
		c.errorf(pos, "%s is a type parameter, and %s is a constant; pass a type", tp.Name, cv)
		return
	}
	if c.deferBounds {
		// Declarations are still being resolved: whether arg is hashable
		// or ordered depends on fields and methods not all seen yet.
		file := c.file
		c.pendingBounds = append(c.pendingBounds, func() {
			saved := c.file
			c.file = file
			c.checkTypeArg(tp, arg, pos)
			c.file = saved
		})
		return
	}
	if !c.ensureOwner(tp, arg, pos) {
		return
	}
	if fb := tp.FieldsBound(); fb != nil {
		c.checkFieldsArg(tp, fb, arg, pos)
	}
	var markers []string
	_, bare := arg.(*types.TypeParam)
	unhashable := false
	for _, iface := range tp.InterfaceBounds() {
		missing, ok := c.implements(arg, iface)
		if ok {
			continue
		}
		marker := iface.Underlying().(*types.Interface).Marker
		asked := ""
		if a := c.askedAt(tp, marker); a != "" {
			asked = a + ", and "
		}
		before := len(c.errors)
		switch {
		case bare && marker != "":
			markers = append(markers, marker)
		case marker == "hashable":
			c.errorf(pos, "%s%s", asked, c.whyNotHashable(arg))
			unhashable = true
		case marker == "equatable" && (unhashable || !types.IsHashable(arg)) && hasMarkerBound(tp, "hashable"):
			// One cause, one error: what cannot be hashed is reported
			// as that, and the message asks for equals() as well.
		case marker == "trivial" && c.gpuBounds:
			fix := "make it a @c struct of numbers"
			if b, ok := arg.(*types.Basic); ok && (b.Kind == types.String || b.Kind == types.Bytes) {
				fix = "encode it as bytes in a Buffer[u8]"
			}
			c.errorf(pos, "gpu.Buffer[T] holds plain values: %s is not one; %s", arg, fix)
		case marker == "floating" && types.HasUnit(arg):
			c.chapterf(chapterUnits, pos, "%s%s does not satisfy floating: a number with a unit is not floating, as it is not numeric; strip the unit, x as %s", asked, arg, types.WithUnit(types.Underlying(arg).(*types.Basic), nil))
		case marker == "floating":
			c.errorf(pos, "%s%s does not satisfy floating: floating is float, f16, bf16, f32, f64 and the types declared over them; convert the argument, x as float, or write a constant with a point, 3.0", asked, arg)
		default:
			c.errorf(pos, "%s%s does not satisfy %s: %s", asked, arg, iface, missing)
		}
		if marker != "" && len(c.errors) > before {
			// A type that holds a parameter being inferred, List[T]
			// for a hashable one: T is asked the marker too.
			c.attachNeeds(arg, []string{marker}, tp)
		}
	}
	if atp, ok := arg.(*types.TypeParam); ok && len(markers) > 0 {
		// A type parameter passed on to a declaration that asks more of
		// it than its own bound gives.
		var bounds []string
		for _, b := range atp.Bounds {
			if b.String() == "numeric" && strings.Contains(strings.Join(markers, " "), "floating") {
				continue // floating says numeric too
			}
			bounds = append(bounds, b.String())
		}
		bounds = append(bounds, markers...)
		c.errorf(pos, "%s may be any type here, and this needs it to be %s%s; bound it: [%s: %s]", atp.Name, strings.Join(markers, " and "), c.typeAskedVia(tp, markers[0]), atp.Name, strings.Join(bounds, " + "))
		c.attachNeeds(atp, markers, tp)
	}
	if sb := tp.SignatureBound(); sb != nil {
		ok := types.Identical(arg, sb)
		if atp, isParam := arg.(*types.TypeParam); isParam && !ok {
			// Another function's parameter with the same fn bound.
			ok = atp.SignatureBound() != nil && types.Identical(atp.SignatureBound(), sb)
		}
		if !ok {
			c.errorf(pos, "%s does not satisfy the bound %s", arg, sb)
		}
	}
}

// hasMarkerBound reports whether tp is bounded by the named marker.
func hasMarkerBound(tp *types.TypeParam, marker string) bool {
	for _, b := range tp.InterfaceBounds() {
		if it, ok := b.Underlying().(*types.Interface); ok && types.MarkerImplies(it.Marker, marker) {
			return true
		}
	}
	return false
}

// whyNotHashable says what keeps a concrete type from being a map key
// and what to do about it.
func (c *Checker) whyNotHashable(t types.Type) string {
	if types.StoresSecret(t) {
		return fmt.Sprintf("%s cannot be hashed: it holds secrets, and a table finds a key by comparing it, which shows the secret in the time taken; key by a public value, or declassify where the key is meant to be public", t)
	}
	if n, ok := t.(*types.Named); ok && n.Method("equals") != nil && n.Method("hash") == nil {
		return fmt.Sprintf("%s cannot be hashed: it has an equals() method and no hash(), and values that are equal must hash alike; give it a hash() -> u64 method that agrees with equals", t)
	}
	if n, ok := t.(*types.Named); ok && n.Method("drop") != nil && n.Method("hash") == nil {
		return fmt.Sprintf("%s cannot be hashed: it is a resource, which derives neither equality nor a hash, since two that own different things are not the same for having the same fields; give it equals() and a hash() -> u64 that agrees, or key by something else", t)
	}
	return fmt.Sprintf("%s cannot be hashed, so it cannot be a key of a Map or a member of a Set: it holds something that has no hash (a function, a list, a channel, a handle or a resource); give it a hash() -> u64 method and an equals(), or key by something else", t)
}

// checkIndexMutMethod checks an index_mut method where it is declared:
// it has the shape m[i, j] calls to change an element, and an index
// beside it with the same indices and the same element, since every
// m[i, j] that only reads calls index (docs/operators.md).
func (c *Checker) checkIndexMutMethod(fd *funcDecl) {
	d, sig, n := fd.decl, fd.obj.Sig, fd.obj.Recv
	if sig == nil || n == nil {
		return
	}
	name := n.Obj.Name()
	if d.Receiver.Mode != ast.Mut || len(sig.TypeParams) != 0 || len(sig.Params) == 0 || sig.Result == nil || !sig.ResultMut {
		c.errorf(d.At, "index_mut is what m[i, j] calls to change an element of %s: declare it as fn (m: mut %s) index_mut(i: I) -> mut E, with the indices of its index method", name, name)
		return
	}
	for _, p := range sig.Params {
		if p.Mode != ast.Borrow {
			c.errorf(d.At, "the indices of index_mut are borrowed, as m[i, j] passes them: parameter %s is %s", p.Name, p.Mode)
			return
		}
	}
	params := indexParams(sig)
	ix := n.Method("index")
	if ix == nil {
		c.errorf(d.At, "%s has index_mut but no index, and every m[i, j] that only reads calls index; declare fn (m: %s) index%s -> borrow %s beside it", name, name, params, sig.Result)
		return
	}
	is := ix.Sig
	same := is != nil && is.ResultBorrow && !is.ResultMut && is.Result != nil && types.Identical(is.Result, sig.Result) && len(is.Params) == len(sig.Params)
	for i := 0; same && i < len(sig.Params); i++ {
		same = types.Identical(is.Params[i].Type, sig.Params[i].Type)
	}
	if !same {
		c.errorf(d.At, "index_mut and index of %s disagree: m[i, j] reads with one and changes with the other, so they take the same indices and give the same element; declare fn (m: %s) index%s -> borrow %s", name, name, params, sig.Result)
	}
}

// checkHashMethod checks a hash() method where it is declared: it has
// the shape the Map calls, and its type can be compared, since a key
// that hashes is also tested for equality.
func (c *Checker) checkHashMethod(fd *funcDecl) {
	d, sig, n := fd.decl, fd.obj.Sig, fd.obj.Recv
	if sig == nil || n == nil {
		return
	}
	if d.Receiver.Mode != ast.Borrow || len(sig.Params) != 0 || sig.Result == nil || !types.Identical(sig.Result, types.Typ[types.U64]) || len(d.TypeParams) > 0 {
		c.errorf(d.At, "hash is what makes %s a map key: declare it as fn (x: %s) hash() -> u64, with no parameters", n.Obj.Name(), n.Obj.Name())
		return
	}
	self := types.Type(n)
	if len(n.TypeParams) > 0 {
		args := make([]types.Type, len(n.TypeParams))
		for i, tp := range n.TypeParams {
			args[i] = types.ParamArg(tp)
		}
		self = n.Instantiate(args)
	}
	if !types.IsEquatable(self) && len(n.TypeParams) == 0 {
		c.errorf(d.At, "%s has a hash() method but cannot be compared with ==: a map key is hashed and then compared, so give %s an equals(other: %s) -> bool method that agrees with hash", n.Obj.Name(), n.Obj.Name(), n.Obj.Name())
	}
}

// ---------------------------------------------------------------------------
// Signatures

func (c *Checker) signatureOf(d *ast.FuncDecl, scope *types.Scope, tps []*types.TypeParam) *types.Signature {
	sig := &types.Signature{TypeParams: tps, ResultBorrow: d.ResultMut, ResultMut: d.ResultMut, From: d.From, Variadic: d.Variadic}
	if d.Variadic && d.Extern == "" {
		c.errorf(d.At, "only an extern \"c\" function can be variadic")
	} else if d.Variadic && len(d.Params) == 0 {
		c.errorf(d.At, "a variadic C function needs at least one fixed parameter")
	}
	for _, prm := range d.Params {
		mode, shared, ptype := prm.Mode, prm.Shared, prm.Type
		if rt, ok := prm.Type.(*ast.RefType); ok && rt.Shared && mode == ast.Borrow && hasAttr(d.Attrs, "kernel") {
			if _, ok := rt.Elem.(*ast.ArrayType); ok {
				// tile: shared [N]T in a kernel, its group's memory
				// before #608 step 12 made shared the handle's word.
				c.fixf(rt.At, c.edit("Write group", rt.At.Offset, rt.At.Offset+len("shared"), "group"),
					"a kernel's workgroup memory is written group [N]T: shared is the handle's word (SPEC §2.3)")
				mode, shared, ptype = ast.Mut, true, rt.Elem
			}
		}
		pt := c.typeOf(ptype, scope)
		if prm.Variadic {
			if isView(pt) {
				c.errorf(prm.At, "the variadic parameter %s cannot hold slices: a slice is a borrow and is no element of another (SPEC §2.2)", prm.Name)
			}
			pt = &types.Slice{Elem: pt}
		}
		sig.Params = append(sig.Params, &types.Param{Name: prm.Name, Mode: mode, Type: pt, Variadic: prm.Variadic, Shared: shared})
		if shared && !hasAttr(d.Attrs, "kernel") {
			c.errorf(prm.At, "%s: group is a kernel's workgroup memory, which only a @kernel(workgroup: N) function has: write %s: mut %s, or make %s a kernel", prm.Name, prm.Name, pt, d.Name)
		}
		if isView(pt) && prm.Mode == ast.Own && !prm.Variadic {
			c.errorf(prm.At, "parameter %s is a slice, which is a borrow; it cannot be passed by own", prm.Name)
		}
	}
	if d.Extern != "" {
		for i, p := range sig.Params {
			c.refuseHalfInC(d.Params[i].At, p.Type, "parameter "+p.Name)
			if c.crossingDecl(d) {
				c.externParamCrossing(d, d.Params[i], p.Type)
			}
		}
	}
	if d.Result != nil {
		if b, ok := d.Result.(*ast.BorrowType); ok {
			// -> borrow T is the type borrow T, what an arena made, as
			// anywhere else. Of another type it is a borrowed result,
			// written until #608 step 11's part 7 (docs/borrowed-results.md).
			if elem := c.typeOf(b.Elem, scope); types.IsArenaType(elem) {
				sig.Result = &types.Ptr{Elem: elem, Arena: true}
			} else {
				sig.Result, sig.ResultBorrow = elem, true
			}
		} else {
			sig.Result = c.typeOf(d.Result, scope)
		}
		if d.Extern != "" {
			c.refuseHalfInC(d.Result.Pos(), sig.Result, "the result")
			if c.crossingDecl(d) {
				c.externResultCrossing(d, d.Result.Pos(), sig.Result)
			}
		}
		if arenaView(sig.Result) {
			// -> Option[borrow Node]: a borrow, as its type says.
			sig.ResultBorrow = true
		}
		if isSlice(sig.Result) {
			// -> []T: a slice result views a borrowed parameter, as its
			// type says (#608 step 11, part 4; docs/borrowed-results.md,
			// question 1). checkBorrowResult finds which.
			if b, ok := d.Result.(*ast.BorrowType); ok && d.From == "" && b.At.IsValid() {
				fix := &token.Fix{Title: "Take out borrow: the type says it", Edits: []token.Edit{{File: c.file, Off: b.At.Offset, End: b.Elem.Pos().Offset}}}
				c.fixf(b.At, fix, "a slice result is a borrow by its type: write -> %s", sig.Result)
			}
			sig.ResultBorrow = true
		}
	}
	return sig
}

func (c *Checker) resolveSignature(p *pkg, fd *funcDecl) {
	d := fd.decl
	var tps []*types.TypeParam
	for i, tp := range d.TypeParams {
		tps = append(tps, &types.TypeParam{Name: tp.Name, Index: i})
	}
	scope := p.Scope
	var recvNamed *types.Named
	if d.Owner != nil {
		c.resolveAssoc(p, fd)
		return
	}
	if d.Receiver != nil {
		// The receiver type names the type and binds its type parameters:
		// fn (l: List[T]) push(...).
		rt, ok := d.Receiver.Type.(*ast.NamedType)
		if !ok || len(rt.Path) != 1 {
			c.errorf(d.Receiver.At, "a method receiver must be a type declared in this package")
			return
		}
		tn, ok := p.Scope.LookupLocal(rt.Path[0]).(*types.TypeName)
		if !ok {
			if p.Name == "prelude" {
				// Methods on basic types live in the prelude.
				if u, ok := c.universe.LookupLocal(rt.Path[0]).(*types.TypeName); ok {
					if b, ok := u.Type.(*types.Basic); ok {
						c.resolveBasicMethod(p, fd, b, tps)
						return
					}
				}
			}
			c.errorf(d.Receiver.At, "%s is not a type declared in this package; methods are declared in the package that declares the type (SPEC §3.1)", rt.Path[0])
			return
		}
		named, ok := tn.Type.(*types.Named)
		if !ok {
			c.errorf(d.Receiver.At, "%s is not a struct, enum, or named type", rt.Path[0])
			return
		}
		recvNamed = named
		if c.wireDerivedError(named, d) {
			return
		}
		if len(rt.Args) != len(named.TypeParams) {
			c.errorf(d.Receiver.At, "receiver %s must name all %d type parameter(s) of %s", rt.Path[0], len(named.TypeParams), rt.Path[0])
			return
		}
		scope = types.NewScope(p.Scope)
		for i, a := range rt.Args {
			an, ok := a.(*ast.NamedType)
			if !ok || len(an.Path) != 1 || len(an.Args) != 0 {
				c.errorf(a.Pos(), "receiver type arguments must be plain names binding the type's parameters")
				continue
			}
			if u := named.TypeParams[i].Unit; u != nil {
				c.declare(scope, an.Path[0], u, a.Pos())
				continue
			}
			tn := types.NewTypeName(an.Path[0], a.Pos(), nil)
			tn.Type = named.TypeParams[i]
			c.declare(scope, an.Path[0], tn, a.Pos())
		}
	}
	scope = c.typeParamScope(scope, d.TypeParams, tps)
	sig := c.signatureOf(d, scope, tps)
	c.paramForms(p, fd, d, sig, "")
	if d.Where != nil {
		c.resolveWhere(d.Where, scope, fd.obj, d.Receiver != nil && recvNamed != nil)
	}
	if d.Receiver != nil && recvNamed != nil {
		recvT := types.Type(recvNamed)
		if len(recvNamed.TypeParams) > 0 {
			args := make([]types.Type, len(recvNamed.TypeParams))
			for i, tp := range recvNamed.TypeParams {
				args[i] = types.ParamArg(tp)
			}
			recvT = recvNamed.Instantiate(args)
		}
		sig.Recv = &types.Param{Name: d.Receiver.Name, Mode: d.Receiver.Mode, Type: recvT}
		fd.obj.Recv = recvNamed
		if prev := recvNamed.Method(d.Name); prev != nil {
			c.errorf(d.At, "method %s is already declared on %s at %s", d.Name, recvNamed, prev.Pos())
		} else if prev := recvNamed.AssocFunc(d.Name); prev != nil {
			c.errorf(d.At, "%s has a function %s.%s, declared at %s; a function on the type and a method may not share a name, so that %s.%s and x.%s are told apart by more than what stands before the dot", recvNamed, recvNamed, d.Name, prev.Pos(), recvNamed, d.Name, d.Name)
		} else {
			recvNamed.AddMethod(fd.obj)
		}
		if d.Name == "drop" {
			if d.Receiver.Mode != ast.Own || len(sig.Params) != 0 || sig.Result != nil {
				c.errorf(d.At, "drop is the destructor: declare it as fn (x: own %s) drop() with no parameters and no result", recvNamed.Obj.Name())
			}
		}
	}
	c.checkBorrowResult(d, sig)
	fd.obj.Sig = sig
	fd.scope = scope
}

// resolveAssoc resolves a function declared on a type, `fn T[A].name()`.
// It has no receiver: it is a function of the package that lives in
// the type's namespace, generic in the type's parameters, under the
// names written, and then in its own. The parameters are its own
// objects with the bounds the type declares, so a where clause may
// narrow one for this function alone.
func (c *Checker) resolveAssoc(p *pkg, fd *funcDecl) {
	d := fd.decl
	own := d.Owner
	tn, ok := p.Scope.LookupLocal(own.Path[0]).(*types.TypeName)
	if !ok && p.Name == "prelude" && len(own.Args) == 0 {
		// Functions on basic types live in the prelude.
		if u, isType := c.universe.LookupLocal(own.Path[0]).(*types.TypeName); isType {
			if b, isBasic := u.Type.(*types.Basic); isBasic {
				c.resolveBasicAssoc(p, fd, b)
				return
			}
		}
	}
	if !ok {
		c.errorf(own.At, "%s is not a type declared in this package; a function is declared on a type, fn %s.%s(...), in the package that declares the type (SPEC §3.1)", own.Path[0], own.Path[0], d.Name)
		return
	}
	named, ok := tn.Type.(*types.Named)
	if !ok {
		c.errorf(own.At, "%s is not a struct, an enum or a named type, and has no functions of its own", own.Path[0])
		return
	}
	if len(own.Args) != len(named.TypeParams) {
		var names []string
		for _, tp := range named.TypeParams {
			names = append(names, tp.Name)
		}
		c.errorf(own.At, "%s has %d type parameter(s): name each of them, as in fn %s[%s].%s(...)", own.Path[0], len(named.TypeParams), own.Path[0], strings.Join(names, ", "), d.Name)
		return
	}
	var tps []*types.TypeParam
	var decls []*ast.TypeParam
	renamed := map[*types.TypeParam]types.Type{}
	for i, a := range own.Args {
		an := a.(*ast.NamedType)
		tp := &types.TypeParam{Name: an.Path[0], Index: i}
		if named.TypeParams[i].Unit != nil {
			types.NewUnitParam(tp, an.At)
		}
		renamed[named.TypeParams[i]] = tp
		tps = append(tps, tp)
		decls = append(decls, &ast.TypeParam{At: an.At, Name: an.Path[0]})
	}
	for i, tp := range tps {
		orig := named.TypeParams[i]
		for _, b := range orig.Bounds {
			tp.Bounds = append(tp.Bounds, types.Subst(b, renamed))
		}
		for name, t := range orig.Assoc {
			if tp.Assoc == nil {
				tp.Assoc = map[string]types.Type{}
			}
			tp.Assoc[name] = types.Subst(t, renamed)
		}
		for name, bs := range orig.AssocBounds {
			if tp.AssocBounds == nil {
				tp.AssocBounds = map[string][]types.Type{}
			}
			for _, b := range bs {
				tp.AssocBounds[name] = append(tp.AssocBounds[name], types.Subst(b, renamed))
			}
		}
	}
	for i, tp := range d.TypeParams {
		tps = append(tps, &types.TypeParam{Name: tp.Name, Index: len(own.Args) + i})
		decls = append(decls, tp)
	}
	scope := c.typeParamScope(p.Scope, decls, tps)
	sig := c.signatureOf(d, scope, tps)
	c.paramForms(p, fd, d, sig, "")
	if d.Where != nil {
		c.resolveWhere(d.Where, scope, fd.obj, false)
	}
	c.checkBorrowResult(d, sig)
	fd.obj.Sig = sig
	fd.obj.Recv = named // its name: package.Type.name
	fd.scope = scope
	if d.Name == "from_literal" {
		self := types.Type(named)
		if len(tps) > 0 {
			args := make([]types.Type, len(tps))
			for i, tp := range tps {
				args[i] = types.ParamArg(tp)
			}
			self = named.Instantiate(args)
		}
		c.checkFromLiteral(named, d, sig, self)
	}
	if c.wireDerivedError(named, d) {
		return
	}
	switch {
	case named.AssocFunc(d.Name) != nil:
		c.errorf(d.At, "%s.%s is already declared at %s", named, d.Name, named.AssocFunc(d.Name).Pos())
		return
	case named.Method(d.Name) != nil:
		c.errorf(d.At, "%s has a method %s, declared at %s; a function on the type and a method may not share a name, so that %s.%s and x.%s are told apart by more than what stands before the dot", named, d.Name, named.Method(d.Name).Pos(), named, d.Name, d.Name)
		return
	}
	if en, ok := named.Underlying().(*types.Enum); ok {
		if en.Lookup(d.Name) != nil {
			c.errorf(d.At, "%s has a variant %s, and %s.%s names it; pick another name", named, d.Name, named, d.Name)
			return
		}
	}
	if builtinAssoc(named, d.Name) {
		c.errorf(d.At, "%s.%s is built in for this type; pick another name", named, d.Name)
		return
	}
	named.AddAssocFunc(fd.obj)
}

// builtinAssoc reports whether T.name is one of the operations the
// language defines on the type itself: the ordinal operations of an
// enum without payloads, and the conversions, the non-trapping
// arithmetic and the limits of a type declared over a number.
func builtinAssoc(n *types.Named, name string) bool {
	if en, ok := n.Underlying().(*types.Enum); ok {
		if !EnumOp(name) {
			return false
		}
		for _, v := range en.Variants {
			if len(v.Fields) > 0 {
				return false
			}
		}
		return true
	}
	if !types.IsNumeric(n) {
		return false
	}
	if _, _, ok := IntOp(name); ok {
		return true
	}
	switch name {
	case "truncate", "saturate", "rescale", "min", "max", "epsilon", "add_carry", "sub_borrow":
		return true
	}
	return false
}

// resolveBasicAssoc attaches a prelude function to a basic type, as
// string.with_capacity.
func (c *Checker) resolveBasicAssoc(p *pkg, fd *funcDecl, b *types.Basic) {
	d := fd.decl
	var tps []*types.TypeParam
	for i, tp := range d.TypeParams {
		tps = append(tps, &types.TypeParam{Name: tp.Name, Index: i})
	}
	scope := c.typeParamScope(p.Scope, d.TypeParams, tps)
	sig := c.signatureOf(d, scope, tps)
	c.paramForms(p, fd, d, sig, "")
	c.checkBorrowResult(d, sig)
	fd.obj.Sig = sig
	fd.scope = scope
	if c.basicAssoc[b.Kind] == nil {
		c.basicAssoc[b.Kind] = map[string]*types.Func{}
	}
	c.basicAssoc[b.Kind][d.Name] = fd.obj
}

// resolveBasicMethod attaches a prelude method to a basic type.
func (c *Checker) resolveBasicMethod(p *pkg, fd *funcDecl, b *types.Basic, tps []*types.TypeParam) {
	d := fd.decl
	scope := c.typeParamScope(p.Scope, d.TypeParams, tps)
	sig := c.signatureOf(d, scope, tps)
	c.paramForms(p, fd, d, sig, "")
	sig.Recv = &types.Param{Name: d.Receiver.Name, Mode: d.Receiver.Mode, Type: b}
	fd.obj.Sig = sig
	fd.scope = scope
	if c.basicMethods[b.Kind] == nil {
		c.basicMethods[b.Kind] = map[string]*types.Func{}
	}
	c.basicMethods[b.Kind][d.Name] = fd.obj
}

// conditionalExempt lists the methods the language and the markers
// look for by name, which a where on the receiver's parameters may not
// narrow: whether a type has them is decided once for the type, not
// per instance.
var conditionalExempt = map[string]bool{
	"drop": true, "equals": true, "hash": true, "compare": true,
	"format": true, "message": true, "index": true, "index_mut": true, "update": true,
}

func (c *Checker) resolveWhere(cs []*ast.Constraint, scope *types.Scope, fn *types.Func, method bool) {
	for _, con := range cs {
		nt, ok := con.Left.(*ast.NamedType)
		if !ok || len(nt.Path) == 0 || len(nt.Args) > 0 {
			c.errorf(con.At, "a where clause constrains a type parameter: T: Bound or T.Item == U")
			continue
		}
		tn, ok := scope.Lookup(nt.Path[0]).(*types.TypeName)
		if !ok {
			c.errorf(con.At, "undefined %s", nt.Path[0])
			continue
		}
		tp, ok := tn.Type.(*types.TypeParam)
		if !ok {
			c.errorf(con.At, "%s is not a type parameter", nt.Path[0])
			continue
		}
		switch {
		case len(nt.Path) == 1 && len(con.Bounds) > 0:
			if ownedByType(tp, scope) {
				if !method {
					c.errorf(con.At, "%s belongs to the receiver's type and cannot be narrowed here; bound it on the type", tp.Name)
					continue
				}
				if conditionalExempt[fn.Name()] {
					c.errorf(con.At, "%s is a method the language looks for by name, which a type has or has not for every instance; it cannot be narrowed by a where on %s", fn.Name(), tp.Name)
					continue
				}
				// A method of some instances only: it exists where the
				// receiver's arguments meet these bounds (SPEC §11.8).
				rb := types.RecvBound{Param: tp}
				for _, b := range con.Bounds {
					c.asBound++
					bt := c.typeOf(b, scope)
					c.asBound--
					c.checkBound(tp, bt, b)
					rb.Bounds = append(rb.Bounds, bt)
				}
				fn.RecvWhere = append(fn.RecvWhere, rb)
				continue
			}
			for _, b := range con.Bounds {
				c.asBound++
				bt := c.typeOf(b, scope)
				c.asBound--
				tp.Bounds = append(tp.Bounds, bt)
				c.checkBound(tp, bt, b)
			}
		case len(nt.Path) == 2 && con.Equal != nil:
			if !c.boundHasAssoc(tp, nt.Path[1]) {
				c.errorf(con.At, "%s has no associated type %s; constrain %s with an interface that declares it first", tp.Name, nt.Path[1], tp.Name)
				continue
			}
			if tp.Assoc == nil {
				tp.Assoc = map[string]types.Type{}
			}
			tp.Assoc[nt.Path[1]] = c.typeOf(con.Equal, scope)
		case len(nt.Path) == 2 && len(con.Bounds) > 0:
			// where S.Failure: Error, a bound this function asks of
			// an associated type (#1441).
			if !c.boundHasAssoc(tp, nt.Path[1]) {
				c.errorf(con.At, "%s has no associated type %s; constrain %s with an interface that declares it first", tp.Name, nt.Path[1], tp.Name)
				continue
			}
			if tp.AssocBounds == nil {
				tp.AssocBounds = map[string][]types.Type{}
			}
			for _, b := range con.Bounds {
				c.asBound++
				bt := c.typeOf(b, scope)
				c.asBound--
				tp.AssocBounds[nt.Path[1]] = append(tp.AssocBounds[nt.Path[1]], bt)
			}
		default:
			c.errorf(con.At, "a where clause is T: Bound, T.Item: Bound or T.Item == U")
		}
	}
}

// ownedByType reports whether a type parameter in scope is one of the
// receiver type's own, rather than the method's.
func ownedByType(tp *types.TypeParam, scope *types.Scope) bool {
	for s := scope; s != nil; s = s.Parent {
		for _, obj := range s.Names() {
			if tn, ok := obj.(*types.TypeName); ok && tn.Type == tp {
				// The method's own parameters live in the innermost scope.
				return s != scope
			}
		}
	}
	return false
}

// checkBorrowResult validates `-> borrow T from p`.
func (c *Checker) checkBorrowResult(d *ast.FuncDecl, sig *types.Signature) {
	if !sig.ResultBorrow {
		return
	}
	if sig.ResultMut {
		// A mutable borrow returned is index_mut's only: a place in its
		// mut receiver, used where m[i, j] names a place and gone with
		// the statement (docs/operators.md).
		if d.Name != "index_mut" || d.Receiver == nil || d.Receiver.Mode != ast.Mut || d.From != "" {
			c.errorf(d.At, "-> mut is the result of index_mut only, a place in its mut receiver that m[i, j] assigns: fn (m: mut T) index_mut(i: I) -> mut E; return a borrow, -> borrow %s, or take a fn(mut %s) to change it in place", sig.Result, sig.Result)
			return
		}
		sig.From = d.Receiver.Name
		return
	}
	var borrowed []string
	if d.Receiver != nil && d.Receiver.Mode == ast.Borrow {
		borrowed = append(borrowed, d.Receiver.Name)
	}
	for _, prm := range sig.Params {
		// A slice copies freely and is a borrow all the same: what is
		// reached through it lives as long as what it views.
		if prm.Mode == ast.Borrow && (!types.IsTrivial(prm.Type) || isView(prm.Type)) {
			borrowed = append(borrowed, prm.Name)
		}
	}
	if sig.From != "" {
		for _, b := range borrowed {
			if b == sig.From {
				return
			}
		}
		c.errorf(d.At, "'from %s' must name a borrowed parameter of %s", sig.From, d.Name)
		return
	}
	var arenas []string
	for _, prm := range sig.Params {
		if prm.Mode == ast.Borrow && arenaish(prm.Type) {
			if isArena(prm.Type) {
				arenas = append([]string{prm.Name}, arenas...)
			} else {
				arenas = append(arenas, prm.Name)
			}
		}
	}
	_, written := d.Result.(*ast.BorrowType)
	slice := !written && isSlice(sig.Result)
	switch {
	case d.Receiver != nil && d.Receiver.Mode == ast.Borrow:
		sig.From = d.Receiver.Name
	case slice && len(borrowed) == 0:
		var lent []string
		if d.Receiver != nil && d.Receiver.Mode == ast.Mut {
			lent = append(lent, d.Receiver.Name)
		}
		for _, prm := range sig.Params {
			if prm.Mode == ast.Mut {
				lent = append(lent, prm.Name)
			}
		}
		if len(lent) > 0 {
			// A slice of what is lent mut would let the caller change
			// it while the slice views it.
			c.errorf(d.At, "%s returns a slice, which views what the function borrows, and %s is lent to it mut: a slice result views a borrow that stays unchanged while the slice lives; return a List, or borrow %s without mut", d.Name, lent[0], lent[0])
			break
		}
		c.errorf(d.At, "%s returns a slice, which views what it is given, and it borrows nothing: return a List", d.Name)
	case slice && len(borrowed) > 1 && d.Body != nil:
		// Which it views is read from the body (lies.go, part 7):
		// sig.From is set once the body has said it.
	case slice && len(borrowed) > 1:
		c.errorf(d.At, "%s returns a slice and borrows %s; say which it views with '-> borrow %s from %s'", d.Name, strings.Join(borrowed[:len(borrowed)-1], ", ")+" and "+borrowed[len(borrowed)-1], sig.Result, borrowed[0])
	case arenaView(sig.Result) && len(arenas) > 0:
		// What an arena made, from what the function was given of
		// arenas, which is one arena: the Arena itself if it is given.
		sig.From = arenas[0]
	case len(borrowed) == 1:
		sig.From = borrowed[0]
	case len(borrowed) == 0:
		c.errorf(d.At, "%s returns a borrow but has no borrowed parameter to borrow from; return an owned value instead", d.Name)
	default:
		c.errorf(d.At, "%s returns a borrow and has several borrowed parameters; say which with 'from %s' or 'from %s'", d.Name, borrowed[0], borrowed[1])
	}
}

// ---------------------------------------------------------------------------
// Interface satisfaction and method lookup

// methodRef is the result of looking up a method on a type.
type methodRef struct {
	fn      *types.Func      // declared method, nil for interface methods
	sig     *types.Signature // signature with the receiver's type args applied
	dynamic bool             // dispatched through an interface value
	derefs  int              // ref auto-derefs applied to reach it
}

// lookupMethod finds a method by name on t. It looks through one ref,
// through a type parameter's bound, and at an interface's own methods.
func (c *Checker) lookupMethod(t types.Type, name string) *methodRef {
	derefs := 0
	for {
		switch x := t.(type) {
		case *types.Ref:
			// One handle deep, as a field is reached (#1388): a method
			// through a handle of a handle is not found, and both
			// backends reach a receiver through one.
			if derefs == 1 {
				return nil
			}
			t = x.Elem
			derefs++
			continue
		case *types.Basic:
			if m := c.basicMethods[x.Kind]; m != nil {
				if f := m[name]; f != nil {
					return &methodRef{fn: f, sig: f.Sig, derefs: derefs}
				}
			}
			return nil
		case *types.Named:
			if f := x.Method(name); f != nil {
				if c.unmetWhere(x, f) != "" {
					// Declared for other instances only: absent here,
					// and the error that follows says why.
					return nil
				}
				// Its body says its modes, which whoever asks reads.
				c.ensureModes(f)
				return &methodRef{fn: f, sig: x.MethodSig(f), derefs: derefs}
			}
			if it, ok := x.Underlying().(*types.Interface); ok {
				if m := it.Lookup(name); m != nil {
					// An interface value: associated types are whatever the
					// dynamic value bound; they stay abstract here.
					return &methodRef{sig: m.Sig, dynamic: true, derefs: derefs}
				}
			}
			return nil
		case *types.TypeParam:
			for _, bn := range x.InterfaceBounds() {
				it := bn.Underlying().(*types.Interface)
				m := it.Lookup(name)
				if m == nil {
					continue
				}
				// Rewrite the interface's associated types to this parameter's.
				sub := map[*types.TypeParam]types.Type{}
				for an, ap := range it.AssocParams {
					if a := x.Assoc[an]; a != nil {
						sub[ap] = a
					} else {
						sub[ap] = &types.AssocRef{Param: x, Name: an}
					}
				}
				return &methodRef{sig: types.Subst(m.Sig, sub).(*types.Signature), dynamic: true, derefs: derefs}
			}
			return nil
		case *types.AssocRef:
			// P.Failure with a bound: the bound's methods, as for a
			// type parameter (#1441).
			for _, bn := range x.InterfaceBounds() {
				if m := bn.Underlying().(*types.Interface).Lookup(name); m != nil {
					return &methodRef{sig: m.Sig, dynamic: true, derefs: derefs}
				}
			}
			return nil
		default:
			return nil
		}
	}
}

// unmetWhere says why the method f, declared on n's generic type with a
// where on the type's parameters, does not exist on this instance: ""
// when n's arguments meet every bound. A parameter of the code being
// checked meets a bound its own bounds imply; in the method's own body,
// the type's parameter carries the where's bounds (checkBody).
func (c *Checker) unmetWhere(n *types.Named, f *types.Func) string {
	c.ensureMethod(f)
	if len(f.RecvWhere) == 0 {
		return ""
	}
	sub := map[*types.TypeParam]types.Type{}
	for i, tp := range n.Origin().TypeParams {
		if i < len(n.Args) {
			sub[tp] = n.Args[i]
		}
	}
	for _, rb := range f.RecvWhere {
		arg, ok := sub[rb.Param]
		if !ok {
			continue
		}
		for _, b := range rb.Bounds {
			iface, ok := b.(*types.Named)
			if !ok {
				continue
			}
			if why, ok := c.implements(arg, iface); !ok {
				head := fmt.Sprintf("%s.%s is declared only where %s: %s", n.Obj.Name(), f.Name(), rb.Param.Name, b)
				if it, ok := iface.Underlying().(*types.Interface); ok {
					if asked := c.askedAtRecv(f, rb.Param, it.Marker); asked != "" {
						head += " (" + asked + ")"
					}
				}
				if why == "it is not "+b.String() {
					return fmt.Sprintf("%s, and %s is not %s", head, arg, b)
				}
				return fmt.Sprintf("%s, and %s does not satisfy %s: %s", head, arg, b, why)
			}
		}
	}
	return ""
}

// unmetMethod is unmetWhere for a method looked up by name on t, ""
// when t has no such method or has it.
func (c *Checker) unmetMethod(t types.Type, name string) string {
	for {
		r, ok := t.(*types.Ref)
		if !ok {
			break
		}
		t = r.Elem
	}
	n, ok := t.(*types.Named)
	if !ok {
		return ""
	}
	f := n.Method(name)
	if f == nil {
		return ""
	}
	return c.unmetWhere(n, f)
}

// implements reports whether t satisfies the interface iface. On success it
// records any associated type bindings on t.
func (c *Checker) implements(t types.Type, iface *types.Named) (missing string, ok bool) {
	it, isIface := iface.Underlying().(*types.Interface)
	if !isIface {
		return "not an interface", false
	}
	if it.Marker != "" {
		var sat bool
		switch it.Marker {
		case "copyable":
			if m := types.ConsumingMethod(t); m != "" {
				return m + " takes its receiver", false
			}
			sat = types.IsCopyable(t)
		case "shareable":
			sat = types.IsShareable(t)
		case "trivial":
			sat = types.IsTrivial(t)
		case "equatable":
			sat = types.IsEquatable(t)
		case "hashable":
			sat = types.IsHashable(t)
		case "ordered":
			if why := types.WhyNotOrdered(t); why != "" {
				return "it is not ordered" + orderReason(t, why), false
			}
			sat = true
		case "numeric":
			// A secret has no operator a bound could promise; a number
			// with a unit has them, but not as generic code reads them.
			sat = types.IsNumericMarker(t) && !types.IsSecret(t)
		case "floating":
			sat = types.IsFloatMarker(t)
		case "ring", "field":
			if why := c.notRing(t, it.Marker == "field"); why != "" {
				return why, false
			}
			sat = true
		case "formattable":
			sat = c.formattable(t)
			if !sat {
				if why := c.whyNotFormattable(t); why != "" {
					return why, false
				}
			}
		case "noblock", "noalloc", "nopanic", "realtime":
			// What the type's own operations do is checked where the
			// instance is made (effects.go, instantiation); here only
			// what its type says.
			if why := effectMarkerType(t, it.Marker); why != "" {
				return why, false
			}
			sat = true
		}
		if !sat {
			return "it is not " + it.Marker, false
		}
		return "", true
	}
	// An interface value satisfies itself and any interface whose methods
	// it has.
	if tn, ok := t.(*types.Named); ok && tn.Origin() == iface.Origin() {
		return "", true
	}
	if tp, ok := t.(*types.TypeParam); ok {
		for _, bn := range tp.InterfaceBounds() {
			if bn.Origin() == iface.Origin() {
				return "", true
			}
		}
	}
	if ar, ok := t.(*types.AssocRef); ok {
		for _, bn := range ar.InterfaceBounds() {
			if bn.Origin() == iface.Origin() {
				return "", true
			}
		}
	}
	binds := map[*types.TypeParam]types.Type{}
	for _, m := range it.Methods {
		ref := c.lookupMethod(t, m.Name)
		if ref != nil {
			// Read here as the interface's method: a result it lends
			// from now on would be read as owned (lies.go, part 5).
			c.lendRead(ref.fn)
		}
		if ref == nil {
			if why := c.unmetMethod(t, m.Name); why != "" {
				return fmt.Sprintf("it has no method %s here: %s", m.Name, why), false
			}
			return fmt.Sprintf("it has no method %s", m.Name), false
		}
		want, have := m.Sig, ref.sig
		if r, isRef := t.(*types.Ref); isRef && have.Recv != nil {
			// Through a handle the method reaches the object behind
			// it: one that takes its receiver would move the object out
			// of the box, and a mut one cannot change an immutable ref's
			// (#2012), as a direct call through the handle is refused.
			if have.Recv.Mode == ast.Own {
				return fmt.Sprintf("method %s takes its receiver, and a handle cannot move the object out of its box", m.Name), false
			}
			if have.Recv.Mode == ast.Mut && !r.Mut {
				return fmt.Sprintf("method %s takes its receiver by mut, and the object behind ref %s is immutable", m.Name, r.Elem), false
			}
		}
		if want.Recv != nil && have.Recv != nil && want.Recv.Mode != have.Recv.Mode && !(want.Recv.Mode == ast.Mut && have.Recv.Mode == ast.Borrow) && !(want.Recv.Mode == ast.Own && have.Recv.Mode == ast.Borrow) {
			// A method that only borrows satisfies an interface that
			// offers exclusive access: the caller gives more than it
			// needs. The reverse would let a borrow mutate. One that
			// only borrows satisfies an interface that gives the value
			// up, too: the value is dropped once the method has
			// returned (#608 step 10, the adapter, as for a parameter).
			return fmt.Sprintf("method %s takes its receiver by %s, the interface wants %s", m.Name, have.Recv.Mode, want.Recv.Mode), false
		}
		if len(want.Params) != len(have.Params) {
			return fmt.Sprintf("method %s has %d parameter(s), the interface wants %d", m.Name, len(have.Params), len(want.Params)), false
		}
		for i := range want.Params {
			if !types.Unify(want.Params[i].Type, have.Params[i].Type, binds) {
				return fmt.Sprintf("method %s has the wrong type: %s, the interface wants %s", m.Name, have, want), false
			}
			if why := modeFits(want.Params[i], have.Params[i], "method"); why != "" {
				return fmt.Sprintf("method %s has the wrong type: %s, the interface wants %s; %s", m.Name, have, want, why), false
			}
		}
		// A method whose result lies by its body stands for one that
		// returns it owned: its entry in the interface's table copies
		// it (#608 step 11, part 2b-ii), and a call through a bound
		// copies it in each instance.
		lies := ref.fn != nil && ref.fn.LiesInferred && have.ResultBorrow && !want.ResultBorrow
		if ref.fn != nil && ref.fn.LiesLent && have.ResultBorrow && !want.ResultBorrow {
			// A lent result has no owned form to stand for the
			// interface's (lies.go, part 5).
			return fmt.Sprintf("its method %s lends its result, a part of %s, and the interface wants it as the caller's own", m.Name, have.From), false
		}
		if (want.Result == nil) != (have.Result == nil) || (want.Result != nil && !types.Unify(want.Result, have.Result, binds)) || (want.ResultBorrow != have.ResultBorrow && !lies) {
			return fmt.Sprintf("method %s has the wrong type: %s, the interface wants %s", m.Name, have, want), false
		}
	}
	for _, m := range it.Statics {
		if missing, ok := c.hasStatic(t, it, m); !ok {
			return missing, false
		}
	}
	// type Failure: Error: the binding meets the interface's bound.
	for _, name := range it.AssocOrder {
		ap := it.AssocParams[name]
		b, ok := binds[ap]
		if !ok {
			continue
		}
		for _, bn := range ap.InterfaceBounds() {
			if why, ok := c.implements(b, bn); !ok {
				return fmt.Sprintf("its %s is %s, which does not meet %s's type %s: %s (%s)", name, b, iface.Obj.Name(), name, bn, why), false
			}
		}
	}
	if n, ok := t.(*types.Named); ok {
		for name, ap := range it.AssocParams {
			if b, ok := binds[ap]; ok {
				n.SetAssoc(name, b)
			}
		}
	}
	return "", true
}

// modeFits says why a method's parameter cannot stand for an
// interface's, "" when it can: the modes are the same, or the
// interface keeps the value, `own`, and the method only borrows it
// (#608 step 10, "A, adapter"). The caller then gives the value up as
// the interface says, and it is dropped after the call, by the
// interface value's method table or at the call in a generic
// instance (internal/cgen). The reverse is refused: an interface that
// lends a value cannot be met by a method that keeps it.
func modeFits(want, have *types.Param, what string) string {
	if want.Mode == have.Mode {
		return ""
	}
	if want.Mode == ast.Own && have.Mode == ast.Borrow {
		return ""
	}
	if want.Mode == ast.Borrow && have.Mode == ast.Own {
		return fmt.Sprintf("the interface only lends %s, and the %s keeps it", have.Name, what)
	}
	return fmt.Sprintf("%s is passed by %s there and by %s here", have.Name, want.Mode, have.Mode)
}

func (c *Checker) checkClaims(p *pkg, sd *ast.StructDecl) {
	n := p.Scope.LookupLocal(sd.Name).(*types.TypeName).Type.(*types.Named)
	scope := c.typeParamScope(p.Scope, sd.TypeParams, n.TypeParams)
	var self types.Type = n
	if len(n.TypeParams) > 0 {
		args := make([]types.Type, len(n.TypeParams))
		for i, tp := range n.TypeParams {
			args[i] = types.ParamArg(tp)
		}
		self = n.Instantiate(args)
	}
	for _, claim := range sd.Implements {
		c.asBound++
		it := c.typeOf(claim, scope)
		c.asBound--
		in, ok := it.(*types.Named)
		if !ok {
			c.errorf(claim.Pos(), "%s is not an interface", it)
			continue
		}
		if _, ok := in.Underlying().(*types.Interface); !ok {
			c.errorf(claim.Pos(), "%s is not an interface", it)
			continue
		}
		c.claimModes(n, in.Underlying().(*types.Interface))
		if missing, ok := c.implements(self, in); !ok {
			c.errorf(claim.Pos(), "%s claims to implement %s but %s", sd.Name, in, missing)
		}
	}
}

// ---------------------------------------------------------------------------
// Package-level values

func (c *Checker) checkValueDecl(p *pkg, vd *valueDecl) {
	d := vd.decl
	var want types.Type
	if d.Type != nil {
		want = c.typeOf(d.Type, p.Scope)
	}
	if !c.embed(vd, want) {
		vd.obj.Type = types.Typ[types.Invalid]
		return
	}
	if d.Value == nil && d.Const {
		c.errorf(d.At, "const %s needs a value, which the compiler computes when the program is built: const %s = ...", d.Name, d.Name)
		vd.obj.Type = types.Typ[types.Invalid]
		return
	}
	if d.Value == nil {
		if want == nil {
			c.errorf(d.At, "%s needs a type or an initial value", d.Name)
			want = types.Typ[types.Invalid]
		}
		c.noViewIn(want, "a package-level value", d.At)
		vd.obj.Type = want
		c.noteGlobal(want)
		c.checkGlobalType(d, want)
		return
	}
	// Package-level initializers are checked in a function context with no
	// locals so that the expression machinery applies.
	c.fn = newFuncState(nil, &types.Signature{}, p.Scope, nil)
	op := c.expr(d.Value, want)
	// A bare variant, None, takes its arguments from the written type,
	// as a local let's does; with none written, it says so as a local's
	// does, before the package-level rules see a T? (#2330).
	c.fixOpen(op, want)
	if want == nil && isOpen(op) {
		kw := "let"
		if d.Mutable {
			kw = "let mut"
		}
		op.typ = c.reportOpen(d.Value.Pos(), op, "annotate the variable, "+kw+" "+d.Name+": %s = ...")
		vd.obj.Type = types.Typ[types.Invalid]
		c.fn = nil
		return
	}
	t := c.assignTo(op, want, "initializer of "+d.Name, d.Value.Pos())
	c.consume(op, "initialize "+d.Name)
	if op.borrowed {
		c.errorf(d.At, "%s would hold a borrow at package level; package-level values must own their data", d.Name)
	}
	vd.obj.Type = t
	c.noteGlobal(t)
	c.noViewIn(t, "a package-level value", d.At)
	c.checkGlobalType(d, t)
	c.fn = nil
}

// checkGlobalType holds a package-level value to what every task may
// reach at once (SPEC §6.3, §8): a var is unsynchronised state and
// holds only a trivially copyable type; a let is read by any task and
// must be shareable, as what a task started in a scope or group
// captures must be. A shared T, an interface value or a closure with
// captures at package level would be one task's object in every task's
// hands.
func (c *Checker) checkGlobalType(d *ast.ValueDecl, t types.Type) {
	if t == nil || t == types.Typ[types.Invalid] {
		return
	}
	if d.Mutable {
		if !types.IsTrivial(t) {
			c.errorf(d.At, "package-level let mut %s has type %s, which is not trivially copyable; a package-level let mut is unsynchronised shared state and may only hold scalars. Use a let, or pass the value to the tasks that need it", d.Name, t)
		}
		return
	}
	if !types.IsTrivial(t) && !types.IsShareable(t) {
		c.errorf(d.At, "package-level value %s has type %s, which is not shareable: every task can reach a package-level value, and a value of this type belongs to one task (SPEC §6.3). Make it a sync.Frozen if it is only read, put it behind a sync.Mutex if it changes, or make it a local and pass it to the code that needs it", d.Name, t)
	}
}

// maxEmbed bounds the file an @embed names: it becomes a literal in the
// generated code.
const maxEmbed = 256 << 20

// embed gives a package-level let marked @embed("PATH") its value: the
// contents of the file at PATH, relative to the directory of the
// declaring file and inside it, as a string. It reports false when the
// declaration is in error.
func (c *Checker) embed(vd *valueDecl, want types.Type) bool {
	d := vd.decl
	var at *ast.Attr
	for _, a := range d.Attrs {
		if a.Name == "embed" {
			at = a
		}
	}
	if at == nil {
		return true
	}
	c.file = vd.file
	if d.Const {
		c.fixf(d.Kw, c.edit("Declare "+d.Name+" with let", d.Kw.Offset, d.Kw.Offset+len("const"), "let"),
			"@embed gives %s its value, the contents of the file, which is already fixed when the program is built; declare it with let", d.Name)
		return false
	}
	if d.Value != nil && !d.Embedded {
		c.errorf(d.Value.Pos(), "@embed gives %s its value, the contents of the file; write let %s: string with no = ...", d.Name, d.Name)
		return false
	}
	if d.Mutable {
		c.fixf(d.Kw, &token.Fix{Title: "Declare " + d.Name + " with let", Edits: []token.Edit{{File: c.file, Off: d.Kw.Offset, End: d.Kw.Offset + len("mut"), New: "let"}}},
			"an embedded value is a let: the file's contents are fixed when the program is built")
		return false
	}
	if want == nil || !types.Identical(want, types.Typ[types.String]) {
		c.errorf(d.At, "@embed makes a string: declare it let %s: string", d.Name)
		return false
	}
	var lit *ast.BasicLit
	if len(at.Args) == 1 {
		lit, _ = at.Args[0].(*ast.BasicLit)
	}
	if lit == nil || lit.Kind != token.STRING && lit.Kind != token.RAWSTRING {
		c.errorf(at.At, "@embed takes the path of one file, as a string literal: @embed(\"data/words.txt\")")
		return false
	}
	rel := lit.Lit
	if lit.Kind == token.STRING {
		rel = lexer.Unescape(rel)
	}
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel)))
	if rel == "" || strings.HasPrefix(rel, "/") || filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" ||
		clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(rel, "\\") {
		c.errorf(lit.At, "@embed names a file below the directory of %s, with slashes and no ..: %q is not one", filepath.Base(vd.file), rel)
		return false
	}
	path := filepath.Join(filepath.Dir(vd.file), filepath.FromSlash(clean))
	st, err := os.Stat(path)
	switch {
	case err != nil:
		c.errorf(lit.At, "@embed: %s does not exist", clean)
		return false
	case !st.Mode().IsRegular():
		c.errorf(lit.At, "@embed: %s is not a regular file", clean)
		return false
	case st.Size() > maxEmbed:
		c.errorf(lit.At, "@embed: %s is %d bytes, more than the %d an embedded file may be", clean, st.Size(), maxEmbed)
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		c.errorf(lit.At, "@embed: %v", err)
		return false
	}
	// A raw literal holds the bytes as they are; the backends write it
	// out escaped.
	d.Value = &ast.BasicLit{At: lit.At, Kind: token.RAWSTRING, Lit: string(data)}
	d.Embedded = true
	if c.info.Embeds == nil {
		c.info.Embeds = map[string]bool{}
	}
	c.info.Embeds[path] = true
	return true
}

// hosted refuses, for a freestanding target, what needs the runtime's
// scheduler: tasks and channels (docs/freestanding.md). Concurrency is
// the host's there; it calls into the program from whatever context it
// runs.
func (c *Checker) hosted(pos token.Pos, what string) {
	if c.cfg.Target.NoTasks() {
		c.errorf(pos, "%s needs tasks, and %s has none: a freestanding program is called by its host, which does its own scheduling", what, c.cfg.Target)
	}
}

// halfInside reports whether a struct or an array holds a 16-bit float.
func halfInside(t types.Type, depth int) bool {
	if depth > 16 {
		return false
	}
	switch u := types.Underlying(t).(type) {
	case *types.Basic:
		return u.IsHalf()
	case *types.Array:
		return halfInside(u.Elem, depth+1)
	case *types.Struct:
		for _, f := range u.Fields {
			if halfInside(f.Type, depth+1) {
				return true
			}
		}
	}
	return false
}

// refuseHalfInC refuses a 16-bit float passed to or from C by value
// where C cannot spell one: it is a _Float16 or a __bf16 there, which
// the C ABIs of amd64 and arm64 pass in a vector register (docs/f16.md,
// step 4), and wasm32's C, as any other target's, has neither. Through
// a pointer, or as a field, one is its two bytes on every target.
func (c *Checker) refuseHalfInC(pos token.Pos, t types.Type, what string) {
	if _, isStruct := types.Underlying(t).(*types.Struct); isStruct && halfInside(t, 0) {
		// C passes a struct of _Float16 or __bf16 in vector registers
		// (an HFA on arm64, SSE on amd64), and the program's struct of
		// two-byte fields would go in integer ones.
		c.errorf(pos, "%s of a C function is %s, which holds a 16-bit float, by value: C passes such a struct in vector registers; pass a pointer to it, *%s, or its fields", what, t, t)
		return
	}
	b, ok := types.Underlying(t).(*types.Basic)
	if !ok || !b.IsHalf() {
		return
	}
	switch c.cfg.Target.Resolve().Arch {
	case "amd64", "arm64":
		return
	}
	c.errorf(pos, "%s of a C function is %s by value, which C on %s cannot pass, having no _Float16 or __bf16 there: pass %s.to_bits(x), a u16, and take a uint16_t in C", what, map[types.BasicKind]string{types.F16: "an f16", types.BF16: "a bf16"}[b.Kind], c.cfg.Target.Resolve(), b)
}

// strbufGone is the hint for a strbuf, the builder #608 step 6 merged
// into string.
// intGone says what replaced each integer type that step 5 of #608
// removed: a length, an index, a count and an offset are int, and bits
// are a fixed-width unsigned type.
var intGone = map[string]string{
	"size":   "size is gone, a length, an index or a count is an int",
	"offset": "offset is gone, a position or a distance is an int",
	"uint":   "uint is gone: write u64 for bits, int for a count",
}

const strbufGone = "strbuf is gone, a mut string grows: `let mut s = \"\"` then s.push(t), s += t, s.push_byte(b); string.with_capacity(n) reserves room"
