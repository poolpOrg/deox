#!/bin/sh
# Regenerates testdata/esptool.txt, the known answers of TestEsptool:
# for each ELF here, the SHA-256 and length of the image that esptool
# 5.7.0's elf2image writes for the ESP32-C3 with its defaults. Run it
# from anywhere, with ESPTOOL naming an esptool of that version, as
#
#	python3 -m venv /tmp/v && /tmp/v/bin/pip install esptool==5.7.0
#	ESPTOOL=/tmp/v/bin/esptool internal/espimage/testdata/gen.sh
#
# synth.elf is built here from synth.S and synth.ld. c3-c.elf and
# c3-llvm.elf are cmd/deox/testdata/freestanding/atomics.dx built by
# deox build -buildmode=firmware -target none-esp32c3/riscv32, under each
# backend; they stay as they are unless replaced by hand.
set -eu
want=5.7.0
ESPTOOL=${ESPTOOL:-esptool}
have=$("$ESPTOOL" version | tail -n 1)
if [ "$have" != "$want" ]; then
	echo "gen.sh: esptool is $have, and the known answers are esptool $want's" >&2
	exit 1
fi
cd "$(dirname "$0")"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
clang --target=riscv32-unknown-elf -march=rv32imc -mabi=ilp32 -c synth.S -o "$tmp/synth.o"
ld.lld -T synth.ld -o synth.elf "$tmp/synth.o"
{
	echo "# esptool $want elf2image --chip esp32c3, written by gen.sh: ELF, the image's SHA-256, its length."
	for e in *.elf; do
		"$ESPTOOL" --chip esp32c3 elf2image -o "$tmp/out.bin" "$e" >/dev/null
		echo "$e $(sha256sum "$tmp/out.bin" | cut -d' ' -f1) $(wc -c <"$tmp/out.bin" | tr -d ' ')"
	done
} >esptool.txt
