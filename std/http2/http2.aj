// HTTP/2 (RFC 9113). This much of it is HPACK (RFC 7541), the
// compression of header fields: the static table, a dynamic table
// with its size updates, the Huffman code, and integers that are
// refused when they do not fit. Nothing here is exported yet: the
// connections that use it are.
//
// A Decoder never holds more than its limit of a header list, and a
// block of a few bytes that stands for megabytes of headers costs a
// few bytes; see decode.

/// The size of a dynamic table when nothing was agreed otherwise, in
/// bytes as RFC 7541 counts them: SETTINGS_HEADER_TABLE_SIZE's default.
pub let default_table_size: size = 4096
