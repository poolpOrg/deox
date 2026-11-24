package cgen

import (
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"

	"github.com/poolpOrg/aljunalang/internal/ast"
	"github.com/poolpOrg/aljunalang/internal/checker"
	"github.com/poolpOrg/aljunalang/internal/lexer"
	"github.com/poolpOrg/aljunalang/internal/token"
	"github.com/poolpOrg/aljunalang/internal/types"
)

// Coverage builds (SPEC §10) count the basic blocks that run. The model
// is Go's: a block is a run of statements entered only at its top, so a
// statement that may leave or that holds code of its own (an if, a loop,
// a match, a closure, a ?, an `or return`) ends its block, and what it
// holds are blocks themselves. The condition of an else-if is one too.
// Blocks are found once, from the syntax
// tree and the tokens of each file, and keyed by syntax node: every
// instance of a generic function, and every copy of a deferred statement,
// writes the one counter of its source. The generator asks at each
// statement and at each expression that is a block of its own (coverStmt,
// coverExpr) and writes a store when the answer is yes. A unit's counters
// and the table saying where each block is are static data (coverData)
// that the runtime reads when the process ends.

// CoverOptions selects what a coverage build instruments.
type CoverOptions struct {
	// Count makes the counters count, with atomic adds, instead of
	// recording that a block ran (Go's -covermode=count and =set).
	Count bool
	// Package reports whether a package is instrumented.
	Package func(*types.Package) bool
	// FileName is the name a source file goes by in the profile, given
	// the path the checker read it from; nil keeps the path.
	FileName func(path string) string
}

// GenerateTestsCover is GenerateTests for a coverage build. Code in
// _test.aj files is never counted.
func GenerateTestsCover(info *checker.Info, opts CoverOptions) (string, error) {
	plan, err := newCoverPlan(info, opts)
	if err != nil {
		return "", err
	}
	return generate(info, true, plan)
}

// GeneratePackagesCover is GeneratePackages for a coverage build, with
// line directives as well when debug is set.
func GeneratePackagesCover(info *checker.Info, opts CoverOptions, debug bool) ([]Unit, error) {
	plan, err := newCoverPlan(info, opts)
	if err != nil {
		return nil, err
	}
	// Not exact under -g: the debug unit is the coverage unit with
	// #line directives added, and nothing is inlined at -O0 anyway.
	return generatePackages(info, false, debug, false, plan)
}

// coverBlock is one basic block: where it is and how many statements
// it holds.
type coverBlock struct {
	pkg            *types.Package
	file           int // index into coverPlan.files
	l0, c0, l1, c1 int // from line.col up to, not including, line.col
	stmts          int
}

// coverPlan is the blocks of a program, shared by its units.
type coverPlan struct {
	count  bool
	files  []string
	blocks []*coverBlock // in source order within a package
	stmts  map[ast.Stmt]*coverBlock
	exprs  map[ast.Expr]*coverBlock
}

// coverUnit is the counters of one translation unit: those of the blocks
// it owns, whether or not it emits them, then those of the blocks of
// other packages whose code it holds a copy of (generic instances).
type coverUnit struct {
	plan   *coverPlan
	slots  map[*coverBlock]int
	blocks []*coverBlock
}

func newCoverPlan(info *checker.Info, opts CoverOptions) (*coverPlan, error) {
	plan := &coverPlan{count: opts.Count, stmts: map[ast.Stmt]*coverBlock{}, exprs: map[ast.Expr]*coverBlock{}}
	for _, p := range info.Packages {
		if opts.Package == nil || !opts.Package(p) {
			continue
		}
		byFile := map[string]*coverFile{}
		for _, d := range info.Decls[p] {
			if d.File == "" || strings.HasSuffix(d.File, "_test.aj") {
				continue
			}
			cf := byFile[d.File]
			if cf == nil {
				src, err := os.ReadFile(d.File)
				if err != nil {
					return nil, fmt.Errorf("coverage: reading the source of package %s: %w", p.Path, err)
				}
				name := d.File
				if opts.FileName != nil {
					name = opts.FileName(d.File)
				}
				cf = newCoverFile(plan, p, name, src)
				byFile[d.File] = cf
			}
			switch x := d.Decl.(type) {
			case *ast.FuncDecl:
				if x.Body != nil {
					cf.walk(reflect.ValueOf(x.Body))
				}
			case *ast.ValueDecl:
				cf.walk(reflect.ValueOf(x))
			}
		}
	}
	return plan, nil
}

// unit starts the counters of a unit: of package pkg, or of the whole
// program when pkg is nil.
func (plan *coverPlan) unit(pkg *types.Package) *coverUnit {
	if plan == nil {
		return nil
	}
	u := &coverUnit{plan: plan, slots: map[*coverBlock]int{}}
	for _, b := range plan.blocks {
		if pkg == nil || b.pkg == pkg {
			u.slot(b)
		}
	}
	return u
}

func (u *coverUnit) slot(b *coverBlock) int {
	if i, ok := u.slots[b]; ok {
		return i
	}
	u.slots[b] = len(u.blocks)
	u.blocks = append(u.blocks, b)
	return len(u.blocks) - 1
}

// coverStmt counts the block that statement s opens, if it opens one.
func (g *Gen) coverStmt(s ast.Stmt) {
	if g.cov == nil {
		return
	}
	if b := g.cov.plan.stmts[s]; b != nil {
		g.w("AJ_COV(%d);", g.cov.slot(b))
	}
}

// coverExpr counts the block that expression e is, if it is one: a match
// arm or a closure written without braces, or the jump of an `or`.
func (g *Gen) coverExpr(e ast.Expr) {
	if g.cov == nil {
		return
	}
	if b := g.cov.plan.exprs[e]; b != nil {
		g.w("AJ_COV(%d);", g.cov.slot(b))
	}
}

// coverData is the unit's counters, its block table and the constructor
// that hands both to the runtime; nothing for a unit that counts nothing.
func (g *Gen) coverData() string {
	if g.cov == nil || len(g.cov.blocks) == 0 {
		return ""
	}
	u := g.cov
	var sb strings.Builder
	n := len(u.blocks)
	sb.WriteString("\n/* coverage: one counter per basic block */\n")
	// Under the LLVM backend the IR counts in the same array
	// (llvmcover.go), so it is not this unit's alone.
	static := "static "
	if g.bridge {
		static = ""
	}
	if u.plan.count {
		fmt.Fprintf(&sb, static+"uint64_t aj_cov_[%d];\n#define AJ_COV(i) ((void)__atomic_fetch_add(&aj_cov_[i], 1, __ATOMIC_RELAXED))\n", n)
	} else {
		// A store of 1 from several threads at once is still a 1.
		fmt.Fprintf(&sb, static+"unsigned char aj_cov_[%d];\n#define AJ_COV(i) (aj_cov_[i] = 1)\n", n)
	}
	sb.WriteString("static const char *const aj_cov_files_[] = {")
	for _, f := range u.plan.files {
		fmt.Fprintf(&sb, "\n\t%s,", cString(f))
	}
	sb.WriteString("\n};\n")
	fmt.Fprintf(&sb, "static const aj_cov_block aj_cov_blocks_[%d] = {\n", n)
	for _, b := range u.blocks {
		fmt.Fprintf(&sb, "\t{ %d, %d, %d, %d, %d, %d },\n", b.file, b.l0, b.c0, b.l1, b.c1, b.stmts)
	}
	sb.WriteString("};\n")
	count := 0
	if u.plan.count {
		count = 1
	}
	fmt.Fprintf(&sb, "static aj_cov_unit aj_cov_unit_ = { NULL, aj_cov_, aj_cov_blocks_, aj_cov_files_, %d, %d };\n", n, count)
	sb.WriteString("__attribute__((constructor)) static void aj_cov_init_(void) { aj_cov_register(&aj_cov_unit_); }\n")
	return sb.String()
}

// ---------------------------------------------------------------------------
// Finding the blocks of a file

// coverFile is one source file being cut into blocks. The syntax tree
// gives where a node starts; where it ends is read off the tokens.
type coverFile struct {
	plan     *coverPlan
	pkg      *types.Package
	file     int
	src      []byte
	toks     []token.Token
	comments [][2]int // byte ranges, in order
	lines    []int    // offset of each line's first byte
}

func newCoverFile(plan *coverPlan, pkg *types.Package, name string, src []byte) *coverFile {
	cf := &coverFile{plan: plan, pkg: pkg, file: len(plan.files), src: src, lines: []int{0}}
	plan.files = append(plan.files, name)
	l := lexer.New(src)
	for {
		t := l.Next()
		cf.toks = append(cf.toks, t)
		if t.Kind == token.EOF {
			break
		}
	}
	for _, c := range l.Comments {
		cf.comments = append(cf.comments, [2]int{c.Pos.Offset, c.Pos.Offset + len(c.Text)})
	}
	for i, c := range src {
		if c == '\n' {
			cf.lines = append(cf.lines, i+1)
		}
	}
	return cf
}

// walk finds the blocks under a node. The nodes that hold code of their
// own are taken apart here; anything else is searched field by field.
func (cf *coverFile) walk(v reflect.Value) {
	switch v.Kind() {
	case reflect.Interface, reflect.Ptr:
		if v.IsNil() {
			return
		}
		if v.Kind() == reflect.Ptr && v.Elem().Kind() == reflect.Struct && cf.walkNode(v.Interface()) {
			return
		}
		cf.walk(v.Elem())
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			cf.walk(v.Field(i))
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			cf.walk(v.Index(i))
		}
	}
}

// walkNode handles the nodes that hold blocks and reports whether n was
// one of them.
func (cf *coverFile) walkNode(n any) bool {
	switch x := n.(type) {
	case *ast.Block:
		end := x.End
		if end.Offset <= x.At.Offset {
			// A match arm written without braces: no closing brace.
			end = token.Pos{}
		}
		cf.list(x.Stmts, end)
	case *ast.IfStmt:
		if x.Let != nil {
			cf.walk(reflect.ValueOf(x.Let))
		}
		cf.walk(reflect.ValueOf(x.Cond))
		cf.walkNode(x.Then)
		// An else-if is the one statement of its else: a block of its
		// own, from its `if` to its body, as Go counts it. Its counter
		// says how often the first condition was false.
		if elif, ok := x.Else.(*ast.IfStmt); ok {
			cf.list([]ast.Stmt{elif}, token.Pos{})
		} else if x.Else != nil {
			cf.walk(reflect.ValueOf(x.Else))
		}
	case *ast.MatchExpr:
		cf.walk(reflect.ValueOf(x.Subject))
		for _, arm := range x.Arms {
			if arm.Guard != nil {
				// A guard is code of its own: it runs when its pattern
				// matched, and its arm's body only when it then held.
				// Its counter says the first and the body's the second,
				// so a guard that was never reached, or never held,
				// shows. What it holds, a closure say, has blocks of
				// its own.
				cf.guard(arm.Guard, arm.Body)
			}
			cf.region(arm.Body)
		}
	case *ast.FuncLit:
		if x.Body != nil {
			cf.walk(reflect.ValueOf(x.Body))
		} else if x.Expr != nil {
			cf.region(x.Expr)
		}
	case *ast.OrExpr:
		cf.walk(reflect.ValueOf(x.X))
		if _, jump := x.Fallback.(*ast.ControlExpr); jump {
			cf.region(x.Fallback)
		} else {
			cf.walk(reflect.ValueOf(x.Fallback))
		}
	case *ast.DeferStmt:
		if b, ok := x.Stmt.(*ast.Block); ok {
			cf.walkNode(b)
		} else {
			cf.list([]ast.Stmt{x.Stmt}, token.Pos{})
		}
	case *ast.SelectStmt:
		for i, cs := range x.Cases {
			cf.walk(reflect.ValueOf(cs.Recv))
			if cs.Send != nil {
				cf.walk(reflect.ValueOf(cs.Send))
			}
			end := x.End
			if i+1 < len(x.Cases) {
				end = x.Cases[i+1].At
			}
			cf.list(cs.Body, end)
		}
	default:
		return false
	}
	return true
}

// list cuts a statement list, which ends before end, into basic blocks,
// then looks inside each statement.
func (cf *coverFile) list(list []ast.Stmt, end token.Pos) {
	for i := 0; i < len(list); {
		j, n := i, 0
		for j < len(list) {
			s := list[j]
			j++
			if _, nested := s.(*ast.Block); !nested {
				n++
			}
			if cf.endsBlock(s) {
				break
			}
		}
		// The block's text stops where the code its last statement holds
		// begins: that code is a block of its own.
		bound := end
		if j < len(list) {
			bound = cf.start(list[j])
		}
		if in := cf.inner(list[j-1]); in.IsValid() && (!bound.IsValid() || in.Offset < bound.Offset) {
			bound = in
		}
		start := cf.start(list[i])
		if b := cf.add(start, cf.endBefore(start, bound), n); b != nil {
			cf.plan.stmts[list[i]] = b
		}
		i = j
	}
	for _, s := range list {
		cf.walk(reflect.ValueOf(s))
	}
}

// region makes a block of an expression that runs on a path of its own.
// One in braces is a statement list, which list cuts.
func (cf *coverFile) region(e ast.Expr) {
	if be, ok := e.(*ast.BlockExpr); ok {
		cf.walkNode(be.Block)
		return
	}
	start := cf.start(e)
	if b := cf.add(start, cf.endBefore(start, cf.inner(e)), 1); b != nil {
		cf.plan.exprs[e] = b
	}
	cf.walk(reflect.ValueOf(e))
}

// guard makes the guard e of a match arm a block: from its first token
// to the last one before the arrow, or before the code it holds.
func (cf *coverFile) guard(e, body ast.Expr) {
	start := cf.start(e)
	bound := cf.inner(e)
	if i := cf.tokenAt(cf.start(body).Offset) - 1; i >= 0 && cf.toks[i].Kind == token.FATARROW {
		if p := cf.toks[i].Pos; !bound.IsValid() || p.Offset < bound.Offset {
			bound = p
		}
	}
	if b := cf.add(start, cf.endBefore(start, bound), 1); b != nil {
		cf.plan.exprs[e] = b
	}
	cf.walk(reflect.ValueOf(e))
}

func (cf *coverFile) add(start token.Pos, end, stmts int) *coverBlock {
	if !start.IsValid() || end <= start.Offset || stmts == 0 {
		return nil
	}
	b := &coverBlock{pkg: cf.pkg, file: cf.file, stmts: stmts}
	b.l0, b.c0 = cf.lineCol(start.Offset)
	b.l1, b.c1 = cf.lineCol(end)
	cf.plan.blocks = append(cf.plan.blocks, b)
	return b
}

func (cf *coverFile) lineCol(off int) (int, int) {
	line := sort.SearchInts(cf.lines, off+1)
	return line, off - cf.lines[line-1] + 1
}

// endsBlock reports whether the statements after s may not run when s
// does, or s holds blocks: either way the next statement opens a block.
func (cf *coverFile) endsBlock(s ast.Stmt) bool {
	switch s.(type) {
	case *ast.ReturnStmt, *ast.BreakStmt, *ast.ContinueStmt:
		return true
	}
	if cf.inner(s).IsValid() {
		return true
	}
	try := false
	walkNodes(s, func(n any) {
		switch n.(type) {
		case *ast.TryExpr, *ast.ControlExpr:
			try = true
		}
	})
	return try
}

// start is where a node's text begins. A node's own position may be that
// of an operator in its middle (a call's parenthesis, a binary operator),
// so it is the least position of the tree under it.
func (cf *coverFile) start(n any) token.Pos {
	var best token.Pos
	minPos(reflect.ValueOf(n), &best)
	return best
}

var posType = reflect.TypeOf(token.Pos{})

func minPos(v reflect.Value, best *token.Pos) {
	switch v.Kind() {
	case reflect.Interface, reflect.Ptr:
		if !v.IsNil() {
			minPos(v.Elem(), best)
		}
	case reflect.Struct:
		if v.Type() == posType {
			if p := v.Interface().(token.Pos); p.IsValid() && (!best.IsValid() || p.Offset < best.Offset) {
				*best = p
			}
			return
		}
		for i := 0; i < v.NumField(); i++ {
			minPos(v.Field(i), best)
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			minPos(v.Index(i), best)
		}
	}
}

// inner is where the first block held by n begins, invalid when n holds
// none: the brace of a body, the first arm of a match, the expression of
// a closure, the jump of an `or`, the statement of a defer.
func (cf *coverFile) inner(n any) token.Pos {
	var best token.Pos
	cf.innerOf(reflect.ValueOf(n), &best)
	return best
}

func (cf *coverFile) innerOf(v reflect.Value, best *token.Pos) {
	take := func(p token.Pos) {
		if p.IsValid() && (!best.IsValid() || p.Offset < best.Offset) {
			*best = p
		}
	}
	switch v.Kind() {
	case reflect.Interface:
		if !v.IsNil() {
			cf.innerOf(v.Elem(), best)
		}
	case reflect.Ptr:
		if v.IsNil() {
			return
		}
		switch x := v.Interface().(type) {
		case *ast.Block:
			take(x.At)
		case *ast.MatchExpr:
			cf.innerOf(reflect.ValueOf(x.Subject), best)
			if len(x.Arms) > 0 {
				take(x.Arms[0].At)
			} else {
				take(x.End)
			}
		case *ast.FuncLit:
			if x.Body != nil {
				take(x.Body.At)
			} else if x.Expr != nil {
				take(cf.start(x.Expr))
			}
		case *ast.OrExpr:
			cf.innerOf(reflect.ValueOf(x.X), best)
			if fb, jump := x.Fallback.(*ast.ControlExpr); jump {
				take(fb.At)
			} else {
				cf.innerOf(reflect.ValueOf(x.Fallback), best)
			}
		case *ast.DeferStmt:
			take(cf.start(x.Stmt))
		case *ast.SelectStmt:
			if len(x.Cases) > 0 {
				take(x.Cases[0].At)
			} else {
				take(x.End)
			}
		default:
			cf.innerOf(v.Elem(), best)
		}
	case reflect.Struct:
		if v.Type() == posType {
			return
		}
		for i := 0; i < v.NumField(); i++ {
			cf.innerOf(v.Field(i), best)
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			cf.innerOf(v.Index(i), best)
		}
	}
}

// endBefore is the offset where a block starting at start ends: after
// the last token before bound, or, with no bound, where the statement or
// expression at start ends.
func (cf *coverFile) endBefore(start, bound token.Pos) int {
	if !start.IsValid() {
		return 0
	}
	if !bound.IsValid() {
		return cf.scanEnd(start)
	}
	i := cf.tokenAt(bound.Offset) - 1
	for i >= 0 && (cf.toks[i].Kind == token.NEWLINE || cf.toks[i].Kind == token.SEMI) {
		i--
	}
	if i < 0 {
		return 0
	}
	return cf.tokenEnd(i)
}

// tokenAt is the index of the first token at or after off.
func (cf *coverFile) tokenAt(off int) int {
	return sort.Search(len(cf.toks), func(i int) bool { return cf.toks[i].Pos.Offset >= off })
}

// tokenEnd is the offset after token i: the start of the next token,
// less the space and the comments between the two.
func (cf *coverFile) tokenEnd(i int) int {
	if i+1 >= len(cf.toks) {
		return len(cf.src)
	}
	lo, e := cf.toks[i].Pos.Offset+1, cf.toks[i+1].Pos.Offset
	for e > lo {
		if c := cf.src[e-1]; c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			e--
			continue
		}
		k := sort.Search(len(cf.comments), func(k int) bool { return cf.comments[k][1] >= e })
		if k < len(cf.comments) && cf.comments[k][0] < e && cf.comments[k][0] >= lo {
			e = cf.comments[k][0]
			continue
		}
		break
	}
	return e
}

// scanEnd is the offset where the statement or expression starting at
// start ends: before the first line end, comma, semicolon or closing
// bracket that is not inside brackets of its own.
func (cf *coverFile) scanEnd(start token.Pos) int {
	last, depth := -1, 0
scan:
	for i := cf.tokenAt(start.Offset); i < len(cf.toks); i++ {
		switch cf.toks[i].Kind {
		case token.EOF:
			break scan
		case token.NEWLINE, token.SEMI, token.COMMA:
			if depth == 0 {
				break scan
			}
			continue
		case token.LPAREN, token.LBRACK, token.LBRACE:
			depth++
		case token.RPAREN, token.RBRACK, token.RBRACE:
			if depth == 0 {
				break scan
			}
			depth--
		}
		last = i
	}
	if last < 0 {
		return 0
	}
	return cf.tokenEnd(last)
}
