"""wasmparks.py LINKED.wat OUT.txt [removelist,...]

LINKED.wat is a linked module in text form (wasm-dis), before Asyncify.

Which functions of a linked module can be on the stack when a task
parks, by the module's own structure: a function can park when it
calls the park import, or calls a function that can, or makes an
indirect call of a type that some function in the table has and that
can park. The table is the only way to an indirect target (it is not
exported, and nothing writes it at run time). Writes the functions
that cannot park, which Asyncify would otherwise instrument, to OUT.
"""
import re
import sys

src = open(sys.argv[1]).read()
removed = set(sys.argv[3].split(",")) if len(sys.argv) > 3 else set()

def sig(text):
    """The signature in a header or a type: its params' and results' types."""
    params = []
    for m in re.finditer(r"\(param((?: \$\S+)?)((?: [a-z0-9]+)+)\)", text):
        params += m.group(2).split()
    results = []
    for m in re.finditer(r"\(result((?: [a-z0-9]+)+)\)", text):
        results += m.group(1).split()
    return ",".join(params) + "->" + ",".join(results)


typedefs = {m.group(1): sig(m.group(2)) for m in re.finditer(r"^ \(type \$(\S+) \(func(.*)\)\)$", src, re.M)}
types = {}  # function -> its signature
bodies = {}
for m in re.finditer(r"^ \(func \$(\S+)([^\n]*)\n(.*?)(?=^ \(func |^ \(elem|^ \(data|^ \(export|^ \(global|\Z)", src, re.S | re.M):
    types[m.group(1)] = sig(m.group(2))
    bodies[m.group(1)] = m.group(3)
imports = {}
for m in re.finditer(r'^ \(import "([^"]+)" "([^"]+)" \(func \$(\S+)([^\n]*)\)$', src, re.M):
    imports[m.group(3)] = (m.group(1), m.group(2))
    types[m.group(3)] = sig(m.group(4))
park = {f for f, (mod, name) in imports.items() if (mod, name) == ("dx", "park")}
table = set()
for m in re.finditer(r"^ \(elem .*$", src, re.M):
    table |= {n for n in re.findall(r"\$([^\s)]+)", m.group(0)) if n in types}
calls = {f: set(re.findall(r"\((?:call|return_call) \$([^\s)]+)", b)) for f, b in bodies.items()}
indirect = {f: {typedefs[x] for x in re.findall(r"\(call_indirect \$\S+ \(type \$([^\s)]+)\)", b)} for f, b in bodies.items()}

may = set(park)
parking_types = set()
changed = True
while changed:
    changed = False
    for f in bodies:
        if f in may:
            continue
        if calls[f] & may or indirect[f] & parking_types:
            may.add(f)
            changed = True
            if f in table and types[f] not in parking_types:
                parking_types.add(types[f])
    for f in table & may:
        if types[f] not in parking_types:
            parking_types.add(types[f])
            changed = True

# What Asyncify instruments by itself: what reaches the park or any
# indirect call, through direct calls.
asy = set(park)
changed = True
while changed:
    changed = False
    for f in bodies:
        if f not in asy and (calls[f] & asy or indirect[f]):
            asy.add(f)
            changed = True
asy -= removed
gain = sorted((asy - may) - removed)
print(f"{len(bodies)} functions, {len(table)} in the table; Asyncify would instrument {len(asy)}; {len(may)} can park by the table's types; {len(gain)} could be listed")
print("types whose indirect calls can park:", sorted(parking_types))
open(sys.argv[2], "w").write("\n".join(gain) + "\n")
