package main

import (
	"fmt"
	"time"
)

func pinger(a, b chan int, n int) {
	for i := 0; i < n; i++ {
		a <- i
		if _, ok := <-b; !ok {
			break
		}
	}
}

func main() {
	n := 200000
	a := make(chan int)
	b := make(chan int)
	start := time.Now()
	go pinger(a, b, n)
	for i := 0; i < n; i++ {
		<-a
		b <- i
	}
	fmt.Printf("pingpong %d round trips: %d ms\n", n, time.Since(start).Milliseconds())

	m := 100000
	out := make(chan int, 1024)
	start = time.Now()
	for i := 0; i < m; i++ {
		go func() { out <- 1 }()
	}
	sum := 0
	for i := 0; i < m; i++ {
		sum += <-out
	}
	fmt.Printf("spawn storm %d tasks: %d ms (sum %d)\n", m, time.Since(start).Milliseconds(), sum)
}
