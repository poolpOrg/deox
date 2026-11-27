link "crypt32"

@c struct X509_STORE { }

// A certificate as Windows hands it out of a store (CERT_CONTEXT): its
// DER encoding and the length of it are what is read here.
@c struct CertContext {
    encoding: ffi.c_uint
    encoded: *ffi.c_void
    len: ffi.c_uint
    info: *ffi.c_void
    store: *ffi.c_void
}

extern "c" fn CertOpenSystemStoreA(provider: *ffi.c_void, name: *ffi.c_char) -> *ffi.c_void
extern "c" fn CertEnumCertificatesInStore(store: *ffi.c_void, prev: *CertContext) -> *CertContext
extern "c" fn CertCloseStore(store: *ffi.c_void, flags: ffi.c_uint) -> ffi.c_int
extern "c" fn SSL_CTX_get_cert_store(ctx: *mut SSL_CTX) -> *mut X509_STORE
extern "c" fn X509_STORE_add_cert(store: *mut X509_STORE, cert: *mut X509) -> ffi.c_int
extern "c" fn d2i_X509(out: *ffi.c_void, pp: *mut *ffi.c_void, len: ffi.c_long) -> *mut X509

// Has the context verify against what the system trusts. OpenSSL does
// not read the certificate store of Windows, where the system's roots
// are, so they are read here, from the store named ROOT, and handed to
// it one by one; what the library finds by itself (SSL_CERT_FILE,
// SSL_CERT_DIR, the directory it was built with) is trusted too. A
// root Windows has not fetched yet is not in the store: it fetches
// most of them the first time something asks for a chain that ends in
// one.
fn load_system_roots(ctx: *mut SSL_CTX) -> bool {
    unsafe {
        discard SSL_CTX_set_default_verify_paths(ctx)
        let store = SSL_CTX_get_cert_store(ctx)
        if store == nil { return false }
        let name = ffi.to_cstring("ROOT")
        let system = CertOpenSystemStoreA(nil, name.ptr())
        if system == nil { return false }
        mut cert = CertEnumCertificatesInStore(system, nil)
        while cert != nil {
            mut p = cert.encoded
            let root = d2i_X509(nil, &p, ffi.c_long(cert.len))
            if root != nil {
                // The store counts the certificate; this count is ours.
                discard X509_STORE_add_cert(store, root)
                X509_free(root)
            }
            // Frees the one passed in.
            cert = CertEnumCertificatesInStore(system, cert)
        }
        ERR_clear_error()
        discard CertCloseStore(system, ffi.c_uint(0))
        return true
    }
}
