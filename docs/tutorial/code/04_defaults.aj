import "path"

fn banner(text: string, width: size = 20, fill: string = "-") -> string {
    var sb = strbuf()
    sb.push(text)
    sb.push(" ")
    while sb.len() < width { sb.push(fill) }
    return sb.into_string()
}

fn longest(first: string, rest: ..string) -> size {
    var best = first.len()
    for s in rest {
        if s.len() > best { best = s.len() }
    }
    return best
}

fn main() {
    print(banner("defaults"))
    print(banner("narrow", 10))
    print(banner("named", fill: "="))

    let home = "/home/ada"
    let project = "notes"
    print(path.join(home, project, "todo.txt"))
    print(f"{home} and {project} are still here")

    let words = ["a", "list", "spread"]
    print(f"{longest("one")} {longest("one", "three")} {longest("", ..words)}")
}
