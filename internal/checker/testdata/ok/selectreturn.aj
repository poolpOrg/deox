// Every case of this select returns, and there is no default.
fn post(out: chan int, stop: chan ()) -> bool {
    select {
        case out <- 1:
            return true
        case <-stop:
            return false
    }
}

fn main() {
    let out = chan int(1)
    let stop = chan ()(1)
    print(f"{post(out, stop)}")
}
