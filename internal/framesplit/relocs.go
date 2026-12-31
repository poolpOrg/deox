package framesplit

import (
	"bytes"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"fmt"
	"os"
	"strings"
)

// CopiesCalled returns the name of an inline copy (InlineSuffix) that an
// instruction of the object obj still refers to, or "": a call of it that
// was not inlined. It reads the object's relocations itself (ELF, Mach-O,
// COFF), with no tool beyond the Go library. The driver's whole-bitcode
// path needs it: a C unit's copies that the IR module calls are
// definitions of their own, as clang drops an inline-only one the unit
// does not use before the IR module is linked to it (SplitCLinked).
func CopiesCalled(obj string) (string, error) {
	data, err := os.ReadFile(obj)
	if err != nil {
		return "", err
	}
	switch {
	case bytes.HasPrefix(data, []byte("\x7fELF")):
		return elfCopiesCalled(data)
	case bytes.HasPrefix(data, []byte{0xcf, 0xfa, 0xed, 0xfe}) || bytes.HasPrefix(data, []byte{0xce, 0xfa, 0xed, 0xfe}):
		return machoCopiesCalled(data)
	default:
		if f, err := pe.NewFile(bytes.NewReader(data)); err == nil {
			defer f.Close()
			return peCopiesCalled(f)
		}
		return "", fmt.Errorf("%s: not an object this check reads (ELF, Mach-O, COFF)", obj)
	}
}

func elfCopiesCalled(data []byte) (string, error) {
	f, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	defer f.Close()
	syms, err := f.Symbols()
	if err != nil {
		return "", err
	}
	for _, s := range f.Sections {
		if s.Type != elf.SHT_RELA && s.Type != elf.SHT_REL {
			continue
		}
		rel, err := s.Data()
		if err != nil {
			return "", err
		}
		var size int // Elf32_Rel 8, Elf32_Rela 12, Elf64_Rel 16, Elf64_Rela 24
		switch {
		case f.Class == elf.ELFCLASS64 && s.Type == elf.SHT_RELA:
			size = 24
		case f.Class == elf.ELFCLASS64:
			size = 16
		case s.Type == elf.SHT_RELA:
			size = 12
		default:
			size = 8
		}
		for at := 0; at+size <= len(rel); at += size {
			var sym uint64
			if f.Class == elf.ELFCLASS64 {
				sym = uint64(elf.R_SYM64(f.ByteOrder.Uint64(rel[at+8:])))
			} else {
				sym = uint64(elf.R_SYM32(f.ByteOrder.Uint32(rel[at+4:])))
			}
			// Symbols() leaves out the null symbol 0.
			if sym > 0 && int(sym) <= len(syms) && strings.HasSuffix(syms[sym-1].Name, InlineSuffix) {
				return syms[sym-1].Name, nil
			}
		}
	}
	return "", nil
}

func machoCopiesCalled(data []byte) (string, error) {
	f, err := macho.NewFile(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	defer f.Close()
	if f.Symtab == nil {
		return "", nil
	}
	for _, s := range f.Sections {
		for _, r := range s.Relocs {
			if r.Extern && int(r.Value) < len(f.Symtab.Syms) && strings.HasSuffix(strings.TrimPrefix(f.Symtab.Syms[r.Value].Name, "_"), InlineSuffix) {
				return strings.TrimPrefix(f.Symtab.Syms[r.Value].Name, "_"), nil
			}
		}
	}
	return "", nil
}

func peCopiesCalled(f *pe.File) (string, error) {
	for _, s := range f.Sections {
		for _, r := range s.Relocs {
			if int(r.SymbolTableIndex) < len(f.COFFSymbols) {
				name, err := f.COFFSymbols[r.SymbolTableIndex].FullName(f.StringTable)
				if err == nil && strings.HasSuffix(name, InlineSuffix) {
					return name, nil
				}
			}
		}
	}
	return "", nil
}
