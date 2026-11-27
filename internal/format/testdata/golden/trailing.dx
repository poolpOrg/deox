// A trailing comment stays on its line; in a run of adjacent lines at
// one indentation the comments align.

struct Machine {
    mem: [4096]u8        // the program starts at 0x200
    v: [16]u8            // V0 to VF
    display: [2048]bool  // 64 x 32, row-major

    halted: bool  // set by a jump to itself
    keys: [16]bool
    rng: Rng  // not part of the run above
}

enum Inst {
    Split(x: int, y: int)  // try x first, then y
    Jmp(to: int)           // unconditional
    Halt
}

fn class(c: u8) -> int {
    if c == 100 || c == 68 {  // d D
        return 1
    }
    if c == 40 {  // (
        return 2
    } else {  // anything else
        return 3
    }  // the end of the if
}

fn step(m: inout Machine, nnn: u16) {  // one instruction
    if nnn == m.pc { m.halted = true }  // a jump to itself: the program is done
    match nnn {
        0x0A => { m.pc -= 2 }    // wait for a key
        0x15 => { m.delay = 0 }  // reset
        _    => { }
    }
    while m.pc < 10 {  // warm up
        m.pc += 1  // one at a time
    }
    loop { break }  // once
}

fn program() -> List[u16] {
    mut ops = List[u16]()
    ops.push(0x00E0)    // 200 CLS
    ops.push(0x6000)    // 202 V0 = 0
    ops.extend(more())  // the rest
    let n = ops.len()
    ops.push(0x00EE)  // not adjacent to the run above
    return ops        /* block comments trail too */
}
