#!/usr/bin/env bash
# Install Debian packages on a CI runner without waiting on a mirror.
#
# `apt-get update && apt-get install` usually takes forty seconds on a
# GitHub runner and has taken eleven and thirty-two minutes, silent,
# when a mirror stalled: that, and not the tests, is what took the
# driver job to its timeout. So:
#
#   - the .deb files are kept in $APT_ARCHIVES, which the job caches.
#     With them there, and with the package lists the runner's image
#     came with, nothing is fetched at all;
#   - failing that, the packages the image's lists name are downloaded,
#     without fetching new lists;
#   - failing that (a package was superseded and is gone from the
#     mirror), the lists are fetched and the packages installed as
#     before. This is remembered for the image, in $APT_ARCHIVES, so
#     the next run does not try the first two again;
#   - every fetch has a timeout and a few retries, `apt-get update` a
#     limit after which it is tried again, and nothing is quiet: when
#     it is slow the log says on what.
#
#   scripts/ci-apt.sh PACKAGE...
#   APT_ARCHIVES=DIR   where the .deb files are kept (default: apt's own
#                      directory, which no job caches)
#
# With $GITHUB_OUTPUT set it writes `debs=HASH` there, a hash of the
# names of the files kept: the job saves its cache under a key made of
# it, so a new cache is stored only when a package changed.
set -euo pipefail

if [ "$#" -eq 0 ]; then
	echo "usage: [APT_ARCHIVES=DIR] scripts/ci-apt.sh PACKAGE..." >&2
	exit 2
fi

sudo=
if [ "$(id -u)" -ne 0 ]; then
	sudo=sudo
fi

opts=(
	-o Acquire::Retries=4
	-o Acquire::http::Timeout=20
	-o Acquire::https::Timeout=20
	-o DPkg::Lock::Timeout=120
	-o Dpkg::Use-Pty=0
)
archives=${APT_ARCHIVES:-}
marker=
if [ -n "$archives" ]; then
	mkdir -p "$archives/partial"
	opts+=(-o "Dir::Cache::Archives=$archives")
	# $ImageVersion is the runner image's; the lists are as old as it.
	marker="$archives/lists-fetched-for-image-${ImageVersion:-unknown}"
fi
export DEBIAN_FRONTEND=noninteractive

# One deadline on the whole of it, every step's bound cut to what is left
# of it: the steps' own bounds (an eight-minute download, three
# four-minute updates, an eight-minute install and its retry) added up to
# 40 minutes when each stalled in turn, past a job's 30 (main's review of
# #2077). Past it the next step gets a second, fails, and says so. Twelve
# minutes ends before the shortest job that installs with it times out
# (20, the frontend's and five others'; prose.yml's 15), a minute or more
# of setup before it; the lint job's ShellCheck install, in a 10-minute
# job, sets its own five.
deadline=$(($(date +%s) + ${CI_APT_MINUTES:-12} * 60))
# bound SECONDS: SECONDS, or what is left of the deadline when less, a
# second at least.
bound() {
	local left=$((deadline - $(date +%s)))
	if [ "$left" -lt "$1" ]; then
		[ "$left" -gt 1 ] || {
			echo "ci-apt: past its ${CI_APT_MINUTES:-12}-minute deadline" >&2
			left=1
		}
		echo "$left"
	else
		echo "$1"
	fi
}

# A self-hosted runner keeps its system between jobs, and a job
# cancelled while apt was unpacking leaves dpkg half-configured: every
# apt-get after it fails with "dpkg was interrupted" until someone runs
# `dpkg --configure -a`. Finish what that job left before installing.
if [ -n "$($sudo dpkg --audit 2>/dev/null)" ]; then
	echo "dpkg was left half-configured by an earlier job; finishing it" >&2
	$sudo dpkg --configure -a
	$sudo apt-get "${opts[@]}" install -f -y -q
fi

# leave_mirror: from here on, fetch from the archive's own server, not
# the runner's mirror. The sources' archive URLs are rewritten, and so is
# the mirror list GitHub's images read them through (mirror+file:
# /etc/apt/apt-mirrors.txt), which the rewrite alone missed: web-4's
# install at #2072 left the mirror and went on at the same one, a file a
# few seconds, until the job's 30 minutes. The archive's own server is
# ports.ubuntu.com for an architecture archive.ubuntu.com does not carry.
leave_mirror() {
	local own=http://archive.ubuntu.com/ubuntu/
	case "$(dpkg --print-architecture)" in
	amd64 | i386) ;;
	*) own=http://ports.ubuntu.com/ubuntu-ports/ ;;
	esac
	$sudo sed -i -E 's#https?://[^ /]*archive\.ubuntu\.com/ubuntu#http://archive.ubuntu.com/ubuntu#g' \
		/etc/apt/sources.list /etc/apt/sources.list.d/*.list /etc/apt/sources.list.d/*.sources 2> /dev/null || true
	# The list keeps its official servers (archive, security, ports
	# .ubuntu.com), in their order and priorities, and loses the cloud's
	# mirror (us-east-1.ec2.archive.ubuntu.com, azure.archive.ubuntu.com
	# on #2072's runner); none left, the archive's own server.
	if [ -f /etc/apt/apt-mirrors.txt ]; then
		local kept
		kept=$(grep -E '^https?://(archive|security|ports)\.ubuntu\.com/' /etc/apt/apt-mirrors.txt || true)
		# security.ubuntu.com alone serves the -security pocket only: the
		# archive's own server goes after it (main's review of #2077).
		grep -qE '^https?://(archive|ports)\.ubuntu\.com/' <<< "$kept" || kept=$(printf '%s\n%s' "$kept" "$own" | sed '/^$/d')
		printf '%s\n' "$kept" | $sudo tee /etc/apt/apt-mirrors.txt > /dev/null
	fi
}

# install, with a bound on the whole of it as download has: past eight
# minutes it stops (124), and the half-unpacked packages are configured.
install() {
	local rc=0
	$sudo timeout "$(bound 480)" apt-get "${opts[@]}" install -y -q "$@" || rc=$?
	if [ "$rc" -eq 124 ]; then
		echo "apt-get install hit its bound (eight minutes, or what was left of the deadline)" >&2
		$sudo dpkg --configure -a || true
	fi
	return "$rc"
}

# A download with a bound on the whole of it: apt's own timeout and
# retries are per file, and a mirror that answers each file slowly kept
# one install busy for 25 minutes, file after file (8 December, the
# driver job). Past the bound the mirror is left for the archive's own
# server, and the lists are fetched again from it below.
download() {
	local rc=0
	$sudo timeout "$(bound 480)" apt-get "${opts[@]}" install -y -q "$@" || rc=$?
	if [ "$rc" -eq 124 ]; then
		echo "the download hit its bound (eight minutes, or what was left of the deadline); leaving the mirror for the archive's own server" >&2
		leave_mirror
		# Stopped while unpacking, dpkg is left half-configured.
		$sudo dpkg --configure -a || true
	fi
	return "$rc"
}

have_debs() {
	[ -n "$archives" ] && ls "$archives"/*.deb > /dev/null 2>&1
}

start=$(date +%s)
how=
if [ -z "$marker" ] || [ ! -e "$marker" ]; then
	# Each of these fails having installed nothing: apt has every
	# package in hand before it unpacks the first.
	if have_debs && install --no-download "$@"; then
		how="from the packages kept, fetching nothing"
	elif [ -n "$archives" ] && download "$@"; then
		how="downloading what the image's lists name"
	fi
fi
if [ -z "$how" ]; then
	how="after apt-get update"
	updated=0
	for attempt in 1 2 3; do
		if $sudo timeout "$(bound 240)" apt-get "${opts[@]}" update -q; then
			updated=1
			break
		fi
		echo "apt-get update: attempt $attempt failed or took over four minutes" >&2
	done
	if [ "$updated" -eq 0 ]; then
		echo "apt-get update failed three times; installing with the lists there are" >&2
	fi
	install "$@" || {
		echo "apt-get install failed or hit its bound; once more, from the archive's own server" >&2
		leave_mirror
		$sudo timeout "$(bound 240)" apt-get "${opts[@]}" update -q || echo "apt-get update from the archive's own server failed; installing with the lists there are" >&2
		install "$@"
	}
	if [ -n "$marker" ]; then
		$sudo touch "$marker"
	fi
fi
echo "installed $how in $(($(date +%s) - start)) s: $*"

if [ -n "$archives" ]; then
	# Give the files back to whoever runs the job, for the cache step to
	# read them, and keep one version of each package and one marker.
	$sudo chown -R "$(id -u):$(id -g)" "$archives"
	rm -rf "$archives/partial" "$archives/lock"
	(
		cd "$archives"
		# NAME_VERSION_ARCH.deb, newest last for each name.
		find . -maxdepth 1 -name '*.deb' -printf '%f\n' | LC_ALL=C sort -V | awk -F_ '
			{ if (last[$1] != "") print last[$1]; last[$1] = $0 }' | xargs -r rm -f
		find . -maxdepth 1 -name 'lists-fetched-for-image-*' ! -name "$(basename "$marker")" -delete
	)
	if [ -n "${GITHUB_OUTPUT:-}" ]; then
		hash=$(find "$archives" -maxdepth 1 -type f -printf '%f\n' | LC_ALL=C sort | sha256sum | cut -c1-16)
		echo "debs=$hash" >> "$GITHUB_OUTPUT"
	fi
	echo "$(find "$archives" -maxdepth 1 -name '*.deb' | wc -l) packages kept in $archives ($(du -sh "$archives" | cut -f1))"
fi
