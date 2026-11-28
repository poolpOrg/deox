package bind

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var layoutMark = regexp.MustCompile(`deox-(layout|packed)-(\d+)`)

// What clang's -fdump-record-layouts prints: a record's header line,
// a field's line (a bit-field's is byte:lo-hi, or byte:- for one of
// width zero), and the closing
// sizes.
var (
	recordHeader = regexp.MustCompile(`^\s*0 \| (?:struct |union )?(\S+)$`)
	recordField  = regexp.MustCompile(`^\s*(\d+)(?::(-|(\d+)-(\d+)))? \|( +)\S`)
	recordSize   = regexp.MustCompile(`\[sizeof=(\d+),(?: dsize=\d+,)? align=(\d+)`)
)

// readLayouts asks clang for the layout of every struct that is bound
// with its fields, to write it as @size and @offset: the checker then
// holds the binding to what C does, and a layout the compiler would
// get wrong is an error at the binding. The probe forces each layout
// with a sizeof under -fdump-record-layouts; the -complete form of the
// flag will not do, since it dumps a record as it is completed, before
// a trailing __attribute__((packed)) is applied. A struct the dump
// says nothing of is written without the assertions.
func (b *binder) readLayouts(clang string) {
	var probed []*record
	var probe strings.Builder
	fmt.Fprintf(&probe, "#include %q\n", b.header)
	for _, r := range sortedRecords(b.records) {
		if r.tag != "struct" || !r.complete || r.why != "" || len(r.fields) == 0 {
			continue
		}
		spell := "struct " + r.name
		if r.byName {
			spell = r.name
		}
		fmt.Fprintf(&probe, "char deox_probe_%d[sizeof(%s)];\n", len(probed), spell)
		probed = append(probed, r)
	}
	if len(probed) == 0 {
		return
	}
	dir, err := os.MkdirTemp("", "deox-bind-")
	if err != nil {
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "layout.c")
	if err := os.WriteFile(path, []byte(probe.String()), 0o644); err != nil {
		return
	}
	args := append(append([]string{}, b.opts.Flags...), "-x", "c", "-fsyntax-only", "-w", "-Xclang", "-fdump-record-layouts", path)
	out, err := exec.Command(clang, args...).Output()
	if err != nil {
		return
	}
	byName := map[string]*record{}
	for _, r := range probed {
		byName[r.name] = r
	}
	var cur *record
	var places []place
	for _, line := range strings.Split(string(out), "\n") {
		if m := recordHeader.FindStringSubmatch(line); m != nil && cur == nil {
			cur, places = byName[m[1]], nil
			continue
		}
		if cur == nil {
			continue
		}
		if m := recordSize.FindStringSubmatch(line); m != nil {
			size, _ := strconv.ParseInt(m[1], 10, 64)
			align, _ := strconv.ParseInt(m[2], 10, 64)
			if len(places) == len(cur.fields) {
				cur.size, cur.align, cur.places, cur.known = size, align, places, true
				cur.offsets = nil
				for _, p := range places {
					cur.offsets = append(cur.offsets, p.off)
				}
			}
			cur = nil
			continue
		}
		// A field of the record itself is indented three spaces after
		// the bar; a field of a nested struct, more.
		if m := recordField.FindStringSubmatch(line); m != nil && len(m[5]) == 3 {
			p := place{}
			p.off, _ = strconv.ParseInt(m[1], 10, 64)
			switch {
			case m[2] == "-":
				p.bits, p.zero = true, true
			case m[2] != "":
				p.bits = true
				p.lo, _ = strconv.Atoi(m[3])
				p.hi, _ = strconv.Atoi(m[4])
			}
			places = append(places, p)
		}
	}
}

// checkLayouts decides each struct whose layout C was asked to change
// (packed, under #pragma pack, or aligned): a @c struct is laid out as
// C lays out a struct naturally (SPEC §9), and a @c @packed one with
// every field at the next byte; binding a struct with any other layout
// would read the wrong bytes, so it is opaque. clang says which: a
// probe compares each such struct with a copy of its fields declared
// naturally, and with one declared packed, by size, alignment and
// every offset. When the probe cannot say, every such struct is
// opaque; nothing is guessed.
func (b *binder) checkLayouts(clang string) {
	var asked []*record
	for _, r := range b.records {
		if r.packed != "" && r.why == "" && r.complete && r.tag == "struct" {
			asked = append(asked, r)
		}
	}
	if len(asked) == 0 {
		return
	}
	sort.Slice(asked, func(i, j int) bool { return asked[i].name < asked[j].name })
	differs := func(r *record) {
		r.why = r.packed + ", so C does not lay it out as a @c struct is laid out"
	}
	var probe strings.Builder
	fmt.Fprintf(&probe, "#include %q\n#pragma pack()\n#include <stddef.h>\n", b.header)
	var probed []*record
	for _, r := range asked {
		spell := "struct " + r.name
		if r.byName {
			spell = r.name
		}
		if r.hasBits() {
			r.why = r.packed + ", and has bit-fields, which a @packed struct does not hold"
			continue
		}
		ok := len(r.fields) > 0
		for _, f := range r.fields {
			if f.name == "" {
				ok = false
			}
		}
		if !ok {
			differs(r)
			continue
		}
		i := len(probed)
		probed = append(probed, r)
		fmt.Fprintf(&probe, "struct deox_natural_%d {\n", i)
		for _, f := range r.fields {
			fmt.Fprintf(&probe, "\t__typeof__(((%s *)0)->%s) %s;\n", spell, f.name, f.name)
		}
		fmt.Fprintf(&probe, "};\n_Static_assert(sizeof(%s) == sizeof(struct deox_natural_%d) && _Alignof(%s) == _Alignof(struct deox_natural_%d)", spell, i, spell, i)
		for _, f := range r.fields {
			fmt.Fprintf(&probe, "\n\t&& offsetof(%s, %s) == offsetof(struct deox_natural_%d, %s)", spell, f.name, i, f.name)
		}
		fmt.Fprintf(&probe, ", \"deox-layout-%d\");\n", i)
		fmt.Fprintf(&probe, "struct deox_packed_%d {\n", i)
		for _, f := range r.fields {
			fmt.Fprintf(&probe, "\t__typeof__(((%s *)0)->%s) %s;\n", spell, f.name, f.name)
		}
		fmt.Fprintf(&probe, "} __attribute__((packed));\n_Static_assert(sizeof(%s) == sizeof(struct deox_packed_%d) && _Alignof(%s) == 1", spell, i, spell)
		for _, f := range r.fields {
			fmt.Fprintf(&probe, "\n\t&& offsetof(%s, %s) == offsetof(struct deox_packed_%d, %s)", spell, f.name, i, f.name)
		}
		fmt.Fprintf(&probe, ", \"deox-packed-%d\");\n", i)
	}
	if len(probed) == 0 {
		return
	}
	failed := func() {
		for _, r := range probed {
			differs(r)
		}
	}
	dir, err := os.MkdirTemp("", "deox-bind-")
	if err != nil {
		failed()
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "layout.c")
	if err := os.WriteFile(path, []byte(probe.String()), 0o644); err != nil {
		failed()
		return
	}
	args := append(append([]string{}, b.opts.Flags...), "-x", "c", "-fsyntax-only", "-w", "-ferror-limit=0", path)
	cmd := exec.Command(clang, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	_ = cmd.Run()
	// Every struct fails one of its two asserts, natural or packed,
	// unless it is both (all bytes): no mark at all is another failure.
	marks := layoutMark.FindAllStringSubmatch(stderr.String(), -1)
	if len(marks) == 0 {
		failed()
		return
	}
	notNatural, notPacked := map[int]bool{}, map[int]bool{}
	for _, m := range marks {
		if i, err := strconv.Atoi(m[2]); err == nil && i < len(probed) {
			if m[1] == "layout" {
				notNatural[i] = true
			} else {
				notPacked[i] = true
			}
		}
	}
	for i, r := range probed {
		switch {
		case !notNatural[i]:
		case !notPacked[i]:
			r.asPacked = true
		default:
			differs(r)
		}
	}
}

var unionProbe = regexp.MustCompile(`"name":\s*"deox_(size|align)_(\d+)"[^{}]*?"type":\s*\{\s*"qualType":\s*"char\[(\d+)\]"`)

// unionLayouts asks clang for the size and alignment of every union,
// which is bound as that many bytes at that alignment: arrays of
// sizeof and _Alignof chars, whose types the AST dump spells. This
// reads an anonymous union too, which -fdump-record-layouts names by
// its place in the file.
func (b *binder) unionLayouts(clang string) {
	var probed []*record
	var probe strings.Builder
	fmt.Fprintf(&probe, "#include %q\n", b.header)
	for _, r := range sortedRecords(b.records) {
		if r.tag != "union" || !r.complete || r.why != "" {
			continue
		}
		fmt.Fprintf(&probe, "char deox_size_%d[sizeof(%s)];\nchar deox_align_%d[_Alignof(%s)];\n", len(probed), r.spell, len(probed), r.spell)
		probed = append(probed, r)
	}
	if len(probed) == 0 {
		return
	}
	dir, err := os.MkdirTemp("", "deox-bind-")
	if err != nil {
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "union.c")
	if err := os.WriteFile(path, []byte(probe.String()), 0o644); err != nil {
		return
	}
	args := append(append([]string{}, b.opts.Flags...), "-x", "c", "-fsyntax-only", "-w", "-Xclang", "-ast-dump=json", "-Xclang", "-ast-dump-filter=deox_", path)
	out, err := exec.Command(clang, args...).Output()
	if err != nil {
		return
	}
	size, align := map[int]int64{}, map[int]int64{}
	for _, m := range unionProbe.FindAllStringSubmatch(string(out), -1) {
		i, _ := strconv.Atoi(m[2])
		n, _ := strconv.ParseInt(m[3], 10, 64)
		if m[1] == "size" {
			size[i] = n
		} else {
			align[i] = n
		}
	}
	for i, r := range probed {
		if size[i] > 0 && align[i] > 0 {
			r.size, r.align, r.known = size[i], align[i], true
		}
	}
}
