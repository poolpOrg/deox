# The part of the deox debugger support that gdb and lldb share: reading
# what a debug build says about itself (the .deox_debug section, written
# by internal/cgen/debuginfo.go), turning C names back into source names,
# and writing a value the way the source would. Each debugger's script
# wraps its own values in an object with the few methods used here (see
# GdbValue and LldbValue) and is appended to this text; nothing here
# imports a debugger.

import json
import re
import struct

DEOX_DEBUG_SECTION = ".deox_debug"
DEOX_MAX_ELEMS = 200
DEOX_MAX_DEPTH = 8
DEOX_MAX_STRING = 4096


class DeoxInfo(object):
    """What the debug builds loaded so far say about their types, functions
    and method tables, merged over their translation units."""

    def __init__(self):
        self.types = {}
        self.funcs = {}
        self.vtables = {}
        self.by_source = {}

    def add(self, blob):
        """Adds the content of a section: JSON texts, each ended by a NUL."""
        for part in blob.split(b"\0"):
            part = part.strip()
            if not part:
                continue
            try:
                unit = json.loads(part.decode("utf-8"))
            except ValueError:
                continue
            self.types.update(unit.get("types") or {})
            self.vtables.update(unit.get("vtables") or {})
            for cname, f in (unit.get("funcs") or {}).items():
                self.funcs[cname] = f
                self.by_source.setdefault(f["n"], set()).add(cname)

    def c_names(self, source):
        """The C functions a source name stands for: the function itself,
        and every instance when it is generic."""
        found = set(self.by_source.get(source, ()))
        for name, cnames in self.by_source.items():
            if name.startswith(source + "["):
                found |= cnames
        # A thunk is how a function is called as a value, not the function.
        return sorted(c for c in found if not c.startswith("dxfr_"))


def deox_read_elf_section(path, name=DEOX_DEBUG_SECTION):
    """The bytes of a section of a 64-bit ELF file, b"" when there is none
    or the file is something else."""
    try:
        with open(path, "rb") as f:
            head = f.read(64)
            if len(head) < 64 or head[:4] != b"\x7fELF" or head[4] != 2:
                return b""
            order = "<" if head[5] == 1 else ">"
            shoff, = struct.unpack_from(order + "Q", head, 0x28)
            shentsize, shnum, shstrndx = struct.unpack_from(order + "HHH", head, 0x3A)
            if shoff == 0 or shentsize < 64 or shnum == 0 or shnum > 65535:
                return b""
            f.seek(shoff)
            table = f.read(shentsize * shnum)
            sections = []
            for i in range(shnum):
                sh = table[i * shentsize:(i + 1) * shentsize]
                if len(sh) < 64:
                    return b""
                nm, = struct.unpack_from(order + "I", sh, 0)
                flags, = struct.unpack_from(order + "Q", sh, 0x08)
                off, size = struct.unpack_from(order + "QQ", sh, 0x18)
                sections.append((nm, off, size, flags))
            if shstrndx >= len(sections):
                return b""
            f.seek(sections[shstrndx][1])
            strtab = f.read(min(sections[shstrndx][2], 1 << 24))
            for nm, off, size, flags in sections:
                end = strtab.find(b"\0", nm)
                if end >= 0 and strtab[nm:end].decode("latin-1") == name:
                    f.seek(off)
                    data = f.read(min(size, 1 << 28))
                    if flags & _SHF_COMPRESSED:
                        data = _deox_inflate(data, order)
                    return data
    except (OSError, IOError, struct.error):
        pass
    return b""


# A section the assembler or the linker compressed (SHF_COMPRESSED), as
# a toolchain built to compress debug sections does to every .debug_*
# one, .debug_gdb_scripts with them: an Elf64_Chdr, then the data.
_SHF_COMPRESSED = 0x800


def _deox_inflate(data, order):
    """The data of a compressed section, b"" when it cannot be read."""
    if len(data) < 24:
        return b""
    kind, size = struct.unpack_from(order + "I4xQ", data, 0)
    try:
        if kind == 1:
            import zlib
            out = zlib.decompress(data[24:])
        elif kind == 2:
            from compression import zstd  # Python 3.14 and later
            out = zstd.decompress(data[24:])
        else:
            return b""
    except Exception:
        return b""
    return out if len(out) == size else b""


# ---------------------------------------------------------------------------
# Names

# dxc_fnN in C, dxc_fnllN in IR, and dxc_cN, the C function a closure
# value of an LLVM build points at, which calls dxc_fnllN.
_DEOX_CLOSURE = re.compile(r"^(?:ll_)?dxc_(?:fn(?:ll)?|c)(\d+)$")
_DEOX_SPAWN = re.compile(r"^(?:ll_)?dxc_thunk(?:ll)?(\d+)$")
_DEOX_LOCAL = re.compile(r"^(?:l_)?(.+)_(\d+)$")


def deox_source_function(info, cname):
    """The source name of a generated function: package.name,
    package.Type.name, <closure N> or <spawn N>. None for what is not a
    function of the program: the runtime, helpers, handlers."""
    if not cname:
        return None
    if cname in info.by_source or cname.startswith(("<closure ", "<spawn ")):
        # The LLVM backend's debug information names a function as the
        # source does.
        return cname
    if cname in info.funcs:
        return info.funcs[cname]["n"]
    if cname.startswith("ll_") and cname[3:] in info.funcs:
        return info.funcs[cname[3:]]["n"]
    m = _DEOX_CLOSURE.match(cname)
    if m:
        return "<closure %s>" % m.group(1)
    m = _DEOX_SPAWN.match(cname)
    if m:
        return "<spawn %s>" % m.group(1)
    return None


def deox_is_runtime_function(cname, filename):
    """Whether a frame is the runtime's or generated glue, which a
    backtrace of the program leaves out."""
    if filename and (filename.endswith("/deox.c") or filename == "deox.c" or filename.endswith(".dx.c")):
        return True
    if not cname:
        return False
    return cname.startswith(("dx_", "dxfu_", "dxv_", "dxb_", "dxfr_", "dxrt_", "dxh_", "dxcb_"))


def deox_source_local(cname, argument=False):
    """The source name of a C local, None for a temporary. A local is its
    name and a number (total_1), a parameter is p_ and its name, and the
    marker of a local kept in the frame struct is the local with _in_."""
    if argument:
        return cname[2:] if cname.startswith("p_") else cname
    m = _DEOX_LOCAL.match(cname)
    if m:
        return m.group(1)
    return None


# ---------------------------------------------------------------------------
# Values

_DEOX_ESCAPES = {0x0A: "\\n", 0x09: "\\t", 0x0D: "\\r", 0x22: '\\"', 0x5C: "\\\\", 0x00: "\\0"}


def deox_quote(data, total=None, ascii_only=False):
    """Bytes as a string literal of the source: UTF-8 kept, or written
    \\u{...} for a terminal that is not UTF-8, control bytes and what is
    not UTF-8 escaped. total is the full length when data is only the
    head of a longer string."""
    out = ['"']
    i = 0
    n = len(data)
    while i < n:
        b = data[i]
        if b in _DEOX_ESCAPES:
            out.append(_DEOX_ESCAPES[b])
            i += 1
        elif b < 0x20 or b == 0x7F:
            out.append("\\x%02x" % b)
            i += 1
        elif b < 0x80:
            out.append(chr(b))
            i += 1
        else:
            width = 2 if b >> 5 == 6 else 3 if b >> 4 == 14 else 4 if b >> 3 == 30 else 0
            chunk = data[i:i + width]
            try:
                if width == 0 or len(chunk) != width:
                    raise ValueError
                text = bytes(chunk).decode("utf-8")
                out.append("\\u{%X}" % ord(text) if ascii_only else text)
                i += width
            except ValueError:
                out.append("\\x%02x" % b)
                i += 1
    out.append('"')
    if total is not None and total > n:
        out.append("... (%d bytes)" % total)
    return "".join(out)


def deox_duration(ns):
    """Nanoseconds as time.Duration prints them: 1m30.5s, 20ms."""
    if ns == 0:
        return "0s"
    sign = "-" if ns < 0 else ""
    ns = abs(ns)
    if ns < 1000:
        return "%s%dns" % (sign, ns)
    if ns < 1000000:
        return sign + _deox_trim("%.3f" % (ns / 1e3)) + "us"
    if ns < 1000000000:
        return sign + _deox_trim("%.6f" % (ns / 1e6)) + "ms"
    out = sign
    hours, rest = divmod(ns, 3600 * 10 ** 9)
    minutes, rest = divmod(rest, 60 * 10 ** 9)
    if hours:
        out += "%dh" % hours
    if hours or minutes:
        out += "%dm" % minutes
    return out + _deox_trim("%.9f" % (rest / 1e9)) + "s"


def _deox_trim(s):
    return s.rstrip("0").rstrip(".") if "." in s else s


def deox_date(year, month, day, hour, minute, second, nanos, offset):
    """A time.Date in RFC 3339."""
    out = "%04d-%02d-%02dT%02d:%02d:%02d" % (year, month, day, hour, minute, second)
    if nanos:
        out += _deox_trim(".%09d" % nanos)
    if offset == 0:
        return out + "Z"
    sign = "+" if offset > 0 else "-"
    offset = abs(offset)
    return out + "%s%02d:%02d" % (sign, offset // 3600, offset % 3600 // 60)


def deox_half(bits, brain):
    """The number a 16-bit float's bits hold, an f16's or a bf16's
    (docs/f16.md): DWARF calls both a float of 16 bits, and a debugger
    reads one as IEEE 754's half."""
    bits &= 0xFFFF
    if brain:
        return struct.unpack("<f", struct.pack("<I", bits << 16))[0]
    return struct.unpack("<e", struct.pack("<H", bits))[0]


def deox_float_text(x):
    """A float as the source prints one, f"{x}": six digits, as %g."""
    return "%g" % x


DEOX_HALVES = {"dx_f16": False, "dx_bf16": True, "f16": False, "bf16": True}


class DeoxFormatter(object):
    """Writes values as the source would. A value is an adapter object
    with: type_name() (the C typedef or struct name, None for a pointer or
    a plain C type), is_pointer(), pointee_name(), is_null(), address(),
    deref(), location() (where the value lies), field(name),
    has_field(name), field_names(), index(i) (the i-th element after a
    pointer or of an array), to_int(), bits16() (the two bytes of a
    16-bit float, as an integer), native() (the
    debugger's own text), cast_pointer(struct_name), read(addr, n) and
    symbol_at(addr)."""

    def __init__(self, info):
        self.info = info
        self.active = set()
        # Set by a debugger whose terminal takes only ASCII.
        self.ascii_only = False

    def describe(self, v):
        name = v.type_name()
        return self.info.types.get(name) if name else None

    def handles(self, v):
        """Whether this formatter has anything to say about v."""
        name = v.type_name()
        if name in ("dx_string", "dx_rune", "dx_unit_", "dx_u8", "dx_i8") or name in DEOX_HALVES:
            return True
        if name and name in self.info.types:
            return True
        if v.is_pointer():
            target = v.pointee_name()
            return target == "dx_chan" or (target or "").startswith("dxt_box_")
        return False

    def format(self, v, depth=0):
        try:
            return self._format(v, depth)
        except Exception as e:  # a value read from freed or unmapped memory
            return "<unreadable: %s>" % e

    def _format(self, v, depth):
        if depth > DEOX_MAX_DEPTH:
            return "..."
        name = v.type_name()
        if name == "dx_string":
            return self.string(v)
        if name == "dx_rune":
            return self.rune(v.to_int())
        if name == "dx_unit_":
            return "()"
        if name in ("dx_u8", "dx_i8"):
            # A number, which C's debug information calls a character.
            return str(v.to_int())
        if name in DEOX_HALVES:
            # The C backend's struct of the bits, or the LLVM backend's
            # float of 16 bits, which may be a bf16.
            bits = v.field("bits").to_int() if v.has_field("bits") else v.bits16()
            return deox_float_text(deox_half(bits, DEOX_HALVES[name]))
        d = self.info.types.get(name) if name else None
        if d is None:
            if v.is_pointer():
                return self.pointer(v, depth, None)
            return v.native()
        kind = d["k"]
        if kind == "niche":
            if v.is_null():
                return "None"
            return "Some(" + self.pointer(v, depth, d.get("e")) + ")"
        if kind == "struct":
            return self.struct(v, d, depth)
        if kind == "enum":
            return self.enum(v, d, depth)
        if kind == "tuple":
            return "(" + ", ".join(self.format(v.field(f), depth + 1) for f in v.field_names()) + ")"
        if kind == "array":
            return self.sequence(self.array_items(v), depth)
        if kind == "slice":
            return self.sequence(self.slice_items(v), depth)
        if kind == "fn":
            return self.function(v)
        if kind == "iface":
            return self.interface(v, d, depth)
        if kind == "opaque":
            return self.opaque(v, d, depth)
        if kind == "unit":
            # A number with a unit, f64[m/s]: the number, then the unit.
            under = v.strip_typedef()
            n = d["n"]
            text = self._format(under, depth) if under is not None else v.native()
            return text + " " + n[n.index("[") + 1:-1]
        if kind == "named":
            if d["n"] == "time.Duration":
                return deox_duration(v.to_int())
            under = v.strip_typedef()
            if under is not None and under.type_name() != name:
                return self._format(under, depth)
            return v.native()
        return v.native()

    # -- scalars

    def string_bytes(self, v, limit=DEOX_MAX_STRING):
        n = v.field("len").to_int()
        if n <= 0:
            return b"", 0
        buf = v.field("buf")
        if buf.is_null():
            return b"", 0
        start = buf.deref().field("data").location() + v.field("off").to_int()
        return v.read(start, min(n, limit)), n

    def string(self, v):
        data, n = self.string_bytes(v)
        return deox_quote(data, n, self.ascii_only)

    def rune(self, code):
        if code == 0x27:
            return "'\\''"
        if 0x20 <= code < 0x7F:
            return "'%s'" % chr(code)
        if code in _DEOX_ESCAPES and code != 0x22:
            return "'%s'" % _DEOX_ESCAPES[code]
        if code < 0x110000 and not 0xD800 <= code < 0xE000 and code >= 0xA0 and not self.ascii_only:
            return "'%s'" % chr(code)
        return "'\\u{%X}'" % code

    # -- aggregates

    def struct(self, v, d, depth):
        name = d["n"]
        if name == "time.Date":
            try:
                parts = [v.field("m_" + f).to_int() for f in ("year", "month", "day", "hour", "minute", "second", "nanos", "offset")]
                return deox_date(*parts)
            except Exception:
                pass
        if name.startswith("Set[") and v.has_field("m_m"):
            return name + "{" + ", ".join(self.format(k, depth + 1) for k, _ in self.map_items(v.field("m_m"))) + "}"
        fields = ["%s: %s" % (src, self.format(v.field(c), depth + 1)) for c, src in d.get("f") or []]
        return name + "{" + ", ".join(fields) + "}"

    def enum(self, v, d, depth):
        tag = v.field("tag").to_int()
        variants = d.get("v") or []
        if tag < 0 or tag >= len(variants):
            return "<%s with the invalid tag %d>" % (d["n"], tag)
        variant = variants[tag]
        fields = variant.get("f") or []
        if not fields:
            return variant["n"]
        payload = v.field("u").field("v_" + variant["n"])
        if all(src for _, src in fields):
            return variant["n"] + "{" + ", ".join("%s: %s" % (src, self.format(payload.field(c), depth + 1)) for c, src in fields) + "}"
        return variant["n"] + "(" + ", ".join(self.format(payload.field(c), depth + 1) for c, _ in fields) + ")"

    def sequence(self, items, depth):
        out = []
        for i, item in enumerate(items):
            if i >= DEOX_MAX_ELEMS:
                out.append("...")
                break
            out.append(self.format(item, depth + 1))
        return "[" + ", ".join(out) + "]"

    def array_items(self, v):
        a = v.field("a")
        for i in range(a.array_length()):
            yield a.index(i)

    def slice_items(self, v):
        return self.pointer_items(v.field("ptr"), v.field("len").to_int())

    def list_items(self, v):
        return self.pointer_items(v.field("items"), v.field("len").to_int())

    def pointer_items(self, ptr, n):
        if n <= 0 or ptr.is_null():
            return
        for i in range(n):
            yield ptr.index(i)

    def map_items(self, v):
        """The pairs of a Map, as the table holds them: an entry is in use
        when its flag is set."""
        cap = v.field("cap").to_int()
        ents = v.field("ents")
        if cap <= 0 or ents.is_null():
            return
        used = v.read(v.field("used").to_int(), cap)
        for i in range(cap):
            if used[i]:
                e = ents.index(i)
                yield e.field("key"), e.field("val")

    def opaque(self, v, d, depth):
        what = d.get("e")
        if what == "strbuf":
            sb = v.field("sb")
            n = sb.field("len").to_int()
            data = v.read(sb.field("data").to_int(), min(n, DEOX_MAX_STRING)) if n > 0 else b""
            return "strbuf(" + deox_quote(data, n, self.ascii_only) + ")"
        if what == "List":
            return self.sequence(self.list_items(v), depth)
        if what == "Map":
            out = []
            for i, (k, val) in enumerate(self.map_items(v)):
                if i >= DEOX_MAX_ELEMS:
                    out.append("...")
                    break
                out.append(self.format(k, depth + 1) + ": " + self.format(val, depth + 1))
            return "{" + ", ".join(out) + "}"
        return d["n"] + " " + v.native()

    def summary(self, v):
        """The one line a collection is introduced by when its elements are
        shown as children: its type and how much it holds."""
        d = self.describe(v)
        if d is None:
            return None
        kind, what = d["k"], d.get("e")
        if kind == "opaque" and what == "List":
            return "%s (len %d, cap %d)" % (d["n"], v.field("len").to_int(), v.field("cap").to_int())
        if kind == "opaque" and what == "Map":
            return "%s (len %d)" % (d["n"], v.field("len").to_int())
        if kind == "struct" and d["n"].startswith("Set[") and v.has_field("m_m"):
            return "%s (len %d)" % (d["n"], v.field("m_m").field("len").to_int())
        if kind == "array":
            return d["n"]
        if kind == "slice":
            return "%s (len %d)" % (d["n"], v.field("len").to_int())
        return None

    def children(self, v):
        """The elements of a collection as (kind, pairs): kind is "array"
        for (index, value) pairs and "map" for (key, value) pairs."""
        d = self.describe(v)
        if d is None:
            return None, []
        kind, what = d["k"], d.get("e")
        if kind == "opaque" and what == "List":
            return "array", self.list_items(v)
        if kind == "opaque" and what == "Map":
            return "map", self.map_items(v)
        if kind == "struct" and d["n"].startswith("Set[") and v.has_field("m_m"):
            return "array", (k for k, _ in self.map_items(v.field("m_m")))
        if kind == "array":
            return "array", self.array_items(v)
        if kind == "slice":
            return "array", self.slice_items(v)
        return None, []

    # -- handles, channels, functions, interfaces

    def pointer(self, v, depth, flavour):
        target = v.pointee_name()
        if target == "dx_chan":
            return self.chan(v)
        if not (target or "").startswith("dxt_box_"):
            return v.native()
        if v.is_null():
            return "None"
        addr = v.address_value()
        box = v.deref()
        hdr = box.field("hdr")
        count, weak = hdr.field("count").to_int(), hdr.field("weak").to_int()
        word = flavour.rsplit(" ", 1)[0] if flavour else "ref"
        if count <= 0:
            return "%s <dropped> (weak %d)" % (word if flavour else "weak", weak)
        if addr in self.active:
            return "%s <cycle 0x%x>" % (word, addr)
        self.active.add(addr)
        try:
            text = "%s %s" % (word, self.format(box.field("val"), depth + 1))
        finally:
            self.active.discard(addr)
        if depth == 0:
            text += " (count %d" % count + (", weak %d)" % weak if weak else ")")
        return text

    def chan(self, v):
        if v.is_null():
            return "None"
        c = v.deref()
        text = "chan(len %d, cap %d" % (c.field("len").to_int(), c.field("cap").to_int())
        if c.field("closed").to_int():
            text += ", closed"
        for queue, what in (("recvq", "receiving"), ("sendq", "sending")):
            n = 0
            w = c.field(queue)
            while not w.is_null() and n < 1000:
                n += 1
                w = w.deref().field("next")
            if n:
                text += ", %d task%s %s" % (n, "" if n == 1 else "s", what)
        return text + ")"

    def function(self, v):
        if not v.has_field("fn"):
            return v.native()
        fn = v.field("fn")
        if fn.is_null():
            return "fn <none>"
        sym = v.symbol_at(fn.to_int())
        name = deox_source_function(self.info, sym) if sym else None
        if name is None:
            return "fn <%s>" % (sym or "0x%x" % fn.to_int())
        if name.startswith("<"):
            return name
        return "fn " + name

    def interface(self, v, d, depth):
        box, vt = v.field("box"), v.field("vt")
        if box.is_null() or vt.is_null():
            return d["n"] + "(<none>)"
        sym = v.symbol_at(vt.to_int())
        entry = self.info.vtables.get(sym) if sym else None
        if entry is None:
            return "%s(<%s>)" % (d["n"], sym or "unknown type")
        boxed = box.cast_pointer(entry["b"])
        if boxed is None:
            return "%s(%s)" % (d["n"], entry["t"])
        return "%s(%s)" % (d["n"], self.format(boxed.deref().field("val"), depth + 1))


# ---------------------------------------------------------------------------
# Tasks

class DeoxLayout(object):
    """The numbers of the runtime a debugger cannot read from debug
    information, from the table dx_debug_layout of runtime/deox.c."""

    VERSION = 2
    WAITS = ("", "chan send", "chan receive", "select", "select with no cases", "sleep", "descriptor", "WaitGroup wait", "mutex lock")

    def __init__(self, table):
        self.ok = len(table) >= 16 and table[0] == self.VERSION
        if not self.ok:
            return
        self.slab = table[1]
        self.runnable, self.running, self.parked, self.finished = table[2:6]
        self.wait = {}
        for i, what in enumerate(self.WAITS):
            self.wait[table[6 + i]] = what
        self.worker_kind = table[15]

    def waiting(self, wait, on):
        what = self.wait.get(wait, "")
        if what in ("chan send", "chan receive", "WaitGroup wait", "mutex lock"):
            return "%s on 0x%x" % (what, on)
        if what == "select":
            return "select on %d channel operation%s" % (on, "" if on == 1 else "s")
        if what == "descriptor":
            return "descriptor %d, to %s" % (on >> 2, "write" if on & 2 else "read")
        return what or "parked"
