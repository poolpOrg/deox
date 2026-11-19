import "runtime"
import "sync"

fn twice[T](f: fn() -> T) -> T {
    discard f()
    return f()
}

fn apply[T, U](x: T, f: fn(T) -> U) -> U {
    return f(x)
}

fn timed[T](label: string, f: fn() -> T) -> T {
    let v = f()
    print(label)
    return v
}

fn log(s: string) {
    print(s)
}

fn main() {
    var n = 0
    twice(fn() { n += 1 })
    twice(fn() {
        if n > 100 { return }
        n += 10
    })
    apply(5, fn(x) { n += x })
    let k = twice(fn() => n + 1)
    let u = timed("unit", fn() { n += 1 })
    print(f"{n} {k} {u == ()}")

    var depth = 0
    runtime.with_stack_get(1 << 20, fn() { depth = 3 })
    let got = runtime.with_stack_get(1 << 20, fn() => depth + 1)
    runtime.with_stack(1 << 20, fn() { depth += 1 })

    let m = sync.mutex(0)
    m.get(fn(v) { v += 2 })
    m.lock(fn(v) { v += 1 })
    let seen = m.get(fn(v) => v)
    print(f"{depth} {got} {seen}")
}
