@build(os == "windows")

// On Windows a terminal is a console, and a test has none: it is run
// with its streams in pipes and files. What can be said here is what
// is not a terminal; the sequences are the same text everywhere.

import "io"
import "os"

@test fn a_file_is_not_a_terminal() -> Result[(), io.Error] {
    let path = os.temp_dir() + f"/aljuna_term_{os.pid()}.txt"
    os.write_file(path, "x")?
    let f = os.open(path)?
    assert(!is_terminal(f) && !colors(f), "a file on a disk")
    match size(f) {
        Ok(_)  => panic("a file has a size in rows and columns")
        Err(_) => { }
    }
    match make_raw(os.open(path)?) {
        Ok(_)  => panic("a file was put in raw mode")
        Err(_) => { }
    }
    f.close()
    return os.remove(path)
}

@test fn escape_sequences_are_the_same() {
    assert(bold() == "\x1b[1m" && reset() == "\x1b[0m" && up(2) == "\x1b[2A", "the sequences")
    assert(paint("x", Color.Red, false) == "x", "no colour when it is not wanted")
}
