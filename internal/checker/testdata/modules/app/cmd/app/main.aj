import "example.com/app/greet"
import "example.com/app/internal/secret"
import "example.com/lib/util"

fn main() {
    print(greet.hello("module"))
    print(secret.token())
    print(f"{util.double(4)} {platform()} {helper()}")
}
