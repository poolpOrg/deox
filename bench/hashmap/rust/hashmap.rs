use std::collections::HashMap;

fn main() {
    let n: i64 = std::env::args().nth(1).and_then(|s| s.parse().ok()).unwrap_or(2000000);
    let mut ints: HashMap<i64, i64> = HashMap::new();
    for i in 0..n { ints.insert(i, i * 2); }
    let mut sum: i64 = 0;
    for i in 0..n { sum += ints.get(&i).copied().unwrap_or(0); }
    let mut misses = 0;
    for i in n..(2 * n) { if !ints.contains_key(&i) { misses += 1; } }
    println!("ints: {} sum {} misses {}", ints.len(), sum, misses);
    let m = n / 8;
    let mut strs: HashMap<String, i64> = HashMap::new();
    for i in 0..m { strs.insert(format!("key-{}", i), i); }
    let mut hits: i64 = 0;
    for i in 0..m { hits += strs.get(&format!("key-{}", i)).copied().unwrap_or(0); }
    println!("strings: {} hits {}", strs.len(), hits);
}
