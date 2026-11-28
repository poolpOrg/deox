import os

fn main() {
	n := if os.args.len > 1 { os.args[1].int() } else { 2000000 }
	mut ints := map[int]int{}
	for i in 0 .. n {
		ints[i] = i * 2
	}
	mut sum := i64(0)
	for i in 0 .. n {
		sum += ints[i]
	}
	mut misses := 0
	for i in n .. 2 * n {
		if i !in ints {
			misses++
		}
	}
	println('ints: ${ints.len} sum ${sum} misses ${misses}')
	m := n / 8
	mut strs := map[string]int{}
	for i in 0 .. m {
		strs['key-${i}'] = i
	}
	mut hits := i64(0)
	for i in 0 .. m {
		hits += strs['key-${i}']
	}
	println('strings: ${strs.len} hits ${hits}')
}
