import "example.com/textkit/slug"
import "os"

fn main() {
    let args = os.args()
    if args.len() < 2 {
        eprint("usage: slugify TEXT...")
        os.exit(2)
    }
    for i in 1..args.len() {
        print(slug.make(args[i]))
    }
}
