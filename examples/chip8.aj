// chip8: a CHIP-8 emulator, headless. The machine is 4 KiB of memory,
// sixteen 8-bit registers, a 16-bit index, a call stack, two timers
// that tick at 60 Hz, sixteen keys and a 64x32 monochrome display,
// all fixed-size arrays in one struct; the interpreter decodes the 35
// two-byte instructions with shifts and masks and does its arithmetic
// in the machine's own widths with the truncating conversions.
//
//   chip8 ROM [CYCLES]   load a ROM at 0x200, run CYCLES instructions
//                        (default 2000) and print the display
//   chip8 selftest       run a program assembled here and print the
//                        display and the registers
import "os"
import "random"
import "strings"

struct Chip8 {
    mem: [4096]u8
    v: [16]u8
    i: u16
    pc: u16
    stack: [16]u16
    sp: size
    delay: u8
    sound: u8
    display: [2048]bool    // 64 x 32, row-major
    keys: [16]bool
    rng: random.Rng
    halted: bool
}

let font: [80]u8 = [80]u8{
    0xF0, 0x90, 0x90, 0x90, 0xF0,  0x20, 0x60, 0x20, 0x20, 0x70,
    0xF0, 0x10, 0xF0, 0x80, 0xF0,  0xF0, 0x10, 0xF0, 0x10, 0xF0,
    0x90, 0x90, 0xF0, 0x10, 0x10,  0xF0, 0x80, 0xF0, 0x10, 0xF0,
    0xF0, 0x80, 0xF0, 0x90, 0xF0,  0xF0, 0x10, 0x20, 0x40, 0x40,
    0xF0, 0x90, 0xF0, 0x90, 0xF0,  0xF0, 0x90, 0xF0, 0x10, 0xF0,
    0xF0, 0x90, 0xF0, 0x90, 0x90,  0xE0, 0x90, 0xE0, 0x90, 0xE0,
    0xF0, 0x80, 0x80, 0x80, 0xF0,  0xE0, 0x90, 0x90, 0x90, 0xE0,
    0xF0, 0x80, 0xF0, 0x80, 0xF0,  0xF0, 0x80, 0xF0, 0x80, 0x80
}

fn new_machine(seed: u64) -> Chip8 {
    var m = Chip8{
        mem: [4096]u8{}, v: [16]u8{}, i: 0, pc: 0x200, stack: [16]u16{}, sp: 0,
        delay: 0, sound: 0, display: [2048]bool{}, keys: [16]bool{},
        rng: random.seed(seed), halted: false,
    }
    for k in 0..size(80) { m.mem[0x50 + k] = font[k] }
    return m
}

fn (m: inout Chip8) load(rom: string) {
    for k in 0..rom.len() {
        if 0x200 + k < 4096 { m.mem[0x200 + k] = rom[k] }
    }
}

// wrap8 is the machine's 8-bit arithmetic: the low byte of n.
fn wrap8(n: int) -> u8 { return u8.truncate(n) }

fn (m: inout Chip8) draw(x0: u8, y0: u8, n: u8) {
    m.v[15] = 0
    for row in 0..size(n) {
        let sprite = m.mem[size(m.i) + row]
        let y = (size(y0) + row) % 32
        for col in 0..size(8) {
            if (sprite >> u8(7 - col)) & 1 == 0 { continue }
            let x = (size(x0) + col) % 64
            let at = y * 64 + x
            if m.display[at] { m.v[15] = 1 }
            m.display[at] = !m.display[at]
        }
    }
}

/// Executes one instruction.
fn (m: inout Chip8) step() {
    if m.halted { return }
    let hi = m.mem[size(m.pc)]
    let lo = m.mem[size(m.pc) + 1]
    let op = (u16(hi) << 8) | u16(lo)
    m.pc = u16.truncate(int(m.pc) + 2)
    let x = size((op >> 8) & 0xF)
    let y = size((op >> 4) & 0xF)
    let n = u8.truncate(op & 0xF)
    let nn = u8.truncate(op & 0xFF)
    let nnn = op & 0xFFF
    let vx = m.v[x]
    let vy = m.v[y]
    match op >> 12 {
        0x0 => {
            if op == 0x00E0 { m.display = [2048]bool{} }
            else if op == 0x00EE {
                if m.sp == 0 { m.halted = true; return }
                m.sp -= 1
                m.pc = m.stack[m.sp]
            }
        }
        0x1 => {
            if nnn == u16.truncate(int(m.pc) - 2) { m.halted = true }   // a jump to itself: the program is done
            m.pc = nnn
        }
        0x2 => {
            if m.sp >= 16 { m.halted = true; return }
            m.stack[m.sp] = m.pc
            m.sp += 1
            m.pc = nnn
        }
        0x3 => { if vx == nn { m.pc += 2 } }
        0x4 => { if vx != nn { m.pc += 2 } }
        0x5 => { if vx == vy { m.pc += 2 } }
        0x6 => { m.v[x] = nn }
        0x7 => { m.v[x] = wrap8(int(vx) + int(nn)) }
        0x8 => {
            match n {
                0x0 => { m.v[x] = vy }
                0x1 => { m.v[x] = vx | vy }
                0x2 => { m.v[x] = vx & vy }
                0x3 => { m.v[x] = vx ^ vy }
                0x4 => {
                    let sum = int(vx) + int(vy)
                    m.v[x] = wrap8(sum)
                    m.v[15] = if sum > 255 { 1 } else { 0 }
                }
                0x5 => {
                    m.v[x] = wrap8(int(vx) - int(vy))
                    m.v[15] = if vx >= vy { 1 } else { 0 }
                }
                0x6 => {
                    m.v[x] = vx >> 1
                    m.v[15] = vx & 1
                }
                0x7 => {
                    m.v[x] = wrap8(int(vy) - int(vx))
                    m.v[15] = if vy >= vx { 1 } else { 0 }
                }
                0xE => {
                    m.v[x] = wrap8(int(vx) << 1)
                    m.v[15] = vx >> 7
                }
                _ => { m.halted = true }
            }
        }
        0x9 => { if vx != vy { m.pc += 2 } }
        0xA => { m.i = nnn }
        0xB => { m.pc = u16.truncate(int(nnn) + int(m.v[0])) }
        0xC => { m.v[x] = u8.truncate(m.rng.next()) & nn }
        0xD => { m.draw(vx, vy, n) }
        0xE => {
            if nn == 0x9E && m.keys[size(vx & 0xF)] { m.pc += 2 }
            if nn == 0xA1 && !m.keys[size(vx & 0xF)] { m.pc += 2 }
        }
        0xF => {
            match nn {
                0x07 => { m.v[x] = m.delay }
                0x0A => { m.pc -= 2 }      // wait for a key: none ever comes headless
                0x15 => { m.delay = vx }
                0x18 => { m.sound = vx }
                0x1E => { m.i = u16.truncate(int(m.i) + int(vx)) }
                0x29 => { m.i = u16(0x50 + 5 * int(vx & 0xF)) }
                0x33 => {
                    m.mem[size(m.i)] = vx / 100
                    m.mem[size(m.i) + 1] = (vx / 10) % 10
                    m.mem[size(m.i) + 2] = vx % 10
                }
                0x55 => { for k in 0..=x { m.mem[size(m.i) + k] = m.v[k] } }
                0x65 => { for k in 0..=x { m.v[k] = m.mem[size(m.i) + k] } }
                _    => { m.halted = true }
            }
        }
        _ => { m.halted = true }
    }
}

/// Runs up to `cycles` instructions, ticking the timers every eight.
fn (m: inout Chip8) run(cycles: int) -> int {
    var done = 0
    while done < cycles && !m.halted {
        m.step()
        done += 1
        if done % 8 == 0 {
            if m.delay > 0 { m.delay -= 1 }
            if m.sound > 0 { m.sound -= 1 }
        }
    }
    return done
}

fn (m: Chip8) screen() -> string {
    var sb = strbuf()
    for y in 0..size(32) {
        for x in 0..size(64) {
            sb.push(if m.display[y * 64 + x] { "#" } else { "." })
        }
        sb.push("\n")
    }
    return sb.into_string()
}

fn (m: Chip8) registers() -> string {
    var sb = strbuf()
    for k in 0..size(16) { sb.push(f"V{k:X}={m.v[k]:02X} ") }
    sb.push(f"I={m.i:03X} PC={m.pc:03X} SP={m.sp} DT={m.delay} ST={m.sound}")
    return sb.into_string()
}

// assemble packs opcodes big-endian into a ROM.
fn assemble(ops: List[u16]) -> string {
    var sb = strbuf()
    for op in ops {
        sb.push_byte(u8.truncate(op >> 8))
        sb.push_byte(u8.truncate(op))
    }
    return sb.into_string()
}

fn selftest() {
    // Draws the ten digits along a row, then tests BCD, loads, a
    // subroutine, a carry, a borrow, a shift and a random byte.
    var ops = List[u16]()
    ops.push(0x00E0)   // 200 CLS
    ops.push(0x6000)   // 202 V0 = 0, the x position
    ops.push(0x6100)   // 204 V1 = 0, the digit
    ops.push(0x6205)   // 206 V2 = 5, the y position
    ops.push(0xF129)   // 208 I = sprite of V1          <- loop
    ops.push(0xD025)   // 20A draw 5 rows at (V0, V2)
    ops.push(0x7006)   // 20C V0 += 6
    ops.push(0x7101)   // 20E V1 += 1
    ops.push(0x310A)   // 210 skip if V1 == 10
    ops.push(0x1208)   // 212 jump loop
    ops.push(0x63EA)   // 214 V3 = 234
    ops.push(0xA300)   // 216 I = 0x300
    ops.push(0xF333)   // 218 BCD of V3 at I
    ops.push(0xF265)   // 21A V0..V2 = mem[I..]  -> 2 3 4
    ops.push(0x2230)   // 21C call 0x230
    ops.push(0x7401)   // 21E V4 += 1 (after the return)
    ops.push(0x6AFF)   // 220 VA = 255
    ops.push(0x6B02)   // 222 VB = 2
    ops.push(0x8AB4)   // 224 VA += VB -> 01, VF = 1
    ops.push(0x8AB5)   // 226 VA -= VB -> FF, VF = 0 (borrow)
    ops.push(0x8B0E)   // 228 VB <<= 1 -> 04, VF = 0
    ops.push(0xCC0F)   // 22A VC = random & 0F
    ops.push(0xF515)   // 22C delay timer = V5 (0)
    ops.push(0x122E)   // 22E jump to self: done
    ops.push(0x7401)   // 230 V4 += 1 (the subroutine)
    ops.push(0x00EE)   // 232 return
    var m = new_machine(7)
    m.load(assemble(ops))
    let ran = m.run(10000)
    print(m.screen())
    print(m.registers())
    print(f"halted after {ran} instructions: {m.halted}")
}

fn main() -> Result[(), Error] {
    let args = os.args()
    if args.len() >= 2 && (args.get(1) or "") == "selftest" {
        selftest()
        return Ok(())
    }
    if args.len() < 2 {
        eprint("usage: chip8 ROM [CYCLES] | chip8 selftest")
        os.exit(2)
    }
    let rom = os.read_file(args.get(1) or "")?
    var cycles = 2000
    if args.len() >= 3 { cycles = strings.parse_int(args.get(2) or "") or 2000 }
    var m = new_machine(random.entropy())
    m.load(rom)
    let ran = m.run(cycles)
    print(m.screen())
    print(m.registers())
    print(f"ran {ran} instructions")
    return Ok(())
}
