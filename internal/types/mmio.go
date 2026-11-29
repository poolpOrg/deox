package types

import "github.com/poolpOrg/deox/internal/token"

// Register blocks (docs/layout.md): @mmio struct T is the register map
// of a device, never a value, reached only through volatile.Regs[T].
// Each register is read and written whole, by one volatile access of
// its width, at its offset from the address volatile.at was given.

// MmioReg is one register, or an array of them, of an @mmio struct.
type MmioReg struct {
	Name string
	// Type is what a read gives and a write takes: an unsigned
	// integer or a @bits struct; for an array, its element.
	Type   Type
	Offset int64
	Width  int64 // in bytes: 1, 2, 4 or 8
	Len    int64 // the number of registers of an array, 0 for one
	Mode   string
	At     token.Pos // where the mode is written, for messages
}

// MmioLayout is the register map of an @mmio struct.
type MmioLayout struct {
	Regs []*MmioReg // the named ones, in declaration order
	Size int64
}

// Reg returns the named register, or nil.
func (m *MmioLayout) Reg(name string) *MmioReg {
	for _, r := range m.Regs {
		if r.Name == name {
			return r
		}
	}
	return nil
}

// MmioOf returns the register map of an @mmio struct, or nil for any
// other type.
func MmioOf(t Type) *MmioLayout {
	n, ok := t.(*Named)
	if !ok {
		return nil
	}
	return n.Origin().Mmio
}

// RegsOf returns the @mmio struct a volatile.Regs[T] reaches, or nil
// for any other type.
func RegsOf(t Type) *Named {
	n, ok := t.(*Named)
	if !ok || len(n.Args) != 1 || n.Obj.Name() != "Regs" || n.Obj.Pkg == nil || n.Obj.Pkg.Path != "volatile" {
		return nil
	}
	if m, ok := n.Args[0].(*Named); ok && m.Origin().Mmio != nil {
		return m
	}
	return nil
}
