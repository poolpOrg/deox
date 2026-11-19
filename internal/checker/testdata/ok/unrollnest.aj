// Loops over small literal ranges and fixed arrays are unrolled in full
// by the C backend, but only while what that makes of them stays small:
// a nest of four around a call to a generic function is not 360 copies
// of the function. What the loops compute is the same either way.
struct Body {
    x: f64
    v: f64
    mass: f64
}

fn mix[T: copyable](seed: T, rounds: size, f: fn(T, size) -> T) -> T {
    var acc = seed.copy()
    for i in 0..rounds { acc = f(acc, i) }
    return acc
}

// grid walks four small arrays around a generic call.
fn grid() -> u64 {
    let ps = [0, 1, 63, 64, 65, 131]
    let ss: [3]size = [0, 8, 100]
    let cs: [4]size = [1, 2, 3, 10]
    let ns = [1, 31, 32, 33, 69]
    var total: u64 = 0
    for p in ps {
        for s in ss {
            for c in cs {
                for n in ns {
                    total += mix(u64(p + n), c, fn(a: u64, i: size) -> u64 => u64.wrapping_mul(a ^ u64(i + s), 1099511628211) % 1000003)
                }
            }
        }
    }
    return total
}

// advance is the nest that unrolling is for: two short loops over plain
// arithmetic.
fn advance(bodies: inout [5]Body, dt: f64) {
    for i in 0..size(5) {
        for j in (i + 1)..size(5) {
            let d = bodies[i].x - bodies[j].x
            let mag = dt / (d * d + 1.0)
            bodies[i].v -= d * bodies[j].mass * mag
            bodies[j].v += d * bodies[i].mass * mag
        }
    }
    for i in 0..size(5) { bodies[i].x += dt * bodies[i].v }
}

fn main() {
    print(f"{grid()}")
    var bodies: [5]Body = [
        Body{ x: 0.0, v: 0.0, mass: 10.0 },
        Body{ x: 1.0, v: 0.5, mass: 1.0 },
        Body{ x: 2.5, v: -0.25, mass: 2.0 },
        Body{ x: 4.0, v: 0.0, mass: 0.5 },
        Body{ x: 8.0, v: 1.0, mass: 3.0 },
    ]
    for _ in 0..100 { advance(&bodies, 0.01) }
    var e = 0.0
    for b in bodies { e += b.mass * b.v * b.v + b.x }
    print(f"{e:.6f}")
}
