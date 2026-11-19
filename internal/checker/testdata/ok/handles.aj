// An owned type around a raw pointer: made of nothing but a scalar, it
// is still an owner because it has a destructor. It moves, and its
// drop runs once, alone, as a field, from a task and on an early
// return.
import "ffi"

extern "c" fn malloc(n: size) -> *ffi.c_void
extern "c" fn free(p: *ffi.c_void)

var freed = 0

// The pointer is the only way to the memory, so a task may be handed it.
@shareable
struct Block {
    p: *ffi.c_void
    tag: int
}

fn (b: own Block) drop() {
    freed += 1
    print(f"free {b.tag}")
    unsafe { free(b.p) }
}

fn block(tag: int) -> Block {
    unsafe { return Block{ p: malloc(16), tag: tag } }
}

struct Pair {
    first: Block
    second: Block
}

fn consume(b: own Block) -> int {
    return b.tag
}

fn early(b: own Block, stop: bool) -> int {
    if stop { return -1 }
    return b.tag
}

fn in_task(b: own Block, done: own chan int) {
    let tag = consume(b)
    done <- tag
}

fn main() {
    let a = block(1)
    let moved = a
    print(f"moved {moved.tag}")
    print(f"consumed {consume(block(2))}")
    print(f"early {early(block(3), true)}")
    {
        let pair = Pair{ first: block(4), second: block(5) }
        print(f"pair {pair.first.tag} {pair.second.tag}")
    }
    var slot = block(6)
    slot = block(7)
    let done = chan int(1)
    spawn in_task(block(8), done.copy())
    print(f"task {<-done or 0}")
    var list = List[Block]()
    list.push(block(9))
    list.clear()
    print(f"end {freed}")
}
