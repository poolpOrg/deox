trait Shape { fn area(&self) -> f64; }
struct Circle { r: f64 }
struct Rect { w: f64, h: f64 }
struct Tri { b: f64, h: f64 }
impl Shape for Circle { fn area(&self) -> f64 { 3.141592653589793 * self.r * self.r } }
impl Shape for Rect { fn area(&self) -> f64 { self.w * self.h } }
impl Shape for Tri { fn area(&self) -> f64 { 0.5 * self.b * self.h } }

fn main() {
    let n: i64 = std::env::args().nth(1).and_then(|s| s.parse().ok()).unwrap_or(1000000);
    let mut shapes: Vec<Box<dyn Shape>> = Vec::new();
    for i in 0..n {
        let k = (i % 100) as f64;
        let s: Box<dyn Shape> = match i % 3 {
            0 => Box::new(Circle { r: k }),
            1 => Box::new(Rect { w: k, h: 2.0 }),
            _ => Box::new(Tri { b: k, h: 3.0 }),
        };
        shapes.push(s);
    }
    let mut total = 0.0;
    for _ in 0..10 { for s in &shapes { total += s.area(); } }
    let mut xs: Vec<i64> = Vec::new();
    let mut seed: i64 = 42;
    for _ in 0..n { seed = (seed * 1103515245 + 12345) % 2147483648; xs.push(seed); }
    xs.sort_by(|a, b| a.cmp(b));
    let mut checksum: i64 = 0;
    for x in &xs { checksum = (checksum * 31 + x) % 1000000007; }
    println!("{:.1} {} {} {}", total, xs[0], xs[(n - 1) as usize], checksum);
}
