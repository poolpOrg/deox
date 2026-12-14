// The dot product of two vectors of 4096 numbers, stored as f16, bf16
// and f32 and computed in f32, eight accumulators wide; see c/dot.c.
// Zig has no bf16, so it is its 16 bits, widened by a shift.
const std = @import("std");

const N = 4096;

var a32: [N]f32 = undefined;
var b32: [N]f32 = undefined;
var a16: [N]f16 = undefined;
var b16: [N]f16 = undefined;
var abf: [N]u16 = undefined;
var bbf: [N]u16 = undefined;

fn noise(out: *[N]f32, seed: u64) void {
    var s = seed;
    for (out) |*x| {
        s = s *% 6364136223846793005 +% 1442695040888963407;
        x.* = (@as(f32, @floatFromInt((s >> 33) % 127)) - 63.0) / 64.0;
    }
}

fn toBf16(x: f32) u16 {
    return @truncate(@as(u32, @bitCast(x)) >> 16); // exact for these values
}

fn ofBf16(h: u16) f32 {
    return @bitCast(@as(u32, h) << 16);
}

fn dotF16(a: *const [N]f16, b: *const [N]f16) f32 {
    var acc: [8]f32 = @splat(0);
    var i: usize = 0;
    while (i < N) : (i += 8) {
        for (0..8) |j| acc[j] += @as(f32, a[i + j]) * @as(f32, b[i + j]);
    }
    var s: f32 = 0;
    for (acc) |x| s += x;
    return s;
}

fn dotBf16(a: *const [N]u16, b: *const [N]u16) f32 {
    var acc: [8]f32 = @splat(0);
    var i: usize = 0;
    while (i < N) : (i += 8) {
        for (0..8) |j| acc[j] += ofBf16(a[i + j]) * ofBf16(b[i + j]);
    }
    var s: f32 = 0;
    for (acc) |x| s += x;
    return s;
}

fn dotF32(a: *const [N]f32, b: *const [N]f32) f32 {
    var acc: [8]f32 = @splat(0);
    var i: usize = 0;
    while (i < N) : (i += 8) {
        for (0..8) |j| acc[j] += a[i + j] * b[i + j];
    }
    var s: f32 = 0;
    for (acc) |x| s += x;
    return s;
}

pub fn main(init: std.process.Init) !void {
    const args = try init.minimal.args.toSlice(init.arena.allocator());
    const reps: i64 = if (args.len > 1) try std.fmt.parseInt(i64, args[1], 10) else 100000;
    noise(&a32, 1);
    noise(&b32, 2);
    for (0..N) |i| {
        a16[i] = @floatCast(a32[i]);
        b16[i] = @floatCast(b32[i]);
        abf[i] = toBf16(a32[i]);
        bbf[i] = toBf16(b32[i]);
    }
    var t16: i64 = 0;
    var tbf: i64 = 0;
    var t32: i64 = 0;
    var r: i64 = 0;
    while (r < reps) : (r += 1) {
        const j: usize = @intCast(@mod(r, N));
        a16[j] = -a16[j];
        abf[j] ^= 0x8000;
        a32[j] = -a32[j];
        t16 += @as(i64, @intFromFloat(dotF16(&a16, &b16) * 4096.0));
        tbf += @as(i64, @intFromFloat(dotBf16(&abf, &bbf) * 4096.0));
        t32 += @as(i64, @intFromFloat(dotF32(&a32, &b32) * 4096.0));
    }
    var buf: [256]u8 = undefined;
    var out: std.Io.File.Writer = .init(.stdout(), init.io, &buf);
    try out.interface.print("dot {d} x {d}: f16 {d} bf16 {d} f32 {d}\n", .{ N, reps, t16, tbf, t32 });
    try out.interface.flush();
}
