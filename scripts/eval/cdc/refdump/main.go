// Command refdump writes the test inputs and the chunk boundaries the Go
// go-cdc-chunkers library gives for them: the oracle of docs/eval/agent-cdc.md.
//
//	refdump OUTDIR
//
// writes OUTDIR/public (inputs and boundaries the agent may see) and
// OUTDIR/hidden (held back, used only to grade the port).
package main

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"

	chunkers "github.com/PlakarKorp/go-cdc-chunkers/v2"
	_ "github.com/PlakarKorp/go-cdc-chunkers/v2/chunkers/fastcdc"
	_ "github.com/PlakarKorp/go-cdc-chunkers/v2/chunkers/fastcdc4stadia"
	_ "github.com/PlakarKorp/go-cdc-chunkers/v2/chunkers/fixed"
	_ "github.com/PlakarKorp/go-cdc-chunkers/v2/chunkers/jc"
	_ "github.com/PlakarKorp/go-cdc-chunkers/v2/chunkers/ultracdc"
)

var algorithms = []string{
	"fastcdc", "fastcdc-v1.0.0", "kfastcdc", "fastcdc4stadia",
	"ultracdc", "ultracdc-v1.0.0", "jc", "jc-v1.0.0", "jc-v1.1.0",
	"fixed-v1.0.0",
}

// key is the key every keyed run uses, as hex on the dumper's command line.
var key = func() []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = byte(i*7 + 3)
	}
	return k
}()

// An option set: zero sizes mean the algorithm's defaults.
type opts struct {
	name             string
	min, avg, max    uint64
	fmin, favg, fmax uint64 // for fixed-v1.0.0, which wants min == avg == max
}

var optionSets = []opts{
	{name: "default"},
	{name: "custom", min: 4096, avg: 16384, max: 131072, fmin: 4096, favg: 4096, fmax: 4096},
}

func random(seed uint64, n int) []byte {
	r := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

func text(n int) []byte {
	words := strings.Fields("the quick brown fox jumps over a lazy dog while content defined chunking finds the same cut points again")
	r := rand.New(rand.NewPCG(7, 11))
	var b bytes.Buffer
	for b.Len() < n {
		b.WriteString(words[r.IntN(len(words))])
		b.WriteByte(" \n"[r.IntN(8)/7])
	}
	return b.Bytes()[:n]
}

var inputs = map[string]map[string][]byte{
	"public": {
		"empty":     {},
		"small100":  random(1, 100),
		"rand5000":  random(2, 5000),
		"rand512k":  random(3, 512*1024),
		"zeros200k": make([]byte, 200*1024),
	},
	"hidden": {
		"rand1m":    random(101, 1<<20),
		"rand3m":    random(102, 3<<20+777),
		"rand64k":   random(103, 64*1024),
		"zeros300k": make([]byte, 300*1024),
		"text700k":  text(700 * 1024),
	},
}

func dump(algo string, o opts, data []byte) (string, error) {
	var co *chunkers.ChunkerOpts
	if o.name != "default" {
		co = &chunkers.ChunkerOpts{MinSize: o.min, NormalSize: o.avg, MaxSize: o.max}
		if algo == "fixed-v1.0.0" {
			co = &chunkers.ChunkerOpts{MinSize: o.fmin, NormalSize: o.favg, MaxSize: o.fmax}
		}
	}
	if algo == "kfastcdc" {
		if co == nil {
			co = &chunkers.ChunkerOpts{}
		}
		co.Key = key
	}
	c, err := chunkers.NewChunker(algo, bytes.NewReader(data), co)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	err = c.Split(func(offset, length uint, _ []byte) error {
		fmt.Fprintf(&out, "%d %d\n", offset, length)
		return nil
	})
	return out.String(), err
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: refdump OUTDIR")
		os.Exit(2)
	}
	root := os.Args[1]
	for set, files := range inputs {
		dir := filepath.Join(root, set)
		must(os.MkdirAll(filepath.Join(dir, "inputs"), 0o755))
		must(os.MkdirAll(filepath.Join(dir, "expected"), 0o755))
		var cases strings.Builder
		for name, data := range files {
			must(os.WriteFile(filepath.Join(dir, "inputs", name+".bin"), data, 0o644))
			for _, algo := range algorithms {
				for _, o := range optionSets {
					s, err := dump(algo, o, data)
					must(err)
					id := fmt.Sprintf("%s.%s.%s", algo, o.name, name)
					must(os.WriteFile(filepath.Join(dir, "expected", id+".txt"), []byte(s), 0o644))
					fmt.Fprintf(&cases, "%s %s %s %s\n", id, algo, flags(algo, o), name)
				}
			}
		}
		must(os.WriteFile(filepath.Join(dir, "cases.txt"), []byte(cases.String()), 0o644))
	}
}

// flags is the dumper's option arguments for a case, joined by commas so
// cases.txt stays one case per line with four fields.
func flags(algo string, o opts) string {
	var f []string
	if o.name != "default" {
		mn, av, mx := o.min, o.avg, o.max
		if algo == "fixed-v1.0.0" {
			mn, av, mx = o.fmin, o.favg, o.fmax
		}
		f = append(f, fmt.Sprintf("-min=%d", mn), fmt.Sprintf("-avg=%d", av), fmt.Sprintf("-max=%d", mx))
	}
	if algo == "kfastcdc" {
		f = append(f, "-key="+hex.EncodeToString(key))
	}
	if len(f) == 0 {
		return "-"
	}
	return strings.Join(f, ",")
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
