use std::fmt::Write;

fn main() {
    let n: i64 = std::env::args().nth(1).and_then(|s| s.parse().ok()).unwrap_or(2000000);
    let mut buf = String::new();
    for i in 0..n { write!(buf, "{},", i).unwrap(); }
    let text = buf;
    let parts: Vec<&str> = text.split(',').collect();
    let total: usize = parts.iter().map(|p| p.len()).sum();
    let joined = parts.join(";");
    let upper = joined.to_uppercase();
    let mut hits = 0;
    for i in 0..100 { if upper.contains(&format!(";{};", n - 1 - i)) { hits += 1; } }
    println!("{} {} {} {} {} {}", text.len(), parts.len(), total, joined.len(), upper.len(), hits);
}
