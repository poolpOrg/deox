package framesplit

import (
	"debug/elf"
	"fmt"
	"os"
	"sort"
	"strings"
)

// Graph is what a build's objects say of their functions: each one's
// frame, from the stack usage report beside its object (-fstack-usage),
// and the functions it calls, from its object's relocations. Its
// deepest chains bound what a call may use below its caller, from the
// frames the compilers made, where cgen's bounds are estimates from the
// source (#2447).
type Graph struct {
	Frames map[string]int64
	Calls  map[string]map[string]bool
	// Defined are the functions the objects define, when the graph
	// was read with their reports (ObjectGraph): one of them on a
	// chain with no frame in a report is an error, not a frame of 0
	// (#2478's dispatch: a frame or a call the reader misses reads as
	// a shorter chain, the one failure the measure is for).
	Defined map[string]bool
}

// ObjectGraph reads objs, ELF relocatable objects compiled with a
// section for each function (-ffunction-sections), and their reports.
// A relocation in a function's section that names a function, or the
// section of one, is a call of it: an address taken counts too, which
// can only make a chain longer. A function with no report, written in
// assembly or defined elsewhere, has no frame here.
func ObjectGraph(objs ...string) (*Graph, error) {
	g := &Graph{Frames: map[string]int64{}, Calls: map[string]map[string]bool{}, Defined: map[string]bool{}}
	for _, obj := range objs {
		if err := g.readObject(obj); err != nil {
			return nil, err
		}
		data, err := os.ReadFile(SU(obj))
		if err != nil {
			continue
		}
		frames, err := Parse(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", SU(obj), err)
		}
		for _, f := range frames {
			if f.Bytes > g.Frames[f.Func] {
				g.Frames[f.Func] = f.Bytes
			}
		}
	}
	return g, nil
}

// ObjectCalls is ObjectGraph's calls alone, for an object whose frames
// are read another way (cmd/deox's TestSwitchIrqSum, from the stack
// sizes clang puts in the object).
func ObjectCalls(obj string) (*Graph, error) {
	g := &Graph{Frames: map[string]int64{}, Calls: map[string]map[string]bool{}}
	if err := g.readObject(obj); err != nil {
		return nil, err
	}
	return g, nil
}

func (g *Graph) readObject(obj string) error {
	f, err := elf.Open(obj)
	if err != nil {
		return err
	}
	defer f.Close()
	syms, err := f.Symbols()
	if err != nil {
		return fmt.Errorf("%s: %v", obj, err)
	}
	// The functions each section defines. On arm a function's value
	// has the Thumb bit set, its address plus 1: a relocation at the
	// function's first byte, a tail call that is the whole function
	// (b.w at offset 0), would otherwise lie before it and be missed
	// (#2478's dispatch, clang 18's Cortex-M33 face of pick).
	defined := map[elf.SectionIndex][]elf.Symbol{}
	for i := range syms {
		s := &syms[i]
		if elf.ST_TYPE(s.Info) == elf.STT_FUNC && s.Section != elf.SHN_UNDEF && s.Section < elf.SHN_LORESERVE {
			if f.Machine == elf.EM_ARM {
				s.Value &^= 1
			}
			if g.Defined != nil {
				g.Defined[s.Name] = true
			}
			defined[s.Section] = append(defined[s.Section], *s)
			if g.Calls[s.Name] == nil {
				g.Calls[s.Name] = map[string]bool{}
			}
		}
	}
	for _, sec := range f.Sections {
		if sec.Type != elf.SHT_REL && sec.Type != elf.SHT_RELA {
			continue
		}
		callers := defined[elf.SectionIndex(sec.Info)]
		if len(callers) == 0 {
			continue
		}
		data, err := sec.Data()
		if err != nil {
			return fmt.Errorf("%s: %s: %v", obj, sec.Name, err)
		}
		for _, r := range relocations(f, sec.Type == elf.SHT_RELA, data) {
			if r.sym == 0 || int(r.sym) > len(syms) {
				continue
			}
			s := syms[r.sym-1]
			var callees []string
			// A relocation naming a function's own symbol is a call of
			// itself, a recursion; one naming its section may be its
			// own jump table or constants, and is not.
			self := false
			switch elf.ST_TYPE(s.Info) {
			case elf.STT_FUNC:
				callees, self = []string{s.Name}, true
			case elf.STT_SECTION:
				for _, d := range defined[s.Section] {
					callees = append(callees, d.Name)
				}
			case elf.STT_NOTYPE:
				if s.Section == elf.SHN_UNDEF && s.Name != "" {
					callees = []string{s.Name}
				}
			}
			for _, from := range callers {
				// A function's relocation lies inside it, which
				// with a section a function is every one of its
				// section's.
				if r.off < from.Value || (from.Size > 0 && r.off >= from.Value+from.Size) {
					continue
				}
				for _, to := range callees {
					if to != from.Name || self {
						g.Calls[from.Name][to] = true
					}
				}
			}
		}
	}
	return nil
}

type relocation struct {
	off uint64
	sym uint32
}

// relocations decodes a REL or RELA section of f's class.
func relocations(f *elf.File, rela bool, data []byte) []relocation {
	bo := f.ByteOrder
	var out []relocation
	if f.Class == elf.ELFCLASS32 {
		size := 8
		if rela {
			size = 12
		}
		for i := 0; i+size <= len(data); i += size {
			out = append(out, relocation{uint64(bo.Uint32(data[i:])), bo.Uint32(data[i+4:]) >> 8})
		}
		return out
	}
	size := 16
	if rela {
		size = 24
	}
	for i := 0; i+size <= len(data); i += size {
		out = append(out, relocation{bo.Uint64(data[i:]), uint32(bo.Uint64(data[i+8:]) >> 32)})
	}
	return out
}

// Deepest is the most a call of f may use below its caller, along its
// deepest chain of calls, and that chain. A cycle among the runtime's
// own functions (dx_, its panic's way back into itself, which a second
// panic leaves by the straight path) counts its frames once; a cycle
// through a function of the program's (dxe_, a recursion under
// @bound(n), whose n the object does not say) is an error.
func (g *Graph) Deepest(f string) (int64, []string, error) {
	memo := map[string]int64{}
	paths := map[string][]string{}
	var walk func(f string, on map[string]bool, stack []string) (int64, []string, error)
	walk = func(f string, on map[string]bool, stack []string) (int64, []string, error) {
		if d, ok := memo[f]; ok {
			return d, paths[f], nil
		}
		if on[f] {
			i := len(stack) - 1
			for i >= 0 && stack[i] != f {
				i--
			}
			cycle := append(append([]string{}, stack[i:]...), f)
			for _, c := range cycle {
				if strings.HasPrefix(c, "dxe_") {
					return 0, nil, fmt.Errorf("a recursion on the chain, %s: the object does not say how deep it goes", strings.Join(cycle, " > "))
				}
			}
			return 0, nil, nil
		}
		if g.Defined[f] {
			if _, ok := g.Frames[f]; !ok {
				return 0, nil, fmt.Errorf("%s, on the chain %s, has no frame in the compiler's report (-fstack-usage): its stack cannot be counted", f, strings.Join(append(append([]string{}, stack...), f), " > "))
			}
		}
		on[f] = true
		var best int64
		var bp []string
		callees := make([]string, 0, len(g.Calls[f]))
		for c := range g.Calls[f] {
			callees = append(callees, c)
		}
		sort.Strings(callees)
		for _, c := range callees {
			d, p, err := walk(c, on, append(stack, f))
			if err != nil {
				return 0, nil, err
			}
			if d > best {
				best, bp = d, p
			}
		}
		delete(on, f)
		d := g.Frames[f] + best
		p := append([]string{fmt.Sprintf("%s:%d", f, g.Frames[f])}, bp...)
		memo[f], paths[f] = d, p
		return d, p, nil
	}
	return walk(f, map[string]bool{}, nil)
}

// Reaches says whether a function whose name begins with prefix is on
// some chain from f.
func (g *Graph) Reaches(f, prefix string) bool {
	seen := map[string]bool{}
	var walk func(string) bool
	walk = func(f string) bool {
		if seen[f] {
			return false
		}
		seen[f] = true
		for c := range g.Calls[f] {
			if strings.HasPrefix(c, prefix) || walk(c) {
				return true
			}
		}
		return false
	}
	return walk(f)
}
