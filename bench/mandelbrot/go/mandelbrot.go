package main

import (
	"fmt"
	"os"
	"strconv"
)

func main() {
	size := 2000
	if len(os.Args) > 1 {
		size, _ = strconv.Atoi(os.Args[1])
	}
	w, h := size, size
	total := 0
	for y := 0; y < h; y++ {
		ci := 2.0*float64(y)/float64(h) - 1.0
		for x := 0; x < w; x++ {
			cr := 2.0*float64(x)/float64(w) - 1.5
			zr, zi := 0.0, 0.0
			i := 0
			for i < 50 && zr*zr+zi*zi <= 4.0 {
				t := zr*zr - zi*zi + cr
				zi = 2.0*zr*zi + ci
				zr = t
				i++
			}
			total += i
		}
	}
	fmt.Printf("%dx%d iterations: %d\n", w, h, total)
}
