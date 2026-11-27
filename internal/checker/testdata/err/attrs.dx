// The set of attributes is closed, and each stands before what it
// says something about.
@bogus fn a() -> int { return 1 }                   // ERROR "unknown attribute @bogus; the attributes are @inline, @noinline, @cold"

@inline @noinline fn b() -> int { return 2 }        // ERROR "@inline and @noinline ask for opposite things; keep one"

@inline @cold fn c() -> int { return 3 }            // ERROR "@inline and @cold ask for opposite things"

@noinline @noinline fn d() -> int { return 4 }      // ERROR "@noinline is written twice; remove one"

@noinline struct S { n: int }                       // ERROR "@noinline belongs before a function, not before a struct; remove it"

@nonexhaustive fn e() -> int { return 5 }           // ERROR "@nonexhaustive belongs before an enum, not before a function"

@cold @noinline fn f() -> int { return 6 }

fn main() {
    let s = S{ n: 0 }
    print(f"{a() + b() + c() + d() + e() + f() + s.n}")
}
