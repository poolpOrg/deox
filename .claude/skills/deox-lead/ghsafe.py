"""Wrap bare @words in backticks, leaving fenced code, inline code, and emails alone. Reads stdin, writes stdout."""
import re, sys
t = sys.stdin.read()
parts = re.split(r"(```.*?```|`[^`\n]*`)", t, flags=re.S)
for i in range(0, len(parts), 2):
    parts[i] = re.sub(r"(?<![\w.`])(?<!https:/)(?<!http:/)(?<![A-Za-z0-9]/)@([A-Za-z_][\w-]*(?:\([^()\n]*\))?)", r"`@\1`", parts[i])
sys.stdout.write("".join(parts))
