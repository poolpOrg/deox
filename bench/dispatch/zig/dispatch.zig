// Zig has no interfaces: the idiomatic polymorphism is a tagged union,
// dispatched by a switch, stored inline rather than one object a shape.
const std = @import("std");

const Shape = union(enum) {
    circle: struct { r: f64 },
    rect: struct { w: f64, h: f64 },
    tri: struct { b: f64, h: f64 },

    fn area(s: Shape) f64 {
        return switch (s) {
            .circle => |c| 3.141592653589793 * c.r * c.r,
            .rect => |r| r.w * r.h,
            .tri => |t| 0.5 * t.b * t.h,
        };
    }
};

pub fn main(init: std.process.Init) !void {
    const gpa = init.gpa;
    const args = try init.minimal.args.toSlice(init.arena.allocator());
    const n: usize = if (args.len > 1) try std.fmt.parseInt(usize, args[1], 10) else 1000000;
    var shapes: std.ArrayList(Shape) = .empty;
    defer shapes.deinit(gpa);
    for (0..n) |i| {
        const k: f64 = @floatFromInt(i % 100);
        try shapes.append(gpa, switch (i % 3) {
            0 => .{ .circle = .{ .r = k } },
            1 => .{ .rect = .{ .w = k, .h = 2.0 } },
            else => .{ .tri = .{ .b = k, .h = 3.0 } },
        });
    }
    var total: f64 = 0.0;
    for (0..10) |_| {
        for (shapes.items) |s| total += s.area();
    }
    var xs: std.ArrayList(i64) = .empty;
    defer xs.deinit(gpa);
    var seed: i64 = 42;
    for (0..n) |_| {
        seed = @mod(seed * 1103515245 + 12345, 2147483648);
        try xs.append(gpa, seed);
    }
    std.mem.sort(i64, xs.items, {}, std.sort.asc(i64));
    var checksum: i64 = 0;
    for (xs.items) |x| checksum = @mod(checksum * 31 + x, 1000000007);
    var buf: [256]u8 = undefined;
    var out: std.Io.File.Writer = .init(.stdout(), init.io, &buf);
    try out.interface.print("{d:.1} {d} {d} {d}\n", .{ total, xs.items[0], xs.items[n - 1], checksum });
    try out.interface.flush();
}
