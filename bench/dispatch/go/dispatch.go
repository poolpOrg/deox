package main

import (
	"fmt"
	"os"
	"sort"
	"strconv"
)

type Shape interface{ Area() float64 }
type Circle struct{ r float64 }
type Rect struct{ w, h float64 }
type Tri struct{ b, h float64 }

func (c Circle) Area() float64 { return 3.141592653589793 * c.r * c.r }
func (r Rect) Area() float64   { return r.w * r.h }
func (t Tri) Area() float64    { return 0.5 * t.b * t.h }

func main() {
	n := 1000000
	if len(os.Args) > 1 {
		n, _ = strconv.Atoi(os.Args[1])
	}
	var shapes []Shape
	for i := 0; i < n; i++ {
		k := float64(i % 100)
		var s Shape
		switch i % 3 {
		case 0:
			s = Circle{k}
		case 1:
			s = Rect{k, 2.0}
		default:
			s = Tri{k, 3.0}
		}
		shapes = append(shapes, s)
	}
	total := 0.0
	for r := 0; r < 10; r++ {
		for _, s := range shapes {
			total += s.Area()
		}
	}
	var xs []int64
	seed := int64(42)
	for i := 0; i < n; i++ {
		seed = (seed*1103515245 + 12345) % 2147483648
		xs = append(xs, seed)
	}
	sort.Slice(xs, func(a, b int) bool { return xs[a] < xs[b] })
	checksum := int64(0)
	for _, x := range xs {
		checksum = (checksum*31 + x) % 1000000007
	}
	fmt.Printf("%.1f %d %d %d\n", total, xs[0], xs[n-1], checksum)
}
