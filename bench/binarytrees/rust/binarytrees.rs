struct Node { l: Option<Box<Node>>, r: Option<Box<Node>> }

fn make(d: i64) -> Box<Node> {
    if d == 0 { return Box::new(Node { l: None, r: None }); }
    Box::new(Node { l: Some(make(d - 1)), r: Some(make(d - 1)) })
}
fn check(n: &Node) -> i64 {
    1 + n.l.as_ref().map_or(0, |l| check(l)) + n.r.as_ref().map_or(0, |r| check(r))
}

fn main() {
    let n: i64 = std::env::args().nth(1).and_then(|s| s.parse().ok()).unwrap_or(18);
    let min = 4;
    let max = if n > min + 2 { n } else { min + 2 };
    let s = make(max + 1);
    println!("stretch tree of depth {}\t check: {}", max + 1, check(&s));
    drop(s);
    let ll = make(max);
    let mut d = min;
    while d <= max {
        let it = 1i64 << (max - d + min);
        let mut sum = 0;
        for _ in 0..it { let t = make(d); sum += check(&t); }
        println!("{}\t trees of depth {}\t check: {}", it, d, sum);
        d += 2;
    }
    println!("long lived tree of depth {}\t check: {}", max, check(&ll));
}
