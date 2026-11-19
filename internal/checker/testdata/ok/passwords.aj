// Passwords and the functions under them: BLAKE2, Argon2, scrypt,
// bcrypt, the password package reading stored strings that other
// libraries made, and the wiping of a buffer. The expected output is
// Python's hashlib, argon2-cffi, bcrypt and passlib and openssl's, as
// scripts/hashgen/mkwant_passwords.py prints it, not this code's: the
// stored strings below were made by those libraries. Every cost is
// small, so that the whole runs in a few milliseconds.
import "argon2"
import "bcrypt"
import "blake2"
import "hex"
import "password"
import "scrypt"
import "strings"
import "subtle"

fn why[T](r: Result[T, password.Error]) -> string {
    return match r {
        Ok(_)  => "no error"
        Err(e) => e.message()
    }
}

fn main() {
    let msg = "The quick brown fox jumps over the lazy dog"
    print(f"blake2b {blake2.hex_sum_b(msg)}")
    print(f"blake2b-256 {blake2.hex_sum_b256(msg)}")
    print(f"blake2s {blake2.hex_sum_s(msg)}")
    let p = blake2.Params{ size: 24, key: "a key", salt: "a salt", person: "passwords.aj" }
    match blake2.new_b_with(p) {
        Ok(h)  => {
            var b = h
            b.update(msg[..10])
            b.update(msg[10..])
            print(f"blake2b-keyed {b.hex_sum()}")
        }
        Err(e) => print(e.message())
    }
    match blake2.new_s_with(blake2.Params{ size: 16, key: "a key", salt: "a salt", person: "aj" }) {
        Ok(h)  => {
            var s = h
            s.update(msg)
            print(f"blake2s-keyed {s.hex_sum()}")
        }
        Err(e) => print(e.message())
    }
    match blake2.new_b(65) {
        Ok(_)  => print("a digest of 65 bytes")
        Err(e) => print(e.message())
    }

    // The test vectors of RFC 9106, section 5.
    let kinds = [argon2.Kind.Id, argon2.Kind.I, argon2.Kind.D]
    for kind in kinds {
        var a = argon2.params(kind, 3, 32, 4)
        a.secret = strings.repeat("\x03", 8)
        a.data = strings.repeat("\x04", 12)
        match argon2.derive(a, strings.repeat("\x01", 32), strings.repeat("\x02", 16), 32) {
            Ok(tag) => print(f"{kind.name()} {hex.encode(tag)}")
            Err(e)  => print(e.message())
        }
    }
    // Three lanes by three tasks, and one after the other.
    var a = argon2.params(argon2.Kind.Id, 2, 100, 3)
    let tasks = argon2.derive(a, "password", "0123456789abcdef", 40) or ""
    a.tasks = false
    let turns = argon2.derive(a, "password", "0123456789abcdef", 40) or "?"
    print(f"argon2id {hex.encode(tasks)} {tasks == turns}")
    match argon2.id("password", "0123456789abcdef", 1, 7, 1, 32) {
        Ok(_)  => print("7 KiB")
        Err(e) => print(e.message())
    }

    print(f"scrypt {hex.encode(scrypt.derive("password", "NaCl", 1024, 8, 1, 32) or "")}")
    print(f"scrypt {hex.encode(scrypt.derive("pleaseletmein", "SodiumChloride", 16, 2, 3, 20) or "")}")
    match scrypt.derive("password", "NaCl", 1000, 8, 1, 32) {
        Ok(_)  => print("N = 1000")
        Err(e) => print(e.message())
    }

    let hashed = bcrypt.hash_with_salt("password", 4, "0123456789abcdef") or ""
    print(f"bcrypt {hashed} {bcrypt.verify("password", hashed) or false} {bcrypt.verify("Password", hashed) or true}")
    match bcrypt.hash(strings.repeat("p", 73), 4) {
        Ok(_)  => print("73 bytes")
        Err(e) => print(e.message())
    }

    // Stored strings made by argon2-cffi, passlib and the Python
    // bcrypt package.
    let pw = "correct horse battery staple"
    let stored = [
        "$argon2id$v=19$m=64,t=2,p=2$MDEyMzQ1Njc4OWFiY2RlZg$ZU7BdSwuAT2NJbDWfJmIGFAdzu32uX5r6jw2TuRMaj4",
        "$argon2i$v=19$m=37,t=1,p=1$MDEyMzQ1Njc$0l6m/1IFHIers8h3rDPsFQ",
        "$argon2d$v=19$m=32,t=3,p=4$MDEyMzQ1Njc4OWFiY2RlZg$w0Sd8wwu3P6i+u12XML+T95UZbLt/pA1",
        "$scrypt$ln=4,r=8,p=1$MDEyMzQ1Njc4OWFiY2RlZg$0Pz6RuN9WCY6OfE3FYH5Myx0JqvNjul84VbFyWLBf4g",
        "$2a$05$KBCwKxOzLha2MUDgW0PjXeqpiWLd8vAgzynRwMuRLijYkvm7iSsD2",
        "$2y$04$XkTiW0HfMRe1LhSyKxGvK.IjtY86cmd4gzvs3cO3iWHYh3RomLTRq",
        "$pbkdf2-sha256$29$MDEyMzQ1Njc4OWFiY2RlZg$jDl5jUazUM3O/2b56OMIN3OFwUcyF2eu/6dUEcy/5fQ",
        "$pbkdf2-sha512$7$MDEyMzQ$YF94TkIlwhAWmq01iWIbTPE.YbcT/BY87tC1zZhKTtAtr5XjAZ4YrIJFj9d5KExfVLSZKzvIoK.IcSf3y7yM7Q",
    ]
    for s in stored {
        let right = password.verify(pw, s) or false
        let wrong = password.verify(pw + "!", s) or true
        print(f"verify {s} {right} {wrong} {password.needs_rehash(s, password.defaults())}")
    }
    // What a stored string may not ask for, and what is not one.
    let tail = "$MDEyMzQ1Njc4OWFiY2RlZg$ZU7BdSwuAT2NJbDWfJmIGFAdzu32uX5r6jw2TuRMaj4"
    print(why(password.verify(pw, "$argon2id$v=19$m=4194304,t=2,p=2" + tail)))
    print(why(password.verify(pw, "$2b$31$KBCwKxOzLha2MUDgW0PjXeqpiWLd8vAgzynRwMuRLijYkvm7iSsD2")))
    print(why(password.verify(pw, "$argon2id$v=19$m=64,t=2,p=2,p=2" + tail)))
    print(why(password.verify(pw, "$argon2id$v=16$m=64,t=2,p=2" + tail)))
    print(why(password.verify(pw, "$1$salt$hash")))
    print(why(password.verify(pw, "$argon2id$v=19$m=64,t=2,p=2" + tail + "$")))

    // A string of this program's own, under a random salt.
    let small = password.Params{ memory_kib: 64, time: 1, parallelism: 2, salt_size: 16, hash_size: 32 }
    let mine = password.hash_with(pw, small) or ""
    let ok = password.verify(pw, mine) or false
    let bad = password.verify("another", mine) or true
    print(f"{mine[..28]} {mine.len()} {ok} {bad} {password.needs_rehash(mine, small)} {password.needs_rehash(mine, password.defaults())}")

    // A key that has served is zeros.
    var key = [32]u8{}
    for i in 0..key.len() { key[i] = u8.truncate(i + 1) }
    var words = List[u64]()
    for i in 0..size(100) { words.push(u64(i) + 1) }
    var text = strbuf()
    text.push(pw)
    subtle.wipe(&key)
    subtle.wipe_list(&words)
    subtle.wipe_strbuf(&text)
    var sums: [3]u64 = [0, 0, 0]
    for b in key { sums[0] += u64(b) }
    for w in words { sums[1] += w }
    for i in 0..text.len() { sums[2] += u64(text.get(i) or 1) }
    print(f"wiped {sums[0]} {sums[1]} {sums[2]}")
}
