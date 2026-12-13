# deploy

The server that serves deox.cc and its playground: an Ubuntu 26.04
machine with nginx, certbot, and `cmd/deox-play` in a sandbox. Nothing
here is secret, and nothing secret goes here.

## Setting it up, and keeping it set up

As root, on the server, from a fresh clone of main:

    d=$(mktemp -d) && git clone -q --depth 1 https://github.com/poolpOrg/deox "$d/deox" &&
        sh "$d/deox/deploy/setup.sh"; rm -rf "$d"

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
  It copies the page programs of `examples/` to `/opt/deox/warm`, also
  when only `examples/` moved, and the service builds them into its
  cache once its first build, the check, has ended, so that the
  playground's first click on one is not a compile
  (`docs/playground-pages.md`, step 4; `warmed` and `warm_failed` in
  `/api/health`).
- **The updater, the sandbox and the units** update themselves (the
  self-update, below): `update-playground.sh`, `deox-sandbox`, the
  units under `systemd/` and the journal's cap follow main's `deploy/`
  a few minutes after a commit that changes them has passed CI.
  `/opt/deox/DEPLOY` holds the commit they were installed from, and
  `htdocs/live.py` reports it as "server deploy": stale when those files
  there are neither main's nor those of the last commit CI passed (or a
  newer one) ten minutes after CI passed it.
- **The rest of the configuration** here, the packages, the firewall,
  nginx, the certificate and the users: run `setup.sh` again (above).
  Nothing else changes them. `setup.sh` records the commit it ran from
  in `/opt/deox/SETUP` as well, which the self-update leaves alone, and
  `live.py` reports it as "server setup": stale, naming the files,
  when what only `setup.sh` installs has changed on main since, and
  MISSING on a server where `setup.sh` has not run since it began to
  record one. nginx's sites compress the playground's
  modules (`application/wasm`, a third of their size) and the site's
  text for a client that asks.
- **What a browser keeps.** nginx's sites send `Cache-Control` by the
  map of `$deox_cache`: `no-cache` for the pages, `style.css`,
  `main.js`, the JSON and the rest of the text, so a browser revalidates
  them on every use (a 304 when unchanged); an hour for the images; none
  for `/api/`. The build fingerprints no name, the mascot and
  `assets/ray.webp` included, so nothing has a long `max-age`. A change
  to the map is installed by `setup.sh`; `live.py`'s "server cache"
  asks the site for what the map of the commit `setup.sh` ran from
  says, and `test-update-playground.sh` holds both sites' maps.

## The self-update

Each run of `update-playground`, once a minute, fetches main's last 50
commits into a clone of root's own, `/var/lib/deox-deploy`, and compares
the files it keeps at the head with what is installed, byte for byte:
the updater, the sandbox, the seven units and `journald-deox.conf`. When
one differs, it asks GitHub for the last commit of main whose run of the
workflow `ci` passed (one unauthenticated request to the runs of
`ci.yml`, at most every five minutes), and takes the files from that
commit, so a red main never installs itself. When GitHub does not
answer, nothing moves.

It never goes back. The commit in `DEPLOY` may be newer than CI's last
green one: `setup.sh` run from a fresh clone of main records the head.
The order of the 50 commits says which is newer. An installed commit
that is not among them, or not main's at all, is older; a green commit
that is not among them (CI has passed nothing in the last 50 commits)
cannot be placed, and then nothing moves and the journal says why. In
the day before 9 December 01:30 UTC main took 156 commits, and CI's last
green commit, looked at each minute, was 4 commits behind the head at
the median, 10 at the 95th percentile and 20 at most, so 50 holds it. Measured
on a clone of main that day, the clone is 15.5 MiB at a depth of 1,
16.0 MiB at 50 and 16.6 MiB at 200: the 50 cost about half a MiB.

Each file is checked before any is moved: `sh -n` for
the two scripts and a dry `disk` run of the new updater,
`systemd-analyze verify` for the units. When all pass, each is written
beside its target and renamed over it, so what runs is the old file or
the new one, never a part; systemd is reloaded only when a unit
changed, a changed timer and `deox-play` are restarted, and the journal
gets one warning, "self-update: installed ... from COMMIT". When one
fails, nothing is moved, the commit goes to
`/opt/deox/SELFUPDATE_FAILED` and is not tried again, and `live.py`
reports it as FAIL until a later commit installs.

**What this means for trust.** Before the self-update, a change to these
files ran as root on the server only once someone ran `setup.sh`. With
it, a commit on main that changes them runs as root within minutes of
CI passing it, with no person in between. What bounds that: only the
files listed above are installed, never anything else of `setup.sh`;
they come from main on GitHub, read by root, not from `/srv/deox/src`,
which `deox-build` owns; CI must have passed the commit; the checks
must pass; and the pin stops it all. What does not: a script that is
hostile and well formed passes every check, so whoever can merge to
main can run code as root on the server, as whoever can merge already
runs code as `deox-build` there through the playground's build.

To stop it, and to choose:

    touch /opt/deox/PIN               # no self-update; live.py says pinned
    rm /opt/deox/PIN                  # self-update again
    touch /opt/deox/SELFUPDATE_ANY    # main's head, whatever CI says of it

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
(`free_mib`), the commit in `DEPLOY` (`deploy`) and the one in `SETUP`
(`setup`), which `live.py` reports as "server disk", "server deploy"
and "server setup". A commit the server names that a shallow checkout,
as CI's, does not hold, `live.py` fetches by deepening it, 100 of main's
commits at a time up to 1,000, and past that it cannot tell.

"server deploy" compares `DEPLOY` with main's head, and, when `deploy/`
differs there, with CI's last green commit, which it asks GitHub's API
for, as the self-update does (with `$GH_TOKEN` or `$GITHUB_TOKEN` when
set). It says ok when the server has that commit's `deploy/` or a newer
one, naming the changes on main CI has not passed yet, and ok, within
ten minutes of CI passing it, while the self-update installs it.

**"Cannot tell" is not green.** When `live.py` cannot answer a check,
because GitHub's API or the site did not answer, or this checkout lacks
a commit it needs, it prints a line that starts with `CANNOT   tell:`
and says why, and exits 2. In the site-live workflow that run fails,
red like a stale one; its summary shows the `CANNOT` line where a
current check would show `ok`. It means that check was not made, not
that the server is current: run the workflow again, or `live.py` from
a checkout with main fetched, or fix what the line names.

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
- **The trend is kept.** Once an hour `update-playground` adds what is
  free to `/opt/deox/DISKLOG`, a week of it; `/api/health` gives what
  was free a day ago, and `live.py` reports "server disk" stale when the
  last day's loss would bring the disk under the 1 GiB a build needs
  within three days.
- **The rest, weekly.** `deox-disk.timer` runs `update-playground
  weekly`: it clears apt's cache of downloaded packages, holds the
  journal to its cap, and counts the kernels that are not the running
  one and the size of `/var/log`, into the journal and
  `/opt/deox/DISKREPORT`, which `/api/health` and `live.py` show. It
  removes no kernel: `apt autoremove` is for whoever reads the count.

To see where the disk stands:

    /opt/deox/bin/update-playground disk
    journalctl -p warning -u deox-play-update --since today
    systemctl --failed
    df -h /

The first prints what is free, the sizes of the build cache, the
module cache and the source, whether a build would be refused, the
self-update's pin or failure, the weekly count, and the ten largest
directories. The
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
| The page programs deox-play builds into its cache at its start (`-warm`) | `/opt/deox/warm`, copied by `update-playground` from the commit it runs |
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
