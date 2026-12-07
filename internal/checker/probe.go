package checker

import (
	"fmt"

	"github.com/poolpOrg/deox/internal/types"
)

// A body checked while its package's declarations are still being
// resolved (p.bodies is false) is a probe (#608 step 10). It is
// checked then for what it teaches whoever asked, a claim or a bound
// in a signature through ensureMethod, a call's bounds through
// ensureOwner, a mode through ensureModes: the bounds of its type
// parameters and the modes of its parameters. But the package is not
// finished: a method's body cannot be read yet (ensureModes declines),
// and the probe reads that method's modes as they are written, which
// they may outgrow. A body checked then and kept would keep that read:
// a value lent where the method turns out to keep it, dropped by both.
//
// So what a probe learned stays, as bounds and modes only grow, and
// everything else it recorded goes, as a rollback takes it: its errors,
// its marks in Info, and the bodies and values it reached are checked
// again. The body is left unchecked, and the package's pass of the
// bodies checks it, with every method readable. A probe within a probe
// does nothing of its own: the outermost undoes both.
//
// The constant evaluator's ensureBody (evallen.go) is not a probe: it
// reads the body's types and marks after the check, and keeps them. A
// body it checks early and reads a declined method through stays
// checked; the tripwire (staleRead) says so if that method's modes
// then grow. That is the one early check that is not undone, and so
// the one way the tripwire can have anything to say.

// probeState is the checker's state for probes.
type probeState struct {
	// depth counts the probes being made, innermost last.
	depth int
	// reads are the methods ensureModes declined while a body read
	// them, with that body; a probe that is undone takes its own.
	reads []declinedRead
	// stale are the methods read so by a body that stayed checked,
	// once their package's bodies may be checked: learning that one
	// keeps a parameter or its receiver is a fault of the checker. Only
	// the constant evaluator's early check, which is not a probe, feeds
	// it (bodiesBegin).
	stale map[*types.Func]*types.Func
	// faults are the tripwire's reports, held where no rollback of the
	// check that learned the mode reaches them, and said once each when
	// the package's bodies are done (sayFaults).
	faults []*Error
}

type declinedRead struct {
	method, reader *types.Func
	p              *pkg
}

// inferBody checks fd's body for what it teaches: as ensureBody does
// once the package's declarations are resolved, and as a probe, undone
// but for what it learned, while they are not.
func (c *Checker) inferBody(p *pkg, fd *funcDecl) {
	if p.bodies || fd.checked || c.probes.depth > 0 || c.cfg.keepProbes {
		c.ensureBody(p, fd)
		return
	}
	m := c.markState()
	reads := len(c.probes.reads)
	c.probes.depth++
	c.ensureBody(p, fd)
	c.probes.depth--
	c.rollback(m, fd)
	fd.checked = false
	c.infer.checkedLog = c.infer.checkedLog[:m.checked]
	c.probes.reads = c.probes.reads[:reads]
}

// declined notes that the body being checked read fn's modes before
// fn's body could give them.
func (c *Checker) declined(fn *types.Func, p *pkg) {
	if c.fn == nil || c.fn.fn == nil {
		return // a signature or a claim, which reads what is written
	}
	c.probes.reads = append(c.probes.reads, declinedRead{method: fn, reader: c.fn.fn, p: p})
}

// bodiesBegin moves to stale what the bodies of p that stayed checked
// read of a method declined to them, as p's bodies may now be checked.
func (c *Checker) bodiesBegin(p *pkg) {
	kept := c.probes.reads[:0]
	for _, r := range c.probes.reads {
		if r.p != p {
			kept = append(kept, r)
			continue
		}
		if c.probes.stale == nil {
			c.probes.stale = map[*types.Func]*types.Func{}
		}
		c.probes.stale[r.method] = r.reader
	}
	c.probes.reads = kept
}

// staleRead reports, as a fault of the checker, that fn was found to
// keep a parameter or its receiver after a body that stayed checked
// read it as lending: that body's code would drop a value twice.
func (c *Checker) staleRead(fn *types.Func, file string) {
	reader, ok := c.probes.stale[fn]
	if !ok {
		return
	}
	// The check that learned it is rolled back and done again: the
	// report is kept apart, and said once.
	delete(c.probes.stale, fn)
	c.probes.faults = append(c.probes.faults, &Error{File: file, Pos: fn.Pos(),
		Msg: fmt.Sprintf("internal: the mode of %s was learned after %s read it; please report this (#608 step 10)", fn.Name(), reader.Name())})
}

// sayFaults reports what the tripwire held, once the package's bodies
// are all checked.
func (c *Checker) sayFaults() {
	c.errors = append(c.errors, c.probes.faults...)
	c.probes.faults = nil
}
