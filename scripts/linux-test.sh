#!/bin/sh
# Run the test suite and every compiled test program on Linux, in Docker,
# for arm64 and for amd64 under emulation. Needs a Docker daemon.
set -eu
cd "$(dirname "$0")/.."
IMAGE=golang:1.26-bookworm

run() {
	platform=$1
	echo "== linux/$platform"
	docker run --rm --platform "linux/$platform" -v "$PWD":/src:ro -w /src \
		-e DEOX_STD=/src/std -e GOCACHE=/tmp/gocache -e GOMODCACHE=/tmp/gomod -e GOFLAGS=-buildvcs=false \
		"$IMAGE" sh -c '
			set -e
			uname -m
			# The LLVM backend needs a clang that speaks opaque pointers.
			(apt-get update -qq && apt-get install -y -qq clang-16) > /dev/null 2>&1 && export DEOX_CLANG=clang-16 || echo "no clang-16: the LLVM backend test is skipped"
			# The Vulkan loader and lavapipe, for std/gpu.
			apt-get install -y -qq libvulkan-dev mesa-vulkan-drivers > /dev/null 2>&1 || echo "no Vulkan: std/gpu fails to link"
			# alsa-lib, for std/audio, whose tests open its null device.
			apt-get install -y -qq libasound2-dev > /dev/null 2>&1 || echo "no alsa-lib: std/audio is skipped"
			go vet ./...
			go test ./... 2>&1 | grep -v "no test files"
			go build -o /tmp/deox ./cmd/deox
			cd /tmp
			for p in basics generics tasks collections net; do
				/tmp/deox build -o /tmp/$p /src/internal/checker/testdata/ok/$p.dx >/dev/null 2>&1
				printf "%s: " $p; DEOX_WORKERS=1 ./$p | tr "\n" " "; echo
			done
			/tmp/deox build -o /tmp/wc /src/examples/wordcount.dx >/dev/null 2>&1
			/tmp/wc /src/examples/*.dx | tail -1
			/tmp/deox build -o /tmp/pp /src/bench/tasks/deox/pingpong.dx >/dev/null 2>&1
			/tmp/pp
			fail=0
			for p in $(ls /src/std); do
				[ -n "$(ls /src/std/$p/*_test.dx 2>/dev/null)" ] || continue
				out=$(/tmp/deox test /src/std/$p 2>&1 | tail -1)
				printf "std/%s: %s\n" $p "$out"
				case "$out" in ok:*) ;; *) fail=1 ;; esac
			done
			exit $fail
		'
}

run arm64
run amd64
