import "io"

/// An open file; closed when dropped.
@builtin @shareable
pub struct File { }

@builtin pub fn args() -> List[string]
@builtin pub fn open(path: string) -> Result[File, io.Error]
@builtin pub fn (f: File) read_all() -> Result[string, io.Error]
@builtin pub fn (f: own File) close()
