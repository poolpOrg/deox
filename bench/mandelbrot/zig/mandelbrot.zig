const std = @import("std");

pub fn main(init: std.process.Init) !void {
    const args = try init.minimal.args.toSlice(init.arena.allocator());
    const size: i64 = if (args.len > 1) try std.fmt.parseInt(i64, args[1], 10) else 2000;
    const w = size;
    const h = size;
    var total: i64 = 0;
    var y: i64 = 0;
    while (y < h) : (y += 1) {
        const ci = 2.0 * @as(f64, @floatFromInt(y)) / @as(f64, @floatFromInt(h)) - 1.0;
        var x: i64 = 0;
        while (x < w) : (x += 1) {
            const cr = 2.0 * @as(f64, @floatFromInt(x)) / @as(f64, @floatFromInt(w)) - 1.5;
            var zr: f64 = 0.0;
            var zi: f64 = 0.0;
            var i: i64 = 0;
            while (i < 50 and zr * zr + zi * zi <= 4.0) : (i += 1) {
                const t = zr * zr - zi * zi + cr;
                zi = 2.0 * zr * zi + ci;
                zr = t;
            }
            total += i;
        }
    }
    var buf: [256]u8 = undefined;
    var out: std.Io.File.Writer = .init(.stdout(), init.io, &buf);
    try out.interface.print("{d}x{d} iterations: {d}\n", .{ w, h, total });
    try out.interface.flush();
}
