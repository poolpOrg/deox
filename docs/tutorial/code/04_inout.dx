fn add_header(buf: inout strbuf, key: string, value: string) {
    buf.push(f"{key}: {value}\n")
}

fn main() {
    mut buf = strbuf()
    add_header(buf, "Host", "example.org")
    print(buf.into_string())
}
