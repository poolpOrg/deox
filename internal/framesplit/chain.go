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
	// branchOnly are the functions whose whole body is one tail
	// branch, read from their bytes: no instruction of theirs moves the
	// stack pointer, so their frame is 0 where no report gives one.
	branchOnly map[string]bool
	// sized are the frames the objects' .stack_sizes sections give
	// (clang's -fstack-size-section), for a function the reports leave
	// out.
	sized map[string]int64
}

// ObjectGraph reads objs, ELF relocatable objects compiled with a
// section for each function (-ffunction-sections), and their reports.
// A relocation in a function's section that names a function, or the
// section of one, is a call of it: an address taken counts too, which
// can only make a chain longer. A function defined elsewhere, the
// host's or a library's, has no frame here and counts nothing: its
// frames are its owner's to budget. A function the objects define with
// no line in their reports is counted only where its frame is given
// otherwise: by the object's .stack_sizes section, which clang writes
// under -fstack-size-section (gcc has no such flag, and its reports
// leave no function out), or, where neither does, by its bytes, a body
// that is one tail branch having a frame of 0 (branchFrame). Any other,
// one written in assembly among them, is an error when a chain reaches
// it (Deepest): none is on runtime/switch's chains today. #2478's
// dispatches: clang 18 writes no report line for a function with no
// frame, pick's face (a b.w alone) and __aeabi_memclr on the Cortex-M33,
// which clang 23 reports as 0.
func ObjectGraph(objs ...string) (*Graph, error) {
	g := &Graph{Frames: map[string]int64{}, Calls: map[string]map[string]bool{}, Defined: map[string]bool{}, branchOnly: map[string]bool{}, sized: map[string]int64{}}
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
	// The reports first; then .stack_sizes; then the bytes.
	for name, n := range g.sized {
		if _, ok := g.Frames[name]; !ok {
			g.Frames[name] = n
		}
	}
	for name := range g.branchOnly {
		if _, ok := g.Frames[name]; !ok {
			g.Frames[name] = 0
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

// readObject adds obj's functions and calls. What it cannot see: a
// call through a function pointer held in a variable, whose relocation
// names the variable (an STT_OBJECT), not the function stored in it.
// On runtime/switch's chains the one such call is dx_panic_interrupt's
// of dx_held_walk, which nothing sets on a none target (deox_tasks.c,
// hosted, does): cmd/deox's TestSwitchIrqHeldWalkUnset holds that the
// none runtime never stores to it, so the day a store is added the row
// asks for the edge (asm's review of #2478).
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
	if g.sized != nil {
		if err := g.readStackSizes(f, syms, defined); err != nil {
			return fmt.Errorf("%s: %v", obj, err)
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
				if g.branchOnly != nil && branchFrame(f, from, r, sectionOf(f, elf.SectionIndex(sec.Info))) {
					g.branchOnly[from.Name] = true
				}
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
	typ uint32
}

// readStackSizes reads f's .stack_sizes sections: entries of a
// function's address, a pointer wide, and its frame, a ULEB128, the
// address a relocation naming the function, its section, or a label at
// its start. An entry whose relocation names none of them is left out.
func (g *Graph) readStackSizes(f *elf.File, syms []elf.Symbol, defined map[elf.SectionIndex][]elf.Symbol) error {
	word := 4
	if f.Class == elf.ELFCLASS64 {
		word = 8
	}
	for i, sec := range f.Sections {
		if sec.Name != ".stack_sizes" {
			continue
		}
		data, err := sec.Data()
		if err != nil {
			return err
		}
		names := map[uint64][]string{}
		for _, rs := range f.Sections {
			if (rs.Type != elf.SHT_REL && rs.Type != elf.SHT_RELA) || int(rs.Info) != i {
				continue
			}
			rd, err := rs.Data()
			if err != nil {
				return err
			}
			for _, r := range relocations(f, rs.Type == elf.SHT_RELA, rd) {
				if r.sym == 0 || int(r.sym) > len(syms) {
					continue
				}
				s := syms[r.sym-1]
				switch elf.ST_TYPE(s.Info) {
				case elf.STT_FUNC:
					names[r.off] = append(names[r.off], s.Name)
				case elf.STT_SECTION:
					for _, d := range defined[s.Section] {
						names[r.off] = append(names[r.off], d.Name)
					}
				case elf.STT_NOTYPE:
					// A local label at the function's start, as riscv's
					// assembler names it (.L0): the function there.
					for _, d := range defined[s.Section] {
						if d.Value == s.Value {
							names[r.off] = append(names[r.off], d.Name)
						}
					}
				}
			}
		}
		for off := 0; off+word < len(data); {
			at := uint64(off)
			off += word
			var n int64
			for shift := 0; off < len(data); shift += 7 {
				b := data[off]
				off++
				n |= int64(b&0x7f) << shift
				if b&0x80 == 0 {
					break
				}
			}
			for _, name := range names[at] {
				if n > g.sized[name] {
					g.sized[name] = n
				} else if _, ok := g.sized[name]; !ok {
					g.sized[name] = n
				}
			}
		}
	}
	return nil
}

// sectionOf is f's section at index i, nil when there is none.
func sectionOf(f *elf.File, i elf.SectionIndex) *elf.Section {
	if int(i) < len(f.Sections) {
		return f.Sections[i]
	}
	return nil
}

// branchFrame says whether fn, whose code is in text, is one tail
// branch alone, the relocation r at its first byte: a body of a single
// instruction that is a branch moves no stack pointer, so its frame is
// 0. It reads the instruction's bytes, per architecture: Thumb-2's b.w
// (R_ARM_THM_JUMP24), AArch64's b (R_AARCH64_JUMP26), RISC-V's tail,
// auipc then jalr with no link (R_RISCV_CALL, R_RISCV_CALL_PLT), and
// x86-64's jmp rel32 (its relocation one byte in, at the operand).
func branchFrame(f *elf.File, fn elf.Symbol, r relocation, text *elf.Section) bool {
	if text == nil || text.Type != elf.SHT_PROGBITS {
		return false
	}
	code, err := text.Data()
	if err != nil || fn.Value+fn.Size > uint64(len(code)) {
		return false
	}
	b := code[fn.Value : fn.Value+fn.Size]
	le := f.ByteOrder
	if f.Machine == elf.EM_X86_64 {
		return len(b) == 5 && r.off == fn.Value+1 && b[0] == 0xE9 && (r.typ == uint32(elf.R_X86_64_PLT32) || r.typ == uint32(elf.R_X86_64_PC32))
	}
	if r.off != fn.Value {
		return false
	}
	switch f.Machine {
	case elf.EM_ARM:
		if len(b) != 4 || r.typ != uint32(elf.R_ARM_THM_JUMP24) {
			return false
		}
		hw1, hw2 := le.Uint16(b), le.Uint16(b[2:])
		return hw1&0xF800 == 0xF000 && hw2&0xD000 == 0x9000
	case elf.EM_AARCH64:
		return len(b) == 4 && r.typ == uint32(elf.R_AARCH64_JUMP26) && le.Uint32(b)&0xFC000000 == 0x14000000
	case elf.EM_RISCV:
		if len(b) != 8 || (r.typ != uint32(elf.R_RISCV_CALL) && r.typ != uint32(elf.R_RISCV_CALL_PLT)) {
			return false
		}
		auipc, jalr := le.Uint32(b), le.Uint32(b[4:])
		// auipc rd, then jalr x0, rd: a jump that saves no return
		// address, through the register auipc set.
		rd := (auipc >> 7) & 31
		return auipc&0x7F == 0x17 && jalr&0x7F == 0x67 && (jalr>>7)&31 == 0 && (jalr>>15)&31 == rd
	}
	return false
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
			info := bo.Uint32(data[i+4:])
			out = append(out, relocation{uint64(bo.Uint32(data[i:])), info >> 8, info & 0xff})
		}
		return out
	}
	size := 16
	if rela {
		size = 24
	}
	for i := 0; i+size <= len(data); i += size {
		info := bo.Uint64(data[i+8:])
		out = append(out, relocation{bo.Uint64(data[i:]), uint32(info >> 32), uint32(info)})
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
