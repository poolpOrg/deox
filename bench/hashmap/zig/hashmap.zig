const std = @import("std");

pub fn main(init: std.process.Init) !void {
    const gpa = init.gpa;
    const args = try init.minimal.args.toSlice(init.arena.allocator());
    const n: i64 = if (args.len > 1) try std.fmt.parseInt(i64, args[1], 10) else 2000000;
    var ints: std.AutoHashMap(i64, i64) = .init(gpa);
    defer ints.deinit();
    var i: i64 = 0;
    while (i < n) : (i += 1) try ints.put(i, i * 2);
    var sum: i64 = 0;
    i = 0;
    while (i < n) : (i += 1) sum += ints.get(i) orelse 0;
    var misses: i64 = 0;
    i = n;
    while (i < 2 * n) : (i += 1) {
        if (!ints.contains(i)) misses += 1;
    }
    var buf: [256]u8 = undefined;
    var out: std.Io.File.Writer = .init(.stdout(), init.io, &buf);
    try out.interface.print("ints: {d} sum {d} misses {d}\n", .{ ints.count(), sum, misses });
    const m = @divTrunc(n, 8);
    var strs: std.StringHashMap(i64) = .init(gpa);
    defer {
        var keys = strs.keyIterator();
        while (keys.next()) |k| gpa.free(k.*);
        strs.deinit();
    }
    i = 0;
    while (i < m) : (i += 1) try strs.put(try std.fmt.allocPrint(gpa, "key-{d}", .{i}), i);
    var hits: i64 = 0;
    var key: [32]u8 = undefined;
    i = 0;
    while (i < m) : (i += 1) hits += strs.get(try std.fmt.bufPrint(&key, "key-{d}", .{i})) orelse 0;
    try out.interface.print("strings: {d} hits {d}\n", .{ strs.count(), hits });
    try out.interface.flush();
}
