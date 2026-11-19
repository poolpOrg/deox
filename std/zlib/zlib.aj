// The zlib format (RFC 1950): two bytes of header, a DEFLATE stream,
// and the Adler-32 of the original. It is what PNG, git objects and
// HTTP's "deflate" carry.
//
//   let packed = zlib.compress(data, 6)
//   let data = zlib.decompress(packed)?
import "binary"
import "flate"
import "hash"

/// Why zlib data could not be read.
pub enum Error {
    /// The two header bytes are not a zlib header this package reads.
    Header(why: string)
    /// The compressed data is bad.
    Flate(flate.Error)
    /// The data does not have the Adler-32 the stream records.
    Checksum
    /// The stream ends inside its header or before its checksum.
    Truncated
    /// Bytes follow the checksum.
    Trailing
}

/// The error as one line starting with "zlib: ".
pub fn (e: Error) message() -> string {
    return match e {
        Header(why)  => f"zlib: {why}"
        Flate(inner) => f"zlib: {inner.message()}"
        Checksum     => "zlib: the checksum does not match"
        Truncated    => "zlib: the stream ends early"
        Trailing     => "zlib: data follows the end of the stream"
    }
}

/// Compresses data into a zlib stream. Levels are flate.deflate's: 0
/// stores, 9 is smallest, 6 is zlib's own default.
pub fn compress(data: string, level: int) -> string {
    let lv = if level < 0 || level > 9 { flate.default_level } else { level }
    // CMF: DEFLATE with a 32 KiB window. FLG: how hard the compressor
    // tried, and five bits that make the pair a multiple of 31.
    let effort: u16 = if lv < 2 { 0 } else if lv < 6 { 1 } else if lv == 6 { 2 } else { 3 }
    var head: u16 = 0x7800 | effort << 6
    head += 31 - head % 31
    var out = strbuf()
    binary.push_u16_be(&out, head)
    var d = flate.deflater(lv)
    d.add(&out, data, true)
    binary.push_u32_be(&out, hash.adler32(data))
    return out.into_string()
}

/// Decompresses a zlib stream, which must be all of data, and checks
/// its Adler-32. The output is limited to flate.default_max_output
/// bytes.
pub fn decompress(data: string) -> Result[string, Error] {
    return decompress_max(data, flate.default_max_output)
}

/// decompress with a limit of max bytes of output.
pub fn decompress_max(data: string, max: size) -> Result[string, Error] {
    if data.len() < 2 { return Err(Error.Truncated) }
    if data[0] & 0x0F != 8 { return Err(Error.Header(why: "an unknown compression method")) }
    if data[0] >> 4 > 7 { return Err(Error.Header(why: "a window larger than 32 KiB")) }
    if binary.u16_be(data, 0) % 31 != 0 { return Err(Error.Header(why: "the header's check bits do not match")) }
    if data[1] & 0x20 != 0 { return Err(Error.Header(why: "a preset dictionary is needed")) }
    var out = strbuf()
    let used = flate.inflate_into(&out, data[2..], max)?
    let body = out.into_string()
    let at = 2 + used
    if at + 4 > data.len() { return Err(Error.Truncated) }
    if hash.adler32(body) != binary.u32_be(data, at) { return Err(Error.Checksum) }
    if at + 4 != data.len() { return Err(Error.Trailing) }
    return Ok(body)
}
