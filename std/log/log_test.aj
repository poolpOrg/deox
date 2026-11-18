import "io"
import "strings"

struct Sink { lines: List[string] }

fn (s: inout Sink) write(data: string) -> Result[(), io.Error] {
    s.lines.push(data.copy())
    return Ok(())
}

@test fn logger_filters_and_formats() {
    var l = new(Sink{ lines: List[string]() }, "web")
    l.stamped = false
    l.debug("dropped")
    l.info("started")
    l.level = Level.Error
    l.warn("dropped too")
    l.error("boom")
    assert(l.dst.lines.len() == 2, f"{l.dst.lines.len()} lines")
    assert((l.dst.lines.get(0) or "") == "INFO web: started\n", l.dst.lines.get(0) or "")
    assert((l.dst.lines.get(1) or "") == "ERROR web: boom\n", l.dst.lines.get(1) or "")
    l.level = Level.Debug
    l.prefix = ""
    l.stamped = true
    l.debug("x")
    let stamped = l.dst.lines.get(2) or ""
    assert(strings.ends_with(stamped, "Z DEBUG x\n") && stamped.len() > 30, stamped)
}

@test fn levels_rank() {
    assert(Level.Debug.rank() < Level.Info.rank() && Level.Info.rank() < Level.Warn.rank() && Level.Warn.rank() < Level.Error.rank(), "order")
    assert(Level.Warn.name() == "WARN", "name")
    assert(format(Level.Warn, "p", "m", false) == "WARN p: m\n", "format")
    set_level(Level.Error)
    set_stamped(false)
    info("not shown")
    error("shown on stderr")
}
