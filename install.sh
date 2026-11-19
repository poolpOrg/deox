#!/bin/sh
# Install the aljuna compiler from a GitHub release.
#
#   sh install.sh [--version vX.Y.Z] [--prefix DIR]
#
# It downloads the archive for this machine (linux or darwin, amd64 or
# arm64), checks its SHA-256 against the release's SHA256SUMS file, and
# installs the one binary as DIR/bin/aljuna. DIR is ~/.local by default.
#
# Nothing is installed unless the checksum was verified: no tool to
# compute it, no SHA256SUMS, no line for the archive or a different
# hash each stop the script. That holds when the script is piped into a
# shell as well, and the whole script is one function called on its
# last line, so a download cut short runs nothing.
#
# aljuna compiles through C: the machine that builds programs needs a C
# compiler (cc, gcc or clang). `aljuna build -backend=llvm` needs clang
# 15 or later as well.
#
# ALJUNA_RELEASE_BASE overrides where releases are fetched from (a
# mirror, or a directory as a file:// URL); with it, --version is
# required.
set -eu

repo="poolpOrg/aljunalang"

say() { printf '%s\n' "$*"; }
die() {
	printf 'install.sh: %s\n' "$*" >&2
	exit 1
}

usage() {
	say "usage: sh install.sh [--version vX.Y.Z] [--prefix DIR]"
	say "  --version  the release to install (default: the latest)"
	say "  --prefix   install to DIR/bin (default: ~/.local)"
}

# fetch URL FILE: download, following redirects, failing on an HTTP error.
fetch() {
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --proto '=https,file' -o "$2" "$1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$1"
	else
		die "neither curl nor wget is installed"
	fi
}

# latest prints the tag of the newest release: where /releases/latest redirects to.
latest() {
	url="https://github.com/$repo/releases/latest"
	if command -v curl >/dev/null 2>&1; then
		final=$(curl -fsSL -o /dev/null -w '%{url_effective}' "$url") || return 1
	elif command -v wget >/dev/null 2>&1; then
		final=$(wget -q -S --spider "$url" 2>&1 | sed -n 's/^ *[Ll]ocation: *//p' | tail -n 1 | tr -d '\r') || return 1
	else
		die "neither curl nor wget is installed"
	fi
	case "$final" in
	*/releases/tag/v*) say "${final##*/}" ;;
	*) return 1 ;;
	esac
}

# sha256 FILE: print the file's SHA-256 in hex, or fail when no tool can.
sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d ' ' -f 1
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | cut -d ' ' -f 1
	elif command -v openssl >/dev/null 2>&1; then
		openssl dgst -sha256 -r "$1" | cut -d ' ' -f 1
	else
		return 1
	fi
}

main() {
	version=""
	prefix="${HOME:-}/.local"
	while [ "$#" -gt 0 ]; do
		case "$1" in
		--version)
			[ "$#" -ge 2 ] || die "--version needs a value"
			version=$2
			shift 2
			;;
		--version=*)
			version=${1#*=}
			shift
			;;
		--prefix)
			[ "$#" -ge 2 ] || die "--prefix needs a value"
			prefix=$2
			shift 2
			;;
		--prefix=*)
			prefix=${1#*=}
			shift
			;;
		-h | --help)
			usage
			exit 0
			;;
		*)
			usage >&2
			die "unknown argument: $1"
			;;
		esac
	done
	case "$prefix" in
	/*) ;;
	*) die "the prefix must be an absolute path; got '$prefix'" ;;
	esac

	case "$(uname -s)" in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	*) die "no release is built for $(uname -s); build from source: go build -o aljuna ./cmd/aljuna" ;;
	esac
	case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) die "no release is built for $(uname -m); build from source: go build -o aljuna ./cmd/aljuna" ;;
	esac

	# Before anything is downloaded: without a way to hash, nothing can be verified.
	sha256 /dev/null >/dev/null 2>&1 ||
		die "cannot verify downloads: none of sha256sum, shasum or openssl is installed"

	if [ -n "${ALJUNA_RELEASE_BASE:-}" ]; then
		[ -n "$version" ] || die "ALJUNA_RELEASE_BASE is set: say which release with --version"
		base="${ALJUNA_RELEASE_BASE%/}"
	else
		if [ -z "$version" ]; then
			version=$(latest) || die "cannot find the latest release of $repo; name one with --version"
		fi
		base="https://github.com/$repo/releases/download/$version"
	fi
	case "$version" in
	v[0-9]*) ;;
	*) die "a version is a release tag such as v0.1.0; got '$version'" ;;
	esac
	case "$version" in
	*[!A-Za-z0-9._-]*) die "a version is a release tag such as v0.1.0; got '$version'" ;;
	esac

	name="aljuna-$version-$os-$arch"
	tmp=$(mktemp -d)
	# shellcheck disable=SC2064 # expand now: tmp is local to this run
	trap "rm -rf '$tmp'" EXIT

	say "downloading $name.tar.gz"
	fetch "$base/$name.tar.gz" "$tmp/$name.tar.gz" || die "cannot download $base/$name.tar.gz"
	fetch "$base/SHA256SUMS" "$tmp/SHA256SUMS" || die "cannot download $base/SHA256SUMS: nothing was installed"

	want=$(awk -v f="$name.tar.gz" '$2 == f || $2 == "*" f { print $1 }' "$tmp/SHA256SUMS")
	[ -n "$want" ] || die "SHA256SUMS has no line for $name.tar.gz: nothing was installed"
	got=$(sha256 "$tmp/$name.tar.gz") || die "cannot compute a SHA-256: nothing was installed"
	if [ "$want" != "$got" ]; then
		die "checksum mismatch for $name.tar.gz: SHA256SUMS says $want, the download is $got: nothing was installed"
	fi
	say "checksum ok ($got)"

	# Only the binary is taken out, by its exact name.
	tar -xzf "$tmp/$name.tar.gz" -C "$tmp" "$name/aljuna" || die "the archive holds no $name/aljuna"
	[ -f "$tmp/$name/aljuna" ] || die "the archive holds no $name/aljuna"

	# The binary says which release it is; one that says another is not
	# what was asked for. A release older than the version command says
	# nothing and is taken on its checksum alone.
	chmod 755 "$tmp/$name/aljuna"
	if said=$("$tmp/$name/aljuna" version 2>/dev/null | sed -n 1p) && [ -n "$said" ]; then
		if [ "$said" != "aljuna $version" ]; then
			die "the binary in $name.tar.gz says it is '$said', not 'aljuna $version': nothing was installed"
		fi
		say "version ok ($said)"
	fi

	bindir="$prefix/bin"
	mkdir -p "$bindir" || die "cannot create $bindir"
	# Written beside the destination and renamed, so that a running aljuna is never half replaced.
	cp "$tmp/$name/aljuna" "$bindir/.aljuna.new" || die "cannot write to $bindir"
	chmod 755 "$bindir/.aljuna.new"
	mv -f "$bindir/.aljuna.new" "$bindir/aljuna"
	say "installed $bindir/aljuna ($version)"

	case ":${PATH:-}:" in
	*":$bindir:"*) ;;
	*) say "note: $bindir is not on your PATH; add it, for instance: export PATH=\"$bindir:\$PATH\"" ;;
	esac
	if ! command -v cc >/dev/null 2>&1 && ! command -v gcc >/dev/null 2>&1 && ! command -v clang >/dev/null 2>&1; then
		say "note: no C compiler found; aljuna build needs one (cc, gcc or clang)"
	fi
}

main "$@"
