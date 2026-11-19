// asm: an assembler and a virtual machine for a small register machine.
//
//   asm run FILE.s    assemble the file and run it
//   asm dis FILE.s    assemble the file and print it disassembled
//   asm selftest      run programs written below, and some that must fail
//
// The machine has eight 32-bit registers r0..r7, 1024 words of memory,
// a stack of 64 words shared by call/ret and push/pop, and two flags
// set by cmp. Arithmetic wraps at 32 bits and compares are unsigned.
// An instruction is four bytes: the opcode, two 4-bit register numbers,
// and a 16-bit big-endian immediate, sign-extended by li and addi and
// an instruction index for jumps and calls.
//
//   halt   li r, n   addi r, n   mov r, s   add r, s   sub r, s   mul r, s
//   div r, s   cmp r, s   jmp L   jne L   jlt L   jge L   call L   ret
//   push r   pop r   print r   load r, s (r = mem[s])   store r, s
//
// A label is `name:`, a comment starts with `;`. The assembler makes
// two passes, one to place the labels and one to encode. What the
// machine cannot do (divide by zero, leave its memory, its stack or
// its program, run past the step limit) stops it with an error.
import "os"
import "strings"

enum Shape {
    Bare
    Reg
    RegReg
    RegImm
    Target
}

// The instructions; the opcode of each is its ordinal.
enum Op {
    Halt
    Li
    Addi
    Mov
    Add
    Sub
    Mul
    Div
    Cmp
    Jmp
    Jne
    Jlt
    Jge
    Call
    Ret
    Push
    Pop
    Load
    Store
    Print
}

// spec gives the mnemonic and the operand shape of an instruction.
fn spec(op: Op) -> (string, Shape) {
    return match op {
        Halt  => ("halt", Shape.Bare)
        Li    => ("li", Shape.RegImm)
        Addi  => ("addi", Shape.RegImm)
        Mov   => ("mov", Shape.RegReg)
        Add   => ("add", Shape.RegReg)
        Sub   => ("sub", Shape.RegReg)
        Mul   => ("mul", Shape.RegReg)
        Div   => ("div", Shape.RegReg)
        Cmp   => ("cmp", Shape.RegReg)
        Jmp   => ("jmp", Shape.Target)
        Jne   => ("jne", Shape.Target)
        Jlt   => ("jlt", Shape.Target)
        Jge   => ("jge", Shape.Target)
        Call  => ("call", Shape.Target)
        Ret   => ("ret", Shape.Bare)
        Push  => ("push", Shape.Reg)
        Pop   => ("pop", Shape.Reg)
        Load  => ("load", Shape.RegReg)
        Store => ("store", Shape.RegReg)
        Print => ("print", Shape.Reg)
    }
}

struct AsmError {
    line: int
    msg: string
}

fn (e: AsmError) message() -> string {
    return f"line {e.line}: {e.msg}"
}

fn fail[T](line: int, msg: own string) -> Result[T, AsmError] {
    return Err(AsmError{ line: line, msg: msg })
}

// A source line that holds an instruction, split into words.
struct Line {
    number: int
    words: List[string]
}

// first_pass strips comments, records each label with the index of
// the instruction it precedes, and keeps the instructions.
fn first_pass(source: string, labels: inout Map[string, size]) -> Result[List[Line], AsmError] {
    var lines = List[Line]()
    var number = 0
    for raw in strings.split(source, "\n") {
        number += 1
        var text = raw.copy()
        if let Some(at) = strings.index(text, ";") { text = text[..at].copy() }
        var words = List[string]()
        let spaced = strings.replace(text, ",", " ")
        for w in strings.fields(spaced) {
            if words.len() == 0 && strings.ends_with(w, ":") {
                let name = w[..w.len() - 1].copy()
                if name.len() == 0 { return fail(number, "empty label") }
                if labels.contains(name) { return fail(number, f"label {name} defined twice") }
                labels.insert(name, lines.len())
            } else {
                words.push(w)
            }
        }
        if words.len() > 0 { lines.push(Line{ number: number, words: words }) }
    }
    return Ok(lines)
}

fn register(line: Line, at: size) -> Result[u8, AsmError] {
    let w = line.words.get(at) or ""
    if w.len() == 2 && w[0] == 'r' && w[1] >= '0' && w[1] <= '7' { return Ok(w[1] - '0') }
    return fail(line.number, f"expected a register r0..r7, found {w}")
}

fn immediate(line: Line, at: size) -> Result[u16, AsmError] {
    let w = line.words.get(at) or ""
    let n = strings.parse_int(w) or return fail(line.number, f"expected a number, found {w}")
    if n < -32768 || n > 32767 { return fail(line.number, f"immediate {n} does not fit in 16 bits") }
    return Ok(u16.truncate(n))
}

fn target(line: Line, labels: Map[string, size], count: size) -> Result[u16, AsmError] {
    let w = line.words.get(1) or ""
    let at = match strings.parse_int(w) {
        Some(n) => {
            if n < 0 || n >= int(count) { return fail(line.number, f"target {n} is outside the program") }
            size(n)
        }
        None    => labels.get(w) or return fail(line.number, f"undefined label {w}")
    }
    return Ok(u16(at))
}

/// Assembles a program into four bytes per instruction.
fn assemble(source: string) -> Result[string, AsmError] {
    var labels = Map[string, size]()
    let lines = first_pass(source, &labels)?
    if lines.len() > 65535 { return fail(0, "program too long") }
    var code = strbuf()
    for line in lines {
        let name = line.words.get(0) or ""
        var found: Option[(u8, Shape)] = None
        for i in 0..Op.count() {
            let op = Op.from_ordinal(i) or break
            let (mnemonic, shape) = spec(op)
            if mnemonic == name { found = Some((u8(op), shape)) }
        }
        let (opcode, shape) = found or return fail(line.number, f"unknown instruction {name}")
        let want: size = match shape {
            Bare            => 0
            Reg | Target    => 1
            RegReg | RegImm => 2
        }
        if line.words.len() - 1 != want { return fail(line.number, f"{name} takes {want} operands") }
        var a: u8 = 0
        var b: u8 = 0
        var imm: u16 = 0
        match shape {
            Bare   => { }
            Reg    => { a = register(line, 1)? }
            RegReg => { a = register(line, 1)?; b = register(line, 2)? }
            RegImm => { a = register(line, 1)?; imm = immediate(line, 2)? }
            Target => { imm = target(line, labels, lines.len())? }
        }
        code.push_byte(opcode)
        code.push_byte(a << 4 | b)
        code.push_byte(u8.truncate(imm >> 8))
        code.push_byte(u8.truncate(imm))
    }
    return Ok(code.into_string())
}

// A decoded instruction; `text` is its assembly.
struct Ins {
    op: Op
    a: size
    b: size
    imm: u16
    text: string
}

fn decode(code: string, pc: size) -> Result[Ins, string] {
    let at = pc * 4
    if at + 4 > code.len() { return Err("ran off the end of the program") }
    let op = Op.from_ordinal(code[at]) or return Err(f"invalid opcode {code[at]:02x}")
    let (name, shape) = spec(op)
    let a = size(code[at + 1] >> 4)
    let b = size(code[at + 1] & 0x0F)
    let imm = u16(code[at + 2]) << 8 | u16(code[at + 3])
    if a > 7 || b > 7 { return Err(f"invalid register in {code[at + 1]:02x}") }
    let text = match shape {
        Bare   => name
        Reg    => f"{name} r{a}"
        RegReg => f"{name} r{a}, r{b}"
        RegImm => f"{name} r{a}, {i16.truncate(imm)}"
        Target => f"{name} {imm}"
    }
    return Ok(Ins{ op: op, a: a, b: b, imm: imm, text: text })
}

fn disassemble(code: string) -> string {
    var out = strbuf()
    for pc in 0..code.len() / 4 {
        let at = pc * 4
        let text = match decode(code, pc) {
            Ok(ins)  => ins.text.copy()
            Err(why) => f"?? {why}"
        }
        out.push(f"{pc:04}  {code[at]:02x} {code[at + 1]:02x} {code[at + 2]:02x} {code[at + 3]:02x}  {text}\n")
    }
    return out.into_string()
}

struct Machine {
    code: string
    reg: [8]u32
    mem: [1024]u32
    stack: [64]u32
    sp: size
    pc: size
    equal: bool
    below: bool
    halted: bool
    printed: List[string]
}

fn machine(code: string) -> Machine {
    return Machine{ code: code.copy(), reg: [8]u32{}, mem: [1024]u32{}, stack: [64]u32{}, sp: 0, pc: 0, equal: false, below: false, halted: false, printed: List[string]() }
}

fn (m: inout Machine) push(v: u32) -> Result[(), string] {
    if m.sp >= 64 { return Err("stack overflow") }
    m.stack[m.sp] = v
    m.sp += 1
    return Ok(())
}

fn (m: inout Machine) pop() -> Result[u32, string] {
    if m.sp == 0 { return Err("stack underflow") }
    m.sp -= 1
    return Ok(m.stack[m.sp])
}

fn address(v: u32) -> Result[size, string] {
    if v >= 1024 { return Err(f"address {v} is outside memory") }
    return Ok(size(v))
}

// step runs one instruction. The registers are u32 and every result
// is reduced to 32 bits the way the machine does it, never by a trap.
fn (m: inout Machine) step() -> Result[(), string] {
    let ins = decode(m.code, m.pc)?
    let x = m.reg[ins.a]
    let y = m.reg[ins.b]
    var next = m.pc + 1
    match ins.op {
        Halt  => { m.halted = true }
        Li    => { m.reg[ins.a] = u32.truncate(i16.truncate(ins.imm)) }
        Addi  => { m.reg[ins.a] = u32.wrapping_add(x, u32.truncate(i16.truncate(ins.imm))) }
        Mov   => { m.reg[ins.a] = y }
        Add   => { m.reg[ins.a] = u32.wrapping_add(x, y) }
        Sub   => { m.reg[ins.a] = u32.wrapping_sub(x, y) }
        Mul   => { m.reg[ins.a] = u32.wrapping_mul(x, y) }
        Div   => { if y == 0 { return Err("division by zero") }; m.reg[ins.a] = x / y }
        Cmp   => { m.equal = x == y; m.below = x < y }
        Jmp   => { next = size(ins.imm) }
        Jne   => { if !m.equal { next = size(ins.imm) } }
        Jlt   => { if m.below { next = size(ins.imm) } }
        Jge   => { if !m.below { next = size(ins.imm) } }
        Call  => { m.push(u32(next))?; next = size(ins.imm) }
        Ret   => { next = size(m.pop()?) }
        Push  => { m.push(x)? }
        Pop   => { m.reg[ins.a] = m.pop()? }
        Load  => { m.reg[ins.a] = m.mem[address(y)?] }
        Store => { m.mem[address(y)?] = x }
        Print => { m.printed.push(f"{x}") }
    }
    m.pc = next
    return Ok(())
}

/// Runs until halt and returns the number of steps taken; an error
/// says where the machine stopped and why.
fn (m: inout Machine) run(limit: int) -> Result[int, string] {
    var steps = 0
    while !m.halted {
        if steps >= limit { return Err(f"vm error at {m.pc:04}: step limit of {limit} reached") }
        if let Err(why) = m.step() { return Err(f"vm error at {m.pc:04}: {why}") }
        steps += 1
    }
    return Ok(steps)
}

let sum_source = r"; the sum of 1..100
        li   r0, 0          ; the sum
        li   r1, 1          ; i
        li   r2, 100
loop:   add  r0, r1
        addi r1, 1
        cmp  r2, r1
        jge  loop           ; while 100 >= i
        print r0
        halt"

let fact_source = r"; 10! and 13! by recursion; 13! does not fit in 32 bits
        li   r0, 10
        call fact
        print r1
        li   r0, 13
        call fact
        print r1
        halt
fact:   li   r1, 1          ; r1 = r0!
        li   r2, 2
        cmp  r0, r2
        jlt  done
        push r0
        addi r0, -1
        call fact
        pop  r0
        mul  r1, r0
done:   ret"

let sieve_source = r"; the primes below 100, sieved in memory
        li   r7, 100
        li   r6, 0
        li   r5, 1
        li   r1, 2          ; the candidate
next:   cmp  r1, r7
        jge  done
        load r2, r1
        cmp  r2, r6
        jne  skip           ; marked: composite
        print r1
        mov  r4, r1
        mul  r4, r1         ; the first multiple not yet marked
mark:   cmp  r4, r7
        jge  skip
        store r5, r4
        add  r4, r1
        jmp  mark
skip:   addi r1, 1
        jmp  next
done:   halt"

// execute assembles and runs a program and says what happened.
fn execute(source: string, limit: int) -> string {
    let code = match assemble(source) {
        Ok(c)  => c
        Err(e) => return f"assembly error: {e.message()}"
    }
    var m = machine(code)
    let outcome = match m.run(limit) {
        Ok(steps) => f"halted after {steps} steps"
        Err(why)  => why
    }
    return f"{strings.join(m.printed, " ")} [{outcome}]"
}

fn selftest() {
    print(disassemble(assemble(sum_source) or ""))
    print(f"sum: {execute(sum_source, 10000)}")
    print(f"factorial: {execute(fact_source, 10000)}")
    print(f"sieve: {execute(sieve_source, 10000)}")
    print(f"wrap: {execute("li r0, 0\naddi r0, -1\nprint r0\nli r1, 2\nadd r0, r1\nprint r0\nhalt", 100)}")
    let bad = [
        "li r0, 1\nfrob r0\nhalt",
        "li r0, 1\n\n; a comment\njmp nowhere",
        "li r8, 1",
        "li r0, 70000",
        "a: halt\na: halt",
        "add r0",
        "jmp 9",
        "li r0, 7\nli r1, 0\nprint r0\ndiv r0, r1\nhalt",
        "spin: addi r0, 1\njmp spin",
        "li r0, 1\nret",
        "down: call down",
        "li r0, 5\nli r1, 1024\nstore r0, r1\nhalt",
        "li r0, 1\nprint r0",
    ]
    for source in bad { print(f"{strings.replace(source, "\n", " / ")} => {execute(source, 1000)}") }
    // Bytes no assembler produced: an opcode and a register that do not exist.
    for raw in ["\x01\x00\x00\x2a\xff\x00\x00\x00", "\x12\x90\x00\x00"] {
        var m = machine(raw)
        if let Err(why) = m.run(10) { print(why) }
        print(disassemble(raw))
    }
}

fn main() -> Result[(), Error] {
    let args = os.args()
    let cmd = (args.get(1) or "").copy()
    if cmd == "selftest" && args.len() == 2 { selftest(); return Ok(()) }
    if (cmd != "run" && cmd != "dis") || args.len() != 3 {
        eprint("usage: asm run FILE.s | asm dis FILE.s | asm selftest")
        os.exit(2)
    }
    let name = args.get(2) or ""
    let code = assemble(os.read_file(name).wrap(f"reading {name}")?).wrap(name)?
    if cmd == "dis" { os.stdout().write(disassemble(code))?; return Ok(()) }
    var m = machine(code)
    let outcome = m.run(10_000_000)
    for line in m.printed { print(line) }
    if let Err(why) = outcome { eprint(f"asm: {why}"); os.exit(1) }
    return Ok(())
}
