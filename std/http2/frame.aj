// Frames (RFC 9113 §4 and §6): the nine bytes in front of each, the
// kinds, the flags, the settings and the error codes.

import "binary"

let frame_data: u8 = 0
let frame_headers: u8 = 1
let frame_priority: u8 = 2
let frame_rst_stream: u8 = 3
let frame_settings: u8 = 4
let frame_push_promise: u8 = 5
let frame_ping: u8 = 6
let frame_goaway: u8 = 7
let frame_window_update: u8 = 8
let frame_continuation: u8 = 9

let flag_end_stream: u8 = 0x1
let flag_ack: u8 = 0x1
let flag_end_headers: u8 = 0x4
let flag_padded: u8 = 0x8
let flag_priority: u8 = 0x20

let setting_header_table_size: u16 = 1
let setting_enable_push: u16 = 2
let setting_max_concurrent_streams: u16 = 3
let setting_initial_window_size: u16 = 4
let setting_max_frame_size: u16 = 5
let setting_max_header_list_size: u16 = 6

/// The error code of an end that is no error: a graceful shutdown.
pub let no_error: int = 0
/// The error code for a peer that broke the protocol.
pub let protocol_error: int = 1
/// The error code of an endpoint that met something it did not expect
/// in itself.
pub let internal_error: int = 2
/// The error code for a peer that sent more than a window allowed.
pub let flow_control_error: int = 3
/// The error code for a frame on a stream that is closed.
pub let stream_closed: int = 5
/// The error code for a frame of a size its kind does not have.
pub let frame_size_error: int = 6
/// The error code of a stream the server did not start to process:
/// the request may be sent again.
pub let refused_stream: int = 7
/// The error code of a stream that is no longer wanted.
pub let cancel: int = 8
/// The error code for a header block that cannot be decoded.
pub let compression_error: int = 9
/// The error code for a peer that is taking more than its share.
pub let enhance_your_calm: int = 11

// What a client sends before its first frame (§3.4).
let preface = "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"

// The length of a frame's header.
let frame_head: size = 9

// The largest window, and the largest stream number: 2^31 - 1.
let max_window: int = 0x7fffffff

// The window every stream and the connection start with, and the
// frame size every endpoint accepts, before SETTINGS say otherwise.
let default_window: int = 65535
let default_frame_size: size = 16384

// One frame on the wire.
fn frame(kind: u8, flags: u8, stream: u32, payload: string) -> string {
    var sb = strbuf()
    let n = payload.len()
    sb.push_byte(u8.truncate(n >> 16))
    sb.push_byte(u8.truncate(n >> 8))
    sb.push_byte(u8.truncate(n))
    sb.push_byte(kind)
    sb.push_byte(flags)
    binary.push_u32_be(&sb, stream)
    sb.push(payload)
    return sb.into_string()
}

fn u32_payload(v: u32) -> string {
    var sb = strbuf()
    binary.push_u32_be(&sb, v)
    return sb.into_string()
}

// A SETTINGS frame of the pairs given.
fn settings_frame(pairs: List[(u16, u32)]) -> string {
    var sb = strbuf()
    for (id, value) in pairs {
        binary.push_u16_be(&sb, id)
        binary.push_u32_be(&sb, value)
    }
    return frame(frame_settings, 0, 0, sb.into_string())
}

fn goaway_frame(last: u32, code: int, debug: string) -> string {
    var sb = strbuf()
    binary.push_u32_be(&sb, last)
    binary.push_u32_be(&sb, u32(code))
    sb.push(debug)
    return frame(frame_goaway, 0, 0, sb.into_string())
}

/// The name of an error code as RFC 9113 §7 spells it, or the number
/// for one it does not define.
pub fn code_name(code: int) -> string {
    return match code {
        0  => "NO_ERROR"
        1  => "PROTOCOL_ERROR"
        2  => "INTERNAL_ERROR"
        3  => "FLOW_CONTROL_ERROR"
        4  => "SETTINGS_TIMEOUT"
        5  => "STREAM_CLOSED"
        6  => "FRAME_SIZE_ERROR"
        7  => "REFUSED_STREAM"
        8  => "CANCEL"
        9  => "COMPRESSION_ERROR"
        10 => "CONNECT_ERROR"
        11 => "ENHANCE_YOUR_CALM"
        12 => "INADEQUATE_SECURITY"
        13 => "HTTP_1_1_REQUIRED"
        _  => f"error {code}"
    }
}
