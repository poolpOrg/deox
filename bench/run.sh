#!/bin/sh
# Build and measure every wordcount implementation.
#
# Measures, per language: compile wall time (cold cache), binary size as
# built and stripped, best-of-N run wall time, and peak resident memory.
# Writes bench/RESULTS.md. macOS only for now (/usr/bin/time -l).
set -eu

cd "$(dirname "$0")"
ROOT=$(pwd)
OUT="$ROOT/out"
DATA="$ROOT/data"
RUNS=${RUNS:-5}
rm -rf "$OUT"
mkdir -p "$OUT"

if [ ! -d "$DATA" ]; then
	echo "generating corpus..." >&2
	(cd gen && go run . -dir "$DATA" -n 8 -size $((32 << 20)))
fi
FILES=$(ls "$DATA"/*.txt)
CORPUS_BYTES=$(cat "$DATA"/*.txt | wc -c | tr -d ' ')

# wall SECONDS CMD...: prints wall-clock seconds of CMD.
wall() {
	s=$(python3 -c 'import time; print(time.time())')
	"$@" >/dev/null 2>&1
	e=$(python3 -c 'import time; print(time.time())')
	python3 -c "print(f'{$e - $s:.3f}')"
}

# measure BIN: prints "wall_seconds max_rss_bytes", best-of-RUNS wall and
# worst-of-RUNS peak RSS. Wall time is measured around the process with a
# monotonic clock; /usr/bin/time -l supplies only the RSS.
measure() {
	bin=$1
	python3 - "$RUNS" "$OUT" "$bin" $FILES <<'PY'
import subprocess, sys, time, re
runs, out, binary, *files = sys.argv[1:]
best, rss = float("inf"), 0
for _ in range(int(runs)):
    t0 = time.perf_counter()
    r = subprocess.run(["/usr/bin/time", "-l", binary, *files], capture_output=True, text=True)
    t = time.perf_counter() - t0
    best = min(best, t)
    m = re.search(r"(\d+)\s+maximum resident set size", r.stderr)
    rss = max(rss, int(m.group(1)))
    open(f"{out}/last.out", "w").write(r.stdout)
print(f"{best:.4f} {rss}")
PY
}

size_of() { stat -f %z "$1"; }

row() {
	# row NAME COMPILE_S BIN STRIPPED_BIN WALL RSS
	python3 - "$@" <<'PY'
import sys
name, comp, b, sb, wall, rss = sys.argv[1:]
print(f"| {name} | {float(comp):.2f} | {int(b)//1024} | {int(sb)//1024} | {float(wall)*1000:.1f} | {int(rss)//(1<<20)} |")
PY
}

echo "| language | compile (s) | binary (KiB) | stripped (KiB) | run (ms, best of $RUNS) | peak RSS (MiB) |"
echo "|---|---:|---:|---:|---:|---:|"

# C
c_t=$(wall cc -O2 -o "$OUT/wc_c" wordcount/c/wordcount.c -lpthread)
cp "$OUT/wc_c" "$OUT/wc_c.stripped" && strip "$OUT/wc_c.stripped"
set -- $(measure "$OUT/wc_c")
row "C (clang -O2)" "$c_t" "$(size_of "$OUT/wc_c")" "$(size_of "$OUT/wc_c.stripped")" "$1" "$2"
cp "$OUT/last.out" "$OUT/c.out"

# Rust
r_t=$(wall rustc -O -o "$OUT/wc_rs" wordcount/rust/wordcount.rs)
cp "$OUT/wc_rs" "$OUT/wc_rs.stripped" && strip "$OUT/wc_rs.stripped"
set -- $(measure "$OUT/wc_rs")
row "Rust (rustc -O)" "$r_t" "$(size_of "$OUT/wc_rs")" "$(size_of "$OUT/wc_rs.stripped")" "$1" "$2"
cp "$OUT/last.out" "$OUT/rust.out"

# Go, cold cache so the standard library is compiled too.
GOCACHE_TMP=$(mktemp -d)
g_t=$(wall env GOCACHE="$GOCACHE_TMP" go build -o "$OUT/wc_go" ./wordcount/go/)
rm -rf "$GOCACHE_TMP"
cp "$OUT/wc_go" "$OUT/wc_go.stripped" && strip "$OUT/wc_go.stripped"
set -- $(measure "$OUT/wc_go")
row "Go (go build)" "$g_t" "$(size_of "$OUT/wc_go")" "$(size_of "$OUT/wc_go.stripped")" "$1" "$2"
cp "$OUT/last.out" "$OUT/go.out"

# aljunalang: the compiler itself is built untimed; the timed step is
# check + C generation + cc, which is what a user waits for.
(cd .. && go build -o "$OUT/aljuna" ./cmd/aljuna)
a_t=$(wall "$OUT/aljuna" build -o "$OUT/wc_aj" wordcount/aljuna/wordcount.aj)
cp "$OUT/wc_aj" "$OUT/wc_aj.stripped" && strip "$OUT/wc_aj.stripped"
set -- $(measure "$OUT/wc_aj")
row "aljunalang (aljuna build)" "$a_t" "$(size_of "$OUT/wc_aj")" "$(size_of "$OUT/wc_aj.stripped")" "$1" "$2"
cp "$OUT/last.out" "$OUT/aljuna.out"

# Every implementation must agree on the total.
for f in c rust go aljuna; do
	sort "$OUT/$f.out" >"$OUT/$f.sorted"
done
if cmp -s "$OUT/c.sorted" "$OUT/rust.sorted" && cmp -s "$OUT/c.sorted" "$OUT/go.sorted" && cmp -s "$OUT/c.sorted" "$OUT/aljuna.sorted"; then
	echo
	echo "outputs agree: $(grep total "$OUT/c.out")"
else
	echo
	echo "OUTPUTS DIFFER" >&2
	exit 1
fi
echo "corpus: $(echo "$FILES" | wc -l | tr -d ' ') files, $((CORPUS_BYTES / 1048576)) MiB"
