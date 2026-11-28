// What std.Io offers: a concurrent task and two one-slot queues for the
// ping-pong, and a group of tasks, each adding one, for the storm.
const std = @import("std");
const Io = std.Io;

fn pinger(io: Io, a: *Io.Queue(i64), b: *Io.Queue(i64), n: i64) void {
    var i: i64 = 0;
    while (i < n) : (i += 1) {
        a.putOne(io, i) catch return;
        _ = b.getOne(io) catch return;
    }
}

fn one(sum: *std.atomic.Value(i64)) void {
    _ = sum.fetchAdd(1, .monotonic);
}

pub fn main(init: std.process.Init) !void {
    const io = init.io;
    var buf: [256]u8 = undefined;
    var out: Io.File.Writer = .init(.stdout(), io, &buf);
    const w = &out.interface;

    const n: i64 = 200000;
    var abuf: [1]i64 = undefined;
    var bbuf: [1]i64 = undefined;
    var a: Io.Queue(i64) = .init(&abuf);
    var b: Io.Queue(i64) = .init(&bbuf);
    var start = Io.Timestamp.now(io, .awake);
    var f = try io.concurrent(pinger, .{ io, &a, &b, n });
    var i: i64 = 0;
    while (i < n) : (i += 1) {
        _ = try a.getOne(io);
        try b.putOne(io, i);
    }
    f.await(io);
    try w.print("pingpong {d} round trips: {d} ms\n", .{ n, start.durationTo(Io.Timestamp.now(io, .awake)).toMilliseconds() });

    const m: i64 = 100000;
    var sum: std.atomic.Value(i64) = .init(0);
    start = Io.Timestamp.now(io, .awake);
    var group: Io.Group = .init;
    i = 0;
    while (i < m) : (i += 1) group.async(io, one, .{&sum});
    try group.await(io);
    try w.print("spawn storm {d} tasks: {d} ms (sum {d})\n", .{ m, start.durationTo(Io.Timestamp.now(io, .awake)).toMilliseconds(), sum.load(.monotonic) });
    try w.flush();
}
