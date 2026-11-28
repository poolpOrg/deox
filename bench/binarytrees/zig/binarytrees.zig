const std = @import("std");

const Node = struct { l: ?*Node = null, r: ?*Node = null };

fn make(gpa: std.mem.Allocator, d: i64) !*Node {
    const n = try gpa.create(Node);
    n.* = if (d == 0) .{} else .{ .l = try make(gpa, d - 1), .r = try make(gpa, d - 1) };
    return n;
}

fn check(n: *const Node) i64 {
    const l = n.l orelse return 1;
    return 1 + check(l) + check(n.r.?);
}

fn release(gpa: std.mem.Allocator, n: *Node) void {
    if (n.l) |l| {
        release(gpa, l);
        release(gpa, n.r.?);
    }
    gpa.destroy(n);
}

pub fn main(init: std.process.Init) !void {
    const gpa = init.gpa;
    const args = try init.minimal.args.toSlice(init.arena.allocator());
    const n: i64 = if (args.len > 1) try std.fmt.parseInt(i64, args[1], 10) else 18;
    const min: i64 = 4;
    const max: i64 = if (n > min + 2) n else min + 2;
    var buf: [4096]u8 = undefined;
    var out: std.Io.File.Writer = .init(.stdout(), init.io, &buf);
    const w = &out.interface;
    const s = try make(gpa, max + 1);
    try w.print("stretch tree of depth {d}\t check: {d}\n", .{ max + 1, check(s) });
    release(gpa, s);
    const ll = try make(gpa, max);
    var d = min;
    while (d <= max) : (d += 2) {
        const it = @as(i64, 1) << @intCast(max - d + min);
        var sum: i64 = 0;
        var i: i64 = 0;
        while (i < it) : (i += 1) {
            const t = try make(gpa, d);
            sum += check(t);
            release(gpa, t);
        }
        try w.print("{d}\t trees of depth {d}\t check: {d}\n", .{ it, d, sum });
    }
    try w.print("long lived tree of depth {d}\t check: {d}\n", .{ max, check(ll) });
    release(gpa, ll);
    try w.flush();
}
