package cgen

import (
	"fmt"

	"github.com/poolpOrg/deox/internal/types"
)

// The 16-bit floats across C's ABI (docs/f16.md, step 4). Inside the
// program an f16 or a bf16 is a struct of its two bytes, dx_f16 and
// dx_bf16; by value in a C signature it is a _Float16 or a __bf16
// (deox_core.h's dx_cf16 and dx_cbf16), which amd64 and arm64 pass in a
// vector register. Every C signature the C backend spells, of a C
// function, a C function pointer, a callback and an @export function,
// takes the C type, and the thunks that cross convert the bits at the
// crossing. The LLVM backend calls C through those thunks.

// cABIType is t as a C signature spells it by value.
func (g *Gen) cABIType(t types.Type) string {
	if b := halfBasic(t); b != nil {
		g.needHalfABI()
		return "dx_c" + b.Name
	}
	return g.cType(t)
}

// resultCABIType is the C type of sig's result in a C signature.
func (g *Gen) resultCABIType(sig *types.Signature) string {
	if sig.Result == nil {
		return "void"
	}
	return g.cABIType(sig.Result)
}

// toCABI is v, of type t, as C takes it.
func toCABI(t types.Type, v string) string {
	if b := halfBasic(t); b != nil {
		return fmt.Sprintf("dx_%s_to_c(%s)", b.Name, v)
	}
	return v
}

// fromCABI is v, of type t as C gives it, as the program holds it.
func fromCABI(t types.Type, v string) string {
	if b := halfBasic(t); b != nil {
		return fmt.Sprintf("dx_%s_of_c(%s)", b.Name, v)
	}
	return v
}

// needHalfABI makes a C compiler that cannot spell the C types say so,
// once per unit.
func (g *Gen) needHalfABI() {
	if g.halfABI {
		return
	}
	g.halfABI = true
	g.protos.WriteString("#if !DX_HALF_ABI\n#error \"a 16-bit float crosses into C by value, which this C compiler cannot spell: _Float16 and __bf16 need gcc 13 or clang on amd64 or arm64 (docs/f16.md)\"\n#endif\n")
}
