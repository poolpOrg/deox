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
