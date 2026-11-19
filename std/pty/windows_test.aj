@build(os == "windows")

// Windows has no pseudo-terminals of the kind this package opens (its
// own, ConPTY, is another thing and is not bound): opening one says
// "not supported", which is ENOSYS, 40 in the C runtime Windows
// programs are built with.

import "io"

@test fn there_are_no_pseudo_terminals() {
    match open() {
        Ok(_)  => panic("a pseudo-terminal was opened")
        Err(e) => match e {
            Other(code) => assert(code == 40, f"code {code}: {e.message()}")
            _           => panic(e.message())
        }
    }
}
