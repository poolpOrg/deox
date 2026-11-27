// Pure computation: the escape-time count over a grid, no allocation.
import "os"
import "strings"

fn main() {
    let args = os.args()
    let size = strings.parse_int(args.get(1) or "2000") or 2000
    let w = size
    let h = size
    mut total = 0
    for y in 0..h {
        let ci = 2.0 * f64(y) / f64(h) - 1.0
        for x in 0..w {
            let cr = 2.0 * f64(x) / f64(w) - 1.5
            mut zr = 0.0
            mut zi = 0.0
            mut i = 0
            while i < 50 && zr * zr + zi * zi <= 4.0 {
                let t = zr * zr - zi * zi + cr
                zi = 2.0 * zr * zi + ci
                zr = t
                i += 1
            }
            total += i
        }
    }
    print(f"{w}x{h} iterations: {total}")
}
