fn longest(words: List[string]) -> string {
    var best = ""
    for w in words {
        if w.len() > best.len() {
            best = w
        }
    }
    return best
}

fn main() {
    var words = List[string]()
    words.push("borrow")
    words.push("own")
    print(longest(words))
}
