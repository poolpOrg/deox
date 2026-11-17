fn main() {
    let size: i64 = std::env::args().nth(1).and_then(|s| s.parse().ok()).unwrap_or(2000);
    let (w, h) = (size, size);
    let mut total: i64 = 0;
    for y in 0..h {
        let ci = 2.0 * y as f64 / h as f64 - 1.0;
        for x in 0..w {
            let cr = 2.0 * x as f64 / w as f64 - 1.5;
            let (mut zr, mut zi) = (0.0f64, 0.0f64);
            let mut i = 0;
            while i < 50 && zr * zr + zi * zi <= 4.0 {
                let t = zr * zr - zi * zi + cr;
                zi = 2.0 * zr * zi + ci;
                zr = t;
                i += 1;
            }
            total += i;
        }
    }
    println!("{}x{} iterations: {}", w, h, total);
}
