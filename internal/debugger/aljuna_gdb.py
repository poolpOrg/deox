# The gdb side of the aljuna debugger support (docs/debugging.md): values
# printed as the source writes them, backtraces in source names without
# the runtime's frames, locals under their own names, breakpoints by
# source name, and the tasks of the program with their stacks. It follows
# aljuna_core.py in one script, which a debug build carries in its
# .debug_gdb_scripts section and `aljuna gdb-script` writes to a file.

import gdb
import gdb.unwinder
from gdb.FrameDecorator import FrameDecorator

# One state per gdb session, however many times the script is loaded (a
# program's own copy, then the file sourced from an init file).
if not hasattr(gdb, "_aljuna_state"):
    gdb._aljuna_state = {"info": AljunaInfo(), "loaded": set(), "view": None, "connected": False, "tasks_cmd": False}
_aj = gdb._aljuna_state
_aj_info = _aj["info"]
_aj_formatter = AljunaFormatter(_aj_info)


class GdbValue(object):
    """A gdb.Value as AljunaFormatter wants it."""

    def __init__(self, v):
        self.v = v

    @staticmethod
    def _name(t):
        for _ in range(16):
            t = t.unqualified()
            if t.code == gdb.TYPE_CODE_TYPEDEF:
                n = t.name
                if n and (n.startswith("ajt_") or n in ("aj_string", "aj_rune", "aj_unit_", "aj_chan", "aj_u8", "aj_i8") or n in _aj_info.types):
                    return n
                t = t.target()
                continue
            if t.code in (gdb.TYPE_CODE_STRUCT, gdb.TYPE_CODE_UNION):
                return t.tag or t.name
            return None
        return None

    def type_name(self):
        return self._name(self.v.type)

    def _stripped(self):
        return self.v.type.strip_typedefs()

    def is_pointer(self):
        return self._stripped().code == gdb.TYPE_CODE_PTR

    def pointee_name(self):
        t = self._stripped()
        return self._name(t.target()) if t.code == gdb.TYPE_CODE_PTR else None

    def is_null(self):
        return int(self.v) == 0

    def address_value(self):
        return int(self.v)

    def deref(self):
        return GdbValue(self.v.dereference())

    def location(self):
        return int(self.v.address)

    def field(self, name):
        return GdbValue(self.v[name])

    def field_names(self):
        return [f.name for f in self._stripped().fields()]

    def has_field(self, name):
        t = self._stripped()
        return t.code == gdb.TYPE_CODE_STRUCT and any(f.name == name for f in t.fields())

    def index(self, i):
        if self._stripped().code == gdb.TYPE_CODE_PTR:
            return GdbValue((self.v + i).dereference())
        return GdbValue(self.v[i])

    def array_length(self):
        lo, hi = self._stripped().range()
        return hi - lo + 1

    def to_int(self):
        return int(self.v)

    def native(self):
        return self.v.format_string(raw=True)

    def strip_typedef(self):
        t = self.v.type.unqualified()
        if t.code != gdb.TYPE_CODE_TYPEDEF:
            return None
        return GdbValue(self.v.cast(t.target()))

    def cast_pointer(self, struct_name):
        try:
            return GdbValue(self.v.cast(gdb.lookup_type("struct " + struct_name).pointer()))
        except gdb.error:
            return None

    def read(self, addr, n):
        return bytes(gdb.selected_inferior().read_memory(addr, n))

    def symbol_at(self, addr):
        return _aj_symbol_at(addr)


def _aj_symbol_at(addr):
    """The symbol that starts exactly at addr, None when there is none."""
    try:
        text = gdb.execute("info symbol 0x%x" % addr, to_string=True)
    except gdb.error:
        return None
    words = text.split()
    if len(words) < 2 or words[0] == "No" or words[1] == "+":
        return None
    return words[0]


# ---------------------------------------------------------------------------
# Pretty-printers

class AljunaPrinter(object):
    """A value on one line, as the source would write it."""

    def __init__(self, v):
        self.val = v

    def to_string(self):
        return _aj_formatter.format(self.val)


class AljunaCollectionPrinter(object):
    """A collection: its type and length, then its elements as children,
    which a front end can fold."""

    def __init__(self, v, hint):
        self.val = v
        self.hint = hint

    def to_string(self):
        return _aj_formatter.summary(self.val)

    def display_hint(self):
        return self.hint

    def children(self):
        kind, items = _aj_formatter.children(self.val)
        for i, item in enumerate(items):
            if kind == "map":
                yield "key%d" % i, item[0].v
                yield "val%d" % i, item[1].v
            else:
                yield "[%d]" % i, item.v


def _aj_ascii_only():
    """Whether gdb's terminal takes only ASCII: a string of any other
    characters cannot be handed to it."""
    try:
        return gdb.host_charset().upper().replace("-", "") != "UTF8"
    except (AttributeError, gdb.error):
        return True


def aljuna_lookup(val):
    try:
        _aj_formatter.ascii_only = _aj_ascii_only()
        v = GdbValue(val)
        if not _aj_formatter.handles(v):
            return None
        if _aj_formatter.summary(v) is not None:
            kind, _ = _aj_formatter.children(v)
            return AljunaCollectionPrinter(v, kind)
        return AljunaPrinter(v)
    except Exception:
        return None


aljuna_lookup.__name__ = "aljuna"


def _aj_register_printers():
    printers = gdb.pretty_printers
    for p in list(printers):
        if getattr(p, "__name__", "") == "aljuna":
            printers.remove(p)
    printers.insert(0, aljuna_lookup)


# ---------------------------------------------------------------------------
# What a debug build says about itself

def _aj_load(objfile):
    path = getattr(objfile, "filename", None)
    if not path or path in _aj["loaded"]:
        return
    _aj["loaded"].add(path)
    blob = aljuna_read_elf_section(path)
    if blob:
        _aj_info.add(blob)
        _aj_task_commands()
        _aj_skip_runtime()


def _aj_skip_runtime():
    """Makes `step` go over the runtime's functions and the generated
    glue instead of into them: a step into a call lands in the function
    called, not in the checked addition on the way."""
    if _aj.get("skips"):
        return
    _aj["skips"] = True
    for pattern in ("*/aj.h", "*/aj.c", "*.aj.c"):
        try:
            gdb.execute("skip -gfile " + pattern, to_string=True)
        except gdb.error:
            pass


def _aj_new_objfile(event):
    _aj_load(event.new_objfile)


def _aj_stopped(event):
    # The view of a parked task is of a program that has not moved since.
    if _aj["view"] is not None:
        _aj["view"] = None
        gdb.invalidate_cached_frames()


# ---------------------------------------------------------------------------
# Frames: source names, no runtime frames, locals under their own names

def _aj_frame_vars(frame):
    """The arguments and the locals of a frame under their source names:
    (args, locals), each a list of (name, gdb.Value or None for a local
    that was moved out of or is not yet set). Of two locals with one name
    the innermost in scope is kept; a local declared further down is not
    listed."""
    try:
        block = frame.block()
    except RuntimeError:
        return [], []
    recv = (_aj_info.funcs.get(frame.name() or "") or {}).get("r")
    here = frame.find_sal().line
    frame_struct = None
    seen = set()
    args, found = [], []
    while block is not None:
        for sym in block:
            if sym.is_argument:
                if sym.name != "self" and not sym.name.startswith("p_"):
                    # The environment of a closure, the record of a spawn.
                    continue
                src = recv if sym.name == "self" and recv else aljuna_source_local(sym.name, True)
                if src not in seen:
                    seen.add(src)
                    args.append((src, sym.value(frame)))
                continue
            if not sym.is_variable or sym.addr_class == gdb.SYMBOL_LOC_STATIC:
                continue
            name, in_frame = sym.name, False
            if name.endswith("_in_"):
                name, in_frame = name[:-4], True
            src = aljuna_source_local(name)
            if src is None or src in seen:
                continue
            if here and sym.line and sym.line > here:
                continue
            seen.add(src)
            if not in_frame:
                found.append((sym.line, src, sym.value(frame)))
                continue
            try:
                if frame_struct is None:
                    frame_struct = frame.read_var("f_")
                fields = [f.name for f in frame_struct.type.strip_typedefs().fields()]
                if name + "_live" in fields and not bool(frame_struct[name + "_live"]):
                    found.append((sym.line, src, None))
                else:
                    found.append((sym.line, src, frame_struct[name]))
            except (ValueError, gdb.error):
                pass
        if block.function is not None:
            break
        block = block.superblock
    found.sort(key=lambda entry: entry[0])
    return args, [(src, value) for _, src, value in found]


class _AjSym(object):
    def __init__(self, name, value):
        self.name, self.val = name, value

    def symbol(self):
        return self.name

    def value(self):
        return self.val


class AljunaFrameDecorator(FrameDecorator):
    def __init__(self, frame_object):
        super(AljunaFrameDecorator, self).__init__(frame_object)
        self.frame = frame_object.inferior_frame()

    def function(self):
        name = self.frame.name()
        return aljuna_source_function(_aj_info, name) or name or super(AljunaFrameDecorator, self).function()

    def frame_args(self):
        if aljuna_source_function(_aj_info, self.frame.name()) is None:
            return super(AljunaFrameDecorator, self).frame_args()
        return [_AjSym(n, v) for n, v in _aj_frame_vars(self.frame)[0]]

    def frame_locals(self):
        if aljuna_source_function(_aj_info, self.frame.name()) is None:
            return super(AljunaFrameDecorator, self).frame_locals()
        return [_AjSym(n, v) for n, v in _aj_frame_vars(self.frame)[1] if v is not None]


def _aj_hidden(frame):
    """Whether a backtrace of the program leaves this frame out."""
    name = frame.name()
    sal = frame.find_sal()
    filename = sal.symtab.filename if sal.symtab else None
    if aljuna_source_function(_aj_info, name) is not None:
        # A function of the program, unless this is the C that leads to
        # it under the LLVM backend, which is on the generated file's
        # own lines.
        return aljuna_is_runtime_function(None, filename)
    if name is None:
        # The end of a task's stack: no caller, no code.
        return frame.pc() == 0 or frame.older() is None
    return aljuna_is_runtime_function(name, filename)


class AljunaFrameFilter(object):
    """Backtraces of an aljuna program: source names, and neither the
    runtime's frames nor the glue between two functions. `bt -no-filters`
    shows everything."""

    def __init__(self):
        self.name = "aljuna"
        self.priority = 100
        self.enabled = True

    def filter(self, frames):
        if not _aj_info.funcs:
            return frames
        return self._filter(frames)

    def _filter(self, frames):
        view = _aj["view"]
        # Under the view of a parked task's stack, the frame the thread
        # is really in comes first, with what was inlined into it.
        real = view is not None and gdb.selected_thread().global_num == view["thread"]
        for f in frames:
            frame = f.inferior_frame()
            if real:
                real = frame.type() == gdb.INLINE_FRAME
                continue
            try:
                if _aj_hidden(frame):
                    continue
            except gdb.error:
                pass
            yield AljunaFrameDecorator(f)


def _aj_format(value):
    return "<moved>" if value is None else value.format_string()


class AljunaLocals(gdb.Command):
    """aljuna-locals: the arguments and locals of the selected frame under
their source names, of two with one name the innermost in scope.
`info locals` shows the C names (total_1) and the compiler's temporaries."""

    def __init__(self):
        super(AljunaLocals, self).__init__("aljuna-locals", gdb.COMMAND_STACK)

    def invoke(self, arg, from_tty):
        args, found = _aj_frame_vars(gdb.selected_frame())
        if not args and not found:
            print("No locals.")
        for name, value in args + found:
            print("%s = %s" % (name, _aj_format(value)))


class AljunaBreak(gdb.Command):
    """aljuna-break NAME: a breakpoint on a function by its source name,
package.function or package.Type.method; on every instance when it is
generic. `break main.parse` does the same for a function that is not
generic; this also takes a path with a slash and a generic function."""

    def __init__(self):
        super(AljunaBreak, self).__init__("aljuna-break", gdb.COMMAND_BREAKPOINTS)

    def invoke(self, arg, from_tty):
        name = arg.strip()
        if not name:
            raise gdb.GdbError("usage: aljuna-break PACKAGE.FUNCTION")
        cnames = _aj_info.c_names(name)
        if not cnames and "." not in name:
            cnames = _aj_info.c_names("main." + name)
        if not cnames:
            raise gdb.GdbError("no function %s in the program; a name is package.function or package.Type.method" % name)
        for cname in cnames:
            gdb.execute("break " + cname, from_tty)

    def complete(self, text, word):
        return sorted(n for n in _aj_info.by_source if n.startswith(text))[:200]


# ---------------------------------------------------------------------------
# Tasks

def _aj_arch():
    name = gdb.selected_inferior().architecture().name()
    if "x86-64" in name or "x86_64" in name:
        return "x86-64"
    if "aarch64" in name:
        return "aarch64"
    return None


def _aj_eval(expr):
    try:
        return gdb.parse_and_eval(expr)
    except gdb.error as e:
        raise gdb.GdbError("cannot read the runtime's %s (%s): the tasks need a program built with `aljuna build -g`, started" % (expr, e))


def _aj_layout():
    table = _aj_eval("aj_debug_layout")
    layout = AljunaLayout([int(table[i]) for i in range(16)])
    if not layout.ok:
        raise gdb.GdbError("this program's runtime describes its tasks in a way this script does not know (version %d, want %d): use the script of the aljuna that built it (`aljuna gdb-script`)" % (int(table[0]), AljunaLayout.VERSION))
    return layout


def _aj_read_word(addr):
    return int.from_bytes(bytes(gdb.selected_inferior().read_memory(addr, 8)), "little")


class _AjTask(object):
    def __init__(self, tid, ptr):
        self.id = tid
        self.ptr = ptr
        self.worker = None
        self.thread = None

    def saved(self):
        """The registers a parked task resumes with, as the caller of the
        context switch has them: the switch saved the callee-saved ones
        and the stack pointer, and returns to what lies on the stack."""
        ctx = self.ptr["ctx"]
        arch = _aj_arch()
        if arch == "x86-64":
            sp = int(ctx["rsp"])
            regs = {"rip": _aj_read_word(sp), "rsp": sp + 8}
            for r in ("rbx", "rbp", "r12", "r13", "r14", "r15"):
                regs[r] = int(ctx[r])
            return regs
        if arch == "aarch64":
            regs = {"pc": int(ctx["x30"]), "sp": int(ctx["sp"]), "x29": int(ctx["x29"]), "x30": int(ctx["x30"])}
            for i in range(10):
                regs["x%d" % (19 + i)] = int(ctx["x19_x28"][i])
            return regs
        raise gdb.GdbError("the stack of a parked task is read on x86-64 and arm64 only")

    def pcs(self, limit=64):
        """The return addresses up a parked task's stack, by its frame
        pointers, which a debug build keeps in every function."""
        regs = self.saved()
        pc, fp = (regs["rip"], regs["rbp"]) if "rip" in regs else (regs["pc"], regs["x29"])
        lo = int(self.ptr["stack"])
        hi = lo + int(self.ptr["stack_size"])
        out = [pc]
        while len(out) < limit and lo <= fp < hi - 16:
            try:
                nxt, ret = _aj_read_word(fp), _aj_read_word(fp + 8)
            except gdb.MemoryError:
                break
            if ret < 4096:
                break
            out.append(ret - 1)
            if nxt <= fp:
                break
            fp = nxt
        return out


def _aj_where(pcs):
    """The innermost function of the program among pcs, with its line."""
    for pc in pcs:
        try:
            block = gdb.block_for_pc(pc)
        except RuntimeError:
            block = None
        while block is not None and block.function is None:
            block = block.superblock
        if block is None:
            continue
        name = aljuna_source_function(_aj_info, block.function.name)
        if name is None:
            continue
        sal = gdb.find_pc_line(pc)
        if sal.symtab is not None:
            return "%s at %s:%d" % (name, sal.symtab.filename.rsplit("/", 1)[-1], sal.line)
        return name
    return ""


def _aj_tasks():
    """Every live task: the main task, then the owner of each stack of
    each slab, which is how the runtime's own task dump finds them."""
    layout = _aj_layout()
    main = _aj_eval("aj_main_task_ptr")
    task_type = main.type
    size = int(_aj_eval("aj_sched.stack_size"))
    tasks = []
    if int(main) != 0:
        tasks.append(_AjTask(1, main))
    slabs = []
    s = _aj_eval("(aj_prof_slabs *)aj_prof_slab_list")
    while int(s) != 0 and len(slabs) < 100000:
        slabs.append(int(s.dereference()["base"]))
        s = s.dereference()["next"]
    slabs.reverse()
    for si, base in enumerate(slabs):
        for i in range(layout.slab):
            try:
                owner = _aj_read_word(base + (i + 1) * size - 8)
            except gdb.MemoryError:
                continue
            if owner != 0 and owner != int(main):
                tasks.append(_AjTask(2 + si * layout.slab + i, gdb.Value(owner).cast(task_type)))
    tasks = [t for t in tasks if int(t.ptr["state"]) != layout.finished]
    # Which worker runs which task, and on which thread.
    lwp = {}
    pt = _aj_eval("(aj_prof_thread *)aj_prof_threads")
    while int(pt) != 0 and len(lwp) < 100000:
        rec = pt.dereference()
        if int(rec["kind"]) == layout.worker_kind and int(rec["w"]) != 0:
            lwp[int(rec["w"])] = int(rec["tid"])
        pt = rec["next"]
    threads = {}
    for th in gdb.selected_inferior().threads():
        threads[th.ptid[1]] = th
    sched = _aj_eval("aj_sched")
    running = {}
    for i in range(int(sched["nworkers"])):
        w = sched["workers"][i]
        if int(w) == 0:
            continue
        cur = int(w.dereference()["current"])
        if cur:
            running[cur] = (int(w.dereference()["id"]), threads.get(lwp.get(int(w))))
    for t in tasks:
        if int(t.ptr) in running:
            t.worker, t.thread = running[int(t.ptr)]
    return layout, tasks


def _aj_describe(layout, t):
    state = int(t.ptr["state"])
    if t.worker is not None:
        text = "running on worker %d" % t.worker
        if int(t.ptr["foreign"]) > 0:
            text = "in a foreign call on worker %d" % t.worker
        if t.thread is not None:
            text += " (thread %d)" % t.thread.num
        return text
    if state == layout.parked:
        return "parked: " + layout.waiting(int(t.ptr["wait"]), int(t.ptr["wait_on"]))
    if state == layout.runnable:
        return "runnable"
    return "running"


def _aj_task_where(t):
    if t.worker is not None:
        if t.thread is None:
            return ""
        keep = gdb.selected_thread(), gdb.selected_frame() if gdb.selected_thread() is not None else None
        try:
            t.thread.switch()
            pcs = []
            f = gdb.newest_frame()
            while f is not None and len(pcs) < 64:
                pcs.append(f.pc() if f.level() == 0 else f.pc() - 1)
                f = f.older()
            return _aj_where(pcs)
        except gdb.error:
            return ""
        finally:
            if keep[0] is not None:
                keep[0].switch()
                try:
                    keep[1].select()
                except gdb.error:
                    pass
    try:
        return _aj_where(t.pcs()) or "(not started)"
    except (gdb.error, gdb.MemoryError):
        return ""


def _aj_current_task(tasks):
    """The task the user is looking at: the one in view, else the one the
    selected thread runs."""
    view = _aj["view"]
    th = gdb.selected_thread()
    if view is not None and th is not None and view["thread"] == th.global_num:
        return view["task"]
    for t in tasks:
        if t.thread is not None and th is not None and t.thread.global_num == th.global_num:
            return t.id
    return None


def _aj_list_tasks():
    layout, tasks = _aj_tasks()
    current = _aj_current_task(tasks)
    rows = [(t, _aj_describe(layout, t), _aj_task_where(t)) for t in tasks]
    width = max([len(r[1]) for r in rows] + [5])
    print("  %-4s %-*s %s" % ("Id", width, "State", "Where"))
    for t, state, where in rows:
        print("%s %-4d %-*s %s" % ("*" if t.id == current else " ", t.id, width, state, where))


class _AjFrameId(object):
    def __init__(self, sp, pc):
        self.sp, self.pc = sp, pc


class AljunaTaskUnwinder(gdb.unwinder.Unwinder):
    """While a parked task is in view, the thread's innermost frame is
    given that task's saved registers for a caller, so that everything
    above it is the task's stack and gdb walks it as any other."""

    def __init__(self):
        super(AljunaTaskUnwinder, self).__init__("aljuna-task")

    def __call__(self, pending):
        view = _aj["view"]
        if view is None:
            return None
        try:
            th = gdb.selected_thread()
            if th is None or th.global_num != view["thread"]:
                return None
            sp = pending.read_register(view["sp"])
            pc = pending.read_register(view["pc"])
            if int(sp) != view["real_sp"]:
                return None
            # gdb refuses a caller whose frame lies below its callee's,
            # and a task's stack may lie anywhere, so this frame is said
            # to be just under the task's.
            info = pending.create_unwind_info(_AjFrameId(view["regs"][view["sp"]] - 16, int(pc)))
            for name, value in view["regs"].items():
                info.add_saved_register(name, gdb.Value(value).cast(pending.read_register(name).type))
            return info
        except gdb.error:
            return None


def _aj_clear_view():
    if _aj["view"] is not None:
        _aj["view"] = None
        gdb.invalidate_cached_frames()


def _aj_view(t):
    """Makes the selected thread show the stack of the parked task t, and
    selects its innermost frame of the program."""
    _aj_clear_view()
    regs = t.saved()
    arch = _aj_arch()
    sp_name, pc_name = ("rsp", "rip") if arch == "x86-64" else ("sp", "pc")
    real_sp = int(gdb.newest_frame().read_register(sp_name))
    _aj["view"] = {"task": t.id, "thread": gdb.selected_thread().global_num, "regs": regs, "real_sp": real_sp, "sp": sp_name, "pc": pc_name}
    gdb.invalidate_cached_frames()
    frame = gdb.newest_frame()
    while frame is not None and frame.type() == gdb.INLINE_FRAME:
        frame = frame.older()
    frame = frame.older() if frame is not None else None
    if frame is None:
        _aj_clear_view()
        raise gdb.GdbError("gdb could not walk the stack of task %d" % t.id)
    best = frame
    f = frame
    for _ in range(64):
        if f is None:
            break
        if aljuna_source_function(_aj_info, f.name()) is not None:
            best = f
            break
        f = f.older()
    best.select()


def _aj_find_task(spec):
    layout, tasks = _aj_tasks()
    try:
        tid = int(spec)
    except ValueError:
        raise gdb.GdbError("a task is named by its number in `aljuna-tasks`; got %r" % spec)
    for t in tasks:
        if t.id == tid:
            return layout, t
    raise gdb.GdbError("there is no task %d; `aljuna-tasks` lists them" % tid)


def _aj_select_task(t, quiet=False):
    if t.worker is not None:
        _aj_clear_view()
        if t.thread is None:
            raise gdb.GdbError("task %d is running on worker %d, whose thread gdb does not show" % (t.id, t.worker))
        t.thread.switch()
        if not quiet:
            print("[task %d is running on thread %d]" % (t.id, t.thread.num))
            gdb.execute("frame")
        return
    _aj_view(t)
    if not quiet:
        gdb.execute("frame")


def _aj_task_command(arg):
    words = arg.split()
    if not words:
        layout, tasks = _aj_tasks()
        current = _aj_current_task(tasks)
        if current is None:
            print("The selected thread runs no task.")
        else:
            for t in tasks:
                if t.id == current:
                    print("[Current task is %d: %s]" % (t.id, _aj_describe(layout, t)))
        return
    if words[0] == "off":
        _aj_clear_view()
        gdb.execute("frame")
        return
    if words[0] == "apply":
        if len(words) < 2:
            raise gdb.GdbError("usage: task apply (all|N...) COMMAND")
        layout, tasks = _aj_tasks()
        ids, rest = [], 2
        if words[1] != "all":
            rest = 1
            while rest < len(words) and words[rest].isdigit():
                ids.append(int(words[rest]))
                rest += 1
            tasks = [t for t in tasks if t.id in ids]
        command = " ".join(words[rest:]) or "bt"
        keep_thread = gdb.selected_thread()
        keep_view = _aj["view"]
        try:
            for t in tasks:
                print("\nTask %d (%s):" % (t.id, _aj_describe(layout, t)))
                try:
                    _aj_select_task(t, quiet=True)
                    gdb.execute(command)
                except gdb.error as e:
                    print("  %s" % e)
                finally:
                    _aj_clear_view()
                    if keep_thread is not None:
                        keep_thread.switch()
        finally:
            _aj["view"] = keep_view
            gdb.invalidate_cached_frames()
        return
    _, t = _aj_find_task(words[0])
    _aj_select_task(t)


_AJ_TASK_DOC = """task N: look at task N. A running task is the thread of its worker, which
is selected. A parked or runnable one has no thread: its stack is shown in
place of the selected thread's, for bt, frame, up, down and the locals,
until `task off`, another task, or the program runs again.
task: say which task is selected.
task apply all COMMAND, task apply N... COMMAND: run COMMAND (bt when
none is given) for every task, or for those named."""


class AljunaTasks(gdb.Command):
    """aljuna-tasks (and `info tasks`): every task of the program, what it
is doing (running on a worker, runnable, or parked and on what) and where
in the source it is."""

    def __init__(self, name):
        super(AljunaTasks, self).__init__(name, gdb.COMMAND_STATUS)

    def invoke(self, arg, from_tty):
        _aj_list_tasks()


class AljunaTask(gdb.Command):
    __doc__ = _AJ_TASK_DOC

    def __init__(self, name):
        super(AljunaTask, self).__init__(name, gdb.COMMAND_STACK)

    def invoke(self, arg, from_tty):
        _aj_task_command(arg)


def _aj_task_commands():
    """`info tasks` and `task` are gdb's words for Ada's tasks; they become
    aljuna's once a program built by aljuna is loaded."""
    if _aj["tasks_cmd"]:
        return
    _aj["tasks_cmd"] = True
    AljunaTasks("info tasks")
    AljunaTask("task")


# ---------------------------------------------------------------------------

_aj_register_printers()
gdb.frame_filters["aljuna"] = AljunaFrameFilter()
gdb.unwinder.register_unwinder(None, AljunaTaskUnwinder(), replace=True)
AljunaLocals()
AljunaBreak()
AljunaTasks("aljuna-tasks")
AljunaTask("aljuna-task")
if not _aj["connected"]:
    _aj["connected"] = True
    gdb.events.new_objfile.connect(_aj_new_objfile)
    gdb.events.cont.connect(_aj_stopped)
for _aj_objfile in gdb.objfiles():
    _aj_load(_aj_objfile)
