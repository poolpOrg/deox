// Concurrent word counter: one goroutine per file, count whitespace-separated
// fields, print per-file counts and a total. Mirrors examples/wordcount.dx
// line for line, including the allocating strings.Fields.
package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

var errEmpty = errors.New("empty")

func countWords(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	text := string(data)
	if len(text) == 0 {
		return 0, errEmpty
	}
	n := 0
	for range strings.Fields(text) {
		n++
	}
	return n, nil
}

type result struct {
	path string
	n    int
	err  error
}

func main() {
	paths := os.Args[1:]
	results := make(chan result, len(paths))
	for _, p := range paths {
		go func(p string) {
			n, err := countWords(p)
			results <- result{p, n, err}
		}(p)
	}
	total := 0
	for range paths {
		r := <-results
		if r.err != nil {
			fmt.Printf("%s: %v\n", r.path, r.err)
			continue
		}
		total += r.n
		fmt.Printf("%s: %d\n", r.path, r.n)
	}
	fmt.Printf("total: %d\n", total)
}
