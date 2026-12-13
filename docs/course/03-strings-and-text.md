# 3. Strings and text

A `string` is text: a run of bytes. This chapter measures strings,
looks at their bytes, cuts them up and builds new ones. The package
`strings` of the standard library has the functions that the string
itself does not. The tutorial's chapter
[8](../tutorial/08-collections.md) tells the full story.

## A worked example

```dx file=code/03_names.dx
import "strings"

/// initials returns the first letter of each word, in capitals.
fn initials(name: string) -> string {
    let mut out = ""
    for word in strings.fields(name) { out.push(strings.to_upper(word[0..1])) }
    return out
}

/// count_of counts how many times the byte c is in s.
fn count_of(s: string, c: u8) -> int {
    let mut n = 0
    for i in 0..s.len() {
        if s[i] == c { n += 1 }
    }
    return n
}

fn main() {
    let name = "grace brewster hopper"
    println(f"{name} is {name.len()} bytes long, with {count_of(name, 'r')} r's")
    println(f"initials: {initials(name)}")
    println(f"the first word is {name[0..5]}")
    println(strings.to_upper(name) + "!")
}
```

- `import "strings"` makes the package's functions available:
  `strings.to_upper(s)`, `strings.fields(s)`, and others.
- `s.len()` is the length of a string in bytes. A letter of the
  English alphabet is one byte; an accented letter is more.
- `s[i]` is the byte at position `i`, counting from 0. It is a number,
  a `u8`, and `'r'`, in single quotes, is the number of the letter r.
- `name[0..5]` is a part of the string: from position 0 up to, and not
  including, position 5.
- `strings.fields(name)` gives the words of a string, cut at its
  spaces, one after the other in a `for`.
- `let mut out = ""` starts with an empty string, and `out.push(s)`
  adds a string to its end.
- `a + b` puts two strings together into a new one.

Built and run, it prints:

```text output=code/03_names.dx
grace brewster hopper is 21 bytes long, with 4 r's
initials: GBH
the first word is grace
GRACE BREWSTER HOPPER!
```

## Exercises

### Exercise 1: shout

Write `shout`, which returns its string in capitals with an
exclamation mark after it: `shout("hello")` is `"HELLO!"`.

```dx exercise=code/03_shout
import "strings"

/// shout returns s in capitals, with an exclamation mark after it.
fn shout(s: string) -> string {
    panic("todo: shout")
}
```

The tests:

```dx file=code/03_shout/shout_test.dx
@test fn shouts_a_word() => assert(shout("hello") == "HELLO!", shout("hello"))

@test fn shouts_a_sentence() => assert(shout("mind the gap") == "MIND THE GAP!", shout("mind the gap"))

@test fn capitals_stay_capitals() => assert(shout("Stop") == "STOP!", shout("Stop"))
```

### Exercise 2: vowels

Write `vowels`, which counts the vowels of a string: the letters a, e,
i, o and u, small or capital. Look at each byte in turn, as `count_of`
does above.

```dx exercise=code/03_vowels
/// vowels counts the letters a, e, i, o and u in s, small or capital.
fn vowels(s: string) -> int {
    panic("todo: vowels")
}
```

The tests:

```dx file=code/03_vowels/vowels_test.dx
@test fn counts_small_vowels() => assert(vowels("education") == 5, f"{vowels("education")}")

@test fn counts_capital_vowels() {
    assert(vowels("AEIOU and sometimes y") == 10, f"{vowels("AEIOU and sometimes y")}")
}

@test fn a_word_without_vowels_has_none() => assert(vowels("rhythm") == 0, f"{vowels("rhythm")}")

@test fn the_empty_string_has_none() => assert(vowels("") == 0, f"{vowels("")}")
```

### Exercise 3: palindrome

A palindrome reads the same from both ends: "level", "noon". Write
`is_palindrome`, which says whether a string is one. A capital letter
and its small one count as the same, so "Racecar" is one too:
`strings.to_lower(s)` gives the string in small letters.

Compare the first byte with the last, the second with the one before
the last, and so on to the middle.

```dx exercise=code/03_palindrome
import "strings"

/// is_palindrome says whether s reads the same from both ends, taking a
/// capital letter and its small one as the same.
fn is_palindrome(s: string) -> bool {
    panic("todo: is_palindrome")
}
```

The tests:

```dx file=code/03_palindrome/palindrome_test.dx
@test fn a_palindrome_is_one() {
    assert(is_palindrome("level"), "level")
    assert(is_palindrome("noon"), "noon")
}

@test fn capitals_do_not_matter() => assert(is_palindrome("Racecar"), "Racecar")

@test fn another_word_is_not() {
    assert(!is_palindrome("lever"), "lever")
    assert(!is_palindrome("deox"), "deox")
}

@test fn one_letter_and_none_are() {
    assert(is_palindrome("x"), "x")
    assert(is_palindrome(""), "the empty string")
}
```

### Exercise 4: longest

Write `longest`, which returns the longest word of a text. When
several words are as long, it returns the first of them.

```dx exercise=code/03_longest
import "strings"

/// longest returns the longest word of text, and the first of them when
/// several are as long. Words are separated by spaces.
fn longest(text: string) -> string {
    panic("todo: longest")
}
```

The tests:

```dx file=code/03_longest/longest_test.dx
@test fn finds_the_longest_word() {
    assert(longest("a quick brown fox") == "quick", longest("a quick brown fox"))
}

@test fn the_first_of_equals_wins() => assert(longest("one two six") == "one", longest("one two six"))

@test fn the_last_word_can_win() {
    assert(longest("to be continued") == "continued", longest("to be continued"))
}

@test fn one_word_is_the_longest() => assert(longest("alone") == "alone", longest("alone"))
```
