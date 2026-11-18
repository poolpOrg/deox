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
		-e ALJUNA_STD=/src/std -e GOCACHE=/tmp/gocache -e GOMODCACHE=/tmp/gomod -e GOFLAGS=-buildvcs=false \
		"$IMAGE" sh -c '
			set -e
			uname -m
			# The LLVM backend needs a clang that speaks opaque pointers.
			(apt-get update -qq && apt-get install -y -qq clang-16) > /dev/null 2>&1 && export ALJUNA_CLANG=clang-16 || echo "no clang-16: the LLVM backend test is skipped"
			go vet ./...
			go test ./... 2>&1 | grep -v "no test files"
			go build -o /tmp/aljuna ./cmd/aljuna
			cd /tmp
			for p in basics generics tasks collections net; do
				/tmp/aljuna build -o /tmp/$p /src/internal/checker/testdata/ok/$p.aj >/dev/null 2>&1
				printf "%s: " $p; ALJUNA_WORKERS=1 ./$p | tr "\n" " "; echo
			done
			/tmp/aljuna build -o /tmp/wc /src/examples/wordcount.aj >/dev/null 2>&1
			/tmp/wc /src/examples/*.aj | tail -1
			/tmp/aljuna build -o /tmp/pp /src/bench/tasks/aljuna/pingpong.aj >/dev/null 2>&1
			/tmp/pp
			fail=0
			for p in $(ls /src/std); do
				[ -n "$(ls /src/std/$p/*_test.aj 2>/dev/null)" ] || continue
				out=$(/tmp/aljuna test /src/std/$p 2>&1 | tail -1)
				printf "std/%s: %s\n" $p "$out"
				case "$out" in ok:*) ;; *) fail=1 ;; esac
			done
			exit $fail
		'
}

run arm64
run amd64
