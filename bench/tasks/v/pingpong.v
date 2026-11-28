// V's spawn starts an OS thread; channels are V's own.
import time

fn pinger(a chan int, b chan int, n int) {
	for i in 0 .. n {
		a <- i
		_ := <-b or { break }
	}
}

fn one(out chan int) {
	out <- 1
}

fn main() {
	n := 200000
	a := chan int{}
	b := chan int{}
	mut sw := time.new_stopwatch()
	t := spawn pinger(a, b, n)
	for i in 0 .. n {
		_ := <-a
		b <- i
	}
	t.wait()
	println('pingpong ${n} round trips: ${sw.elapsed().milliseconds()} ms')
	m := 100000
	out := chan int{cap: 1024}
	sw.restart()
	mut threads := []thread{cap: m}
	for _ in 0 .. m {
		threads << spawn one(out)
	}
	mut sum := 0
	for _ in 0 .. m {
		sum += <-out
	}
	threads.wait()
	println('spawn storm ${m} tasks: ${sw.elapsed().milliseconds()} ms (sum ${sum})')
}
