package repl

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/types"
)

// The functions of an input's program that the generator writes
// (cgen.REPL).
const (
	inputFunc = "__repl_input"
	nextFunc  = "__repl_next"
)

// value is a value of the session that later inputs see: a parameter of
// their functions, passed by the host from the frame that holds it.
type value struct {
	name string
	typ  types.Type
	mut  bool // a let mut, passed as mut; any other is borrowed
	// The input declared it, and its next takes it (#2046): next's frame
	// owns it for the session, and drops it at the end unless a later
	// input took it. A value of an earlier input, or one the input lent
	// from one (let b = a), is passed on as mut or borrowed.
	own bool
	// The host's frame still holds it, in its place among the slots the
	// next input reads by position, but no input sees it any more: a
	// later input's fast path hid its name, or an input that took it
	// failed (#2253). The next input takes it under a name of its own,
	// and does not hand it on; the frame that holds it keeps it, a
	// hidden value to the end of the session.
	gone bool
}

func (v value) param() string {
	if v.own {
		return v.name + ": " + v.typ.String()
	}
	if v.mut {
		return v.name + ": mut " + v.typ.String()
	}
	return v.name + ": " + v.typ.String()
}

func (v value) arg() string {
	if v.mut && !v.own {
		return "&" + v.name
	}
	return v.name
}

// running is what a session that runs its inputs holds.
type running struct {
	cc             *Compiler
	stdout, stderr *os.File
	host           *host
	live           []value     // what the next input sees, in the order it is passed
	consts         []fastValue // what the next input sees that the host does not hold yet

	capture bool                 // the program's output is read, an input at a time (deox repl -json)
	output  []Output             // what it wrote, until TakeOutput
	current atomic.Pointer[host] // the host, for Interrupt
	phase   atomic.Int32         // where the input in progress is
}

// Start makes the session run its inputs as well as check them: each
// input of statements is compiled into a shared object that a host
// process loads and runs, the program's output going to stdout and
// stderr. The host starts at the first input that runs.
func (s *Session) Start(cc *Compiler, stdout, stderr *os.File) {
	s.run = &running{cc: cc, stdout: stdout, stderr: stderr}
}

// Capture makes a running session read what its program writes, which
// TakeOutput hands over, rather than leave its output to the files
// Start was given; the program reads no input.
func (s *Session) Capture() {
	if s.run != nil {
		s.run.capture = true
	}
}

// TakeOutput is what the program wrote since it was last called, in
// the order of the inputs, standard output first for each.
func (s *Session) TakeOutput() []Output {
	if s.run == nil {
		return nil
	}
	out := s.run.output
	s.run.output = nil
	return out
}

// Interrupt interrupts the input in progress, and may be called while
// Eval runs. An input that runs ends the host: the session restarts, as
// after a panic. One still being checked or compiled is dropped before
// it runs, and the session stays as it was. Between inputs it does
// nothing.
func (s *Session) Interrupt() {
	if s.run == nil || s.run.phase.CompareAndSwap(phaseBuilding, phaseInterrupted) {
		return
	}
	if s.run.phase.Load() == phaseRunning {
		if h := s.run.current.Load(); h != nil {
			h.interrupt()
		}
	}
}

// Where a running session is in an input, for Interrupt.
const (
	phaseIdle        int32 = iota
	phaseBuilding          // checked, generated, compiled; nothing has run
	phaseRunning           // the host runs it
	phaseInterrupted       // interrupted while building: it is not run
)

// Running reports whether the session runs its inputs.
func (s *Session) Running() bool { return s.run != nil }

// Quit ends a running session: its host returns from every input, the
// last first, so that their values are dropped in the order nested
// blocks end, and exits.
func (s *Session) Quit() {
	if s.run == nil {
		return
	}
	if s.run.host != nil {
		out, _ := s.run.host.quit()
		s.run.output = append(s.run.output, out...)
		s.run.current.Store(nil)
	}
	s.run.host, s.run.live, s.run.consts = nil, nil, nil
}

// program is an input's program: the session's declarations, and the
// input as a function whose parameters are the values it sees.
type program struct {
	f      *file
	params []value
	consts []fastValue // declared from their literals before the input, and passed on
	next   []value
	shows  []string // the names whose values are shown after the input's statements, by line
	never  bool     // the input is an expression of type never, panic(...), and ends the function
	nextAt int      // the line of the call of next, from 1
	showAt []int    // the line of each show of shows
}

// assembleInput writes the program of input st.
func assembleInput(decls []*decl, st *stmt, p *program) {
	f := &file{}
	for _, d := range decls {
		f.text(d.input, d.line, d.col, d.text)
	}
	imported := map[string]bool{}
	for _, d := range decls {
		if path, ok := strings.CutPrefix(d.key, "import "); ok {
			imported[path[strings.IndexByte(path, ' ')+1:]] = true
		}
	}
	// A type of a value from a package the session does not import is
	// named through an import of its own.
	pkgs := map[string]bool{}
	for _, v := range append(append([]value{}, p.params...), p.next...) {
		typePackages(v.typ, pkgs)
	}
	var paths []string
	for path := range pkgs {
		if !imported[path] {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		f.synth(fmt.Sprintf("import %q", path))
	}
	f.synth("fn " + showFunc + "[T](" + shownParam + ": T) {}")
	list := func(vs []value, each func(value) string) string {
		var out []string
		for _, v := range vs {
			out = append(out, each(v))
		}
		return strings.Join(out, ", ")
	}
	// Next's body is the generator's (cgen.REPL): this one only makes
	// the values the input declared its own.
	var takes []string
	for _, v := range p.next {
		if v.own {
			takes = append(takes, "drop("+v.name+")")
		}
	}
	f.synth("fn " + nextFunc + "(" + list(p.next, value.param) + ") -> bool { " + strings.Join(append(takes, "return false"), "; ") + " }")
	// A parameter the input declares again goes by another name, and the
	// input reads it through a borrow of that name, in a block outside
	// the input's own: a parameter cannot be hidden in its function.
	params := append([]value{}, p.params...)
	var aliases []string
	for i, v := range params {
		if v.gone {
			params[i].name, params[i].mut = fmt.Sprintf("__repl_gone_%d", i), false
			continue
		}
		if st.declares(v.name) {
			params[i].name = "__repl_old_" + v.name
			aliases = append(aliases, "let "+v.name+" = "+params[i].name)
		}
	}
	f.synth("fn " + inputFunc + "(" + list(params, value.param) + ") -> Result[(), Error] {")
	for _, a := range aliases {
		f.synth(a)
	}
	for _, c := range p.consts {
		f.synth("let " + c.name + ": " + types.LongString(c.typ) + " = " + c.lit)
	}
	f.synth("{")
	if p.never {
		// What follows would be unreachable, and the input does not
		// hand its values on.
		f.text(st.input, 1, 1, st.text)
		f.synth("}")
		f.synth("}")
		f.synth("fn main() {}")
		p.nextAt, p.showAt, p.f = -1, p.showAt[:0], f
		return
	}
	if st.show {
		f.synth(showFunc + "(")
		f.text(st.input, 1, 1, st.text)
		f.synth(")")
	} else {
		f.text(st.input, 1, 1, st.text)
	}
	p.showAt = p.showAt[:0]
	for _, name := range p.shows {
		f.synth(showFunc + "(" + name + ")")
		p.showAt = append(p.showAt, len(f.locs))
	}
	f.synth("if " + nextFunc + "(" + list(p.next, value.arg) + ") {}")
	p.nextAt = len(f.locs)
	f.synth("}")
	f.synth("return Ok")
	f.synth("}")
	f.synth("fn main() {}")
	p.f = f
}

// declares reports whether st's lets declare name.
func (st *stmt) declares(name string) bool {
	for _, n := range st.names {
		if n == name {
			return true
		}
	}
	return false
}

// typePackages adds the paths of the packages whose named types t names.
func typePackages(t types.Type, pkgs map[string]bool) {
	switch u := t.(type) {
	case *types.Named:
		if p := u.Obj.Pkg; p != nil && !p.IsMain && p.Name != "prelude" {
			pkgs[p.Path] = true
		}
		for _, a := range u.Args {
			typePackages(a, pkgs)
		}
	case *types.Tuple:
		for _, e := range u.Elems {
			typePackages(e, pkgs)
		}
	case *types.Array:
		typePackages(u.Elem, pkgs)
	case *types.Slice:
		typePackages(u.Elem, pkgs)
	case *types.Ref:
		typePackages(u.Elem, pkgs)
	}
}

// word matches a name in a message.
func word(name string) *regexp.Regexp {
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`)
}

// checkInput checks the program of st. What the session check accepted
// can still be refused here where the input's function is not the
// session's main: a value the input moved is not passed on, a value
// still borrowed is passed borrowed, and a value moved is not shown, so
// each such error drops what it names and the program is checked again.
func (s *Session) checkInput(st *stmt, p *program) (*checker.Info, []string) {
	for try := 0; ; try++ {
		assembleInput(s.decls, st, p)
		info, cerrs := checker.Check(s.cfgFor(p.f), s.path, []byte(p.f.b.String()))
		if len(cerrs) == 0 {
			return info, nil
		}
		changed := false
		for _, e := range cerrs {
			if e.File != s.path {
				continue
			}
			if e.Pos.Line == p.nextAt {
				for i := 0; i < len(p.next); i++ {
					v := &p.next[i]
					if !word(v.name).MatchString(e.Msg) {
						continue
					}
					changed = true
					if v.own {
						// Lent from another value: passed on borrowed.
						v.own = false
					} else if v.mut {
						v.mut = false
					} else {
						p.next = append(p.next[:i], p.next[i+1:]...)
						i--
					}
				}
			}
			for i, at := range p.showAt {
				if e.Pos.Line == at {
					p.shows = append(p.shows[:i], p.shows[i+1:]...)
					changed = true
					break
				}
			}
		}
		if !changed || try > 2*len(p.next)+len(p.shows)+2 {
			var errs []string
			gone := false
			for _, e := range cerrs {
				l := loc{input: st.input}
				if i := e.Pos.Line - 1; e.File == s.path && i >= 0 && i < len(p.f.locs) && p.f.locs[i].input != 0 {
					l = p.f.locs[i]
				}
				msg := inputRefs(e.Msg, p.f.locs)
				if name, ok := strings.CutPrefix(msg, "undefined: "); ok {
					if in, ok := s.taken[name]; ok {
						msg = fmt.Sprintf("%s is gone: input %d took it and failed, which ended it; compute it again", name, in)
						gone = true
					}
				}
				if e.File != s.path {
					errs = append(errs, fmt.Sprintf("[%d]: this input cannot be run yet: %s", st.input, e.Error()))
				} else if l.line == 0 {
					errs = append(errs, fmt.Sprintf("[%d]: this input cannot be run yet: %s", l.input, msg))
				} else {
					errs = append(errs, fmt.Sprintf("[%d]:%d:%d: this input cannot be run yet: %s", l.input, l.line, e.Pos.Col+l.col, msg))
				}
			}
			// The call that shows a gone value adds its own complaint;
			// an input that names no gone value keeps every error.
			if gone && len(errs) > 1 {
				kept := errs[:0]
				for _, e := range errs {
					if !strings.Contains(e, showFunc) {
						kept = append(kept, e)
					}
				}
				errs = kept
			}
			return nil, errs
		}
	}
}

// runInput runs st, which the session check has accepted, with info that
// check's. It returns the lines to show, and whether the input stays in
// the session: it does not when it failed or the host ended.
func (s *Session) runInput(st *stmt, info *checker.Info) (lines []string, data []map[string]string, errs []string, kept bool) {
	r := s.run
	r.phase.Store(phaseBuilding)
	defer r.phase.Store(phaseIdle)
	p := &program{params: append([]value{}, r.live...)}
	var shown []types.Type
	// What the input declares hides what earlier inputs did.
	own := s.letValues(info, st.input)
	hidden := map[string]bool{}
	for _, v := range own {
		hidden[v.name] = true
	}
	for _, v := range r.live {
		if !hidden[v.name] && !v.gone {
			p.next = append(p.next, v)
		}
	}
	// The values the fast path computed are handed to the host here.
	p.consts = r.consts
	for _, c := range r.consts {
		if !hidden[c.name] {
			p.next = append(p.next, value{name: c.name, typ: c.typ, own: true})
		}
	}
	p.next = append(p.next, own...)
	if st.show {
		shown = append(shown, shownType(info, st.input, s))
		p.never = isNever(shown[0])
	} else {
		for _, v := range own {
			p.shows = append(p.shows, v.name)
		}
	}
	pinfo, errs := s.checkInput(st, p)
	if errs != nil {
		return nil, nil, errs, false
	}
	fns := map[string]*types.Func{}
	for fd, fn := range pinfo.Funcs {
		if fn != nil && fn.Pkg != nil && fn.Pkg.IsMain && fd.Receiver == nil && fd.Owner == nil {
			fns[fd.Name] = fn
		}
	}
	unit, err := cgen.GenerateInput(pinfo, cgen.REPL{Input: fns[inputFunc], Next: fns[nextFunc], Show: fns[showFunc], Types: s.typeVersions()})
	if err != nil {
		return nil, nil, []string{fmt.Sprintf("[%d]: this input cannot be run yet: %v", st.input, err)}, false
	}
	so, err := r.cc.Input(unit, cgen.Links(pinfo))
	if err != nil {
		return nil, nil, []string{fmt.Sprintf("[%d]: %v", st.input, err)}, false
	}
	if r.host == nil {
		exe, err := r.cc.Host()
		if err == nil {
			r.host, err = startHost(exe, r.stdout, r.stderr, r.capture)
		}
		if err != nil {
			return nil, nil, []string{err.Error()}, false
		}
		r.current.Store(r.host)
	}
	if !r.phase.CompareAndSwap(phaseBuilding, phaseRunning) {
		return nil, nil, []string{fmt.Sprintf("[%d]: interrupted before it ran; the session is as it was", st.input)}, false
	}
	texts, out, err := r.host.run(so)
	if err != nil {
		errs = append(errs, fmt.Sprintf("[%d]: %v", st.input, err))
	}
	if out != ended {
		r.output = append(r.output, r.host.output()...)
	}
	switch out {
	case ended:
		rest, werr := r.host.quit()
		r.output = append(r.output, rest...)
		r.current.Store(nil)
		errs = append(errs, s.restarted(signalOf(werr)))
		return nil, nil, errs, false
	case failed:
		// What the input took it ended, through the error: the values
		// are gone from the session.
		s.dropTaken(fns[inputFunc], st.input)
		return nil, nil, errs, false
	}
	r.live, r.consts = p.next, nil
	// A later input sees them as values of an earlier one.
	for i := range r.live {
		r.live[i].own = false
	}
	for _, v := range own {
		delete(s.taken, v.name)
	}
	if st.show {
		t := shown[0]
		if t == nil {
			return nil, nil, errs, true
		}
		line := t.String()
		var d map[string]string
		if len(texts) > 0 {
			line += " = " + texts[0].text
			d = texts[0].data
		}
		return []string{line}, []map[string]string{d}, errs, true
	}
	byName := map[string]shownValue{}
	for i, name := range p.shows {
		if i < len(texts) {
			byName[name] = texts[i]
		}
	}
	for _, v := range own {
		line := v.name + ": " + v.typ.String()
		var d map[string]string
		if t, ok := byName[v.name]; ok {
			line += " = " + t.text
			d = t.data
		}
		lines = append(lines, line)
		data = append(data, d)
	}
	return lines, data, errs, true
}

// dropTaken removes from the session the values that input, which
// failed, took by own (#2046): its function ended them as it returned,
// and the frames that held them no longer do (dx_repl_take). A later
// input that names one is told so.
func (s *Session) dropTaken(input *types.Func, n int) {
	taken := map[string]bool{}
	for _, p := range input.Sig.Params {
		if p.Mode == ast.Own {
			taken[strings.TrimPrefix(p.Name, "__repl_old_")] = true
		}
	}
	// Each stays in its slot, gone: the host is back in the frame that
	// holds them, which the next input reads by position (#2253).
	r := s.run
	for i, v := range r.live {
		if taken[v.name] && !v.gone {
			if s.taken == nil {
				s.taken = map[string]int{}
			}
			s.taken[v.name] = n
			r.live[i].gone = true
		}
	}
}

// letValues is what input's lets declare, in the order they do, a name
// declared twice taken where it is declared last.
func (s *Session) letValues(info *checker.Info, input int) []value {
	var vs []value
	walkInput(info, s, input, func(x ast.Stmt) {
		l, ok := x.(*ast.LetStmt)
		if !ok {
			return
		}
		for _, p := range bindPats(l.Pattern) {
			v := info.Defs[p]
			if v == nil || p.Name == "_" {
				continue
			}
			for i := range vs {
				if vs[i].name == p.Name {
					vs = append(vs[:i], vs[i+1:]...)
					break
				}
			}
			vs = append(vs, value{name: p.Name, typ: v.Type, mut: v.Mutable, own: true})
		}
	})
	return vs
}

// liveWith names the values of the session whose types name the type
// called name.
func (s *Session) liveWith(name string) []string {
	if s.run == nil {
		return nil
	}
	var names []string
	w := word(name)
	for _, v := range s.run.live {
		if w.MatchString(v.typ.String()) {
			// A gone value is still passed to the next input by its type
			// (#2253), which must keep its layout.
			if v.gone {
				names = append(names, "an earlier "+v.name)
			} else {
				names = append(names, v.name)
			}
		}
	}
	for _, c := range s.run.consts {
		if w.MatchString(c.typ.String()) {
			names = append(names, c.name)
		}
	}
	return names
}

// restarted forgets the values of a host that ended, by a panic or a
// signal, and says which are gone, and how it ended when that was a
// signal other than a panic's (why, signalOf). The inputs that made
// them are kept for :replay, and the next input starts a new host, each
// input's unit holding the session's declarations.
func (s *Session) restarted(why string) string {
	var names []string
	for _, v := range s.run.live {
		if !v.gone {
			names = append(names, v.name)
		}
	}
	for _, c := range s.run.consts {
		names = append(names, c.name)
	}
	s.run.host, s.run.live, s.run.consts = nil, nil, nil
	s.taken = nil
	s.gone = append(s.gone, s.stmts...)
	s.stmts = nil
	head := "the session restarted"
	if why != "" {
		head += ", " + why
	}
	if len(names) == 0 {
		return head + "; its declarations are kept"
	}
	verb := "is"
	if len(names) > 1 {
		verb = "are"
	}
	return fmt.Sprintf("%s: %s %s gone, and :replay runs again the inputs that made them; its declarations are kept", head, andList(names), verb)
}

// andList is names as a sentence lists them: a, b and c.
func andList(names []string) string {
	if len(names) == 1 {
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// Replay runs again the inputs of statements that a restart dropped, in
// the order they were entered, each as a new input. It stops at the
// first that does not stay in the session, which stays gone with those
// after it.
func (s *Session) Replay() Reply {
	if len(s.gone) == 0 {
		return Reply{Errors: []string{":replay has nothing to run: no input was lost to a restart"}}
	}
	gone := s.gone
	s.gone = nil
	var r Reply
	for i, st := range gone {
		kept := len(s.stmts)
		rep := s.Eval(st.text, true)
		r.Lines = append(r.Lines, rep.Lines...)
		r.Errors = append(r.Errors, rep.Errors...)
		if len(s.gone) > 0 || len(s.stmts) == kept {
			s.gone = append(s.gone, gone[i:]...)
			break
		}
	}
	return r
}

func isNever(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && b.Kind == types.Never
}

// typeVersions is the session's redefined types with the number of
// times each was, in the order of their names.
func (s *Session) typeVersions() string {
	var vs []string
	for name, n := range s.redefined {
		vs = append(vs, fmt.Sprintf("%s=%d", name, n))
	}
	sort.Strings(vs)
	return strings.Join(vs, ",")
}
