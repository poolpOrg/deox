package gpugen

import (
	"fmt"
	"strings"
)

// SPIR-V's opcodes and enumerants this generator writes (the SPIR-V
// specification, version 1.3).
const (
	opName                  = 5
	opExtension             = 10
	opExtInstImport         = 11
	opExtInst               = 12
	opTypeFloat             = 22
	opConvertFToU           = 109
	opConvertFToS           = 110
	opConvertSToF           = 111
	opConvertUToF           = 112
	opFConvert              = 115
	opFNegate               = 127
	opFAdd                  = 129
	opFSub                  = 131
	opFMul                  = 133
	opFDiv                  = 136
	opFOrdEqual             = 180
	opFUnordNotEqual        = 183
	opFOrdLessThan          = 184
	opFOrdGreaterThan       = 186
	opFOrdLessThanEqual     = 188
	opFOrdGreaterThanEqual  = 190
	opMemberName            = 6
	opMemoryModel           = 14
	opEntryPoint            = 15
	opExecutionMode         = 16
	opCapability            = 17
	opTypeVoid              = 19
	opTypeBool              = 20
	opTypeInt               = 21
	opTypeVector            = 23
	opTypeRuntimeArray      = 29
	opTypeStruct            = 30
	opTypePointer           = 32
	opTypeFunction          = 33
	opConstantTrue          = 41
	opConstantFalse         = 42
	opConstant              = 43
	opFunction              = 54
	opFunctionParameter     = 55
	opFunctionEnd           = 56
	opFunctionCall          = 57
	opVariable              = 59
	opLoad                  = 61
	opStore                 = 62
	opAccessChain           = 65
	opArrayLength           = 68
	opDecorate              = 71
	opMemberDecorate        = 72
	opCompositeExtract      = 81
	opUConvert              = 113
	opSConvert              = 114
	opBitcast               = 124
	opSNegate               = 126
	opIAdd                  = 128
	opISub                  = 130
	opIMul                  = 132
	opUDiv                  = 134
	opSDiv                  = 135
	opUMod                  = 137
	opTypeArray             = 28
	opControlBarrier        = 224
	opSRem                  = 138
	opIAddCarry             = 149
	opISubBorrow            = 150
	opUMulExtended          = 151
	opSMulExtended          = 152
	opLogicalEqual          = 164
	opLogicalNotEqual       = 165
	opLogicalOr             = 166
	opLogicalAnd            = 167
	opLogicalNot            = 168
	opSelect                = 169
	opIEqual                = 170
	opINotEqual             = 171
	opUGreaterThan          = 172
	opSGreaterThan          = 173
	opUGreaterThanEqual     = 174
	opSGreaterThanEqual     = 175
	opULessThan             = 176
	opSLessThan             = 177
	opULessThanEqual        = 178
	opSLessThanEqual        = 179
	opShiftRightLogical     = 194
	opShiftRightArithmetic  = 195
	opShiftLeftLogical      = 196
	opBitwiseOr             = 197
	opBitwiseXor            = 198
	opBitwiseAnd            = 199
	opNot                   = 200
	opAtomicCompareExchange = 230
	opLoopMerge             = 246
	opSelectionMerge        = 247
	opLabel                 = 248
	opBranch                = 249
	opBranchConditional     = 250
	opReturn                = 253
	opReturnValue           = 254

	capShader  = 1
	capInt64   = 11
	capFloat64 = 10
	// SPV_KHR_float_controls: a float of the width may be -0, an
	// infinity or a NaN, which a driver's fast math must keep.
	capSignedZeroInfNanPreserve = 4466

	glslExp  = 27
	glslLog  = 28
	glslSqrt = 31

	storageInput         = 1
	storageWorkgroup     = 4
	storagePrivate       = 6
	storageFunction      = 7
	storageStorageBuffer = 12

	decBlock         = 2
	decArrayStride   = 6
	decBuiltIn       = 11
	decNonWritable   = 24
	decNoContraction = 42
	decBinding       = 33
	decDescriptorSet = 34
	decOffset        = 35

	builtinGlobalInvocationID    = 28
	execGLCompute                = 5
	modeLocalSize                = 17
	modeSignedZeroInfNanPreserve = 4461
	scopeDevice                  = 1
	scopeWorkgroup               = 2
	// AcquireRelease | WorkgroupMemory: a barrier's writes to the
	// group's memory before it are seen after it.
	semanticsGroup = 0x8 | 0x100
)

// module is a SPIR-V module being written: its sections, each a list of
// instructions, joined in the order the specification gives.
type module struct {
	next   uint32
	caps   []uint32
	exts   []uint32 // OpExtension
	ext    []uint32 // OpExtInstImport
	entry  []uint32
	modes  []uint32
	names  []uint32
	decos  []uint32
	types  []uint32
	funcs  []uint32
	typeID map[string]uint32
	consts map[string]uint32
}

func newModule() *module {
	return &module{next: 1, typeID: map[string]uint32{}, consts: map[string]uint32{}}
}

func (m *module) id() uint32 {
	m.next++
	return m.next - 1
}

// inst appends one instruction, its word count and opcode first.
func inst(sec *[]uint32, op uint32, operands ...uint32) {
	*sec = append(*sec, uint32(len(operands)+1)<<16|op)
	*sec = append(*sec, operands...)
}

// str is a string as SPIR-V's literal: its bytes, NUL-terminated, in
// little-endian words.
func str(s string) []uint32 {
	b := append([]byte(s), 0)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	out := make([]uint32, len(b)/4)
	for i := range out {
		out[i] = uint32(b[4*i]) | uint32(b[4*i+1])<<8 | uint32(b[4*i+2])<<16 | uint32(b[4*i+3])<<24
	}
	return out
}

// typ is the id of a type, declared once by its key.
func (m *module) typ(key string, op uint32, operands ...uint32) uint32 {
	if id, ok := m.typeID[key]; ok {
		return id
	}
	id := m.id()
	inst(&m.types, op, append([]uint32{id}, operands...)...)
	m.typeID[key] = id
	return id
}

func (m *module) void() uint32  { return m.typ("void", opTypeVoid) }
func (m *module) boolT() uint32 { return m.typ("bool", opTypeBool) }

// intT is an integer type of 32 or 64 bits; SPIR-V's integers carry a
// signedness that only some instructions look at.
func (m *module) intT(bits int, signed bool) uint32 {
	s := uint32(0)
	if signed {
		s = 1
	}
	return m.typ(fmt.Sprintf("i%d.%d", bits, s), opTypeInt, uint32(bits), s)
}

func (m *module) ptr(storage uint32, elem uint32) uint32 {
	return m.typ(fmt.Sprintf("ptr.%d.%d", storage, elem), opTypePointer, storage, elem)
}

func (m *module) fnType(result uint32, params ...uint32) uint32 {
	key := fmt.Sprint("fn.", result, params)
	return m.typ(key, opTypeFunction, append([]uint32{result}, params...)...)
}

// constInt is a constant of an integer type, in one or two words.
func (m *module) constInt(t uint32, bits int, v uint64) uint32 {
	key := fmt.Sprintf("c.%d.%d", t, v)
	if id, ok := m.consts[key]; ok {
		return id
	}
	id := m.id()
	if bits == 64 {
		inst(&m.types, opConstant, t, id, uint32(v), uint32(v>>32))
	} else {
		inst(&m.types, opConstant, t, id, uint32(v))
	}
	m.consts[key] = id
	return id
}

// floatT is a float type of 32 or 64 bits.
func (m *module) floatT(bits int) uint32 {
	return m.typ(fmt.Sprintf("f%d", bits), opTypeFloat, uint32(bits))
}

// constBits is a constant of type t given by its bits, of one or two
// words.
func (m *module) constBits(t uint32, bits int, v uint64) uint32 {
	return m.constInt(t, bits, v)
}

// constNull is the zero of type t, any type.
func (m *module) constNull(t uint32) uint32 {
	key := fmt.Sprint("null.", t)
	if id, ok := m.consts[key]; ok {
		return id
	}
	id := m.id()
	inst(&m.types, 46, t, id) // OpConstantNull
	m.consts[key] = id
	return id
}

func (m *module) constBool(v bool) uint32 {
	key := fmt.Sprint("b.", v)
	if id, ok := m.consts[key]; ok {
		return id
	}
	id := m.id()
	op := uint32(opConstantFalse)
	if v {
		op = opConstantTrue
	}
	inst(&m.types, op, m.boolT(), id)
	m.consts[key] = id
	return id
}

func (m *module) name(id uint32, s string) {
	inst(&m.names, opName, append([]uint32{id}, str(s)...)...)
}

func (m *module) decorate(id uint32, d uint32, args ...uint32) {
	inst(&m.decos, opDecorate, append([]uint32{id, d}, args...)...)
}

func (m *module) memberDecorate(id, member, d uint32, args ...uint32) {
	inst(&m.decos, opMemberDecorate, append([]uint32{id, member, d}, args...)...)
}

// global declares a module-level variable: its id.
func (m *module) global(ptrT, storage uint32) uint32 {
	id := m.id()
	inst(&m.types, opVariable, ptrT, id, storage)
	return id
}

// words is the module: the header, then the sections in order.
func (m *module) words() []uint32 {
	out := []uint32{0x07230203, 0x00010300, 0, m.next, 0}
	inst(&out, opCapability, capShader)
	out = append(out, m.caps...)
	out = append(out, m.exts...)
	out = append(out, m.ext...)
	inst(&out, opMemoryModel, 0, 1) // Logical, GLSL450
	out = append(out, m.entry...)
	out = append(out, m.modes...)
	out = append(out, m.names...)
	out = append(out, m.decos...)
	out = append(out, m.types...)
	out = append(out, m.funcs...)
	return out
}

// Assembly is the module's words as a C initialiser, eight a line.
func Assembly(words []uint32) string {
	var sb strings.Builder
	for i, w := range words {
		if i%8 == 0 {
			sb.WriteString("\n\t")
		}
		fmt.Fprintf(&sb, "0x%08x,", w)
	}
	return sb.String()
}
