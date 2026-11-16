/// Errors from the operating system's I/O calls.
pub enum Error {
    NotFound
    Permission
    Other(code: int)
}

pub fn (e: Error) message() -> string {
    return match e {
        NotFound    => "not found"
        Permission  => "permission denied"
        Other(code) => f"error {code}"
    }
}
