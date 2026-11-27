@build(os != "windows")

// Where the system keeps temporary files when the environment does
// not say.
fn system_temp_dir() -> string {
    return "/tmp"
}

// The index of the last separator of path.
fn last_separator(path: string) -> Option[size] {
    return strings.last_index(path, "/")
}

/// The permission bits the system keeps of a mode, and stat reports
/// back, for a file or a directory: all of them here (the umask aside).
/// Windows keeps only whether a file may be written. What restores or
/// compares modes across systems asks this instead of assuming.
pub fn mode_kept(mode: int, is_dir: bool) -> int {
    return mode & 0o7777
}
