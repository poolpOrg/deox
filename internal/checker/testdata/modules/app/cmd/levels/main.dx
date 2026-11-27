import "example.com/lib/util"

fn open(l: util.Level) -> int {
    return match l {
        Low => 0
        _   => 1
    }
}

fn closed(l: util.Level) -> int {
    return match l {
        Low  => 0
        High => 1
    }
}

fn nested(l: Option[util.Level]) -> int {
    return match l {
        Some(Low)  => 0
        Some(High) => 1
        None       => 2
    }
}

fn nested_open(l: Option[util.Level]) -> int {
    return match l {
        Some(Low) => 0
        Some(_)   => 1
        None      => 2
    }
}

fn main() {
    print(f"{open(util.Level.Low)} {closed(util.Level.High)} {nested(None)} {nested_open(None)} {util.rank(util.Level.Low)}")
}

fn ordinals(l: util.Level) -> int {
    let known = util.Level.count()
    let back = util.Level.from_ordinal(0)
    return int(l) + int(util.code(l))
}
