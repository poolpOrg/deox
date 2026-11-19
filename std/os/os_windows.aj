// Where the system keeps temporary files when $TMPDIR does not say:
// %TEMP%, else %TMP%, as Windows itself looks, else the Temp directory
// of the Windows directory.
fn system_temp_dir() -> string {
    if let Some(dir) = env("TEMP") {
        if dir.len() > 0 { return dir.copy() }
    }
    if let Some(dir) = env("TMP") {
        if dir.len() > 0 { return dir.copy() }
    }
    return (env("SystemRoot") or "C:\\Windows") + "\\Temp"
}

// The index of the last separator of path: a slash or a backslash. The
// colon after a drive letter is not one, so the drive itself is never
// taken for a directory to make.
fn last_separator(path: string) -> Option[size] {
    var i = path.len()
    while i > 0 {
        i -= 1
        if path[i] == '/' || path[i] == '\\' {
            // `C:\` is a root, not a directory under `C:`.
            if i == 2 && path[1] == ':' { return None }
            return Some(i)
        }
    }
    return None
}

/// The permission bits the system keeps of a mode, and stat reports
/// back, for a file or a directory. Windows keeps one thing, whether a
/// file may be written: a file reads as 0o666, or 0o444 when the mode
/// had no write bit for its owner, and a directory always as 0o777.
/// What restores or compares modes across systems asks this instead of
/// assuming.
pub fn mode_kept(mode: int, is_dir: bool) -> int {
    if is_dir { return 0o777 }
    if mode & 0o200 == 0 { return 0o444 }
    return 0o666
}
