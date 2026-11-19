import "os"

fn main() {
    os.remove("/tmp/scratch.txt")
    print("done")
}
