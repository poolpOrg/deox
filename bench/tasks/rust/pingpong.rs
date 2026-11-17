// What Rust offers without an async runtime: OS threads and mpsc
// channels, and a thread per task in the storm.
use std::sync::mpsc;
use std::thread;
use std::time::Instant;

fn main() {
    let rounds = 200000;
    let (atx, arx) = mpsc::channel::<i64>();
    let (btx, brx) = mpsc::channel::<i64>();
    let t0 = Instant::now();
    let h = thread::spawn(move || {
        for i in 0..rounds {
            atx.send(i).unwrap();
            if brx.recv().is_err() { break; }
        }
    });
    for _ in 0..rounds {
        let v = arx.recv().unwrap();
        btx.send(v).unwrap();
    }
    h.join().unwrap();
    println!("pingpong {} round trips: {} ms", rounds, t0.elapsed().as_millis());
    let n = 100000;
    let (tx, rx) = mpsc::channel::<i64>();
    let t0 = Instant::now();
    for _ in 0..n {
        let tx = tx.clone();
        thread::spawn(move || { tx.send(1).unwrap(); });
    }
    let mut sum = 0;
    for _ in 0..n { sum += rx.recv().unwrap(); }
    println!("spawn storm {} tasks: {} ms (sum {})", n, t0.elapsed().as_millis(), sum);
}
