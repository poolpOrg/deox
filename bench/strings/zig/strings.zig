const std = @import("std");

pub fn main(init: std.process.Init) !void {
    const gpa = init.gpa;
    const args = try init.minimal.args.toSlice(init.arena.allocator());
    const n: i64 = if (args.len > 1) try std.fmt.parseInt(i64, args[1], 10) else 2000000;
    var text: std.ArrayList(u8) = .empty;
    defer text.deinit(gpa);
    var i: i64 = 0;
    while (i < n) : (i += 1) try text.print(gpa, "{d},", .{i});
    var parts: std.ArrayList([]const u8) = .empty;
    defer parts.deinit(gpa);
    var it = std.mem.splitScalar(u8, text.items, ',');
    while (it.next()) |p| try parts.append(gpa, p);
    var total: usize = 0;
    for (parts.items) |p| total += p.len;
    const joined = try std.mem.join(gpa, ";", parts.items);
    defer gpa.free(joined);
    const upper = try std.ascii.allocUpperString(gpa, joined);
    defer gpa.free(upper);
    var hits: i64 = 0;
    var needle: [32]u8 = undefined;
    i = 0;
    while (i < 100) : (i += 1) {
        const s = try std.fmt.bufPrint(&needle, ";{d};", .{n - 1 - i});
        if (std.mem.indexOf(u8, upper, s) != null) hits += 1;
    }
    var buf: [256]u8 = undefined;
    var out: std.Io.File.Writer = .init(.stdout(), init.io, &buf);
    try out.interface.print("{d} {d} {d} {d} {d} {d}\n", .{ text.items.len, parts.items.len, total, joined.len, upper.len, hits });
    try out.interface.flush();
}
