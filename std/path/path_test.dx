@test fn joins() {
    assert(join("a", "b") == "a/b", "plain")
    assert(join("a/", "b") == "a/b", "trailing slash")
    assert(join("", "b") == "b", "empty left")
    assert(join("a", "/b") == "/b", "absolute right")
    assert(join("a") == "a", "one element")
    assert(join("a", "b", "c/", "d") == "a/b/c/d", "several")
    assert(join("a", "", "b") == "a/b", "an empty element adds nothing")
    assert(join("a", "/b", "c") == "/b/c", "an absolute element starts over")
    let parts = ["x", "y"]
    assert(join("root", ..parts) == "root/x/y", "a list spread")
}

@test fn elements() {
    assert(base("/usr/lib/libc.so") == "libc.so", "base")
    assert(base("/usr/lib/") == "lib", "base ignores a trailing slash")
    assert(base("/") == "/" && base("x") == "x" && base("") == "", "base edge cases")
    assert(dir("/usr/lib/libc.so") == "/usr/lib", "dir")
    assert(dir("/x") == "/" && dir("x") == "." && dir("a/b/") == "a", "dir edge cases")
    assert(ext("a/b.tar.gz") == ".gz" && ext("a/b") == "" && ext(".bashrc") == "", "ext")
}

@test fn cleans_splits_and_relates() {
    assert(clean("/a/./b/../c//d/") == "/a/c/d", "clean folds the noise")
    assert(clean("a/../../b") == "../b" && clean("/../a") == "/a", "clean keeps .. only where it leads out")
    assert(clean("") == "." && clean("a/..") == ".", "clean of nothing is .")
    let (d, b) = split("/usr/lib/libc.so")
    assert(d == "/usr/lib" && b == "libc.so", "split")
    assert((rel("/a/b", "/a/c/d") or "?") == "../c/d", "rel climbs then descends")
    assert((rel("/a/b", "/a/b") or "?") == "." && (rel("a", "a/b/c") or "?") == "b/c", "rel same and below")
    assert((rel("/x", "y") or "?") == "?" && (rel("..", "a") or "?") == "?", "rel refuses what it cannot know")
}
