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
