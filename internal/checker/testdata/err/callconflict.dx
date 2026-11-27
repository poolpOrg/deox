fn both(a: inout strbuf, b: strbuf) { }

fn main() {
    mut sb = strbuf()
    both(&sb, sb)                                   // ERROR "borrowed mutably and used again in the same call"
    sb.push("ok")
    mut text = "t"
    let view = text[..1]
    sb.push(view)
    text = "u"                                      // ERROR "cannot assign to text while view borrows"
}
