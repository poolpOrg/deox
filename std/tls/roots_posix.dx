@build(os != "windows")

// Has the context verify against what the system trusts: the library
// knows where the system's roots are.
fn load_system_roots(ctx: *mut SSL_CTX) -> bool {
    unsafe {
        return SSL_CTX_set_default_verify_paths(ctx) == ffi.c_int(1)
    }
}
