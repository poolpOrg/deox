package cgen

import (
	"bytes"
	"encoding/binary"
	"math"
)

// llamaMerges are the tiny model's BPE merges, in GPT-2's encoding of
// bytes as runes (Ġ is a space), lowest rank first.
var llamaMerges = []string{
	"Ġ t", "h e", "Ġt he", "i n", "e r", "Ġ a", "o n", "r e", "a t", "Ġ s",
	"e n", "Ġ w", "o r", "Ġ o", "a n", "i s", "Ġ b", "Ġ c", "e d", "i t",
	"Ġ f", "Ġ m", "o u", "Ġ i", "Ġ p", "l l", "a r", "Ġ d", "Ġ h", "Ġa n",
	"Ġan d", "Ġo n", "in g", "Ġ l", "o w", "Ġ u", "Ġ n",
}

// gpt2Rune is the rune GPT-2's byte-level BPE writes byte b as.
func gpt2Rune(b int) rune {
	printable := func(c int) bool { return (c >= 33 && c <= 126) || (c >= 161 && c <= 172) || (c >= 174 && c <= 255) }
	if printable(b) {
		return rune(b)
	}
	n := 0
	for c := 0; c < b; c++ {
		if !printable(c) {
			n++
		}
	}
	return rune(256 + n)
}

// f16Bits rounds f to the nearest f16, ties to even.
func f16Bits(f float32) uint16 {
	b := math.Float32bits(f)
	sign := uint16(b>>16) & 0x8000
	exp := int(b>>23) & 0xff
	man := b & 0x7fffff
	if exp == 0xff {
		if man != 0 {
			return sign | 0x7e00
		}
		return sign | 0x7c00
	}
	e := exp - 127 + 15
	if e >= 0x1f {
		return sign | 0x7c00
	}
	if e <= 0 {
		if e < -10 {
			return sign
		}
		man |= 0x800000
		shift := uint(14 - e)
		h := man >> shift
		rem := man & (1<<shift - 1)
		half := uint32(1) << (shift - 1)
		if rem > half || (rem == half && h&1 == 1) {
			h++
		}
		return sign | uint16(h)
	}
	h := uint32(e)<<10 | man>>13
	rem := man & 0x1fff
	if rem > 0x1000 || (rem == 0x1000 && h&1 == 1) {
		h++
	}
	return sign | uint16(h)
}

type ggufWriter struct {
	b   bytes.Buffer
	nkv int
}

func (w *ggufWriter) u32(v uint32) { binary.Write(&w.b, binary.LittleEndian, v) }
func (w *ggufWriter) u64(v uint64) { binary.Write(&w.b, binary.LittleEndian, v) }
func (w *ggufWriter) str(s string) { w.u64(uint64(len(s))); w.b.WriteString(s) }

func (w *ggufWriter) kvU32(k string, v uint32) { w.str(k); w.u32(4); w.u32(v); w.nkv++ }
func (w *ggufWriter) kvF32(k string, v float32) {
	w.str(k)
	w.u32(6)
	w.u32(math.Float32bits(v))
	w.nkv++
}
func (w *ggufWriter) kvBool(k string, v bool) {
	w.str(k)
	w.u32(7)
	if v {
		w.b.WriteByte(1)
	} else {
		w.b.WriteByte(0)
	}
	w.nkv++
}
func (w *ggufWriter) kvStr(k, v string) { w.str(k); w.u32(8); w.str(v); w.nkv++ }
func (w *ggufWriter) kvStrs(k string, vs []string) {
	w.str(k)
	w.u32(9)
	w.u32(8)
	w.u64(uint64(len(vs)))
	for _, v := range vs {
		w.str(v)
	}
	w.nkv++
}
func (w *ggufWriter) kvI32s(k string, vs []int32) {
	w.str(k)
	w.u32(9)
	w.u32(5)
	w.u64(uint64(len(vs)))
	for _, v := range vs {
		w.u32(uint32(v))
	}
	w.nkv++
}

type ggufTensor struct {
	name string
	dims []int // ne, fastest first
	kind uint32
	data []byte
}

// llamaGGUF is a Llama model of two layers, an embedding of 64, four
// heads over two key heads and a vocabulary of byte-level BPE, its
// weights drawn from a fixed seed: matrices in F32, or in Q8_0 when q8
// is set, the embeddings in F16 or Q8_0, the norms in F32.
func llamaGGUF(q8 bool) []byte {
	const embd, ff, layers, heads, kvHeads, ctx = 64, 128, 2, 4, 2, 64
	tokens := []string{}
	index := map[string]int{}
	for b := 0; b < 256; b++ {
		s := string(gpt2Rune(b))
		index[s] = len(tokens)
		tokens = append(tokens, s)
	}
	for _, m := range llamaMerges {
		var a, b string
		for i := 0; i < len(m); i++ {
			if m[i] == ' ' {
				a, b = m[:i], m[i+1:]
			}
		}
		if _, ok := index[a]; !ok {
			panic("merge of a missing token: " + m)
		}
		if _, ok := index[b]; !ok {
			panic("merge of a missing token: " + m)
		}
		if _, ok := index[a+b]; !ok {
			index[a+b] = len(tokens)
			tokens = append(tokens, a+b)
		}
	}
	bos, eos := len(tokens), len(tokens)+1
	tokens = append(tokens, "<|bos|>", "<|eos|>")
	types := make([]int32, len(tokens))
	for i := range types {
		types[i] = 1
	}
	types[bos], types[eos] = 3, 3
	vocab := len(tokens)

	seed := uint64(0x5eed)
	next := func() float64 {
		seed = seed*6364136223846793005 + 1442695040888963407
		return float64(seed>>11)/float64(1<<53)*2 - 1
	}
	f32s := func(n int, scale, base float64) []float32 {
		xs := make([]float32, n)
		for i := range xs {
			xs[i] = float32(base + scale*next())
		}
		return xs
	}
	le := binary.LittleEndian
	f32Data := func(xs []float32) []byte {
		out := make([]byte, 4*len(xs))
		for i, x := range xs {
			le.PutUint32(out[4*i:], math.Float32bits(x))
		}
		return out
	}
	f16Data := func(xs []float32) []byte {
		out := make([]byte, 2*len(xs))
		for i, x := range xs {
			le.PutUint16(out[2*i:], f16Bits(x))
		}
		return out
	}
	q8Data := func(xs []float32) []byte {
		var out []byte
		for b := 0; b < len(xs); b += 32 {
			var amax float32
			for _, x := range xs[b : b+32] {
				if a := float32(math.Abs(float64(x))); a > amax {
					amax = a
				}
			}
			d := amax / 127
			var id float32
			if d != 0 {
				id = 1 / d
			}
			out = le.AppendUint16(out, f16Bits(d))
			for _, x := range xs[b : b+32] {
				out = append(out, byte(int8(math.Round(float64(x*id)))))
			}
		}
		return out
	}
	var ts []ggufTensor
	matrix := func(name string, cols, rows int, scale float64, embed bool) {
		xs := f32s(cols*rows, scale, 0)
		switch {
		case q8:
			ts = append(ts, ggufTensor{name, []int{cols, rows}, 8, q8Data(xs)})
		case embed:
			ts = append(ts, ggufTensor{name, []int{cols, rows}, 1, f16Data(xs)})
		default:
			ts = append(ts, ggufTensor{name, []int{cols, rows}, 0, f32Data(xs)})
		}
	}
	norm := func(name string) {
		ts = append(ts, ggufTensor{name, []int{embd}, 0, f32Data(f32s(embd, 0.2, 1))})
	}
	dim := embd / heads
	matrix("token_embd.weight", embd, vocab, 1, true)
	for l := 0; l < layers; l++ {
		p := "blk." + string(rune('0'+l)) + "."
		w := math.Sqrt(3.0 / embd)
		norm(p + "attn_norm.weight")
		matrix(p+"attn_q.weight", embd, embd, w, false)
		matrix(p+"attn_k.weight", embd, kvHeads*dim, w, false)
		matrix(p+"attn_v.weight", embd, kvHeads*dim, w, false)
		matrix(p+"attn_output.weight", embd, embd, w, false)
		norm(p + "ffn_norm.weight")
		matrix(p+"ffn_gate.weight", embd, ff, w, false)
		matrix(p+"ffn_up.weight", embd, ff, w, false)
		matrix(p+"ffn_down.weight", ff, embd, math.Sqrt(3.0/ff), false)
	}
	norm("output_norm.weight")
	matrix("output.weight", embd, vocab, 2*math.Sqrt(3.0/embd), false)

	var kv ggufWriter
	kv.kvStr("general.architecture", "llama")
	kv.kvStr("general.name", "deox-tiny")
	fileType := uint32(1)
	if q8 {
		fileType = 7
	}
	kv.kvU32("general.file_type", fileType)
	kv.kvU32("llama.context_length", ctx)
	kv.kvU32("llama.embedding_length", embd)
	kv.kvU32("llama.block_count", layers)
	kv.kvU32("llama.feed_forward_length", ff)
	kv.kvU32("llama.rope.dimension_count", uint32(dim))
	kv.kvU32("llama.attention.head_count", heads)
	kv.kvU32("llama.attention.head_count_kv", kvHeads)
	kv.kvF32("llama.attention.layer_norm_rms_epsilon", 1e-5)
	kv.kvF32("llama.rope.freq_base", 10000)
	kv.kvU32("llama.vocab_size", uint32(vocab))
	kv.kvStr("tokenizer.ggml.model", "gpt2")
	kv.kvStr("tokenizer.ggml.pre", "gpt-2")
	kv.kvStrs("tokenizer.ggml.tokens", tokens)
	kv.kvI32s("tokenizer.ggml.token_type", types)
	kv.kvStrs("tokenizer.ggml.merges", llamaMerges)
	kv.kvU32("tokenizer.ggml.bos_token_id", uint32(bos))
	kv.kvU32("tokenizer.ggml.eos_token_id", uint32(eos))
	kv.kvBool("tokenizer.ggml.add_bos_token", true)
	kv.kvBool("tokenizer.ggml.add_eos_token", false)

	var out ggufWriter
	out.b.WriteString("GGUF")
	out.u32(3)
	out.u64(uint64(len(ts)))
	out.u64(uint64(kv.nkv))
	out.b.Write(kv.b.Bytes())
	offset := 0
	align := func(n int) int { return (n + 31) / 32 * 32 }
	for _, t := range ts {
		out.str(t.name)
		out.u32(uint32(len(t.dims)))
		for _, d := range t.dims {
			out.u64(uint64(d))
		}
		out.u32(t.kind)
		out.u64(uint64(offset))
		offset = align(offset + len(t.data))
	}
	for out.b.Len()%32 != 0 {
		out.b.WriteByte(0)
	}
	for _, t := range ts {
		out.b.Write(t.data)
		for out.b.Len()%32 != 0 {
			out.b.WriteByte(0)
		}
	}
	return out.b.Bytes()
}

// probe, do not merge: a test-helper-only change in internal/cgen (#1882).
