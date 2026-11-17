import "io"

/// An open file; closed when dropped.
@builtin @shareable
pub struct File { }

@builtin pub fn args() -> List[string]
@builtin pub fn open(path: string) -> Result[File, io.Error]
@builtin pub fn (f: File) read_all() -> Result[string, io.Error]
@builtin pub fn (f: own File) close()

/// Creates or truncates a file for writing.
@builtin pub fn create(path: string) -> Result[File, io.Error]
@builtin pub fn (f: File) write(data: string) -> Result[(), io.Error]
/// The whole file as a string.
@builtin pub fn read_file(path: string) -> Result[string, io.Error]
/// Writes data as the whole file.
@builtin pub fn write_file(path: string, data: string) -> Result[(), io.Error]
@builtin pub fn remove(path: string) -> Result[(), io.Error]
@builtin pub fn env(name: string) -> Option[string]
/// Ends the process now; destructors of live frames do not run.
@builtin pub fn exit(code: int) -> never
