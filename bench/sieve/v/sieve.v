import os

fn main() {
	n := if os.args.len > 1 { os.args[1].i64() } else { i64(50000000) }
	mut composite := []bool{len: int(n + 1)}
	mut count := 0
	for i := i64(2); i <= n; i++ {
		if !composite[i] {
			count++
			for j := i * i; j <= n; j += i {
				composite[j] = true
			}
		}
	}
	println('primes up to ${n}: ${count}')
}
