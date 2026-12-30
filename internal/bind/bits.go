package bind

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// C's bit-fields (docs/layout.md, step 3). clang places each one by the
// target's ABI, and -fdump-record-layouts says where: a byte and a bit
// range from it. bind copies that answer into @bits units, each an
// integer of 8 to 128 bits at an offset of its own size, inside the
// bytes the struct's other fields leave: the widest the struct's
// alignment allows, so that a run C packs into one word is one unit.
// A probe then asks clang whether a struct of those units, as uintN_t,
// and the other fields is laid out as the C struct is, naturally or
// with the struct's alignment raised; a struct that is neither is
// opaque. No rule of the ABI's is written here.

// place is where clang puts a field: its byte, and for a bit-field its
// bits from that byte, lo to hi; zero is an unnamed bit-field of width
// zero, which only ends a unit.
type place struct {
	off    int64
	lo, hi int
	bits   bool
	zero   bool
}

// unit is a @bits struct bind writes for bit-fields of one record:
// at bit `at` of the record, `width` bits wide.
type unit struct {
	at, width int
	fields    []int // the record's fields it holds, in bit order
	name      string
}

var bitsMark = regexp.MustCompile(`deox-bits(al)?-(\d+|sentinel)`)

// bitSign says how a bit-field of type t is read: a bool, or a signed
// or unsigned width; an error for a type whose signedness is the
// compiler's (plain char, an enum).
func (b *binder) bitSign(t *cType) (isBool, signed bool, err error) {
	for i := 0; i < 16 && t.kind == cTypedef; i++ {
		switch t.name {
		case "bool":
			return true, false, nil
		case "size_t", "uintptr_t", "__size_t":
			return false, false, nil
		case "ssize_t", "intptr_t", "ptrdiff_t", "__signed_size_t", "__ptrdiff_t":
			return false, true, nil
		}
		if _, ok := ffiTypedefs[t.name]; ok {
			return false, !strings.HasPrefix(t.name, "u"), nil
		}
		td := b.typedefs[t.name]
		if td == nil {
			return false, false, fmt.Errorf("a bit-field of %s, which is not declared", t.name)
		}
		t = td.typ
	}
	if t.kind == cBuiltin {
		switch {
		case t.name == "_Bool" || t.name == "bool":
			return true, false, nil
		case t.name == "char":
			return false, false, fmt.Errorf("a bit-field of char, which is signed or not as the target says")
		case strings.HasPrefix(t.name, "unsigned"):
			return false, false, nil
		case t.name != "void" && t.name != "float" && t.name != "double":
			return false, true, nil
		}
	}
	if t.kind == cTag && t.tag == "enum" {
		return false, false, fmt.Errorf("a bit-field of an enum, which is signed or not as the compiler decides")
	}
	return false, false, fmt.Errorf("a bit-field of %s, which has no width", t)
}

// hasBits says whether a record has a bit-field.
func (r *record) hasBits() bool {
	for _, f := range r.fields {
		if f.bits {
			return true
		}
	}
	return false
}

// bitUnits groups the bit-fields of every struct that has them into
// @bits units, and asks clang whether the struct those units make is
// laid out as C's; a struct for which either fails is opaque, with
// why.
func (b *binder) bitUnits(clang string) {
	var probed []*record
	for _, r := range sortedRecords(b.records) {
		if r.tag != "struct" || !r.complete || r.why != "" || !r.hasBits() {
			continue
		}
		if !r.known {
			r.why = "it has bit-fields, and clang did not say where they lie"
			continue
		}
		if why := b.placeUnits(r); why != "" {
			r.why = why
			continue
		}
		probed = append(probed, r)
	}
	if len(probed) == 0 {
		return
	}
	failed := func() {
		for _, r := range probed {
			r.why = "it has bit-fields, and clang could not be asked whether @bits units hold them"
		}
	}
	var probe strings.Builder
	fmt.Fprintf(&probe, "#include %q\n#include <stddef.h>\n#include <stdint.h>\n", b.header)
	// Every probe that runs reports this one; its absence says the
	// probe did not run, and nothing is concluded.
	probe.WriteString("_Static_assert(0, \"deox-bits-sentinel\");\n")
	for i, r := range probed {
		spell := "struct " + r.name
		if r.byName {
			spell = r.name
		}
		members := func() string {
			var s strings.Builder
			for j, f := range r.fields {
				if !f.bits {
					fmt.Fprintf(&s, "\t__typeof__(((%s *)0)->%s) %s;\n", spell, f.name, f.name)
					continue
				}
				if u := r.unitOf[j]; u >= 0 && r.units[u].fields[0] == j {
					ct := fmt.Sprintf("uint%d_t", r.units[u].width)
					if r.units[u].width == 128 {
						ct = "unsigned __int128"
					}
					fmt.Fprintf(&s, "\t%s deox_unit_%d;\n", ct, u)
				}
			}
			return s.String()
		}
		offsets := func(tag string) string {
			var s strings.Builder
			for j, f := range r.fields {
				if !f.bits {
					fmt.Fprintf(&s, "\n\t&& offsetof(struct %s, %s) == %d", tag, f.name, r.places[j].off)
				}
			}
			for u, un := range r.units {
				fmt.Fprintf(&s, "\n\t&& offsetof(struct %s, deox_unit_%d) == %d", tag, u, un.at/8)
			}
			return s.String()
		}
		fmt.Fprintf(&probe, "struct deox_bits_%d {\n%s};\n", i, members())
		fmt.Fprintf(&probe, "_Static_assert(sizeof(%s) == sizeof(struct deox_bits_%d) && _Alignof(%s) == _Alignof(struct deox_bits_%d)%s, \"deox-bits-%d\");\n",
			spell, i, spell, i, offsets(fmt.Sprintf("deox_bits_%d", i)), i)
		fmt.Fprintf(&probe, "struct deox_bitsal_%d {\n%s} __attribute__((aligned(%d)));\n", i, members(), r.align)
		fmt.Fprintf(&probe, "_Static_assert(sizeof(%s) == sizeof(struct deox_bitsal_%d)%s, \"deox-bitsal-%d\");\n",
			spell, i, offsets(fmt.Sprintf("deox_bitsal_%d", i)), i)
	}
	dir, err := os.MkdirTemp("", "deox-bind-")
	if err != nil {
		failed()
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "bits.c")
	if err := os.WriteFile(path, []byte(probe.String()), 0o644); err != nil {
		failed()
		return
	}
	args := append(append([]string{}, b.opts.Flags...), "-x", "c", "-fsyntax-only", "-w", "-ferror-limit=0", path)
	cmd := exec.Command(clang, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	_ = cmd.Run()
	ran := false
	notNatural, notAligned := map[int]bool{}, map[int]bool{}
	for _, m := range bitsMark.FindAllStringSubmatch(stderr.String(), -1) {
		if m[2] == "sentinel" {
			ran = true
			continue
		}
		if i, err := strconv.Atoi(m[2]); err == nil {
			if m[1] == "" {
				notNatural[i] = true
			} else {
				notAligned[i] = true
			}
		}
	}
	if !ran {
		failed()
		return
	}
	for i, r := range probed {
		switch {
		case !notNatural[i]:
		case !notAligned[i]:
			r.raise = true
		default:
			r.why = "it has bit-fields, which clang places where @bits units of a @c struct cannot lie"
		}
	}
}

// placeUnits groups r's named bit-fields into units, each the widest
// integer, up to the record's alignment, that lies at a multiple of its
// size inside the bytes its run of bit-fields has: from the run's first
// byte up to the next field that is not a bit-field. It says why when a
// field fits none.
func (b *binder) placeUnits(r *record) string {
	r.unitOf = make([]int, len(r.fields))
	for i := range r.unitOf {
		r.unitOf[i] = -1
	}
	used := map[string]bool{}
	for _, f := range r.fields {
		used[safeName(f.name)] = true
	}
	var cur *unit
	runLo, runHi, floor := 0, 0, 0
	for i, f := range r.fields {
		if !f.bits {
			cur = nil
			continue
		}
		p := r.places[i]
		if i == 0 || !r.fields[i-1].bits {
			// A new run: its bytes end where the next field that is not
			// a bit-field begins, or with the struct.
			runLo, runHi = int(p.off)*8, int(r.size)*8
			for j := i + 1; j < len(r.fields); j++ {
				if !r.fields[j].bits {
					runHi = int(r.places[j].off) * 8
					break
				}
			}
			floor = runLo
		}
		if p.zero {
			cur = nil
			continue
		}
		if f.name == "" {
			continue // padding: a gap of the unit it falls in, if any
		}
		isBool, signed, err := b.bitSign(f.typ)
		if err != nil {
			return fmt.Sprintf("field %s is %v", f.name, err)
		}
		width := p.hi - p.lo + 1
		if isBool && width != 1 {
			return fmt.Sprintf("field %s is a bool of %d bits", f.name, width)
		}
		if signed && width == 1 {
			return fmt.Sprintf("field %s is a signed bit-field of one bit, which a @bits struct cannot hold (i2 is the narrowest)", f.name)
		}
		lo := int(p.off)*8 + p.lo
		hi := lo + width - 1
		if cur != nil && lo >= cur.at && hi < cur.at+cur.width {
			cur.fields = append(cur.fields, i)
			r.unitOf[i] = len(r.units) - 1
			continue
		}
		cur = nil
		for _, n := range []int{128, 64, 32, 16, 8} {
			at := lo / n * n
			if int64(n/8) > r.align || at < runLo || at < floor || at+n > runHi || hi >= at+n {
				continue
			}
			cur = &unit{at: at, width: n, fields: []int{i}}
			break
		}
		if cur == nil {
			return fmt.Sprintf("its bit-field %s lies across bytes that no @bits unit can hold at a multiple of its own size", f.name)
		}
		for k := len(r.units); ; k++ {
			if name := fmt.Sprintf("bits%d", k); !used[name] {
				cur.name, used[name] = name, true
				break
			}
		}
		r.units = append(r.units, cur)
		r.unitOf[i] = len(r.units) - 1
		floor = cur.at + cur.width
	}
	return ""
}

// unitDecl writes a unit as a @bits struct named typ, its fields from
// bit 0 up, the bits no field takes `_`.
func (b *binder) unitDecl(r *record, u *unit, typ string) string {
	var fs []string
	next := u.at
	gap := func(to int) {
		if to > next {
			fs = append(fs, fmt.Sprintf("    _: %s", widthType(to-next, false)))
		}
	}
	for _, i := range u.fields {
		p := r.places[i]
		lo := int(p.off)*8 + p.lo
		width := p.hi - p.lo + 1
		gap(lo)
		isBool, signed, _ := b.bitSign(r.fields[i].typ)
		t := widthType(width, signed)
		if isBool {
			t = "bool"
		}
		fs = append(fs, fmt.Sprintf("    %s%s: %s", b.pub(), safeName(r.fields[i].name), t))
		next = lo + width
	}
	gap(u.at + u.width)
	return fmt.Sprintf("@bits(u%d) %sstruct %s {\n%s\n}", u.width, b.pub(), typ, strings.Join(fs, "\n"))
}

// widthType is a field of n bits: a width, or the standard integer when
// n is one's size.
func widthType(n int, signed bool) string {
	if signed {
		return fmt.Sprintf("i%d", n)
	}
	return fmt.Sprintf("u%d", n)
}
