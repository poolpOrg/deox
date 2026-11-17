package main

import (
	"fmt"
	"os"
	"strconv"
)

type node struct{ l, r *node }

func make_(d int) *node {
	if d == 0 {
		return &node{}
	}
	return &node{make_(d - 1), make_(d - 1)}
}
func check(n *node) int {
	if n.l == nil {
		return 1
	}
	return 1 + check(n.l) + check(n.r)
}

func main() {
	n := 18
	if len(os.Args) > 1 {
		n, _ = strconv.Atoi(os.Args[1])
	}
	min := 4
	max := n
	if n <= min+2 {
		max = min + 2
	}
	s := make_(max + 1)
	fmt.Printf("stretch tree of depth %d\t check: %d\n", max+1, check(s))
	ll := make_(max)
	for d := min; d <= max; d += 2 {
		it := 1 << (max - d + min)
		sum := 0
		for i := 0; i < it; i++ {
			sum += check(make_(d))
		}
		fmt.Printf("%d\t trees of depth %d\t check: %d\n", it, d, sum)
	}
	fmt.Printf("long lived tree of depth %d\t check: %d\n", max, check(ll))
}
