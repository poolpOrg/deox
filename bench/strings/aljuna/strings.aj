// String building, formatting, splitting and joining.
import "os"
import "strings"

fn main() {
    let args = os.args()
    let n = strings.parse_int(args.get(1) or "2000000") or 2000000
    var buf = strbuf()
    for i in 0..n { buf.push(f"{i},") }
    let text = buf.into_string()
    let parts = strings.split(text, ",")
    var total: size = 0
    for p in parts { total += p.len() }
    let joined = strings.join(parts, ";")
    let upper = strings.to_upper(joined)
    var hits = 0
    for i in 0..100 {
        if strings.contains(upper, f";{n - 1 - i};") { hits += 1 }
    }
    print(f"{text.len()} {parts.len()} {total} {joined.len()} {upper.len()} {hits}")
}
