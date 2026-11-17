package main

import (
	"fmt"
	"os"
	"strconv"
)

func main() {
	n := 2000000
	if len(os.Args) > 1 {
		n, _ = strconv.Atoi(os.Args[1])
	}
	ints := map[int]int{}
	for i := 0; i < n; i++ {
		ints[i] = i * 2
	}
	sum := 0
	for i := 0; i < n; i++ {
		sum += ints[i]
	}
	misses := 0
	for i := n; i < 2*n; i++ {
		if _, ok := ints[i]; !ok {
			misses++
		}
	}
	fmt.Printf("ints: %d sum %d misses %d\n", len(ints), sum, misses)
	m := n / 8
	strs := map[string]int{}
	for i := 0; i < m; i++ {
		strs[fmt.Sprintf("key-%d", i)] = i
	}
	hits := 0
	for i := 0; i < m; i++ {
		hits += strs[fmt.Sprintf("key-%d", i)]
	}
	fmt.Printf("strings: %d hits %d\n", len(strs), hits)
}
