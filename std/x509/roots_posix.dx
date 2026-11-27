@build(os != "windows")

// Has store trust what the system does: the library knows where the
// system's roots are.
fn add_system_roots(store: *mut X509_STORE) -> bool {
    unsafe {
        return X509_STORE_set_default_paths(store) == ffi.c_int(1)
    }
}
