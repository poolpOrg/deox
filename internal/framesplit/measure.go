package framesplit

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/poolpOrg/deox/internal/target"
)

// HostedMargin is DX_STACK_MARGIN of the hosted runtime (deox.h):
// the room the prologue check keeps under a stack's end. A function's
// frame may take half of it unsplit; the other half is where the check's
// own calls run when it fires (#2358).
const HostedMargin = 64 * 1024

// TCCMeasured says whether a unit tcc compiles has its frames measured.
// It does not: tcc gives no -fstack-usage report, and no other compiler's
// report bounds tcc's frames, so a frame over half the margin could not
// be split. Until one does, a fast build compiles with cc (-O0) what tcc
// would have (TCCNotMeasured, #2358).
const TCCMeasured = false

// TCCNotMeasured is why a fast build does not use tcc, as the build's
// warning "tcc cannot compile ..." finishes it.
const TCCNotMeasured = "a unit whose frames are measured: it gives no -fstack-usage report, and a frame over half the stack's margin must be split (#2358)"

// SU is the report a compile with -fstack-usage writes for the object
// obj: gcc and clang both name it after the object, its last extension
// dropped.
func SU(obj string) string {
	return strings.TrimSuffix(obj, filepath.Ext(obj)) + ".su"
}

// Portable rewrites the report at su so that no line names a
// directory: "DIR/u4.c:12:5:f" becomes "u4.c:12:5:f". A build compiles
// its units and its runtime in a directory of its own, named anew each
// build, which gcc writes whole and clang relative to where it looks
// from, and a report kept in the cache under its object's key held a
// different path each time (#2453). The report is read by its
// functions' names, which this keeps; the file is in messages only. A
// report that cannot be read is left as it is, which Parse then says.
func Portable(su string) error {
	data, err := os.ReadFile(su)
	if err != nil {
		return err
	}
	lines := bytes.SplitAfter(data, []byte("\n"))
	changed := false
	for i, l := range lines {
		// The file is the line up to its first ":", "u4.c:12:5:f" or
		// IR's "u.ll:f", but a drive's ("C:\", "C:/"). A directory whose
		// name held a ":" would be left in; os.MkdirTemp's never does.
		end := -1
		for k := 0; k < len(l) && l[k] != '\t'; k++ {
			if l[k] != ':' {
				continue
			}
			if k == 1 && k+1 < len(l) && (l[k+1] == '\\' || l[k+1] == '/') {
				continue
			}
			end = k
			break
		}
		if end < 0 {
			continue
		}
		if cut := bytes.LastIndexAny(l[:end], `/\`); cut >= 0 {
			lines[i] = l[cut+1:]
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return os.WriteFile(su, bytes.Join(lines, nil), 0o644)
}

// Measure compiles a unit's C with -fstack-usage, reads what the
// compiler says of each function's frame, and splits a function whose
// frame is over half the margin into a checking wrapper and a body
// (SplitC, SplitIR), compiling again, until every frame is within
// its limit or Rounds rounds have run; a body grown past its limit is
// split again with the frame it has. The object is cached
// by the C it was made from, the report beside it. write puts a text
// where the compiler reads it, and returns that path: each text the
// split makes is written by it before it is compiled, and a debug build
// gives each text a place of its own, named by it, since a cached
// object's debug information names the file it was compiled from, and
// a text written over another's in place made that file hold the other
// text, or a build at once compile the other text under this one's key
// (#2396, syntax's review). WriteTo is one path for every text, for a
// build's own directory. tool is what the compile depends on besides
// the text, which keys the memo of the splits made (splitsMade): it
// must name the compiler that runs and every flag compile passes.
// compile runs the compiler on src into tmp, and split splits the
// functions it is given (SplitC for C, SplitIR for IR): always in the
// unit as generated, every function split so far with its body's need,
// and it returns every body it made. also are other units the compile
// links in (the whole-bitcode path's C), where a @nopanic body may be
// defined: none is split (noPanicBody).
func Measure(cacheObj func(c string) string, write func(c string) (string, error), c string, margin int64, tool Compiler, compile func(tmp, src string) (string, error), split func(c string, fns map[string]int64) (string, map[string]int64, error), also ...string) (obj, out string, err error) {
	defer func() {
		// The driver prints a unit's output, not its error: a frame
		// error is said there too.
		if err != nil && strings.HasPrefix(err.Error(), "internal: frame estimate") {
			out += err.Error() + "\n"
		}
	}()
	threshold := margin / 2
	bodies := map[string]int64{}
	// What each split function's body needs, by the function's name.
	needs := map[string]int64{}
	orig := c
	// A split this process made of the same unit, by the same compiler,
	// flags and target, with the same margin (tool.key): start from it,
	// and the unit as generated is not compiled first. A frames test
	// builds one program for each CPU mask in turn, the same text each
	// time, and each was compiled twice (the measure, then the split),
	// in a directory of its own (#2396, the macOS frames job).
	memo := tool.key(orig, margin)
	if known, ok := splitsMade.Load(memo); ok && !testUnsplit {
		if made, b, e := split(orig, maps.Clone(known.(map[string]int64))); e == nil {
			c, bodies = made, b
			maps.Copy(needs, known.(map[string]int64))
		}
	}
	var frames []Frame
	for round := 0; ; round++ {
		obj = cacheObj(c)
		// Under tool.Deps, obj's name is the object's first key, and the
		// object of it is the one whose files read as they are now
		// (target.DepCache): never the plain name, which a build before
		// #2426 placed under these flags from the files as they were then.
		key1 := obj
		if tool.Deps != nil {
			obj = tool.Deps.Object(filepath.Dir(key1), strings.TrimSuffix(filepath.Base(key1), ".o"), ".o")
		}
		su := SU(obj)
		if _, e1 := os.Stat(obj); obj != "" && e1 == nil {
			if data, e2 := os.ReadFile(su); e2 == nil {
				if frames, err = Parse(data); err != nil {
					return "", "", fmt.Errorf("internal: frame estimate: %s: %v", su, err)
				}
				goto check
			}
		}
		{
			src, e := write(c)
			if e != nil {
				return "", e.Error() + "\n", e
			}
			tmp := key1 + fmt.Sprintf(".%d.o", os.Getpid())
			var begun target.Compile
			if tool.Deps != nil {
				begun = tool.Deps.Begin()
			}
			o, e := compile(tmp, src)
			out += o
			if e != nil {
				os.Remove(tmp)
				os.Remove(DepFile(tmp))
				return "", out, e
			}
			data, e := os.ReadFile(SU(tmp))
			if e != nil {
				os.Remove(tmp)
				os.Remove(DepFile(tmp))
				return "", out, fmt.Errorf("internal: frame estimate: the compiler wrote no stack usage report (-fstack-usage) for %s: %v", src, e)
			}
			if frames, err = Parse(data); err != nil {
				return "", out, fmt.Errorf("internal: frame estimate: %s: %v", SU(tmp), err)
			}
			if e := Portable(SU(tmp)); e != nil {
				os.Remove(tmp)
				return "", out, e
			}
			if tool.Deps != nil {
				if obj, e = placeDeps(tool, key1, tmp, src, begun); e != nil {
					return "", out, e
				}
				goto check
			}
			// The report first, then the object, each put in place whole
			// and never over an entry already there (target.PlaceCached,
			// #2415): a build that finds the object reads the report
			// beside it. An entry is keyed by the unit's text as compiled,
			// the split's own text for a split unit, which is not the
			// unit's as generated: two builds that compile one text both
			// place it, and the first one's stays.
			if e := target.PlaceCached(SU(tmp), su); e != nil {
				os.Remove(tmp)
				return "", out, e
			}
			if e := target.PlaceCached(tmp, obj); e != nil {
				os.Remove(tmp)
				return "", out, e
			}
		}
	check:
		if testUnsplit {
			// A build for TestStackUse's comparison only (deox_unsplit).
			return obj, out, nil
		}
		over := Check(frames, threshold, margin, SanitizedWrappers(bodies, tool.Args, threshold))
		var kept []Over
		for _, o := range over {
			fn := Source(o.Func)
			if o.Body || strings.HasSuffix(fn, BodySuffix) || bodies[fn+BodySuffix] != 0 {
				kept = append(kept, o)
				continue
			}
			if noPanicBody(fn, append([]string{orig}, also...)) {
				// Its frame is in the tree its entry checked whole before
				// entering it (DX_STACK_NEED), and a wrapper's check could
				// panic in @nopanic code: never split.
				continue
			}
			kept = append(kept, o)
		}
		over = kept
		if len(over) == 0 {
			// The unit as compiled: nothing without a check of its own
			// reaches one, the split's wrappers among them.
			if err := CheckedReach(append([]string{c}, also...)...); err != nil {
				return "", out, err
			}
			// And what a check stands for: each @nopanic tree within the
			// need its entry checks. Under AddressSanitizer, whose
			// redzones give each addressable local a frame no source
			// estimate bounds (std/crypto/mldsa's ct_groups took 19,552
			// bytes against the 13,600 its entry checks, #2451's ready
			// run), within the need and half the margin the check keeps
			// below it, as the split's threshold is: a task's stack has no
			// guard page (SPEC §6.1), so a tree past that is still refused.
			within := int64(0)
			if AddressSanitized(tool.Args) {
				within = margin / 2
			}
			if err := MeasuredNeedsWithin(frames, within, append([]string{c}, also...)...); err != nil {
				return "", out, err
			}
			if len(needs) > 0 {
				splitsMade.Store(memo, maps.Clone(needs))
			}
			return obj, out, nil
		}
		var why []string
		for _, o := range over {
			why = append(why, o.String())
			fn := Source(o.Func)
			need := o.Bytes
			if o.Dynamic && !o.Bounded {
				need += ScrubPad
			}
			switch {
			case o.Body || strings.HasSuffix(fn, BodySuffix):
				// A body grown past the frame it was split with and the
				// margin: what is inlined into it changed with the split.
				// Its wrapper asks for the frame it has now.
				fn = strings.TrimSuffix(fn, BodySuffix)
			case bodies[fn+BodySuffix] != 0:
				// A wrapper over the threshold: nothing more to split.
				return "", out, errors.New("internal: frame estimate: " + strings.Join(why, "; "))
			}
			if need > needs[fn] {
				needs[fn] = need
			}
		}
		if round+1 >= Rounds {
			return "", out, fmt.Errorf("internal: frame estimate: still over after %d rounds: %s", Rounds, strings.Join(why, "; "))
		}
		// Split again from the unit as it was generated, every function
		// with the largest frame measured for it so far.
		if c, bodies, err = split(orig, needs); err != nil {
			return "", out, fmt.Errorf("internal: frame estimate: %v (%s)", err, strings.Join(why, "; "))
		}
	}
}

// splitsMade holds, for the process, each split Measure finished: the
// needs it split with, by all its measure depends on (Compiler.key).
// A memo changes how many compiles a build takes, never what it makes:
// a split it starts from is the one a fresh measure of the same text,
// compiler, flags, target and margin makes, and what it compiles is
// measured and checked as on a miss. Keyed by the object's name, as
// first written, three callers' names left out the compiler and two
// the flags too, and a measure started from another compiler's or
// other flags' split, which its own would not make (asm's review of
// #2396).
var splitsMade sync.Map

// Compiler is what a measure's compile depends on besides the text: the
// compiler (its identity, target.CCIdentity, not its name), every flag
// it is given, and the target, where the flags do not name it.
type Compiler struct {
	CC     string
	Args   []string
	Target string
	// Deps, when not nil, keys each object by what its compile read as
	// well (target.DepCache, #2426): cacheObj's name is then the
	// object's first key, and compile must have the compiler write the
	// compile's dependency list to DepFile(tmp) (target.DepFlags). It
	// is not in the memo's key: a split started from is measured and
	// checked as on a miss, and an object is named by the digest.
	Deps *target.DepCache
	// CompiledIn is where the compile of src runs, which a relative name
	// of its dependency list is read against; nil, or "", the process's
	// own directory.
	CompiledIn func(src string) string
}

// DepFile is where the compile into tmp writes its dependency list,
// under Compiler.Deps.
func DepFile(tmp string) string { return tmp + ".d" }

// placeDeps puts tmp, compiled from src, into the cache under key1 and
// the digest of what its compile read (target.DepCache.Place), its
// report beside it, and returns the object to link. One that Place
// leaves out, its list unread or a file of it changed during the
// compile, goes with its report to the build's own directory
// (DepCache.Uncached): linked from there and compiled again next time.
// The report is placed after the object, whose name holds the digest:
// a build that finds the object first finds no report and compiles
// again, placing over neither.
func placeDeps(tool Compiler, key1, tmp, src string, begun target.Compile) (string, error) {
	cmdDir := ""
	if tool.CompiledIn != nil {
		cmdDir = tool.CompiledIn(src)
	}
	placed, err := tool.Deps.Place(filepath.Dir(key1), strings.TrimSuffix(filepath.Base(key1), ".o"), ".o", tmp, DepFile(tmp), cmdDir, begun)
	if err != nil {
		os.Remove(SU(tmp))
		return "", err
	}
	if placed == tmp {
		own := tool.Deps.Uncached(tmp)
		if own != tmp && os.Rename(SU(tmp), SU(own)) != nil {
			os.Remove(SU(tmp))
		}
		return own, nil
	}
	if target.PlaceCached(SU(tmp), SU(placed)) != nil {
		os.Remove(SU(tmp))
	}
	return placed, nil
}

// key is the memo's key for text measured with margin.
func (c Compiler) key(text string, margin int64) string {
	sum := sha256.New()
	fmt.Fprintf(sum, "%s\x00%s\x00%d\x00", target.CCIdentity(c.CC), c.Target, margin)
	for _, a := range c.Args {
		fmt.Fprintf(sum, "%d\x00%s", len(a), a)
	}
	fmt.Fprintf(sum, "\x00%d\x00%s", len(text), text)
	return string(sum.Sum(nil))
}

// ObjectName is the object Measure's cacheObj names for text, compiled
// by cc with args, in dir: by the compiler's identity
// (target.CCIdentity), the flags and the text, all three of what an
// object and a split depend on.
func ObjectName(dir, prefix, cc string, args []string, text string) string {
	sum := sha256.Sum256([]byte(target.CCIdentity(cc) + "\x00" + strings.Join(args, "\x00") + "\x00" + text))
	return filepath.Join(dir, fmt.Sprintf("%s-%x.o", prefix, sum[:8]))
}

// WriteTo is Measure's write for one path, which every text is written
// to in turn: a build's own directory, which nothing else reads.
func WriteTo(path string) func(c string) (string, error) {
	return func(c string) (string, error) {
		return path, os.WriteFile(path, []byte(c), 0o644)
	}
}

// CheckObject reads the report a compile with -fstack-usage wrote for
// obj, a unit that is not split (the runtime's), and returns an
// "internal: frame estimate" error naming each frame over threshold, or
// for a report that is missing or unreadable (#2358).
func CheckObject(obj string, threshold int64) error {
	data, err := os.ReadFile(SU(obj))
	if err != nil {
		return fmt.Errorf("internal: frame estimate: the compiler wrote no stack usage report (-fstack-usage) for %s: %v", obj, err)
	}
	frames, err := Parse(data)
	if err != nil {
		return fmt.Errorf("internal: frame estimate: %s: %v", SU(obj), err)
	}
	over := Check(frames, threshold, threshold, nil)
	if len(over) == 0 {
		return nil
	}
	var why []string
	for _, o := range over {
		why = append(why, o.String())
	}
	return errors.New("internal: frame estimate: " + strings.Join(why, "; "))
}

// FreeMargin is DX_STACK_MARGIN of the freestanding runtime as the
// C is compiled: 8 KiB (deox_free.h), or what -DDX_STACK_MARGIN=N among
// flags, the host's $DEOX_CFLAGS, sets.
func FreeMargin(flags []string) int64 {
	margin := int64(8 * 1024)
	for i, f := range flags {
		if f == "-D" && i+1 < len(flags) {
			// -D DX_STACK_MARGIN=N, the define a word of its own.
			f = "-D" + flags[i+1]
		}
		if v, ok := strings.CutPrefix(f, "-DDX_STACK_MARGIN="); ok {
			if n, err := strconv.ParseInt(v, 0, 64); err == nil {
				margin = n
			}
		}
	}
	return margin
}

// noPanicBody says whether name, in one of the unit texts (C or IR), is
// a function that goes without a prologue check inside a bound cgen
// checks for it at its entry, and so is never split: a wrapper's check
// would add a panic where cgen promised none, in @nopanic code that may
// run in an interrupt (#2396). In C, a @nopanic function's body, which
// cgen names _np, its entry checking the whole tree it reaches
// (DX_STACK_NEED, nopanic.go); C's other unchecked functions (a bridge,
// a closure's thunk) are split as any. In IR, a function's definition
// (ll_) without the check: a @nopanic body, its C entry checking its
// tree, or a leaf, whose chain cgen holds to its leaf budget (leaf.go).
// The IR has no bridges; its llu_ handlers, which run a frame's cleanups
// as a panic unwinds it, are split as any.
func noPanicBody(name string, texts []string) bool {
	for _, text := range texts {
		if start, end, _, err := findDefinition(text, name); err == nil {
			return strings.HasSuffix(name, "_np") && !strings.Contains(text[start:end], "DX_STACK_CHECK()")
		}
		if start, end, _, err := findIRDefinition(text, name); err == nil {
			return strings.HasPrefix(name, "ll_") && !strings.Contains(text[start:end], "stack.over:")
		}
	}
	return false
}
