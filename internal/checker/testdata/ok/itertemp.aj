// LLVM backend: words taken from strings.fields() over a temporary
// string dangle once the temporary is gone; the C backend keeps them.
import "strings"

fn words_of(line: string) -> List[string] {
    var words = List[string]()
    for w in strings.fields(strings.replace(line, ",", " ")) { words.push(w) }
    return words
}

fn main() {
    var all = List[List[string]]()
    for line in strings.split("li r0, 1\nfrob r0\nhalt", "\n") { all.push(words_of(line)) }
    for words in all { print(strings.join(words, "|")) }
}
