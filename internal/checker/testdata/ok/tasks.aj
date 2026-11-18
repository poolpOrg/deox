// Thousands of tasks handing a token along unbuffered channels, and a
// fan-in over a buffered one.
fn relay(src: own chan int, out: own chan int) {
    let v = <-src or return
    out <- v + 1
}

fn producer(id: int, out: own chan int) {
    for i in 0..100 { out <- id * 1000 + i }
}

fn main() {
    let n = 2000
    let head = chan int()
    var tail = head.copy()
    for _ in 0..n {
        let next = chan int()
        let out = next.copy()
        spawn relay(tail, out)
        tail = next
    }
    head <- 0
    let v = <-tail or panic("chain closed")
    print(f"{v}")

    let sink = chan int(16)
    for id in 0..10 {
        let out = sink.copy()
        spawn producer(id, out)
    }
    var sum = 0
    for _ in 0..1000 {
        let x = <-sink or panic("sink closed")
        sum += x
    }
    print(f"{sum}")

    let a = chan int(1)
    let b = chan int(1)
    let ac = a.copy()
    spawn fn() { ac <- 7 }
    var got = 0
    loop {
        select {
            case v := <-a:
                got = v or 0
                break
            case <-b:
                panic("b has nothing")
        }
    }
    print(f"{got}")
}
