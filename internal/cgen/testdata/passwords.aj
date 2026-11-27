// passwords: BLAKE2, Argon2, scrypt, bcrypt and the password package,
// driven by a file of requests, for the test that checks them against
// Python's hashlib, argon2-cffi, bcrypt and passlib and against
// openssl(1).
//
//   passwords FILE
//
// Each line of FILE is a request, its fields separated by spaces and
// every byte string in hex, `-` standing for the empty one. One line is
// printed for each:
//
//   blake2b SIZE KEY SALT PERSON DATA        the digest in hex; blake2s likewise
//   argon2 KIND T M P SIZE PASSWORD SALT SECRET DATA
//                                            the tag in hex; KIND is d, i or id
//   scrypt N R P SIZE PASSWORD SALT          the key in hex
//   bcrypt COST PASSWORD SALT                the 60 characters of a $2b$ hash
//   verify PASSWORD ENCODED                  true or false
//   hash M T P PASSWORD                      a stored string from password.hash_with
//
// An error is printed as `error: ` and its message. Each BLAKE2 digest
// is computed at once and in pieces, each Argon2 tag with its lanes in
// tasks and in turn, and the program fails unless the two agree.
import "argon2"
import "bcrypt"
import "blake2"
import "hex"
import "os"
import "password"
import "scrypt"
import "strings"

struct Problem {
    why: string
}

fn problem[T](why: own string) -> Result[T, Problem] {
    return Err(Problem{ why: why })
}

fn bytes(field: string) -> Result[string, Problem] {
    if field == "-" { return Ok("") }
    return Ok(hex.decode(field) or return problem(f"not hex: {field}"))
}

fn number(field: string) -> Result[size, Problem] {
    let n = strings.parse_int(field) or return problem(f"not a number: {field}")
    if n < 0 { return problem(f"a negative number: {field}") }
    return Ok(size(n))
}

fn blake(wide: bool, f: List[string]) -> Result[string, Problem] {
    if f.len() != 6 { return problem("blake2 takes SIZE KEY SALT PERSON DATA") }
    let p = blake2.Params{ size: number(f[1])?, key: bytes(f[2])?, salt: bytes(f[3])?, person: bytes(f[4])? }
    let data = bytes(f[5])?
    if wide {
        mut whole = match blake2.new_b_with(p) {
            Ok(h)  => h
            Err(e) => return Ok("error: " + e.message())
        }
        mut pieces = whole.copy()
        whole.update(data)
        mut at: size = 0
        mut step: size = 1
        while at < data.len() {
            let end = if at + step > data.len() { data.len() } else { at + step }
            pieces.update(data[at..end])
            at = end
            step = step * 7 % 131 + 1
        }
        if pieces.sum() != whole.sum() { return problem("blake2b: hashing in pieces gave another digest") }
        return Ok(whole.hex_sum())
    }
    mut whole = match blake2.new_s_with(p) {
        Ok(h)  => h
        Err(e) => return Ok("error: " + e.message())
    }
    mut pieces = whole.copy()
    whole.update(data)
    mut at: size = 0
    mut step: size = 1
    while at < data.len() {
        let end = if at + step > data.len() { data.len() } else { at + step }
        pieces.update(data[at..end])
        at = end
        step = step * 7 % 131 + 1
    }
    if pieces.sum() != whole.sum() { return problem("blake2s: hashing in pieces gave another digest") }
    return Ok(whole.hex_sum())
}

fn argon(f: List[string]) -> Result[string, Problem] {
    if f.len() != 10 { return problem("argon2 takes KIND T M P SIZE PASSWORD SALT SECRET DATA") }
    let kind = match f[1] {
        "d"  => argon2.Kind.D
        "i"  => argon2.Kind.I
        "id" => argon2.Kind.Id
        _    => return problem(f"not a kind of Argon2: {f[1]}")
    }
    mut p = argon2.params(kind, number(f[2])?, number(f[3])?, number(f[4])?)
    p.secret = bytes(f[8])?
    p.data = bytes(f[9])?
    let n = number(f[5])?
    let pw = bytes(f[6])?
    let salt = bytes(f[7])?
    let tag = match argon2.derive(p, pw, salt, n) {
        Ok(tag) => tag
        Err(e)  => return Ok("error: " + e.message())
    }
    p.tasks = false
    let again = match argon2.derive(p, pw, salt, n) {
        Ok(tag) => tag
        Err(e)  => return Ok("error: " + e.message())
    }
    if again != tag { return problem("argon2: the lanes in tasks and in turn gave two tags") }
    return Ok(hex.encode(tag))
}

fn answer(line: string) -> Result[string, Problem] {
    let f = strings.split(line, " ")
    return match f[0] {
        "blake2b" => blake(true, f)
        "blake2s" => blake(false, f)
        "argon2"  => argon(f)
        "scrypt"  => {
            if f.len() != 7 { return problem("scrypt takes N R P SIZE PASSWORD SALT") }
            match scrypt.derive(bytes(f[5])?, bytes(f[6])?, number(f[1])?, number(f[2])?, number(f[3])?, number(f[4])?) {
                Ok(key) => Ok(hex.encode(key))
                Err(e)  => Ok("error: " + e.message())
            }
        }
        "bcrypt"  => {
            if f.len() != 4 { return problem("bcrypt takes COST PASSWORD SALT") }
            match bcrypt.hash_with_salt(bytes(f[2])?, number(f[1])?, bytes(f[3])?) {
                Ok(encoded) => Ok(encoded)
                Err(e)      => Ok("error: " + e.message())
            }
        }
        "verify"  => {
            if f.len() != 3 { return problem("verify takes PASSWORD ENCODED") }
            match password.verify(bytes(f[1])?, f[2]) {
                Ok(same) => Ok(f"{same}")
                Err(e)   => Ok("error: " + e.message())
            }
        }
        "hash"    => {
            if f.len() != 5 { return problem("hash takes M T P PASSWORD") }
            let p = password.Params{ memory_kib: number(f[1])?, time: number(f[2])?, parallelism: number(f[3])?, salt_size: 16, hash_size: 32 }
            match password.hash_with(bytes(f[4])?, p) {
                Ok(encoded) => Ok(encoded)
                Err(e)      => Ok("error: " + e.message())
            }
        }
        _         => problem(f"not a request: {f[0]}")
    }
}

fn run(args: List[string]) -> Result[(), Problem] {
    if args.len() != 2 { return problem("usage: passwords FILE") }
    let text = match os.read_file(args[1]) {
        Ok(t)  => t
        Err(e) => return problem(e.message())
    }
    for line in strings.split(text, "\n") {
        if line.len() == 0 { continue }
        print(answer(line)?)
    }
    return Ok(())
}

fn main() {
    match run(os.args()) {
        Ok(_)  => { }
        Err(e) => {
            eprint(f"passwords: {e.why}")
            os.exit(1)
        }
    }
}
