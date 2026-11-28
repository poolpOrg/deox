import os

interface Shape {
	area() f64
}

struct Circle {
	r f64
}

struct Rect {
	w f64
	h f64
}

struct Tri {
	b f64
	h f64
}

fn (c Circle) area() f64 {
	return 3.141592653589793 * c.r * c.r
}

fn (r Rect) area() f64 {
	return r.w * r.h
}

fn (t Tri) area() f64 {
	return 0.5 * t.b * t.h
}

fn main() {
	n := if os.args.len > 1 { os.args[1].int() } else { 1000000 }
	mut shapes := []Shape{cap: n}
	for i in 0 .. n {
		k := f64(i % 100)
		match i % 3 {
			0 { shapes << Circle{k} }
			1 { shapes << Rect{k, 2.0} }
			else { shapes << Tri{k, 3.0} }
		}
	}
	mut total := 0.0
	for _ in 0 .. 10 {
		for s in shapes {
			total += s.area()
		}
	}
	mut xs := []i64{cap: n}
	mut seed := i64(42)
	for _ in 0 .. n {
		seed = (seed * 1103515245 + 12345) % 2147483648
		xs << seed
	}
	xs.sort()
	mut checksum := i64(0)
	for x in xs {
		checksum = (checksum * 31 + x) % 1000000007
	}
	println('${total:.1f} ${xs[0]} ${xs[n - 1]} ${checksum}')
}
