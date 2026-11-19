fn is_prime(n: int) -> bool {
    if n < 2 { return false }
    var d = 2
    while d * d <= n {
        if n % d == 0 { return false }
        d += 1
    }
    return true
}

fn count_primes(limit: int) -> int {
    var count = 0
    for n in 0..limit {
        if is_prime(n) { count += 1 }
    }
    return count
}

fn main() {
    print(f"{count_primes(3000000)} primes below 3000000")
}
