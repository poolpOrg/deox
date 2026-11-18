import "io"

/// An open file; closed when dropped.
@builtin @shareable
pub struct File { }

@builtin pub fn args() -> List[string]
@builtin pub fn open(path: string) -> Result[File, io.Error]
@builtin pub fn (f: File) read_all() -> Result[string, io.Error]
/// Reads up to max bytes; an empty string means end of file.
@builtin pub fn (f: File) read(max: size) -> Result[string, io.Error]
@builtin pub fn (f: own File) close()

/// Creates or truncates a file for writing.
@builtin pub fn create(path: string) -> Result[File, io.Error]
@builtin pub fn (f: File) write(data: string) -> Result[(), io.Error]
/// Opens a file for appending, creating it if needed.
@builtin pub fn append(path: string) -> Result[File, io.Error]
/// The standard streams, each as a File of its own. Reading standard
/// input parks the task when it is a pipe or a socket; a terminal
/// blocks the worker thread instead.
@builtin pub fn stdin() -> File
@builtin pub fn stdout() -> File
@builtin pub fn stderr() -> File
/// The whole file as a string.
@builtin pub fn read_file(path: string) -> Result[string, io.Error]
/// Writes data as the whole file.
@builtin pub fn write_file(path: string, data: string) -> Result[(), io.Error]
@builtin pub fn remove(path: string) -> Result[(), io.Error]
@builtin pub fn env(name: string) -> Option[string]
/// Ends the process now; destructors of live frames do not run.
@builtin pub fn exit(code: int) -> never
