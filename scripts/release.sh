#!/bin/sh
# Build the release archives of the aljuna driver.
#
#   scripts/release.sh VERSION OUTDIR
#
# For each of linux/amd64, linux/arm64, darwin/amd64 and darwin/arm64 it
# cross-compiles ./cmd/aljuna (the driver is pure Go, so the Go toolchain
# builds all four from any machine) and writes
# OUTDIR/aljuna-VERSION-OS-ARCH.tar.gz, holding one directory of the same
# name with the binary (which answers `aljuna version` with VERSION),
# README.md, LICENSE and a VERSION file, and then
# OUTDIR/SHA256SUMS over the archives. The release workflow runs this on
# a tag; install.sh reads what it writes.
#
# The archives are reproducible: paths are trimmed from the binary, and
# the archive's entries are sorted, owned by root and dated by the
# commit.
set -eu

if [ "$#" -ne 2 ]; then
	echo "usage: scripts/release.sh VERSION OUTDIR" >&2
	exit 2
fi
version=$1
out=$2

case "$version" in
v[0-9]*) ;;
*)
	echo "release.sh: the version is the tag, such as v0.1.0; got '$version'" >&2
	exit 2
	;;
esac

cd "$(dirname "$0")/.."

# An archive without a licence gives nobody the right to use what is in
# it, so there is no release without one.
if [ ! -f LICENSE ]; then
	echo "release.sh: there is no LICENSE file at the root of the repository; add one before releasing" >&2
	exit 1
fi

if command -v sha256sum >/dev/null 2>&1; then
	sum="sha256sum"
elif command -v shasum >/dev/null 2>&1; then
	sum="shasum -a 256"
else
	echo "release.sh: neither sha256sum nor shasum is installed" >&2
	exit 1
fi

mkdir -p "$out"
out=$(cd "$out" && pwd)
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT

# The commit's date, so that two builds of one tag make the same archive.
stamp=$(git log -1 --format=%ct 2>/dev/null || echo 0)
# What `aljuna version` prints: the tag, the commit and the commit's date,
# never the time of the build, which would make two builds differ.
rev=$(git rev-parse HEAD 2>/dev/null || echo unknown)
when=$(git log -1 --format=%cI 2>/dev/null || echo unknown)

for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
	os=${target%/*}
	arch=${target#*/}
	name="aljuna-$version-$os-$arch"
	mkdir "$stage/$name"
	echo "building $name"
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -buildvcs=false \
		-ldflags="-s -w -X main.version=$version -X main.commit=$rev -X main.date=$when" \
		-o "$stage/$name/aljuna" ./cmd/aljuna
	cp README.md LICENSE "$stage/$name/"
	printf '%s\n' "$version" >"$stage/$name/VERSION"
	# GNU tar sorts and normalises; bsdtar (macOS) has no such flags and
	# makes an archive that is correct but not byte-for-byte repeatable.
	if tar --version 2>/dev/null | grep -q 'GNU tar'; then
		tar -C "$stage" --sort=name --owner=0 --group=0 --numeric-owner --mtime="@$stamp" -cf - "$name" |
			gzip -n -9 >"$out/$name.tar.gz"
	else
		tar -C "$stage" -cf - "$name" | gzip -n -9 >"$out/$name.tar.gz"
	fi
done

(cd "$out" && $sum aljuna-"$version"-*.tar.gz >SHA256SUMS)
echo "wrote:"
ls -l "$out"
