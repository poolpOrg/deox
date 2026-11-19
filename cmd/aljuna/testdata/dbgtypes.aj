// The program the debugger's pretty-printer tests stop in: one local of
// each kind of value, then tasks parked in each way. The tests break on
// the lines marked "stop".
import "time"

struct Point {
    x: int
    y: int
}

enum Shape {
    Circle(r: f64)
    Rect(w: int, h: int)
    Label(string)
    Empty
}

enum Color {
    Red
    Green
    Blue
}

struct Node {
    value: int
    next: Option[ref mut Node]
}

interface Named {
    fn name() -> string
}

struct Dog {
    age: int
}

fn (d: Dog) name() -> string {
    return f"dog {d.age}"
}

fn describe(n: Named) -> string {
    let got = n.name()
    return got  // stop: iface
}

fn double(n: int) -> int {
    return n * 2
}

fn parse(text: string, limit: int) -> Result[int, string] {
    let total = limit + int(text.len())
    if total > 100 {
        let total = "shadow"
        return Err(total)  // stop: shadow
    }
    return Ok(total)
}

fn values() -> int {
    let s = "héllo\n\"q\""
    let empty = ""
    var sb = strbuf()
    sb.push("ab")
    sb.push_byte('c')
    var xs = List[int]()
    xs.push(10)
    xs.push(20)
    xs.push(30)
    var names = List[string]()
    names.push("ann")
    names.push("bob")
    let arr = [1, 2, 3, 4]
    let sl = arr[1..3]
    var m = Map[string, int]()
    m.insert("one", 1)
    m.insert("two", 2)
    var seen = Set[int]()
    seen.insert(7)
    let some: Option[int] = Some(42)
    let none: Option[int] = None
    let opt_s: Option[string] = Some("text")
    let good: Result[int, string] = Ok(5)
    let bad: Result[int, string] = Err("broken")
    let circle = Shape.Circle(r: 1.5)
    let rect = Shape.Rect(w: 3, h: 4)
    let label = Shape.Label("tag")
    let nothing = Shape.Empty
    let color = Color.Green
    let p = Point{ x: 3, y: 4 }
    let pair = (7, "seven")
    let shared = ref Point{ x: 5, y: 6 }
    let shared2 = shared.copy()
    let node = ref mut Node{ value: 9, next: None }
    let w = weak shared
    let c = chan int(4)
    c <- 11
    c <- 12
    let f = double
    let k = 5
    let add = fn(n: int) -> int { return n + k }
    let dur = time.Duration(90500000000)
    let date = time.at(86400 + 3661, 3600)
    let flag = true
    let ratio = 2.5
    let letter = 'x'
    let small: u8 = 200
    let sum = f(1) + add(1) + int(xs.len()) + int(sl.len())  // stop: values
    return sum + int(names.len()) + shared2.x + node.value + p.x + pair.0 + int(s.len() + empty.len() + sb.len())
}

fn sender(c: own chan int) {
    c <- 1
    c <- 2  // blocks: nobody receives the second
}

fn receiver(c: own chan int) {
    let v = <-c or 0
    print(f"{v}")
}

fn sleeper() {
    time.sleep(time.seconds(3600))
}

fn chooser(a: own chan int, b: own chan int) {
    select {
        case v := <-a: print(f"a {v or 0}")
        case v := <-b: print(f"b {v or 0}")
    }
}

fn tasks() {
    let full = chan int()
    let quiet = chan int()
    let a = chan int()
    let b = chan int()
    spawn sender(full.copy())
    spawn receiver(quiet.copy())
    spawn sleeper()
    spawn chooser(a.copy(), b.copy())
    spawn fn() {
        let held = <-quiet or 0
        print(f"{held}")
    }
    let first = <-full or 0
    time.sleep(time.Duration(20000000))
    print(f"first {first}")  // stop: tasks
}

fn main() {
    let n = values()
    let r = parse("abc", 200)
    let d = describe(Dog{ age: 3 })
    tasks()
    print(f"{n} {d}")
    match r {
        Ok(v)  => print(f"{v}")
        Err(e) => panic(e)
    }
}
