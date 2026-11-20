package main

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// sipHash is SipHash-c-d of msg under the key (k0, k1), written from
// the paper: c rounds for each 8-byte word of the message, a last word
// of the remaining bytes with the length in its top byte, then d
// rounds of finalisation.
func sipHash(c, d int, k0, k1 uint64, msg []byte) uint64 {
	v0 := k0 ^ 0x736f6d6570736575
	v1 := k1 ^ 0x646f72616e646f6d
	v2 := k0 ^ 0x6c7967656e657261
	v3 := k1 ^ 0x7465646279746573
	round := func() {
		v0 += v1
		v1 = bits.RotateLeft64(v1, 13)
		v1 ^= v0
		v0 = bits.RotateLeft64(v0, 32)
		v2 += v3
		v3 = bits.RotateLeft64(v3, 16)
		v3 ^= v2
		v0 += v3
		v3 = bits.RotateLeft64(v3, 21)
		v3 ^= v0
		v2 += v1
		v1 = bits.RotateLeft64(v1, 17)
		v1 ^= v2
		v2 = bits.RotateLeft64(v2, 32)
	}
	n := len(msg)
	for ; len(msg) >= 8; msg = msg[8:] {
		m := binary.LittleEndian.Uint64(msg)
		v3 ^= m
		for i := 0; i < c; i++ {
			round()
		}
		v0 ^= m
	}
	var last [8]byte
	copy(last[:], msg)
	b := binary.LittleEndian.Uint64(last[:]) | uint64(n)<<56
	v3 ^= b
	for i := 0; i < c; i++ {
		round()
	}
	v0 ^= b
	v2 ^= 0xff
	for i := 0; i < d; i++ {
		round()
	}
	return v0 ^ v1 ^ v2 ^ v3
}

// TestSipHashReference holds the reference above to the test vectors
// of the SipHash paper's implementation (SipHash-2-4, key 00..0f,
// messages 00, 00 01, ...), so that what the runtime is compared with
// is SipHash and not a second copy of the runtime's code.
func TestSipHashReference(t *testing.T) {
	k0 := uint64(0x0706050403020100)
	k1 := uint64(0x0f0e0d0c0b0a0908)
	for n, want := range map[int]uint64{
		0:  0x726fdb47dd0e0e31,
		1:  0x74f839c593dc67fd,
		7:  0xab0200f58b01d137,
		8:  0x93f5f5799a932462,
		15: 0xa129ca6149be45e5,
	} {
		msg := make([]byte, n)
		for i := range msg {
			msg[i] = byte(i)
		}
		if got := sipHash(2, 4, k0, k1, msg); got != want {
			t.Errorf("SipHash-2-4 of %d bytes: %016x, want %016x", n, got, want)
		}
	}
}

// hashKeys are the runtime's six key words for a seed: splitmix64.
func hashKeys(seed uint64) (k [6]uint64) {
	for i := range k {
		seed += 0x9e3779b97f4a7c15
		z := seed
		z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
		z = (z ^ (z >> 27)) * 0x94d049bb133111eb
		k[i] = z ^ (z >> 31)
	}
	return k
}

// wordHash is the hash of a key that is one word: two folded
// multiplications, as aj_hash_u64 does them.
func wordHash(k [6]uint64, x uint64) uint64 {
	hi, lo := bits.Mul64(x^k[4], k[2]|1)
	hi, lo = bits.Mul64(hi^lo^k[5], k[3]|1)
	return hi ^ lo
}

// words is a key as the sequence of words the runtime hashes it as.
type words []byte

func (w *words) word(x uint64) { *w = binary.LittleEndian.AppendUint64(*w, x) }
func (w *words) str(s string) {
	w.word(uint64(len(s)))
	*w = append(*w, s...)
	for len(*w)%8 != 0 {
		*w = append(*w, 0)
	}
}

// TestHashValues runs testdata/hashes.aj under two seeds and checks
// every hash it prints against the algorithms the runtime documents:
// two folded multiplications for a key of one word, SipHash-1-3 of the bytes
// for a string, SipHash-1-3 of the key's words for anything else. Then
// that the order of a map differs between the seeds and is the same
// for one seed.
func TestHashValues(t *testing.T) {
	bin := buildFile(t, sharedCache(t), "hashes.aj", nil)
	run := func(seed uint64) []string {
		t.Helper()
		cmd := exec.Command(bin)
		cmd.Env = append(os.Environ(), "ALJUNA_HASH_SEED="+strconv.FormatUint(seed, 10))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("seed %d: %v\n%s", seed, err, out)
		}
		return strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	}
	orders := map[uint64]string{}
	for _, seed := range []uint64{1, 0xfeedfacecafe} {
		k := hashKeys(seed)
		var want []string
		add := func(h uint64) { want = append(want, fmt.Sprintf("%016x", h)) }
		sip := func(w words) uint64 { return sipHash(1, 3, k[0], k[1], w) }
		neg1 := ^uint64(0)
		for _, n := range []uint64{0, 1, 2, neg1, 42, 1 << 20, 1 << 40, 9223372036854775807} {
			add(wordHash(k, n))
		}
		add(wordHash(k, 200))
		add(wordHash(k, 1))
		add(wordHash(k, 443))
		text := "the quick brown fox jumps"
		for n := 0; n <= len(text); n++ {
			add(sipHash(1, 3, k[0], k[1], []byte(text[:n])))
		}
		var w words
		w.word(7)
		w.str("seven")
		add(sip(w))
		w = nil
		w.str("example.com")
		w.word(443)
		add(sip(w))
		w = nil // Key.Id(9): the tag, then the payload
		w.word(0)
		w.word(9)
		add(sip(w))
		w = nil
		w.word(1)
		w.str("nine")
		add(sip(w))
		w = nil
		w.word(2)
		add(sip(w))
		w = nil // a u128 is its two halves
		w.word(0)
		w.word(1 << 36)
		add(sip(w))

		got := run(seed)
		if len(got) != len(want)+1 {
			t.Fatalf("seed %d: %d lines, want %d", seed, len(got), len(want)+1)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("seed %d, hash %d: %s, want %s", seed, i, got[i], want[i])
			}
		}
		orders[seed] = got[len(got)-1]
		if again := run(seed); again[len(again)-1] != orders[seed] {
			t.Errorf("seed %d: two runs walk the map in different orders", seed)
		}
	}
	if orders[1] == orders[0xfeedfacecafe] {
		t.Errorf("two seeds walk the map in the same order: %s", orders[1])
	}
	// Without a seed the key is the system's: forty keys do not come
	// out in one order five times running.
	var unseeded []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "ALJUNA_HASH_SEED=") {
			unseeded = append(unseeded, kv)
		}
	}
	seen := map[string]bool{}
	for i := 0; i < 5; i++ {
		cmd := exec.Command(bin)
		cmd.Env = unseeded
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
		seen[lines[len(lines)-1]] = true
	}
	if len(seen) < 2 {
		t.Errorf("five runs without ALJUNA_HASH_SEED walked the map in one order")
	}
}

// fnvLowZero writes n JSON keys whose FNV-1a hashes, from the given
// offset basis, end in sixteen zero bits: what the Map's hash was, with
// the basis the generator wrote (a digit short) and the real one. The
// low bits of an FNV hash depend on the low bits of its state alone, so
// a table of three-letter endings, each with the state it turns into
// zero, completes any beginning.
func fnvLowZero(n int, basis uint64) string {
	const prime = 1099511628211
	const mask = 0xffff
	inv := uint64(1) // the inverse of the prime modulo 2^64, by Newton's steps
	for i := 0; i < 6; i++ {
		inv *= 2 - prime*inv
	}
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_"
	ending := map[uint64]string{}
	for _, a := range letters {
		for _, b := range letters {
			for _, c := range letters {
				// Backwards from a hash of zero: before each letter the
				// state was (after / prime) xor the letter.
				x := uint64(c)
				x = ((x * inv) & mask) ^ uint64(b)
				x = ((x * inv) & mask) ^ uint64(a)
				ending[x&mask] = string([]rune{a, b, c})
			}
		}
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, found := 0, 0; found < n; i++ {
		key := "k" + strconv.Itoa(i)
		h := basis
		for j := 0; j < len(key); j++ {
			h = (h ^ uint64(key[j])) * prime
		}
		end, ok := ending[h&mask]
		if !ok {
			continue
		}
		if found > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%q:0", key+end)
		found++
	}
	b.WriteByte('}')
	return b.String()
}

// TestHashFlood: keys chosen to collide under the hash the Map used to
// have, and integers in the progressions that defeat a hash that keeps
// their structure, cost what any other keys cost. Before the hash was
// keyed, json.parse took 3.2 s on the first file and 9 ms on 20 000
// keys that did not collide.
func TestHashFlood(t *testing.T) {
	slow(t, "times maps of hostile keys")
	bin := buildFile(t, sharedCache(t), "flood.aj", nil)
	dir := t.TempDir()
	files := map[string]string{
		"hostile.json":  fnvLowZero(20000, 1469598103934665603),
		"hostile2.json": fnvLowZero(20000, 14695981039346656037),
	}
	var plain strings.Builder
	plain.WriteByte('{')
	for i := 0; i < 20000; i++ {
		if i > 0 {
			plain.WriteByte(',')
		}
		fmt.Fprintf(&plain, "\"k%d\":0", i)
	}
	plain.WriteByte('}')
	files["plain.json"] = plain.String()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func() (problems []string) {
		start := time.Now()
		cmd := exec.Command(bin)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		// The program prints, for each workload, its name and how many
		// times the cost of the plain one it took, as a whole number.
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			name, ratio, ok := strings.Cut(line, ": ")
			n, err := strconv.Atoi(ratio)
			if !ok || err != nil {
				t.Fatalf("unexpected line %q in:\n%s", line, out)
			}
			// A flood is hundreds of times the cost; noise is a few.
			if n > 25 {
				problems = append(problems, fmt.Sprintf("%s costs %d times what keys that do not collide cost", name, n))
			}
		}
		if d := time.Since(start); d > 30*time.Second {
			problems = append(problems, fmt.Sprintf("the whole run took %s", d))
		}
		return problems
	}
	// The costs are read off the clock, and a workload of a few
	// milliseconds that loses its processor to another program for a
	// moment has cost anything: this has failed on a shared runner. A
	// flood is not a moment's bad luck: it costs hundreds of times in
	// every run. So a run that is over the line is taken again, twice
	// at most, and the test fails when all three are.
	var problems []string
	for attempt := 1; attempt <= 3; attempt++ {
		if problems = run(); len(problems) == 0 {
			return
		}
		t.Logf("run %d: %s", attempt, strings.Join(problems, "; "))
	}
	for _, p := range problems {
		t.Error(p)
	}
}
