// The tables are those Go's path/filepath is tested with on Windows
// (path_test.go, path_windows_test.go), which these functions follow.

fn want(got: string, expected: string, what: string) {
    assert(got == expected, f"{what}: got {got}, want {expected}")
}

fn clean_is(p: string, expected: string) {
    want(clean(p), expected, f"clean({p})")
}

@test fn clean_relative_and_rooted() {
    // Already clean.
    clean_is("abc", "abc")
    clean_is("abc/def", r"abc\def")
    clean_is("a/b/c", r"a\b\c")
    clean_is(".", ".")
    clean_is("..", "..")
    clean_is("../..", r"..\..")
    clean_is("../../abc", r"..\..\abc")
    clean_is("/abc", r"\abc")
    clean_is("/", r"\")
    // Empty is the current directory.
    clean_is("", ".")
    // Trailing separators.
    clean_is("abc/", "abc")
    clean_is("abc/def/", r"abc\def")
    clean_is("a/b/c/", r"a\b\c")
    clean_is("./", ".")
    clean_is("../", "..")
    clean_is("../../", r"..\..")
    clean_is("/abc/", r"\abc")
    // Doubled separators.
    clean_is("abc//def//ghi", r"abc\def\ghi")
    clean_is("abc//", "abc")
    // Dot elements.
    clean_is("abc/./def", r"abc\def")
    clean_is("/./abc/def", r"\abc\def")
    clean_is("abc/.", "abc")
    // Dot-dot elements.
    clean_is("abc/def/ghi/../jkl", r"abc\def\jkl")
    clean_is("abc/def/../ghi/../jkl", r"abc\jkl")
    clean_is("abc/def/..", "abc")
    clean_is("abc/def/../..", ".")
    clean_is("/abc/def/../..", r"\")
    clean_is("abc/def/../../..", "..")
    clean_is("/abc/def/../../..", r"\")
    clean_is("abc/def/../../../ghi/jkl/../../../mno", r"..\..\mno")
    clean_is("/../abc", r"\abc")
    clean_is("a/../b:/../../c", r"..\c")
    // Combinations.
    clean_is("abc/./../def", "def")
    clean_is("abc//./../def", "def")
    clean_is("abc/../../././../def", r"..\..\def")
}

@test fn clean_volumes() {
    clean_is(r"c:", r"c:.")
    clean_is(r"c:\", r"c:\")
    clean_is(r"c:\abc", r"c:\abc")
    clean_is(r"c:abc\..\..\.\.\..\def", r"c:..\..\def")
    clean_is(r"c:\abc\def\..\..", r"c:\")
    clean_is(r"c:\..\abc", r"c:\abc")
    clean_is(r"c:..\abc", r"c:..\abc")
    clean_is(r"c:\b:\..\..\..\d", r"c:\d")
    clean_is(r"\", r"\")
    clean_is(r"/", r"\")
    clean_is(r"\\i\..\c$", r"\\i\..\c$")
    clean_is(r"\\i\..\i\c$", r"\\i\..\i\c$")
    clean_is(r"\\i\..\I\c$", r"\\i\..\I\c$")
    clean_is(r"\\host\share\foo\..\bar", r"\\host\share\bar")
    clean_is(r"//host/share/foo/../baz", r"\\host\share\baz")
    clean_is(r"\\host\share\foo\..\..\..\..\bar", r"\\host\share\bar")
    clean_is(r"\\.\C:\a\..\..\..\..\bar", r"\\.\C:\bar")
    clean_is(r"\\.\C:\\\\a", r"\\.\C:\a")
    clean_is(r"\\a\b\..\c", r"\\a\b\c")
    clean_is(r"\\a\b", r"\\a\b")
    clean_is(r".\c:", r".\c:")
    clean_is(r".\c:\foo", r".\c:\foo")
    clean_is(r".\c:foo", r".\c:foo")
    clean_is(r"//abc", r"\\abc")
    clean_is(r"///abc", r"\\\abc")
    clean_is(r"//abc//", r"\\abc\\")
    clean_is(r"\\?\C:\", r"\\?\C:\")
    clean_is(r"\\?\C:\a", r"\\?\C:\a")
}

@test fn clean_never_makes_a_volume() {
    // An element with a colon is not brought to the front bare.
    clean_is(r"a/../c:", r".\c:")
    clean_is(r"a\..\c:", r".\c:")
    clean_is(r"a/../c:/a", r".\c:\a")
    clean_is(r"a/../../c:", r"..\c:")
    clean_is(r"foo:bar", r"foo:bar")
    // Nor is \??, which names a device.
    clean_is(r"/a/../??/a", r"\.\??\a")
}

fn abs_is(p: string, expected: bool) {
    assert(is_abs(p) == expected, f"is_abs({p}) should be {expected}")
}

@test fn absolute_paths() {
    abs_is(r"C:\", true)
    abs_is(r"c\", false)
    abs_is(r"c::", false)
    abs_is(r"c:", false)
    abs_is(r"/", false)
    abs_is(r"\", false)
    abs_is(r"\Windows", false)
    abs_is(r"c:a\b", false)
    abs_is(r"c:\a\b", true)
    abs_is(r"c:/a/b", true)
    abs_is(r"\\host\share", true)
    abs_is(r"\\host\share\", true)
    abs_is(r"\\host\share\foo", true)
    abs_is(r"//host/share/foo/bar", true)
    abs_is(r"\\?\a\b\c", true)
    abs_is(r"\??\a\b\c", true)
    abs_is("", false)
    abs_is("a", false)
    abs_is("1:\\x", false)
}

fn volume_is(p: string, expected: string) {
    want(volume(p), expected, f"volume({p})")
}

@test fn volumes() {
    volume_is(r"c:/foo/bar", r"c:")
    volume_is(r"c:", r"c:")
    volume_is(r"c:\", r"c:")
    volume_is(r"2:", "")
    volume_is("", "")
    volume_is(r"\\\host", r"\\\host")
    volume_is(r"\\\host\", r"\\\host")
    volume_is(r"\\\host\share", r"\\\host")
    volume_is(r"\\\host\\share", r"\\\host")
    volume_is(r"\\host", r"\\host")
    volume_is(r"//host", r"\\host")
    volume_is(r"\\host\", r"\\host\")
    volume_is(r"//host/", r"\\host\")
    volume_is(r"\\host\share", r"\\host\share")
    volume_is(r"//host/share", r"\\host\share")
    volume_is(r"\\host\share\", r"\\host\share")
    volume_is(r"//host/share/", r"\\host\share")
    volume_is(r"\\host\share\foo", r"\\host\share")
    volume_is(r"//host/share/foo", r"\\host\share")
    volume_is(r"\\host\share\\foo\\\bar\\\\baz", r"\\host\share")
    volume_is(r"//host/share//foo///bar////baz", r"\\host\share")
    volume_is(r"\\host\share\foo\..\bar", r"\\host\share")
    volume_is(r"//host/share/foo/../bar", r"\\host\share")
    volume_is(r"//.", r"\\.")
    volume_is(r"//./", r"\\.\")
    volume_is(r"//./NUL", r"\\.\NUL")
    volume_is(r"//?", r"\\?")
    volume_is(r"//?/", r"\\?\")
    volume_is(r"//?/NUL", r"\\?\NUL")
    volume_is(r"/??", r"\??")
    volume_is(r"/??/", r"\??\")
    volume_is(r"/??/NUL", r"\??\NUL")
    volume_is(r"//./a/b", r"\\.\a")
    volume_is(r"//./C:", r"\\.\C:")
    volume_is(r"//./C:/", r"\\.\C:")
    volume_is(r"//./C:/a/b/c", r"\\.\C:")
    volume_is(r"//./UNC/host/share/a/b/c", r"\\.\UNC\host\share")
    volume_is(r"//./UNC/host", r"\\.\UNC\host")
    volume_is(r"//./UNC/host\", r"\\.\UNC\host\")
    volume_is(r"//./UNC", r"\\.\UNC")
    volume_is(r"//./UNC/", r"\\.\UNC\")
    volume_is(r"\\?\x", r"\\?\x")
    volume_is(r"\??\x", r"\??\x")
}

fn join_is(a: string, b: string, expected: string) {
    want(join(a, b), expected, f"join({a}, {b})")
}

@test fn joins_two() {
    join_is("", "", "")
    join_is("a", "", "a")
    join_is("", "a", "a")
    join_is("a", "b", r"a\b")
    join_is("a/", "b", r"a\b")
    join_is("a/", "", "a")
    join_is("/", "a", r"\a")
    join_is("/", "", r"\")
    join_is("a", "/b", r"a\b")
    join_is(r"directory", r"file", r"directory\file")
    join_is(r"C:\Windows\", r"System32", r"C:\Windows\System32")
    join_is(r"C:\Windows\", "", r"C:\Windows")
    join_is(r"C:\", r"Windows", r"C:\Windows")
    join_is(r"C:", r"a", r"C:a")
    join_is(r"C:", r"a\b", r"C:a\b")
    join_is(r"C:", "", r"C:.")
    join_is(r"C:", r"\a", r"C:\a")
    join_is(r"C:.", r"a", r"C:a")
    join_is(r"C:a", r"b", r"C:a\b")
    join_is(r"\\host\share", r"foo", r"\\host\share\foo")
    join_is(r"//host/share", r"foo/bar", r"\\host\share\foo\bar")
    join_is(r"\", r"a", r"\a")
    join_is(r"\\", r"a", r"\\a")
    join_is(r"//", r"a", r"\\a")
    join_is(r"a:\b\c", r"x\..\y:\..\..\z", r"a:\b\z")
    join_is(r"\", r"??\a", r"\.\??\a")
}

fn join_all_is(elems: []string, expected: string) {
    want(join_all(elems), expected, f"join_all of {elems.len()} ending in {expected}")
}

@test fn joins_many() {
    join_all_is(List[string](), "")
    join_all_is([r"C:", r"a", r"b"], r"C:a\b")
    join_all_is([r"C:", "", r"b"], r"C:b")
    join_all_is([r"C:", "", "", r"b"], r"C:b")
    join_all_is([r"C:", "", ""], r"C:.")
    join_all_is([r"C:", "", r"\a"], r"C:\a")
    join_all_is([r"C:a", r"b", r"d"], r"C:a\b\d")
    join_all_is([r"\\host\share\foo"], r"\\host\share\foo")
    join_all_is([r"\", r"a", r"b"], r"\a\b")
    join_all_is([r"\\", r"a", r"b"], r"\\a\b")
    join_all_is([r"\", r"\\a\b", r"c"], r"\a\b\c")
    join_all_is([r"\\a", r"b", r"c"], r"\\a\b\c")
    join_all_is([r"\\a\", r"b", r"c"], r"\\a\b\c")
    join_all_is(["a", "b", "c"], r"a\b\c")
    join_all_is(["", "", "a"], "a")
}

fn base_is(p: string, expected: string) {
    want(base(p), expected, f"base({p})")
}

@test fn bases() {
    base_is("", ".")
    base_is(".", ".")
    base_is("/.", ".")
    base_is("/", r"\")
    base_is("////", r"\")
    base_is("x/", "x")
    base_is("abc", "abc")
    base_is("abc/def", "def")
    base_is("a/b/.x", ".x")
    base_is("a/b/c.", "c.")
    base_is("a/b/c.x", "c.x")
    base_is(r"c:\", r"\")
    base_is(r"c:.", r".")
    base_is(r"c:\a\b", r"b")
    base_is(r"c:a\b", r"b")
    base_is(r"c:a\b\c", r"c")
    base_is(r"\\host\share\", r"\")
    base_is(r"\\host\share\a", r"a")
    base_is(r"\\host\share\a\b", r"b")
}

fn dir_is(p: string, expected: string) {
    want(dir(p), expected, f"dir({p})")
}

@test fn dirs() {
    dir_is("", ".")
    dir_is(".", ".")
    dir_is("/.", r"\")
    dir_is("/", r"\")
    dir_is("/foo", r"\")
    dir_is("x/", "x")
    dir_is("abc", ".")
    dir_is("abc/def", "abc")
    dir_is("a/b/.x", r"a\b")
    dir_is("a/b/c.", r"a\b")
    dir_is("a/b/c.x", r"a\b")
    dir_is(r"c:\", r"c:\")
    dir_is(r"c:.", r"c:.")
    dir_is(r"c:\a\b", r"c:\a")
    dir_is(r"c:a\b", r"c:a")
    dir_is(r"c:a\b\c", r"c:a\b")
    dir_is(r"\\host\share", r"\\host\share")
    dir_is(r"\\host\share\", r"\\host\share\")
    dir_is(r"\\host\share\a", r"\\host\share\")
    dir_is(r"\\host\share\a\b", r"\\host\share\a")
    dir_is(r"\\\\", r"\\\\")
}

fn split_is(p: string, d: string, f: string) {
    let (gd, gf) = split(p)
    assert(gd == d && gf == f, f"split({p}): got ({gd}, {gf}), want ({d}, {f})")
}

@test fn splits() {
    split_is("a/b", "a/", "b")
    split_is("a/b/", "a/b/", "")
    split_is("a/", "a/", "")
    split_is("a", "", "a")
    split_is("/", "/", "")
    split_is(r"c:", r"c:", "")
    split_is(r"c:/", r"c:/", "")
    split_is(r"c:/foo", r"c:/", r"foo")
    split_is(r"c:/foo/bar", r"c:/foo/", r"bar")
    split_is(r"//host/share", r"//host/share", "")
    split_is(r"//host/share/", r"//host/share/", "")
    split_is(r"//host/share/foo", r"//host/share/", r"foo")
    split_is(r"\\host\share", r"\\host\share", "")
    split_is(r"\\host\share\", r"\\host\share\", "")
    split_is(r"\\host\share\foo", r"\\host\share\", r"foo")
}

@test fn extensions() {
    want(ext("path.go"), ".go", "ext")
    want(ext("path.pb.go"), ".go", "ext of two dots")
    want(ext("a.dir/b"), "", "ext stops at the element")
    want(ext("a.dir/b.go"), ".go", "ext of the last element")
    want(ext("a.dir/"), "", "ext of no element")
    want(ext(r"c:\a.b\c"), "", "ext stops at a backslash")
    want(ext(r"c:\a\b.txt"), ".txt", "ext after a backslash")
}

fn rel_is(base_dir: string, target: string, expected: string) {
    let got = rel(base_dir, target) or "err"
    assert(got == expected, f"rel({base_dir}, {target}): got {got}, want {expected}")
}

@test fn relative_paths() {
    rel_is("a/b", "a/b", ".")
    rel_is("a/b/.", "a/b", ".")
    rel_is("a/b", "a/b/.", ".")
    rel_is("./a/b", "a/b", ".")
    rel_is("a/b", "./a/b", ".")
    rel_is("ab/cd", "ab/cde", r"..\cde")
    rel_is("ab/cd", "ab/c", r"..\c")
    rel_is("a/b", "a/b/c/d", r"c\d")
    rel_is("a/b", "a/b/../c", r"..\c")
    rel_is("a/b/../c", "a/b", r"..\b")
    rel_is("a/b/c", "a/c/d", r"..\..\c\d")
    rel_is("a/b", "c/d", r"..\..\c\d")
    rel_is("a/b/c/d", "a/b", r"..\..")
    rel_is("a/b/c/d", "a/b/", r"..\..")
    rel_is("a/b/c/d/", "a/b", r"..\..")
    rel_is("a/b/c/d/", "a/b/", r"..\..")
    rel_is("../../a/b", "../../a/b/c/d", r"c\d")
    rel_is("/a/b", "/a/b", ".")
    rel_is("/a/b/.", "/a/b", ".")
    rel_is("/a/b", "/a/b/.", ".")
    rel_is("/ab/cd", "/ab/cde", r"..\cde")
    rel_is("/ab/cd", "/ab/c", r"..\c")
    rel_is("/a/b", "/a/b/c/d", r"c\d")
    rel_is("/a/b", "/a/b/../c", r"..\c")
    rel_is("/a/b/../c", "/a/b", r"..\b")
    rel_is("/a/b/c", "/a/c/d", r"..\..\c\d")
    rel_is("/a/b", "/c/d", r"..\..\c\d")
    rel_is("/a/b/c/d", "/a/b", r"..\..")
    rel_is("/a/b/c/d", "/a/b/", r"..\..")
    rel_is("/a/b/c/d/", "/a/b", r"..\..")
    rel_is("/a/b/c/d/", "/a/b/", r"..\..")
    rel_is("/../../a/b", "/../../a/b/c/d", r"c\d")
    rel_is(".", "a/b", r"a\b")
    rel_is(".", "..", "..")
    // What cannot be known.
    rel_is("..", "b", "err")
    rel_is("..", "a", "err")
    rel_is("../..", "..", "err")
    rel_is("a", "/a", "err")
    rel_is("/a", "a", "err")
    // Volumes, and names that differ only by case.
    rel_is(r"C:a\b\c", r"C:a/b/d", r"..\d")
    rel_is(r"C:\", r"D:\", "err")
    rel_is(r"C:", r"D:", "err")
    rel_is(r"C:\Projects", r"c:\projects\src", r"src")
    rel_is(r"C:\Projects", r"c:\projects", r".")
    rel_is(r"C:\Projects\a\..", r"c:\projects", r".")
    rel_is(r"\\host\share", r"\\host\share\file.txt", r"file.txt")
}

@test fn slashes() {
    want(to_slash(r"C:\a\b/c"), "C:/a/b/c", "to_slash")
    want(from_slash("C:/a/b\\c"), r"C:\a\b\c", "from_slash")
    want(to_slash(""), "", "to_slash of nothing")
    assert(is_sep('/') && is_sep('\\') && !is_sep(':'), "the separators")
}

// What clean returns is clean already, and joining a path's directory
// to its last element gives the path back.
@test fn clean_is_stable() {
    let paths = [
        r"C:\a\..\b",
        r"\\h\s\x\.\y",
        r"a\..\..\b",
        r"/a//b/./c/..",
        r"C:",
        r"c:..\x",
        r"\\?\C:\a\..",
        r"a/../c:",
        r"\\.\NUL",
        r"x",
    ]
    for p in paths {
        let c = clean(p)
        want(clean(c), c, f"clean twice of {p}")
        let (d, f) = split(c)
        want(clean(d + f), c, f"split and rejoined {p}")
    }
}
