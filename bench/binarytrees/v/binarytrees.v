import os

struct Node {
	l &Node = unsafe { nil }
	r &Node = unsafe { nil }
}

fn make(d int) &Node {
	if d == 0 {
		return &Node{}
	}
	return &Node{
		l: make(d - 1)
		r: make(d - 1)
	}
}

fn check(n &Node) int {
	if isnil(n.l) {
		return 1
	}
	return 1 + check(n.l) + check(n.r)
}

fn main() {
	n := if os.args.len > 1 { os.args[1].int() } else { 18 }
	min := 4
	max := if n > min + 2 { n } else { min + 2 }
	s := make(max + 1)
	println('stretch tree of depth ${max + 1}\t check: ${check(s)}')
	ll := make(max)
	for d := min; d <= max; d += 2 {
		it := 1 << (max - d + min)
		mut sum := 0
		for _ in 0 .. it {
			sum += check(make(d))
		}
		println('${it}\t trees of depth ${d}\t check: ${sum}')
	}
	println('long lived tree of depth ${max}\t check: ${check(ll)}')
}
