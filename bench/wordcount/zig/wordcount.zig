// Concurrent word counter: a concurrent task per file, as std.Io runs
// them, counting whitespace-separated fields, its result sent on a
// queue; per-file counts, then the total.
const std = @import("std");
const Io = std.Io;

const Result = struct { path: []const u8, n: usize, err: ?anyerror };

fn countWords(io: Io, gpa: std.mem.Allocator, path: []const u8) !usize {
    const text = try Io.Dir.cwd().readFileAlloc(io, path, gpa, .unlimited);
    defer gpa.free(text);
    if (text.len == 0) return error.Empty;
    var n: usize = 0;
    var it = std.mem.tokenizeAny(u8, text, " \t\n\r\x0b\x0c");
    while (it.next()) |_| n += 1;
    return n;
}

fn worker(io: Io, gpa: std.mem.Allocator, path: []const u8, results: *Io.Queue(Result)) void {
    const r: Result = if (countWords(io, gpa, path)) |n| .{ .path = path, .n = n, .err = null } else |err| .{ .path = path, .n = 0, .err = err };
    results.putOne(io, r) catch {};
}

pub fn main(init: std.process.Init) !void {
    const io = init.io;
    const args = try init.minimal.args.toSlice(init.arena.allocator());
    const paths = args[1..];
    const buffer = try init.arena.allocator().alloc(Result, @max(paths.len, 1));
    var results: Io.Queue(Result) = .init(buffer);
    var group: Io.Group = .init;
    for (paths) |p| try group.concurrent(io, worker, .{ io, init.gpa, p, &results });
    var buf: [4096]u8 = undefined;
    var out: Io.File.Writer = .init(.stdout(), io, &buf);
    const w = &out.interface;
    var total: usize = 0;
    for (paths) |_| {
        const r = try results.getOne(io);
        if (r.err) |err| {
            try w.print("{s}: {s}\n", .{ r.path, if (err == error.Empty) "empty" else @errorName(err) });
            continue;
        }
        total += r.n;
        try w.print("{s}: {d}\n", .{ r.path, r.n });
    }
    try group.await(io);
    try w.print("total: {d}\n", .{total});
    try w.flush();
}
