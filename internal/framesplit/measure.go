package framesplit

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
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

// Measure compiles a unit's C with -fstack-usage, reads what the
// compiler says of each function's frame, and splits a function whose
// frame is over half the margin into a checking wrapper and a body
// (SplitC, SplitIR), compiling again, until every frame is within
// its limit or Rounds rounds have run; a body grown past its limit is
// split again with the frame it has. The object is cached
// by the C it was made from, the report beside it. src is where the C is
// written for the compiler (debug: the file its #line directives name),
// compile runs the compiler on it into tmp, and split splits the
// functions it is given (SplitC for C, SplitIR for IR): always in the
// unit as generated, every function split so far with its body's need,
// and it returns every body it made.
func Measure(cacheObj func(c string) string, src, c string, margin int64, compile func(tmp string) (string, error), split func(c string, fns map[string]int64) (string, map[string]int64, error)) (obj, out string, err error) {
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
	var frames []Frame
	for round := 0; ; round++ {
		obj = cacheObj(c)
		su := SU(obj)
		if _, e1 := os.Stat(obj); e1 == nil {
			if data, e2 := os.ReadFile(su); e2 == nil {
				if frames, err = Parse(data); err != nil {
					return "", "", fmt.Errorf("internal: frame estimate: %s: %v", su, err)
				}
				goto check
			}
		}
		if err = os.WriteFile(src, []byte(c), 0o644); err != nil {
			return "", err.Error() + "\n", err
		}
		{
			tmp := obj + fmt.Sprintf(".%d.o", os.Getpid())
			o, e := compile(tmp)
			out += o
			if e != nil {
				os.Remove(tmp)
				return "", out, e
			}
			data, e := os.ReadFile(SU(tmp))
			if e != nil {
				os.Remove(tmp)
				return "", out, fmt.Errorf("internal: frame estimate: the compiler wrote no stack usage report (-fstack-usage) for %s: %v", src, e)
			}
			if frames, err = Parse(data); err != nil {
				return "", out, fmt.Errorf("internal: frame estimate: %s: %v", SU(tmp), err)
			}
			if e := os.WriteFile(su, data, 0o644); e != nil {
				return "", out, e
			}
			os.Remove(SU(tmp))
			os.Rename(tmp, obj)
		}
	check:
		over := Check(frames, threshold, margin, bodies)
		if len(over) == 0 {
			if strings.Contains(c, InlineSuffix) {
				if err := Inlined(obj); err != nil {
					return "", out, err
				}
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

// Inlined says whether every call of a split function's inline copy in
// the object obj was inlined (SplitC, SplitIR): the copies' frames are
// not checked, as each merges into a split body whose wrapper checks the
// whole, which holds only if no instruction still calls one. It reads
// the object's disassembly with llvm-objdump, or objdump, and returns an
// "internal: frame estimate" error naming a copy still called, or saying
// that neither tool is there to show it.
func Inlined(obj string) error {
	var dis []byte
	var err error
	for _, tool := range []string{"llvm-objdump", "objdump"} {
		if path, e := exec.LookPath(tool); e == nil {
			// A disassembly names the split bodies: GNU objdump, given an
			// object of another architecture, prints none and exits 0,
			// and would show nothing called.
			if out, e := exec.Command(path, "-d", obj).Output(); e == nil && strings.Contains(string(out), BodySuffix+">:") {
				dis = out
				break
			} else if e != nil {
				err = e
			} else {
				err = fmt.Errorf("%s does not disassemble it", tool)
			}
		}
	}
	if dis == nil {
		return fmt.Errorf("internal: frame estimate: %s has inline copies of split functions, and neither llvm-objdump nor objdump is on the PATH to show that each was inlined: %v", obj, err)
	}
	for _, line := range strings.Split(string(dis), "\n") {
		// A label is "ADDR <name>:"; an instruction that names a copy
		// is a call, a jump or an address taken of it.
		if i := strings.Index(line, InlineSuffix+">"); i >= 0 && !strings.HasSuffix(strings.TrimSpace(line), ">:") {
			return fmt.Errorf("internal: frame estimate: an inline copy is still called, not inlined, in %s: %s", obj, strings.TrimSpace(line))
		}
	}
	return nil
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
