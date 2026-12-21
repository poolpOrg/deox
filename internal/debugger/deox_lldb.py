# The lldb side of the deox debugger support (docs/debugging.md): values
# printed as the source writes them, and the tasks of the program with
# their stacks. It follows deox_core.py in one script:
#
#   (lldb) command script import /path/to/deox_lldb.py
#
# lldb has no way to show another stack in place of a thread's, so a
# parked task's stack is printed (deox-task N) by its frame pointers,
# functions and lines without the locals.

import lldb

_dx_info = DeoxInfo()
_dx_formatter = DeoxFormatter(_dx_info)
_dx_loaded = set()

_DX_KNOWN = ("dx_string", "dx_rune", "dx_unit_", "dx_chan", "dx_u8", "dx_i8", "dx_f16", "dx_bf16")


def _dx_load(target):
    """Reads what the modules of the target say about themselves, once."""
    for module in target.module_iter():
        spec = module.GetFileSpec()
        path = spec.fullpath if spec.IsValid() else None
        if not path or path in _dx_loaded:
            continue
        _dx_loaded.add(path)
        blob = deox_read_elf_section(path)
        if not blob:
            # Mach-O: the section of the data segment.
            seg = module.FindSection("__DATA")
            sec = seg.FindSubSection("__deox_dbg") if seg.IsValid() else None
            if sec is not None and sec.IsValid():
                data = sec.GetSectionData()
                err = lldb.SBError()
                blob = data.ReadRawData(err, 0, data.GetByteSize()) or b""
        if blob:
            _dx_info.add(bytes(blob))


class LldbValue(object):
    """An SBValue as DeoxFormatter wants it."""

    def __init__(self, v):
        # Never the children this script makes up for a collection.
        self.v = v.GetNonSyntheticValue()

    @staticmethod
    def _name(t):
        for _ in range(16):
            n = t.GetUnqualifiedType().GetName() or ""
            if n.startswith("struct "):
                n = n[7:]
            if t.IsTypedefType():
                if n.startswith("dxt_") or n in _DX_KNOWN or n in _dx_info.types:
                    return n
                t = t.GetTypedefedType()
                continue
            if t.GetTypeClass() in (lldb.eTypeClassStruct, lldb.eTypeClassUnion):
                return n or None
            if n in ("f16", "bf16") and t.GetByteSize() == 2:
                return n
            return None
        return None

    def type_name(self):
        return self._name(self.v.GetType())

    def _canonical(self):
        return self.v.GetType().GetCanonicalType()

    def is_pointer(self):
        return self._canonical().IsPointerType()

    def pointee_name(self):
        t = self.v.GetType()
        for _ in range(16):
            if t.IsPointerType():
                return self._name(t.GetPointeeType())
            if not t.IsTypedefType():
                return None
            t = t.GetTypedefedType()
        return None

    def is_null(self):
        return self.v.GetValueAsUnsigned(0) == 0

    def address_value(self):
        return self.v.GetValueAsUnsigned(0)

    def deref(self):
        return LldbValue(self.v.Dereference())

    def location(self):
        return self.v.GetLoadAddress()

    def field(self, name):
        child = self.v.GetChildMemberWithName(name)
        if not child.IsValid():
            raise ValueError("no member %s" % name)
        return LldbValue(child)

    def field_names(self):
        t = self._canonical()
        return [t.GetFieldAtIndex(i).GetName() for i in range(t.GetNumberOfFields())]

    def has_field(self, name):
        return name in self.field_names()

    def index(self, i):
        if self._canonical().IsPointerType():
            # The i-th element after the pointer: a child of a pointer to
            # a struct would be a member of the struct.
            t = self.v.GetType()
            for _ in range(16):
                if t.IsPointerType():
                    break
                t = t.GetTypedefedType()
            elem = t.GetPointeeType()
            target = self.v.GetTarget()
            addr = self.v.GetValueAsUnsigned(0) + i * elem.GetByteSize()
            v = target.CreateValueFromAddress("[%d]" % i, lldb.SBAddress(addr, target), elem)
            if not v.IsValid():
                raise ValueError("no element %d" % i)
            return LldbValue(v)
        return LldbValue(self.v.GetChildAtIndex(i))

    def array_length(self):
        return self.v.GetNumChildren()

    def to_int(self):
        t = self._canonical()
        if t.GetTypeFlags() & lldb.eTypeIsSigned:
            return self.v.GetValueAsSigned(0)
        return self.v.GetValueAsUnsigned(0)

    def bits16(self):
        err = lldb.SBError()
        bits = self.v.GetData().GetUnsignedInt16(err, 0)
        if not err.Success():
            raise ValueError("cannot read the bits of a 16-bit float")
        return bits

    def native(self):
        return self.v.GetValue() or self.v.GetSummary() or "{...}"

    def strip_typedef(self):
        t = self.v.GetType()
        if not t.IsTypedefType():
            return None
        return LldbValue(self.v.Cast(t.GetTypedefedType()))

    def cast_pointer(self, struct_name):
        t = self.v.GetTarget().FindFirstType(struct_name)
        if not t.IsValid():
            return None
        return LldbValue(self.v.Cast(t.GetPointerType()))

    def read(self, addr, n):
        err = lldb.SBError()
        data = self.v.GetProcess().ReadMemory(addr, n, err)
        if not err.Success():
            raise ValueError("cannot read %d bytes at 0x%x" % (n, addr))
        return bytes(data)

    def symbol_at(self, addr):
        return _dx_symbol_at(self.v.GetTarget(), addr)


def _dx_symbol_at(target, addr):
    a = target.ResolveLoadAddress(addr)
    sym = a.GetSymbol()
    if not sym.IsValid() or sym.GetStartAddress().GetLoadAddress(target) != addr:
        return None
    return sym.GetName()


def deox_summary(valobj, internal_dict):
    """The summary of a value of the program: the value as the source
    writes it, or for a collection its type and length."""
    try:
        raw = valobj.GetNonSyntheticValue()
        _dx_load(raw.GetTarget())
        v = LldbValue(raw)
        if not _dx_formatter.handles(v):
            return None
        return _dx_formatter.summary(v) or _dx_formatter.format(v)
    except Exception as e:
        return "<unreadable: %s>" % e


class DeoxChildren(object):
    """The elements of a List, a Map, a Set, an array or a slice as
    children: a Map's are its keys and values in turn."""

    def __init__(self, valobj, internal_dict):
        self.valobj = valobj
        self.items = []

    def update(self):
        self.items = []
        try:
            _dx_load(self.valobj.GetTarget())
            v = LldbValue(self.valobj)
            kind, items = _dx_formatter.children(v)
            if kind is None:
                # Not a collection after all (the entry type of a Map
                # has a name like one): its own members.
                raw = v.v
                self.items = [(raw.GetChildAtIndex(i).GetName(), raw.GetChildAtIndex(i)) for i in range(raw.GetNumChildren())]
                return False
            for i, item in enumerate(items):
                if i >= DEOX_MAX_ELEMS:
                    break
                if kind == "map":
                    self.items.append(("key%d" % i, item[0].v))
                    self.items.append(("val%d" % i, item[1].v))
                else:
                    self.items.append(("[%d]" % i, item.v))
        except Exception:
            self.items = []
        return False

    def num_children(self):
        return len(self.items)

    def has_children(self):
        return True

    def get_child_index(self, name):
        for i, (n, _) in enumerate(self.items):
            if n == name:
                return i
        return -1

    def get_child_at_index(self, index):
        if index < 0 or index >= len(self.items):
            return None
        name, v = self.items[index]
        return v.CreateValueFromAddress(name, v.GetLoadAddress(), v.GetType()) if v.GetLoadAddress() != lldb.LLDB_INVALID_ADDRESS else v


# ---------------------------------------------------------------------------
# Tasks

def _dx_global(target, name):
    v = target.FindFirstGlobalVariable(name)
    if not v.IsValid():
        found = target.FindGlobalVariables(name, 1)
        v = found.GetValueAtIndex(0) if found.GetSize() else v
    if not v.IsValid():
        raise ValueError("cannot read the runtime's %s: the tasks need a program built with `deox build -g`, started" % name)
    return v


def _dx_word(process, addr):
    err = lldb.SBError()
    v = process.ReadPointerFromMemory(addr, err)
    if not err.Success():
        raise ValueError("cannot read memory at 0x%x" % addr)
    return v


def _dx_at(target, addr, type_name):
    """The struct of the runtime at addr."""
    t = target.FindFirstType(type_name)
    if not t.IsValid():
        raise ValueError("the program has no debug information for the runtime's %s: build it with `deox build -g`" % type_name)
    return target.CreateValueFromAddress(type_name, lldb.SBAddress(addr, target), t)


def _dx_member(v, *path):
    for name in path:
        v = v.GetChildMemberWithName(name)
    return v


def _dx_tasks(target, process):
    table = _dx_global(target, "dx_debug_layout")
    layout = DeoxLayout([table.GetChildAtIndex(i).GetValueAsSigned(0) for i in range(16)])
    if not layout.ok:
        raise ValueError("this program's runtime describes its tasks in a way this script does not know: use the script of the deox that built it (`deox lldb-script`)")
    main = _dx_global(target, "dx_main_task_ptr")
    task_type = main.GetType()
    sched = _dx_global(target, "dx_sched")
    size = _dx_member(sched, "stack_size").GetValueAsUnsigned(0)
    tasks = []
    main_addr = main.GetValueAsUnsigned(0)
    if main_addr:
        tasks.append((1, main))
    # The heads of the two lists are atomic pointers, which lldb does not
    # read as pointers: their words are read instead.
    slabs = []
    s = _dx_word(process, _dx_global(target, "dx_prof_slab_list").GetLoadAddress())
    while s != 0 and len(slabs) < 100000:
        rec = _dx_at(target, s, "dx_prof_slabs")
        slabs.append(_dx_member(rec, "base").GetValueAsUnsigned(0))
        s = _dx_member(rec, "next").GetValueAsUnsigned(0)
    slabs.reverse()
    for si, base in enumerate(slabs):
        for i in range(layout.slab):
            try:
                owner = _dx_word(process, base + (i + 1) * size - 8)
            except ValueError:
                continue
            if owner and owner != main_addr:
                tasks.append((2 + si * layout.slab + i, target.CreateValueFromAddress("task", lldb.SBAddress(base + (i + 1) * size - 8, target), task_type)))
    tasks = [(tid, t) for tid, t in tasks if _dx_member(t, "state").GetValueAsSigned(0) != layout.finished]
    # Which worker thread runs which task. A thread is a worker's for as
    # long as it runs tasks; one whose task stays in a foreign call may
    # have given its queues to another thread, and is listed all the same.
    running = {}
    seen = 0
    pt = _dx_word(process, _dx_global(target, "dx_prof_threads").GetLoadAddress())
    while pt != 0 and seen < 100000:
        seen += 1
        rec = _dx_at(target, pt, "dx_prof_thread")
        waddr = _dx_member(rec, "w").GetValueAsUnsigned(0)
        if _dx_member(rec, "kind").GetValueAsSigned(0) == layout.worker_kind and waddr != 0:
            w = _dx_at(target, waddr, "dx_worker")
            cur = _dx_member(w, "current").GetValueAsUnsigned(0)
            if cur:
                running[cur] = (_dx_member(w, "id").GetValueAsSigned(0), process.GetThreadByID(_dx_member(rec, "tid").GetValueAsSigned(0)))
        pt = _dx_member(rec, "next").GetValueAsUnsigned(0)
    return layout, tasks, running


def _dx_task_state(layout, t, running):
    addr = t.GetValueAsUnsigned(0)
    if addr in running:
        worker, thread = running[addr]
        text = "running on worker %d" % worker
        if _dx_member(t, "foreign").GetValueAsSigned(0) > 0:
            text = "in a foreign call on worker %d" % worker
        if thread.IsValid():
            text += " (thread #%d)" % thread.GetIndexID()
        return text
    state = _dx_member(t, "state").GetValueAsSigned(0)
    if state == layout.parked:
        return "parked: " + layout.waiting(_dx_member(t, "wait").GetValueAsSigned(0), _dx_member(t, "wait_on").GetValueAsUnsigned(0))
    if state == layout.runnable:
        return "runnable"
    return "running"


def _dx_code(process, arm64, addr):
    """A code address as arm64 keeps it, without the pointer
    authentication code that a signed return address carries in its top
    bits (#1952), by lldb's own mask of those bits: SBProcess.FixAddress
    where this lldb has it, else the code_mask register that lldb reads
    from a Linux process (lldb 18 has that and not FixAddress).
    Elsewhere it is the address. Where lldb gives neither, an address
    with bits above the 48th set is refused rather than masked: that it
    is signed and not a user address of a 52-bit address space is an
    assumption this script will not make."""
    if not arm64:
        return addr
    fix = getattr(process, "FixAddress", None)
    if fix is not None:
        return fix(addr)
    mask = _dx_code_mask(process)
    if mask:
        return addr & ~mask & 0xFFFFFFFFFFFFFFFF
    if addr >> 48:
        raise RuntimeError("return address 0x%x has bits above the 48th set and this lldb gives no pointer authentication mask (no SBProcess.FixAddress, no code_mask register) to strip them by" % addr)
    return addr


def _dx_code_mask(process):
    """The process's code_mask register, from any thread's innermost
    frame, or 0 where lldb shows none."""
    for thread in process:
        reg = thread.GetFrameAtIndex(0).FindRegister("code_mask")
        if reg.IsValid():
            return reg.GetValueAsUnsigned(0)
    return 0


def _dx_task_pcs(target, process, t, limit=64):
    """The return addresses up a parked task's stack, by its frame
    pointers, which a debug build keeps in every function."""
    ctx = _dx_member(t, "ctx")
    triple = target.GetTriple()
    arm64 = triple.startswith(("aarch64", "arm64"))
    if triple.startswith("x86_64"):
        sp = _dx_member(ctx, "rsp").GetValueAsUnsigned(0)
        pc, fp = _dx_word(process, sp), _dx_member(ctx, "rbp").GetValueAsUnsigned(0)
    elif arm64:
        pc, fp = _dx_code(process, arm64, _dx_member(ctx, "x30").GetValueAsUnsigned(0)), _dx_member(ctx, "x29").GetValueAsUnsigned(0)
    else:
        raise ValueError("the stack of a parked task is read on x86-64 and arm64 only")
    lo = _dx_member(t, "stack").GetValueAsUnsigned(0)
    hi = lo + _dx_member(t, "stack_size").GetValueAsUnsigned(0)
    out = [pc]
    while len(out) < limit and lo <= fp < hi - 16:
        try:
            nxt, ret = _dx_word(process, fp), _dx_word(process, fp + 8)
        except ValueError:
            break
        if ret < 4096:
            break
        out.append(_dx_code(process, arm64, ret) - 1)
        if nxt <= fp:
            break
        fp = nxt
    return out


def _dx_frames(target, pcs):
    """(source name, file:line) for each pc that is in a function of the
    program."""
    out = []
    for pc in pcs:
        a = target.ResolveLoadAddress(pc)
        fn = a.GetFunction()
        cname = fn.GetName() if fn.IsValid() else (a.GetSymbol().GetName() if a.GetSymbol().IsValid() else None)
        name = deox_source_function(_dx_info, cname)
        if name is None:
            continue
        le = a.GetLineEntry()
        where = "%s:%d" % (le.GetFileSpec().GetFilename(), le.GetLine()) if le.IsValid() else ""
        out.append((name, where))
    return out


def _dx_task_frames(target, process, t, running):
    addr = t.GetValueAsUnsigned(0)
    if addr in running:
        thread = running[addr][1]
        if not thread.IsValid():
            return []
        pcs = [f.GetPC() if f.GetFrameID() == 0 else f.GetPC() - 1 for f in thread.frames[:64]]
        return _dx_frames(target, pcs)
    return _dx_frames(target, _dx_task_pcs(target, process, t))


def deox_tasks(debugger, command, result, internal_dict):
    """deox-tasks: every task of the program, what it is doing and where."""
    target = debugger.GetSelectedTarget()
    process = target.GetProcess()
    try:
        _dx_load(target)
        layout, tasks, running = _dx_tasks(target, process)
        rows = []
        for tid, t in tasks:
            frames = _dx_task_frames(target, process, t, running)
            where = "%s at %s" % frames[0] if frames else ""
            rows.append((tid, _dx_task_state(layout, t, running), where))
        width = max([len(r[1]) for r in rows] + [5])
        result.AppendMessage("  %-4s %-*s %s" % ("Id", width, "State", "Where"))
        selected = process.GetSelectedThread().GetThreadID()
        for (tid, state, where), (_, t) in zip(rows, tasks):
            run = running.get(t.GetValueAsUnsigned(0))
            mark = "*" if run is not None and run[1].IsValid() and run[1].GetThreadID() == selected else " "
            result.AppendMessage("%s %-4d %-*s %s" % (mark, tid, width, state, where))
    except Exception as e:
        result.SetError(str(e))


def deox_task(debugger, command, result, internal_dict):
    """deox-task N: the stack of task N, functions and lines, innermost
first; deox-task all for every task. A running task is also a thread:
`thread select` it for its locals."""
    target = debugger.GetSelectedTarget()
    process = target.GetProcess()
    try:
        _dx_load(target)
        layout, tasks, running = _dx_tasks(target, process)
        words = command.split()
        if not words:
            result.SetError("usage: deox-task N, or deox-task all")
            return
        shown = 0
        for tid, t in tasks:
            if words[0] != "all" and str(tid) != words[0]:
                continue
            shown += 1
            result.AppendMessage("Task %d (%s):" % (tid, _dx_task_state(layout, t, running)))
            for i, (name, where) in enumerate(_dx_task_frames(target, process, t, running)):
                result.AppendMessage("  #%d %s at %s" % (i, name, where))
        if shown == 0:
            result.SetError("there is no task %s; deox-tasks lists them" % words[0])
    except Exception as e:
        result.SetError(str(e))


def deox_break(debugger, command, result, internal_dict):
    """deox-break NAME: a breakpoint on a function by its source name,
package.function or package.Type.method; on every instance when it is
generic."""
    target = debugger.GetSelectedTarget()
    _dx_load(target)
    name = command.strip()
    cnames = _dx_info.c_names(name) or (_dx_info.c_names("main." + name) if "." not in name else [])
    if not cnames:
        result.SetError("no function %s in the program; a name is package.function or package.Type.method" % name)
        return
    for cname in cnames:
        addrs = _dx_body_addresses(target, cname)
        if not addrs:
            bp = target.BreakpointCreateByName(cname)
            result.AppendMessage("Breakpoint %d: %s, %d location%s" % (bp.GetID(), name, bp.GetNumLocations(), "" if bp.GetNumLocations() == 1 else "s"))
            continue
        for addr in addrs:
            bp = target.BreakpointCreateBySBAddress(addr)
            le = addr.GetLineEntry()
            result.AppendMessage("Breakpoint %d: %s at %s:%d" % (bp.GetID(), name, le.GetFileSpec().GetFilename(), le.GetLine()))


def _dx_body_addresses(target, cname):
    """Where the body of each function named cname starts: the first
    code of a line after the one the function is declared on. lldb's own
    choice, by the line table alone, can fall in the stack check every
    function opens with, on the path taken only when the stack is full."""
    out = []
    for ctx in target.FindFunctions(cname):
        fn = ctx.GetFunction()
        if not fn.IsValid():
            continue
        start, end = fn.GetStartAddress(), fn.GetEndAddress()
        decl = start.GetLineEntry()
        cu = start.GetCompileUnit()
        if not decl.IsValid() or not cu.IsValid():
            continue
        lo, hi = start.GetFileAddress(), end.GetFileAddress()
        best = None
        for i in range(cu.GetNumLineEntries()):
            le = cu.GetLineEntryAtIndex(i)
            a = le.GetStartAddress().GetFileAddress()
            if lo <= a < hi and le.GetLine() > decl.GetLine() and le.GetFileSpec() == decl.GetFileSpec():
                if best is None or a < best.GetFileAddress():
                    best = le.GetStartAddress()
        if best is not None:
            out.append(best)
    return out


def deox_locals(debugger, command, result, internal_dict):
    """deox-locals: the arguments and locals of the selected frame under
their source names, of two with one name the innermost in scope.
`frame variable` shows the C names (total_1) and the compiler's
temporaries."""
    target = debugger.GetSelectedTarget()
    frame = target.GetProcess().GetSelectedThread().GetSelectedFrame()
    if not frame.IsValid():
        result.SetError("no frame selected")
        return
    _dx_load(target)
    recv = (_dx_info.funcs.get(frame.GetFunctionName() or "") or {}).get("r")
    here = frame.GetLineEntry().GetLine()
    frame_struct = frame.FindVariable("f_")
    seen, found = set(), []
    for v in frame.GetVariables(True, False, False, True):
        name = v.GetName() or ""
        if name != "self" and not name.startswith("p_"):
            continue
        src = recv if name == "self" and recv else deox_source_local(name, True)
        if src not in seen:
            seen.add(src)
            result.AppendMessage("%s = %s" % (src, _dx_text(v)))
    # Innermost scope first: lldb lists the locals outermost first.
    for v in reversed(list(frame.GetVariables(False, True, False, True))):
        name, in_frame = v.GetName() or "", False
        if name.endswith("_in_"):
            name, in_frame = name[:-4], True
        src = deox_source_local(name)
        line = v.GetDeclaration().GetLine()
        if src is None or src in seen or (here and line and line > here):
            continue
        seen.add(src)
        if in_frame:
            live = frame_struct.GetChildMemberWithName(name + "_live")
            if live.IsValid() and live.GetValueAsUnsigned(0) == 0:
                found.append((line, src, "<moved>"))
                continue
            v = frame_struct.GetChildMemberWithName(name)
            if not v.IsValid():
                continue
        found.append((line, src, _dx_text(v)))
    found.sort(key=lambda entry: entry[0])
    for _, src, text in found:
        result.AppendMessage("%s = %s" % (src, text))


def _dx_text(v):
    """A value as `frame variable` shows it, without its type and name."""
    raw = v.GetNonSyntheticValue()
    lv = LldbValue(raw)
    if _dx_formatter.handles(lv):
        if _dx_formatter.summary(lv) is not None:
            return _dx_formatter.format(lv)
        return deox_summary(v, None)
    return v.GetValue() or v.GetSummary() or "{...}"


def __lldb_init_module(debugger, internal_dict):
    module = __name__
    for command in (
        'type summary add -w deox -x "^(dxt_.*|dxu_.*|dx_string|dx_rune|dx_unit_|dx_u8|dx_i8|dx_f16|dx_bf16|f16|bf16)$" -F %s.deox_summary' % module,
        'type summary add -w deox -x "^(dxt_box_.*|dx_chan) \\*$" -F %s.deox_summary' % module,
        'type summary add -w deox -e -x "^dxt_(List|Map|Set|slice|arr[0-9]+)_.*$" -F %s.deox_summary' % module,
        'type synthetic add -w deox -x "^dxt_(List|Map|Set|slice|arr[0-9]+)_.*$" -l %s.DeoxChildren' % module,
        "type category enable deox",
        "command script add -o -f %s.deox_tasks deox-tasks" % module,
        "command script add -o -f %s.deox_task deox-task" % module,
        "command script add -o -f %s.deox_break deox-break" % module,
        "command script add -o -f %s.deox_locals deox-locals" % module,
    ):
        debugger.HandleCommand(command)
