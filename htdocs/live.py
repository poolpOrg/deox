#!/usr/bin/env python3
"""Check that the live site is main's.

    git fetch origin main site
    python3 -I htdocs/live.py          (from the repository's root)

Three things stand between a commit on main and deox.cc, and each can
fall behind on its own. This asks the site what it serves and says
which of the three is stale, and by how much:

site build
    .github/workflows/site.yml builds the site from main and commits it
    to the branch `site`. build.py writes the commit it built from in
    revision.txt, so the branch's head says which commit of main it is:
    it must be main's head, or main's head must be younger than the
    grace, since a build takes minutes.

server pull
    The server pulls the branch `site` every minute. What it serves
    must be the branch's head: its revision.txt, and the bytes of a
    sample of its files, each compared with the blob the branch holds.

playground rebuild
    The server rebuilds the compiler and cmd/deox-play from main, and
    records the commit once that build compiles a hello world
    (deploy/update-playground.sh). /api/revision states it: it must be
    main's head, within the grace. Then one program is compiled by the
    service and run here under node, with the host of this tree: the
    first of presets.json's "first" must print what is written there.

Two more things on the server stop the first three without a word:

server disk
    A full disk stops the pull and the rebuild both, and it has filled
    twice. /api/health states what is free on it: under 2 GiB, the
    margin under which the updater warns, it is stale, and so it is when
    the last day's loss, from the server's own hourly log, would bring it
    under the 1 GiB a build needs within three days.

server deploy
    The updater, the sandbox and the units are installed by
    deploy/setup.sh, which writes the commit it ran from in DEPLOY, and
    by the self-update since, which moves DEPLOY; /api/health states it:
    those files at that commit must be main's head's, unless the
    self-update is pinned; a self-update that failed its checks is a
    failure. The self-update installs only
    what CI passed, so when the head's deploy/ is not the server's, the
    server's must be that of the last commit of main whose run of the
    workflow ci passed (GitHub's API says which, with $GH_TOKEN or
    $GITHUB_TOKEN when set), or newer, once that run is older than the
    deploy grace. Without the API's answer it cannot tell.

server setup
    What only deploy/setup.sh installs, nginx's sites and the rest of
    deploy/ but the self-update's files, notes and tests, is what
    deploy/ held at the commit setup.sh last ran from, SETUP, which the
    self-update leaves alone: it must be main's head's, file for file.
    A server with no SETUP is MISSING: whether those files are main's
    is not known until setup.sh runs again.

server cache
    nginx's site, as setup.sh installed it at SETUP, maps each path to
    the Cache-Control it sends (deploy/nginx/deox.cc.conf, the map of
    $deox_cache): a page, a stylesheet, a script, presets.json and two
    images must be served with what that map says, the text no-cache
    and the images an hour, and a header that differs is a failure. A
    site installed before the map sends none, and nothing is asked.

The commits the server names (DEPLOY, SETUP, CI's green one) must be in
the checkout. A shallow one, as CI's is, is deepened DEEPEN_STEP commits
at a time, up to DEEPEN_MAX, until it holds them; past that it cannot
tell.

A site built before revision.txt, and a service built before
/api/revision or before /api/health said these, are reported as that,
MISSING, and not as stale.

It reads the refs of the checkout it is run in, deepens a shallow one
from its remote as above, and sends nothing but GETs for pages, one to
GitHub's API when the server's deploy/ is not the head's, and one
program to compile. Options:

    --site URL         the site, https://deox.cc
    --main REF         main, origin/main
    --branch REF       the built site, origin/site
    --grace MIN        how long a build or a rebuild may take, 20
    --pull-grace MIN   how long the server's pull may take, 5
    --deploy-grace MIN how long the self-update may take after CI, 10
    --sample N         the files compared beyond the top directory's, 40
    --no-run           compile the program but do not run it (no node)

It exits 0 when all is current, 1 when something is stale or missing,
2 when it could not tell (the site did not answer, a ref is not here).
"""
import argparse
import calendar
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
AGENT = "deox-live-check"

RUNNER = """import { run } from "./deox_host.js";
import { readFileSync } from "node:fs";
const r = await run(readFileSync("app.wasm"), {
  args: ["app"],
  stdout: (t) => process.stdout.write(t),
  stderr: (t) => process.stderr.write(t),
});
process.exitCode = r.code;
"""


class CannotTell(Exception):
    pass


def git(*args, check=True):
    r = subprocess.run(["git", "-C", ROOT, *args], capture_output=True)
    if r.returncode != 0:
        if check:
            raise CannotTell(f"git {' '.join(args)}: {r.stderr.decode(errors='replace').strip()}")
        return None
    return r.stdout


def fetch(url, data=None, timeout=60):
    """The status and the body of url; a status that is an error is
    returned, a site that does not answer is CannotTell."""
    headers = {"User-Agent": AGENT, "Cache-Control": "no-cache"}
    if data is not None:
        headers["Content-Type"] = "text/plain"
    req = urllib.request.Request(url, data=data, headers=headers)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return resp.status, resp.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()
    except (urllib.error.URLError, OSError) as e:
        raise CannotTell(f"{url}: {e}")


def short(rev):
    return rev[:8] if rev else "nothing"


def minutes(seconds):
    m = int(seconds // 60)
    if m < 120:
        return f"{m} min"
    if m < 48 * 60:
        return f"{m // 60} h {m % 60} min"
    return f"{m // (24 * 60)} days"


def is_commit(text):
    return 7 <= len(text) <= 64 and all(c in "0123456789abcdef" for c in text)


def behind(old, new):
    """How far the commit old is behind the commit new of main: the
    count of commits and the age in seconds of the oldest of them, the
    time for which old has not been main's head. A commit this checkout
    does not hold (a shallow one) gives no count, and the age of new."""
    now = time.time()
    times = git("log", "--first-parent", "--format=%ct", f"{old}..{new}", check=False) if old else None
    if times is None or not times.split():
        return None, now - int(git("log", "-1", "--format=%ct", new))
    times = times.split()
    return len(times), now - int(times[-1])


REPO = "poolpOrg/deox"


def ci_green():
    """The last commit of main whose run of the workflow ci, for its push,
    passed, and when that run ended, from GitHub's API: what the server's
    self-update installs (deploy/update-playground.sh asks the same). A
    token in $GH_TOKEN or $GITHUB_TOKEN is sent when set, since the API
    allows few requests without one."""
    url = (f"https://api.github.com/repos/{REPO}/actions/workflows/ci.yml/runs"
           "?branch=main&event=push&status=success&per_page=1")
    headers = {"User-Agent": AGENT, "Accept": "application/vnd.github+json"}
    token = os.environ.get("GH_TOKEN") or os.environ.get("GITHUB_TOKEN")
    if token:
        headers["Authorization"] = f"Bearer {token}"
    try:
        with urllib.request.urlopen(urllib.request.Request(url, headers=headers), timeout=30) as resp:
            runs = json.load(resp).get("workflow_runs", [])
    except urllib.error.HTTPError as e:
        raise CannotTell(f"GitHub's API, asked for CI's last green commit of main: status {e.code}")
    except (urllib.error.URLError, OSError, ValueError) as e:
        raise CannotTell(f"GitHub's API, asked for CI's last green commit of main: {e}")
    for r in runs:
        sha = r.get("head_sha", "")
        if r.get("conclusion") == "success" and is_commit(sha):
            try:
                ended = calendar.timegm(time.strptime(r.get("updated_at", ""), "%Y-%m-%dT%H:%M:%SZ"))
            except ValueError:
                raise CannotTell("GitHub's API gives the run of ci on main that passed no time it ended")
            return sha, ended
    raise CannotTell("GitHub's API names no run of ci on main that passed")


def commits(n):
    if n is None:
        return "an unknown number of commits (this checkout does not hold both)"
    return f"{n} commit{'s' if n != 1 else ''}"


class Report:
    def __init__(self):
        self.code = 0

    def ok(self, what, text):
        print(f"ok       {what}: {text}")

    def stale(self, what, text):
        print(f"STALE    {what}: {text}")
        self.code = max(self.code, 1)

    def missing(self, what, text):
        print(f"MISSING  {what}: {text}")
        self.code = max(self.code, 1)

    def failed(self, what, text):
        print(f"FAIL     {what}: {text}")
        self.code = max(self.code, 1)


def site_build(rep, opts, head):
    """The branch's head is built from main's head. It returns the
    commit the branch was built from, None when it does not say."""
    blob = git("show", f"{opts.branch}:htdocs/revision.txt", check=False)
    built = blob.decode(errors="replace").strip() if blob else ""
    if not is_commit(built):
        rep.missing("site build", f"{opts.branch} has no htdocs/revision.txt: it was built before build.py wrote one, "
                    "and the next build of main adds it")
        return None
    if built == head:
        rep.ok("site build", f"{opts.branch} is built from main's head, {short(head)}")
        return built
    n, age = behind(built, head)
    text = (f"{opts.branch} is built from {short(built)} and main is at {short(head)}: {commits(n)} behind, "
            f"for {minutes(age)}")
    if age <= opts.grace * 60:
        rep.ok("site build", f"{text}, within the {opts.grace} min a build may take")
    else:
        rep.stale("site build", f"{text}; .github/workflows/site.yml has not built main, or could not push")
    return built


def sample(opts):
    """The files compared: every file of the branch's htdocs/ itself,
    and one in so many of those below it. Each is a path under htdocs/
    with its blob's name."""
    out = git("ls-tree", "-r", "-z", f"{opts.branch}:htdocs").decode()
    top, deep = [], []
    for entry in out.split("\0"):
        if not entry:
            continue
        meta, path = entry.split("\t", 1)
        mode, kind, blob = meta.split()
        # nginx serves no dotfile, and a link is not its target's bytes.
        if kind != "blob" or mode == "120000" or any(p.startswith(".") for p in path.split("/")):
            continue
        (deep if "/" in path else top).append((path, blob))
    if opts.sample <= 0:
        return top
    step = max(1, len(deep) // opts.sample)
    return top + deep[::step][:opts.sample]


def blob_name(data, like):
    h = hashlib.new("sha1" if len(like) == 40 else "sha256")
    h.update(b"blob %d\0" % len(data))
    h.update(data)
    return h.hexdigest()


def differing(opts, files):
    bad = []
    for path, blob in files:
        code, body = fetch(f"{opts.site}/{path}")
        if code != 200:
            bad.append(f"{path} (status {code})")
        elif blob_name(body, blob) != blob:
            bad.append(path)
    return bad


def server_pull(rep, opts, built, head):
    """What the site serves is the branch's head."""
    code, body = fetch(f"{opts.site}/revision.txt")
    served = body.decode(errors="replace").strip() if code == 200 else ""
    if not is_commit(served):
        served = ""
    age = time.time() - int(git("log", "-1", "--format=%ct", opts.branch))
    pushed = f"the branch's head was pushed {minutes(age)} ago"
    if built and served and served != built:
        n, _ = behind(served, built)
        text = (f"{opts.site} serves the site built from {short(served)} and {opts.branch} is built from "
                f"{short(built)}: {commits(n)} of main behind; {pushed}")
        if age <= opts.pull_grace * 60:
            rep.ok("server pull", f"{text}, within the {opts.pull_grace} min a pull may take")
        else:
            rep.stale("server pull", f"{text}; on the server, `systemctl status deox-site` says why")
        return
    files = sample(opts)
    bad = differing(opts, files)
    if bad and age <= opts.pull_grace * 60:
        # The pull may be under way: once more, after it.
        time.sleep(20)
        bad = differing(opts, files)
    if bad:
        shown = ", ".join(bad[:5]) + (f" and {len(bad) - 5} more" if len(bad) > 5 else "")
        rep.stale("server pull", f"{len(bad)} of the {len(files)} files compared differ from {opts.branch}'s "
                  f"head ({shown}); {pushed}; on the server, `systemctl status deox-site` says why")
        return
    if not served and built:
        rep.missing("server pull", f"{opts.site}/revision.txt is not served (status {code}), though the "
                    f"{len(files)} files compared are those of {opts.branch}'s head")
        return
    if not served:
        rep.ok("server pull", f"the {len(files)} files compared are those of {opts.branch}'s head; "
               "neither says which commit of main it was built from")
        return
    rep.ok("server pull", f"{opts.site} serves the site built from {short(served)}, and the {len(files)} files "
           f"compared are those of {opts.branch}'s head")


def playground_rebuild(rep, opts, head):
    """The compiler the playground runs is built from main's head."""
    code, body = fetch(f"{opts.site}/api/revision")
    if code == 404:
        rep.missing("playground rebuild", "revision endpoint missing: /api/revision answers 404, so the service was "
                    "built before it had one, or was not installed by deploy/update-playground.sh; it rebuilds "
                    "itself from main, and `/opt/deox/bin/update-playground -f` on the server does it now")
        return
    try:
        state = json.loads(body) if code == 200 else None
    except ValueError:
        state = None
    if not isinstance(state, dict):
        raise CannotTell(f"{opts.site}/api/revision: status {code}, {body[:200]!r}")
    rev, failed = str(state.get("revision", "")), str(state.get("failed", ""))
    if rev == head:
        rep.ok("playground rebuild", f"the playground's compiler is built from main's head, {short(head)}")
        return
    n, age = behind(rev, head)
    text = f"the playground's compiler is built from {short(rev)} and main is at {short(head)}: {commits(n)} behind"
    if failed:
        m, _ = behind(failed, head)
        where = "main's head" if failed == head else f"{short(failed)}, {commits(m)} before main's head"
        rep.stale("playground rebuild", f"{text}; the build of {where} did not compile a hello world and the "
                  "binaries before it were put back; `journalctl -u deox-play-update` on the server says more")
    elif age <= opts.grace * 60:
        rep.ok("playground rebuild", f"{text}, for {minutes(age)}, within the {opts.grace} min a rebuild may take")
    else:
        rep.stale("playground rebuild", f"{text}, for {minutes(age)}; on the server, `systemctl status "
                  "deox-play-update` and `/opt/deox/bin/update-playground disk` say why")


# What the self-update keeps, and DEPLOY names: the updater, the sandbox
# and the units (deploy/update-playground.sh, managed).
DEPLOYED = ["deploy/update-playground.sh", "deploy/deox-sandbox", "deploy/systemd"]
# What only setup.sh installs, and SETUP names: the rest of deploy/ but
# its notes and its tests.
SETUP_ONLY = ["deploy", ":!deploy/README.md", ":!deploy/test-*", *(f":!{p}" for p in DEPLOYED)]

# How a shallow checkout is deepened to hold a commit the server names:
# DEEPEN_STEP commits of main at a time, DEEPEN_MAX in all.
DEEPEN_STEP = 100
DEEPEN_MAX = 1000

# The free space under which the disk is stale, in MiB: the updater's
# warn_free_mb (deploy/update-playground.sh).
DISK_WARN_MIB = 2048

# The free space a build needs, in MiB: the updater's min_free_mb.
DISK_BUILD_MIB = 1024


def held(sha):
    return git("cat-file", "-e", f"{sha}^{{commit}}", check=False) is not None


def hold(opts, sha, what):
    """Makes the checkout hold commit sha, which the server or CI names
    (what says which). A shallow checkout, as CI's, is deepened from its
    remote, DEEPEN_STEP of main's commits at a time up to DEEPEN_MAX; a
    full one is not touched. Past the bound it cannot tell."""
    if held(sha):
        return
    ref = getattr(opts, "main", None) or "origin/main"
    remote, _, branch = ref.partition("/")
    deepened = 0
    while (git("rev-parse", "--is-shallow-repository", check=False) or b"").strip() == b"true" and deepened < DEEPEN_MAX:
        step = min(DEEPEN_STEP, DEEPEN_MAX - deepened)
        if git("fetch", "-q", f"--deepen={step}", remote, f"+refs/heads/{branch}:refs/remotes/{ref}", check=False) is None:
            break
        deepened += step
        if held(sha):
            return
    n = (git("rev-list", "--count", ref, check=False) or b"").decode().strip()
    within = f" within main's last {n} commits" if n.isdigit() else ""
    raise CannotTell(f"{what} {short(sha)}, a commit this checkout does not hold{within}"
                     + (f" (deepened by {deepened}, the bound)" if deepened else "")
                     + ": it is older, or was never pushed")


def server_health(opts):
    """The lines of /api/health after "ok", as a dict."""
    code, body = fetch(f"{opts.site}/api/health")
    lines = body.decode(errors="replace").splitlines()
    if code != 200 or not lines or lines[0] != "ok":
        raise CannotTell(f"{opts.site}/api/health: status {code}, {body[:200]!r}")
    return dict((line.split(" ", 1) + [""])[:2] for line in lines[1:] if line)


def server_disk(rep, opts, health):
    """What is free on the server's disk is over the updater's margin."""
    free = health.get("free_mib", "")
    if not free.isdigit():
        rep.missing("server disk", "/api/health says nothing of the disk: the service was built before it did; "
                    "`df -h /` on the server says what is free")
        return
    free = int(free)
    text = f"{free} MiB free"
    # The trend, from the server's own hourly log: live.py keeps nothing
    # between runs. A day's loss that would bring the disk under the
    # build's margin within three days is stale before the disk is low.
    lost = None
    ago = health.get("free_mib_day_ago", "")
    if ago.isdigit():
        lost = int(ago) - free
        text += f", {lost} fewer than a day ago" if lost >= 0 else f", {-lost} more than a day ago"
    report = health.get("disk_report", "").split()
    if len(report) == 4 and report[1].isdigit() and report[3].isdigit():
        text += f"; the weekly count: {report[1]} old kernels, /var/log {report[3]} MiB"
    hint = ("the site's pull and the playground's rebuild stop when it is full; on the server, "
            "`/opt/deox/bin/update-playground disk` says what holds it, and deploy/README.md, \"When the disk "
            "fills\", what to clear")
    if free < DISK_WARN_MIB:
        rep.stale("server disk", f"{text}, under {DISK_WARN_MIB}: {hint}")
        return
    if lost is not None and lost > 0 and free - 3 * lost < DISK_BUILD_MIB:
        rep.stale("server disk", f"{text}: at that rate it is under the {DISK_BUILD_MIB} MiB a build needs within "
                  f"three days; {hint}")
        return
    rep.ok("server disk", text)


def server_deploy(rep, opts, health, head, green=ci_green):
    """What deploy/setup.sh installed is main's: deploy/ at the commit it
    ran from, the notes and the tests aside, is the same as at main's
    head, or, since the self-update installs only what CI passed, as at
    CI's last green commit of main (green()), or newer. The commit is the
    checkout's, a shallow clone's included, so it is the content that is
    compared, not the commit."""
    have = health.get("deploy", "")
    if not is_commit(have):
        rep.missing("server deploy", "/api/health names no commit of deploy/: setup.sh ran before it recorded one, "
                    "or the service was built before it said it; on the server, deploy/setup.sh run again from a "
                    "checkout of main records it")
        return
    failed = health.get("deploy_failed", "")
    if is_commit(failed):
        rep.failed("server deploy", f"the self-update of {short(failed)} failed its checks and installed nothing; "
                   "on the server, `journalctl -p warning -u deox-play-update` says why")
        return
    pinned = "deploy_pinned" in health
    hold(opts, have, "the server's deploy/ is installed from")
    differs = subprocess.run(["git", "-C", ROOT, "diff", "--quiet", have, head, "--", *DEPLOYED]).returncode
    if differs == 0:
        rep.ok("server deploy", f"the updater, the sandbox and the units are installed from {short(have)}, whose "
               "deploy/ is main's" + (", and the self-update is pinned" if pinned else ""))
        return
    if pinned:
        rep.ok("server deploy", f"pinned by /opt/deox/PIN at {short(have)}, whose deploy/ is not main's: the "
               "self-update waits for the pin to go")
        return
    sha, ended = green()
    hold(opts, sha, "CI's last green commit of main is")
    waiting = changes(sha, head)
    waiting = f"; main's head has {waiting} that CI has not passed yet" if waiting else ""
    if subprocess.run(["git", "-C", ROOT, "diff", "--quiet", have, sha, "--", *DEPLOYED]).returncode == 0:
        rep.ok("server deploy", f"the updater, the sandbox and the units are installed from {short(have)}, whose "
               f"deploy/ is that of {short(sha)}, the last commit of main CI passed{waiting}")
        return
    # Newer, and main's: the self-update keeps it. One that is not on
    # main is replaced, whatever it descends from.
    if (git("merge-base", "--is-ancestor", sha, have, check=False) is not None
            and git("merge-base", "--is-ancestor", have, head, check=False) is not None):
        rep.ok("server deploy", f"the updater, the sandbox and the units are installed from {short(have)}, newer than "
               f"{short(sha)}, the last commit of main CI passed: the self-update never installs an older one{waiting}")
        return
    count = changes(have, sha) or "a deploy/ that main never had"
    age = time.time() - ended
    grace = getattr(opts, "deploy_grace", 10)
    text = (f"the updater, the sandbox and the units are installed from {short(have)}, {count} behind "
            f"{short(sha)}, the last commit of main CI passed, {minutes(max(age, 0))} ago")
    if age <= grace * 60:
        rep.ok("server deploy", f"{text}: the self-update installs it within the {grace} min it may take")
        return
    rep.stale("server deploy", f"{text}; on the server, `journalctl -u deox-play-update` says why the self-update "
              "did not install it, and deploy/setup.sh run from a fresh clone of main installs it (deploy/README.md)")


def server_setup(rep, opts, health, head):
    """What only deploy/setup.sh installs is main's: SETUP_ONLY at the
    commit setup.sh last ran from (SETUP, which the self-update leaves
    alone) is the same as at main's head, file for file."""
    have = health.get("setup", "")
    if not is_commit(have):
        rep.missing("server setup", "/api/health names no commit setup.sh ran from: it has not run since it began to "
                    "record one in /opt/deox/SETUP, or the service was built before it said it, so whether nginx's "
                    "sites and the rest only setup.sh installs are main's is not known; on the server, "
                    "deploy/setup.sh run from a fresh clone of main installs them and records it (deploy/README.md)")
        return
    hold(opts, have, "setup.sh last ran from")
    files = (git("diff", "--name-only", have, head, "--", *SETUP_ONLY, check=False) or b"").decode().split()
    if not files:
        rep.ok("server setup", f"setup.sh last ran from {short(have)}, and what only it installs is main's")
        return
    rep.stale("server setup", f"setup.sh last ran from {short(have)}, and main has changed {', '.join(files)} since; "
              "the self-update does not install them: on the server, deploy/setup.sh run from a fresh clone of main "
              "does (deploy/README.md)")


# The map of deox.cc.conf from $uri to the Cache-Control nginx adds, and
# the paths server cache asks for: one of each kind the map tells apart.
CACHE_CONF = "deploy/nginx/deox.cc.conf"
CACHE_PATHS = ["/", "/style.css", "/main.js", "/presets.json", "/assets/mascot.webp", "/assets/logo.svg"]


def cache_rules(text):
    """The map of $uri to $deox_cache in nginx's config text, as its
    regexes with their values in nginx's order and the default, or None
    where the config has no such map. Only regexes and the default are
    read: nginx would try a plain string before them all, and this would
    not, so one is an error."""
    m = re.search(r"^map \$uri \$deox_cache \{\n(.*?)^\}", text, re.S | re.M)
    if not m:
        return None
    rules, default = [], None
    for line in m.group(1).splitlines():
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        key, _, value = line.rstrip(";").partition(" ")
        value = value.strip().strip('"')
        if key == "default":
            default = value
        elif key.startswith("~*"):
            rules.append((re.compile(key[2:], re.I), value))
        elif key.startswith("~"):
            rules.append((re.compile(key[1:]), value))
        else:
            raise ValueError(f"{CACHE_CONF}: the map's {key!r} is not a regex: live.py reads only regexes")
    return rules, default


def cache_of(rules, uri):
    """What the map sends for uri: the first regex that matches, else the
    default. An empty value is no header."""
    regexes, default = rules
    for rx, value in regexes:
        if rx.search(uri):
            return value
    return default or ""


def header_of(url, name):
    """The value of a header url answers with, "" where it sends none."""
    req = urllib.request.Request(url, headers={"User-Agent": AGENT})
    try:
        with urllib.request.urlopen(req, timeout=60) as resp:
            return resp.headers.get(name, "")
    except urllib.error.HTTPError as e:
        raise CannotTell(f"{url}: status {e.code}")
    except (urllib.error.URLError, OSError) as e:
        raise CannotTell(f"{url}: {e}")


def server_cache(rep, opts, health, head, get=header_of):
    """The site sends the Cache-Control that nginx's site, as setup.sh
    last installed it, says for each of CACHE_PATHS."""
    have = health.get("setup", "")
    if not is_commit(have):
        return  # server setup says it is missing
    hold(opts, have, "setup.sh last ran from")
    text = git("show", f"{have}:{CACHE_CONF}", check=False)
    rules = cache_rules(text.decode()) if text else None
    if rules is None:
        rep.ok("server cache", f"nginx's site as setup.sh installed it at {short(have)} sets no Cache-Control, "
               "so none is asked for")
        return
    wrong = []
    for path in CACHE_PATHS:
        want, got = cache_of(rules, path), get(f"{opts.site}{path}", "Cache-Control")
        if got != want:
            wrong.append(f"{path} sends {got or 'none'}, not {want or 'none'}")
    if wrong:
        rep.failed("server cache", f"{'; '.join(wrong)}, though nginx's site as setup.sh installed it at "
                   f"{short(have)} says so; on the server, `nginx -T` shows what nginx loaded, and "
                   "`systemctl reload nginx` loads it")
        return
    rep.ok("server cache", f"{len(CACHE_PATHS)} paths send the Cache-Control of nginx's site at {short(have)}")


def changes(old, new):
    """The changes of deploy/ from old to new, as words, or None."""
    n = git("rev-list", "--count", f"{old}..{new}", "--", *DEPLOYED, check=False)
    if not n or not int(n):
        return None
    return f"{int(n)} change{'s' if int(n) != 1 else ''} of deploy/"


def playground_probe(rep, opts, head):
    """One program of main, compiled by the service, prints here what
    presets.json says."""
    first = json.loads(git("show", f"{head}:htdocs/presets.json"))["first"][0]
    source = git("show", f"{head}:{first['file']}")
    what = f"{first['file']} of main"
    for attempt in range(3):
        code, body = fetch(f"{opts.site}/api/compile", data=source, timeout=90)
        # 429 is nginx's limit of compiles for one address, or a
        # service with every slot taken: both pass.
        if code != 429:
            break
        time.sleep(10)
    if code == 429:
        raise CannotTell(f"{opts.site}/api/compile: refused three times as too many requests (429)")
    if code != 200 or body[:4] != b"\0asm":
        said = body[:300].decode(errors="replace").strip()
        rep.failed("playground probe", f"the service did not compile {what}: status {code}, {said!r}")
        return
    if opts.no_run:
        rep.ok("playground probe", f"the service compiles {what} (not run: --no-run)")
        return
    node = shutil.which("node")
    if not node:
        raise CannotTell("no node on PATH to run the module the service compiled (--no-run skips the run)")
    with tempfile.TemporaryDirectory() as tmp:
        with open(os.path.join(tmp, "app.wasm"), "wb") as fh:
            fh.write(body)
        with open(os.path.join(tmp, "deox_host.js"), "wb") as fh:
            fh.write(git("show", f"{head}:internal/cgen/runtime/deox_host.js"))
        with open(os.path.join(tmp, "run.mjs"), "w", encoding="utf-8") as fh:
            fh.write(RUNNER)
        try:
            r = subprocess.run([node, "run.mjs"], cwd=tmp, capture_output=True, text=True, timeout=60)
        except subprocess.TimeoutExpired:
            rep.failed("playground probe", f"{what}, compiled by the service, did not end in 60 s under node")
            return
    if r.returncode != 0 or r.stdout != first["prints"]:
        rep.failed("playground probe", f"{what}, compiled by the service, exits with {r.returncode} and prints "
                   f"{r.stdout[:200]!r}, not {first['prints'][:200]!r}; {r.stderr[:300].strip()}")
        return
    rep.ok("playground probe", f"{what}, compiled by the service, prints {first['prints']!r}")


def server_build(rep, opts, health):
    """The playground's service and its compiler are one build: each
    states its commit (update-playground stamps both). Said only when
    both are stated, so a server built before they were says nothing."""
    service, compiler = health.get("commit", ""), health.get("compiler_commit", "")
    if not (is_commit(service) and is_commit(compiler)):
        return
    if service != compiler:
        rep.failed("server build", f"the playground's service is built from {short(service)} and its compiler from "
                   f"{short(compiler)}: update-playground builds both from one checkout, so one install failed; "
                   "`journalctl -u deox-play-update` on the server says which")
        return
    rep.ok("server build", f"the playground's service and its compiler are one build, {short(service)}")


def server_checks(rep, opts, head):
    health = server_health(opts)
    server_disk(rep, opts, health)
    server_build(rep, opts, health)
    # Each says what it can: one that cannot tell does not stop the other.
    cannot = []
    for check in (server_deploy, server_setup, server_cache):
        try:
            check(rep, opts, health, head)
        except CannotTell as e:
            cannot.append(str(e))
    if cannot:
        raise CannotTell("; ".join(cannot))


def main():
    ap = argparse.ArgumentParser(description="Check that the live site is main's.")
    ap.add_argument("--site", default="https://deox.cc")
    ap.add_argument("--main", default="origin/main")
    ap.add_argument("--branch", default="origin/site")
    ap.add_argument("--grace", type=int, default=20)
    ap.add_argument("--pull-grace", type=int, default=5)
    ap.add_argument("--deploy-grace", type=int, default=10)
    ap.add_argument("--sample", type=int, default=40)
    ap.add_argument("--no-run", action="store_true")
    ap.add_argument("--cache-of", nargs="+", metavar=("CONF", "PATH"),
                    help="print what CONF's map sends for each PATH, and do nothing else")
    opts = ap.parse_args()
    if opts.cache_of:
        conf, *paths = opts.cache_of
        with open(conf, encoding="utf-8") as fh:
            rules = cache_rules(fh.read())
        if rules is None:
            print(f"{conf}: no map of $uri to $deox_cache", file=sys.stderr)
            return 2
        for path in paths:
            print(path, cache_of(rules, path) or "-")
        return 0
    opts.site = opts.site.rstrip("/")

    rep = Report()
    cannot = []
    try:
        head = git("rev-parse", "--verify", f"{opts.main}^{{commit}}").decode().strip()
        git("rev-parse", "--verify", f"{opts.branch}^{{commit}}")
    except CannotTell as e:
        print(f"CANNOT   tell: {e}; fetch main and the branch site first")
        return 2
    built = None
    for check in (lambda: site_build(rep, opts, head),
                  lambda: server_pull(rep, opts, built, head),
                  lambda: playground_rebuild(rep, opts, head),
                  lambda: playground_probe(rep, opts, head),
                  lambda: server_checks(rep, opts, head)):
        try:
            r = check()
            if r is not None:
                built = r
        except CannotTell as e:
            cannot.append(str(e))
            print(f"CANNOT   tell: {e}")
    if rep.code == 0 and cannot:
        return 2
    return rep.code


if __name__ == "__main__":
    sys.exit(main())
