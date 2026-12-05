# deploy

The server that serves deox.cc and its playground: an Ubuntu 26.04
machine with nginx, certbot, and `cmd/deox-play` in a sandbox. Nothing
here is secret, and nothing secret goes here.

## Setting it up, and keeping it set up

As root, on the server, from a checkout:

    git clone --depth 1 https://github.com/poolpOrg/deox /tmp/deox
    sh /tmp/deox/deploy/setup.sh

`setup.sh` is safe to run again, and is what to run after a change
here (from `/srv/deox/src` once main has it):

    git -C /srv/deox/src pull && sh /srv/deox/src/deploy/setup.sh

It installs the packages, opens 22, 80 and 443 and nothing else (ufw),
fetches the wasi-sdk sysroot and binaryen that CI pins (by digest),
makes the users, clones the site and the source, installs the units and
nginx's configuration, asks for the certificate when deox.cc points at
the server, and builds the playground.

## Updating

- **The site** updates itself. `.github/workflows/site.yml` builds it
  from main and commits it to the branch `site`; `deox-site.timer`
  pulls that branch every five minutes into `/srv/deox/site`, and nginx
  serves its `htdocs/`. To pull now: `systemctl start deox-site`.
- **The playground** is rebuilt from main daily by
  `deox-play-update.timer`, when main has moved. To rebuild now, after
  a merge that changes the compiler or `cmd/deox-play`:
  `/opt/deox/bin/update-playground` (`-f` builds even when main has not
  moved). It compiles a hello world through the new service, and puts
  the previous binaries back when that fails.
- **The configuration** here: run `setup.sh` again (above).

## TLS

Before deox.cc and www.deox.cc point at the server (A and AAAA),
nginx serves the site and the playground over HTTP, by the server's
address or any name (`nginx/deox.cc-http.conf`). Once they do, running
`setup.sh` again asks Let's Encrypt for the certificate (certbot's
webroot, `/var/www/acme`) and switches to `nginx/deox.cc.conf`: HTTPS,
HTTP and www redirected to https://deox.cc. `certbot.timer` renews it
twice a day when it is due, and
`/etc/letsencrypt/renewal-hooks/deploy/reload-nginx` reloads nginx when
it has. `certbot renew --dry-run` tries a renewal.

## The playground's sandbox

`deox-play` compiles whatever the page sends it, with clang; the module
it answers with runs in the visitor's browser, not here. On the server:

- `deox-play.service` runs it as `deox-play`, listening on
  127.0.0.1:8484 alone, with nginx proxying `/api/` to it and limiting
  `/api/compile` and `/api/fmt` to 30 a minute per address. The unit
  allows the loopback and no other address, a read-only system with a
  private `/tmp`, no home, no capabilities, 1 GiB of memory, 64
  processes and 90% of a CPU, for the service and its compiles
  together.
- Each compile goes through `deox-sandbox`, which runs `deox` in
  bubblewrap: every namespace unshared (no network, no other process),
  nothing of the system but `/usr` and `/opt/deox` (read-only), an
  empty `/tmp` and the request's directory, and files of at most
  64 MiB. `deox-play` kills it at 20 seconds (`-timeout`), one compile
  at a time (`-jobs 1`), sources of at most 64 KiB.

## Where things are

| What | Where |
| --- | --- |
| The site, the branch `site` | `/srv/deox/site` (user `deox-site`) |
| The source the playground is built from | `/srv/deox/src` (user `deox-build`), build cache in `/var/lib/deox-build` |
| `deox`, `deox-play`, `deox-sandbox`, `update-playground` | `/opt/deox/bin`; the commit built in `/opt/deox/REVISION` |
| The wasi-sdk sysroot and binaryen | `/opt/deox/toolchain` |
| nginx | `/etc/nginx/sites-available/deox.cc`, `/etc/nginx/snippets/deox-tls.conf` |
| The units | `/etc/systemd/system/deox-{play,site,play-update}.*` |
| The certificate | `/etc/letsencrypt/live/deox.cc` |
| Logs | `journalctl -u deox-play`, `-u deox-site`, `-u deox-play-update`; `/var/log/nginx` |
