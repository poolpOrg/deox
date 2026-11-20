package main

import (
	"bytes"
	"debug/macho"
	"fmt"
	"strings"
)

// describeDiff says where two builds that should be the same bytes
// differ: the first few offsets with the bytes on each side and, for a
// Mach-O file, the part of the file each offset is in. A failure that
// only a machine elsewhere shows has to carry its own evidence.
func describeDiff(a, b []byte) string {
	var sb strings.Builder
	if len(a) != len(b) {
		fmt.Fprintf(&sb, "lengths %d and %d\n", len(a), len(b))
	}
	n := min(len(a), len(b))
	where := machoParts(a)
	shown, total, last := 0, 0, -2
	for i := 0; i < n; i++ {
		if a[i] == b[i] {
			continue
		}
		total++
		// One line for each run of differing bytes, sixteen runs.
		if i == last+1 {
			last = i
			continue
		}
		last = i
		if shown == 16 {
			continue
		}
		shown++
		end := min(i+16, n)
		fmt.Fprintf(&sb, "offset %#x%s: % x | % x  %q | %q\n", i, where(i), a[i:end], b[i:end], printable(a[i:end]), printable(b[i:end]))
	}
	fmt.Fprintf(&sb, "%d bytes differ", total)
	return sb.String()
}

// printable is b with what is not ASCII text replaced by dots.
func printable(b []byte) string {
	out := make([]byte, len(b))
	for i, c := range b {
		if c < 0x20 || c > 0x7e {
			c = '.'
		}
		out[i] = c
	}
	return string(out)
}

// machoParts returns what names the part of a Mach-O file an offset is
// in: a section, or the piece of the link-edit data a load command
// points at (the symbol table, the strings, the code signature). For a
// file of another format it names nothing.
func machoParts(data []byte) func(int) string {
	type part struct {
		lo, hi uint64
		name   string
	}
	var parts []part
	f, err := macho.NewFile(bytes.NewReader(data))
	if err != nil {
		return func(int) string { return "" }
	}
	for _, s := range f.Sections {
		if s.Offset != 0 {
			parts = append(parts, part{uint64(s.Offset), uint64(s.Offset) + s.Size, s.Seg + "," + s.Name})
		}
	}
	if f.Symtab != nil {
		parts = append(parts,
			part{uint64(f.Symtab.Symoff), uint64(f.Symtab.Symoff) + uint64(f.Symtab.Nsyms)*16, "symbol table"},
			part{uint64(f.Symtab.Stroff), uint64(f.Symtab.Stroff) + uint64(f.Symtab.Strsize), "symbol names"})
	}
	// The commands the package does not take apart: each is a command,
	// its size, and for these an offset and a size in the file.
	names := map[uint32]string{0x1d: "code signature", 0x1e: "segment split info", 0x26: "function starts", 0x29: "data in code", 0x80000033: "exports trie", 0x80000034: "chained fixups"}
	off := uint64(32)
	for _, l := range f.Loads {
		raw := l.Raw()
		if len(raw) >= 8 {
			cmd := f.ByteOrder.Uint32(raw)
			if cmd == 0x1b && len(raw) >= 24 {
				parts = append(parts, part{off + 8, off + 24, "LC_UUID"})
			}
			if name, ok := names[cmd]; ok && len(raw) >= 16 {
				lo := uint64(f.ByteOrder.Uint32(raw[8:]))
				parts = append(parts, part{lo, lo + uint64(f.ByteOrder.Uint32(raw[12:])), name})
			}
		}
		off += uint64(len(raw))
	}
	parts = append(parts, part{0, off, "header and load commands"})
	return func(at int) string {
		for _, p := range parts {
			if uint64(at) >= p.lo && uint64(at) < p.hi {
				return " (" + p.name + ")"
			}
		}
		for _, s := range f.Loads {
			if seg, ok := s.(*macho.Segment); ok && uint64(at) >= seg.Offset && uint64(at) < seg.Offset+seg.Filesz {
				return " (" + seg.Name + ")"
			}
		}
		return ""
	}
}
