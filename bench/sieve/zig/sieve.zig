const std = @import("std");

pub fn main(init: std.process.Init) !void {
    const args = try init.minimal.args.toSlice(init.arena.allocator());
    const n: usize = if (args.len > 1) try std.fmt.parseInt(usize, args[1], 10) else 50000000;
    const composite = try init.gpa.alloc(bool, n + 1);
    defer init.gpa.free(composite);
    @memset(composite, false);
    var count: usize = 0;
    var i: usize = 2;
    while (i <= n) : (i += 1) {
        if (!composite[i]) {
            count += 1;
            var j = i * i;
            while (j <= n) : (j += i) composite[j] = true;
        }
    }
    var buf: [256]u8 = undefined;
    var w: std.Io.File.Writer = .init(.stdout(), init.io, &buf);
    try w.interface.print("primes up to {d}: {d}\n", .{ n, count });
    try w.interface.flush();
}
