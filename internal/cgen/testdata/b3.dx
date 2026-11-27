// b3: std/blake3 behind a command line, for the test that checks it
// against b3sum(1) and the Rust library's Python binding.
//
//   b3 hash LEN FILE              LEN bytes of output, in hex
//   b3 keyed LEN FILE KEYHEX      under the key that KEYHEX spells
//   b3 derive LEN FILE CONTEXT    the file is the key material
//
// The file is hashed twice, at once and in pieces of uneven sizes, and
// the output read twice, at once and in pieces; b3 fails unless all of
// it agrees.
import "blake3"
import "hex"
import "os"
import "strings"

struct Problem {
    why: string
}

fn (p: Problem) message() -> string {
    return p.why.copy()
}

fn problem[T](why: own string) -> Result[T, Problem] {
    return Err(Problem{ why: why })
}

fn hasher(mode: string, arg: string) -> Result[blake3.Hasher, Problem] {
    if mode == "hash" { return Ok(blake3.new()) }
    if mode == "derive" { return Ok(blake3.new_derive_key(arg)) }
    if mode != "keyed" { return problem(f"unknown mode {mode}") }
    let key = hex.decode(arg) or return problem("the key is not hex")
    return match blake3.new_keyed(key) {
        Ok(h)  => Ok(h)
        Err(e) => problem(e.message())
    }
}

fn run(args: List[string]) -> Result[string, Problem] {
    if args.len() < 4 { return problem("usage: b3 hash|keyed|derive LEN FILE [KEYHEX|CONTEXT]") }
    let mode = args.get(1) or ""
    let n = strings.parse_int(args.get(2) or "") or return problem("LEN is not a number")
    if n < 0 || n > 1 << 20 { return problem("LEN is out of range") }
    let data = match os.read_file(args.get(3) or "") {
        Ok(d)  => d
        Err(e) => return problem(e.message())
    }
    let arg = args.get(4) or ""
    mut whole = hasher(mode, arg)?
    whole.update(data)
    mut pieces = hasher(mode, arg)?
    mut at: size = 0
    mut step: size = 1
    while at < data.len() {
        let end = if at + step > data.len() { data.len() } else { at + step }
        pieces.update(data[at..end])
        at = end
        step = step * 7 % 4099 + 1
    }
    let out = whole.sum_len(size(n))
    if pieces.sum_len(size(n)) != out { return problem("hashing in pieces gave another output") }
    mut stream = pieces.xof()
    mut read = strbuf()
    mut want: size = 1
    while read.len() < size(n) {
        let left = size(n) - read.len()
        read.push(stream.take(if want < left { want } else { left }))
        want = want * 3 % 101 + 1
    }
    if read.into_string() != out { return problem("reading the output in pieces gave another output") }
    return Ok(hex.encode(out))
}

fn main() {
    match run(os.args()) {
        Ok(digest) => print(digest)
        Err(e)     => {
            eprint(f"b3: {e.message()}")
            os.exit(1)
        }
    }
}
