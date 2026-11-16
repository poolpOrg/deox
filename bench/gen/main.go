// Command gen writes a deterministic corpus of text files for the
// benchmarks: N files of roughly SIZE bytes each, made of pseudo-random
// words and whitespace.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
)

func main() {
	dir := flag.String("dir", "data", "output directory")
	n := flag.Int("n", 8, "number of files")
	size := flag.Int("size", 8<<20, "approximate bytes per file")
	flag.Parse()
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	rng := rand.New(rand.NewSource(42))
	const letters = "abcdefghijklmnopqrstuvwxyz"
	for i := 0; i < *n; i++ {
		name := filepath.Join(*dir, fmt.Sprintf("file%02d.txt", i))
		f, err := os.Create(name)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		w := bufio.NewWriterSize(f, 1<<20)
		written := 0
		col := 0
		for written < *size {
			wl := 1 + rng.Intn(12)
			for j := 0; j < wl; j++ {
				w.WriteByte(letters[rng.Intn(len(letters))])
			}
			written += wl
			col += wl
			if col > 70 {
				w.WriteByte('\n')
				col = 0
			} else {
				w.WriteByte(' ')
			}
			written++
		}
		w.WriteByte('\n')
		w.Flush()
		f.Close()
	}
}
