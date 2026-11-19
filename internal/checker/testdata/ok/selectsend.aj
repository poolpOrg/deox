// A value offered by a send case of a select that another case wins is
// not sent: it is dropped there, once, like any value nobody took.

import "sync"

struct Token {
    id: int
    drops: sync.AtomicInt
}

fn (t: own Token) drop() {
    t.drops.add(1)
}

fn offer(out: chan Token, stop: chan (), t: own Token) -> bool {
    var sent = false
    select {
        case out <- t: sent = true
        case <-stop:   { }
    }
    return sent
}

fn try_send(out: chan Token, t: own Token) -> bool {
    select {
        case out <- t: return true
        default:       return false
    }
}

fn main() {
    let drops = sync.atomic(0)
    let out = chan Token(1)
    let stop = chan ()()

    // Room in the buffer: the token is sent, and lives on in the channel.
    let a = offer(out, stop, Token{ id: 1, drops: drops.copy() })
    print(f"sent {a}, dropped {drops.load()}")

    // The buffer is full and stop is closed: the second token is not sent.
    close(stop)
    let b = offer(out, stop, Token{ id: 2, drops: drops.copy() })
    print(f"sent {b}, dropped {drops.load()}")

    // The same with a default case.
    let c = try_send(out, Token{ id: 3, drops: drops.copy() })
    print(f"sent {c}, dropped {drops.load()}")

    // The one that was sent is dropped by whoever receives it.
    if let Some(t) = <-out {
        print(f"received {t.id}, dropped {drops.load()}")
    }
    print(f"in the end {drops.load()}")
}
