import os

fn main() {
	size := if os.args.len > 1 { os.args[1].int() } else { 2000 }
	w, h := size, size
	mut total := 0
	for y in 0 .. h {
		ci := 2.0 * f64(y) / f64(h) - 1.0
		for x in 0 .. w {
			cr := 2.0 * f64(x) / f64(w) - 1.5
			mut zr, mut zi := 0.0, 0.0
			mut i := 0
			for i < 50 && zr * zr + zi * zi <= 4.0 {
				t := zr * zr - zi * zi + cr
				zi = 2.0 * zr * zi + ci
				zr = t
				i++
			}
			total += i
		}
	}
	println('${w}x${h} iterations: ${total}')
}
