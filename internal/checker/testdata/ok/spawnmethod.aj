// spawn x.m(args): the receiver moves into the task with the arguments.
struct Worker {
    id: int
    name: string
}

fn (w: own Worker) run(out: own chan string) {
    out <- f"{w.name} {w.id}"
}

struct Point {
    x: int
    y: int
}

fn (p: Point) sum(out: own chan int) {
    out <- p.x + p.y
}

fn (p: own Point) scaled(k: int) -> Point {
    return Point{ x: p.x * k, y: p.y * k }
}

fn main() {
    let words = chan string(2)
    spawn Worker{ id: 1, name: "alpha" }.run(words.copy())
    let w = Worker{ id: 2, name: "beta" }
    spawn w.run(words.copy())
    let a = <-words or "none"
    let b = <-words or "none"
    print(if a < b { f"{a} {b}" } else { f"{b} {a}" })
    let nums = chan int(1)
    let p = Point{ x: 3, y: 4 }
    spawn p.sum(nums.copy())
    print(f"{<-nums or -1} {p.x}")
    spawn p.scaled(2)
}
