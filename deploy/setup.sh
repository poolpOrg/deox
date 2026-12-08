#!/bin/sh
# deploy/setup.sh: sets up, or brings up to date, the server that
# serves deox.cc and its playground. Run it as root on an Ubuntu (26.04)
# from a checkout of the repository; it is safe to run again, and is
# what to run after a change under deploy/:
#
#	sh /srv/deox/src/deploy/setup.sh
#
# The first time, from any checkout:
#
#	git clone --depth 1 https://github.com/poolpOrg/deox /tmp/deox
#	sh /tmp/deox/deploy/setup.sh
#
# deploy/README.md says what goes where.
set -eu

DOMAIN=deox.cc
REPO=https://github.com/poolpOrg/deox.git
here=$(cd "$(dirname "$0")" && pwd)

say() { printf '== %s\n' "$*"; }

[ "$(id -u)" = 0 ] || { echo "setup.sh: run it as root" >&2; exit 1; }

say "packages"
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
# nginx and certbot serve the site; git pulls it; clang-20 and lld-20
# with the wasm32 builtins, and Go, are deox web's and the build's.
apt-get install -y -qq --no-install-recommends \
	nginx certbot git ca-certificates curl ufw bubblewrap \
	clang-20 lld-20 libclang-rt-20-dev-wasm32 golang-go >/dev/null

say "firewall: ssh, http, https"
ufw allow 22/tcp >/dev/null
ufw allow 80/tcp >/dev/null
ufw allow 443/tcp >/dev/null
ufw default deny incoming >/dev/null
ufw --force enable >/dev/null

say "toolchain: the wasi-sdk sysroot and binaryen, as CI pins them"
# The same releases and digests as .github/workflows/ci.yml: Ubuntu's
# wasi-libc predates wasm32-wasip1, and its binaryen has no wasm-merge
# that takes a module with tasks.
tc=/opt/deox/toolchain
mkdir -p "$tc" /opt/deox/bin
fetch() { # URL SHA256 DIR
	[ -d "$tc/$3" ] && return 0
	f=$(mktemp)
	curl -sSfL --retry 3 -o "$f" "$1"
	echo "$2  $f" | sha256sum -c - >/dev/null
	tar -C "$tc" -xf "$f"
	rm -f "$f"
}
fetch https://github.com/WebAssembly/wasi-sdk/releases/download/wasi-sdk-26/wasi-sysroot-26.0.tar.gz \
	194c8f985942d083420bed1a0af3e3a2eeb3bd41bdd0b504c73322e31c08ba41 wasi-sysroot-26.0
fetch https://github.com/WebAssembly/binaryen/releases/download/version_130/binaryen-version_130-x86_64-linux.tar.gz \
	0a18362361ad05465118cd8eeb72edaeec89de6894bc283576ef4e07aa3babcc binaryen-version_130
ln -sfn wasi-sysroot-26.0 "$tc/wasi-sysroot"
ln -sfn binaryen-version_130 "$tc/binaryen"
# libclang-rt-20-dev-wasm32 has the builtins for wasm32-wasi, and clang
# may look for wasm32-wasip1's elsewhere: they are linked as the file it
# asks for (as in ci.yml).
want=$(clang-20 --target=wasm32-wasip1 -print-libgcc-file-name)
if [ ! -e "$want" ]; then
	have=$(find "$(clang-20 -print-resource-dir)/lib" -name 'libclang_rt.builtins*.a' -path '*wasi*' | head -1)
	mkdir -p "$(dirname "$want")"
	ln -sf "$have" "$want"
fi

say "users and directories"
for u in deox-site deox-play deox-build; do
	id "$u" >/dev/null 2>&1 || useradd --system --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin "$u"
done
mkdir -p /srv/deox /var/www/acme /var/lib/deox-build
chown deox-build:deox-build /var/lib/deox-build
if [ ! -d /srv/deox/site/.git ]; then
	install -d -o deox-site -g deox-site /srv/deox/site
	runuser -u deox-site -- git clone -q --depth 1 --branch site "$REPO" /srv/deox/site
fi
if [ ! -d /srv/deox/src/.git ]; then
	install -d -o deox-build -g deox-build /srv/deox/src
	runuser -u deox-build -- git clone -q "$REPO" /srv/deox/src
fi

say "the sandbox and the units"
install -m 0755 "$here/deox-sandbox" /opt/deox/bin/deox-sandbox
install -m 0755 "$here/update-playground.sh" /opt/deox/bin/update-playground
# The commit of the checkout this runs from, for /api/health to state
# and htdocs/live.py to compare: nothing but this script installs the
# updater, the sandbox and the units again, so what deploy/ held at that
# commit stays until setup.sh is run again, and live.py says when it
# differs from main's. HEAD, and not the last commit that changed
# deploy/: in a shallow clone, as README.md has it, that would be the
# clone's one commit whatever it changed. Git refuses a checkout that
# another user owns ("dubious ownership"), so it is asked as its owner.
# A copy of deploy/ that is not in a git checkout records nothing.
owner=$(stat -c %U "$here")
if [ "$owner" = "$(id -un)" ]; then
	deployed=$(git -C "$here" rev-parse HEAD 2>/dev/null) || deployed=
else
	deployed=$(runuser -u "$owner" -- git -C "$here" rev-parse HEAD 2>/dev/null) || deployed=
fi
if [ -n "$deployed" ]; then
	echo "$deployed" >/opt/deox/DEPLOY
else
	rm -f /opt/deox/DEPLOY
fi
for f in deox-play.service deox-site.service deox-site.timer deox-play-update.service deox-play-update.timer; do
	install -m 0644 "$here/systemd/$f" /etc/systemd/system/$f
done
# The journal is capped: the disk is small (deploy/README.md, "When the
# disk fills").
install -d /etc/systemd/journald.conf.d
install -m 0644 "$here/systemd/journald-deox.conf" /etc/systemd/journald.conf.d/deox.conf
systemctl restart systemd-journald
systemctl daemon-reload
systemctl enable --now deox-site.timer deox-play-update.timer >/dev/null 2>&1
systemctl start deox-site.service

say "nginx"
install -m 0644 "$here/nginx/deox-tls.conf" /etc/nginx/snippets/deox-tls.conf
rm -f /etc/nginx/sites-enabled/default
if [ -e "/etc/letsencrypt/live/$DOMAIN/fullchain.pem" ]; then
	install -m 0644 "$here/nginx/deox.cc.conf" /etc/nginx/sites-available/$DOMAIN
else
	install -m 0644 "$here/nginx/deox.cc-http.conf" /etc/nginx/sites-available/$DOMAIN
fi
ln -sfn /etc/nginx/sites-available/$DOMAIN /etc/nginx/sites-enabled/$DOMAIN
nginx -t -q
systemctl enable --now nginx >/dev/null 2>&1
systemctl reload nginx

say "certificate"
# Let's Encrypt, by certbot's webroot; certbot.timer renews it, and the
# deploy hook reloads nginx when it has. Let's Encrypt resolves the names
# itself, so certbot is asked whatever this server's resolver still has
# cached; when the names do not point here yet it fails, and the site
# stays on HTTP until setup.sh runs again.
install -d /etc/letsencrypt/renewal-hooks/deploy
printf '#!/bin/sh\nsystemctl reload nginx\n' >/etc/letsencrypt/renewal-hooks/deploy/reload-nginx
chmod 0755 /etc/letsencrypt/renewal-hooks/deploy/reload-nginx
if [ ! -e "/etc/letsencrypt/live/$DOMAIN/fullchain.pem" ]; then
	if certbot certonly -n --agree-tos --register-unsafely-without-email \
		--webroot -w /var/www/acme -d "$DOMAIN" -d "www.$DOMAIN"; then
		install -m 0644 "$here/nginx/deox.cc.conf" /etc/nginx/sites-available/$DOMAIN
		nginx -t -q
		systemctl reload nginx
	else
		echo "setup.sh: no certificate for $DOMAIN and www.$DOMAIN: do they point here"
		echo "          (A and AAAA)? The site stays on HTTP; run setup.sh again."
	fi
fi
systemctl enable --now certbot.timer >/dev/null 2>&1

say "the playground"
/opt/deox/bin/update-playground -f

say "done"
