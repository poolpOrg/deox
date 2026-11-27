// Concurrent word counter: one thread per file, count whitespace-separated
// fields, print per-file counts and a total. Mirrors examples/wordcount.dx.
use std::env;
use std::fmt;
use std::fs;
use std::io;
use std::thread;

enum CountError {
    Io(io::Error),
    Empty,
}

impl From<io::Error> for CountError {
    fn from(e: io::Error) -> Self {
        CountError::Io(e)
    }
}

impl fmt::Display for CountError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            CountError::Io(e) => write!(f, "io error: {}", e),
            CountError::Empty => write!(f, "empty"),
        }
    }
}

fn count_words(path: &str) -> Result<usize, CountError> {
    let text = fs::read_to_string(path)?;
    if text.is_empty() {
        return Err(CountError::Empty);
    }
    Ok(text.split_whitespace().count())
}

fn main() {
    let paths: Vec<String> = env::args().skip(1).collect();
    let handles: Vec<_> = paths
        .into_iter()
        .map(|p| thread::spawn(move || (p.clone(), count_words(&p))))
        .collect();
    let mut total = 0usize;
    for h in handles {
        let (path, r) = h.join().unwrap();
        match r {
            Ok(n) => {
                total += n;
                println!("{}: {}", path, n);
            }
            Err(e) => println!("{}: {}", path, e),
        }
    }
    println!("total: {}", total);
}
