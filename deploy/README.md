# deploy

The server that serves deox.cc and its playground: an Ubuntu 26.04
machine with nginx, certbot, and `cmd/deox-play` in a sandbox. Nothing
here is secret, and nothing secret goes here.

## Setting it up, and keeping it set up

As root, on the server, from a fresh clone of main:

    d=$(mktemp -d) && git clone -q --depth 1 https://github.com/poolpOrg/deox "$d/deox" &&
        sh "$d/deox/deploy/setup.sh"

`setup.sh` is safe to run again, and the same lines are what to run
after a change here, once main has it. Not from `/srv/deox/src`: that
checkout is `deox-build`'s, and git as root refuses it ("detected
dubious ownership"), which is the right refusal for a root that would
run what another user's checkout holds.

It installs the packages, opens 22, 80 and 443 and nothing else (ufw),
fetches the wasi-sdk sysroot and binaryen that CI pins (by digest),
makes the users, clones the site and the source, installs the units and
nginx's configuration, asks for the certificate when deox.cc points at
the server, and builds the playground.

## Updating

- **The site** updates itself. `.github/workflows/site.yml` builds it
  from main on every push and every quarter of an hour, and commits it
  to the branch `site`; `deox-site.timer` pulls that branch every minute
  into `/srv/deox/site`, and nginx serves its `htdocs/`. To pull now:
  `systemctl start deox-site`.
- **The playground** updates itself too. `deox-play-update.timer` looks
  at main every minute, and rebuilds `deox` and `deox-play` when
  something they are built from changed (anything but `docs/`,
  `htdocs/`, `examples/`, `bench/`, `editors/`, `deploy/`, `scripts/`,
  `.github/` and Markdown). The build runs at idle priority, beside the
  service, and takes a few minutes on the server's one CPU. It compiles
  a hello world through the new service, and puts the previous binaries
  back when that fails; that commit is then left alone until main moves
  again. To rebuild now: `/opt/deox/bin/update-playground -f`.
  At the start and at the end of each run it cuts its Go build cache
  back to its newest entries, and it starts no build on a disk that
  could not hold one (below).
- **The configuration** here: run `setup.sh` again (above). Nothing
  else installs the updater, the sandbox or the units, so a change to
  them reaches the server only so. `setup.sh` writes the commit it
  ran from in `/opt/deox/DEPLOY`, and `htdocs/live.py` reports it as
  "server deploy", stale when `deploy/` there is not main's.

Whether all of it has reached deox.cc, `htdocs/live.py` says, from any
checkout: it compares what the site serves with the branch `site` and
with main, and names what is behind, the build of the site, the
server's pull, or the playground's rebuild
([`htdocs/README.md`](../htdocs/README.md), Publishing). For the last
it reads `/api/revision`, where `deox-play` states what
`update-playground` recorded in `/opt/deox/REVISION`, the commit whose
build is in place, and in `/opt/deox/FAILED`, the commit of a build
that did not compile a hello world. It finds the two files beside the
directory of its own binary, or where `-revision` says. `/api/health`
states, after `ok`, what is free on the disk that holds them
(`free_mib`) and the commit in `DEPLOY` (`deploy`), which `live.py`
reports as "server disk" and "server deploy".

## When the disk fills

The server's disk is small, 7.9 GiB, and on 2026-12-06 it filled: the
playground's Go build cache had grown to 3.6 GiB, one build of each new
main at a time, and from then on every pull of the site failed with
"No space left on device", so deox.cc served the pages of some hours
before while everything looked up. On 2026-12-07 it filled again,
with 3.2 GiB of build cache. Whatever let the cache grow past its cap
(an updater installed before the cap is one way: see "server deploy"
above), the cut had two holes: it came only after a build that
succeeded, and the fetch of main, which comes first, fails on a full
disk, so no run reached it again. These are in place since.

- **The build cache is bounded.** At the start of every run, before
  the fetch, and at its end, however it ends, `update-playground` cuts
  `/var/lib/deox-build/cache` back to 768 MiB when it is over 1 GiB,
  deleting the entries no recent build used, and further when the disk
  is under 1 GiB free. A failed build, or a fetch a full disk refused,
  is cut back by the next run, a minute later, if not by its own end.
  The module cache beside it, `/var/lib/deox-build/go`, is kept: it is
  what a build would download again.
- **A fetch that fails says so.** In one warning, with what is free on
  the disk, so a full disk is told from a network that is down.
- **No build starts on a disk that cannot hold it.** Under 1 GiB free,
  `update-playground` first cuts the build cache back, and if that
  does not free enough it builds nothing, says why, and ends with an
  error, so `systemctl --failed` lists `deox-play-update`. The site
  keeps being pulled: its unit is another.
- **A warning comes first.** Under 2 GiB free, every run of
  `update-playground`, one a minute, logs a warning, and
  `htdocs/live.py`, from any checkout, reports "server disk" stale.

To see where the disk stands:

    /opt/deox/bin/update-playground disk
    journalctl -p warning -u deox-play-update --since today
    systemctl --failed
    df -h /

The first prints what is free, the sizes of the build cache, the
module cache and the source, and whether a build would be refused. The
second shows the warnings and the refusals, with systemd's own line
for a run that failed: the script logs nothing else as a warning.

What to clear, the safest first:

    /opt/deox/bin/update-playground trim     # the build cache, to 768 MiB
    journalctl --vacuum-size=50M             # the journal
    apt-get clean                            # downloaded packages
    rm -rf /var/lib/deox-build/cache         # the whole build cache

Removing the whole build cache costs one slow build, a few minutes; it
loses nothing else. `/var/lib/deox-build/go` can go too, at the cost of
downloading the Go modules and toolchain again. Then
`systemctl start deox-site` pulls the site at once.

The site's checkout, `/srv/deox/site`, holds one commit of the branch
`site` and drops the one it replaces at each pull, so it stays the size
of the site. The journal is capped at 100 MiB
(`systemd/journald-deox.conf`).

`deploy/test-update-playground.sh` tries the script's part in this on a
directory made for the purpose, with no server and no build.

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
  `/api/compile`, `/api/fmt` and `/api/test` to 30 a minute per
  address. The unit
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
| The source the playground is built from | `/srv/deox/src` (user `deox-build`) |
| The build's state | `/var/lib/deox-build`: the Go build cache in `cache`, bounded; the module cache in `go`; the binaries just built in `out` |
| `deox`, `deox-play`, `deox-sandbox`, `update-playground` | `/opt/deox/bin`; the commit built in `/opt/deox/REVISION` |
| The wasi-sdk sysroot and binaryen | `/opt/deox/toolchain` |
| nginx | `/etc/nginx/sites-available/deox.cc`, `/etc/nginx/snippets/deox-tls.conf` |
| The units | `/etc/systemd/system/deox-{play,site,play-update}.*` |
| The certificate | `/etc/letsencrypt/live/deox.cc` |
| Logs | `journalctl -u deox-play`, `-u deox-site`, `-u deox-play-update`; `/var/log/nginx` |

Sizes seen on 2026-12-06, when the disk (`/`, 7.9 GiB) was full:

| What | Size |
| --- | --- |
| `/var/lib/deox-build`, almost all of it the build cache | 3.6 GiB, unbounded then; now cut to 768 MiB when over 1 GiB |
| `/srv/deox/site/.git` | 37 MiB |
| The journal | 50 MiB; capped at 100 MiB now |
