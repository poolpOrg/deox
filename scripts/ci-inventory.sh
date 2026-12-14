#!/bin/bash
# What this runner has that the tests look for, one line each, sorted:
#
#   tool NAME PATH VERSION      a command found on the PATH (or "tool NAME -")
#   libc TRIPLE yes|no          a cross C library's headers
#   py MODULE==VERSION          a module of the python3 first on the PATH,
#                               when that is a virtual environment
#
# The Linux jobs of ci.yml run it last, and keep the output as an
# artifact named after the job and the kind of runner; scripts/ci-pools.sh
# compares GitHub's runners with the local ones, job by job (pools.yml).
# Three breaks in one day passed on one pool and failed on the other: a
# missing llvm-objdump, i686's C library, and aioquic's version.
#
# The commands are those the Go tests look up (exec.LookPath with a
# literal name, found in the tree when this runs) and those reached
# through a helper (qemuUser, objdumpFor, llvmObjdump, the cross
# compilers), listed here.
set -u
helpers='
cc gcc clang clang-18 clang-20 ld.lld ld.lld-20 wasm-ld wasm-ld-20 lld
llvm-objdump llvm-objdump-18 llvm-objdump-20 llvm-nm objdump
aarch64-linux-gnu-gcc riscv64-linux-gnu-gcc arm-linux-gnueabihf-gcc i686-linux-gnu-gcc
arm-none-eabi-gcc arm-none-eabi-objdump riscv64-unknown-elf-gcc riscv64-unknown-elf-objdump
x86_64-w64-mingw32-gcc musl-gcc
qemu-aarch64-static qemu-riscv64-static qemu-riscv32-static qemu-arm-static qemu-i386-static
qemu-aarch64 qemu-riscv64 qemu-riscv32 qemu-arm qemu-i386
qemu-system-x86_64 qemu-system-aarch64 qemu-system-arm qemu-system-riscv32 qemu-system-riscv64
gdb lldb valgrind openssl gzip b3sum zstd lz4 xz bzip2 bsdtar curl nghttp nghttpd protoc
python3 node wasmtime wasm-opt google-chrome WebKitWebDriver Xvfb xvfb-run
spirv-as spirv-val shellcheck cmake go file'
found=$(grep -rhoE 'exec\.LookPath\("[^"]+"\)' --include='*.go' . 2> /dev/null | sed 's/.*("\(.*\)")/\1/')
{
	for name in $(printf '%s\n%s\n' "$helpers" "$found" | tr ' ' '\n' | grep -v '^$' | LC_ALL=C sort -u); do
		path=$(command -v "$name" 2> /dev/null) || { echo "tool $name -"; continue; }
		# The first line that names a version; some tools print it on
		# stderr, some only under -version, and some not at all.
		flags='--version -version -V'
		case $name in go | openssl) flags=version ;; esac
		v=$(for flag in $flags; do timeout 5 "$path" "$flag" < /dev/null 2>&1 | grep -m1 -E '[0-9]+\.[0-9]+' && break; done | head -1 | tr -s ' \t' ' ' | cut -c1-120)
		echo "tool $name $path ${v:-?}"
	done
	for triple in i686-linux-gnu arm-linux-gnueabihf aarch64-linux-gnu riscv64-linux-gnu; do
		if [ -e "/usr/$triple/include/stdio.h" ]; then echo "libc $triple yes"; else echo "libc $triple no"; fi
	done
	if python3 -c 'import sys; sys.exit(sys.prefix == sys.base_prefix)' 2> /dev/null; then
		python3 -m pip freeze 2> /dev/null | sed 's/^/py /'
	fi
} | LC_ALL=C sort
