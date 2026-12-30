package cgen

import (
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// Coverage in the LLVM backend (SPEC §10). The blocks are the ones the C
// backend counts: the plan of cover.go is made from the syntax tree and
// knows nothing of a backend. The counters, the block table and their
// registration stay in the bridging C unit (coverData), which also holds
// the code that remains C, the generic instances above all; the counter
// array has external linkage there, and the IR writes the same slots of
// it, so one profile comes out whichever side a block's code is on.

// llCoverCounters is the counter array of the C unit, as the IR names it.
const llCoverCounters = "dx_cov_"

// GenerateLLVMCover is GenerateLLVM for a coverage build.
func GenerateLLVMCover(info *checker.Info, opts CoverOptions) (c string, ll string, err error) {
	plan, err := newCoverPlan(info, opts)
	if err != nil {
		return "", "", err
	}
	return generateLLVM(info, false, plan)
}

// GenerateLLVMTests is GenerateTests under the LLVM backend: the C unit
// with the entry point that lists and runs the tests, and the IR of the
// functions it calls.
func GenerateLLVMTests(info *checker.Info) (c string, ll string, err error) {
	return generateLLVM(info, true, nil)
}

// GenerateLLVMTestsCover is GenerateLLVMTests for a coverage build.
func GenerateLLVMTestsCover(info *checker.Info, opts CoverOptions) (c string, ll string, err error) {
	plan, err := newCoverPlan(info, opts)
	if err != nil {
		return "", "", err
	}
	return generateLLVM(info, true, plan)
}

// generateLLVM is generate for the LLVM backend: the bridging C unit and
// the IR unit of a program, or of a package's tests.
func generateLLVM(info *checker.Info, tests bool, cov *coverPlan, effects ...bool) (c string, ll string, err error) {
	return generateLLVMWith(info, tests, cov, "", effects...)
}

// generateLLVMWith is generateLLVM, for a debug build when debugFile is
// not empty: the name the C unit will be compiled under (llvmdebug.go).
func generateLLVMWith(info *checker.Info, tests bool, cov *coverPlan, debugFile string, effects ...bool) (c string, ll string, err error) {
	g := newGen(info)
	g.effects = len(effects) > 0 && effects[0]
	// A test build reports a failed check as a fast C build does: with
	// its values and place (llvm.go, checkIndexAt).
	g.sites = tests
	if g.main == nil {
		return "", "", &Error{"no main package"}
	}
	g.cov = cov.unit(nil)
	g.bridge = true
	g.ll = newLLGen(g)
	if debugFile != "" {
		g.debug, g.genFile = true, debugFile
		g.ll.dbg = newLLDebug()
	} else {
		g.ll.leaves = g.staticFuncs(g.main)
	}
	g.pre.WriteString("typedef struct dx_unit_ { char _; } dx_unit_;\n")
	var mainFn *types.Func
	for _, d := range info.Decls[g.main] {
		if d.Func == nil || d.Func.Sig == nil {
			continue
		}
		if generic(d.Func) {
			continue
		}
		g.instance(d.Func, nil)
		if d.Func.Name() == "main" && d.Func.Recv == nil {
			mainFn = d.Func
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
		return "", "", &Error{"no main function"}
	}
	g.seedExports()
	g.seeded = true
	g.emitGlobals()
	if tests {
		g.emitBatchReset()
	}
	g.drain()
	if len(g.errs) > 0 {
		return "", "", &Error{strings.Join(g.errs, "\n")}
	}
	if len(g.ll.errs) > 0 {
		return "", "", &Error{strings.Join(g.ll.errs, "\n")}
	}
	// The entry point calls main, or a test, through its C thunk, as any
	// C code does.
	var out strings.Builder
	g.writeUnit(&out)
	out.WriteString(g.ll.dbgKeepTypes())
	if tests {
		g.emitTestMain(&out, info.Tests)
	} else {
		g.emitMain(&out, mainFn)
	}
	c, ll = g.ll.privatize(out.String(), g.ll.unit())
	return c, ll, nil
}

// coverStmt counts the block that statement s opens, if it opens one.
func (l *llGen) coverStmt(s ast.Stmt) {
	if l.g.cov == nil {
		return
	}
	if b := l.g.cov.plan.stmts[s]; b != nil {
		l.coverCount(l.g.cov.slot(b))
	}
}

// coverExpr counts the block that expression e is, if it is one.
func (l *llGen) coverExpr(e ast.Expr) {
	if l.g.cov == nil {
		return
	}
	if b := l.g.cov.plan.exprs[e]; b != nil {
		l.coverCount(l.g.cov.slot(b))
	}
}

// coverCount writes counter i as DX_COV does in C: a store of 1, which
// is a 1 from any number of threads, or an atomic add when counting.
func (l *llGen) coverCount(i int) {
	if l.fn == nil || l.fn.term {
		return
	}
	if l.g.cov.plan.count {
		l.declare(llCoverCounters, "@"+llCoverCounters+" = external global [0 x i64]")
		p := l.tmp()
		l.emit("%s = getelementptr inbounds [0 x i64], ptr @%s, i64 0, i64 %d", p, llCoverCounters, i)
		l.emit("atomicrmw add ptr %s, i64 1 monotonic", p)
		return
	}
	l.declare(llCoverCounters, "@"+llCoverCounters+" = external global [0 x i8]")
	p := l.tmp()
	l.emit("%s = getelementptr inbounds [0 x i8], ptr @%s, i64 0, i64 %d", p, llCoverCounters, i)
	l.emit("store i8 1, ptr %s", p)
}
