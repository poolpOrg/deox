fn main() {
    let n: usize = std::env::args().nth(1).and_then(|s| s.parse().ok()).unwrap_or(50000000);
    let mut composite = Vec::with_capacity(n + 1);
    for _ in 0..=n { composite.push(false); }
    let mut count = 0;
    let mut i = 2;
    while i <= n {
        if !composite[i] {
            count += 1;
            let mut j = i * i;
            while j <= n { composite[j] = true; j += i; }
        }
        i += 1;
    }
    println!("primes up to {}: {}", n, count);
}
